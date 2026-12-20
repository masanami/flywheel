package view

import (
	"encoding/json"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 説明を持つ下書きの保留の問いの一覧は、全文・題名・読む文つきで API の形に写り、説明の無い保留は null になる。
func TestFromUnansweredHold_SpecQuestions(t *testing.T) {
	t.Parallel()
	dc := "決まりが変わる"
	h := core.UnansweredHold{SpecDraftQuestionList: []core.SpecDraftQuestion{{
		Question: "全文", Title: "題名", Recommended: 1, Reason: "理由",
		Options: []core.SpecDraftOption{{Label: "A"}, {Label: "B"}},
		OwnerText: &core.SpecOwnerText{Why: "なぜ", Now: "いま", RecommendedReason: "おすすめ",
			Options: []core.SpecOwnerTextOption{{Name: "a", Effect: "e", DecisionChange: &dc}, {Name: "b", Effect: "f"}}},
	}, {Question: "全文2", Options: []core.SpecDraftOption{{Label: "C"}, {Label: "D"}}, Recommended: 2, Reason: "r", OwnerTextUnusedReason: "読む文が無い"}}}
	b, err := json.Marshal(FromUnansweredHold("w", h))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		SpecQuestions []struct {
			Title     *string `json:"title"`
			Question  string  `json:"question"`
			OwnerText *struct {
				Why     string `json:"why"`
				Options []struct {
					DecisionChange *string `json:"decision_change"`
				} `json:"options"`
			} `json:"owner_text"`
			Unused *string `json:"owner_text_unused_reason"`
		} `json:"spec_questions"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	q := got.SpecQuestions
	if len(q) != 2 || q[0].Title == nil || *q[0].Title != "題名" || q[0].OwnerText == nil || q[0].OwnerText.Why != "なぜ" ||
		q[0].OwnerText.Options[0].DecisionChange == nil || q[0].OwnerText.Options[1].DecisionChange != nil ||
		q[1].Title != nil || q[1].OwnerText != nil || q[1].Unused == nil || q[1].Question != "全文2" {
		t.Fatalf("spec_questions = %s", b)
	}
	b, _ = json.Marshal(FromUnansweredHold("w", core.UnansweredHold{}))
	var none map[string]any
	_ = json.Unmarshal(b, &none)
	if v, ok := none["spec_questions"]; !ok || v != nil {
		t.Errorf("spec_questions = %v, want null", v)
	}
}
