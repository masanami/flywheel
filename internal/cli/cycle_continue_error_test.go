package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/server"
)

// #1720: settled で終えたサイクルが続きのサイクルを始められなかったら、テキストの 1 行と --json の continue_error に理由を出す。
// 終了コードは変えない。

// continueWorkspace は、計画の側のサイクルが settled で終わった後に、始められるものが残るワークスペース。
func continueWorkspace(t *testing.T) string {
	t.Helper()
	ws := setupWorkspaceWithPosition(t)
	createTitled(t, ws, "work")
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")
	late := createTitled(t, ws, "late")
	setChallengeStatusForTest(t, ws, late, "done")
	coretest.Exec(t, ws, `CREATE TRIGGER add_work AFTER UPDATE OF ended_at ON cycle WHEN NEW.ended_at IS NOT NULL
		BEGIN UPDATE challenge SET status = 'unclassified' WHERE id = 2; END`)
	return ws
}

const continueFailedPrefix = "続きのサイクルを始められませんでした: "

func failingStarter() *fakeStarter {
	return &fakeStarter{err: errors.New("cannot start\nsecond line")}
}

func TestCycle_ContinueError_TextHasOneLineWithTheReason(t *testing.T) {
	parallelTools(t, false)
	ws := continueWorkspace(t)

	code, stdout, stderr := runWithStarter(t, failingStarter(), "cycle", "--side", "plan", "--workspace", ws)

	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr)
	}
	var lines []string
	for _, l := range strings.Split(stdout, "\n") {
		if strings.Contains(l, continueFailedPrefix) {
			lines = append(lines, strings.TrimSpace(l))
		}
	}
	if len(lines) != 1 || !strings.HasPrefix(lines[0], continueFailedPrefix+"cannot start") || !strings.Contains(lines[0], "second line") {
		t.Errorf("lines = %q, want one line with the whole reason (stdout=%q)", lines, stdout)
	}
}

func TestCycle_ContinueError_JSONHasTheReason(t *testing.T) {
	parallelTools(t, false)
	ws := continueWorkspace(t)

	code, stdout, stderr := runWithStarter(t, failingStarter(), "cycle", "--side", "plan", "--workspace", ws, "--json")

	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr)
	}
	if got := decodeJSON(t, stdout)["continue_error"]; got != "cannot start\nsecond line" {
		t.Errorf("continue_error = %#v, want the reason", got)
	}
}

func TestCycle_ContinueError_NullAndNoLineWhenTheNextCycleStarts(t *testing.T) {
	parallelTools(t, false)
	ws := continueWorkspace(t)
	st := &fakeStarter{launch: server.CycleLaunch{Started: true}}

	code, stdout, stderr := runWithStarter(t, st, "cycle", "--side", "plan", "--workspace", ws, "--json")

	if code != 0 || len(st.calls) != 1 {
		t.Fatalf("exit=%d calls=%v stderr=%s", code, st.calls, stderr)
	}
	if v, ok := decodeJSON(t, stdout)["continue_error"]; !ok || v != nil {
		t.Errorf("continue_error = %#v (present=%v), want null", v, ok)
	}

	code, stdout, stderr = runWithStarter(t, st, "cycle", "--side", "plan", "--workspace", ws)
	if code != 0 || strings.Contains(stdout, continueFailedPrefix) {
		t.Errorf("exit=%d stdout=%q stderr=%q, want no failure line", code, stdout, stderr)
	}
}

// 側を指定しない呼び出しでは、側ごとの要素に載る。
func TestCycle_ContinueError_PerSideWhenNoSideIsGiven(t *testing.T) {
	parallelTools(t, false)
	ws := continueWorkspace(t)

	code, stdout, stderr := runWithStarter(t, failingStarter(), "cycle", "--workspace", ws, "--json")

	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr)
	}
	doc := decodeJSON(t, stdout)
	var plan map[string]any
	for _, s := range doc["sides"].([]any) {
		if m := s.(map[string]any); m["side"] == "plan" {
			plan = m
		}
	}
	if plan == nil || plan["continue_error"] != "cannot start\nsecond line" {
		t.Errorf("sides[plan] = %v, want continue_error (doc=%v)", plan, doc)
	}
}
