package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// 一覧・状況・あなた待ち（needs-human）・問い（questions）の 4 つの API が、終わった実行と済んだ作業ログの
// 件数に比例して重くならないことの試験（docs/features/screen-refresh.md の「記録が増えても遅くなり続けないようにする」）。

var historyAPIs = []string{
	"/api/v1/workspaces/w/challenges",
	"/api/v1/workspaces/w/status",
	"/api/v1/needs-human",
	"/api/v1/questions",
}

// historyHandler は ws の 1 つのワークスペース（名前 w）を持つハンドラを返す。
func historyHandler(t *testing.T, ws string, others ...core.FleetWorkspace) http.Handler {
	t.Helper()
	fleet := NewFleet(append([]core.FleetWorkspace{{Name: "w", Path: ws}}, others...))
	t.Cleanup(fleet.Close)
	return newHandler(8800, fleet, newCheckCache(time.Minute), nil, nil, eventsConfig{now: time.Now}, (&startRecorder{}).start, nil)
}

func getHistoryAPI(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost:8800"+path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, w.Code, w.Body.String())
	}
	return w
}

// 終わった実行と済んだ作業ログを 10 倍にしても、4 つの API がストアから受け取る行の数と問い合わせの数は同じ（AC-b35ac42a）。
func TestHistoryScaleReadsDoNotGrow(t *testing.T) {
	tr := coretest.UseQueryTrace(t)
	type counts struct{ queries, rows int64 }
	measure := func(runs, activity int) map[string]counts {
		ws := initWorkspace(t)
		coretest.SeedHistory(t, ws, coretest.HistoryInput{Challenges: 40, FinishedRuns: runs, ActivityRows: activity, Connectors: true})
		h := historyHandler(t, ws)
		out := map[string]counts{}
		for _, p := range historyAPIs {
			before := tr.Stats()
			getHistoryAPI(t, h, p)
			after := tr.Stats()
			out[p] = counts{after.Queries - before.Queries, after.Rows - before.Rows}
		}
		return out
	}
	small, large := measure(200, 400), measure(2000, 4000)
	for _, p := range historyAPIs {
		if small[p] != large[p] {
			t.Errorf("%s: 小 %+v、10 倍 %+v。終わった実行・済んだ作業ログの件数で、受け取る行か問い合わせが増えた", p, small[p], large[p])
		}
		if small[p].queries == 0 {
			t.Errorf("%s: 問い合わせを数えられていない", p)
		}
	}
}

// 状況の API の数えが、委譲の対象の選び・タスクの枠・起動の履歴の読み取りまで届いている（宣言があるので conn == nil で途中で返らない）。
func TestHistoryScaleReachesLaunchHistory(t *testing.T) {
	tr := coretest.UseQueryTrace(t)
	ws := initWorkspace(t)
	coretest.SeedHistory(t, ws, coretest.HistoryInput{Challenges: 40, FinishedRuns: 400, ActivityRows: 800, Connectors: true})
	h := historyHandler(t, ws)
	getHistoryAPI(t, h, "/api/v1/workspaces/w/status")
	var launch, targets bool
	for q := range tr.Stats().PerSQL {
		flat := strings.Join(strings.Fields(q), " ")
		if strings.Contains(flat, "kind = 'delegate' AND plan_version = ?") {
			launch = true // 起動の履歴（委譲の run の窓）
		}
		if strings.Contains(flat, "FROM hold WHERE challenge_id = ?") {
			targets = true
		}
	}
	if !launch || !targets {
		t.Fatalf("起動の履歴の読み取りに届いていない（窓の読み %v、保留の読み %v）", launch, targets)
	}
}

var tableRef = regexp.MustCompile(`(?i)\b(?:FROM|JOIN)\s+(run|contract_run|activity)\b(?:\s+(?:AS\s+)?([a-z_][a-z_0-9]*))?`)

var notAlias = map[string]bool{"where": true, "join": true, "on": true, "left": true, "inner": true, "order": true, "group": true, "limit": true, "using": true, "cross": true, "union": true}

// 4 つの API の問い合わせに、実行の表・作業ログの表を端から端まで（索引を端から端までも含む）読む段が無い（AC-b35ac42a）。
func TestHistoryScaleNoFullScanOfRunOrActivity(t *testing.T) {
	tr := coretest.UseQueryTrace(t)
	ws := initWorkspace(t)
	coretest.SeedHistory(t, ws, coretest.HistoryInput{Challenges: 40, FinishedRuns: 400, ActivityRows: 800, Connectors: true})
	h := historyHandler(t, ws)
	for _, p := range historyAPIs {
		getHistoryAPI(t, h, p)
	}
	var sqls []string
	for q := range tr.Stats().PerSQL {
		sqls = append(sqls, q)
	}
	sort.Strings(sqls)
	plans := coretest.QueryPlans(t, ws, sqls)
	checked := 0
	for _, q := range sqls {
		names := map[string]bool{}
		for _, m := range tableRef.FindAllStringSubmatch(q, -1) {
			names[strings.ToLower(m[1])] = true
			if a := strings.ToLower(m[2]); a != "" && !notAlias[a] {
				names[a] = true
			}
		}
		if len(names) == 0 {
			continue
		}
		checked++
		for _, d := range plans[q] {
			f := strings.Fields(d)
			if len(f) < 2 || f[0] != "SCAN" || !names[strings.ToLower(f[1])] {
				continue
			}
			// 終わっていない実行だけの部分索引は、終わった実行の件数によらない。
			if strings.Contains(d, "idx_run_active_") || strings.Contains(d, "idx_contract_run_active_") {
				continue
			}
			t.Errorf("端から端まで読む段 %q: %s", d, strings.Join(strings.Fields(q), " "))
		}
	}
	if checked < 5 {
		t.Fatalf("実行・作業ログを読む問い合わせを %d 件しか見つけられない（試験が読み取りに届いていない）", checked)
	}
}

// FLYWHEEL_TEST_TIMING=1 のときだけ、6 万件と 12 万件の実行の記録を持つワークスペース（と小さなワークスペース）で、
// 4 つの API の応答の時間（要求を受けてから返し終えるまで）が 1 秒以内かを測る（AC-7a661a41）。
//
//	FLYWHEEL_TEST_TIMING=1 go test ./internal/server -run TestHistoryScaleResponseTime -v -count=1
func TestHistoryScaleResponseTime(t *testing.T) {
	if os.Getenv("FLYWHEEL_TEST_TIMING") != "1" {
		t.Skip("時間の測定は FLYWHEEL_TEST_TIMING=1 のときだけ")
	}
	for _, runs := range []int{60001, 120001} {
		t.Run(fmt.Sprintf("%d", runs), func(t *testing.T) {
			big := initWorkspace(t)
			coretest.SeedHistory(t, big, coretest.HistoryInput{Challenges: 300, FinishedRuns: runs, ActivityRows: runs, OutputBytes: 4096, Connectors: true})
			small := initWorkspace(t)
			coretest.SeedHistory(t, small, coretest.HistoryInput{Challenges: 30, FinishedRuns: 300, ActivityRows: 300, Connectors: true})
			h := historyHandler(t, big, core.FleetWorkspace{Name: "small", Path: small})
			for _, p := range historyAPIs {
				for round := 1; round <= 2; round++ {
					start := time.Now()
					getHistoryAPI(t, h, p)
					d := time.Since(start)
					t.Logf("%d 件 %s（%d 回目）: %v", runs, p, round, d)
					if d > time.Second {
						t.Errorf("%s が %v かかった（1 秒以内のはず）", p, d)
					}
				}
			}
		})
	}
}
