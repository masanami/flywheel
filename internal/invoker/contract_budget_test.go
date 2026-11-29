package invoker

import "testing"

func TestDecodeContractStatusReadsTheBudgetStop(t *testing.T) {
	st, ok := decodeContractStatus([]byte(`{"contract_version":1,"run_id":"r","state":"waiting","summary":"s","artifacts":[],
		"requested_action":{"kind":"answer","decider":"parent","text":"t","options":["raise","abort"],
		"budget":{"step":"commit","spent_usd":2.56,"limit_usd":2,"suggested_usd":6,"run_spent_usd":12,"run_limit_usd":40,"step_capped":true}}}`))
	if !ok || st.RequestedAction == nil || st.RequestedAction.Budget == nil {
		t.Fatalf("status = %+v ok = %v", st, ok)
	}
	if b := *st.RequestedAction.Budget; b.Step != "commit" || b.SpentUSD != 2.56 || b.LimitUSD != 2 || b.SuggestedUSD != 6 ||
		b.RunSpentUSD != 12 || b.RunLimitUSD != 40 || !b.StepCapped {
		t.Fatalf("budget = %+v", b)
	}
}
