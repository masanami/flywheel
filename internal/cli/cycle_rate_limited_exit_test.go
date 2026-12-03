package cli

import (
	"bytes"
	"strings"
	"testing"
)

// 利用上限で判断点が落ちて終わった周は、「完了」と見分けられる表示と、終了コード 3 で終わる。
// 周の結果の JSON（result は completed のまま・終わった理由 rate_limited）は変えない。
func TestCycle_RateLimitedEnd_DistinctDisplayAndExitCode(t *testing.T) {
	setup := func(t *testing.T) string {
		ws := setupWorkspaceWithPosition(t)
		createTitled(t, ws, "a")
		createTitled(t, ws, "b")
		putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{{Match: fakeClaudeJ1Match, Tag: "J1",
			Stdout: `{"is_error":true,"result":"You've hit your limit"}`}}, "")
		return ws
	}
	t.Run("text", func(t *testing.T) {
		ws := setup(t)
		var stdout, stderr bytes.Buffer
		code := runWithLookPath([]string{"cycle", "--workspace", ws}, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))
		if code != exitCycleRateLimited {
			t.Fatalf("exit = %d, want %d (stderr=%s)", code, exitCycleRateLimited, stderr.String())
		}
		first := ""
		for _, l := range strings.Split(stdout.String(), "\n") {
			if strings.Contains(l, "契機:") {
				first = l
			}
		}
		if !strings.Contains(first, "利用上限で途中終了") || strings.Contains(first, "completed") {
			t.Errorf("first line = %q, want a rate-limited ending that is not shown as completed", first)
		}
	})
	t.Run("json", func(t *testing.T) {
		ws := setup(t)
		var stdout, stderr bytes.Buffer
		code := runWithLookPath([]string{"cycle", "--workspace", ws, "--json"}, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))
		if code != exitCycleRateLimited {
			t.Fatalf("exit = %d, want %d (stderr=%s)", code, exitCycleRateLimited, stderr.String())
		}
		doc := decodeJSON(t, stdout.String())
		c, _ := doc["cycle"].(map[string]any)
		if c["end_reason"] != "rate_limited" || c["result"] != "completed" {
			t.Errorf("cycle = %v, want end_reason=rate_limited and result unchanged", c)
		}
	})
}
