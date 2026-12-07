package cli

import (
	"slices"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/server"
)

// #988 AC-121 と S4e-1（AC-72343adf）: 計画の側のサイクルが settled で終わり、計画の側にいま始められるものが残っていれば、
// 計画の側だけを、きっかけ continue で 1 回始める。残りは、周の終わりの書き込みに合わせて課題を未分類へ戻すトリガーで作る。
func TestCycle_AC121_SettledCycleStartsTheNextOneWithTheContinueTrigger(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	createTitled(t, ws, "work")
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")
	late := createTitled(t, ws, "late")
	setChallengeStatusForTest(t, ws, late, "done")
	coretest.Exec(t, ws, `CREATE TRIGGER add_work AFTER UPDATE OF ended_at ON cycle WHEN NEW.ended_at IS NOT NULL
		BEGIN UPDATE challenge SET status = 'unclassified' WHERE id = 2; END`)
	st := &fakeStarter{launch: server.CycleLaunch{Started: true}}

	code, stdout, stderr := runWithStarter(t, st, "cycle", "--side", "plan", "--workspace", ws, "--json")

	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr)
	}
	if got := decodeCycle(t, stdout)["end_reason"]; got != "settled" {
		t.Fatalf("end_reason = %v, want settled (the premise)", got)
	}
	if !slices.Equal(st.calls, []string{"continue"}) || !slices.Equal(st.sides, []core.CycleSide{core.CycleSidePlan}) {
		t.Fatalf("starter calls = %v sides = %v, want exactly [continue] [plan]", st.calls, st.sides)
	}
}

// #988 AC-121（記録の側）: きっかけ continue で始まったサイクルの記録の trigger は continue になる。
func TestCycle_AC121_TheContinueTriggerIsRecordedOnTheCycle(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	createTitled(t, ws, "work")
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")

	doc := cycleDoc(t, ws, "--trigger", "continue")

	if c := doc["cycle"].(map[string]any); c["trigger"] != "continue" {
		t.Errorf("cycle.trigger = %v, want continue", c["trigger"])
	}
}
