package core

import (
	"os"
	"reflect"
	"testing"
)

// 5 つの欄（と、同じ仕組みの同時に動かす数）を、読める・読めない（3 通りの壊し方）・ファイルが無い・直った、の 4 通りで確かめる
// （docs/features/settings-apply-to-running-cycle.md §宣言を読めないとき「最後に読めた値で続く」「ファイルが無い」「直れば新しい値になる」）。
// 始めの値 → 読めた値 A → 壊す → B で直す、の順で、壊れている間は A（始めの値でも既定値でもない）が返る。
func TestLiveDeclaration_FiveFieldsFourWays(t *testing.T) {
	t.Parallel()
	start := func() *AgentDeclaration {
		d := defaultAgentDeclaration()
		d.Autonomy, d.Supervisor, d.AutoCycle = AutonomyDelegated, true, true
		d.CycleBudgetUSD, d.MaxRunBudgetUSD, d.MaxParallelRuns = 11, 22, 7
		d.SizeBudgetsUSD.S.Impl = 9
		return d
	}
	size := func(impl float64) string {
		return `{"size_budgets_usd":{"S":{"impl":` + ftoa(impl) + `,"review":25},"M":{"impl":50,"review":30},"L":{"impl":100,"review":40}}}`
	}
	cases := []struct {
		name       string
		a, b       string // 読める値 A と、直した後の値 B（宣言の本文）
		got        func(*AgentDeclaration) any
		wantA      any
		wantB      any
		wantStart  any
		wantAbsent any // ファイルが無いときの既定値
	}{
		{name: "autonomy", a: `{"autonomy":"cautious"}`, b: `{"autonomy":"standard"}`,
			got: func(d *AgentDeclaration) any { return d.Mode() }, wantA: AutonomyCautious, wantB: AutonomyStandard, wantStart: AutonomyDelegated, wantAbsent: AutonomyStandard},
		{name: "supervisor (the source of the autonomy fallback)", a: `{"supervisor":false}`, b: `{"supervisor":true}`,
			got: func(d *AgentDeclaration) any { return d.Mode() }, wantA: AutonomyCautious, wantB: AutonomyStandard, wantStart: AutonomyDelegated, wantAbsent: AutonomyStandard},
		{name: "auto_cycle", a: `{"auto_cycle":false}`, b: `{"auto_cycle":true}`,
			got: func(d *AgentDeclaration) any { return d.AutoCycle }, wantA: false, wantB: true, wantStart: true, wantAbsent: true},
		{name: "cycle_budget_usd", a: `{"cycle_budget_usd":55}`, b: `{"cycle_budget_usd":66}`,
			got: func(d *AgentDeclaration) any { return d.CycleBudgetUSD }, wantA: 55.0, wantB: 66.0, wantStart: 11.0, wantAbsent: defaultCycleBudgetUSD},
		{name: "max_run_budget_usd", a: `{"max_run_budget_usd":120}`, b: `{"max_run_budget_usd":130}`,
			got: func(d *AgentDeclaration) any { return d.MaxRunBudgetUSD }, wantA: 120.0, wantB: 130.0, wantStart: 22.0, wantAbsent: defaultMaxRunBudgetUSD},
		{name: "size_budgets_usd", a: size(12), b: size(13),
			got: func(d *AgentDeclaration) any { return d.SizeBudgetsUSD.S.Impl }, wantA: 12.0, wantB: 13.0, wantStart: 9.0, wantAbsent: defaultSizeBudgetsUSD.S.Impl},
		{name: "max_parallel_runs", a: `{"max_parallel_runs":3}`, b: `{"max_parallel_runs":5}`,
			got: func(d *AgentDeclaration) any { return d.MaxParallelRuns }, wantA: 3, wantB: 5, wantStart: 7, wantAbsent: defaultMaxParallelRuns},
	}
	breakages := map[string]string{"truncated json": `{"cycle_budget_usd": `, "zero cycle budget": `{"cycle_budget_usd": 0}`, "unknown key": `{"no_such_key": 1}`}
	for _, tc := range cases {
		for breakName, broken := range breakages {
			t.Run(tc.name+"/"+breakName, func(t *testing.T) {
				t.Parallel()
				s := newStoreForTest(t)
				st := start()
				// 1 度も読めていない間に壊れていれば、サイクルの始めの値で続く（読めたことが無い）。
				writeAgentJSONAt(t, s.Workspace(), broken)
				if got := tc.got(s.liveDeclaration(st)); got != tc.wantStart {
					t.Fatalf("never read + broken: %v, want the start value %v", got, tc.wantStart)
				}
				// 読める。
				writeAgentJSONAt(t, s.Workspace(), tc.a)
				if got := tc.got(s.liveDeclaration(st)); got != tc.wantA {
					t.Fatalf("readable: %v, want %v", got, tc.wantA)
				}
				// 壊れた間は、最後に読めた値 A で続く（始めの値でも既定値でもない）。
				writeAgentJSONAt(t, s.Workspace(), broken)
				if got := tc.got(s.liveDeclaration(st)); got != tc.wantA {
					t.Fatalf("broken: %v, want the last readable value %v", got, tc.wantA)
				}
				// 直れば、新しい値。
				writeAgentJSONAt(t, s.Workspace(), tc.b)
				if got := tc.got(s.liveDeclaration(st)); got != tc.wantB {
					t.Fatalf("fixed: %v, want %v", got, tc.wantB)
				}
				// ファイルが無ければ、最後に読めた値ではなく既定値。
				if err := os.Remove(agentFilePath(s.Workspace())); err != nil {
					t.Fatal(err)
				}
				if got := tc.got(s.liveDeclaration(st)); got != tc.wantAbsent {
					t.Fatalf("no file: %v, want the default %v", got, tc.wantAbsent)
				}
			})
		}
	}
}

// 5 つの欄は同じ 1 回の読み込みの値をまとめて持つ。読み直した値を重ねても、渡した宣言（3 つの側が共有する）と、ほかの欄は変わらない。
func TestLiveDeclaration_OverlaysOnlyTheFieldsAndDoesNotChangeTheSharedDeclaration(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	start := defaultAgentDeclaration()
	start.PrimaryEngine, start.CyclePollIntervalSec, start.JudgmentBudgetUSD.J1 = "codex", 77, 9
	before := *start
	writeAgentJSONAt(t, s.Workspace(), `{"cycle_budget_usd":55,"auto_cycle":false,"autonomy":"cautious","max_run_budget_usd":120,"primary_engine":"claude","cycle_poll_interval_sec":5}`)
	got := s.liveDeclaration(start)
	if got == start {
		t.Fatal("liveDeclaration returned the shared declaration itself, want a copy")
	}
	if !reflect.DeepEqual(*start, before) {
		t.Errorf("the shared declaration was changed: %+v", start)
	}
	if got.CycleBudgetUSD != 55 || got.AutoCycle || got.Mode() != AutonomyCautious || got.MaxRunBudgetUSD != 120 {
		t.Errorf("overlay = %+v", got)
	}
	// 5 つ以外の欄は、サイクルの始めの値のまま。
	if got.PrimaryEngine != "codex" || got.CyclePollIntervalSec != 77 || got.JudgmentBudgetUSD.J1 != 9 {
		t.Errorf("fields outside the five changed: engine %q poll %d J1 %v", got.PrimaryEngine, got.CyclePollIntervalSec, got.JudgmentBudgetUSD.J1)
	}
}

func ftoa(f float64) string {
	return trimFloat(f)
}
