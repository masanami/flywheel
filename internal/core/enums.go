package core

import "strings"

// このファイルは docs/features/m1-core.md §状態機械・§承認・§データモデル が
// 定める閉集合（優先度・緊急度・検証結果・不可逆操作の種類・承認の種類・決定）の
// 正本を持つ。コード値はすべて仕様・親要件チケット #4 のデータモデルに記載が
// あるものをそのまま採用している。
//
// 各 Parse 関数は ParseStatus と同じ規則（前後の空白を除いた完全一致のみ受理）で
// 閉集合を検査する（仕様が空白の扱いを明記しているのは状態だけで、他の閉集合へ
// 同じ規則を当てるのは本チケットの仮定）。大文字小文字の違い・内部の空白違いは受理しない
// （fail-closed。docs/features/m1-core.md 「現行から引き継ぐ振る舞い」）。

// Priority は課題の優先度（`classify --priority` の閉集合）。
type Priority string

// Priority の値（P0〜P4）。入力（classify --priority・J1）で受理する値も同じ。
const (
	PriorityP0 Priority = "P0"
	PriorityP1 Priority = "P1"
	PriorityP2 Priority = "P2"
	// PriorityP3 は放置しても壊れない改善（手が空いたときに進める）。
	PriorityP3 Priority = "P3"
	// PriorityP4 はアイデア。サイクルの計画・委譲と個別の自動の操作では進めない（priorityStopsAuto）。
	PriorityP4 Priority = "P4"
)

// acceptedPriorityValues は入力で受理する優先度（ParsePriority・J1 の出力スキーマ・禁止語の生成元）。
// 入力で受理する値とストアに持てる値は同じ（P0〜P4）。受ける値を変えるときはこの定義だけを変える。
var acceptedPriorityValues = []Priority{PriorityP0, PriorityP1, PriorityP2, PriorityP3, PriorityP4}

// priorityStopsAuto は p の課題を、サイクルの計画・委譲と個別の自動の操作（ID を省いた plan --auto・run）が
// 進めないか（P4）。ID を指定した操作（オーナーの直接の指示）には当てない。
func priorityStopsAuto(p *Priority) bool {
	return p != nil && *p == PriorityP4
}

// ParsePriority は s を入力の優先度として解釈する。前後の空白を除いた完全一致のみ受理し、
// 受理するのは acceptedPriorityValues（P0〜P4）だけ。
func ParsePriority(s string) (Priority, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range acceptedPriorityValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// Urgency は課題の緊急度。現行台帳と同じ日本語の値が正であり、
// 別のコードを設けない（docs/features/m1-core.md 「成功時のJSON出力の規約」）。
type Urgency string

// Urgency の3値。
const (
	UrgencyHigh   Urgency = "高"
	UrgencyMedium Urgency = "中"
	UrgencyLow    Urgency = "低"
)

var urgencyValues = []Urgency{UrgencyHigh, UrgencyMedium, UrgencyLow}

// ParseUrgency は s を緊急度として解釈する。前後の空白を除いた完全一致のみ受理する。
func ParseUrgency(s string) (Urgency, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range urgencyValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// VerifyResult は `verify --result` の閉集合（設計書 §8.2 の写像）。
type VerifyResult string

// VerifyResult の3値。
const (
	VerifyResultMet       VerifyResult = "met"
	VerifyResultNotMet    VerifyResult = "not_met"
	VerifyResultUncertain VerifyResult = "uncertain"
)

var verifyResultValues = []VerifyResult{VerifyResultMet, VerifyResultNotMet, VerifyResultUncertain}

// ParseVerifyResult は s を検証結果として解釈する。前後の空白を除いた完全一致のみ受理する。
func ParseVerifyResult(s string) (VerifyResult, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range verifyResultValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// OperationKind は不可逆操作の種類（`op add --kind` の閉集合）。
type OperationKind string

// OperationKind の4値。
const (
	OperationKindRelease      OperationKind = "release"
	OperationKindDelete       OperationKind = "delete"
	OperationKindExternalSend OperationKind = "external_send"
	OperationKindOther        OperationKind = "other"
)

var operationKindValues = []OperationKind{
	OperationKindRelease, OperationKindDelete, OperationKindExternalSend, OperationKindOther,
}

// ParseOperationKind は s を不可逆操作の種類として解釈する。
// 前後の空白を除いた完全一致のみ受理する。
func ParseOperationKind(s string) (OperationKind, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range operationKindValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// ApprovalKind は承認の種類（§データモデル `approval.kind`）。不可逆操作の
// 承認・差し戻しは種類にかかわらず ApprovalKindRelease（本番反映）として記録する
// （H2・H5。docs/features/m1-core.md §承認）。
type ApprovalKind string

// ApprovalKind の4値（budget は `flywheel budget` の承認。M3 S2 が足した）。
const (
	ApprovalKindPlan       ApprovalKind = "plan"
	ApprovalKindCompletion ApprovalKind = "completion"
	ApprovalKindRelease    ApprovalKind = "release"
	ApprovalKindBudget     ApprovalKind = "budget"
)

var approvalKindValues = []ApprovalKind{ApprovalKindPlan, ApprovalKindCompletion, ApprovalKindRelease, ApprovalKindBudget}

// ParseApprovalKind は s を承認の種類として解釈する。前後の空白を除いた完全一致のみ受理する。
func ParseApprovalKind(s string) (ApprovalKind, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range approvalKindValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// ApprovalDecision は承認・差し戻しの決定（§データモデル `approval.decision`）。
type ApprovalDecision string

// ApprovalDecision の3値。passed は提案の見送り（種類 plan だけ。差し戻しとは数え分ける）。
const (
	ApprovalDecisionApproved ApprovalDecision = "approved"
	ApprovalDecisionRejected ApprovalDecision = "rejected"
	ApprovalDecisionPassed   ApprovalDecision = "passed"
)

var approvalDecisionValues = []ApprovalDecision{ApprovalDecisionApproved, ApprovalDecisionRejected, ApprovalDecisionPassed}

// ParseApprovalDecision は s を承認の決定として解釈する。前後の空白を除いた完全一致のみ受理する。
func ParseApprovalDecision(s string) (ApprovalDecision, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range approvalDecisionValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// OperationState は不可逆操作の状態（§データモデル `operation.state`）。
// 登録直後は OperationStatePending で、単独の承認・差し戻し
// （ExecuteOperationApproval）、完了確認による一括承認（D12）、および release の
// 実行（executed）・取り消し（approved から pending へ戻す）で変わる。他の閉集合（Status・OperationKind・ApprovalKind・ApprovalDecision）
// と同じく、値の正本をここ 1 箇所に置く。
type OperationState string

// OperationState の5値。executed は承認済みの release を core が実行した後の
// 状態で、未承認にも承認済み（未実行）にも数えない。closed は、本番反映のやり直しで取り下げた・PR が flywheel の
// 外でマージされた release の状態で、承認も差し戻しもできない（閉じた理由は ClosedReason）。
const (
	OperationStatePending  OperationState = "pending"
	OperationStateApproved OperationState = "approved"
	OperationStateRejected OperationState = "rejected"
	OperationStateExecuted OperationState = "executed"
	OperationStateClosed   OperationState = "closed"
)

var operationStateValues = []OperationState{
	OperationStatePending, OperationStateApproved, OperationStateRejected, OperationStateExecuted, OperationStateClosed,
}

// ClosedReason は state が closed の不可逆操作の閉じた理由（§データモデル `operation.closed_reason`）。
type ClosedReason string

// ClosedReason の5値。
const (
	// ClosedReasonSuperseded は、本番反映のやり直しで新しい release に置き換えた（取り下げた）。
	ClosedReasonSuperseded ClosedReason = "superseded"
	// ClosedReasonMergedOutside は、承認待ちの release の PR が flywheel の外でマージされた。
	ClosedReasonMergedOutside ClosedReason = "merged_outside"
	// ClosedReasonMergedUnapproved は、承認していない head で PR がマージされた（直前の試行の結果が merged_unapproved）。
	// 承認なしの本番反映の発生（unapproved_merge）は残す。
	ClosedReasonMergedUnapproved ClosedReason = "merged_unapproved"
	// ClosedReasonPRClosed は、承認待ちの release の PR がマージされずに閉じられた。
	ClosedReasonPRClosed ClosedReason = "pr_closed"
	// ClosedReasonChallengeRejected は、課題の完了の差し戻しで、未実行（承認待ち・承認済み）の release を取り下げた。
	// 差し戻した課題を直して再び完了を承認すると、新しい release が立つ。
	ClosedReasonChallengeRejected ClosedReason = "challenge_rejected"
)

var closedReasonValues = []ClosedReason{ClosedReasonSuperseded, ClosedReasonMergedOutside, ClosedReasonMergedUnapproved, ClosedReasonPRClosed, ClosedReasonChallengeRejected}

// ParseClosedReason は s を閉じた理由として解釈する（前後の空白を除いた完全一致）。
func ParseClosedReason(s string) (ClosedReason, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range closedReasonValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// ReopenReason は、完了の課題を検証中へ戻した理由（challenge_reopen.reason・approval.superseded_reason）。
type ReopenReason string

// ReopenReason の4値。本番反映でマージできなくなった場合に限る。
const (
	// ReopenReasonNotMergeable は、本番反映の段で PR が既定ブランチへマージできなくなった（not_mergeable）。
	ReopenReasonNotMergeable ReopenReason = "not_mergeable"
	// ReopenReasonLimitReached は、連続の上限に達して取り消した結果の元が not_mergeable だった。
	ReopenReasonLimitReached ReopenReason = "limit_reached"
	// ReopenReasonContentChanged は、検証の後に取り込み以外の変更が PR に入った。
	ReopenReasonContentChanged ReopenReason = "content_changed"
	// ReopenReasonUndeterminable は、検証の後に動いた head が取り込みだけとも中身の変更とも確かめられず（比較の打ち切り・
	// head 無し等）、人が検証中へ戻す方を選んだ。
	ReopenReasonUndeterminable ReopenReason = "undeterminable"
)

var reopenReasonValues = []ReopenReason{ReopenReasonNotMergeable, ReopenReasonLimitReached, ReopenReasonContentChanged, ReopenReasonUndeterminable}

// ParseReopenReason は s を戻した理由として解釈する（前後の空白を除いた完全一致）。
func ParseReopenReason(s string) (ReopenReason, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range reopenReasonValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// ParseOperationState は s を不可逆操作の状態として解釈する。
// 前後の空白を除いた完全一致のみ受理する。
func ParseOperationState(s string) (OperationState, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range operationStateValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// operationStateForDecision は承認の決定（approved／rejected）に対応する
// 不可逆操作の状態を返す（単独の承認・差し戻しと D12 の一括承認が共有する）。
func operationStateForDecision(d ApprovalDecision) (OperationState, bool) {
	switch d {
	case ApprovalDecisionApproved:
		return OperationStateApproved, true
	case ApprovalDecisionRejected:
		return OperationStateRejected, true
	default:
		return "", false
	}
}

// RejectedField は課題の差し戻しで「ずれていた」と指す段階の欄
// （`reject --field` の閉集合。approval.rejected_fields の要素）。
type RejectedField string

// RejectedField の4値。
const (
	RejectedFieldIssues   RejectedField = "issues"
	RejectedFieldExpected RejectedField = "expected"
	RejectedFieldNonGoals RejectedField = "non_goals"
	RejectedFieldFigure   RejectedField = "figure"
)

// rejectedFieldValues は閉集合の順（記録する順もこの順）。
var rejectedFieldValues = []RejectedField{
	RejectedFieldIssues, RejectedFieldExpected, RejectedFieldNonGoals, RejectedFieldFigure,
}

// ParseRejectedField は s を差し戻しのずれた欄として解釈する。
// 前後の空白を除いた完全一致のみ受理する。
func ParseRejectedField(s string) (RejectedField, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range rejectedFieldValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// NormalizeRejectedFields は fields を閉集合で検査し、重複を 1 つにして閉集合の順に
// 並べて返す。閉集合の外の値があれば ok=false。空（nil を含む）は nil（NULL として書く）。
func NormalizeRejectedFields(fields []string) (out []RejectedField, ok bool) {
	seen := map[RejectedField]bool{}
	for _, f := range fields {
		v, valid := ParseRejectedField(f)
		if !valid {
			return nil, false
		}
		seen[v] = true
	}
	for _, v := range rejectedFieldValues {
		if seen[v] {
			out = append(out, v)
		}
	}
	return out, true
}

// ActivityActionOpExecute は作業ログ（entity=operation・entity=challenge）の action で、
// release の実行の試行の結果が実行済みか取り消しのときに残す。待つ結果の試行は
// 作業ログに載せず operation_execution にだけ残す。
const ActivityActionOpExecute = "op_execute"

// ActivityActionOpClose は作業ログ（entity=operation）の action で、不可逆操作を closed にした記録
// （本番反映のやり直しで取り下げた・PR がマージ済みで片付けた。#485）。
const ActivityActionOpClose = "op_close"

// ActivityActionSpecDraftCleanupFailed は、終わった課題の仕様の下書きを消せなかったことの作業ログの action
// （entity=challenge。after は下書きの場所 path と訳 reason）。
const ActivityActionSpecDraftCleanupFailed = "spec_draft_cleanup_failed"

// ActivityActionRequirementEvidenceCleanupFailed は、要求の証跡を消せなかったことの作業ログの action
// （entity は requirement か challenge。after は証跡の場所 path と訳 reason）。
const ActivityActionRequirementEvidenceCleanupFailed = "requirement_evidence_cleanup_failed"

// ActivityActionRequirementResolved は、要求の記録の解決の日時を書いたことの作業ログの action
// （entity=requirement。after は解決の日時 resolved_at と証跡の場所 evidence_path）。
const ActivityActionRequirementResolved = "requirement_resolved"

// ActivityActionSliceSplitRequested は、分類の判断点の結果で課題の区切りを分けると決まったことの作業ログの action
// （entity=challenge。after は区切りを分ける記録の状態 state）。
const ActivityActionSliceSplitRequested = "slice_split_requested"

// ActivityActionSliceSplitSingle は、課題を分けずに 1 つの課題で進めると決まったことの作業ログの action
// （entity=challenge。after の by は決めたもの。区切りを分ける判断点は judgment、オーナーの回答は owner）。
const ActivityActionSliceSplitSingle = "slice_split_single"

// ActivityActionRequirementCreate は、区切りを分ける回答が要求の記録を作ったことの作業ログの action（entity=requirement）。
const ActivityActionRequirementCreate = "requirement_create"

// ActivityActionSliceSplitDone は、回答で課題を区切りの課題に分けたことの作業ログの action
// （entity=challenge。after は記録の状態 state・要求の記録 requirement_id・作った課題 challenge_ids）。
const ActivityActionSliceSplitDone = "slice_split_done"

// ActivityActionSliceSplitEvidenceFailed は、分ける案の証跡のファイルを書けなかったことの作業ログの action
// （entity=challenge。after は証跡の場所 path と訳 reason）。
const ActivityActionSliceSplitEvidenceFailed = "slice_split_evidence_failed"

// ActivityActionSpecDraftRequested は、計画を作る判断点が課題を下書きづくりへ回すと決めたことの作業ログの action
// （entity=challenge。after は下書きの場所 path・置き換える元 base_path・対象のリポジトリ repo・回した理由 reason）。
const ActivityActionSpecDraftRequested = "spec_draft_requested"

// 作業ログ（entity=challenge）の action。下書きづくりが済んだとき・省いたときに残し、after の detail に、どう済んだか・なぜ省いたかを持つ。
const (
	ActivityActionSpecDraftDone    = "spec_draft_done"
	ActivityActionSpecDraftSkipped = "spec_draft_skipped"
)

// ActivityActionRequestDocumentChanged は、下書きづくりの前後で課題の要求の文書（種類 challenge・requirement）のハッシュが違った、
// または確かめられなかったことの作業ログの action（entity=challenge。before・after は kind と sha256。確かめられなかったときの
// after は error を持つ）。下書きづくりの実行を失敗の保留にした書き込みと同じ書き込みで残す。flywheel は要求の文書を戻さない。
const ActivityActionRequestDocumentChanged = "request_document_changed"

// 作業ログ（entity=challenge）の action。依存を足した・外したときに残し、after に
// 足した・外した依存先の ID を持つ。
const (
	ActivityActionDepAdd = "dep_add"
	ActivityActionDepRm  = "dep_rm"
)

// ActivityActionIntegrationRef は作業ログ（entity=challenge）の action。統合先を使う課題の、統合先の識別（challenge.integration_ref）を
// 初めて記録したときに残し、before・after に integration_ref を持つ。課題の版は上げない。
const ActivityActionIntegrationRef = "integration_ref_set"

// ActivityActionTaskVerify は作業ログ（entity=task）の action。タスクの検証（J5）の結果を書いたときに残し、after に判定・
// 検証した中身の識別を持つ。core が判定を置き換えた行は、置き換えの印（conflict_overridden_from か requality）も持つ。
const ActivityActionTaskVerify = "task_verify"

// ActivityActionCompletionBriefDiscarded は作業ログ（entity=challenge）の action。完了の検証が「満たした」で完了確認待ちへ進めたが、
// 完了確認の本文が使えず捨てた記録（after の reason は訳）。判定はそのまま採る。
const ActivityActionCompletionBriefDiscarded = "completion_brief_discarded"

// ActivityActionConflictFixPassed は作業ログ（entity=task または entity=operation）の action。コンフリクトの解消の確かめが「満たした」とした
// ときに残す。before は {"ref": 通す前の中身}、after は {"ref", "files", "run_id"}。
const ActivityActionConflictFixPassed = "conflict_fix_passed"

// ActivityActionConflictFixRejected は作業ログ（entity=operation）の action。反映先宛ての確かめが「満たしていない」「判断できない」とした、または
// 連続の失敗の上限に達したときに残す。after は {"ref", "kind", "verdict", "reason", "run_id"}。反映の段が、承認待ちへ戻す試行の記録へ理由を写すために読む。
const ActivityActionConflictFixRejected = "conflict_fix_rejected"

// 作業ログ（entity=challenge）の action。親子（challenge_parent）を付けた（付け替えを含む。
// before に前の親）・外したときに残す。課題の版は上げない。
const (
	ActivityActionParentSet   = "parent_set"
	ActivityActionParentClear = "parent_clear"
)

// 作業ログ（entity=challenge）の action。学びの判断点（J6。learn）が課題の発生を分類したときに learn を残す。
// followup は、区切り S2b より前に、学びの判断点がフォローアップを課題として起票したときに残した記録
// （いまは書かない。過去の記録に残っているので、値は残す。いまの学びの判断点は「<元の課題>のフォローアップ」の課題の
// create・edit を残す。flywheel#1669）。
const (
	ActivityActionLearn    = "learn"
	ActivityActionFollowup = "followup"
)

// 作業ログ（entity=challenge）の action。取り下げ（withdraw。#386 が書く）・
// 改修課題の起票（improvement。#392 が書く）。ここでは定数だけを持つ。
const (
	ActivityActionWithdraw    = "withdraw"
	ActivityActionImprovement = "improvement"
)

// ActivityActionImprovementWithheld は作業ログ（entity=run）の action。J8 が、達成の条件の項目がすべて
// 満たし済みで出さなかった提案（見送り）の層・対象・根拠を、その J8 の run に残す（#571）。
const ActivityActionImprovementWithheld = "improvement_withheld"

// 作業ログ（entity=run）の action。委譲先の契約のコマンドの出来事（変化の無かった状態確認は残さない）。
const (
	ActivityActionContractStart        = "contract_start"
	ActivityActionContractChange       = "contract_state_change"
	ActivityActionContractCostIncrease = "contract_cost_increase"
	ActivityActionContractFailed       = "contract_command_failed"
	ActivityActionContractResume       = "contract_resume"
	ActivityActionContractCancel       = "contract_cancel"
	// ActivityActionContractUpdate は、状態は同じで、要約・要求・成果物だけが変わった確認。
	ActivityActionContractUpdate = "contract_update"
)

// ActivityActionBackup は作業ログ（entity=cycle）の action。`cycle` の最後の段 backup の結果を残す。
const ActivityActionBackup = "backup"

// ExecutionResult は release の実行の試行の結果（operation_execution.result）の閉集合。
type ExecutionResult string

// ExecutionResult の27値。merged・not_mergeable・merge_failed・merge_unconfirmed は見直し前の記録の行を読むために残す
// （新しく書く経路は反映を委譲先へ移した後の値を使う）。
const (
	ExecutionResultMerged           ExecutionResult = "merged"
	ExecutionResultAlreadyMerged    ExecutionResult = "already_merged"
	ExecutionResultWaitingChecks    ExecutionResult = "waiting_checks"
	ExecutionResultUpstreamFailed   ExecutionResult = "upstream_failed"
	ExecutionResultChecksFailed     ExecutionResult = "checks_failed"
	ExecutionResultNotMergeable     ExecutionResult = "not_mergeable"
	ExecutionResultMergeFailed      ExecutionResult = "merge_failed"
	ExecutionResultMergeUnconfirmed ExecutionResult = "merge_unconfirmed"
	ExecutionResultHeadChanged      ExecutionResult = "head_changed"
	ExecutionResultClosed           ExecutionResult = "closed"
	ExecutionResultBaseChanged      ExecutionResult = "base_changed"
	ExecutionResultNoApprovedHead   ExecutionResult = "no_approved_head"
	ExecutionResultUnsupported      ExecutionResult = "unsupported"
	ExecutionResultMergedUnapproved ExecutionResult = "merged_unapproved"
	ExecutionResultLimitReached     ExecutionResult = "limit_reached"
	ExecutionResultInterrupted      ExecutionResult = "interrupted"
	ExecutionResultLanded           ExecutionResult = "landed"
	ExecutionResultLandSent         ExecutionResult = "land_sent"
	ExecutionResultLandUnconfirmed  ExecutionResult = "land_unconfirmed"
	ExecutionResultLandRefused      ExecutionResult = "land_refused"
	ExecutionResultContentMismatch  ExecutionResult = "content_mismatch"
	ExecutionResultReflectStarted   ExecutionResult = "reflect_started"
	ExecutionResultReflectFailed    ExecutionResult = "reflect_failed"
	ExecutionResultWaitingDelegate  ExecutionResult = "waiting_delegate"
	ExecutionResultWaitingOutside   ExecutionResult = "waiting_outside"
	ExecutionResultDelegateEnded    ExecutionResult = "delegate_ended"
	// ExecutionResultWaitingFixCheck は、コンフリクトの解消の確かめの結果を待っている（承認は取り消さない）。waiting_delegate（委譲先の実行を待つ）とは別。
	ExecutionResultWaitingFixCheck ExecutionResult = "waiting_fix_check"
	// ExecutionResultGateFailed は旧版の昇格前検査の失敗（過去の記録との互換性のため保持）。
	ExecutionResultGateFailed ExecutionResult = "gate_failed"
	// ExecutionResultGateUnavailable は旧版の昇格前検査を実行できなかった記録（互換性のため保持）。
	ExecutionResultGateUnavailable ExecutionResult = "gate_unavailable"
)

// ExecutionClass は試行の結果の分類。
type ExecutionClass string

// ExecutionClass の値。待つ結果は連続の回数に数えるか（ExecutionResult.Counts）で分かれる。
const (
	// ExecutionClassExecuted は実行済み（merged・already_merged）。
	ExecutionClassExecuted ExecutionClass = "executed"
	// ExecutionClassWait は待つ（承認を保ち、次の実行の口で試し直す）。
	ExecutionClassWait ExecutionClass = "wait"
	// ExecutionClassCancel は取り消す（承認を取り消し、release を未承認へ戻す）。
	ExecutionClassCancel ExecutionClass = "cancel"
	// ExecutionClassInterrupted は実行の口の都合（回収で閉じた試行）。
	ExecutionClassInterrupted ExecutionClass = "interrupted"
)

// executionResultSpec は結果ごとの分類と、連続の回数に数えるか。
var executionResultSpecs = []struct {
	result ExecutionResult
	class  ExecutionClass
	counts bool
}{
	{ExecutionResultMerged, ExecutionClassExecuted, false},
	{ExecutionResultAlreadyMerged, ExecutionClassExecuted, false},
	{ExecutionResultWaitingChecks, ExecutionClassWait, false},
	{ExecutionResultUpstreamFailed, ExecutionClassWait, false},
	{ExecutionResultChecksFailed, ExecutionClassWait, true},
	{ExecutionResultNotMergeable, ExecutionClassWait, true},
	{ExecutionResultMergeFailed, ExecutionClassWait, true},
	{ExecutionResultMergeUnconfirmed, ExecutionClassWait, false},
	{ExecutionResultHeadChanged, ExecutionClassCancel, false},
	{ExecutionResultClosed, ExecutionClassCancel, false},
	{ExecutionResultBaseChanged, ExecutionClassCancel, false},
	{ExecutionResultNoApprovedHead, ExecutionClassCancel, false},
	{ExecutionResultUnsupported, ExecutionClassCancel, false},
	{ExecutionResultMergedUnapproved, ExecutionClassCancel, false},
	{ExecutionResultLimitReached, ExecutionClassCancel, false},
	{ExecutionResultInterrupted, ExecutionClassInterrupted, false},
	{ExecutionResultLanded, ExecutionClassExecuted, false},
	{ExecutionResultLandSent, ExecutionClassWait, false},
	{ExecutionResultLandUnconfirmed, ExecutionClassWait, true},
	{ExecutionResultLandRefused, ExecutionClassCancel, false},
	{ExecutionResultContentMismatch, ExecutionClassWait, true},
	{ExecutionResultReflectStarted, ExecutionClassWait, false},
	{ExecutionResultReflectFailed, ExecutionClassCancel, false},
	{ExecutionResultWaitingDelegate, ExecutionClassWait, false},
	{ExecutionResultWaitingOutside, ExecutionClassWait, false},
	{ExecutionResultDelegateEnded, ExecutionClassCancel, false},
	{ExecutionResultWaitingFixCheck, ExecutionClassWait, false},
	{ExecutionResultGateFailed, ExecutionClassCancel, false},
	{ExecutionResultGateUnavailable, ExecutionClassWait, false},
}

// ExecutionResultValues は閉集合の全値を表の順に返す。
func ExecutionResultValues() []ExecutionResult {
	out := make([]ExecutionResult, len(executionResultSpecs))
	for i, sp := range executionResultSpecs {
		out[i] = sp.result
	}
	return out
}

// ParseExecutionResult は s を試行の結果として解釈する（前後の空白を除いた完全一致）。
func ParseExecutionResult(s string) (ExecutionResult, bool) {
	trimmed := strings.TrimSpace(s)
	for _, sp := range executionResultSpecs {
		if string(sp.result) == trimmed {
			return sp.result, true
		}
	}
	return "", false
}

// Class は r の分類を返す。閉集合の外には ok=false。
func (r ExecutionResult) Class() (ExecutionClass, bool) {
	for _, sp := range executionResultSpecs {
		if sp.result == r {
			return sp.class, true
		}
	}
	return "", false
}

// Counts は r が連続の回数に数えられる結果（checks_failed・not_mergeable・merge_failed・land_unconfirmed・content_mismatch）か。
func (r ExecutionResult) Counts() bool {
	for _, sp := range executionResultSpecs {
		if sp.result == r {
			return sp.counts
		}
	}
	return false
}

// ChallengeOrigin は課題の出どころ（challenge.origin。マイグレーション 0011）。
type ChallengeOrigin string

// ChallengeOrigin の5値。split は区切りを分ける回答で作った課題。improvement だけが改修の鍵（improvement_layer・improvement_target）を持つ。
const (
	ChallengeOriginIngest      ChallengeOrigin = "ingest"
	ChallengeOriginManual      ChallengeOrigin = "manual"
	ChallengeOriginFollowup    ChallengeOrigin = "followup"
	ChallengeOriginImprovement ChallengeOrigin = "improvement"
	ChallengeOriginSplit       ChallengeOrigin = "split"
)

var challengeOriginValues = []ChallengeOrigin{ChallengeOriginIngest, ChallengeOriginManual, ChallengeOriginFollowup, ChallengeOriginImprovement, ChallengeOriginSplit}

// ParseChallengeOrigin は s を課題の出どころとして解釈する。前後の空白を除いた完全一致のみ受理する。
func ParseChallengeOrigin(s string) (ChallengeOrigin, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range challengeOriginValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// TaskStatus はタスク（task.status）の状態。課題の状態（Status）とは別の閉集合。
type TaskStatus string

// TaskStatus の 5 値。
const (
	TaskStatusPending    TaskStatus = "pending"
	TaskStatusInProgress TaskStatus = "in_progress"
	TaskStatusVerifying  TaskStatus = "verifying"
	TaskStatusDone       TaskStatus = "done"
	TaskStatusCancelled  TaskStatus = "cancelled"
)

var taskStatusValues = []TaskStatus{TaskStatusPending, TaskStatusInProgress, TaskStatusVerifying, TaskStatusDone, TaskStatusCancelled}

// Label はタスクの状態の表示名（端末の表示用）。
func (s TaskStatus) Label() string {
	switch s {
	case TaskStatusPending:
		return "未着手"
	case TaskStatusInProgress:
		return "作業中"
	case TaskStatusVerifying:
		return "検証中"
	case TaskStatusDone:
		return "済み"
	case TaskStatusCancelled:
		return "取りやめ"
	}
	return string(s)
}

// ParseTaskStatus は s をタスクの状態として解釈する。前後の空白を除いた完全一致のみ受理する。
func ParseTaskStatus(s string) (TaskStatus, bool) {
	trimmed := strings.TrimSpace(s)
	for _, v := range taskStatusValues {
		if string(v) == trimmed {
			return v, true
		}
	}
	return "", false
}

// 作業ログ（entity=goal）の action。目標を足した・直した・取り下げた記録。
const (
	ActivityActionGoalAdd      = "goal_add"
	ActivityActionGoalEdit     = "goal_edit"
	ActivityActionGoalWithdraw = "goal_withdraw"
)
