package cli

import (
	"strings"
	"testing"
	"time"
)

// #1720: 走っているサイクルに見ているタスクが無く、チェックの結果を待っているものがあるとき、`cycle status` のテキストは件数を出す。

const nothingWatchedLine = "  見ているタスクはありません\n"

func TestCycleStatusText_PendingChecksAreCountedWhenNothingIsWatched(t *testing.T) {
	parallelTools(t, false)
	ws, _ := runningCycleWorkspace(t, time.Second)
	newVerifyingForCase(t, ws, true)
	calls := withFakeGHRoutesOnPATH(t, ghChecksRoutes("open", checkRunsPending))

	doc := runJSON(t, ws, "cycle", "status")
	if n := len(calls()); n != 0 {
		t.Errorf("--json called gh %d times, want 0", n)
	}
	if w := doc["running"].(map[string]any)["watching"].([]any); len(w) != 0 {
		t.Fatalf("watching = %v, want empty (the premise)", w)
	}

	code, out, errOut := runCLIRaw(t, "cycle", "status", "--workspace", ws)
	if code != 0 {
		t.Fatalf("exit = %d (%s)", code, errOut)
	}
	want := "  チェックの結果を待っているもの: 1 件（flywheel status の「外を待っているもの」に出ます）\n"
	if !strings.Contains(out, want) || strings.Contains(out, nothingWatchedLine) {
		t.Errorf("out = %q, want %q instead of %q", out, want, nothingWatchedLine)
	}
}

func TestCycleStatusText_CompletedChecksKeepTheNothingWatchedLine(t *testing.T) {
	parallelTools(t, false)
	ws, _ := runningCycleWorkspace(t, time.Second)
	newVerifyingForCase(t, ws, true)
	withFakeGHRoutesOnPATH(t, ghChecksRoutes("open", checkRunsComplete))

	code, out, errOut := runCLIRaw(t, "cycle", "status", "--workspace", ws)
	if code != 0 {
		t.Fatalf("exit = %d (%s)", code, errOut)
	}
	if !strings.Contains(out, nothingWatchedLine) || strings.Contains(out, "チェックの結果を待っているもの") {
		t.Errorf("out = %q, want the nothing-watched line only", out)
	}
}
