package core

import "testing"

// --- Priority (P0〜P4) ---

func TestParsePriority_AcceptsKnownValues(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"P0", "P1", "P2", "P3", "P4"} {
		if _, ok := ParsePriority(s); !ok {
			t.Errorf("ParsePriority(%q) ok = false, want true", s)
		}
	}
}

func TestParsePriority_RejectsUnknownValue(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"P5", "p0", ""} {
		if _, ok := ParsePriority(s); ok {
			t.Errorf("ParsePriority(%q) ok = true, want false", s)
		}
	}
}

// TestParsePriority_TrimsSurroundingWhitespace は、Status と同じ規則で
// 前後の空白を除いて一致判定することを検証する。
func TestParsePriority_TrimsSurroundingWhitespace(t *testing.T) {
	t.Parallel()
	got, ok := ParsePriority(" P0 ")
	if !ok || got != PriorityP0 {
		t.Errorf("ParsePriority(%q) = (%q, %v), want (%q, true)", " P0 ", got, ok, PriorityP0)
	}
}

// --- Urgency (高|中|低。現行台帳と同じ日本語の値が正でコードは無い) ---

func TestParseUrgency_AcceptsKnownValues(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"高", "中", "低"} {
		if _, ok := ParseUrgency(s); !ok {
			t.Errorf("ParseUrgency(%q) ok = false, want true", s)
		}
	}
}

func TestParseUrgency_RejectsUnknownValue(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"最高", "low", ""} {
		if _, ok := ParseUrgency(s); ok {
			t.Errorf("ParseUrgency(%q) ok = true, want false", s)
		}
	}
}

// TestParseUrgency_TrimsSurroundingWhitespace は、Status と同じ規則で
// 前後の空白を除いて一致判定することを検証する。
func TestParseUrgency_TrimsSurroundingWhitespace(t *testing.T) {
	t.Parallel()
	got, ok := ParseUrgency(" 高 ")
	if !ok || got != UrgencyHigh {
		t.Errorf("ParseUrgency(%q) = (%q, %v), want (%q, true)", " 高 ", got, ok, UrgencyHigh)
	}
}

// --- VerifyResult (met|not_met|uncertain) ---

func TestParseVerifyResult_AcceptsKnownValues(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"met", "not_met", "uncertain"} {
		if _, ok := ParseVerifyResult(s); !ok {
			t.Errorf("ParseVerifyResult(%q) ok = false, want true", s)
		}
	}
}

func TestParseVerifyResult_RejectsUnknownValue(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"MET", "notmet", ""} {
		if _, ok := ParseVerifyResult(s); ok {
			t.Errorf("ParseVerifyResult(%q) ok = true, want false", s)
		}
	}
}

// --- OperationKind（不可逆操作の種類。release|delete|external_send|other） ---

func TestParseOperationKind_AcceptsKnownValues(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"release", "delete", "external_send", "other"} {
		if _, ok := ParseOperationKind(s); !ok {
			t.Errorf("ParseOperationKind(%q) ok = false, want true", s)
		}
	}
}

func TestParseOperationKind_RejectsUnknownValue(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"deploy", "", "RELEASE"} {
		if _, ok := ParseOperationKind(s); ok {
			t.Errorf("ParseOperationKind(%q) ok = true, want false", s)
		}
	}
}

// --- OperationState（不可逆操作の状態。pending|approved|rejected|executed|closed） ---

func TestParseOperationState_AcceptsKnownValues(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"pending", "approved", "rejected", "executed", "closed"} {
		if _, ok := ParseOperationState(s); !ok {
			t.Errorf("ParseOperationState(%q) ok = false, want true", s)
		}
	}
}

func TestParseOperationState_RejectsUnknownValue(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"done", "", "PENDING", "approve", "EXECUTED"} {
		if _, ok := ParseOperationState(s); ok {
			t.Errorf("ParseOperationState(%q) ok = true, want false", s)
		}
	}
}

// --- ClosedReason（閉じた理由。superseded|merged_outside|merged_unapproved|pr_closed）・ReopenReason（戻した理由） ---

func TestParseClosedReason_ClosedSet(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"superseded", "merged_outside", "merged_unapproved", "pr_closed"} {
		if _, ok := ParseClosedReason(s); !ok {
			t.Errorf("ParseClosedReason(%q) ok = false, want true", s)
		}
	}
	for _, s := range []string{"", "merged", "SUPERSEDED", "executed"} {
		if _, ok := ParseClosedReason(s); ok {
			t.Errorf("ParseClosedReason(%q) ok = true, want false", s)
		}
	}
}

func TestParseReopenReason_ClosedSet(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"not_mergeable", "limit_reached", "content_changed"} {
		if _, ok := ParseReopenReason(s); !ok {
			t.Errorf("ParseReopenReason(%q) ok = false, want true", s)
		}
	}
	for _, s := range []string{"", "merge_failed", "checks_failed", "CONTENT_CHANGED"} {
		if _, ok := ParseReopenReason(s); ok {
			t.Errorf("ParseReopenReason(%q) ok = true, want false", s)
		}
	}
}

// --- ApprovalKind（承認の種類。plan|completion|release|budget） ---

func TestParseApprovalKind_AcceptsKnownValues(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"plan", "completion", "release", "budget"} {
		if _, ok := ParseApprovalKind(s); !ok {
			t.Errorf("ParseApprovalKind(%q) ok = false, want true", s)
		}
	}
}

func TestParseApprovalKind_RejectsUnknownValue(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"irreversible_op", "", "PLAN"} {
		if _, ok := ParseApprovalKind(s); ok {
			t.Errorf("ParseApprovalKind(%q) ok = true, want false", s)
		}
	}
}

// --- ApprovalDecision（決定。approved|rejected） ---

func TestParseApprovalDecision_AcceptsKnownValues(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"approved", "rejected"} {
		if _, ok := ParseApprovalDecision(s); !ok {
			t.Errorf("ParseApprovalDecision(%q) ok = false, want true", s)
		}
	}
}

func TestParseApprovalDecision_RejectsUnknownValue(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"accepted", "", "Approved"} {
		if _, ok := ParseApprovalDecision(s); ok {
			t.Errorf("ParseApprovalDecision(%q) ok = true, want false", s)
		}
	}
}

// RunResultValues（CLI の閉集合の照合が使う）は、run.result の検査（valid）が受理する値と
// 一致する（片方だけに値を足す取りこぼしを防ぐ）。
func TestRunResultValues_MatchWhatTheStoreAccepts(t *testing.T) {
	t.Parallel()
	values := RunResultValues()
	if len(values) != 8 {
		t.Fatalf("len(RunResultValues()) = %d, want 8", len(values))
	}
	seen := map[RunResult]bool{}
	for _, v := range values {
		if !v.valid() {
			t.Errorf("RunResultValues has %q, which the store does not accept", v)
		}
		if seen[v] {
			t.Errorf("RunResultValues has %q twice", v)
		}
		seen[v] = true
	}
	if RunResult("no_such_result").valid() {
		t.Error("an unlisted result must not be accepted")
	}
}

// NotStartedReasonValues は 仕様の 23 値（M4.5 の in_progress・not_executable・dependency・not_learnable と、
// #440 の upstream_closed・upstream_missing・out_of_policy と、タスクを単位にする委譲の
// integration_unavailable・no_tasks と、反映の段の waiting_outside と、計画の段の spec_unreadable と、下書きを入れるタスクの spec_draft_changed と、区切りを分ける途中の slice_split_pending を含む）で、写しを返す（呼び出し側が書き換えても本体は変わらない）。
func TestNotStartedReasonValues_AreTheTwentyFourAndACopy(t *testing.T) {
	t.Parallel()
	got := NotStartedReasonValues()
	want := []NotStartedReason{NotStartedCycleBudget, NotStartedRateLimited, NotStartedRunBudget, NotStartedSlotUnavailable,
		NotStartedFailureLimit, NotStartedReworkLimit, NotStartedUpstreamFetchFailed, NotStartedSpecUnreadable, NotStartedWaitingExternal, NotStartedPlanUnavailable,
		NotStartedInProgress, NotStartedNotExecutable, NotStartedDependency, NotStartedNotLearnable,
		NotStartedUpstreamClosed, NotStartedUpstreamMissing, NotStartedOutOfPolicy, NotStartedIntegrationUnavailable, NotStartedNoTasks, NotStartedWaitingOutside, NotStartedSpecDraftChanged, NotStartedSliceSplitPending, NotStartedIssueCreationPending, NotStartedInputUnreadable}
	if len(got) != len(want) {
		t.Fatalf("NotStartedReasonValues() = %v, want %v", got, want)
	}
	for _, g := range got {
		if g == "serialized" || g == "prediction_limit" {
			t.Errorf("NotStartedReasonValues() contains the removed reason %q", g)
		}
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("NotStartedReasonValues()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	got[0] = "tampered"
	if NotStartedReasonValues()[0] != NotStartedCycleBudget {
		t.Error("NotStartedReasonValues returned the internal slice, not a copy")
	}
}

// --- ExecutionResult（release の実行の試行の結果。29 値と分類） ---

func TestExecutionResult_ClosedSetHas29ValuesWithClasses(t *testing.T) {
	t.Parallel()
	want := map[ExecutionResult]struct {
		class  ExecutionClass
		counts bool
	}{
		"merged": {ExecutionClassExecuted, false}, "already_merged": {ExecutionClassExecuted, false},
		"waiting_checks": {ExecutionClassWait, false}, "upstream_failed": {ExecutionClassWait, false},
		"merge_unconfirmed": {ExecutionClassWait, false},
		"checks_failed":     {ExecutionClassWait, true}, "not_mergeable": {ExecutionClassWait, true}, "merge_failed": {ExecutionClassWait, true},
		"head_changed": {ExecutionClassCancel, false}, "closed": {ExecutionClassCancel, false}, "base_changed": {ExecutionClassCancel, false},
		"no_approved_head": {ExecutionClassCancel, false}, "unsupported": {ExecutionClassCancel, false},
		"merged_unapproved": {ExecutionClassCancel, false}, "limit_reached": {ExecutionClassCancel, false},
		"interrupted": {ExecutionClassInterrupted, false},
		// S3a: 反映を委譲先へ移した後の値。
		"landed": {ExecutionClassExecuted, false}, "land_sent": {ExecutionClassWait, false},
		"land_unconfirmed": {ExecutionClassWait, true}, "land_refused": {ExecutionClassCancel, false},
		"content_mismatch": {ExecutionClassWait, true}, "reflect_started": {ExecutionClassWait, false},
		"reflect_failed": {ExecutionClassCancel, false}, "waiting_delegate": {ExecutionClassWait, false},
		"waiting_outside": {ExecutionClassWait, false}, "delegate_ended": {ExecutionClassCancel, false},
		"waiting_fix_check": {ExecutionClassWait, false},
		// 昇格の前の検査。
		"gate_failed": {ExecutionClassCancel, false}, "gate_unavailable": {ExecutionClassWait, false},
	}
	values := ExecutionResultValues()
	if len(values) != 29 || len(want) != 29 {
		t.Fatalf("len(ExecutionResultValues()) = %d, want 29", len(values))
	}
	seen := map[ExecutionResult]bool{}
	for _, v := range values {
		if seen[v] {
			t.Errorf("duplicate result %q", v)
		}
		seen[v] = true
		w, ok := want[v]
		if !ok {
			t.Errorf("unexpected result %q", v)
			continue
		}
		if c, ok := v.Class(); !ok || c != w.class {
			t.Errorf("%q class = %q (ok=%v), want %q", v, c, ok, w.class)
		}
		if v.Counts() != w.counts {
			t.Errorf("%q Counts() = %v, want %v", v, v.Counts(), w.counts)
		}
		if got, ok := ParseExecutionResult(string(v)); !ok || got != v {
			t.Errorf("ParseExecutionResult(%q) = %q, %v", v, got, ok)
		}
	}
	for v := range want {
		if !seen[v] {
			t.Errorf("result %q missing from ExecutionResultValues()", v)
		}
	}
	for _, s := range []string{"", "MERGED", "success"} {
		if _, ok := ParseExecutionResult(s); ok {
			t.Errorf("ParseExecutionResult(%q) ok = true, want false", s)
		}
	}
	if _, ok := ExecutionResult("bogus").Class(); ok {
		t.Error("Class() of unknown result ok = true")
	}
	if ActivityActionOpExecute != "op_execute" {
		t.Errorf("ActivityActionOpExecute = %q", ActivityActionOpExecute)
	}
}
