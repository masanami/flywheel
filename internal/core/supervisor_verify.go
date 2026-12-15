package core

import (
	"context"
	"fmt"
)

// このファイルはスーパーバイザーの段の「結果を確かめる」部分。判断点の出力を検査し、手を実行できる形かを返す（検査は supervisor_output.go）。

// verifySupervisorResult は判断点の呼び出しの結果を確かめる。手を実行してよい出力なら out を返し、
// 不備があれば理由（bad）を返す（手を実行しない）。検査: 実行が成功で終わったこと・出力の形と必須の項目・
// 返ってきた手が入力に渡した選べる手の一覧にあること・選択肢の決まり。出力の不備の run は、失敗に数える。
func (s *Store) verifySupervisorResult(ctx context.Context, call svCall) (out *SVOutput, bad string) {
	out, flaw := inspectSupervisorOutput(call.Run, call.Offered)
	return s.finishSupervisorVerify(ctx, call, out, flaw)
}

// verifyPlanApprovalResult は計画の承認の出番への判断点の呼び出しの結果を確かめる（検査は inspectPlanApprovalOutput）。
// 不備があれば、手を実行せず（承認せず）理由を返す。出力の不備の run は、失敗に数える。
func (s *Store) verifyPlanApprovalResult(ctx context.Context, call svCall) (out *SVOutput, bad string) {
	out, flaw := inspectPlanApprovalOutput(call.Run, call.Offered)
	return s.finishSupervisorVerify(ctx, call, out, flaw)
}

// verifyChildQuestionResult は子の問いへの判断点の呼び出しの結果を確かめる（検査は inspectChildQuestionOutput）。
// 不備（答えの件数・選択肢・根拠を含む）があれば、手を実行せず（委譲先へ答えを返さず）理由を返す。
func (s *Store) verifyChildQuestionResult(ctx context.Context, call svCall, questions []ChildQuestion) (out *SVOutput, bad string) {
	return s.verifyChildQuestionResultIn(ctx, call, questions, "", false)
}

// verifyChildQuestionResultIn は verifyChildQuestionResult に、その待ちの実行の記録の場所 runRecordDir（空なら無し）の下のファイルも根拠として数える版。
// delegated が真（任せるモード）なら、推奨と同じ答えの問いの根拠の件数の検査を外す。
func (s *Store) verifyChildQuestionResultIn(ctx context.Context, call svCall, questions []ChildQuestion, runRecordDir string, delegated bool) (out *SVOutput, bad string) {
	out, flaw := inspectChildQuestionOutputIn(call.Run, call.Offered, questions, s.workspace, runRecordDir, delegated)
	return s.finishSupervisorVerify(ctx, call, out, flaw)
}

// verifyDelegatedGateResult は、任せられた人あてのゲートの待ちへの判断点の実行の結果を検査する。子の問いの検査（verifyChildQuestionResultIn）に加え、
// 手が answer のとき、答えが任せられた入力（delegateInputs。abort は含まれない）の 1 つで、添え書き（note）が空でないことを確かめる。
func (s *Store) verifyDelegatedGateResult(ctx context.Context, call svCall, questions []ChildQuestion, runRecordDir string, delegateInputs []string, delegated bool) (*SVOutput, string) {
	out, flaw := inspectChildQuestionOutputIn(call.Run, call.Offered, questions, s.workspace, runRecordDir, delegated)
	if flaw == nil && out.Hand == HandAnswer {
		if err := checkDelegatedGateAnswer(out, delegateInputs); err != nil {
			out, flaw = nil, &svOutputFlaw{Reason: fmt.Sprintf("スーパーバイザーの答えに不備があった（%v）", err), BadOutput: true}
		}
	}
	return s.finishSupervisorVerify(ctx, call, out, flaw)
}

func (s *Store) finishSupervisorVerify(ctx context.Context, call svCall, out *SVOutput, flaw *svOutputFlaw) (*SVOutput, string) {
	if flaw == nil {
		return out, ""
	}
	if flaw.BadOutput {
		// 出力の不備の run は、連続の失敗に数える（成功のままにしない）。記録の失敗は、不備の理由を優先して握りつぶさない。
		if invErr := s.invalidateRunOutput(ctx, call.Run.RunID); invErr != nil {
			return nil, fmt.Sprintf("%s。失敗の記録にも失敗した（%v）", flaw.Reason, invErr)
		}
	}
	return nil, flaw.Reason
}
