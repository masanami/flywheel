package cli

import (
	"os"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// flywheel pass（提案の見送り。#1575）。

// createProposalForCase は、ワークスペースの最初の課題として提案を作る（網羅の試験の準備）。
func createProposalForCase(t *testing.T, ws string) string {
	t.Helper()
	id := createPlannedForCase(t, ws)
	coretest.InsertSourceBinding(t, ws, 1, "src", "o/r#1", "https://example.invalid/1", "v2:x", "open", "in_policy", "2026-01-01T00:00:00.000Z")
	return id
}

// proposalChallenge は取り込み元の Issue を持つ計画の承認待ちの課題を作って ID を返す。
func proposalChallenge(t *testing.T, ws string) string {
	t.Helper()
	id := planPendingChallenge(t, ws)
	coretest.InsertSourceBinding(t, ws, 1, "src", "o/r#1", "https://example.invalid/1", "v2:x", "open", "in_policy", "2026-01-01T00:00:00.000Z")
	return id
}

func TestPass_RecordsPassedAndReturnsToClassifiedP4WithoutStartingACycle(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	id := proposalChallenge(t, ws)

	got := runJSON(t, ws, "pass", id, "--reason", "いまはやらない", "--relayed", "--session", "s-p", "--quote", "q-p")

	c := got["challenge"].(map[string]any)
	if c["status"] != "classified" || c["priority"] != "P4" {
		t.Errorf("challenge = %v", c)
	}
	ap := got["approval"].(map[string]any)
	if ap["kind"] != "plan" || ap["decision"] != "passed" || ap["reason"] != "いまはやらない" {
		t.Errorf("approval = %v", ap)
	}
	if cyc, ok := got["cycle"]; ok {
		t.Errorf("pass must not start a cycle: cycle = %v", cyc)
	}
	requireRelayedRecorded(t, ws, "s-p", "q-p")
}

func TestPass_RefusesWithoutRecording(t *testing.T) {
	ws := initializedWorkspace(t)
	id := proposalChallenge(t, ws)
	manual := planPendingChallenge(t, ws)

	requireErrorCode(t, []string{"pass", id, "--workspace", ws}, 1, CodeTTYRequired)
	requireErrorCode(t, []string{"pass", id, "--relayed", "--workspace", ws}, 2, CodeUsageError)
	requireErrorCode(t, []string{"pass", manual, "--relayed", "--session", "s", "--quote", "q", "--workspace", ws}, 1, CodeValidationFailed)
	t.Setenv(core.DelegatedRunEnvVar, "run-1")
	requireErrorCode(t, []string{"pass", id, "--relayed", "--session", "s", "--quote", "q", "--workspace", ws}, 1, CodeVerificationRejected)
	if err := os.Unsetenv(core.DelegatedRunEnvVar); err != nil {
		t.Fatal(err)
	}

	for _, c := range []string{id, manual} {
		if got := workStatus(t, ws, c); got != "awaiting_plan_approval" {
			t.Errorf("%s status = %q, want unchanged", c, got)
		}
	}
	if logs := activityAfters(t, ws, "pass"); len(logs) != 0 {
		t.Errorf("pass logs = %v, want none", logs)
	}
}
