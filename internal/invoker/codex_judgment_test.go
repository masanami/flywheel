package invoker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/adapters/codex"
	"github.com/masanami/flywheel/internal/core"
)

func TestCodexJudgmentIncompleteUsageAndInvalidOutput(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want core.RunResult
	}{
		{"incomplete", core.RunResultErrored},
		{"invalid", core.RunResultInvalidOutput},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := newWorkspace(t)
			t.Setenv("JUDGMENT_TEST_MODE", tc.mode)
			bin := filepath.Join(dir, "codex")
			script := `#!/bin/sh
set -eu
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r config
printf '%s\n' '{"id":2,"result":{"config":{"mcp_servers":{}}}}'
read -r thread
printf '%s\n' '{"id":3,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol","sandbox":{"type":"readOnly","networkAccess":false},"approvalPolicy":"never"}}'
read -r turn
printf '%s\n' '{"id":4,"result":{"turn":{"id":"test-turn","status":"inProgress"}}}'
printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-test","turnId":"test-turn","tokenUsage":{"total":{"inputTokens":1000,"outputTokens":100,"totalTokens":1100}}}}'
if test "$JUDGMENT_TEST_MODE" = incomplete; then exit 0; fi
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"test-turn","item":{"type":"agentMessage","text":"{}","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-test","turn":{"id":"test-turn","status":"completed"}}}'
read -r finish
`
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			l := NewLauncherWithLookPath(func(string) (string, error) { return bin, nil })
			in := baseLaunchInput(t, dir)
			in.OutputSchema = []byte(`{"type":"object","properties":{"outcome":{"type":"string"}},"required":["outcome"],"additionalProperties":false}`)
			out, err := l.invokeCodexJudgment(context.Background(), in)
			if err != nil || out.Result != tc.want {
				t.Fatalf("result: %+v %v", out, err)
			}
			var meta codex.RunResult
			if err := json.Unmarshal([]byte(out.ProviderUsage), &meta); err != nil || meta.Estimate == nil || meta.Estimate.USD == nil || meta.Usage == nil {
				t.Fatalf("raw usage lost: %+v %v", meta, err)
			}
			if tc.mode == "incomplete" {
				if out.EstimatedCostUSD != nil || meta.TurnCompleted || meta.UsageBaseline() != nil {
					t.Fatalf("partial cost treated as final: %+v", out)
				}
			} else if out.EstimatedCostUSD == nil || !meta.TurnCompleted || *out.EstimatedCostUSD != 0.003 {
				t.Fatalf("invalid output lost completed cost: %+v", out)
			}
		})
	}
}
