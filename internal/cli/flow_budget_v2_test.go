package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/flow"
)

// AC-42bd220f: flow start に spec-draft-v2 と --budget-usd を渡すと、使い方の誤りにならずに flow へ届く。
func TestFlowStart_SpecDraftV2AcceptsTheBudget(t *testing.T) {
	t.Setenv(core.DelegatedRunEnvVar, "")
	if err := os.Unsetenv(core.DelegatedRunEnvVar); err != nil {
		t.Fatal(err)
	}
	var got flow.StartOptions
	old := flowStart
	flowStart = func(_ flow.Env, o flow.StartOptions) int { got = o; return 0 }
	t.Cleanup(func() { flowStart = old })
	args := []string{"flow", "start", "--workspace", flowWorkspaceDir(t), "--permission-mode", "auto", "--delegated-run", "R-1", "--budget-usd", "8", flow.SpecDraftV2Flow}
	var out, errb bytes.Buffer
	if code := run(args, strings.NewReader(""), &out, &errb, defaultCommands()); code != 0 {
		t.Fatalf("exit %d %s", code, errb.String())
	}
	if got.Name != "spec-draft-v2" || got.BudgetUSD != 8 {
		t.Errorf("options = %+v", got)
	}
}
