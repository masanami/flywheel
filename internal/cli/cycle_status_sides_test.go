package cli

// このファイルは `flywheel cycle status` の側ごとの出力と `cycle stop --side` を、実ストアと疑似の排他で確かめる。

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// allSides は側の値を、出力の順（計画・実行・振り返り）に並べたもの。
var allSides = []string{"plan", "exec", "retro"}

// sideRunningWorkspace は、3 つの側の周が排他を持って走っているワークスペースと、側ごとの周の内部整数 ID を返す。
func sideRunningWorkspace(t *testing.T) (ws string, ids map[string]int64) {
	t.Helper()
	ws = initializedWorkspace(t)
	now := time.Now().UTC().Format(csTimeLayout)
	ids = map[string]int64{}
	for _, side := range allSides {
		id := coretest.InsertCycle(t, ws, "manual", 300_000_000, now)
		coretest.Exec(t, ws, `UPDATE cycle SET side = ? WHERE id = ?`, side, id)
		coretest.InsertNamedLock(t, ws, "cycle_"+side, id, 1, "host", now, now)
		ids[side] = id
	}
	return ws, ids
}

// stoppedSides は、止める指示が書かれた側を出力の順に返す。
func stoppedSides(t *testing.T, ws string, ids map[string]int64) []string {
	t.Helper()
	out := []string{}
	for _, side := range allSides {
		if stopRequestedAtOf(t, ws, ids[side]) != nil {
			out = append(out, side)
		}
	}
	return out
}

// AC-996337d9・AC-6d84e519: --json の sides と shared_budget。
func TestCycleStatusSides_JSON(t *testing.T) {
	ws, _ := sideRunningWorkspace(t)
	doc := runJSON(t, ws, "cycle", "status")
	sides, ok := doc["sides"].([]any)
	if !ok || len(sides) != 3 {
		t.Fatalf("sides = %v", doc["sides"])
	}
	for i, want := range allSides {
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
}

// 振り返りの側の要素は、最後の開始と終わり・結果・終わった理由・使った額を持ち、テキストでは計画・実行の次の行に出る。
func TestCycleStatusSides_RetroLastValues(t *testing.T) {
	ws := initializedWorkspace(t)
	now := time.Now().UTC().Format(csTimeLayout)
	ended := coretest.InsertCycle(t, ws, "manual", 300_000_000, now)
	coretest.Exec(t, ws, `UPDATE cycle SET side = 'retro', ended_at = ?, result = 'completed', end_reason = 'budget', spent_usd = 750000 WHERE id = ?`, now, ended)

	s := runJSON(t, ws, "cycle", "status")["sides"].([]any)[2].(map[string]any)
	if s["side"] != "retro" || s["state"] != "idle" || s["running"] != nil || s["last_result"] != "completed" ||
		s["last_end_reason"] != "budget" || s["last_spent_usd"] != 0.75 || s["last_started_at"] == nil || s["last_ended_at"] == nil {
		t.Errorf("sides[2] = %v", s)
	}

	var lines []string
	for _, line := range strings.Split(runText(t, ws, "cycle", "status"), "\n") {
		if side, _, ok := strings.Cut(line, ":"); ok && strings.HasSuffix(side, "の側") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "計画の側:") || !strings.HasPrefix(lines[1], "実行の側:") ||
		lines[2] != "振り返りの側: 走っていません・使った額 0.7500 USD・終わった理由 budget" {
		t.Errorf("side lines = %q", lines)
	}
}

// 共有の費用の上限の様子（使った額と予約額）は、3 つの側の開いている周の合計。
func TestCycleStatusSides_SharedBudgetSumsThreeSides(t *testing.T) {
	ws, ids := sideRunningWorkspace(t)
	coretest.InsertChallenge(t, ws, "t")
	now := time.Now().UTC().Format(csTimeLayout)
	for i, side := range allSides {
		cycle, cost := ids[side], int64(100000<<i) // 0.1・0.2・0.4 USD
		coretest.InsertRun(t, ws, coretest.InsertRunInput{
			ChallengeID: 1, CycleID: &cycle, Kind: "judgment", PID: 1, Host: "h", HeartbeatAt: now, StartedAt: now, EndedAt: now,
			Result: "succeeded", MaxBudgetUSD: 2000000, BudgetBucket: "impl", CostUSD: &cost, CostSource: "reported",
		})
		// 終わっていない run の上限が予約額: 1・2・4 USD。終わっていない run は課題ごとに 1 件なので、課題を側ごとに分ける。
		coretest.InsertChallenge(t, ws, side)
		coretest.InsertRun(t, ws, coretest.InsertRunInput{
			ChallengeID: i + 2, CycleID: &cycle, Kind: "judgment", PID: 1, Host: "h", HeartbeatAt: now, StartedAt: now,
			MaxBudgetUSD: int64(1000000 << i), BudgetBucket: "impl",
		})
	}
	budget := runJSON(t, ws, "cycle", "status")["shared_budget"].(map[string]any)
	if budget["spent_usd"] != 0.7 || budget["reserved_usd"] != 7.0 {
		t.Errorf("shared_budget = %v, want spent 0.7 and reserved 7", budget)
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

// AC-88224043・AC-a87526c1: --side はその側だけ、指定なしは走っているすべての側。
func TestCycleStop_Side(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"--side", "plan"}, []string{"plan"}},
		{[]string{"--side", "exec"}, []string{"exec"}},
		{[]string{"--side", "retro"}, []string{"retro"}},
		{nil, allSides},
	} {
		ws, ids := sideRunningWorkspace(t)
		if doc := runJSON(t, ws, append([]string{"cycle", "stop"}, tc.args...)...); doc["requested"] != true {
			t.Fatalf("stop %v = %v", tc.args, doc)
		}
		if got := stoppedSides(t, ws, ids); !slices.Equal(got, tc.want) {
			t.Errorf("stop %v: stopped = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestCycleStop_UnknownSideIsUsageErrorAndWritesNothing(t *testing.T) {
	ws, ids := sideRunningWorkspace(t)
	for _, v := range []string{"both", ""} {
		code, _, stderr := runCLIRaw(t, "--workspace", ws, "cycle", "stop", "--side", v)
		if code == 0 || !strings.Contains(stderr, "--side") {
			t.Errorf("--side %q: code = %d, stderr = %q", v, code, stderr)
		}
	}
	if got := stoppedSides(t, ws, ids); len(got) != 0 {
		t.Errorf("an unknown side wrote a stop request: %v", got)
	}
}
