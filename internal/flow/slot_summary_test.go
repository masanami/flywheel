package flow

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// 枠（slot）の空きを待っている実行の要約は、順番待ちであること・枠の名前・待っているステップを含む（#1968）。
func TestSummaryShowsTheSlotARunIsQueuedFor(t *testing.T) {
	st := &runstate.State{
		Workflow: runstate.WorkflowRef{ID: "ticket-light"},
		Status:   runstate.StatusRunning,
		Units: []*runstate.Unit{{Key: "main", Status: runstate.StatusRunning, CurrentStep: "quality",
			SlotWait: &runstate.SlotWait{Step: "quality", Slot: "heavy-check", Limit: 1, Since: "2026-12-14T00:00:00Z"}}},
	}
	got := summarize(&runView{State: st}, 0, "")
	for _, want := range []string{"queued for slot heavy-check", "before step quality", "up to 1 at a time"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary = %q, want it to contain %q", got, want)
		}
	}
	st.Units[0].SlotWait = nil
	if got := summarize(&runView{State: st}, 0, ""); strings.Contains(got, "queued") || !strings.Contains(got, "at step quality") {
		t.Errorf("summary without a wait = %q", got)
	}
}
