package cli

import (
	"os"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// flywheel priority（分類した後の課題の優先度を変える。flywheel#1726）。

func TestPriority_ChangesPlanPendingChallengeAndLogsBeforeAfterRelayed(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	id := planPendingChallenge(t, ws) // P0 で分類した計画の承認待ち

	got := runJSON(t, ws, "priority", id, "P3", "--relayed", "--session", "s-pr", "--quote", "P3 に下げて")

	c := got["challenge"].(map[string]any)
	if c["status"] != "awaiting_plan_approval" || c["priority"] != "P3" {
		t.Errorf("challenge = %v", c)
	}
	if cyc, ok := got["cycle"]; ok {
		t.Errorf("priority must not start a cycle: cycle = %v", cyc)
	}
	requireRelayedRecorded(t, ws, "s-pr", "P3 に下げて")
	logs := activityAfters(t, ws, "priority")
	if len(logs) != 1 || logs[0]["priority"] != "P3" {
		t.Errorf("priority logs = %v", logs)
	}
}

func TestPriority_InProgressFromP4(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	id := createForCase(t, ws)
	runJSON(t, ws, "classify", id, "--priority", "P4")
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "in_progress")

	got := runJSON(t, ws, "priority", id, "P2", "--relayed", "--session", "s", "--quote", "q")
	if c := got["challenge"].(map[string]any); c["status"] != "in_progress" || c["priority"] != "P2" {
		t.Errorf("challenge = %v", c)
	}
}

func TestPriority_RefusesWithoutRecording(t *testing.T) {
	ws := initializedWorkspace(t)
	id := planPendingChallenge(t, ws)
	unclassified := createForCase(t, ws)
	rel := []string{"--relayed", "--session", "s", "--quote", "q", "--workspace", ws}

	requireErrorCode(t, []string{"priority", id, "P3", "--workspace", ws}, 1, CodeTTYRequired)
	requireErrorCode(t, []string{"priority", id, "P3", "--relayed", "--workspace", ws}, 2, CodeUsageError)
	requireErrorCode(t, []string{"priority", id, "--workspace", ws}, 2, CodeUsageError)
	requireErrorCode(t, append([]string{"priority", id, "P5"}, rel...), 1, CodeValidationFailed)
	requireErrorCode(t, append([]string{"priority", unclassified, "P3"}, rel...), 1, CodeInvalidTransition)
	requireErrorCode(t, append([]string{"priority", "C-99", "P3"}, rel...), 1, CodeNotFound)
	t.Setenv(core.DelegatedRunEnvVar, "run-1")
	requireErrorCode(t, append([]string{"priority", id, "P3"}, rel...), 1, CodeVerificationRejected)
	if err := os.Unsetenv(core.DelegatedRunEnvVar); err != nil {
		t.Fatal(err)
	}

	if c := runJSON(t, ws, "show", id)["challenge"].(map[string]any); c["priority"] != "P0" {
		t.Errorf("priority = %v, want unchanged P0", c["priority"])
	}
	if c := runJSON(t, ws, "show", unclassified)["challenge"].(map[string]any); c["status"] != "unclassified" {
		t.Errorf("unclassified status = %v", c["status"])
	}
	if logs := activityAfters(t, ws, "priority"); len(logs) != 0 {
		t.Errorf("priority logs = %v, want none", logs)
	}
}
