package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// AC-2208bdf8・9a0128c3: 画面の「サイクルを回す」は、進むものがある側ごとに 1 回始め、`cycle --detach` と同じ形を返す。
func TestCyclePost_StartsEachSideWithWork(t *testing.T) {
	for _, tc := range []struct {
		execRunning bool
		execWork    bool
		started     []core.CycleSide
		body        string
	}{
		{false, true, []core.CycleSide{core.CycleSidePlan, core.CycleSideExec}, `{"cycle":{"reason":"started","side":"exec","started":true},"sides":[` +
			`{"cycle":{"reason":"started","side":"plan","started":true},"side":"plan"},` +
			`{"cycle":{"reason":"started","side":"exec","started":true},"side":"exec"}]}` + "\n"},
		{true, true, []core.CycleSide{core.CycleSidePlan}, `{"cycle":{"reason":"already_running","side":"exec","started":false},"sides":[` +
			`{"cycle":{"reason":"started","side":"plan","started":true},"side":"plan"},` +
			`{"cycle":{"reason":"already_running","side":"exec","started":false},"side":"exec"}]}` + "\n"},
		// 走っていて進むものの数えが 0 の側（排他は生きている）も already_running の要素にする。
		{true, false, []core.CycleSide{core.CycleSidePlan}, `{"cycle":{"reason":"already_running","side":"exec","started":false},"sides":[` +
			`{"cycle":{"reason":"started","side":"plan","started":true},"side":"plan"},` +
			`{"cycle":{"reason":"already_running","side":"exec","started":false},"side":"exec"}]}` + "\n"},
	} {
		ws := initWorkspaceWithWork(t)
		if tc.execWork {
			addExecWork(t, ws)
		}
		if tc.execRunning {
			if _, err := openStore(t, ws).BeginCycle(context.Background(), core.BeginCycleInput{Trigger: "cron", BudgetUSD: 10, Exclusive: true, Side: core.CycleSideExec}); err != nil {
				t.Fatal(err)
			}
		}
		port, r := recordingServer(t, ws, CycleLaunch{Started: true})

		code, body := apiPost(t, port, cyclePath, "")

		if code != 200 || body != tc.body {
			t.Errorf("execRunning=%v execWork=%v: POST = %d %s, want %s", tc.execRunning, tc.execWork, code, body, tc.body)
		}
		if !slices.Equal(r.sides, tc.started) || r.trigger != core.CycleTriggerUI {
			t.Errorf("execRunning=%v: started sides = %v trigger = %q, want %v", tc.execRunning, r.sides, r.trigger, tc.started)
		}
	}
}

// 片側の起動に失敗したときのエラーは、先に始めた側を示す。
func TestStartSideCycles_ErrorNamesTheSideAlreadyStarted(t *testing.T) {
	sides := []core.CycleSideReadiness{{Side: core.CycleSidePlan, HasWork: true}, {Side: core.CycleSideExec, HasWork: true}}
	boom := errors.New("boom")

	_, err := StartSideCycles("ws", core.CycleTriggerUI, sides, func(_, _ string, side core.CycleSide) (CycleLaunch, error) {
		if side == core.CycleSideExec {
			return CycleLaunch{}, boom
		}
		return CycleLaunch{Started: true}, nil
	})

	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "plan の側のサイクルは始めた") || !strings.Contains(err.Error(), "exec の側を始められない") {
		t.Fatalf("err = %v", err)
	}
}
