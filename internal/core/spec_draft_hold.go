package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

// このファイルは、下書きづくりの保留を作る口（理由・問いの文・選択肢を組み立てて、保留と記録を 1 つの書き込みで書く）を持つ。
// 起動の失敗・実行の終わり・行き止まりの検出は、どれもこの口を呼ぶ。

// 下書きづくりの保留の選択肢の識別の閉集合。
const (
	specDraftOptionAnswer  = "answer"
	specDraftOptionProceed = "proceed"
	specDraftOptionRetry   = "retry"
	specDraftOptionSkip    = "skip"
)

var specDraftOptionLabels = map[string]string{
	specDraftOptionAnswer:  "推奨のまま進める",
	specDraftOptionProceed: "いまの下書きで計画へ進む",
	specDraftOptionRetry:   "やり直す",
	specDraftOptionSkip:    "仕様の文書なしで計画する",
}

// specDraftAttemptLimitAnswerLabel は、回数の上限に達した後の保留の選択肢 answer の見出し。
const specDraftAttemptLimitAnswerLabel = "問いに答える"

// specDraftHoldTakesAnswers は、理由 reason・選択肢 opts の下書きづくりの保留が、問いごとの答えを受ける（画面で問いを読んで選べる）保留か。
// 問いの保留はすべて受ける。回数の上限の保留は、選択肢 answer を持つ（この変更の後に作られた）ものだけ。前からある上限の保留
// （proceed と skip だけ）と失敗の保留は受けない。
func specDraftHoldTakesAnswers(reason SpecDraftHoldReason, opts []HoldOption) bool {
	switch reason {
	case SpecDraftHoldQuestion:
		return true
	case SpecDraftHoldAttemptLimit:
		return slices.ContainsFunc(opts, func(o HoldOption) bool { return o.ID == specDraftOptionAnswer })
	}
	return false
}

// maxSpecStepSummaryRunes は、保留の問いの文に載せる、失敗したステップの要約の文字数の上限。
const maxSpecStepSummaryRunes = 500

// specStepSummaryElision は、上限を超えた要約の中ほどを省いた所に置く印。
const specStepSummaryElision = "…"

// truncateKeepingEnds は s を n 文字以内にする。超えるときは中ほどを省いて印を置き、先頭と末尾を残す
// （要約は末尾に結論〔例: 要る権限〕を書くことが多く、先頭だけを残すと結論が切れて見えないため）。
func truncateKeepingEnds(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	keep := n - utf8.RuneCountInString(specStepSummaryElision)
	if keep < 1 {
		// 印を置くと先頭も末尾も残らない上限では、先頭だけを切って返す。
		return string(r[:max(n, 0)])
	}
	head := keep - keep/2
	return string(r[:head]) + specStepSummaryElision + string(r[len(r)-keep/2:])
}

// specDraftHold は作る下書きづくりの保留の中身。
type specDraftHold struct {
	Reason SpecDraftHoldReason
	// Questions は残った問い。spec_question・spec_attempt_limit では 1 件以上、spec_failed では渡さない。記録の問いの一覧になる。
	Questions []SpecDraftQuestion
	// Detail は spec_failed の問いの文に書く失敗の内容（必須。ほかの理由では使わない）。
	Detail string
	// FailedStep は spec_failed の問いの文に書く、失敗か取り消しで終わった実行の最後のステップ（無ければ nil）。
	FailedStep *specDraftFailedStep
	// DraftExists は、下書きが通常のファイルとして在るか（spec_failed だけが使う）。保留を書く書き込みの前に確かめて渡す
	// （holdSpecDraft は自分で確かめる）。
	DraftExists bool
	// CountAttempt は、この実行を保留と同じ書き込みで回数に数える。記録を running にする前に開始が失敗したときに使う
	// （記録が pending のときだけ。running の記録は始めるときに数えてあるので、指定すると ErrValidation）。
	CountAttempt bool
	// AddAnswers は、保留と同じ書き込みで記録の答えの一覧へ足す答え（スーパーバイザーの答え）。足すだけで、前の要素は変えない。
	AddAnswers []SpecDraftAnswer
	// SupervisorAnswered は、スーパーバイザーが答えた問いの件数（spec_question の問いの文に書く。0 なら書かない）。
	SupervisorAnswered int
	// SupervisorNotCalled は、スーパーバイザーを呼べなかった理由の文（spec_question・spec_attempt_limit の問いの文に書く。空なら書かない）。
	// 上限が戻った後に自動では呼び直さないので、オーナーが問いを見て答える（必要ならスーパーバイザーを手で頼む）。
	SupervisorNotCalled string
	// RequestDocumentChange は、下書きづくりの前後で要求の文書が変わった（確かめられなかった）ときの内容（spec_failed だけが使う）。
	// あれば、保留と同じ書き込みで作業ログ request_document_changed を残す。
	RequestDocumentChange *requestDocumentChange
}

// specDraftFailedStep は実行の最後のステップ。どの値も接続ツールの出力で、Summary は LLM が書いた信頼できない文。
// 問いの文に表示するだけにする。
type specDraftFailedStep struct {
	// Step はステップの名前、Outcome は結果の語（無ければ空）。
	Step, Outcome string
	// Summary は facts のステップの要約。Outcome がステップ自身の失敗（failure）のときだけ表示する。
	Summary string
}

// lines は問いの文の、失敗したステップの行とステップの要約の行。
func (f specDraftFailedStep) lines() string {
	line := func(v string) string { return EscapeControl(oneLine(v), false) }
	outcome := line(f.Outcome)
	if outcome == "" {
		outcome = "-"
	}
	out := fmt.Sprintf("失敗したステップ: %s（結果 %s）", line(f.Step), outcome)
	// ほかの結果では、要約は前に終わったステップのもの。
	if summary := truncateKeepingEnds(line(f.Summary), maxSpecStepSummaryRunes); f.Outcome == flowOutcomeFailure && summary != "" {
		out += "\nステップの要約: " + summary
	}
	return out
}

// specDraftFileExists は、下書きの場所 path に通常のファイルが在るかを返す。場所の検査に落ちるものと確かめられないものは、無いとする。
func (s *Store) specDraftFileExists(path string) bool {
	resolved, err := resolveSpecPath(s.workspace, path)
	if err != nil {
		return false
	}
	info, err := os.Stat(resolved)
	return err == nil && info.Mode().IsRegular()
}

func (h specDraftHold) validate() error {
	if !slices.Contains(SpecDraftHoldReasonValues, h.Reason) {
		return fmt.Errorf("%w: spec draft hold reason %q", ErrValidation, h.Reason)
	}
	if h.Reason == SpecDraftHoldFailed {
		if len(h.Questions) > 0 || strings.TrimSpace(h.Detail) == "" {
			return fmt.Errorf("%w: %s needs a detail and takes no questions", ErrValidation, h.Reason)
		}
		return nil
	}
	if len(h.Questions) == 0 {
		return fmt.Errorf("%w: %s needs questions", ErrValidation, h.Reason)
	}
	for i, q := range h.Questions {
		if q.Recommended < 1 || q.Recommended > len(q.Options) {
			return fmt.Errorf("%w: recommended option of question %d is out of range", ErrValidation, i+1)
		}
	}
	return nil
}

// holdOptions は理由と実行した回数から、保留の選択肢を作る。どの理由にも skip がある。proceed は、下書きが無い失敗の保留にだけ無い。
func (h specDraftHold) holdOptions(attempts int) []HoldOption {
	var ids []string
	switch {
	case h.Reason == SpecDraftHoldAttemptLimit:
		// 上限に達した後に作る保留は、問いに答える（下書きは書き直さず計画へ進む）と、仕様の文書なしで計画する。proceed は出さない。
		ids = []string{specDraftOptionAnswer, specDraftOptionSkip}
	case h.Reason == SpecDraftHoldQuestion:
		ids = []string{specDraftOptionAnswer}
	case h.Reason == SpecDraftHoldFailed && attempts < SpecDraftMaxAttempts:
		ids = []string{specDraftOptionRetry}
	}
	if h.Reason != SpecDraftHoldFailed && h.Reason != SpecDraftHoldAttemptLimit || h.Reason == SpecDraftHoldFailed && h.DraftExists {
		ids = append(ids, specDraftOptionProceed)
	}
	if h.Reason != SpecDraftHoldAttemptLimit {
		ids = append(ids, specDraftOptionSkip)
	}
	opts := make([]HoldOption, len(ids))
	for i, id := range ids {
		label := specDraftOptionLabels[id]
		if h.Reason == SpecDraftHoldAttemptLimit && id == specDraftOptionAnswer {
			label = specDraftAttemptLimitAnswerLabel
		}
		opts[i] = HoldOption{ID: id, Label: label}
	}
	return opts
}

// question は保留の問いの文。path は下書きの場所。問いの一覧は書かない（記録の問いの一覧が出どころ。Qn は一覧の n 番目）。
func (h specDraftHold) question(path string, attempts int) string {
	switch h.Reason {
	case SpecDraftHoldFailed:
		out := fmt.Sprintf("仕様の下書きづくりが失敗しました（実行 %d 回）。", attempts)
		if h.DraftExists {
			out += "下書き: " + path
		}
		out += "\n\n" + strings.TrimSpace(h.Detail)
		if h.FailedStep != nil {
			out += "\n\n" + h.FailedStep.lines()
		}
		return out
	case SpecDraftHoldAttemptLimit:
		out := fmt.Sprintf("仕様の下書きづくりの回数の上限（%d 回）に達し、決めないと進まない問いが %d 件残りました。下書き: %s",
			SpecDraftMaxAttempts, len(h.Questions), path)
		if h.SupervisorNotCalled != "" {
			out += "\n" + h.SupervisorNotCalled
		}
		return out
	}
	out := fmt.Sprintf("仕様の下書きに、決めないと進まない問いが %d 件残りました。下書き: %s", len(h.Questions), path)
	if h.SupervisorAnswered > 0 {
		out += fmt.Sprintf("\nスーパーバイザーが %d 件に答えました。", h.SupervisorAnswered)
	}
	if h.SupervisorNotCalled != "" {
		out += "\n" + h.SupervisorNotCalled
	}
	return out
}

// errSpecDraftHoldNotEligible は、読み直した課題か記録が、下書きづくりの保留を作る対象でなかったことを表す内部の sentinel。
var errSpecDraftHoldNotEligible = errors.New("core: the spec draft can no longer be held")

// holdSpecDraft は runID を原因の実行として、課題を下書きづくりの保留で対応待ちにする（戻り先は分類済の、課題を止める保留）。
// 同じ書き込みで、記録を awaiting_owner にし、問いの一覧・保留・保留の理由を書く（答えは AddAnswers を足すだけ。回数は CountAttempt のときだけ 1 増やす）。
// 保留の選択肢と問いの文の回数は、書いた後の記録の回数。
// 作るのは、課題が分類済で、記録が pending か running のときだけ。それ以外は何も書かず held は偽。
// 止まり方は渡さないので、スーパーバイザー待ちにならない。呼び出し元の ctx の取り消しには従わない。
func (s *Store) holdSpecDraft(ctx context.Context, runID, challengeID string, h specDraftHold) (held bool, err error) {
	if err := h.validate(); err != nil {
		return false, err
	}
	if h.Reason == SpecDraftHoldFailed {
		if h.DraftExists, err = s.recordedSpecDraftExists(context.WithoutCancel(ctx), challengeID); err != nil {
			return false, err
		}
	}
	_, err = s.transitionAsInvoker(context.WithoutCancel(ctx), runID, challengeID, OpHold,
		func(ctx context.Context, tc *transitionCtx) error {
			return raiseSpecDraftHold(ctx, tc, h)
		})
	if errors.Is(err, errSpecDraftHoldNotEligible) || errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) {
		return false, nil
	}
	return err == nil, err
}

// recordedSpecDraftExists は、課題の記録の下書きの場所に通常のファイルが在るかを返す（記録が無ければ偽）。
func (s *Store) recordedSpecDraftExists(ctx context.Context, challengeID string) (bool, error) {
	cid, ok := parseChallengeID(challengeID)
	if !ok {
		return false, nil
	}
	var d *SpecDraft
	if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		d, err = loadSpecDraft(ctx, tx, cid)
		return err
	})); err != nil || d == nil {
		return false, err
	}
	return s.specDraftFileExists(d.Path), nil
}

// raiseSpecDraftHold は保留の行と記録を、保留へ進める遷移の書き込みの中で書く。
func raiseSpecDraftHold(ctx context.Context, tc *transitionCtx, h specDraftHold) error {
	if tc.current.Status != StatusClassified {
		return errSpecDraftHoldNotEligible
	}
	d, err := loadSpecDraft(ctx, tc.tx, tc.id)
	if err != nil {
		return err
	}
	if d == nil || (d.State != SpecDraftStatePending && d.State != SpecDraftStateRunning) {
		return errSpecDraftHoldNotEligible
	}
	attempts := d.Attempts
	if h.CountAttempt {
		if d.State != SpecDraftStatePending {
			return fmt.Errorf("%w: the attempt of a %s spec draft is already counted", ErrValidation, d.State)
		}
		attempts++
	}
	// 理由と回数の食い違いを断る: 問いの保留は答えて実行し直せるので上限の前だけ、回数の上限の保留は上限に達した後だけ。
	if (h.Reason == SpecDraftHoldQuestion && attempts >= SpecDraftMaxAttempts) ||
		(h.Reason == SpecDraftHoldAttemptLimit && attempts < SpecDraftMaxAttempts) {
		return fmt.Errorf("%w: spec draft hold reason %s does not match %d attempts", ErrValidation, h.Reason, attempts)
	}
	options := h.holdOptions(attempts)
	title := "仕様の下書きに残った問いにどう答えるか"
	switch h.Reason {
	case SpecDraftHoldAttemptLimit:
		title = "回数の上限に達した下書きをどう扱うか"
	case SpecDraftHoldFailed:
		title = "下書きづくりの失敗後にどう進めるか"
		if slices.ContainsFunc(options, func(o HoldOption) bool { return o.ID == specDraftOptionRetry }) {
			title = "下書きづくりをやり直すか"
		}
	}
	input := HoldOptionsInput{FallbackTitle: title, Options: options, Required: true}
	if h.Reason == SpecDraftHoldQuestion || h.Reason == SpecDraftHoldAttemptLimit {
		// 問いの保留と回数の上限の保留は、見出しと説明を、保留を作る同じ書き込みで残す（これが新しい見せ方の印）。
		// 失敗の保留には残さない。
		input.QuestionTitle = specDraftHoldHeading(h.Questions)
		input.prepared = h.preparedExplanation()
	}
	holdID, err := insertHoldWithOptions(ctx, tc, h.question(d.Path, attempts), HoldKindHuman, StatusClassified, nil, input)
	if err != nil {
		return err
	}
	if err := updateSpecDraft(ctx, tc.tx, tc.id, specDraftUpdate{State: SpecDraftStateAwaitingOwner, Attempts: attempts,
		Questions: h.Questions, Answers: append(slices.Clone(d.Answers), h.AddAnswers...), HoldRowID: &holdID, HoldReason: &h.Reason}, tc.now); err != nil {
		return err
	}
	if c := h.RequestDocumentChange; c != nil && tc.rec != nil {
		return tc.rec.record("challenge", tc.id, ActivityActionRequestDocumentChanged, c.Before, c.After)
	}
	return nil
}

// specDraftHoldHeading は、残った問いから行の見出しを作る。問いが 1 件ならその題名、2 件以上なら「<1 件目の題名>（ほか N-1 問）」。
// 1 件目の題名が無いときは nil（代わりの固定の題名になる）。60 字を超える見出しは、保存の入口の検査（NormalizeQuestionTitle）が
// 退け、同じく固定の題名になる。作るのは保留を作るときの 1 回だけ。
func specDraftHoldHeading(qs []SpecDraftQuestion) any {
	if len(qs) == 0 || qs[0].Title == "" {
		return nil
	}
	if len(qs) == 1 {
		return qs[0].Title
	}
	return fmt.Sprintf("%s（ほか%d問）", qs[0].Title, len(qs)-1)
}

// specDraftOptionEffects は、問いの保留の選択肢ごとの「選ぶとどうなるか」（保存する説明の文。選択肢の見出しと識別は変えない）。
var specDraftOptionEffects = map[string]string{
	specDraftOptionAnswer:  "問いに、おすすめのとおり答えます。答えを入れて仕様の下書きを書き直し、計画へ進みます",
	specDraftOptionProceed: "問いには答えず、いまの下書きのまま計画へ進みます。問いは決まらないまま残ります",
	specDraftOptionSkip:    "仕様の文書を使わずに、計画を作ります",
}

// preparedExplanation は、問いの保留に保存する説明の材料（何が起きたかと、選択肢ごとの選ぶとどうなるか）。
func (h specDraftHold) preparedExplanation() *preparedExplanationInput {
	if h.Reason == SpecDraftHoldAttemptLimit {
		happened := fmt.Sprintf("下書きづくりの回数の上限に達しました。次の %d 件に答えると、いまの下書きと答えを合わせて計画へ進みます。下書きは書き直しません。", len(h.Questions))
		return &preparedExplanationInput{SpecDraft: &specDraftExplanationInput{Happened: happened, Effects: specDraftLimitOptionEffects}}
	}
	happened := fmt.Sprintf("仕様の下書きに、あなたに決めてほしい点が %d 件残りました。", len(h.Questions))
	if h.SupervisorAnswered > 0 {
		happened += fmt.Sprintf("ほかの %d 件は AI が決めました。課題の詳細の「AI が決めたこと」で読めます。", h.SupervisorAnswered)
	}
	return &preparedExplanationInput{SpecDraft: &specDraftExplanationInput{Happened: happened, Effects: specDraftOptionEffects}}
}

// specDraftLimitOptionEffects は、回数の上限に達した後の保留の選択肢ごとの「選ぶとどうなるか」。下書きは書き直さない。
var specDraftLimitOptionEffects = map[string]string{
	specDraftOptionAnswer: "問いに、選んだ答え（選ばなければおすすめ）のとおり答えます。下書きは書き直さず、いまの下書きと答えを合わせて計画へ進みます",
	specDraftOptionSkip:   "仕様の文書を使わずに、計画を作ります",
}
