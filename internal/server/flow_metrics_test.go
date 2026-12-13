package server

// 実績の API（GET /api/v1/workspaces/{name}/flow-metrics。docs/features/flow-metrics.md の「4-1. 実績の API」）の試験。
// 集計の規則は core の flow_metrics_test.go が検査する。ここは口の形・問い合わせの読み方・誤り・読み取りだけであることを確かめる。

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

var fmServerNow = time.Date(2026, 3, 5, 12, 0, 0, 0, time.Local)

const fmHashA = "0123456789abaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func fmStamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func fmDay(d, hour int) time.Time {
	return time.Date(2026, 3, d, hour, 0, 0, 0, time.Local)
}

// flowMetricsWorkspace は、3 月に終わったタスク 3 件（a/x・ticket、b/y・ticket-light、c/z・ticket）と、4 月に終わったタスク 1 件を持つ
// ワークスペースを作る。タスク 1 は、固定の時刻（3/5 12:00）の 1 時間前から答えられていない人の保留を持つ。
func flowMetricsWorkspace(t *testing.T) string {
	t.Helper()
	ws := initWorkspace(t)
	coretest.InsertChallenge(t, ws, "flow metrics")
	at := fmStamp(fmDay(1, 0))
	startRun := coretest.InsertRun(t, ws, coretest.InsertRunInput{
		ChallengeID: 1, Kind: "contract", ChallengeVersion: 1, SessionID: "11111111-1111-4111-8111-111111111111",
		PID: 1, Host: "h", HeartbeatAt: at, StartedAt: at, EndedAt: at, Result: "ok", MaxBudgetUSD: 1_000_000, BudgetBucket: "impl",
	})
	rows := []struct {
		repo, flow string
		end        time.Time
	}{
		{"a/x", "ticket", fmDay(2, 11)},
		{"b/y", "ticket-light", fmDay(2, 11)},
		{"c/z", "ticket", fmDay(3, 11)},
		{"a/x", "ticket", time.Date(2026, 4, 10, 11, 0, 0, 0, time.Local)},
	}
	for i, r := range rows {
		id := i + 1
		coretest.Exec(t, ws, `INSERT INTO task (id, challenge_id, plan_version, title, body, done_criteria, repo, operation, status, created_at, updated_at)
			VALUES (?, 1, 1, 't', 'b', 'd', ?, 'impl', 'done', ?, ?)`, id, r.repo, at, at)
		coretest.Exec(t, ws, `INSERT INTO contract_run (id, challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd,
				started_at, observed_at, ended_at, task_id, kind, flow, definition_source, definition_sha256, definition_content_sha256)
			VALUES (?, 1, 'c', 'ext-' || ?, ?, 'succeeded', 's', 1000000, 0, ?, ?, ?, ?, 'task', ?, 'builtin', NULL, ?)`,
			id, id, startRun, fmStamp(r.end.Add(-time.Hour)), fmStamp(r.end.Add(-time.Hour)), fmStamp(r.end), id, r.flow, fmHashA)
	}
	coretest.Exec(t, ws, `INSERT INTO hold (challenge_id, question, from_status, raised_at, kind, task_id, scope)
		VALUES (1, 'q', 'in_progress', ?, 'human', 1, 'task')`, fmStamp(fmServerNow.Add(-time.Hour)))
	return ws
}

func flowMetricsServer(t *testing.T) (ws string, port int) {
	t.Helper()
	ws = flowMetricsWorkspace(t)
	return ws, startServerAt(t, fmServerNow, core.FleetWorkspace{Name: "w", Path: ws})
}

func getFlowMetrics(t *testing.T, port int, query string) view.FlowMetricsResponse {
	t.Helper()
	code, body := apiGet(t, port, "/api/v1/workspaces/w/flow-metrics"+query)
	if code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", query, code, body)
	}
	var r view.FlowMetricsResponse
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	return r
}

// coreFlowMetricsJSON は同じストアを (*Store).FlowMetrics で読み、view.FromFlowMetrics で写した JSON（サーバーと同じ集計の時刻）。
func coreFlowMetricsJSON(t *testing.T, ws string, opt core.FlowMetricsOptions) string {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	res, err := st.FlowMetrics(context.Background(), opt, fmServerNow)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(view.FromFlowMetrics(res))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fmTaskCount(r view.FlowMetricsResponse) int {
	n := 0
	for _, v := range r.Versions {
		n += v.TaskCount
	}
	return n
}

func mustDate(t *testing.T, s string) *time.Time {
	t.Helper()
	d, err := time.ParseInLocation(core.MetricsDateLayout, s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return &d
}

// AC-171d2168
func TestFlowMetricsAPI_ReturnsTheTopLevelKeys(t *testing.T) {
	_, port := flowMetricsServer(t)
	code, body := apiGet(t, port, "/api/v1/workspaces/w/flow-metrics")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	got := keySet(decodeMap(t, body))
	if strings.Join(sortedStrings(got), ",") != "definitions,filters,period,versions" {
		t.Errorf("keys = %v", got)
	}
}

func fmErrCode(t *testing.T, body string) any {
	t.Helper()
	e, _ := decodeMap(t, body)["error"].(map[string]any)
	return e["code"]
}

func sortedStrings(in []string) []string {
	out := append([]string{}, in...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// AC-1b01ee15
func TestFlowMetricsAPI_NoQueryEqualsTheCoreAggregation(t *testing.T) {
	ws, port := flowMetricsServer(t)
	_, body := apiGet(t, port, "/api/v1/workspaces/w/flow-metrics")
	var got, want any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(coreFlowMetricsJSON(t, ws, core.FlowMetricsOptions{})), &want); err != nil {
		t.Fatal(err)
	}
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("body differs from the core aggregation:\n got %s\nwant %s", g, w)
	}
}

// AC-3494f2b1, AC-1c16fd5c
func TestFlowMetricsAPI_PeriodIsEchoedAndLimitsTheTasks(t *testing.T) {
	ws, port := flowMetricsServer(t)
	r := getFlowMetrics(t, port, "?since=2026-03-01&until=2026-03-31")
	if r.Period.Since == nil || *r.Period.Since != "2026-03-01" || r.Period.Until == nil || *r.Period.Until != "2026-03-31" {
		t.Errorf("period = %+v", r.Period)
	}
	if n := fmTaskCount(r); n != 3 {
		t.Errorf("tasks in March = %d, want 3 (the April task is outside)", n)
	}
	got, _ := json.Marshal(r)
	want := coreFlowMetricsJSON(t, ws, core.FlowMetricsOptions{Since: mustDate(t, "2026-03-01"), Until: mustDate(t, "2026-03-31")})
	if string(got) != want {
		t.Errorf("versions differ from the CLI aggregation:\n got %s\nwant %s", got, want)
	}
}

// AC-1c30247a, AC-6d18e55f
func TestFlowMetricsAPI_RepoFilterIsAnyOf(t *testing.T) {
	_, port := flowMetricsServer(t)
	r := getFlowMetrics(t, port, "?repo=a/x&repo=b/y")
	if strings.Join(r.Filters.Repos, ",") != "a/x,b/y" {
		t.Errorf("filters.repos = %v", r.Filters.Repos)
	}
	// a/x は 3 月と 4 月の 2 件、b/y は 1 件。c/z は数えない。
	if n := fmTaskCount(r); n != 3 {
		t.Errorf("tasks = %d, want 3", n)
	}
}

// AC-22b47879, AC-5b9f6ac3
func TestFlowMetricsAPI_FlowFilterIsAnyOf(t *testing.T) {
	_, port := flowMetricsServer(t)
	r := getFlowMetrics(t, port, "?flow=ticket&flow=ticket-light")
	if strings.Join(r.Filters.Flows, ",") != "ticket,ticket-light" {
		t.Errorf("filters.flows = %v", r.Filters.Flows)
	}
	if n := fmTaskCount(r); n != 4 {
		t.Errorf("tasks = %d, want 4", n)
	}
	only := getFlowMetrics(t, port, "?flow=ticket-light")
	if n := fmTaskCount(only); n != 1 {
		t.Errorf("ticket-light tasks = %d, want 1", n)
	}
}

func TestFlowMetricsAPI_UnknownQueryKeysAreNotRead(t *testing.T) {
	_, port := flowMetricsServer(t)
	r := getFlowMetrics(t, port, "?now=2000-01-01&since_x=zzz&status=")
	if n := fmTaskCount(r); n != 4 {
		t.Errorf("tasks = %d, want 4", n)
	}
}

// AC-98b7e4ce, AC-ea5ceef5, AC-c8e54a8a, AC-8779c96d, AC-664a1d70
func TestFlowMetricsAPI_InvalidQueriesAre400ValidationFailed(t *testing.T) {
	_, port := flowMetricsServer(t)
	for _, q := range []string{
		"?since=2026-3-1", "?until=2026-3-31", "?since=2026-03-31&until=2026-03-01", "?since=", "?until=",
		"?repo=", "?repo=a/x&repo=", "?flow=", "?flow=ticket&flow=",
	} {
		code, body := apiGet(t, port, "/api/v1/workspaces/w/flow-metrics"+q)
		if code != http.StatusBadRequest {
			t.Errorf("%s: status = %d %s", q, code, body)
			continue
		}
		if c := fmErrCode(t, body); c != CodeValidationFailed {
			t.Errorf("%s: code = %v", q, c)
		}
	}
}

// AC-5f7c741b
func TestFlowMetricsAPI_NonGetIs404NotFound(t *testing.T) {
	_, port := flowMetricsServer(t)
	code, body := apiPost(t, port, "/api/v1/workspaces/w/flow-metrics", "{}")
	if code != http.StatusNotFound {
		t.Fatalf("POST = %d %s", code, body)
	}
	if c := fmErrCode(t, body); c != CodeNotFound {
		t.Errorf("code = %v", c)
	}
}

// AC-ff752d72
func TestFlowMetricsAPI_OpenHumanHoldIsCountedUpToTheServerClock(t *testing.T) {
	_, port := flowMetricsServer(t)
	r := getFlowMetrics(t, port, "?repo=a/x&until=2026-03-31")
	if len(r.Versions) != 1 {
		t.Fatalf("versions = %+v", r.Versions)
	}
	w := r.Versions[0].Metrics.HumanWait
	if w.Total != 3600 || w.OpenHolds != 1 {
		t.Errorf("human_wait = %+v, want total 3600 (one hour up to the fixed clock) and open_holds 1", w)
	}
}

// AC-aec73ee8, AC-b4ae9634
func TestFlowMetricsAPI_DoesNotWriteTheStoreOrStartClaude(t *testing.T) {
	ws, port := flowMetricsServer(t)
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	script := "#!/bin/sh\necho started >> " + started + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	tables := []string{"challenge", "task", "contract_run", "contract_run_step", "hold", "run", "cycle", "activity", "occurrence"}
	before := coretest.DumpTables(t, ws, tables...)
	for _, q := range []string{"", "?since=2026-03-01", "?repo=a/x&flow=ticket"} {
		getFlowMetrics(t, port, q)
	}
	if after := coretest.DumpTables(t, ws, tables...); after != before {
		t.Error("the rows of the store changed")
	}
	if _, err := os.Stat(started); err == nil {
		t.Error("claude was started")
	}
}

// AC-99f315a1
func TestFlowMetricsAPI_UnknownWorkspaceIsTheSameErrorAsFlows(t *testing.T) {
	_, port := flowMetricsServer(t)
	wantCode, wantBody := apiGet(t, port, "/api/v1/workspaces/nope/flows")
	gotCode, gotBody := apiGet(t, port, "/api/v1/workspaces/nope/flow-metrics")
	if gotCode != wantCode || wantCode < 400 {
		t.Fatalf("status = %d, flows = %d", gotCode, wantCode)
	}
	if fmErrCode(t, gotBody) != fmErrCode(t, wantBody) {
		t.Errorf("code = %v, flows = %v", fmErrCode(t, gotBody), fmErrCode(t, wantBody))
	}
}
