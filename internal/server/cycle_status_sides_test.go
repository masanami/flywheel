package server

// このファイルは、サイクルの API（GET …/cycle）の側ごとの値と、止める口（POST …/cycle/stop）の本文の side を確かめる。

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

// sideRunningServer は、計画の側と実行の側の周が走っているワークスペースの server を立てる。
func sideRunningServer(t *testing.T) (port int, ws string, plan, exec int64) {
	t.Helper()
	ws = initWorkspace(t)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	ids := map[string]int64{}
	for _, side := range []string{"plan", "exec"} {
		id := coretest.InsertCycle(t, ws, "manual", 300_000_000, now)
		coretest.Exec(t, ws, `UPDATE cycle SET side = ? WHERE id = ?`, side, id)
		coretest.InsertNamedLock(t, ws, "cycle_"+side, id, 1, "host", now, now)
		ids[side] = id
	}
	port, _ = countingServer(t, ws)
	return port, ws, ids["plan"], ids["exec"]
}

func stopRequested(t *testing.T, ws string, id int64) bool {
	t.Helper()
	return coretest.QueryRows(t, ws, `SELECT stop_requested_at FROM cycle WHERE id = ?`, id)[0][0] != nil
}

// AC-69a1336d・AC-330bc8f4: API は sides と shared_budget を返し、いまのトップのキーも残す。
func TestCycleGet_Sides(t *testing.T) {
	port, _, _, _ := sideRunningServer(t)
	code, body := apiGet(t, port, "/api/v1/workspaces/w/cycle")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	var keys map[string]json.RawMessage
	var got view.CycleScreen
	if err := json.Unmarshal([]byte(body), &keys); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"state", "running", "last_started_at", "last_ended_at", "last_result", "last_end_reason", "sides", "shared_budget"} {
		if _, ok := keys[key]; !ok {
			t.Errorf("no key %s: %s", key, body)
		}
	}
	if got.State != "running" || len(got.Sides) != 3 || got.Sides[0].Side != "plan" || got.Sides[1].Side != "exec" || got.Sides[2].Side != "retro" ||
		got.Sides[0].Running == nil || got.Sides[1].Running == nil {
		t.Errorf("body = %s", body)
	}
	if got.SharedBudget.LimitUSD == nil || got.SharedBudget.HaltedBy != nil {
		t.Errorf("shared_budget = %+v", got.SharedBudget)
	}
}

// AC-2b94e2ad・AC-e49ff82b: 本文の side でその側だけを、本文なし（と side の無い本文）で両側を止める。知らない値は断って何も書かない。
func TestCycleStop_Body(t *testing.T) {
	cases := []struct {
		body               string
		code               int
		wantPlan, wantExec bool
	}{
		{`{"side":"exec"}`, http.StatusOK, false, true},
		{`{"side":"plan"}`, http.StatusOK, true, false},
		{``, http.StatusOK, true, true},
		{`{}`, http.StatusOK, true, true},
		{`{"side":"both"}`, http.StatusBadRequest, false, false},
		{`{"side":""}`, http.StatusBadRequest, false, false},
		{`{"sides":"exec"}`, http.StatusBadRequest, false, false},
		{`exec`, http.StatusBadRequest, false, false},
	}
	for _, c := range cases {
		t.Run(c.body, func(t *testing.T) {
			port, ws, plan, exec := sideRunningServer(t)
			code, body := apiPost(t, port, "/api/v1/workspaces/w/cycle/stop", c.body)
			if code != c.code {
				t.Fatalf("POST = %d %s, want %d", code, body, c.code)
			}
			if p, e := stopRequested(t, ws, plan), stopRequested(t, ws, exec); p != c.wantPlan || e != c.wantExec {
				t.Errorf("plan = %v, exec = %v, want %v, %v", p, e, c.wantPlan, c.wantExec)
			}
		})
	}
}

// S4e-2: 側ごとの最後に終わった周の使った額（last_spent_usd）を返す。終わった周が無い側は 0。
func TestCycleGet_SideLastSpent(t *testing.T) {
	ws := initWorkspace(t)
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	ended := coretest.InsertCycle(t, ws, "manual", 300_000_000, now)
	coretest.Exec(t, ws, `UPDATE cycle SET side = 'plan', ended_at = ?, result = 'completed', end_reason = 'settled', spent_usd = 1250000 WHERE id = ?`, now, ended)
	port, _ := countingServer(t, ws)
	code, body := apiGet(t, port, "/api/v1/workspaces/w/cycle")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	var got view.CycleScreen
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Sides) != 3 || got.Sides[0].LastSpentUSD != 1.25 || got.Sides[1].LastSpentUSD != 0 {
		t.Errorf("sides = %s", body)
	}
}
