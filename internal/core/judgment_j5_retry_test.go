package core

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestJ5ExpectedSchema_OnlyMetRequiresMatchingActual(t *testing.T) {
	schema, err := jsonschema.UnmarshalJSON(bytes.NewReader(j5OutputSchemaForExpected(2)))
	if err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	const schemaURL = "https://flywheel.invalid/j5.json"
	if err := compiler.AddResource(schemaURL, schema); err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile(schemaURL)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		out JudgmentLaunchOutput
		ok  bool
	}{
		{j5Out("met", nil, nil), false},
		{j5OutWithActual("met", nil), false},
		{j5OutWithActual("met", actualItems(1)), false},
		{j5OutWithActual("met", actualItems(2)), true},
		{j5OutWithActual("met", actualItems(3)), false},
		{j5Out("uncertain", nil, "Q"), true},
		{j5Out("uncertain", nil, nil), false},
		{j5Out("not_met", "FB", nil), true},
		{j5Out("not_met", nil, nil), false},
		{j5OutDeferred("met", nil, nil, [2]string{condAfterRelease, "after_human_action"}), true},
	}
	for _, tc := range tests {
		var v any
		if err := json.Unmarshal(tc.out.StructuredOutput, &v); err != nil {
			t.Fatal(err)
		}
		if err := compiled.Validate(v); (err == nil) != tc.ok {
			t.Errorf("%s: validate = %v, want ok=%v", tc.out.StructuredOutput, err, tc.ok)
		}
	}
}

func TestVerifyAutoJ5_CorrectMissingActualAndRetainBudget(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.setExpected(t, "C-1", 2)
	f.setPRHead("head-before-correction")
	f.j5.onInvoke = func(in JudgmentLaunchInput) {
		f.j5Inputs = append(f.j5Inputs, in)
		f.setPRHead("head-after-correction")
		if len(f.j5Inputs) == 2 {
			if !strings.Contains(f.stdin(t), "met の actual は 2 件必要だが 0 件だった") {
				t.Error("second call lacks exact missing-count diagnosis")
			}
			f.j5.result = j5OutWithActual("met", actualItems(2))
		}
	}
	_, err := f.verify(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	detail := f.detail(t, "C-1")
	if detail.Status != StatusAwaitingCompletionApproval || len(detail.Actual) != 2 {
		t.Fatalf("detail status=%s actual=%+v", detail.Status, detail.Actual)
	}
	runs := f.j5Runs(t)
	if len(runs) != 2 || runs[0].Result != RunResultInvalidOutput || runs[1].Result != RunResultSucceeded {
		t.Fatalf("runs = %+v", runs)
	}
	if len(f.j5Inputs) != 2 || f.j5Inputs[1].MaxBudgetUSD != f.j5Inputs[0].MaxBudgetUSD-0.5 ||
		f.j5Inputs[1].WorkDir != f.j5Inputs[0].WorkDir {
		t.Fatalf("correction did not reuse the same workdir and remaining budget")
	}
	if got := f.queryString(t, verifiedHeadQuery); got != "head-before-correction" {
		t.Fatalf("verified a different commit: %s", got)
	}
	if got := f.holdCount(t); got != "0" {
		t.Fatalf("hold count = %s", got)
	}
}

func TestVerifyAutoJ5_CorrectionCanReturnUncertain(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.setExpected(t, "C-1", 1)
	f.j5.onInvoke = func(in JudgmentLaunchInput) {
		f.j5Inputs = append(f.j5Inputs, in)
		if len(f.j5Inputs) == 2 {
			f.j5.result = j5Out("uncertain", nil, "確認できない実物はどうするか")
		}
	}
	if _, err := f.verify(t, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.detail(t, "C-1"); got.Status != StatusAwaitingHuman || len(got.Actual) != 0 {
		t.Fatalf("detail = %+v", got)
	}
	if q := f.queryString(t, "SELECT question FROM hold WHERE challenge_id = 1"); !strings.Contains(q, "確認できない実物はどうするか") {
		t.Fatalf("question = %q", q)
	}
}

func TestVerifyAutoJ5_CorrectionDoesNotExceedBudget(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.setExpected(t, "C-1", 1)
	f.agent.JudgmentBudgetUSD.J5 = 0.5
	if _, err := f.verify(t, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.j5Runs(t); len(got) != 1 {
		t.Fatalf("ran %d times despite exhausted budget", len(got))
	}
	if got := f.detail(t, "C-1"); got.Status != StatusAwaitingHuman || len(got.Actual) != 0 {
		t.Fatalf("detail = %+v", got)
	}
}

func TestVerifyAutoJ5_ProviderInvalidOutputIsCorrected(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.setExpected(t, "C-1", 2)
	f.j5.result = JudgmentLaunchOutput{Result: RunResultInvalidOutput, ErrorSummary: "actual must have 2 items", EstimatedCostUSD: float64Ptr(0.5)}
	f.j5.onInvoke = func(in JudgmentLaunchInput) {
		f.j5Inputs = append(f.j5Inputs, in)
		if len(f.j5Inputs) == 2 {
			if !strings.Contains(f.stdin(t), "actual must have 2 items") {
				t.Error("provider diagnosis was not relayed")
			}
			f.j5.result = j5OutWithActual("met", actualItems(2))
		}
	}
	if _, err := f.verify(t, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.detail(t, "C-1"); got.Status != StatusAwaitingCompletionApproval || len(got.Actual) != 2 {
		t.Fatalf("detail = %+v", got)
	}
}

func TestVerifyAutoJ5_ProviderInvalidOutputStopsAtFailureLimit(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.setExpected(t, "C-1", 2)
	f.j5.result = JudgmentLaunchOutput{Result: RunResultInvalidOutput, ErrorSummary: "actual must have 2 items", EstimatedCostUSD: float64Ptr(0.5)}
	cycle := f.cycle(t, 300)
	in := f.input(cycle, nil)
	if _, err := f.s.VerifyAutoJ5(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.VerifyAutoJ5(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if len(f.j5Runs(t)) != 2 {
		t.Fatalf("failure limit did not stop repeated malformed output")
	}
	if got := f.detail(t, "C-1"); got.Status != StatusAwaitingHuman || len(got.Actual) != 0 {
		t.Fatalf("detail = %+v", got)
	}
	if q := f.queryString(t, "SELECT question FROM hold WHERE challenge_id = 1"); !strings.Contains(q, "actual must have 2 items") {
		t.Fatalf("question = %q", q)
	}
}

func TestJ5Task_FormatRetryDoesNotRequireChallengeActual(t *testing.T) {
	f := newTaskVerifyFixture(t)
	f.j5.setExpected(t, f.cid, 2)
	f.j5.j5.result = j5Out("not_met", nil, nil)
	f.j5.j5.onInvoke = func(in JudgmentLaunchInput) {
		f.j5.j5Inputs = append(f.j5.j5Inputs, in)
		if len(f.j5.j5Inputs) == 2 {
			f.j5.j5.result = j5Out("met", nil, nil)
		}
	}
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 2 || f.verifiedRefs(t)[0] != "c0ffee1" || f.status(t, f.cid) != StatusInProgress {
		t.Fatalf("task not repaired: runs=%d refs=%v status=%s", len(f.j5.j5Inputs), f.verifiedRefs(t), f.status(t, f.cid))
	}
	if strings.Contains(f.j5.stdin(t), "## 予想の例") {
		t.Error("task verification received challenge-wide examples")
	}
}

func TestJ5Task_RepeatedInvalidOutputHoldsOnlyTheTask(t *testing.T) {
	f := newTaskVerifyFixture(t)
	f.j5.j5.result = j5Out("not_met", nil, nil)
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 2 || f.verifiedRefs(t)[0] != "<null>" || f.status(t, f.cid) != StatusAwaitingHuman {
		t.Fatalf("task did not stop at format limit: runs=%d refs=%v status=%s", len(f.j5.j5Inputs), f.verifiedRefs(t), f.status(t, f.cid))
	}
	if task := f.count(t, "SELECT id FROM task"); f.count(t, "SELECT task_id FROM hold") != task {
		t.Fatal("format hold has no task scope")
	}
	if qs := f.holdQuestions(t); len(qs) != 1 || !strings.Contains(qs[0], "feedback が欠けている") {
		t.Fatalf("hold lacks format diagnosis: %+v", qs)
	}
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 2 {
		t.Fatal("held task was automatically retried")
	}
}

func TestVerifyAutoJ5_ActualMismatchDoesNotRetryHumanAction(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.setExpected(t, "C-1", 2)
	f.j5.result = j5OutDeferred("met", nil, nil, [2]string{"人の操作が必要な条件", "after_human_action"})
	if _, err := f.verify(t, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.j5Runs(t)) != 1 || f.detail(t, "C-1").Status != StatusAwaitingHuman {
		t.Fatal("a human action was incorrectly treated as a format-only defect")
	}
	if q := f.queryString(t, "SELECT question FROM hold WHERE challenge_id = 1"); !strings.Contains(q, "人の操作が必要な条件") {
		t.Fatalf("question = %q", q)
	}
}
