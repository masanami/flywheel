package core

// このファイルは、スーパーバイザーのその場の対処（区切り S4b-2）が使う閉じた一覧を 1 か所に置く:
// 止まり方・手・対処の結果・断りの理由・保留の処理の状態、と「止まり方ごとに選べる手」の表。
// 止まり方 child_question と手 answer（委譲先の問いに答える。区切り S4b-3）もここに置く。
// 止まり方 spec_question（下書きの問い。区切り S2b-2）と spec_attempt_limit（下書きづくりの回数の上限。区切り S2b-3）は、
// 判断点の入力・選べる手の表・対処の記録に使い、保留には渡さない。
// 止まり方 plan_approval（任せるモードの計画の承認。supervisor_plan_approval.go）も、spec_question と同じく保留には渡さない。

// StopKind は保留を作る呼び出し元が渡す、スーパーバイザーを呼ぶきっかけの種類（止まり方）。保留の理由から導かない。
type StopKind string

// StopKind の 13 値。
const (
	// StopKindVerifyUncertain は、完了の検証・タスクの検証が「判断できない」を返した。
	StopKindVerifyUncertain StopKind = "verify_uncertain"
	// StopKindArtifactMissing は、委譲の報告の照合で成果物が見つからない。
	StopKindArtifactMissing StopKind = "artifact_missing"
	// StopKindDelegateStopped は、委譲先の実行が失敗・中止で終わった、または委譲の連続の失敗が上限に達した。
	StopKindDelegateStopped StopKind = "delegate_stopped"
	// StopKindFactsUnmet は、委譲先が返す値が宣言の求める値を満たさないレビュー待ちが続いた。
	StopKindFactsUnmet StopKind = "facts_unmet"
	// StopKindReworkLimit は、差し戻し・タスクの検証の連続の「満たしていない」が上限に達した。
	StopKindReworkLimit StopKind = "rework_limit"
	// StopKindChecksFailed は、検証した中身の確かめに失敗がある。
	StopKindChecksFailed StopKind = "checks_failed"
	// StopKindJudgmentFailed は、判断点の失敗・不正な出力が連続の上限に達した。
	StopKindJudgmentFailed StopKind = "judgment_failed"
	// StopKindIntakeUnverified は、統合先を使う課題で、タスクの成果を受け取れない。
	StopKindIntakeUnverified StopKind = "intake_unverified"
	// StopKindUpstreamUnreadable は、「入れてよい」を返した後、上流を読めない回りが続いた。
	StopKindUpstreamUnreadable StopKind = "upstream_unreadable"
	// StopKindChildQuestion は、委譲先からの問い（保留を作る前に、スーパーバイザーが答えるか上げるかを決める）。
	StopKindChildQuestion StopKind = "child_question"
	// StopKindSpecQuestion は、下書きづくりで残った問い（下書きの問い）。下書きづくりの保留には渡さない（保留はスーパーバイザー待ちにしない）。
	StopKindSpecQuestion StopKind = "spec_question"
	// StopKindSpecAttemptLimit は、下書きづくりの回数の上限に達して、問いが残った（保留の理由 spec_attempt_limit と同じ値）。
	// 下書きづくりの保留には渡さない。
	StopKindSpecAttemptLimit StopKind = "spec_attempt_limit"
	// StopKindPlanApproval は、任せるモードで、計画の承認待ちの計画（S・M・L・枠内）をスーパーバイザーが読んで承認するか、オーナーへ上げるかを決める出番。
	// 保留を作らず、保留には渡さない。対処の記録は課題と計画の版を持つ（hold_id・task_id は null）。
	StopKindPlanApproval StopKind = "plan_approval"
)

var stopKindValues = []StopKind{
	StopKindVerifyUncertain, StopKindArtifactMissing, StopKindDelegateStopped, StopKindFactsUnmet, StopKindReworkLimit,
	StopKindChecksFailed, StopKindJudgmentFailed, StopKindIntakeUnverified, StopKindUpstreamUnreadable,
	StopKindChildQuestion, StopKindSpecQuestion, StopKindSpecAttemptLimit, StopKindPlanApproval,
}

// StopKindValues は止まり方の閉集合を定義の順に返す（写し）。
func StopKindValues() []StopKind { return append([]StopKind(nil), stopKindValues...) }

// ParseStopKind は s を止まり方として解釈する。完全一致のみ受理する。
func ParseStopKind(s string) (StopKind, bool) {
	for _, v := range stopKindValues {
		if string(v) == s {
			return v, true
		}
	}
	return "", false
}

// SupervisorHand はスーパーバイザーが選ぶ手。
type SupervisorHand string

// SupervisorHand の 10 値。
const (
	// HandReverify は、調べた結果を添えて検証（受け取り）をやり直す。
	HandReverify SupervisorHand = "reverify"
	// HandSendBack は、添え書きを付けて委譲先へ差し戻す。
	HandSendBack SupervisorHand = "send_back"
	// HandRetry は、同じ入力でやり直す。
	HandRetry SupervisorHand = "retry"
	// HandSplitFollowup は、残った条件をフォローアップへ回して、ほかの条件で判定する。
	HandSplitFollowup SupervisorHand = "split_followup"
	// HandReplan は、計画を作り直す。
	HandReplan SupervisorHand = "replan"
	// HandDefer は、このサイクルでは見送る。
	HandDefer SupervisorHand = "defer"
	// HandEscalate は、調べた内容と推奨を付けて、オーナーへ上げる。
	HandEscalate SupervisorHand = "escalate"
	// HandAnswer は、根拠を示して、委譲先の問い（子の問い）・下書きの問いに答える。保留を閉じる手ではない。
	HandAnswer SupervisorHand = "answer"
	// HandProceed は、回数の上限に達した下書きの問いのどれもが、作る物の振る舞いも範囲も変えないとき、いまの下書きのまま計画へ進む（保留を作らない）。
	HandProceed SupervisorHand = "proceed"
	// HandApprovePlan は、計画の承認の出番（止まり方 plan_approval）だけで選べる。計画を読み、範囲・完了条件・予算に収まるとき、仮決めで計画を承認する。
	HandApprovePlan SupervisorHand = "approve_plan"
)

var supervisorHandValues = []SupervisorHand{
	HandReverify, HandSendBack, HandRetry, HandSplitFollowup, HandReplan, HandDefer, HandEscalate, HandAnswer, HandProceed, HandApprovePlan,
}

// SupervisorHandValues は手の閉集合を定義の順に返す（写し）。
func SupervisorHandValues() []SupervisorHand {
	return append([]SupervisorHand(nil), supervisorHandValues...)
}

// ParseSupervisorHand は s を手として解釈する。完全一致のみ受理する。
func ParseSupervisorHand(s string) (SupervisorHand, bool) {
	for _, v := range supervisorHandValues {
		if string(v) == s {
			return v, true
		}
	}
	return "", false
}

// SupervisorActionResult は対処（スーパーバイザーの判断 1 回と、core がその手を実行した結果）の結果。
type SupervisorActionResult string

// SupervisorActionResult の 4 値。
const (
	// ActionExecuted は、手を実行した。
	ActionExecuted SupervisorActionResult = "executed"
	// ActionFailed は、判断できなかった・出力に不備があった・手を実行できなかった。
	ActionFailed SupervisorActionResult = "failed"
	// ActionRejected は、実行の直前に状態が変わっていて、手を実行しなかった（理由は SupervisorRejectReason）。
	ActionRejected SupervisorActionResult = "rejected"
	// ActionPending は、答えが core の検査を通り、契約のコマンド（flow approve --supervisor-action）で関門を解く途中の値。
	// 口の結果で executed（関門を解いた）・rejected（口が断った）・failed（コマンドの失敗）へ書き換える。この値のまま残った記録は
	// 答えによる再開の数えに入らず、仮決めも持たない。
	ActionPending SupervisorActionResult = "pending"
)

var supervisorActionResultValues = []SupervisorActionResult{ActionExecuted, ActionFailed, ActionRejected, ActionPending}

// SupervisorActionResultValues は対処の結果の閉集合を定義の順に返す（写し）。
func SupervisorActionResultValues() []SupervisorActionResult {
	return append([]SupervisorActionResult(nil), supervisorActionResultValues...)
}

// SupervisorRejectReason は、対処の結果が rejected のときの断りの理由。
type SupervisorRejectReason string

// SupervisorRejectReason の 2 値。
const (
	// RejectStateChanged は、保留の直前の状態・課題の状態・契約の実行など、手を実行できる状態でなくなっていた。
	RejectStateChanged SupervisorRejectReason = "state_changed"
	// RejectOwnerAnswered は、判断の間にオーナーが保留へ回答していた。
	RejectOwnerAnswered SupervisorRejectReason = "owner_answered"
)

var supervisorRejectReasonValues = []SupervisorRejectReason{RejectStateChanged, RejectOwnerAnswered}

// SupervisorRejectReasonValues は断りの理由の閉集合を定義の順に返す（写し）。
func SupervisorRejectReasonValues() []SupervisorRejectReason {
	return append([]SupervisorRejectReason(nil), supervisorRejectReasonValues...)
}

// SupervisorState は保留の supervisor_state（スーパーバイザーの処理の状態）。NULL（SupervisorStateNone）は
// 対象にしない保留。
type SupervisorState string

// SupervisorState の値。
const (
	// SupervisorStateNone は対象にしない保留（列は NULL）。
	SupervisorStateNone SupervisorState = ""
	// SupervisorStatePending は、スーパーバイザー待ち。
	SupervisorStatePending SupervisorState = "pending"
	// SupervisorStateHandled は、手を打って閉じた。
	SupervisorStateHandled SupervisorState = "handled"
	// SupervisorStateEscalated は、オーナーへ上げた。
	SupervisorStateEscalated SupervisorState = "escalated"
)

var supervisorStateValues = []SupervisorState{SupervisorStatePending, SupervisorStateHandled, SupervisorStateEscalated}

// SupervisorStateValues は supervisor_state の閉集合（NULL を除く 3 値）を定義の順に返す（写し）。
func SupervisorStateValues() []SupervisorState {
	return append([]SupervisorState(nil), supervisorStateValues...)
}

// supervisorHandsByStopKind は止まり方ごとに選べる手の表（設計の「止まり方ごとに選べる手」）。
// 各値の並びは手の一覧（supervisorHandValues）の順。ここから、いまの状態で実行できない手を core が外して判断点へ渡す。
var supervisorHandsByStopKind = map[StopKind][]SupervisorHand{
	StopKindVerifyUncertain:    {HandReverify, HandSendBack, HandSplitFollowup, HandReplan, HandDefer, HandEscalate},
	StopKindArtifactMissing:    {HandReverify, HandRetry, HandDefer, HandEscalate},
	StopKindDelegateStopped:    {HandRetry, HandReplan, HandDefer, HandEscalate},
	StopKindFactsUnmet:         {HandSendBack, HandEscalate},
	StopKindChecksFailed:       {HandSendBack, HandEscalate},
	StopKindReworkLimit:        {HandSendBack, HandReplan, HandEscalate},
	StopKindJudgmentFailed:     {HandRetry, HandEscalate},
	StopKindIntakeUnverified:   {HandReverify, HandDefer, HandEscalate},
	StopKindUpstreamUnreadable: {HandDefer, HandEscalate},
	StopKindChildQuestion:      {HandAnswer, HandEscalate},
	StopKindSpecQuestion:       {HandAnswer, HandEscalate},
	// 回数の上限では、答えを下書きへ入れる次の実行が無いので、answer は選べない。proceed は、この止まり方だけで選べる。
	StopKindSpecAttemptLimit: {HandProceed, HandEscalate},
	// 計画の承認の出番。承認するか、上げるかの 2 つだけ。approve_plan は、この止まり方だけで選べる。
	StopKindPlanApproval: {HandApprovePlan, HandEscalate},
}

// SupervisorHandsFor は止まり方 k で選べる手を返す（写し）。k が閉集合の外なら nil。
func SupervisorHandsFor(k StopKind) []SupervisorHand {
	return append([]SupervisorHand(nil), supervisorHandsByStopKind[k]...)
}

// supervisorHandAllowed は手 h が止まり方 k で選べる手かを返す。
func supervisorHandAllowed(k StopKind, h SupervisorHand) bool {
	for _, v := range supervisorHandsByStopKind[k] {
		if v == h {
			return true
		}
	}
	return false
}

// supervisorActorName は、スーパーバイザーが保留を閉じたときの回答した者（hold.answered_by）。
// オーナーの回答（本人確認つき）と区別する。
const supervisorActorName = "supervisor"
