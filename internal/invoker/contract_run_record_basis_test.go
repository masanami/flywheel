package invoker

import (
	"context"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// requested_action.run_record_basis は任意の真偽。無い・null・false は偽、true は真。真偽でない値は型が合わないので malformed（契約の状態を更新しない）。
func TestContractCommand_RunRecordBasisIsRead(t *testing.T) {
	cases := map[string]bool{
		``:                          false,
		`,"run_record_basis":null`:  false,
		`,"run_record_basis":false`: false,
		`,"run_record_basis":true`:  true,
	}
	for field, want := range cases {
		in, _ := contractInput(t, fakeClaudeFixture{Stdout: `{"contract_version":1,"run_id":"r","state":"waiting","summary":"","requested_action":{"kind":"answer","decider":"parent","text":"t"` + field + `},"artifacts":[],"cost_usd":null}`})
		out, _ := NewLauncher().Status(context.Background(), in)
		if out.Result != core.RunResultSucceeded || out.Status == nil || out.Status.RequestedAction == nil {
			t.Fatalf("field %q: out = %+v", field, out)
		}
		if got := out.Status.RequestedAction.RunRecordBasis; got != want {
			t.Errorf("field %q: RunRecordBasis = %v, want %v", field, got, want)
		}
	}
	for _, bad := range []string{`"yes"`, `1`, `{}`} {
		in, _ := contractInput(t, fakeClaudeFixture{Stdout: `{"contract_version":1,"run_id":"r","state":"waiting","summary":"","requested_action":{"kind":"answer","decider":"parent","text":"t","run_record_basis":` + bad + `},"artifacts":[],"cost_usd":null}`})
		out, _ := NewLauncher().Status(context.Background(), in)
		if out.Result != core.RunResultMalformed || out.Status != nil {
			t.Errorf("run_record_basis %s: out = %+v, want malformed without a status", bad, out)
		}
	}
}
