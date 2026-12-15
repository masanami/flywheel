package view

import (
	"encoding/json"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 推奨による仮決めの印（by_recommendation）は、既定の一覧と --all の一覧の両方へ、真偽値のキーとして写る。
func TestProvisionalDecision_ByRecommendationIsMapped(t *testing.T) {
	t.Parallel()
	for _, by := range []bool{true, false} {
		d := core.ProvisionalDecision{ID: "PD-1", ChallengeID: "C-1", Kind: core.ProvisionalKindAnswer, ByRecommendation: by}
		for name, v := range map[string]any{"default": FromProvisionalDecision(d), "all": FromProvisionalDecisionWithStatus(d)} {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var m map[string]any
			if err := json.Unmarshal(b, &m); err != nil {
				t.Fatal(err)
			}
			if got, ok := m["by_recommendation"].(bool); !ok || got != by {
				t.Errorf("%s: by_recommendation = %v, want the boolean %v", name, m["by_recommendation"], by)
			}
		}
	}
}
