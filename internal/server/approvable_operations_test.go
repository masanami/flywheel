package server

import (
	"context"
	"slices"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// #1484: 完了確認待ちより前の release は、status API が承認できない理由つきで返し、課題のカードの
// approve_operation にも数えない。完了確認待ちの release は承認できる。
func TestStatusAndCardAPI_ReleaseBeforeCompletionIsNotApprovable(t *testing.T) {
	ws := browseWorkspace(t) // C-1・C-2（未分類）
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, cid := range []string{"C-1", "C-2"} {
		if _, err := st.CreateOperation(ctx, core.ChannelCLI, core.OperationInput{ChallengeID: cid, Kind: "release", Summary: "s-" + cid}); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()
	coretest.SetChallengeStatus(t, ws, 1, "verifying")
	coretest.SetChallengeStatus(t, ws, 2, "awaiting_completion_approval")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})

	ops := mustJSON(t, port, "/api/v1/workspaces/w/status")["needs_human"].(map[string]any)["operations"].([]any)
	byChallenge := map[string]map[string]any{}
	for _, o := range ops {
		m := o.(map[string]any)
		byChallenge[m["challenge_id"].(string)] = m
	}
	if m := byChallenge["C-1"]; m == nil || m["approvable"] != false || m["approval_blocked_reason"] != "before_completion" {
		t.Errorf("C-1 operation = %+v, want approvable=false and before_completion", m)
	}
	if m := byChallenge["C-2"]; m == nil || m["approvable"] != true || m["approval_blocked_reason"] != nil {
		t.Errorf("C-2 operation = %+v, want approvable=true", m)
	}
	if got := strs(cardOf(t, port, "C-1")["next_human_actions"]); slices.Contains(got, "approve_operation") {
		t.Errorf("C-1 next_human_actions = %v, must not contain approve_operation", got)
	}
	if got := strs(cardOf(t, port, "C-2")["next_human_actions"]); !slices.Contains(got, "approve_operation") {
		t.Errorf("C-2 next_human_actions = %v, want approve_operation", got)
	}
}
