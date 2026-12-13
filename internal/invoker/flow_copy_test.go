package invoker

import (
	"context"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 複製の出力は、終了コード 0 のときは標準出力の結果を、3（元が無い）・4（複製できない元）のときは標準エラーの理由を、core の型へ写す。
// ほかの終了・読めない出力・起動できないは、複製が書かれたかを言えない失敗の種類で返す。
func TestCopyFlow_ResultsAndShape(t *testing.T) {
	const ok = `{"name":"ticket-copy","display_name":"標準 のコピー","path":"/ws/.flywheel/flows/ticket-copy","prompts_copied":4,"source_name":"ticket-codex"}`
	for name, tc := range map[string]struct {
		fx   fakeClaudeFixture
		want core.RunResult
		kind string
	}{
		"succeeded":             {fakeClaudeFixture{Stdout: ok}, core.RunResultSucceeded, ""},
		"source missing":        {fakeClaudeFixture{Stderr: "no such flow", ExitCode: 3}, core.RunResultErrored, core.FlowCopyFailureSourceMissing},
		"refused":               {fakeClaudeFixture{Stderr: "bad flow", ExitCode: 4}, core.RunResultErrored, core.FlowCopyFailureRefused},
		"failed without a kind": {fakeClaudeFixture{Stderr: "disk full", ExitCode: 1}, core.RunResultErrored, ""},
		"kind but no reason":    {fakeClaudeFixture{ExitCode: 3}, core.RunResultErrored, ""},
		"other exit code":       {fakeClaudeFixture{Stderr: "boom", ExitCode: 2}, core.RunResultErrored, ""},
		"not json":              {fakeClaudeFixture{Stdout: "oops"}, core.RunResultMalformed, ""},
		"no name":               {fakeClaudeFixture{Stdout: `{"display_name":"x"}`}, core.RunResultMalformed, ""},
	} {
		t.Run(name, func(t *testing.T) {
			in, _ := contractInput(t, tc.fx)
			out, err := NewLauncher().CopyFlow(context.Background(), in)
			if err != nil || out.Result != tc.want || out.FailureKind != tc.kind {
				t.Fatalf("result = %s kind %q err %v (%s), want %s %q", out.Result, out.FailureKind, err, out.ErrorSummary, tc.want, tc.kind)
			}
			if tc.want != core.RunResultSucceeded && out.ErrorSummary == "" {
				t.Errorf("no reason")
			}
		})
	}
	in, _ := contractInput(t, fakeClaudeFixture{Stdout: ok})
	out, _ := NewLauncher().CopyFlow(context.Background(), in)
	want := core.FlowCopyOutput{Result: core.RunResultSucceeded, Name: "ticket-copy", DisplayName: "標準 のコピー", SourceName: "ticket-codex", PromptsCopied: 4}
	if out != want {
		t.Errorf("output = %+v, want %+v", out, want)
	}
	missing := core.ContractLaunchInput{Command: []string{"/no/such/flywheel", "flow", "copy"}, TimeoutSec: 5}
	if out, _ := NewLauncher().CopyFlow(context.Background(), missing); out.Result != core.RunResultLaunchFailed {
		t.Errorf("missing executable = %s, want launch_failed", out.Result)
	}
}
