package cli

import (
	"bytes"
	"strings"
	"testing"
)

// 利用上限で判断点が落ちて終わったサイクルは、「完了」と見分けられる表示と、終了コード 3（途中終了）で終わる。
// 結果は標準出力に出し、標準エラーには何も出さない（error は出さない。オーナーの決定 2026-12-03・#1398）。
// 周の結果の JSON（result は completed のまま・終わった理由 rate_limited）は変えない。
// 比べるために、利用上限でないサイクルは、同じ形で終了コード 0・completed で終わることも確かめる。
func TestCycle_RateLimitedEnd_DistinctDisplayAndExitCode(t *testing.T) {
	const rateLimitedJ1 = `{"is_error":true,"result":"You've hit your limit"}`
	const notMineJ1 = `{"is_error":false,"structured_output":{"verdict":"not_mine","reason":"r"}}`
	setup := func(t *testing.T, j1 string) string {
		ws := setupWorkspaceWithPosition(t)
		createTitled(t, ws, "a")
		createTitled(t, ws, "b")
		putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{{Match: fakeClaudeJ1Match, Tag: "J1", Stdout: j1}}, "")
		return ws
	}
	// cycleSummaryLine は、テキストの表示から、サイクルの結果の行（「契機:」を含む行）を返す。
	cycleSummaryLine := func(out string) string {
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, "契機:") {
				return l
			}
		}
		return ""
	}
	for _, tc := range []struct {
		name        string
		j1          string
		wantExit    int
		wantReason  any
		wantSummary string // テキストの結果の行に含む語
		denySummary string // テキストの結果の行に含まない語
	}{
		{"利用上限", rateLimitedJ1, exitCycleRateLimited, "rate_limited", "利用上限で途中終了", "completed"},
		{"利用上限でない", notMineJ1, 0, "settled", "completed", "利用上限"},
	} {
		t.Run(tc.name+"/text", func(t *testing.T) {
			ws := setup(t, tc.j1)
			var stdout, stderr bytes.Buffer
			code := runWithLookPath([]string{"cycle", "--workspace", ws}, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))
			if code != tc.wantExit {
				t.Fatalf("exit = %d, want %d (stderr=%s)", code, tc.wantExit, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
			line := cycleSummaryLine(stdout.String())
			if !strings.Contains(line, tc.wantSummary) || strings.Contains(line, tc.denySummary) {
				t.Errorf("summary line = %q, want it to contain %q and not %q", line, tc.wantSummary, tc.denySummary)
			}

			// cycle status も、終わった理由が利用上限なら、同じ「途中終了（完了ではない）」の表示にする。
			var sout, serr bytes.Buffer
			if code := runWithLookPath([]string{"cycle", "status", "--workspace", ws}, strings.NewReader(""), &sout, &serr, defaultCommands(), lookPathFor(t)); code != 0 {
				t.Fatalf("cycle status exit = %d (stderr=%s)", code, serr.String())
			}
			if got := strings.Contains(sout.String(), "利用上限で途中終了（完了ではない）"); got != (tc.wantExit == exitCycleRateLimited) {
				t.Errorf("cycle status = %q, rate-limited notice shown = %v", sout.String(), got)
			}
		})
		t.Run(tc.name+"/json", func(t *testing.T) {
			ws := setup(t, tc.j1)
			var stdout, stderr bytes.Buffer
			code := runWithLookPath([]string{"cycle", "--workspace", ws, "--json"}, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))
			if code != tc.wantExit {
				t.Fatalf("exit = %d, want %d (stderr=%s)", code, tc.wantExit, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
			doc := decodeJSON(t, stdout.String())
			c, _ := doc["cycle"].(map[string]any)
			if c["end_reason"] != tc.wantReason || c["result"] != "completed" {
				t.Errorf("cycle = %v, want end_reason=%v and result=completed", c, tc.wantReason)
			}
		})
	}
}
