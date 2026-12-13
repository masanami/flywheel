package engine

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

func TestCodexWorkflowRecordsEstimatedCostAndResumesThread(t *testing.T) {
	testCodexWorkflow(t, "", "")
}

func TestCodexWorkflowIncompleteCost(t *testing.T) { testCodexWorkflow(t, "incomplete", "step_error") }
func TestCodexWorkflowInvalidOutput(t *testing.T)  { testCodexWorkflow(t, "invalid", "invalid_output") }

// roundStep はラウンドの中で、ステップ id の実行を返す（定義の前後に宣言の順を乱す段があっても、Codex のステップを取り違えない）。
func roundStep(t *testing.T, r *runstate.Round, id string) *runstate.StepExecution {
	t.Helper()
	for _, s := range r.Steps {
		if s.Step == id {
			return s
		}
	}
	t.Fatalf("round %d has no execution of step %q: %+v", r.No, id, r.Steps)
	return nil
}

func testCodexWorkflow(t *testing.T, mode, outcome string) {
	testCodexWorkflowNamed(t, "codex-provider", mode, outcome)
}

func testCodexWorkflowNamed(t *testing.T, name, mode, outcome string) *Engine {
	dir := t.TempDir()
	t.Setenv("FAKE_FENCE_LOG", filepath.Join(dir, "fence.log"))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PROVIDER_DIR", dir)
	t.Setenv("FAKE_PROVIDER_MODE", mode)
	bin := filepath.Join(dir, "codex")
	script := `#!/bin/sh
set -eu
` + fakeCodexHandshake + `
read -r thread
if test -f "$FAKE_PROVIDER_DIR/started"; then
  case "$thread" in *'"method":"thread/resume"'*'"threadId":"thread-test"'*) ;; *) exit 8;; esac
  count=2000; output=200; total=2200
else
  case "$thread" in *'"method":"thread/start"'*) ;; *) exit 9;; esac
  touch "$FAKE_PROVIDER_DIR/started"; count=1000; output=100; total=1100
fi
printf '{"id":%s,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol"}}\n' $((2+fence))
read -r turn
printf '{"id":%s,"result":{"turn":{"id":"test-turn","status":"inProgress"}}}\n' $((3+fence))
printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-test","turnId":"test-turn","tokenUsage":{"total":{"inputTokens":%s,"cachedInputTokens":0,"outputTokens":%s,"reasoningOutputTokens":0,"totalTokens":%s}}}}\n' "$count" "$output" "$total"
if test "$FAKE_PROVIDER_MODE" = incomplete; then exit 0; fi
if test "$FAKE_PROVIDER_MODE" = invalid; then
 printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"test-turn","item":{"type":"agentMessage","text":"{}","phase":"final_answer"}}}'
else
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"test-turn","item":{"type":"agentMessage","text":"{\"outcome\":\"pass\",\"summary\":\"ok\"}","phase":"final_answer"}}}'
fi
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-test","turn":{"id":"test-turn","status":"completed"}}}'
read -r finish
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	st, e := startWith(t, name, nil, func(e *Engine) { e.CodexBin, e.CodexFenceExe = bin, "/fake/it's/flywheel" })
	if mode != "" {
		first := roundStep(t, st.Unit(MainUnit).Rounds[0], "implement")
		if first.Outcome != outcome {
			t.Fatalf("outcome = %s, want %s", first.Outcome, outcome)
		}
		if mode == "incomplete" && (!first.CostUnknown || first.CostUSD == nil || *first.CostUSD != 2) {
			t.Fatalf("incomplete cost: %+v", first)
		}
		return e
	}
	if st.Status != runstate.StatusWaiting {
		t.Fatalf("status=%s", st.Status)
	}
	u := st.Unit(MainUnit)
	first := roundStep(t, u.Rounds[0], "implement")
	// 記録した起動の引数は、柵のフックと、その信頼済みの指定（-c の引数）を含む。
	for _, want := range []string{"features.hooks=true", "hooks.PreToolUse=", "flow __codex-fence", "hooks.state="} {
		if !strings.Contains(strings.Join(first.Argv, " "), want) {
			t.Errorf("the recorded argv lacks %q: %q", want, first.Argv)
		}
	}
	if first.Engine != "codex" || first.SessionID != "thread-test" || !first.CostEstimated || first.CostUSD == nil || math.Abs(*first.CostUSD-0.003) > 1e-9 || first.ProviderUsage == "" {
		t.Fatalf("first %+v", first)
	}
	st, err := resolve(t, e, Resolution{Unit: MainUnit, Input: "respond", HasInput: true})
	if err != nil || st.Status != runstate.StatusSucceeded {
		t.Fatalf("resume %v %v", st, err)
	}
	u = st.Unit(MainUnit)
	last := roundStep(t, u.Rounds[len(u.Rounds)-1], "fix")
	if last.Engine != "codex" || !last.Resume || last.SessionID != "thread-test" || !last.CostEstimated || last.CostUSD == nil || math.Abs(*last.CostUSD-0.003) > 1e-9 {
		t.Fatalf("resumed %+v", last)
	}
	if math.Abs(u.Budget.SpentUSD-0.006) > 1e-9 {
		t.Fatalf("budget %+v", u.Budget)
	}
	return e
}

// Codex のステップは、起動のたびに柵のフックを載せて信頼済みにする。gh pr merge の拒否を外すのは、allow_pr_merge: true のステップだけ。
func TestCodexStepsCarryTheCommandFenceAndOnlyAllowPRMergeStepsMayMerge(t *testing.T) {
	e := testCodexWorkflowNamed(t, "codex-fence", "", "")
	// 指示文にも禁止を書く。gh pr merge の禁止を外すのは allow_pr_merge: true のステップだけ。
	for name, mayMerge := range map[string]bool{"implement.1": false, "fix.1": true} {
		p, err := os.ReadFile(filepath.Join(e.Run.Dir, runstate.LogsDir, name+".prompt.md"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(p), "既定ブランチへ `git push` しない") {
			t.Errorf("%s: the prompt does not forbid pushing to the default branch:\n%s", name, p)
		}
		if got := strings.Contains(string(p), "`gh pr merge` を実行しない"); got == mayMerge {
			t.Errorf("%s: forbids gh pr merge = %v, allow_pr_merge = %v", name, got, mayMerge)
		}
	}
	b, err := os.ReadFile(os.Getenv("FAKE_FENCE_LOG"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("fenced launches = %d, want 2: %q", len(lines), lines)
	}
	for i, l := range lines {
		for _, want := range []string{"features.hooks=true", `command="'/fake/it'\\''s/flywheel' flow __codex-fence`, `hooks.state={"K:0"={trusted_hash="sha256:H"}}`, "exit 2"} {
			if !strings.Contains(l, want) {
				t.Errorf("launch %d lacks %q: %s", i+1, want, l)
			}
		}
	}
	// 1 つ目（implement）は gh pr merge を拒否し、2 つ目（fix。allow_pr_merge: true）は拒否を外す。
	if strings.Contains(lines[0], "--allow-merge") || !strings.Contains(lines[1], "--allow-merge") {
		t.Errorf("allow-merge must be set only on the allow_pr_merge step:\n%s\n%s", lines[0], lines[1])
	}
}

// 柵のフックを載せられない（flywheel の実行ファイルが分からない）ときは、柵なしで起動せずステップを失敗にする。
func TestCodexStepFailsWithoutTheFence(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	marker := filepath.Join(dir, "started")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, _ := startWith(t, "codex-provider", nil, func(e *Engine) { e.CodexBin = bin })
	first := st.Unit(MainUnit).Rounds[0].Steps[0]
	if first.Outcome != "step_error" || !strings.Contains(first.Error, "command fence") {
		t.Fatalf("step %+v", first)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("codex was started without the fence")
	}
}
