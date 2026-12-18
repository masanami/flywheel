package view

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// 変化の無い確認（observation_unchanged が真）の要素だけが、件数と最後の確認の始まりを出す（AC-f1ce73a5）。
func TestFromRun_ObservationFieldsOnlyForUnchangedObservations(t *testing.T) {
	start := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)
	last := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC)
	decode := func(r core.Run) map[string]any {
		b, err := json.Marshal(FromRun(r))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := decode(core.Run{ID: "R-1", Kind: core.RunKindContract, StartedAt: start, ObservationUnchanged: true, ObservationCount: 120, ObservationLastStartedAt: &last})
	if m["observation_count"] != float64(120) || m["observation_last_started_at"] != FormatTimestamp(last) {
		t.Errorf("bundle row = %v, want count 120 and the last observation time", m)
	}
	m = decode(core.Run{ID: "R-2", Kind: core.RunKindContract, StartedAt: start, ObservationUnchanged: true})
	if m["observation_count"] != float64(1) || m["observation_last_started_at"] != FormatTimestamp(start) {
		t.Errorf("unbundled marked row = %v, want count 1 and its own start", m)
	}
	m = decode(core.Run{ID: "R-3", Kind: core.RunKindContract, StartedAt: start})
	if _, ok := m["observation_count"]; ok {
		t.Errorf("unmarked row has observation_count: %v", m)
	}
	if _, ok := m["observation_last_started_at"]; ok {
		t.Errorf("unmarked row has observation_last_started_at: %v", m)
	}
}

// 束の最後の確認の run の ID は、寄せて消した確認の ID ではなく、実在する束の最後の行の ID を出す（AC-f1585e0e）。
func TestFromRunObservationGroups_NeverExposesAMergedAwayRunID(t *testing.T) {
	at := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)
	out := FromRunObservationGroups([]core.RunObservationGroup{{
		Count: 3, FirstRunID: "R-2", LastRunID: "R-2", FirstAt: at, LastAt: at, LastObservationRunID: "R-4",
	}})
	if len(out) != 1 || out[0].LastObservationRunID != "R-2" {
		t.Fatalf("groups = %+v, want last_observation_run_id R-2 (the existing row)", out)
	}
}
