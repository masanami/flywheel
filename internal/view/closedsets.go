package view

import "github.com/masanami/flywheel/internal/core"

// ClosedSet は UI が文言を持つ閉集合 1 つ（TypeScript 側の定数名と、コードの一覧）。
type ClosedSet struct {
	Name  string
	Codes []string
}

// ClosedSets は core の閉集合（課題カードの操作・修飾・状態・食い違いの種類、保留の種類、タスクの表示の区分、タスクと課題の細かい進み、統合先へ入れる進み、統合先へ入れる手前の待ちの理由、検証の判定、委譲先の実行の状態、不可逆操作の種類と状態、委譲先が求めること、成果物の種類、通したコンフリクトの解消の宛先、予想の例の種別、サイクルの終わった理由、サイクルが見ている実行の様子、対話の欄の発言の状態と道具の範囲・追加の指示の読まれ方と状態、スーパーバイザーの止まり方・手・対処の結果・断りの理由・保留の処理の状態、フォローアップの出どころ、要求の出どころ、区切りを分ける記録の状態）を
// 生成物（web/src/api/types.gen.ts）へ書き出すための一覧。順序は core の定義の順。
// 例外として CONDITIONS_AFTER_RELEASE_HEADINGS は view が持つ承認の見出しで、添字は ConditionsOutlook の値。
// EXECUTION_RESULT_WORDS も view が持つ語で、添字は EXECUTION_RESULT_CODES と同じ（i 番目の値の語）。
func ClosedSets() []ClosedSet {
	var actions, modifiers, states, kinds, holdKinds, phases, execResults, execLabels []string
	var requestedKinds, conflictTargets, expectedKinds, endReasons, watchStates []string
	var progressCategory, progressQueued, taskActivity, taskProgress, challengeProgress, landings, landWaitReasons, verdicts, delegateStates, opKinds, opStates []string
	for _, v := range core.CardActionValues() {
		actions = append(actions, string(v))
	}
	for _, v := range core.CardModifierValues() {
		modifiers = append(modifiers, string(v))
	}
	for _, e := range core.StatusVocabulary {
		states = append(states, string(e.Code))
	}
	for _, v := range core.DiscrepancyKindValues() {
		kinds = append(kinds, string(v))
	}
	for _, v := range core.HoldKindValues() {
		holdKinds = append(holdKinds, string(v))
	}
	for _, v := range core.TaskPhaseValues() {
		phases = append(phases, string(v))
	}
	for _, v := range core.ExecutionResultValues() {
		execResults = append(execResults, string(v))
		execLabels = append(execLabels, executionResultLabels[v])
	}
	for _, v := range core.ProgressCategoryValues() {
		progressCategory = append(progressCategory, string(v))
	}
	for _, v := range core.ProgressQueuedReasonValues() {
		progressQueued = append(progressQueued, string(v))
	}
	for _, v := range core.TaskActivityKindValues() {
		taskActivity = append(taskActivity, string(v))
	}
	for _, v := range core.TaskProgressValues() {
		taskProgress = append(taskProgress, string(v))
	}
	for _, v := range core.ChallengeProgressValues() {
		challengeProgress = append(challengeProgress, string(v))
	}
	for _, v := range core.TaskLandingValues() {
		landings = append(landings, string(v))
	}
	for _, v := range core.LandWaitReasonValues() {
		landWaitReasons = append(landWaitReasons, string(v))
	}
	for _, v := range core.VerifyResultValues() {
		verdicts = append(verdicts, string(v))
	}
	for _, v := range core.ContractStateValues() {
		delegateStates = append(delegateStates, string(v))
	}
	for _, v := range core.OperationKindValues() {
		opKinds = append(opKinds, string(v))
	}
	for _, v := range core.OperationStateValues() {
		opStates = append(opStates, string(v))
	}
	for _, v := range core.CycleEndReasonValues() {
		endReasons = append(endReasons, string(v))
	}
	noticeKinds := make([]string, 0, 4)
	for _, v := range core.NoticeKindValues() {
		noticeKinds = append(noticeKinds, string(v))
	}
	cycleStartReasons := make([]string, 0, 5)
	for _, v := range core.CycleStartReasonValues() {
		cycleStartReasons = append(cycleStartReasons, string(v))
	}
	for _, v := range core.WatchStateValues() {
		watchStates = append(watchStates, string(v))
	}
	requestedKinds = core.ContractRequestedKindValues()
	conflictTargets = core.ConflictFixTargetValues()
	for _, v := range core.ExpectedKindValues() {
		expectedKinds = append(expectedKinds, string(v))
	}
	// 完了確認の要約の見出し。添字は ConditionsOutlook の値（OutlookNotReleasing, OutlookReleasing, OutlookApprovedRelease の順）。
	headings := make([]string, 0, 3)
	for _, o := range []ConditionsOutlook{OutlookNotReleasing, OutlookReleasing, OutlookApprovedRelease} {
		headings = append(headings, ConditionsAfterReleaseHeading(o))
	}
	var chatStates, chatRoles []string
	for _, v := range core.ChatMessageStates() {
		chatStates = append(chatStates, string(v))
	}
	for _, v := range []core.ChatRole{core.ChatRoleOwner, core.ChatRoleOrchestrator, core.ChatRoleFlywheel} {
		chatRoles = append(chatRoles, string(v))
	}
	var activityStates, promptKinds, promptStates, chatDecisions, transcriptKinds []string
	for _, v := range core.ChatActivityStates() {
		activityStates = append(activityStates, string(v))
	}
	for _, v := range core.ChatPromptKinds() {
		promptKinds = append(promptKinds, string(v))
	}
	for _, v := range core.ChatPromptStates() {
		promptStates = append(promptStates, string(v))
	}
	for _, v := range core.ChatDecisions() {
		chatDecisions = append(chatDecisions, string(v))
	}
	for _, v := range core.ChatTranscriptKinds() {
		transcriptKinds = append(transcriptKinds, string(v))
	}
	var deliveries, additionStates []string
	for _, v := range core.ChatDeliveries() {
		if v != core.ChatDeliveryNone {
			deliveries = append(deliveries, string(v))
		}
	}
	for _, v := range core.ChatAdditionStates() {
		additionStates = append(additionStates, string(v))
	}
	var stopKinds, hands, actionResults, rejectReasons, supervisorStates []string
	for _, v := range core.StopKindValues() {
		stopKinds = append(stopKinds, string(v))
	}
	for _, v := range core.SupervisorHandValues() {
		hands = append(hands, string(v))
	}
	for _, v := range core.SupervisorActionResultValues() {
		actionResults = append(actionResults, string(v))
	}
	for _, v := range core.SupervisorRejectReasonValues() {
		rejectReasons = append(rejectReasons, string(v))
	}
	for _, v := range core.SupervisorStateValues() {
		supervisorStates = append(supervisorStates, string(v))
	}
	var requirementOrigins, sliceSplitStates []string
	for _, v := range core.RequirementOriginValues() {
		requirementOrigins = append(requirementOrigins, string(v))
	}
	for _, v := range core.SliceSplitStateValues() {
		sliceSplitStates = append(sliceSplitStates, string(v))
	}
	return []ClosedSet{
		{Name: "CARD_ACTION_CODES", Codes: actions},
		{Name: "CARD_MODIFIER_CODES", Codes: modifiers},
		{Name: "STATUS_CODES", Codes: states},
		{Name: "DISCREPANCY_KIND_CODES", Codes: kinds},
		{Name: "HOLD_KIND_CODES", Codes: holdKinds},
		{Name: "TASK_PHASE_CODES", Codes: phases},
		{Name: "TASK_PROGRESS_CODES", Codes: taskProgress},
		{Name: "PROGRESS_CATEGORY_CODES", Codes: progressCategory},
		{Name: "PROGRESS_QUEUED_REASON_CODES", Codes: progressQueued},
		{Name: "TASK_ACTIVITY_CODES", Codes: taskActivity},
		{Name: "CHALLENGE_PROGRESS_CODES", Codes: challengeProgress},
		{Name: "TASK_LANDING_CODES", Codes: landings},
		{Name: "LAND_WAIT_REASON_CODES", Codes: landWaitReasons},
		{Name: "VERDICT_CODES", Codes: verdicts},
		{Name: "DELEGATE_STATE_CODES", Codes: delegateStates},
		{Name: "OPERATION_KIND_CODES", Codes: opKinds},
		{Name: "OPERATION_STATE_CODES", Codes: opStates},
		{Name: "REQUESTED_KIND_CODES", Codes: requestedKinds},
		{Name: "ARTIFACT_KIND_CODES", Codes: core.ArtifactKindValues()},
		{Name: "CONFLICT_FIX_TARGET_CODES", Codes: conflictTargets},
		{Name: "EXPECTED_KIND_CODES", Codes: expectedKinds},
		{Name: "CYCLE_END_REASON_CODES", Codes: endReasons},
		{Name: "NOTICE_KIND_CODES", Codes: noticeKinds},
		{Name: "WATCH_STATE_CODES", Codes: watchStates},
		{Name: "CYCLE_TRIGGER_CODES", Codes: core.CycleTriggerValues()},
		{Name: "CYCLE_START_REASON_CODES", Codes: cycleStartReasons},
		{Name: "EXECUTION_RESULT_CODES", Codes: execResults},
		{Name: "EXECUTION_RESULT_WORDS", Codes: execLabels},
		{Name: "CONDITIONS_AFTER_RELEASE_HEADINGS", Codes: headings},
		{Name: "CHAT_MESSAGE_STATE_CODES", Codes: chatStates},
		{Name: "CHAT_ROLE_CODES", Codes: chatRoles},
		{Name: "CHAT_PANEL_STATE_CODES", Codes: []string{ChatStateIdle, ChatStateReplying}},
		{Name: "CHAT_ACTIVITY_STATE_CODES", Codes: activityStates},
		{Name: "CHAT_PROMPT_KIND_CODES", Codes: promptKinds},
		{Name: "CHAT_PROMPT_STATE_CODES", Codes: promptStates},
		{Name: "CHAT_DELIVERY_CODES", Codes: deliveries},
		{Name: "CHAT_ADDITION_STATE_CODES", Codes: additionStates},
		{Name: "CHAT_DECISION_CODES", Codes: chatDecisions},
		{Name: "CHAT_TRANSCRIPT_KIND_CODES", Codes: transcriptKinds},
		{Name: "STOP_KIND_CODES", Codes: stopKinds},
		{Name: "SUPERVISOR_HAND_CODES", Codes: hands},
		{Name: "SUPERVISOR_RESULT_CODES", Codes: actionResults},
		{Name: "SUPERVISOR_REJECT_REASON_CODES", Codes: rejectReasons},
		{Name: "SUPERVISOR_STATE_CODES", Codes: supervisorStates},
		{Name: "REQUIREMENT_ORIGIN_CODES", Codes: requirementOrigins},
		{Name: "SLICE_SPLIT_STATE_CODES", Codes: sliceSplitStates},
	}
}

// executionResultLabels は反映の試行の結果の語の正本（端末の文の語）。生成物の EXECUTION_RESULT_WORDS へも書き出す
// （画面は、いまこの語を出していない）。
var executionResultLabels = map[core.ExecutionResult]string{
	core.ExecutionResultMerged:           "マージ先へ入れた",
	core.ExecutionResultAlreadyMerged:    "すでにマージ先へ入っていた",
	core.ExecutionResultWaitingChecks:    "チェックの完了を待っている",
	core.ExecutionResultUpstreamFailed:   "上流を読めなかった",
	core.ExecutionResultChecksFailed:     "チェックが失敗した",
	core.ExecutionResultNotMergeable:     "マージ先へ入れられない",
	core.ExecutionResultMergeFailed:      "マージ先へ入れるのに失敗した",
	core.ExecutionResultMergeUnconfirmed: "マージ先へ入ったか分からない",
	core.ExecutionResultHeadChanged:      "承認した後に中身が変わった",
	core.ExecutionResultClosed:           "成果物が、入らずに閉じられた",
	core.ExecutionResultBaseChanged:      "成果物の宛先が、宣言のマージ先でない",
	core.ExecutionResultNoApprovedHead:   "承認した中身の記録が無い",
	core.ExecutionResultUnsupported:      "flywheel が扱えない形だった",
	core.ExecutionResultMergedUnapproved: "承認なしでマージされた",
	core.ExecutionResultLimitReached:     "失敗が連続の回数の上限に達した",
	core.ExecutionResultInterrupted:      "試行が途中で止まった",
	core.ExecutionResultLanded:           "委譲先がマージ先へ入れた",
	core.ExecutionResultLandSent:         "委譲先へ「入れてよい」を返した",
	core.ExecutionResultLandUnconfirmed:  "「入れてよい」が届いたか分からない",
	core.ExecutionResultLandRefused:      "委譲先が入れられなかった",
	core.ExecutionResultContentMismatch:  "委譲先の中身と、上流の中身が食い違っている",
	core.ExecutionResultReflectStarted:   "main マージの依頼を始めた",
	core.ExecutionResultReflectFailed:    "main マージの依頼を始められなかった",
	core.ExecutionResultWaitingDelegate:  "委譲先が進めている",
	core.ExecutionResultWaitingOutside:   "flywheel の外での main マージを待っている",
	core.ExecutionResultDelegateEnded:    "委譲先の実行が、入れずに終わった",
	core.ExecutionResultWaitingFixCheck:  "コンフリクトの解消の確かめを待っている",
	core.ExecutionResultGateFailed:       "上げる前の検査が通らなかった",
	core.ExecutionResultGateUnavailable:  "上げる前の検査を回せなかった",
}

// ExecutionResultLabel は反映の試行の結果の語を返す。閉集合の外には空文字。
func ExecutionResultLabel(r core.ExecutionResult) string {
	return executionResultLabels[r]
}
