package cli

// このファイルは `flywheel cycle status` の側ごとの出力と `cycle stop --side` を、実ストアと疑似の排他で確かめる。

import (
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// sideRunningWorkspace は、計画の側と実行の側の周が排他を持って走っているワークスペースと、それぞれの周の内部整数 ID を返す。
func sideRunningWorkspace(t *testing.T) (ws string, plan, exec int64) {
	t.Helper()
	ws = initializedWorkspace(t)
	now := time.Now().UTC().Format(csTimeLayout)
	ids := map[string]int64{}
	for _, side := range []string{"plan", "exec"} {
		id := coretest.InsertCycle(t, ws, "manual", 300_000_000, now)
		coretest.Exec(t, ws, `UPDATE cycle SET side = ? WHERE id = ?`, side, id)
		coretest.InsertNamedLock(t, ws, "cycle_"+side, id, 1, "host", now, now)
		ids[side] = id
	}
	return ws, ids["plan"], ids["exec"]
}

// AC-996337d9・AC-6d84e519: --json の sides と shared_budget。
func TestCycleStatusSides_JSON(t *testing.T) {
	ws, _, _ := sideRunningWorkspace(t)
	doc := runJSON(t, ws, "cycle", "status")
	sides, ok := doc["sides"].([]any)
	if !ok || len(sides) != 3 {
		t.Fatalf("sides = %v", doc["sides"])
	}
	for i, want := range []string{"plan", "exec"} {
		s := sides[i].(map[string]any)
		if s["side"] != want || s["state"] != "running" || s["running"] == nil {
			t.Errorf("sides[%d] = %v", i, s)
		}
		for _, key := range []string{"last_started_at", "last_ended_at", "last_result", "last_end_reason"} {
			if _, ok := s[key]; !ok {
				t.Errorf("sides[%d] has no %s", i, key)
			}
		}
	}
	budget, ok := doc["shared_budget"].(map[string]any)
	if !ok {
		t.Fatalf("shared_budget = %v", doc["shared_budget"])
	}
	for _, key := range []string{"limit_usd", "spent_usd", "reserved_usd", "halted_by"} {
		if _, ok := budget[key]; !ok {
			t.Errorf("shared_budget has no %s", key)
		}
	}
	// 振り返りの側の要素は 3 つ目（走っていない）。
	if third := sides[2].(map[string]any); third["side"] != "retro" || third["state"] != "idle" {
		t.Errorf("sides[2] = %v", third)
	}
}

// AC-27ab92ea・AC-6cd311a2・AC-ee974eac・AC-2fede162: テキストは側ごとに 1 行で、走っているか・使った額・終わった理由を含む。
func TestCycleStatusSides_Text(t *testing.T) {
	ws := initializedWorkspace(t)
	now := time.Now().UTC().Format(csTimeLayout)
	ended := coretest.InsertCycle(t, ws, "manual", 300_000_000, now)
	coretest.Exec(t, ws, `UPDATE cycle SET side = 'plan', ended_at = ?, result = 'completed', end_reason = 'stalled', spent_usd = 1250000 WHERE id = ?`, now, ended)
	running := coretest.InsertCycle(t, ws, "manual", 300_000_000, now)
	coretest.Exec(t, ws, `UPDATE cycle SET side = 'exec' WHERE id = ?`, running)
	coretest.InsertNamedLock(t, ws, "cycle_exec", running, 1, "host", now, now)
	coretest.InsertChallenge(t, ws, "t")
	cost := int64(500000)
	coretest.InsertRun(t, ws, coretest.InsertRunInput{
		ChallengeID: 1, CycleID: &running, Kind: "judgment", PID: 1, Host: "h", HeartbeatAt: now, StartedAt: now, EndedAt: now,
		Result: "succeeded", MaxBudgetUSD: 2000000, BudgetBucket: "impl", CostUSD: &cost, CostSource: "reported",
	})

	lines := map[string][]string{}
	for _, line := range strings.Split(runText(t, ws, "cycle", "status"), "\n") {
		for _, side := range []string{"計画の側", "実行の側"} {
			if strings.HasPrefix(line, side+":") {
				lines[side] = append(lines[side], line)
			}
		}
	}
	for side, wants := range map[string][]string{
		"計画の側": {"走っていません", "使った額 1.2500 USD", "終わった理由 stalled"},
		"実行の側": {"走っています", "使った額 0.5000 USD", "終わった理由 なし"},
	} {
		if len(lines[side]) != 1 {
			t.Fatalf("%s lines = %v, want 1", side, lines[side])
		}
		for _, want := range wants {
			if !strings.Contains(lines[side][0], want) {
				t.Errorf("%s line %q lacks %q", side, lines[side][0], want)
			}
		}
	}
}

// AC-88224043・AC-a87526c1: --side はその側だけ、指定なしは両側。
func TestCycleStop_Side(t *testing.T) {
	ws, plan, exec := sideRunningWorkspace(t)
	if doc := runJSON(t, ws, "cycle", "stop", "--side", "plan"); doc["requested"] != true {
		t.Fatalf("stop --side plan = %v", doc)
	}
	if stopRequestedAtOf(t, ws, plan) == nil || stopRequestedAtOf(t, ws, exec) != nil {
		t.Errorf("plan = %v, exec = %v, want only plan", stopRequestedAtOf(t, ws, plan), stopRequestedAtOf(t, ws, exec))
	}

	ws, plan, exec = sideRunningWorkspace(t)
	runJSON(t, ws, "cycle", "stop")
	if stopRequestedAtOf(t, ws, plan) == nil || stopRequestedAtOf(t, ws, exec) == nil {
		t.Errorf("plan = %v, exec = %v, want both", stopRequestedAtOf(t, ws, plan), stopRequestedAtOf(t, ws, exec))
	}
}

func TestCycleStop_UnknownSideIsUsageErrorAndWritesNothing(t *testing.T) {
	ws, plan, exec := sideRunningWorkspace(t)
	for _, v := range []string{"both", ""} {
		code, _, stderr := runCLIRaw(t, "--workspace", ws, "cycle", "stop", "--side", v)
		if code == 0 || !strings.Contains(stderr, "--side") {
			t.Errorf("--side %q: code = %d, stderr = %q", v, code, stderr)
		}
	}
	if stopRequestedAtOf(t, ws, plan) != nil || stopRequestedAtOf(t, ws, exec) != nil {
		t.Error("an unknown side wrote a stop request")
	}
}
