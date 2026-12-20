package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// このファイルは、下書きの問い（止まり方 spec_question）と、下書きづくりの回数の上限（止まり方 spec_attempt_limit）をスーパーバイザーへ
// 回す専用の経路を持つ（docs/features/request-to-plan-s2b.md「下書きの問いを、スーパーバイザーへ回す」「答えの検査」「答えを記録へ写す」
// 「出力の不備のとき、1 回だけ呼び直す」「回数の上限に達したときも、スーパーバイザーを呼ぶ」）。
// 下書きづくりの実行の終わりを読んだ後、記録を書く前に判断点 SV を呼び、答え・問いの一覧・記録の状態・実行を終わった記録にすること・
// 対処の記録・作業ログを、1 つの書き込みで行う。出力が不備なら、不備の理由を渡して 1 回だけ呼び直す（多くて 2 回）。
// 呼んでいる間は何も書かないので、中断されても次の状態の確認が同じ終わりを扱い直す。委譲先の問いの経路（supervisor_child_question.go）は使わない。

// specSupervisorMaxCalls は、1 つの下書きづくりの終わりで判断点を呼ぶ回数の上限（1 回目と、不備の後の呼び直し 1 回）。
const specSupervisorMaxCalls = 2

// specDraftDoneBySupervisor は、回数の上限でスーパーバイザーが「いまの下書きで計画へ進む」を選んで済んだ（spec_draft_done の detail）。
const specDraftDoneBySupervisor = "supervisor"

// specSupervision は、判断点を呼んだ下書きの問いの扱い。
type specSupervision struct {
	req  supervisorHandRequest
	kind StopKind
	// questions は残った問い（スーパーバイザーが進めたとき、記録の問いの一覧として残す）。
	questions []SpecDraftQuestion
	// actions は残す対処の記録（呼んだ順。結果は executed か failed。最後の 1 件が扱いを決めた判断で、判断の間に状態が変わっていれば
	// その 1 件を rejected に置き換える）。最後以外は、出力の不備で呼び直した前の呼び出しの記録（failed）。
	actions []SupervisorActionInput
	// answers は記録の答えの一覧へ足す答え、remaining はオーナーへ上げる問い（空なら保留を作らない）。
	answers   []SpecDraftAnswer
	remaining []SpecDraftQuestion
	// byRecommendation は answers と同じ並び（null を除いた答えの並び＝最後の対処の記録の questions と同じ順）で、その答えが、任せるモードで推奨と同じ番号の
	// 答え（根拠の件数の検査を外して受けた答え）かを持つ。仮決めの印（provisional_decision.by_recommendation）になる。
	byRecommendation []bool
	// declared は手 proceed のときの、出力の最上位の区分・要約・理由・ほかの案の申告（最後に通った出力のもの。proceed の仮決めの行が使う）。
	declared SVDeclaration
	// proceed が真なら、保留を作らずに記録を済みにする（止まり方 spec_attempt_limit の手 proceed）。
	proceed bool
	// notCalled は、呼び直しを呼べなかったときの理由の文（保留の問いの文に書く。空なら書かない）。
	notCalled string
}

// specSVTry は判断点を 1 回呼んだ結果。bad が空なら out を使う。retryable は、実行は成功で終わったが出力が検査に落ちた（呼び直す対象）こと。
type specSVTry struct {
	runID     string
	out       *SVOutput
	bad       string
	retryable bool
}

// specSupervisorMayRun は、下書きの問いでスーパーバイザーを呼ぶ呼び出し元の条件（宣言の supervisor が真・判断点を起動する口がある・
// サイクルの中の状態の確認。対処の記録はサイクルの ID が必須）。
func specSupervisorMayRun(in ContractPollInput) bool {
	_, inCycle := parseCycleID(in.CycleID)
	return in.AgentDecl != nil && in.AgentDecl.UsesSupervisor() && in.Judgment != nil && inCycle
}

// superviseSpecQuestions は残った問い questions（止まり方 kind）について判断点 SV を呼び、出力を検査して、扱いを返す。記録も保留も書かない。
// 出力が検査に落ちたら、不備の理由を区画で渡して 1 回だけ呼び直す。
// nil（誤りなし）は、呼べなかった（起動できない・サイクルの費用の上限・利用上限）ので、全部の問いをそのまま上げる（対処の記録は残さない）。
// 判断点を起動しようとして呼べなかったときは、2 つ目の返り値に、保留の問いの文へ書く理由の文を返す（起動できないときは空）。
// 呼び直しを呼べなかったときは、1 回目の不備の記録を持つ扱いを返し、理由の文はその扱いに持たせる。
// 中断・ほかの実行と重なったときは errSpecSupervisionInterrupted か、そのエラーを返す（呼び出し元は何も書かない）。
func (s *Store) superviseSpecQuestions(ctx context.Context, in ContractPollInput, end *specDraftEnd, questions []SpecDraftQuestion, kind StopKind) (*specSupervision, string, error) {
	if err := in.Judgment.Available(ctx); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, "", cerr
		}
		return nil, "", nil
	}
	sv := &specSupervision{
		req:  supervisorHandRequest{CycleID: in.CycleID, Target: supervisorTarget{ChallengeID: end.run.ChallengeID, StopKind: kind}, Decl: in.AgentDecl},
		kind: kind, questions: questions, remaining: questions,
	}
	previousFlaw := ""
	for round := 0; round < specSupervisorMaxCalls; round++ {
		if round > 0 {
			// 呼び直しの直前に起動できなくなっていたら、呼べなかったときと同じに、1 回目の記録を持つ扱いで上げる（理由の文は空）。
			if err := in.Judgment.Available(ctx); err != nil {
				if cerr := ctx.Err(); cerr != nil {
					return nil, "", cerr
				}
				return sv, "", nil
			}
		}
		try, notCalled, err := s.callSpecSupervisor(ctx, in, end, questions, kind, previousFlaw)
		if err != nil {
			return nil, "", err
		}
		if try == nil {
			if len(sv.actions) == 0 {
				return nil, notCalled, nil
			}
			sv.notCalled = notCalled
			return sv, "", nil
		}
		if try.bad == "" {
			sv.apply(end.draft.Attempts, questions, try)
			return sv, "", nil
		}
		// 検査に 1 件でも落ちたら、通った答えも捨てて、全部の問いを上げる（呼び直しの出力が通れば、その出力で扱う）。
		sv.actions = append(sv.actions, sv.input(try.runID, "", try.bad, "", nil, ActionFailed))
		if !try.retryable {
			return sv, "", nil
		}
		previousFlaw = try.bad
	}
	return sv, "", nil
}

// callSpecSupervisor は判断点 SV を 1 回呼び、出力を検査する。previousFlaw が空でなければ、呼び直しとして区画「前の出力の不備」を入力へ足す。
// 呼べなかったときは、結果を nil にして、保留の問いの文へ書く理由の文を返す（起動できないときは空）。
func (s *Store) callSpecSupervisor(ctx context.Context, in ContractPollInput, end *specDraftEnd, questions []SpecDraftQuestion,
	kind StopKind, previousFlaw string) (*specSVTry, string, error) {
	cid := end.run.ChallengeID
	offered := SupervisorHandsFor(kind)
	sections, err := s.buildSpecSupervisorSections(ctx, in, end.draft, cid, questions, kind, offered, previousFlaw)
	if err != nil {
		return nil, "", err
	}
	call, err := s.invokeSupervisorJudgment(ctx, in.AgentDecl, in.Judgment, in.CycleID, in.Cycle, cid, nil, sections, offered)
	if errors.Is(err, ErrBudgetExceeded) {
		return nil, supervisorNotCalledText(NotStartedCycleBudget), nil
	}
	if err != nil {
		return nil, "", err
	}
	if call.NotStarted != nil {
		return nil, supervisorNotCalledText(call.NotStarted.Reason), nil
	}
	if call.Run.Result == RunResultInterrupted || (ctx.Err() != nil && call.Run.Result != RunResultSucceeded) {
		if cerr := ctx.Err(); cerr != nil {
			return nil, "", cerr
		}
		return nil, "", errSpecSupervisionInterrupted
	}
	if call.Run.RateLimited {
		return nil, supervisorNotCalledText(NotStartedRateLimited), nil
	}

	// 判定した後は、呼び出し元の ctx の取り消しに関わらず記録する。
	ctx = context.WithoutCancel(ctx)
	var out *SVOutput
	var flaw *svOutputFlaw
	if kind == StopKindSpecAttemptLimit {
		out, flaw = inspectSupervisorOutput(call.Run, call.Offered)
	} else {
		scope := specBasisScopeFor(in.ConnDecl, end.draft.Repo)
		out, flaw = inspectSpecQuestionOutput(call.Run, call.Offered, questions, func(path string) bool {
			return specBasisCounts(s.workspace, scope, path)
		}, isDelegatedMode(in.AgentDecl))
	}
	out, bad := s.finishSupervisorVerify(ctx, call, out, flaw)
	return &specSVTry{runID: call.Run.RunID, out: out, bad: bad, retryable: flaw != nil && flaw.BadOutput}, "", nil
}

// apply は検査を通った出力 try で、扱い sv を決める（保留を作るか・答えを足すか・進めるか）。attempts は終わった実行の回数。
func (sv *specSupervision) apply(attempts int, questions []SpecDraftQuestion, try *specSVTry) {
	out := try.out
	if sv.kind == StopKindSpecAttemptLimit {
		// 答えは無い。proceed は保留を作らずに進め、escalate は全部の問いをオーナーへ上げる。
		sv.actions = append(sv.actions, sv.input(try.runID, out.Hand, out.Findings, out.Note, out.Basis, ActionExecuted))
		if out.Hand == HandProceed {
			sv.proceed, sv.remaining = true, nil
			sv.declared = out.SVDeclaration
		}
		return
	}
	if out.Hand != HandAnswer {
		sv.actions = append(sv.actions, sv.input(try.runID, out.Hand, out.Findings, out.Note, out.Basis, ActionExecuted))
		return
	}
	var basis []SupervisorBasis
	var answered []SupervisorQuestion
	sv.remaining = nil
	for i, a := range out.Answers {
		q := questions[i]
		if a == nil {
			sv.remaining = append(sv.remaining, q)
			continue
		}
		places := make([]SpecDraftBasis, len(a.Basis))
		for k, b := range a.Basis {
			places[k] = SpecDraftBasis(b)
		}
		text := a.Answer
		var choiceName, choiceEffect string
		if a.Choice != nil {
			choiceName, choiceEffect = q.ownerChoice(int64(*a.Choice))
			// 番号を持つ答えは、出力の答えの文でなく、記録の問いの選択肢の見出しをそのまま（整えずに）写す。範囲は検査で確かめ済み。
			text = q.Options[*a.Choice-1].Label
		}
		sv.answers = append(sv.answers, SpecDraftAnswer{Kind: SpecDraftAnswerKindAnswer, Attempt: attempts,
			Question: q.Question, Title: q.Title, Answer: text, ChoiceName: choiceName, ChoiceEffect: choiceEffect, By: supervisorActorName, Basis: places})
		options := make([]string, len(q.Options))
		for k, o := range q.Options {
			options[k] = o.Label
		}
		answered = append(answered, applyDeclaration(SupervisorQuestion{Question: q.Question, Answer: text, Basis: a.Basis}, options, a.SVDeclaration, false))
		sv.byRecommendation = append(sv.byRecommendation, isDelegatedMode(sv.req.Decl) && specAnswerMatchesRecommendation(q, a))
		basis = append(basis, a.Basis...)
	}
	action := sv.input(try.runID, HandAnswer, out.Findings, out.Note, basis, ActionExecuted)
	action.Questions = answered
	sv.actions = append(sv.actions, action)
}

// errSpecSupervisionInterrupted は、判断点の実行が中断で終わったことを表す内部の sentinel。
var errSpecSupervisionInterrupted = errors.New("core: the supervisor run for the spec questions was interrupted")

// input は対処の記録の入力（保留もタスクも指さない）。runID は判断の実行。
func (sv *specSupervision) input(runID string, hand SupervisorHand, findings, note string, basis []SupervisorBasis, result SupervisorActionResult) SupervisorActionInput {
	return SupervisorActionInput{CycleID: sv.req.CycleID, ChallengeID: formatChallengeID(sv.req.Target.ChallengeID), RunID: runID,
		StopKind: sv.kind, Hand: hand, Findings: findings, Note: note, Basis: basis, Result: result}
}

// writeSpecSupervisionAction は対処の記録と、答えた件数・上げた件数を足した作業ログを、tx の中で書く。
// 対処の記録の ID を返す。
func (s *Store) writeSpecSupervisionAction(ctx context.Context, tx *sql.Tx, req supervisorHandRequest, in SupervisorActionInput, answered, escalated int) (int64, error) {
	req.LogExtra = map[string]any{"answered": answered, "escalated": escalated}
	return s.writeSupervisorAction(ctx, tx, req, in)
}

// writeSpecSupervisionActions は扱い sv の対処の記録を、呼んだ順（対処の記録の ID の昇順）に、tx の中で書く。答えた件数・上げた件数は
// 最後の記録にだけ入れる（呼び直しの前の記録は 0 と 0。上げるかは最後の判断で決まるので、上げた件数を二重に数えない）。
// provisional が真のときは、書いた各記録から、同じ tx で仮決めを書く（executed の answer・proceed だけが行になる。proceed の問いは、
// 残っていた下書きの問いの文の全部）。状態が変わって断る書き直しでは偽にする（答えは下書きの記録に入らず、先へ進んでいないため）。
func (s *Store) writeSpecSupervisionActions(ctx context.Context, tx *sql.Tx, sv *specSupervision, actions []SupervisorActionInput, answered, escalated int, provisional bool) error {
	for i, a := range actions {
		n, m := 0, 0
		if i == len(actions)-1 {
			n, m = answered, escalated
		}
		id, err := s.writeSpecSupervisionAction(ctx, tx, sv.req, a, n, m)
		if err != nil {
			return err
		}
		if !provisional {
			continue
		}
		remaining := make([]string, len(sv.questions))
		for k, q := range sv.questions {
			remaining[k] = q.Question
		}
		var byRecommendation []bool
		if i == len(actions)-1 {
			// 答えを持つ記録は最後の 1 件だけ（呼び直しの前の記録は failed で、仮決めを書かない）。
			byRecommendation = sv.byRecommendation
		}
		if err := recordProvisionalDecisions(ctx, tx, id, provisionalRecordOptions{Remaining: remaining, ByRecommendation: byRecommendation, Declared: sv.declared}); err != nil {
			return err
		}
	}
	return nil
}

// recordSpecSupervision は、扱い sv を 1 つの書き込みで写す。進めるなら保留を作らずに記録を済みにし（baseSHA256 は、フローで済んだときと同じ規則の
// 置き換える元の版）、全部に答えたら保留を作らずに記録を実行待ちへ戻し（requeued が真）、残りがあれば残りだけの保留を作る（held が真）。
// 書き込みの中で読み直した記録が実行中でないか、課題が分類済でなければ、手を捨てて何も変えず、断りの記録（rejected・state_changed）だけを残す
// （呼び直しの前の記録は、そのまま残す）。causeRunID は実行の終わりを読んだ実行。
func (s *Store) recordSpecSupervision(ctx context.Context, causeRunID string, run *contractRunRow, sv *specSupervision, baseSHA256 string) (held, requeued bool, err error) {
	switch {
	case sv.proceed:
		err = s.completeSpecDraftWith(ctx, causeRunID, run, baseSHA256, specDraftDoneBySupervisor, sv.questions, func(ctx context.Context, tx *sql.Tx) error {
			return s.writeSpecSupervisionActions(ctx, tx, sv, sv.actions, 0, 0, true)
		})
	case len(sv.remaining) == 0:
		err = s.requeueSpecDraft(ctx, causeRunID, run, sv)
		requeued = err == nil
	default:
		reason := SpecDraftHoldQuestion
		if sv.kind == StopKindSpecAttemptLimit {
			reason = SpecDraftHoldAttemptLimit
		}
		_, err = s.transitionAsInvoker(ctx, causeRunID, formatChallengeID(run.ChallengeID), OpHold,
			func(ctx context.Context, tc *transitionCtx) error {
				if _, err := requireRunningSpecDraft(ctx, tc.tx, tc.id); err != nil {
					return err
				}
				if err := s.endSpecContractRun(ctx, tc.tx, run); err != nil {
					return err
				}
				if err := s.writeSpecSupervisionActions(ctx, tc.tx, sv, sv.actions, len(sv.answers), len(sv.remaining), true); err != nil {
					return err
				}
				return raiseSpecDraftHold(ctx, tc, specDraftHold{Reason: reason, Questions: sv.remaining,
					AddAnswers: sv.answers, SupervisorAnswered: len(sv.answers), SupervisorNotCalled: sv.notCalled})
			})
		held = err == nil
	}
	if errors.Is(err, errSpecDraftHoldNotEligible) || errors.Is(err, sql.ErrNoRows) ||
		errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) {
		rejected := slices.Clone(sv.actions)
		last := &rejected[len(rejected)-1]
		last.Result, last.RejectReason, last.Questions = ActionRejected, RejectStateChanged, nil
		return false, false, classifyReadWriteErr(s.db.Write(ctx, func(tx *sql.Tx) error {
			return s.writeSpecSupervisionActions(ctx, tx, sv, rejected, 0, 0, false)
		}))
	}
	if err != nil {
		return false, false, classifyReadWriteErr(err)
	}
	return held, requeued, nil
}

// requeueSpecDraft は、全部の問いに答えた記録を、答えを足して実行待ちへ戻す。課題の状態は変えない。
func (s *Store) requeueSpecDraft(ctx context.Context, causeRunID string, run *contractRunRow, sv *specSupervision) error {
	runID, ok := parseRunID(causeRunID)
	if !ok {
		return ErrValidation
	}
	actor, err := s.resolveActor()
	if err != nil {
		return err
	}
	return s.mutateAsRun(ctx, actor, ChannelInvoker, VerificationNone, &runID, func(tx *sql.Tx, rec *activityRecorder) error {
		ch, err := loadChallenge(ctx, tx, run.ChallengeID)
		if err != nil {
			return err
		}
		if ch.Status != StatusClassified {
			return errSpecDraftHoldNotEligible
		}
		d, err := requireRunningSpecDraft(ctx, tx, run.ChallengeID)
		if err != nil {
			return err
		}
		if err := s.endSpecContractRun(ctx, tx, run); err != nil {
			return err
		}
		if err := updateSpecDraft(ctx, tx, run.ChallengeID, specDraftUpdate{State: SpecDraftStatePending, Attempts: d.Attempts,
			Answers: append(slices.Clone(d.Answers), sv.answers...)}, rec.at); err != nil {
			return err
		}
		return s.writeSpecSupervisionActions(ctx, tx, sv, sv.actions, len(sv.answers), 0, true)
	})
}

// buildSpecSupervisorSections は下書きの問いの判断点の入力（データの区画）を組み立てる。読み取りだけ。下書きの本文は入れない。
// previousFlaw が空でなければ、呼び直しとして、区画「選べる手の一覧」の直前に区画「前の出力の不備」を足す。
// 区画の名前は、指示文（sv.md）が名前で指している。
func (s *Store) buildSpecSupervisorSections(ctx context.Context, in ContractPollInput, d *SpecDraft, cid int64,
	questions []SpecDraftQuestion, kind StopKind, offered []SupervisorHand, previousFlaw string) ([]JudgmentDataSection, error) {
	var ch *Challenge
	var requestDoc *RequestDocument
	if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		if ch, err = loadChallenge(ctx, tx, cid); err != nil {
			return err
		}
		// 要求の文書は、任せるモードの下書きの問いのときだけ読む（sv.md が、課題の文面の範囲を変えない推奨かを SV に確かめさせる）。
		if kind == StopKindSpecQuestion && isDelegatedMode(in.AgentDecl) {
			requestDoc, err = loadRequestDocument(ctx, tx, cid)
		}
		return err
	})); err != nil {
		return nil, err
	}
	repoBase := ""
	if repo, _ := in.ConnDecl.findConnectorRepo(d.Repo); repo != nil {
		repoBase = repo.Slots.Base
	}
	sections := []JudgmentDataSection{
		{Label: "止まり方", Content: string(kind)},
		{Label: "課題", Content: strings.TrimRight(fmt.Sprintf("題名: %s\n説明:\n%s", oneLine(ch.Title), ch.Description), "\n")},
		{Label: "下書き", Content: fmt.Sprintf("下書きの場所: %s\n対象のリポジトリ: %s\n元のクローンの場所: %s",
			d.Path, oneLine(d.Repo), repoBase)},
		{Label: "残った問い", Content: formatSpecSupervisorQuestions(questions)},
	}
	// 要求の文書がある課題は、区画「課題」の次に区画「要求の文書」を足す（任せるモードの下書きの問いだけ。無い課題は区画を作らない）。
	sections = withRequestDocumentSection(sections, requestDoc, requestDocumentBodyAtJ1)
	if kind == StopKindSpecQuestion {
		sections = appendAutonomyModeSection(sections, in.AgentDecl)
	}
	answers, notes := formatSpecSupervisorAnswers(d.Answers)
	if answers != "" {
		sections = append(sections, JudgmentDataSection{Label: "これまでの答え", Content: answers})
	}
	if notes != "" {
		sections = append(sections, JudgmentDataSection{Label: "オーナーの添え書き", Content: notes})
	}
	if previousFlaw != "" {
		sections = append(sections, JudgmentDataSection{Label: "前の出力の不備", Content: previousFlaw})
	}
	var hands strings.Builder
	for _, h := range offered {
		fmt.Fprintf(&hands, "- %s: %s\n", h, supervisorHandDescription(kind, h))
	}
	sections = append(sections, JudgmentDataSection{Label: "選べる手の一覧", Content: strings.TrimRight(hands.String(), "\n")})
	return append(sections, memoryIndexSections(s.workspace, in.AgentDecl)...), nil
}

// formatSpecSupervisorQuestions は区画「残った問い」の本文。問いは Q1 から記録の並びの順。選択肢の見出しに推奨の印は付けない
// （印の付いた文字列を答えの文にすると、番号を持たない答えの完全一致の検査に落ちる）。どの値も 1 行にして、行の形を崩させない。
func formatSpecSupervisorQuestions(questions []SpecDraftQuestion) string {
	var b strings.Builder
	for i, q := range questions {
		fmt.Fprintf(&b, "Q%d. %s\n選択肢:\n", i+1, oneLine(q.Question))
		for j, o := range q.Options {
			fmt.Fprintf(&b, "%d. %s\n", j+1, oneLine(o.Label))
		}
		fmt.Fprintf(&b, "推奨: %d\n推奨の理由: %s\n\n", q.Recommended, oneLine(q.Reason))
	}
	return strings.TrimRight(b.String(), "\n")
}

// formatSpecSupervisorAnswers は答えの一覧を、答え（区画「これまでの答え」）と添え書き（区画「オーナーの添え書き」）の本文に分ける。
// 無いほうは空。
func formatSpecSupervisorAnswers(list []SpecDraftAnswer) (answers, notes string) {
	var a, n strings.Builder
	// 複数の行の値は、2 行目から字下げして、項目の中に収める。
	item := func(v string) string { return strings.ReplaceAll(strings.Trim(v, "\n"), "\n", "\n  ") }
	for _, e := range list {
		if e.Kind == SpecDraftAnswerKindNote {
			fmt.Fprintf(&n, "- %s\n", item(e.Answer))
			continue
		}
		fmt.Fprintf(&a, "- 問い: %s\n  答え: %s\n  答えた者: %s\n", item(e.Question), item(e.Answer), oneLine(e.By))
	}
	return strings.TrimRight(a.String(), "\n"), strings.TrimRight(n.String(), "\n")
}

// inspectSpecQuestionOutput は下書きの問い questions への判断点の実行の結果を検査する。inspectSupervisorOutput の検査
// （null でない答えが 1 件以上を含む）に加え、手が answer のとき、答えの件数が問いの数と同じこと・null でない答えが、番号（choice）を
// 持つなら番号がその問いの選択肢の数以下であること、持たないなら選択肢の見出しのどれかと完全に一致すること・その答えに、counts が根拠として数える場所が 1 件以上あることを確かめる。
// delegated が真（任せるモード）のときは、答えの番号が問いの推奨 recommended と同じ答えの、根拠の件数の検査を外す。
// 不備は BadOutput の flaw。
func inspectSpecQuestionOutput(run *RunJudgmentResult, offered []SupervisorHand, questions []SpecDraftQuestion,
	counts func(path string) bool, delegated bool) (*SVOutput, *svOutputFlaw) {
	out, flaw := inspectSupervisorOutput(run, offered)
	if flaw != nil || out.Hand != HandAnswer {
		return out, flaw
	}
	if err := checkSpecAnswers(out.Answers, questions, counts, delegated); err != nil {
		return nil, &svOutputFlaw{Reason: fmt.Sprintf("スーパーバイザーの答えに不備があった（%v）", err), BadOutput: true}
	}
	return out, nil
}

func checkSpecAnswers(answers []*SVAnswer, questions []SpecDraftQuestion, counts func(path string) bool, delegated bool) error {
	if len(answers) != len(questions) {
		return fmt.Errorf("答えの件数 %d が問いの数 %d と合わない", len(answers), len(questions))
	}
	for i, a := range answers {
		if a == nil {
			continue
		}
		if a.Choice != nil {
			// 番号を持つ答えは、番号が選択肢の範囲の中かだけを確かめる（答えの文は見出しと照らさない）。
			if n := len(questions[i].Options); *a.Choice > n { // 1 未満は ParseSVOutput が出力の型の不備にする
				return fmt.Errorf("問い %d の選択肢の番号 %d が、選択肢の数 %d を超える", i+1, *a.Choice, n)
			}
		} else if !slices.ContainsFunc(questions[i].Options, func(o SpecDraftOption) bool { return o.Label == a.Answer }) {
			return fmt.Errorf("問い %d の答え %q が選択肢にない", i+1, a.Answer)
		}
		if delegated && specAnswerMatchesRecommendation(questions[i], a) {
			continue
		}
		if !slices.ContainsFunc(a.Basis, func(b SupervisorBasis) bool { return counts(b.Path) }) {
			return fmt.Errorf("問い %d に、根拠として数えられる場所がない", i+1)
		}
	}
	return nil
}
