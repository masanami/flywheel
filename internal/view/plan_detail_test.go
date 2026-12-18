package view_test

import (
	"encoding/json"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// AC-b93c0d73: 選択肢に example の文がある計画では、承認の要約の API が、その文を選択肢ごとに返す（空の選択肢は null）。
func TestApprovalSummary_ReturnsEachOptionExample(t *testing.T) {
	why, none := "いまの動きのまま進む。", (*string)(nil)
	p := &core.ApprovalPreview{
		Kind: core.ApprovalKindPlan,
		PlanTopics: []core.PlanTopicView{{Title: "論点", Decision: "決めた", Questions: []core.PlanQuestionView{{
			Number: 1, Question: "どちらにするか", Recommended: 1,
			Options: []core.StageOption{{Label: "A", Example: &why}, {Label: "B", Example: none}},
		}}}},
	}
	s := view.FromApprovalPreview(p, nil).Approval
	if s.Plan == nil || len(s.Plan.Topics) != 1 || len(s.Plan.Topics[0].Questions) != 1 {
		t.Fatalf("plan = %+v", s.Plan)
	}
	raw, err := json.Marshal(s.Plan.Topics[0].Questions[0].Options)
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"example":"いまの動きのまま進む。","label":"A"},{"example":null,"label":"B"}]`; string(raw) != want {
		t.Errorf("options = %s, want %s", raw, want)
	}
}

// 課題の詳細の plans[] は、版ごとの brief と tasks[] を返す。無い版は brief が null・tasks が []。既にある欄は変わらない。
func TestFromPlans_CarriesBriefAndTasksPerVersion(t *testing.T) {
	flow, reason := "impl", "簡略で足りる"
	impl, review := 1.5, 0.5
	plans := []core.Plan{{Version: 1, Body: "B1"}, {Version: 2, Body: "B2"}}
	briefs := map[int]*core.PlanBrief{2: {What: "何を", Why: "なぜ"}}
	tasks := map[int][]core.PlanTaskView{
		1: {{Key: "a", ID: "T-1", Title: "前", DependsOn: []string{}, Status: "done"}},
		2: {
			{Key: "a", Title: "最初", DependsOn: []string{}, PlannedFlow: flow, FlowReason: reason, BudgetImplUSD: &impl, BudgetReviewUSD: &review},
			{Key: "b", Title: "次", DependsOn: []string{"a"}},
		},
	}
	out := view.FromPlans(plans, nil, briefs, tasks)
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got[0]["brief"] != nil {
		t.Errorf("version 1 brief = %v, want null", got[0]["brief"])
	}
	v1 := got[0]["tasks"].([]any)[0].(map[string]any)
	if v1["id"] != "T-1" || v1["key"] != "a" || v1["status"] != "done" || v1["planned_flow"] != nil {
		t.Errorf("version 1 task = %v", v1)
	}
	if b := got[1]["brief"].(map[string]any); b["what"] != "何を" || b["why"] != "なぜ" {
		t.Errorf("version 2 brief = %v", b)
	}
	v2 := got[1]["tasks"].([]any)
	a, b := v2[0].(map[string]any), v2[1].(map[string]any)
	if a["id"] != "a" || a["planned_flow"] != "impl" || a["flow_reason"] != reason || a["budget_impl_usd"] != 1.5 || a["budget_review_usd"] != 0.5 || a["status"] != nil {
		t.Errorf("version 2 task a = %v", a)
	}
	// 枠の無いタスク（版 1 の a・版 2 の b）は、キーがあって値が null。
	for name, task := range map[string]map[string]any{"version 1 a": v1, "version 2 b": b} {
		for _, k := range []string{"budget_impl_usd", "budget_review_usd"} {
			if v, ok := task[k]; !ok || v != nil {
				t.Errorf("%s %s = %v (present=%v), want present null", name, k, v, ok)
			}
		}
	}
	if deps := b["depends_on"].([]any); len(deps) != 1 || deps[0] != "a" || b["planned_flow"] != nil || b["flow_reason"] != nil {
		t.Errorf("version 2 task b = %v", b)
	}
	// 計画に版が無いときの tasks は [] で、本文・論点などの既にある欄は同じ。
	empty := view.FromPlans([]core.Plan{{Version: 3, Body: "B3"}}, nil, nil, nil)
	if m := marshal(t, empty); m != `[{"body":"B3","brief":null,"created_at":"0001-01-01T00:00:00.000Z","spec":null,"tasks":[],"topics":[],"version":3}]` {
		t.Errorf("empty = %s", m)
	}
}
