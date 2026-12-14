package server

// ベンチマークを読む API（GET …/benchmark/sets・runs・results）の試験。値は同じストアでの CLI の --json と比べる。
// ベンチマークの実行と試行は coretest でストアに置き、コンテナの実行環境は使わない。

import (
	"net/http"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

func benchmarkWorkspace(t *testing.T) (ws, firstRun string) {
	t.Helper()
	ws = initWorkspaceWithWork(t)
	firstRun = coretest.InsertBenchmarkRun(t, ws, []string{"ticket", "ticket-light"}, "default", "v1", "finished", []coretest.BenchmarkTrialFixture{
		{CaseID: "a", Repeat: 1, Flow: "ticket", Result: "passed", CostUSDMicros: 2_000_000, DurationMS: 60_000, ReworkCount: 1},
		{CaseID: "a", Repeat: 1, Flow: "ticket-light", Result: "failed", CostUSDMicros: 1_000_000, DurationMS: 30_000, ReworkCount: 0},
		{CaseID: "b", Repeat: 1, Flow: "ticket", Result: "passed", CostUSDMicros: 4_000_000, DurationMS: 120_000, ReworkCount: 2},
		{CaseID: "b", Repeat: 1, Flow: "ticket-light"},
	})
	coretest.InsertBenchmarkRun(t, ws, []string{"ticket"}, "full", "v2", "stopped", []coretest.BenchmarkTrialFixture{
		{CaseID: "c", Repeat: 1, Flow: "ticket", Result: "passed", CostUSDMicros: 1_000_000, DurationMS: 10_000, ReworkCount: 0},
	})
	return ws, firstRun
}

func TestBenchmarkSetsAPI_NameVersionCasesRepeats(t *testing.T) {
	ws, _ := benchmarkWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, body := apiGet(t, port, "/api/v1/workspaces/w/benchmark/sets")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	want, err := core.ListBuiltinBenchmarkSets()
	if err != nil || len(want) < 2 {
		t.Fatalf("sets = %v, %v", want, err)
	}
	sets := decodeMap(t, body)["sets"].([]any)
	if len(sets) != len(want) {
		t.Fatalf("sets = %d, want %d", len(sets), len(want))
	}
	for i, w := range want {
		g := sets[i].(map[string]any)
		if g["name"] != w.Name || g["version"] != w.Version || int(g["cases"].(float64)) != w.Cases || int(g["repeats"].(float64)) != w.Repeats {
			t.Errorf("set %d = %v, want %+v", i, g, w)
		}
		if w.Cases <= 0 || w.Repeats <= 0 || w.Version == "" {
			t.Errorf("empty value in %+v", w)
		}
	}
	if sets[0].(map[string]any)["name"] != "default" || sets[1].(map[string]any)["name"] != "full" {
		t.Errorf("order = %v", sets)
	}
}

func TestBenchmarkRunsAPI_EqualsCLIStatus(t *testing.T) {
	ws, _ := benchmarkWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, body := apiGet(t, port, "/api/v1/workspaces/w/benchmark/runs")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	sameJSON(t, body, cliJSON(t, ws, "benchmark", "status"))
	if n := len(decodeMap(t, body)["runs"].([]any)); n != 2 {
		t.Errorf("runs = %d, want 2", n)
	}
}

func TestBenchmarkRunsAPI_EmptyIsEmptyArray(t *testing.T) {
	ws := initWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	_, body := apiGet(t, port, "/api/v1/workspaces/w/benchmark/runs")
	sameJSON(t, body, cliJSON(t, ws, "benchmark", "status"))
	if _, ok := decodeMap(t, body)["runs"].([]any); !ok {
		t.Errorf("runs is not an array: %s", body)
	}
}

func TestBenchmarkResultsAPI_EqualsCLIAndFilters(t *testing.T) {
	ws, run := benchmarkWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	base := "/api/v1/workspaces/w/benchmark/results"

	code, body := apiGet(t, port, base)
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	sameJSON(t, body, cliJSON(t, ws, "benchmark", "results"))
	if n := len(decodeMap(t, body)["tables"].([]any)); n != 2 {
		t.Errorf("tables = %d, want 2", n)
	}

	_, body = apiGet(t, port, base+"?set=full")
	sameJSON(t, body, cliJSON(t, ws, "benchmark", "results", "--set", "full"))
	if n := len(decodeMap(t, body)["tables"].([]any)); n != 1 {
		t.Errorf("set=full tables = %d, want 1", n)
	}

	_, body = apiGet(t, port, base+"?run="+run)
	sameJSON(t, body, cliJSON(t, ws, "benchmark", "results", run))
	if n := len(decodeMap(t, body)["cases"].([]any)); n != 2 {
		t.Errorf("run cases = %d, want 2", n)
	}
}

func TestBenchmarkResultsAPI_PerPassedAndRunFinished(t *testing.T) {
	ws, _ := benchmarkWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	_, body := apiGet(t, port, "/api/v1/workspaces/w/benchmark/results?set=default&flow=ticket")
	rows := decodeMap(t, body)["tables"].([]any)[0].(map[string]any)["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	row := rows[0].(map[string]any)
	if row["cost_usd_per_passed"] != 3.0 || row["duration_seconds_per_passed"] != 90.0 || row["run_finished"] != true {
		t.Errorf("row = %v", row)
	}
}

func TestBenchmarkResultsAPI_FlowFilterIsDoneByCore(t *testing.T) {
	ws, run := benchmarkWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	_, body := apiGet(t, port, "/api/v1/workspaces/w/benchmark/results?flow=ticket-light")
	tables := decodeMap(t, body)["tables"].([]any)
	if len(tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(tables))
	}
	rows := tables[0].(map[string]any)["rows"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["flow"] != "ticket-light" {
		t.Errorf("rows = %v", rows)
	}
	_, body = apiGet(t, port, "/api/v1/workspaces/w/benchmark/results?flow=none")
	if n := len(decodeMap(t, body)["tables"].([]any)); n != 0 {
		t.Errorf("unknown flow tables = %d", n)
	}
	_, body = apiGet(t, port, "/api/v1/workspaces/w/benchmark/results?flow=ticket-light&run="+run)
	for _, c := range decodeMap(t, body)["cases"].([]any) {
		for _, tr := range c.(map[string]any)["trials"].([]any) {
			if tr.(map[string]any)["flow"] != "ticket-light" {
				t.Errorf("trial of another flow: %v", tr)
			}
		}
	}
}

func TestBenchmarkResultsAPI_Errors(t *testing.T) {
	ws, _ := benchmarkWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for path, want := range map[string]int{
		"/api/v1/workspaces/w/benchmark/results?run=BM-99": http.StatusNotFound,
		"/api/v1/workspaces/w/benchmark/results?run=":      http.StatusNotFound,
		"/api/v1/workspaces/w/benchmark/results?set=other": http.StatusBadRequest,
		"/api/v1/workspaces/nope/benchmark/results":        http.StatusNotFound,
		"/api/v1/workspaces/nope/benchmark/sets":           http.StatusNotFound,
		"/api/v1/workspaces/nope/benchmark/runs":           http.StatusNotFound,
	} {
		if code, body := apiGet(t, port, path); code != want {
			t.Errorf("GET %s = %d %s, want %d", path, code, body, want)
		}
	}
}

// 読む API は、課題・タスク・run・作業ログと、ベンチマークの実行・試行の記録を変えない。
func TestBenchmarkAPIs_DoNotChangeStore(t *testing.T) {
	ws, run := benchmarkWorkspace(t)
	srv, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	srv.SetFlowReader(&fakeFlowReader{list: flowTestListing(), show: flowTestShow()}, flowsTestExe)
	tables := []string{"challenge", "task", "run", "activity", "benchmark_run", "benchmark_trial", "benchmark_trial_step"}
	before := coretest.DumpTables(t, ws, tables...)
	for _, p := range []string{"sets", "runs", "results", "results?run=" + run, "results?set=default&flow=ticket"} {
		if code, body := apiGet(t, port, "/api/v1/workspaces/w/benchmark/"+p); code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", p, code, body)
		}
	}
	// 一覧の API（状況・フローの一覧）も同じ。
	for _, p := range []string{"status", "flows"} {
		if code, body := apiGet(t, port, "/api/v1/workspaces/w/"+p); code != http.StatusOK {
			t.Fatalf("%s = %d %s", p, code, body)
		}
	}
	if after := coretest.DumpTables(t, ws, tables...); after != before {
		t.Errorf("store changed\nbefore: %s\nafter: %s", before, after)
	}
}
