package core

// 短い成績（benchmark_short.go）を、実ストアに実行と試行の行を直接用意して確かめる。

import (
	"context"
	"testing"
	"time"
)

func shortRow(name, purpose, sha string) FlowRow {
	e := entry(name, "builtin", "builtin", true)
	e.SHA256 = sha
	if purpose != "" {
		e.Purpose = &purpose
	}
	return FlowRow{Entry: e}
}

func attachSummaries(t *testing.T, f *benchmarkFixture, rows ...FlowRow) map[string]*FlowBenchmarkSummary {
	t.Helper()
	list := &FlowList{Flows: rows}
	if err := f.s.AttachFlowBenchmarks(context.Background(), list); err != nil {
		t.Fatalf("AttachFlowBenchmarks: %v", err)
	}
	out := map[string]*FlowBenchmarkSummary{}
	for _, r := range list.Flows {
		out[r.Entry.Name] = r.Benchmark
	}
	return out
}

func passedTrials(n, failed int) []resultTrial {
	var ts []resultTrial
	for i := 0; i < n; i++ {
		ts = append(ts, resultTrial{result: BenchmarkTrialPassed, cost: 2, seconds: 60})
	}
	for i := 0; i < failed; i++ {
		ts = append(ts, resultTrial{result: BenchmarkTrialFailed, cost: 4, seconds: 120})
	}
	return ts
}

// 同じフローをデフォルトの組で 2 回以上回したら、いちばん新しく作った実行の行の値になる。
// 途中・定義を変える前の印は、実行の状態と定義のハッシュの食い違いで決まる。
func TestFlowBenchmarkSummaries_NewestDefaultRunRow(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: passedTrials(1, 3)})
	f.insertResultRun(t, resultRun{trials: passedTrials(2, 1), createdAt: time.Date(2026, 12, 12, 3, 0, 0, 0, time.UTC)})
	got := attachSummaries(t, f, shortRow("ticket", "implement", hashOf([]byte("ticket"))))["ticket"]
	if got == nil {
		t.Fatal("summary = nil")
	}
	if got.RunID != "BM-2" || got.Passed != 2 || got.Trials != 3 {
		t.Errorf("summary = %+v, want BM-2 passed 2 / 3", got)
	}
	if got.CostPerTrial == nil || *got.CostPerTrial != 8.0/3 || got.DurationSecondsPerTrial == nil || *got.DurationSecondsPerTrial != 80 {
		t.Errorf("per trial = %v %v, want 8/3 USD and 80 s", deref(got.CostPerTrial), deref(got.DurationSecondsPerTrial))
	}
	if got.InProgress || got.BeforeDefinitionChange {
		t.Errorf("summary = %+v, want finished and same definition", got)
	}
}

func TestFlowBenchmarkSummaries_InProgressAndChangedDefinition(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	id := f.insertResultRun(t, resultRun{trials: passedTrials(1, 0)})
	f.exec(t, `UPDATE benchmark_run SET state = 'running' WHERE id = 1`)
	got := attachSummaries(t, f, shortRow("ticket", "implement", "changed-hash"))["ticket"]
	if got == nil || got.RunID != id || !got.InProgress || !got.BeforeDefinitionChange {
		t.Errorf("summary = %+v, want in progress and before the definition change", got)
	}
}

// フルの組だけで回したフロー・回したことの無いフロー・タスクを実装するフローでないフローは、短い成績が無い。
func TestFlowBenchmarkSummaries_NoSummary(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{set: "full", flows: []string{"fullonly"}, trials: passedTrials(1, 0)})
	f.insertResultRun(t, resultRun{flows: []string{"promote"}, trials: passedTrials(1, 0)})
	got := attachSummaries(t, f,
		shortRow("fullonly", "implement", hashOf([]byte("fullonly"))),
		shortRow("never", "implement", "x"),
		shortRow("promote", "promote", hashOf([]byte("promote"))),
		shortRow("nopurpose", "", "x"),
	)
	for name, s := range got {
		if s != nil {
			t.Errorf("%s: summary = %+v, want nil", name, s)
		}
	}
}

// 値の記録の無い試行があるときは、1 試行あたりの時間と費用は nil。
func TestFlowBenchmarkSummaries_MissingValuesAreNil(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: []resultTrial{{result: BenchmarkTrialPassed, cost: -1}}})
	got := attachSummaries(t, f, shortRow("ticket", "implement", hashOf([]byte("ticket"))))["ticket"]
	if got == nil || got.Trials != 1 || got.CostPerTrial != nil || got.DurationSecondsPerTrial != nil {
		t.Errorf("summary = %+v, want 1 trial with nil per-trial values", got)
	}
}

// いまの定義のハッシュを読めない（空）ときは「定義を変える前」を付けない。実際に動く定義が別の行（runs_as）なら、その行のハッシュと比べる。
func TestFlowBenchmarkSummaries_CurrentHashEdgeCases(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{flows: []string{"ticket"}, trials: passedTrials(1, 0)})
	f.insertResultRun(t, resultRun{flows: []string{"unreadable"}, trials: passedTrials(1, 0)})
	aliased := shortRow("ticket", "implement", "literal-hash")
	aliased.Entry.RunsAs = "ticket-codex"
	got := attachSummaries(t, f, aliased,
		shortRow("ticket-codex", "implement", hashOf([]byte("ticket"))),
		shortRow("unreadable", "implement", ""),
	)
	if s := got["ticket"]; s == nil || s.BeforeDefinitionChange {
		t.Errorf("ticket = %+v, want no change mark (runs_as hash matches)", s)
	}
	if s := got["unreadable"]; s == nil || s.BeforeDefinitionChange {
		t.Errorf("unreadable = %+v, want no change mark (current hash unknown)", s)
	}
}
