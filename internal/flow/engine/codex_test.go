package engine

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

func TestCodexWorkflowRecordsEstimatedCostAndResumesThread(t *testing.T) {
	testCodexWorkflow(t, "", "")
}

func TestCodexWorkflowIncompleteCost(t *testing.T) { testCodexWorkflow(t, "incomplete", "step_error") }
func TestCodexWorkflowInvalidOutput(t *testing.T)  { testCodexWorkflow(t, "invalid", "invalid_output") }

func testCodexWorkflow(t *testing.T, mode, outcome string) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PROVIDER_DIR", dir)
	t.Setenv("FAKE_PROVIDER_MODE", mode)
	bin := filepath.Join(dir, "codex")
	script := `#!/bin/sh
set -eu
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r thread
if test -f "$FAKE_PROVIDER_DIR/started"; then
  case "$thread" in *'"method":"thread/resume"'*'"threadId":"thread-test"'*) ;; *) exit 8;; esac
  count=2000; output=200; total=2200
else
  case "$thread" in *'"method":"thread/start"'*) ;; *) exit 9;; esac
  touch "$FAKE_PROVIDER_DIR/started"; count=1000; output=100; total=1100
fi
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol"}}'
read -r turn
printf '%s\n' '{"id":3,"result":{"turn":{"id":"test-turn","status":"inProgress"}}}'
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
	st, e := startWith(t, "codex-provider", nil, func(e *Engine) { e.CodexBin = bin })
	if mode != "" {
		first := st.Unit(MainUnit).Rounds[0].Steps[0]
		if first.Outcome != outcome {
			t.Fatalf("outcome = %s, want %s", first.Outcome, outcome)
		}
		if mode == "incomplete" && (!first.CostUnknown || first.CostUSD == nil || *first.CostUSD != 2) {
			t.Fatalf("incomplete cost: %+v", first)
		}
		return
	}
	if st.Status != runstate.StatusWaiting {
		t.Fatalf("status=%s", st.Status)
	}
	u := st.Unit(MainUnit)
	first := u.Rounds[0].Steps[0]
	if first.Engine != "codex" || first.SessionID != "thread-test" || !first.CostEstimated || first.CostUSD == nil || math.Abs(*first.CostUSD-0.003) > 1e-9 || first.ProviderUsage == "" {
		t.Fatalf("first %+v", first)
	}
	st, err := resolve(t, e, Resolution{Unit: MainUnit, Input: "respond", HasInput: true})
	if err != nil || st.Status != runstate.StatusSucceeded {
		t.Fatalf("resume %v %v", st, err)
	}
	u = st.Unit(MainUnit)
	last := u.Rounds[len(u.Rounds)-1].Steps[0]
	if last.Engine != "codex" || !last.Resume || last.SessionID != "thread-test" || !last.CostEstimated || last.CostUSD == nil || math.Abs(*last.CostUSD-0.003) > 1e-9 {
		t.Fatalf("resumed %+v", last)
	}
	if math.Abs(u.Budget.SpentUSD-0.006) > 1e-9 {
		t.Fatalf("budget %+v", u.Budget)
	}
}
