package invoker

import (
	"context"
	"reflect"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// requested_action.delegate_inputs は任意の文字列の並び。無い・null は空、並びはそのまま写す。文字列でない要素・並びでない値は malformed（契約の状態を更新しない）。
func TestContractCommand_DelegateInputsAreRead(t *testing.T) {
	cases := map[string][]string{
		``:                                       nil,
		`,"delegate_inputs":null`:                nil,
		`,"delegate_inputs":[]`:                  {},
		`,"delegate_inputs":["follow-decision"]`: {"follow-decision"},
		`,"delegate_inputs":["a","b"]`:           {"a", "b"},
	}
	for field, want := range cases {
		in, _ := contractInput(t, fakeClaudeFixture{Stdout: `{"contract_version":1,"run_id":"r","state":"waiting","summary":"","requested_action":{"kind":"approve","decider":"human","text":"t","resolvable_by":"terminal"` + field + `},"artifacts":[],"cost_usd":null}`})
		out, _ := NewLauncher().Status(context.Background(), in)
		if out.Result != core.RunResultSucceeded || out.Status == nil || out.Status.RequestedAction == nil {
			t.Fatalf("field %q: out = %+v", field, out)
		}
		if got := out.Status.RequestedAction.DelegateInputs; len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
			t.Errorf("field %q: DelegateInputs = %#v, want %#v", field, got, want)
		}
	}
	for _, bad := range []string{`"follow-decision"`, `[1]`, `{}`} {
		in, _ := contractInput(t, fakeClaudeFixture{Stdout: `{"contract_version":1,"run_id":"r","state":"waiting","summary":"","requested_action":{"kind":"approve","decider":"human","text":"t","delegate_inputs":` + bad + `},"artifacts":[],"cost_usd":null}`})
		out, _ := NewLauncher().Status(context.Background(), in)
		if out.Result != core.RunResultMalformed || out.Status != nil {
			t.Errorf("delegate_inputs %s: out = %+v, want malformed without a status", bad, out)
		}
	}
}

// 最上位の gate_resolved は任意の真偽。無ければ nil、true・false はそのまま。真偽でない値は malformed。
func TestContractCommand_GateResolvedIsRead(t *testing.T) {
	yes, no := true, false
	cases := map[string]*bool{``: nil, `,"gate_resolved":null`: nil, `,"gate_resolved":true`: &yes, `,"gate_resolved":false`: &no}
	for field, want := range cases {
		in, _ := contractInput(t, fakeClaudeFixture{Stdout: `{"contract_version":1,"run_id":"r","state":"running","summary":""` + field + `,"requested_action":null,"artifacts":[],"cost_usd":null}`})
		out, _ := NewLauncher().Status(context.Background(), in)
		if out.Result != core.RunResultSucceeded || out.Status == nil {
			t.Fatalf("field %q: out = %+v", field, out)
		}
		if got := out.Status.GateResolved; (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("field %q: GateResolved = %v, want %v", field, got, want)
		}
	}
	for _, bad := range []string{`"yes"`, `1`} {
		in, _ := contractInput(t, fakeClaudeFixture{Stdout: `{"contract_version":1,"run_id":"r","state":"running","summary":"","gate_resolved":` + bad + `,"requested_action":null,"artifacts":[],"cost_usd":null}`})
		out, _ := NewLauncher().Status(context.Background(), in)
		if out.Result != core.RunResultMalformed || out.Status != nil {
			t.Errorf("gate_resolved %s: out = %+v, want malformed", bad, out)
		}
	}
}

// requested_action.gate_opened_at は任意の文字列。無ければ空、文字列はそのまま写す。文字列でない値は malformed。
func TestContractCommand_GateOpenedAtIsRead(t *testing.T) {
	cases := map[string]string{
		``: "",
		`,"gate_opened_at":"2026-12-15T01:02:03.456Z"`: "2026-12-15T01:02:03.456Z",
	}
	for field, want := range cases {
		in, _ := contractInput(t, fakeClaudeFixture{Stdout: `{"contract_version":1,"run_id":"r","state":"waiting","summary":"","requested_action":{"kind":"approve","decider":"human","text":"t","resolvable_by":"terminal"` + field + `},"artifacts":[],"cost_usd":null}`})
		out, _ := NewLauncher().Status(context.Background(), in)
		if out.Result != core.RunResultSucceeded || out.Status == nil || out.Status.RequestedAction == nil || out.Status.RequestedAction.GateOpenedAt != want {
			t.Errorf("field %q: out = %+v, want GateOpenedAt %q", field, out, want)
		}
	}
	in, _ := contractInput(t, fakeClaudeFixture{Stdout: `{"contract_version":1,"run_id":"r","state":"waiting","summary":"","requested_action":{"kind":"approve","decider":"human","text":"t","gate_opened_at":5},"artifacts":[],"cost_usd":null}`})
	if out, _ := NewLauncher().Status(context.Background(), in); out.Result != core.RunResultMalformed || out.Status != nil {
		t.Errorf("gate_opened_at 5: out = %+v, want malformed without a status", out)
	}
}
