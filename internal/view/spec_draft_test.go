package view_test

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

func TestShowResponse_SpecDraftBaseAndLandsSpec(t *testing.T) {
	empty := marshal(t, view.FromChallengeDetail(&core.ChallengeDetail{Tasks: []core.Task{{ID: "T-1"}}}))
	for _, want := range []string{`"spec_base_path":null`, `"spec_is_draft":false`, `"lands_spec":false`} {
		if !strings.Contains(empty, want) {
			t.Errorf("show lacks %s: %s", want, empty)
		}
	}
	spec, base := ".flywheel/specs/x.md", "docs/x.md"
	got := marshal(t, view.FromChallengeDetail(&core.ChallengeDetail{
		Challenge: core.Challenge{SpecPath: &spec, SpecBasePath: &base},
		Tasks:     []core.Task{{ID: "T-1", LandsSpec: true}},
	}))
	for _, want := range []string{`"spec_base_path":"docs/x.md"`, `"spec_is_draft":true`, `"lands_spec":true`} {
		if !strings.Contains(got, want) {
			t.Errorf("show lacks %s: %s", want, got)
		}
	}
}

func TestShowResponse_SpecRoundsAreAlwaysAnArray(t *testing.T) {
	if got := marshal(t, view.FromChallengeDetail(&core.ChallengeDetail{Tasks: []core.Task{{ID: "T-1"}}})); !strings.Contains(got, `"spec_rounds":[]`) {
		t.Errorf("show lacks an empty spec_rounds: %s", got)
	}
	got := marshal(t, view.FromChallengeDetail(&core.ChallengeDetail{
		Tasks: []core.Task{{ID: "T-1"}},
		SpecRounds: []core.SpecDraftRound{{Attempt: 2,
			Unasked:        []core.SpecUnaskedPoint{{Kind: core.SpecUnaskedMinor, Section: "全体", Point: "句読点", Note: ""}},
			SecondCritique: &core.SpecSecondCritique{Rounds: 1, Replaced: 0, Text: "2 人目の批評は別の会社の AI（Codex）が行った"}}},
	}))
	for _, want := range []string{`"attempt":2`, `"kind":"minor"`, `"kind_label":"軽い指摘"`, `"point":"句読点"`, `"replaced":0`, `"reasons":[]`, `"unasked_unreadable":false`} {
		if !strings.Contains(got, want) {
			t.Errorf("show lacks %s: %s", want, got)
		}
	}
}
