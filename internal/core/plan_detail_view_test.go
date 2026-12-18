package core

// このファイルは、課題の詳細（show）が計画の版ごとに承認の本文（PlanBriefs）とタスク（PlanTasks）を返すことを、実ストアで確かめる。

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
)

// planDetailSpec は j2FlowContext の宣言で検査した計画の出力へ、承認の本文（brief。nil なら書かない）を足した spec。
// タスクは a（簡略なフロー）と、a に依存する b（重い実装）。どちらも flow_reason あり。
func planDetailSpec(t *testing.T, brief any, withBrief bool) string {
	t.Helper()
	out := j2PlanOutput(func(m map[string]any) {
		a := j2TestTask("a", "flow-repo", "light")
		a["flow_reason"] = "文書だけの変更なので簡略なフローで足りる"
		b := j2TestTask("b", "flow-repo", "impl")
		b["flow_reason"] = "戻せないものに触る"
		b["depends_on"] = []string{"a"}
		for _, task := range []map[string]any{a, b} {
			task["budget_impl_usd"], task["budget_review_usd"] = 1.0, 0.5
		}
		m["tasks"] = []any{a, b}
		m["uses_integration"] = true
		if withBrief {
			m["approval_brief"] = brief
		}
	})
	v, reason := validateJ2OutputReason(out, j2FlowContext(t))
	if reason != "" {
		t.Fatalf("validate: %s", reason)
	}
	spec := string(v.Spec)
	if withBrief {
		// 検査は使えない本文を捨てるので、検査に外れた本文は記録へ直接書いて作る。
		var m map[string]any
		if err := json.Unmarshal([]byte(spec), &m); err != nil {
			t.Fatal(err)
		}
		m["approval_brief"] = brief
		b, _ := json.Marshal(m)
		spec = string(b)
	}
	return spec
}

func insertPlanVersion(t *testing.T, f *delegateFixture, id string, version int, spec string) {
	t.Helper()
	cid, _ := parseChallengeID(id)
	err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (?, ?, ?, ?, ?)`,
			cid, version, "PLAN-BODY-v", "2026-09-26T00:00:00.000Z", spec)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// 版ごとに本文とタスクを読む。承認済みの版はタスクの ID、承認待ちの版は計画の識別子で前提を出し、版どうしの値は混ざらない。
func TestChallengeDetail_PlanBriefsAndTasksAreReadPerVersion(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	// 版 1: 承認済み（本文なし。タスク 1 つ・フローあり）。
	id := f.newInProgress(t, "light", "P2", plannedFlowSpec(t, "flow-repo", "light", func(task map[string]any) {
		task["flow_reason"] = "版 1 の理由"
	}))
	// 版 2: 本文あり・タスク 2 つ。版 3: 検査に外れた（長すぎる）本文。
	insertPlanVersion(t, f, id, 2, planDetailSpec(t, map[string]any{"what": "版 2 の何を", "why": "版 2 のなぜ"}, true))
	insertPlanVersion(t, f, id, 3, planDetailSpec(t, map[string]any{"what": strings.Repeat("あ", 401), "why": "なぜ"}, true))
	// 版 5: フローの無い操作の 1 タスク（統合先を使わない）。
	noFlow, reason := validateJ2OutputReason(j2PlanOutput(func(m map[string]any) {
		task := j2TestTask("solo", "brief-repo", "brief")
		task["budget_impl_usd"], task["budget_review_usd"] = 1.0, 0.5
		m["tasks"] = []any{task}
	}), j2FlowContext(t))
	if reason != "" {
		t.Fatal(reason)
	}
	insertPlanVersion(t, f, id, 5, string(noFlow.Spec))
	// 版 6: 枠を書かない 2 タスクの計画（検査は枠なしを通さないので、spec から枠を消して直接書く）。
	var noBudget map[string]any
	if err := json.Unmarshal([]byte(planDetailSpec(t, nil, false)), &noBudget); err != nil {
		t.Fatal(err)
	}
	for _, task := range noBudget["tasks"].([]any) {
		delete(task.(map[string]any), "budget_impl_usd")
		delete(task.(map[string]any), "budget_review_usd")
	}
	nb, _ := json.Marshal(noBudget)
	insertPlanVersion(t, f, id, 6, string(nb))
	// 版 4: 構造化していない計画（spec なし）。
	cid, _ := parseChallengeID(id)
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO task_plan (challenge_id, version, body, created_at) VALUES (?, 4, 'LEGACY', '2026-09-27T00:00:00.000Z')`, cid)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	d, err := f.s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	// 本文: 版 2 だけ。無い版・検査に外れた版・構造化していない版には載らない。
	if len(d.PlanBriefs) != 1 || d.PlanBriefs[2] == nil || d.PlanBriefs[2].What != "版 2 の何を" || d.PlanBriefs[2].Why != "版 2 のなぜ" {
		t.Errorf("PlanBriefs = %+v, want only version 2", d.PlanBriefs)
	}
	// 版 1（承認済み）: タスクの行がある。ID・状態・フロー・理由を出す。
	v1 := d.PlanTasks[1]
	if len(v1) != 1 || v1[0].ID == "" || v1[0].Identifier() != v1[0].ID || v1[0].PlannedFlow != "impl" || v1[0].FlowReason != "版 1 の理由" || v1[0].Status == "" {
		t.Errorf("PlanTasks[1] = %+v", v1)
	}
	// 版 2（承認待ち）: 識別子は key、前提も key。フローの無いタスクはフローも理由も空。値は版 1 と混ざらない。
	v2 := d.PlanTasks[2]
	if len(v2) != 2 {
		t.Fatalf("PlanTasks[2] = %+v, want 2 tasks", v2)
	}
	if v2[0].Identifier() != "a" || v2[0].ID != "" || v2[0].PlannedFlow != "impl" || v2[0].FlowReason != "文書だけの変更なので簡略なフローで足りる" || v2[0].Status != "" {
		t.Errorf("PlanTasks[2][0] = %+v", v2[0])
	}
	if v2[1].Identifier() != "b" || len(v2[1].DependsOn) != 1 || v2[1].DependsOn[0] != "a" || v2[1].PlannedFlow != "impl-heavy" || v2[1].FlowReason != "戻せないものに触る" {
		t.Errorf("PlanTasks[2][1] = %+v", v2[1])
	}
	if v1[0].FlowReason == v2[0].FlowReason {
		t.Errorf("flow reasons of version 1 and 2 are mixed: %q", v1[0].FlowReason)
	}
	// 検査に外れた本文の版のタスクは読める。構造化していない版は何も持たない。
	if len(d.PlanTasks[3]) != 2 {
		t.Errorf("PlanTasks[3] = %+v, want 2 tasks", d.PlanTasks[3])
	}
	if v5 := d.PlanTasks[5]; len(v5) != 1 || v5[0].PlannedFlow != "" || v5[0].FlowReason != "" || len(v5[0].DependsOn) != 0 {
		t.Errorf("PlanTasks[5] = %+v, want one task without a flow", v5)
	}
	// 枠: 書いた版 2 の a・b は実装 1.0・レビュー対応 0.5。書かない 2 タスクの版 6 は両方 nil。
	for _, task := range v2 {
		if task.BudgetImplUSD == nil || *task.BudgetImplUSD != 1.0 || task.BudgetReviewUSD == nil || *task.BudgetReviewUSD != 0.5 {
			t.Errorf("PlanTasks[2] %s budgets = %v/%v, want 1.0/0.5", task.Identifier(), task.BudgetImplUSD, task.BudgetReviewUSD)
		}
	}
	if len(d.PlanTasks[6]) != 2 {
		t.Fatalf("PlanTasks[6] = %+v, want 2 tasks", d.PlanTasks[6])
	}
	for _, task := range d.PlanTasks[6] {
		if task.BudgetImplUSD != nil || task.BudgetReviewUSD != nil {
			t.Errorf("PlanTasks[6] %s budgets = %v/%v, want nil", task.Identifier(), task.BudgetImplUSD, task.BudgetReviewUSD)
		}
	}
	if _, ok := d.PlanTasks[4]; ok {
		t.Errorf("PlanTasks[4] = %+v, want none", d.PlanTasks[4])
	}
}
