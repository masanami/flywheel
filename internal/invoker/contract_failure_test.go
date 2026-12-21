package invoker

import "testing"

// 失敗で終わった実行の契約の出力の failure（internal/flow の contract_failure.go が出す形）は core.ContractStatus.Failure へ読む。
// 欄が無い出力・形が合わない欄は無いものとして読み、出力の全体は読める（malformed にしない）。
func TestDecodeContractStatusReadsTheFailureOfAFailedRun(t *testing.T) {
	head := `{"contract_version":1,"run_id":"r","state":"failed","summary":"s","artifacts":[]`
	for name, c := range map[string]struct {
		body                        string
		reason, stepSummary, ottail string
		wantNil                     bool
	}{
		"all fields":       {`,"failure":{"reason":"sync_conflict","step_summary":"どちらを採るか\n\"仕様\" で決める","output_tail":"FAIL TestX"}}`, "sync_conflict", "どちらを採るか\n\"仕様\" で決める", "FAIL TestX", false},
		"reason only":      {`,"failure":{"reason":"linux_ci_red"}}`, "linux_ci_red", "", "", false},
		"no field":         {`}`, "", "", "", true},
		"null":             {`,"failure":null}`, "", "", "", true},
		"wrong shape":      {`,"failure":"sync_conflict"}`, "", "", "", true},
		"empty reason":     {`,"failure":{"reason":""}}`, "", "", "", true},
		"wrong field type": {`,"failure":{"reason":"x","step_summary":3}}`, "", "", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			st, ok := decodeContractStatus([]byte(head + c.body))
			if !ok || string(st.State) != "failed" {
				t.Fatalf("status = %+v ok = %v, want the output read as failed", st, ok)
			}
			if c.wantNil {
				if st.Failure != nil {
					t.Fatalf("Failure = %+v, want nil", st.Failure)
				}
				return
			}
			if st.Failure == nil || st.Failure.Reason != c.reason || st.Failure.StepSummary != c.stepSummary || st.Failure.OutputTail != c.ottail {
				t.Fatalf("Failure = %+v", st.Failure)
			}
		})
	}
}
