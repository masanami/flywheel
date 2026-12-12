package invoker

import (
	"context"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

const sampleFlowList = `{"flows":[{"name":"alpha","display_name":"アルファ","source":"workspace","kind":"new","layout":"folder","path":"/ws/a","description":"d",
  "derived_from":{"name":"base","display_name":"基本","source":"builtin","layout":"builtin","content_sha256":"0123456789abcdef","lineage":"base","flywheel_version":"v","copied_at":"t"},
  "lineage":"base","purpose":null,"engine":"claude","version":null,"ok":false,"problems":[{"file":"/ws/a/flow.yaml","line":null,"message":"bad"}],
  "problem_count":1,"unchecked_reason":null,"readable":true,"content_sha256":"","sha256":"","system_display_name":null,
  "derived_state":"found","derived_changed":true,"diff":{"state":"changed","removed":["x"],"added":[],"changed":["y"]}}]}`

// 一覧は終了コード 0 の JSON だけを読み、core の型へ写す。ほかの終了・読めない出力・起動できないは失敗の種類で返す。
func TestListFlows_ResultsAndShape(t *testing.T) {
	for name, tc := range map[string]struct {
		fx   fakeClaudeFixture
		want core.RunResult
	}{
		"exit 0 with json": {fakeClaudeFixture{Stdout: sampleFlowList}, core.RunResultSucceeded},
		"exit 1":           {fakeClaudeFixture{Stdout: sampleFlowList, ExitCode: 1}, core.RunResultErrored},
		"not json":         {fakeClaudeFixture{Stdout: "oops"}, core.RunResultMalformed},
		"no flows":         {fakeClaudeFixture{Stdout: `{}`}, core.RunResultMalformed},
	} {
		t.Run(name, func(t *testing.T) {
			in, _ := contractInput(t, tc.fx)
			out, err := NewLauncher().ListFlows(context.Background(), in)
			if err != nil || out.Result != tc.want {
				t.Fatalf("result = %s err %v (%s), want %s", out.Result, err, out.ErrorSummary, tc.want)
			}
		})
	}
	in, _ := contractInput(t, fakeClaudeFixture{Stdout: sampleFlowList})
	out, _ := NewLauncher().ListFlows(context.Background(), in)
	if len(out.Flows) != 1 {
		t.Fatalf("flows = %+v", out.Flows)
	}
	e := out.Flows[0]
	if e.Name != "alpha" || e.DisplayName != "アルファ" || e.OK || e.DerivedFrom == nil || e.DerivedFrom.ContentSHA256 != "0123456789abcdef" ||
		e.ProblemCount == nil || *e.ProblemCount != 1 || len(e.Problems) != 1 || e.Problems[0].Line != nil || e.Problems[0].Message != "bad" ||
		e.DerivedState == nil || *e.DerivedState != "found" || e.DerivedChanged == nil || !*e.DerivedChanged ||
		e.Diff == nil || e.Diff.State != "changed" || len(e.Diff.Removed) != 1 || len(e.Diff.Changed) != 1 {
		t.Errorf("entry = %+v", e)
	}
	missing := core.ContractLaunchInput{Command: []string{"/no/such/flywheel", "flow", "list"}, TimeoutSec: 5}
	if out, _ := NewLauncher().ListFlows(context.Background(), missing); out.Result != core.RunResultLaunchFailed {
		t.Errorf("missing executable = %s, want launch_failed", out.Result)
	}
}

const sampleFlowShow = `{"name":"alpha","display_name":"アルファ","check":{"ok":true,"problems":[]},"limits":[{"name":"loop","value":3}],
  "steps":[{"id":"s1","kind":"select","description":"","engine":"","prompt":null,"agent":null,"select_value":"$steps.a.b",
  "transitions":[{"outcome":"yes","to_kind":"goto","to":"s2","reason":"","limit":{"name":"loop","value":3},"retry":0,"exhausted":{"to_kind":"fail","to":"","reason":"over","limit":null,"retry":0,"exhausted":null}}],
  "budget_usd":null,"timeout":"5m0s","timeout_seconds":300,"contract_kind":null,"observe":null,"run":null,"allow_pr_merge":null,"subagents":[]}]}`

// 詳細は終了コード 0 の JSON を読み、ステップ・遷移（埋め込みの行き先を含む）・上限を写す。
func TestShowFlow_ResultsAndShape(t *testing.T) {
	in, _ := contractInput(t, fakeClaudeFixture{Stdout: sampleFlowShow})
	out, err := NewLauncher().ShowFlow(context.Background(), in)
	if err != nil || out.Result != core.RunResultSucceeded || out.Doc == nil {
		t.Fatalf("out = %+v err %v", out, err)
	}
	s := out.Doc.Steps[0]
	tr := s.Transitions[0]
	if len(out.Doc.Steps) != 1 || s.ID != "s1" || s.SelectValue != "$steps.a.b" || s.Timeout == nil || *s.Timeout != "5m0s" ||
		tr.Outcome != "yes" || tr.ToKind != "goto" || tr.To != "s2" || tr.Limit == nil || *tr.Limit.Value != 3 || tr.Exhausted == nil || tr.Exhausted.Reason != "over" ||
		len(out.Doc.Limits) != 1 || !out.Doc.Check.OK {
		t.Errorf("doc = %+v", out.Doc)
	}
	for name, fx := range map[string]fakeClaudeFixture{"exit 1": {Stdout: sampleFlowShow, ExitCode: 1}} {
		in, _ := contractInput(t, fx)
		if out, _ := NewLauncher().ShowFlow(context.Background(), in); out.Result != core.RunResultErrored {
			t.Errorf("%s = %s, want errored", name, out.Result)
		}
	}
	in, _ = contractInput(t, fakeClaudeFixture{Stdout: "oops"})
	if out, _ := NewLauncher().ShowFlow(context.Background(), in); out.Result != core.RunResultMalformed {
		t.Errorf("not json = %s, want malformed", out.Result)
	}
}
