package core

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// このファイルはスーパーバイザーの判断点の出力の検査（区切り S4b-2）。実行の結果と出力の JSON から、手を実行してよいかを決める。
// ストアは読み書きしない（出力の不備の run を失敗に数える書き込みは、呼び出し元の verifySupervisorResult が行う）。

// supervisorFailedQuestionHead は、判断できなかった保留（対処の記録の結果が failed）の問いの先頭に付ける固定の 1 行。
const supervisorFailedQuestionHead = "スーパーバイザーが判断できなかった。"

// svOutputFlaw は判断点の結果が手を実行できる形でないことの理由。
type svOutputFlaw struct {
	// Reason は対処の記録・保留へ残す理由の文。
	Reason string
	// BadOutput は、判断点の実行は成功で終わったが出力に不備があった（run を失敗に数える対象）ことを表す。
	BadOutput bool
}

// inspectSupervisorOutput は判断点の実行の結果 run を検査する。手を実行してよい出力なら out を返し、
// 不備（実行が成功で終わらなかった・出力の形・必須の項目・閉じた一覧の外の手・選べる手の外の手・選択肢の件数と見出し）があれば flaw を返す。
func inspectSupervisorOutput(run *RunJudgmentResult, offered []SupervisorHand) (out *SVOutput, flaw *svOutputFlaw) {
	if run.Result != RunResultSucceeded {
		return nil, &svOutputFlaw{Reason: fmt.Sprintf("スーパーバイザーの判断点の実行が成功で終わらなかった（%s）", run.Result)}
	}
	parsed, err := ParseSVOutput(run.StructuredOutput, offered)
	if err != nil {
		return nil, &svOutputFlaw{Reason: fmt.Sprintf("スーパーバイザーの出力に不備があった（%v）", err), BadOutput: true}
	}
	if parsed.Hand == HandEscalate {
		// オーナーへ上げる調べたことにだけ足す（ほかの手の findings は、委譲先へ返す回答の文にも入るため）。
		parsed.Findings += svToolCallsNote(run.ToolCalls)
	}
	return parsed, nil
}

// svToolCallsNote は、実行基盤が数えた道具の呼び出しを、調べたこと（findings）の末尾へ足す 1 段落にする。判断点が「道具が使えなかった」と
// 書いても、実際に何を呼んだかが記録に残り、調べずに上げたのか、呼んで失敗したのかを、あとから区別できる。数えない基盤（nil）では空。
func svToolCallsNote(t *JudgmentToolCalls) string {
	if t == nil {
		return ""
	}
	return fmt.Sprintf("\n\n【実行基盤の計測】判断点が呼んだ道具: コマンドの実行 %d 件・それ以外 %d 件（失敗 %d 件。拒否を含む。うち拒否 %d 件）。", t.Commands, t.Other, t.Failed, t.Declined)
}

// inspectPlanApprovalOutput は計画の承認の出番（止まり方 plan_approval）への判断点の実行の結果を検査する。inspectSupervisorOutput の検査に加え、
// 計画の承認だけの規則（checkPlanApprovalOutput）を確かめる。不備は BadOutput の flaw。
func inspectPlanApprovalOutput(run *RunJudgmentResult, offered []SupervisorHand) (*SVOutput, *svOutputFlaw) {
	out, flaw := inspectSupervisorOutput(run, offered)
	if flaw != nil {
		return nil, flaw
	}
	if err := checkPlanApprovalOutput(out); err != nil {
		return nil, &svOutputFlaw{Reason: fmt.Sprintf("スーパーバイザーの出力に不備があった（%v）", err), BadOutput: true}
	}
	return out, nil
}

// ChildQuestion は子の問い 1 件（スーパーバイザーが答える対象）。Options は選択肢の見出し（選択肢がある問いだけ。無ければ空）。
type ChildQuestion struct {
	Question string
	Options  []string
	// Recommendation は問いを出した側の推奨（委譲の報告の問いの recommendation）。無ければ nil。値を入れるのは routeQuestionsToSupervisor だけで、
	// 契約の待ち・任せられたゲート・review-continue の問いは nil のまま（推奨と同じ答えの決まりが当たらない）。
	Recommendation *string
}

// childAnswerMatchesRecommendation は、子の問い q への答え answer が、問いを出した側の推奨と同じかを返す（C-162 S2）。
// 推奨が無い（nil）・空（空白だけを含む）の問いは同じとしない。答えと推奨のそれぞれの前後の空白を除いた文字列の完全一致だけで照らす
// （大文字・小文字・中の空白・句読点の違いは別の答え。同じとみなす幅は広げない）。
func childAnswerMatchesRecommendation(q ChildQuestion, answer string) bool {
	if q.Recommendation == nil {
		return false
	}
	r := strings.TrimSpace(*q.Recommendation)
	return r != "" && strings.TrimSpace(answer) == r
}

// specAnswerChoice は、下書きの問い q への答え a が選んだ選択肢の番号（1 始まり）を返す。番号（choice）を持てばその値、持たなければ
// 見出しが答えの文と完全に一致する最初の選択肢の位置。どちらも無ければ 0。
func specAnswerChoice(q SpecDraftQuestion, a *SVAnswer) int {
	if a == nil {
		return 0
	}
	if a.Choice != nil {
		return *a.Choice
	}
	return slices.IndexFunc(q.Options, func(o SpecDraftOption) bool { return o.Label == a.Answer }) + 1
}

// specAnswerMatchesRecommendation は、下書きの問い q への答え a の選択肢の番号が、問いの推奨 recommended と同じかを返す（C-162 S2）。
// 推奨の番号が 1 未満（推奨なし）のときは同じとしない。
func specAnswerMatchesRecommendation(q SpecDraftQuestion, a *SVAnswer) bool {
	return q.Recommended >= 1 && specAnswerChoice(q, a) == q.Recommended
}

// inspectChildQuestionOutput は子の問い（止まり方 child_question）への判断点の実行の結果を検査する。inspectSupervisorOutput の検査に加え、
// 手が answer のとき、答えの件数が問いの数と合うこと・全部の問いに答えていること（null の要素が無い）・選択肢がある問いの答えが選択肢の見出しのどれかであること・
// 問いごとに根拠として数えられる basis が 1 件以上あること（root はワークスペースの根）を確かめる。不備は BadOutput の flaw。
func inspectChildQuestionOutput(run *RunJudgmentResult, offered []SupervisorHand, questions []ChildQuestion, root string) (*SVOutput, *svOutputFlaw) {
	return inspectChildQuestionOutputIn(run, offered, questions, root, childBasisPlaces{}, false)
}

// inspectChildQuestionOutputIn は inspectChildQuestionOutput に、places の場所（その待ちの実行の記録の場所・対象のリポジトリの元のクローン）の
// 下の通常のファイルも根拠として数える版。
// delegated が真（任せるモード）のときは、推奨と同じ答え（childAnswerMatchesRecommendation）の問いに限り、根拠の件数の検査を外す。
func inspectChildQuestionOutputIn(run *RunJudgmentResult, offered []SupervisorHand, questions []ChildQuestion, root string, places childBasisPlaces, delegated bool) (*SVOutput, *svOutputFlaw) {
	out, flaw := inspectSupervisorOutput(run, offered)
	if flaw != nil || out.Hand != HandAnswer {
		return out, flaw
	}
	if err := checkChildAnswers(out.Answers, questions, root, places, delegated); err != nil {
		return nil, &svOutputFlaw{Reason: fmt.Sprintf("スーパーバイザーの答えに不備があった（%v）", err), BadOutput: true}
	}
	return out, nil
}

// allAnswered は、問いごとの答え answers が全部ある（null の要素が無い）ときに、その値の並びを返す。委譲先の問いは、一部の問いにだけ答えられない。
func allAnswered(answers []*SVAnswer) ([]SVAnswer, error) {
	out := make([]SVAnswer, len(answers))
	for i, a := range answers {
		if a == nil {
			return nil, fmt.Errorf("問い %d に答えていない（委譲先の問いは、全部に答えるか全部上げる）", i+1)
		}
		out[i] = *a
	}
	return out, nil
}

// checkChildAnswers は答え answers が問い questions に対して成り立つかを確かめる。
// delegated が真（任せるモード）で、答えが問いの推奨と同じ（childAnswerMatchesRecommendation）なら、その問いの根拠の件数の検査だけを外す
// （件数・全部に答えること・選択肢の見出しの検査は残す）。
func checkChildAnswers(answers []*SVAnswer, questions []ChildQuestion, root string, places childBasisPlaces, delegated bool) error {
	if len(answers) != len(questions) {
		return fmt.Errorf("答えの件数 %d が問いの数 %d と合わない", len(answers), len(questions))
	}
	all, err := allAnswered(answers)
	if err != nil {
		return err
	}
	for i, a := range all {
		q := questions[i]
		if len(q.Options) > 0 {
			found := false
			for _, o := range q.Options {
				if o == a.Answer {
					found = true
				}
			}
			if !found {
				return fmt.Errorf("問い %d の答え %q が選択肢にない", i+1, a.Answer)
			}
		}
		if delegated && childAnswerMatchesRecommendation(q, a.Answer) {
			continue
		}
		if countableBasisIn(root, places, a.Basis) == 0 {
			return fmt.Errorf("問い %d に、根拠として数えられる場所（ワークスペースの中の通常のファイル。対象のリポジトリの元のクローンを除き .flywheel/ の下は数えない）がない", i+1)
		}
	}
	return nil
}

// checkDelegatedGateAnswer は、任せられた人あてのゲートへの答え out（手は answer。件数と根拠は checkChildAnswers が見る）が、
// 任せられた入力（delegateInputs）の 1 つで、添え書き（note）が空でないことを確かめる。abort のような任せていない入力は不正。
func checkDelegatedGateAnswer(out *SVOutput, delegateInputs []string) error {
	if len(out.Answers) != 1 || out.Answers[0] == nil {
		return fmt.Errorf("関門への答えはちょうど 1 件（答えの件数 %d）", len(out.Answers))
	}
	if !slices.Contains(delegateInputs, out.Answers[0].Answer) {
		return fmt.Errorf("答え %q は、任せられた入力（%s）にない", out.Answers[0].Answer, strings.Join(delegateInputs, "・"))
	}
	if strings.TrimSpace(out.Note) == "" {
		return errors.New("関門の添え書き（note）が空（添え書きは修正のステップへ渡す指示になる）")
	}
	return nil
}

// prefixSupervisorFailedQuestion は問いの先頭へ固定の 1 行を付ける（すでに付いていれば付けない）。
func prefixSupervisorFailedQuestion(question string) string {
	if strings.HasPrefix(question, supervisorFailedQuestionHead+"\n") {
		return question
	}
	return supervisorFailedQuestionHead + "\n" + question
}
