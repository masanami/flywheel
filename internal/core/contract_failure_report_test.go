package core

import (
	"reflect"
	"testing"
)

// 失敗で終わった契約の実行の出力の failure（失敗の識別・直す AI の要約・落ちた検査の出力の末尾）は、ContractRunReport へ届く。
// 欄が無い出力（古い実行）は Failure が nil のままで、いまと同じに読める。
func TestPollContractRuns_FailedRunCarriesTheFailureDetailToTheReport(t *testing.T) {
	t.Parallel()
	want := &ContractFailure{Reason: "sync_conflict", StepSummary: "どちらの版を採るか、仕様の選択が必要", OutputTail: "FAIL TestX\n"}
	for name, c := range map[string]struct {
		failure *ContractFailure
		want    *ContractFailure
	}{
		"with the field":    {want, want},
		"without the field": {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newContractFixture(t)
			if _, err := f.start(t); err != nil {
				t.Fatal(err)
			}
			f.client.queue = []ContractLaunchOutput{contractOut(ContractStateFailed, nil, func(s *ContractStatus) { s.Failure = c.failure })}
			reps := f.poll(t)
			if len(reps) != 1 || reps[0].State != ContractStateFailed {
				t.Fatalf("report = %+v", reps)
			}
			if !reflect.DeepEqual(reps[0].Failure, c.want) {
				t.Fatalf("Failure = %+v, want %+v", reps[0].Failure, c.want)
			}
		})
	}
}
