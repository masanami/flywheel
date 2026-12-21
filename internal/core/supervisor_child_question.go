package core

// このファイルは、結末が「問い」の委譲の報告（子の問い）をスーパーバイザーが受ける入口（区切り S4b-3）。
// 保留を作る前に判断点 SV を 1 回呼び、全問に答えれば保留を作らず（次の起動が答えを渡して委譲先を再開する）、
// 上げるときだけ、全部の問いを 1 つの保留にする（止まり方 child_question）。判断点を呼ばない・呼べないときは、保留の印（supervisor_state）を付けない。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// childQuestionEnv は、委譲の照合が結末 questions をスーパーバイザーへ回すための口。Answered は、全問に答えて保留を作らなかったとき真になる。
type childQuestionEnv struct {
	In       DelegateInput
	Cycle    *JudgmentCycle
	Answered bool
	// Ctx は取り消しの効く文脈（照合の記録は取り消されても行うが、判断点の起動は周の中断で止める）。
	Ctx context.Context
}

// childRoute は子の問いの振り分けの結果。Answered が真なら保留を作らない（Answers が、問いごとの答え）。偽のとき、Escalation はスーパーバイザーが上げた（または判断できなかった）
// ときの保留に残す値で、nil なら判断点を呼ばなかった・呼べなかった（印は NULL）。Reason は、呼べなかった理由（保留の問いの先頭に書く。無ければ空）。
type childRoute struct {
	Answered bool
	Answers  []SVAnswer
	// Note は、答えた手の添え書き（スーパーバイザーが書いた指示。無ければ空）。
	Note       string
	Escalation *HoldEscalation
	Reason     string
	// ExplainReason は、説明の対象の待ち（childRouteParams.Explain）で、監督役の説明を使わず用意した文にする理由（保存する文。無ければ空）。
	// 問いの先頭へ付ける Reason とは別（説明を作れなかったことは、問いの文を変えない）。
	ExplainReason string
	// ActionID は、任せられた人あてのゲートへの答え（childRouteParams.DelegateInputs が空でない）を pending で書いた対処の記録の ID
	// （Answered が真のときだけ。関門を解く契約のコマンドの結果で、呼び出し元が書き換える）。
	ActionID int64
}

// childRouteParams は、子の問いをスーパーバイザーへ回す共通の入口（routeChildQuestions）の入力。委譲の報告の問いと契約の判断待ちが共有する。
type childRouteParams struct {
	// Ctx は取り消しの効く文脈（判断点の起動は周の中断で止める）。
	Ctx         context.Context
	Decl        *AgentDeclaration
	Judgment    JudgmentInvoker
	CycleID     string
	Cycle       *JudgmentCycle
	ChallengeID int64
	TaskID      *int64
	// Question は判断点へ渡す問いの文。Questions は問いごとの文と選択肢（答えの検査に使う）。
	Question  string
	Questions []ChildQuestion
	// Prepare が非 nil なら、検査を通った答えを記録する前に呼ぶ。エラーを返したら、答えを委譲先へ返せないので、
	// 対処の記録を結果 failed で書き、固定の 1 行（supervisorAnswerNotReturnedHead）つきで上げる（答えは記録しない）。
	Prepare func(answers []SVAnswer) error
	// RunRecordDir は、契約の待ちで run_record_basis が真のとき、その待ちの実行の記録の場所（runRecordLocation の値。ワークスペースの根からの相対）。
	// 空でなければ、判断点の入力に区画「その待ちの実行の記録の場所」として渡し、答えの根拠の検査でその場所の下の通常のファイルを数える。
	RunRecordDir string
	// TargetBase は、問いを出した実行の対象のリポジトリの元のクローン（宣言の slots.base）。空でなければ、答えの根拠の検査でその下の通常のファイルを数える。
	TargetBase string
	// DelegateInputs が空でなければ、この待ちは任せられた人あてのゲートで、答えは任せられた入力の 1 つ・note 必須とする。
	// 答えは対処の記録を pending で書き（仮決めはまだ書かない）、書き換えは呼び出し元が関門を解いた結果で行う。
	DelegateInputs []string
	// Explain が非 nil なら、この待ちは説明の対象（答える者を限らない関門の待ち。S1）。監督役が上げるときに説明を書かせ、
	// 答えによる再開の上限に達していても、選べる手を「上げる」だけにして説明のために 1 回だけ判断点を呼ぶ。nil（委譲の報告の問い・任せられた人あての関門）は、
	// 上限に達したら判断点を呼ばない今の動きのまま。
	Explain *childExplainParams
	// Operation が 0 でなければ、この待ちは完了の課題の、承認済みの反映の操作（その内部の番号）の上げる依頼の検査の失敗の待ち。
	// 完了の課題でも入口を通し（進めてよいかは、その操作が承認済みで課題が完了のままか）、答えは pending で書き、対処の記録と作業ログに操作の ID を付ける。
	// 答えは、呼び出し元が上げる依頼へ返した結果で executed か rejected か failed に書き換える。
	Operation int64
	// OperationWait は、Operation の待ちの見分け（operationWaitToken）。空でなければ、対処の記録の作業ログ（supervise）の after へ
	// operation_wait として残し、この待ちを判断した事実を、時刻の前後に頼らずに読めるようにする。
	OperationWait string
}

// childExplainParams は、説明の対象の待ちの材料。
type childExplainParams struct {
	// Values は問いの選択肢の渡す値（並びの順）。OwnerText は関門の定義の文（表示名の元。無ければ nil）。
	Values    []string
	OwnerText *ContractOwnerText
	// RunRecordDir は、説明のために読む実行の記録の場所（空なら渡さない）。答えの根拠として認める範囲（run_record_basis）は広げない。
	RunRecordDir string
}

// supervisorAnswerNotReturnedHead は、スーパーバイザーが答えたが委譲先へ返せなかった保留の、問いの先頭に付ける固定の 1 行。
const supervisorAnswerNotReturnedHead = "スーパーバイザーの答えを、委譲先へ返せなかった。"

// routeQuestionsToSupervisor は結末 questions の報告をスーパーバイザーへ回すか決め、回すなら判断点を呼んで手を実行する。
// 回さないもの（判断点を呼ばない）: 宣言の supervisor が偽・「人に聞く種類」に当たる問いを 1 件でも含む報告・答えによる再開の上限に達した課題。
// 委譲の意思決定者が人でも、種類が「人に聞く種類」に当たらなければ回す。エラーはストアの失敗だけ。
func (s *Store) routeQuestionsToSupervisor(ctx context.Context, dc *delegationContext, report *DelegationReport, env *childQuestionEnv) (childRoute, error) {
	decl := env.In.AgentDecl
	if decl == nil || !decl.UsesSupervisor() || env.In.Judgment == nil || env.In.ConnDecl == nil ||
		childQuestionRuleEscalates(report.Questions, env.In.ConnDecl.HumanQuestionKinds) {
		return childRoute{}, nil
	}
	jctx := env.Ctx
	if jctx == nil {
		jctx = ctx
	}
	cid, ok := parseChallengeID(dc.Challenge.ID)
	if !ok {
		return childRoute{}, ErrValidation
	}
	questions := make([]ChildQuestion, len(report.Questions))
	for i, q := range report.Questions {
		questions[i] = ChildQuestion{Question: q.Text, Options: q.Options, Recommendation: q.Recommendation}
	}
	return s.routeChildQuestions(ctx, childRouteParams{
		Ctx: jctx, Decl: decl, Judgment: env.In.Judgment, CycleID: env.In.CycleID, Cycle: env.Cycle,
		ChallengeID: cid, TaskID: taskIDPtr(&dc.Task), Question: formatQuestionsHold(report), Questions: questions, TargetBase: dc.Repo.Slots.Base,
	})
}

// routeChildQuestions は、回すと決まった子の問い p をスーパーバイザーへ回す（判断点を 1 回呼び、手を実行する）。
// そのタスクを進めてよくないとき（述語は childQuestionTargetMayProceed）・答えによる再開の上限に達しているときは、判断点を呼ばない（Escalation なしの空の値）。
func (s *Store) routeChildQuestions(ctx context.Context, p childRouteParams) (childRoute, error) {
	jctx := p.Ctx
	if jctx == nil {
		jctx = ctx
	}
	if p.Operation != 0 {
		var may bool
		if err := classifyReadWriteErr(s.db.Read(jctx, func(tx *sql.Tx) error {
			ch, err := loadChallenge(jctx, tx, p.ChallengeID)
			if err != nil {
				return err
			}
			may, err = releaseWaitMayProceed(jctx, tx, ch, p.Operation)
			return err
		})); err != nil || !may {
			return childRoute{}, err
		}
	} else if may, err := s.taskMayProceedFor(jctx, p.ChallengeID, p.TaskID); err != nil || !may {
		return childRoute{}, err
	}
	// 答えによる再開の上限に達していれば、判断点を呼ばない（保留を作る入口が、問いの先頭に固定の 1 行を付ける）。
	reached, err := s.answerLimitReached(jctx, p.ChallengeID)
	if err != nil {
		return childRoute{}, err
	}
	if reached {
		if p.Explain == nil {
			return childRoute{}, nil
		}
		return s.routeLimitExplanation(ctx, jctx, p)
	}

	t := supervisorTarget{ChallengeID: p.ChallengeID, TaskID: p.TaskID, StopKind: StopKindChildQuestion, Question: p.Question}
	call, err := s.callChildQuestionJudgment(jctx, p, t, false)
	if err != nil {
		if errors.Is(err, ErrBudgetExceeded) {
			return childRoute{Reason: supervisorNotCalledText(NotStartedCycleBudget)}, nil
		}
		return childRoute{}, err
	}
	if call.NotStarted != nil {
		return childRoute{Reason: supervisorNotCalledText(call.NotStarted.Reason)}, nil
	}
	if call.Run.RateLimited {
		return childRoute{Reason: supervisorNotCalledText(NotStartedRateLimited)}, nil
	}
	req := supervisorHandRequest{CycleID: p.CycleID, Target: t, RunID: call.Run.RunID, Decl: p.Decl, Operation: p.Operation}
	if p.Operation != 0 && p.OperationWait != "" {
		req.LogExtra = map[string]any{operationWaitLogKey: p.OperationWait}
	}
	var out *SVOutput
	var bad string
	places := childBasisPlaces{RunRecordDir: p.RunRecordDir, TargetBase: p.TargetBase}
	if len(p.DelegateInputs) > 0 {
		out, bad = s.verifyDelegatedGateResult(jctx, call, p.Questions, places, p.DelegateInputs, isDelegatedMode(p.Decl))
	} else {
		out, bad = s.verifyChildQuestionResultIn(jctx, call, p.Questions, places, isDelegatedMode(p.Decl))
	}
	if bad != "" {
		id, err := s.recordSupervisorChildFailure(ctx, req, nil, bad)
		if err != nil {
			return childRoute{}, err
		}
		return childRoute{Escalation: &HoldEscalation{
			Findings: bad, Recommendation: "スーパーバイザーでは対処できなかった。オーナーが判断してください。", ActionID: id, FailedQuestion: true,
		}}, nil
	}
	req.Output = *out
	if out.Hand == HandAnswer {
		// 検査（checkChildAnswers）を通った出力は全部の問いに答えている。委譲先へは、値の並びで返す。
		answers, err := allAnswered(out.Answers)
		if err != nil {
			return childRoute{}, fmt.Errorf("%w: %w", ErrValidation, err)
		}
		if p.Prepare != nil {
			if perr := p.Prepare(answers); perr != nil {
				hand := HandAnswer
				reason := fmt.Sprintf("%s（%v）", supervisorAnswerNotReturnedHead, perr)
				id, err := s.recordSupervisorChildFailure(ctx, req, &hand, reason)
				if err != nil {
					return childRoute{}, err
				}
				return childRoute{Reason: supervisorAnswerNotReturnedHead, Escalation: &HoldEscalation{
					Findings: reason, Recommendation: "接続ツールへ答えを返せなかった。オーナーが判断してください。", ActionID: id,
				}}, nil
			}
		}
		record := s.recordSupervisorAnswer
		if len(p.DelegateInputs) > 0 || p.Operation != 0 {
			record = s.recordSupervisorGateAnswer
		}
		actionID, executed, err := record(ctx, req, p.Questions)
		if err != nil {
			return childRoute{}, err
		}
		if !executed {
			// 判断の間に課題が進行中でなくなった。答えを返さず、保留も作らない（保留を作る入口が、進行中でない課題には作らない）。
			return childRoute{}, nil
		}
		route := childRoute{Answered: true, Answers: answers, Note: strings.TrimSpace(out.Note)}
		if len(p.DelegateInputs) > 0 || p.Operation != 0 {
			route.ActionID = actionID
		}
		return route, nil
	}
	id, executed, err := s.recordSupervisorChildEscalate(ctx, req)
	if err != nil {
		return childRoute{}, err
	}
	if !executed {
		// 判断の間に課題が進行中でなくなった。保留は作れない（保留を作る入口が、進行中でない課題には作らない）ので、断りの記録だけを残す。
		return childRoute{}, nil
	}
	route := childRoute{Escalation: &HoldEscalation{Findings: out.Findings, Recommendation: out.Recommendation, ActionID: id}}
	if p.Explain != nil {
		route.Escalation.explanation, route.ExplainReason = explanationOfOutput(out, p.Explain)
	}
	return route, nil
}

// explanationOfOutput は、監督役が上げたときの出力 out の説明を検査する。使えれば説明を、使えなければ用意した文にする理由を返す。
func explanationOfOutput(out *SVOutput, ex *childExplainParams) (*SVExplanation, string) {
	if out.Explanation == nil {
		return nil, preparedReasonExplanationMissing
	}
	checked, why := checkSVExplanation(out.Explanation, ex.Values, ex.OwnerText)
	if checked == nil {
		return nil, fmt.Sprintf(preparedReasonExplanationRejected, why)
	}
	return checked, ""
}

// limitExplainCallDone は、この待ちのための説明だけの呼び出しをもう済ませているかを返す（読み取りだけ）。
// 「同じ課題・同じタスクで、最後に答えて再開した対処の記録の実行（run）より後に、この待ち（子の問い）のための判断点 SV の実行の記録がある」とき済み。
// 別の止まり方（委譲先の失敗の後の再開など）の対処の記録に結びついた SV の実行は、この待ちのためのものではないので数えない。
// 対処の記録を書く前に処理が落ちた・利用上限で起動しなかった場合も、実行の記録が残るので呼び直さない。成否は問わない。
func (s *Store) limitExplainCallDone(ctx context.Context, challengeID int64, taskID *int64) (bool, error) {
	var done bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var task any
		if taskID != nil {
			task = *taskID
		}
		return tx.QueryRowContext(ctx,
			`SELECT EXISTS (
			   SELECT 1 FROM run
			   WHERE judgment = ? AND challenge_id = ? AND task_id IS ?
			     AND id NOT IN (SELECT run_id FROM supervisor_action WHERE run_id IS NOT NULL AND stop_kind <> ?)
			     AND id > COALESCE((SELECT MAX(run_id) FROM supervisor_action
			                        WHERE challenge_id = ? AND stop_kind = ? AND hand = ? AND result = ?), 0))`,
			string(judgmentSV), challengeID, task, string(StopKindChildQuestion),
			challengeID, string(StopKindChildQuestion), string(HandAnswer), string(ActionExecuted)).Scan(&done)
	})
	return done, classifyReadWriteErr(err)
}

// routeLimitExplanation は、答えによる再開の上限に達した、説明の対象の待ちのために、説明だけを書かせて上げる。
// 選べる手は「上げる」だけで、答えが返っても受け付けない（委譲先へ渡さず、答えた回数に数えない。記録は「上げる」）。1 件につき 1 回までで、
// 呼べない・失敗・出力の不備・説明の検査の外れのどれでも、待たせずに用意した文で上げる（呼び直さない。連続の失敗にも数えない）。
func (s *Store) routeLimitExplanation(ctx, jctx context.Context, p childRouteParams) (childRoute, error) {
	done, err := s.limitExplainCallDone(jctx, p.ChallengeID, p.TaskID)
	if err != nil || done {
		return childRoute{ExplainReason: preparedReasonExplainDone}, err
	}
	t := supervisorTarget{ChallengeID: p.ChallengeID, TaskID: p.TaskID, StopKind: StopKindChildQuestion, Question: p.Question}
	call, err := s.callChildQuestionJudgment(jctx, p, t, true)
	if err != nil {
		if errors.Is(err, ErrBudgetExceeded) {
			return childRoute{ExplainReason: notCalledExplainReason(NotStartedCycleBudget)}, nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return childRoute{}, err
		}
		// 起動前の確認の失敗（実行ファイルが無いなど）でも、待たせずに用意した文で上げる。
		return childRoute{ExplainReason: preparedReasonSVFailed}, nil
	}
	if call.NotStarted != nil {
		return childRoute{ExplainReason: notCalledExplainReason(call.NotStarted.Reason)}, nil
	}
	if call.Run.RateLimited {
		return childRoute{ExplainReason: notCalledExplainReason(NotStartedRateLimited)}, nil
	}
	req := supervisorHandRequest{CycleID: p.CycleID, Target: t, RunID: call.Run.RunID, Decl: p.Decl}
	// 答える手が返っても受け付けないが、出力の不備にはしない（上げる手に直して記録する）。
	out, flaw := inspectSupervisorOutput(call.Run, []SupervisorHand{HandEscalate, HandAnswer})
	out, bad := s.finishSupervisorVerify(jctx, call, out, flaw)
	if bad != "" {
		id, err := s.recordSupervisorChildFailure(ctx, req, nil, bad)
		if err != nil {
			return childRoute{}, err
		}
		return childRoute{ExplainReason: preparedReasonSVFailed, Escalation: &HoldEscalation{
			Findings: bad, Recommendation: "スーパーバイザーでは説明を書けなかった。オーナーが判断してください。", ActionID: id,
		}}, nil
	}
	route := childRoute{}
	if out.Hand == HandAnswer {
		out = &SVOutput{
			Hand: HandEscalate, Findings: out.Findings + svToolCallsNote(call.Run.ToolCalls),
			Recommendation: "答えられる回数の上限に達したため、スーパーバイザーの答えは受け付けなかった。オーナーが判断してください。",
		}
		route.ExplainReason = preparedReasonAnswerNotAccepted
	}
	req.Output = *out
	id, executed, err := s.recordSupervisorChildEscalate(ctx, req)
	if err != nil {
		return childRoute{}, err
	}
	if !executed {
		return childRoute{}, nil
	}
	route.Escalation = &HoldEscalation{Findings: out.Findings, Recommendation: out.Recommendation, ActionID: id}
	if route.ExplainReason == "" {
		route.Escalation.explanation, route.ExplainReason = explanationOfOutput(out, p.Explain)
	}
	return route, nil
}

// notCalledExplainReason は、説明のために監督役を呼べなかった理由を、用意した文にした理由の文にする。
func notCalledExplainReason(reason NotStartedReason) string {
	return strings.TrimSuffix(supervisorNotCalledText(reason), "。") + "ため、用意した文を出しています"
}

// callChildQuestionJudgment は、保留を作る前の子の問い t について入力を組み立て、判断点 SV を 1 回呼ぶ。選べる手は answer と escalate。
// explainOnly が真（答えによる再開の上限に達した説明の対象の待ち）なら、選べる手は escalate だけで、説明だけを書かせる区画を足す。
func (s *Store) callChildQuestionJudgment(ctx context.Context, p childRouteParams, t supervisorTarget, explainOnly bool) (svCall, error) {
	offered := SupervisorHandsFor(StopKindChildQuestion)
	if explainOnly {
		offered = []SupervisorHand{HandEscalate}
	}
	sections, err := s.buildSupervisorSections(ctx, p.Decl, t, offered)
	if err != nil {
		return svCall{}, err
	}
	runRecordDir := p.RunRecordDir
	if explainOnly && p.Explain != nil && p.Explain.RunRecordDir != "" {
		runRecordDir = p.Explain.RunRecordDir
	}
	if runRecordDir != "" {
		// 実行の記録の中身の意味は、既存の区画「実行の記録」と混ぜない（別の区画にする）。
		sections = append(sections, JudgmentDataSection{Label: runRecordLocationSectionLabel, Content: runRecordDir})
	}
	if p.Explain != nil {
		sections = append(sections, JudgmentDataSection{Label: optionNamesSectionLabel, Content: optionNamesSection(p.Explain)})
	}
	if explainOnly {
		sections = append(sections, JudgmentDataSection{Label: explainOnlySectionLabel, Content: explainOnlySectionText})
	}
	sections = appendAutonomyModeSection(sections, p.Decl)
	return s.invokeSupervisorJudgment(ctx, p.Decl, p.Judgment, p.CycleID, p.Cycle, t.ChallengeID, t.TaskID, sections, offered)
}

// 説明の対象の待ちで判断点へ渡す区画の見出し（指示文 sv.md が同じ語で呼ぶ）。
const (
	optionNamesSectionLabel = "選択肢の表示名"
	explainOnlySectionLabel = "説明だけを書く呼び出し"
	explainOnlySectionText  = "答えられる回数の上限に達しているため、答えは受け付けない。選べる手は「上げる」だけで、人へ上げる説明を書く。"
)

// optionNamesSection は、区画「選択肢の表示名」の本文。選択肢の渡す値ごとに、画面に出る表示名（無ければ「表示名なし」）を 1 行ずつ書く。
func optionNamesSection(ex *childExplainParams) string {
	if len(ex.Values) == 0 {
		return "(選択肢なし)"
	}
	lines := make([]string, len(ex.Values))
	for i, v := range ex.Values {
		if svHasDisplayName(ex.OwnerText, v) {
			lines[i] = fmt.Sprintf("- 渡す値 %s: 表示名「%s」", v, ex.OwnerText.Options[v].Label)
		} else {
			lines[i] = fmt.Sprintf("- 渡す値 %s: 表示名なし（説明には、この値をそのまま書いてよい）", v)
		}
	}
	return strings.Join(lines, "\n")
}

// runRecordLocationSectionLabel は、run_record_basis が真の待ちで判断点へ渡す区画の見出し（指示文 sv.md が同じ語で呼ぶ）。
const runRecordLocationSectionLabel = "その待ちの実行の記録の場所"

// autonomyModeSectionLabel は、任せるモードのときだけ判断点へ渡す区画の見出し（指示文 sv.md が同じ語で呼ぶ）。中身は autonomyModeSectionDelegated。
const (
	autonomyModeSectionLabel     = "自走のモード"
	autonomyModeSectionDelegated = "任せる"
)

// isDelegatedMode は、宣言の効いているモードが任せる（delegated）か。宣言が無い（nil）ときは偽。
func isDelegatedMode(decl *AgentDeclaration) bool { return decl.Mode() == AutonomyDelegated }

// appendAutonomyModeSection は、モードが任せるときだけ、区画「自走のモード」を足す（標準・控えめでは入力を変えない）。
func appendAutonomyModeSection(sections []JudgmentDataSection, decl *AgentDeclaration) []JudgmentDataSection {
	if !isDelegatedMode(decl) {
		return sections
	}
	return append(sections, JudgmentDataSection{Label: autonomyModeSectionLabel, Content: autonomyModeSectionDelegated})
}

// formatChildQuestionHoldReason は、判断点を呼べなかった理由を、保留の問いの先頭へ付けた文にする。
func formatChildQuestionHoldReason(reason, question string) string {
	if strings.TrimSpace(reason) == "" {
		return question
	}
	return reason + "\n\n" + question
}

// childQuestionRuleEscalates は、スーパーバイザーを呼ばずに対応待ちにする問いの種類を含むか（親も代わりに決めない問い）。
func childQuestionRuleEscalates(qs []DelegationQuestion, declared []HumanQuestionKind) bool {
	for _, q := range qs {
		switch QuestionKind(q.Kind) {
		case QuestionKindProductPolicy, QuestionKindScope, QuestionKindSafetyTradeoff:
			return true
		}
		for _, k := range declared {
			if k.ID == q.Kind {
				return true
			}
		}
	}
	return false
}
