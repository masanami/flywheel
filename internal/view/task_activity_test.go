package view

import (
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

func TestFromTaskActivity(t *testing.T) {
	if FromTaskActivity(nil) != nil {
		t.Fatal("nil must stay nil")
	}
	at := time.Date(2026, 12, 2, 1, 23, 0, 0, time.UTC)
	got := FromTaskActivity(&core.TaskActivity{Kind: core.TaskActivityUnconfirmed, ConfirmedAt: &at})
	if got.Kind != "unconfirmed" || got.ConfirmedAt == nil || *got.ConfirmedAt != FormatTimestamp(at) || got.CycleRunning {
		t.Fatalf("got %+v", got)
	}
}

func TestClosedSets_TaskActivityCodes(t *testing.T) {
	for _, cs := range ClosedSets() {
		if cs.Name != "TASK_ACTIVITY_CODES" {
			continue
		}
		want := []string{"ai_working", "machine_processing", "awaiting_human", "unconfirmed", "awaiting_resume"}
		if len(cs.Codes) != len(want) {
			t.Fatalf("codes %v", cs.Codes)
		}
		for i := range want {
			if cs.Codes[i] != want[i] {
				t.Fatalf("codes %v", cs.Codes)
			}
		}
		return
	}
	t.Fatal("TASK_ACTIVITY_CODES missing")
}
