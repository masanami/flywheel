package flow

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

func TestContractBudgetGateCarriesTheStop(t *testing.T) {
	t.Parallel()
	a := gateAction("run-1", waitingView{Unit: "main", Gate: workflow.BudgetGate, Type: workflow.GateInput, Decider: workflow.DeciderAny,
		RequestedAction: "step commit reached its limit", Inputs: []string{"raise", "abort"},
		Budget: &runstate.BudgetStop{Step: "commit", SpentUSD: 2.56, LimitUSD: 2, SuggestedUSD: 6, RunSpentUSD: 12, RunLimitUSD: 40, StepCapped: true, SessionID: "sid"}})
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"kind":"answer"`, `"decider":"parent"`, `"options":["raise","abort"]`,
		`"budget":{"step":"commit","spent_usd":2.56,"limit_usd":2,"suggested_usd":6,"run_spent_usd":12,"run_limit_usd":40,"step_capped":true}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("requested_action lacks %s: %s", want, b)
		}
	}
}

func TestOnlySpecDraftAndReflectFailOnBudget(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{"spec-draft": true, "spec-draft-codex": true, "merge-to-default": true, "ticket": false, "ticket-light": false, "my-flow": false} {
		if got := failsOnBudget(name); got != want {
			t.Errorf("failsOnBudget(%q) = %v, want %v", name, got, want)
		}
	}
}
