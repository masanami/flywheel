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

// 同じ件数の予想へ変更しても、読んだ版と書く版の間で結果を取り違えない。
func TestApplyJ5_ExpectedChangesAfterRouteReadDoesNotMapOldProof(t *testing.T) {
	ctx := context.Background()
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.setExpected(t, "C-1", 2)
	v, ok := validateJ5Output(j5OutWithActual("met", actualItems(2)).StructuredOutput)
	if !ok {
		t.Fatal("invalid output")
	}
	version := f.detail(t, "C-1").Version
	rt, err := f.s.j5Operation(ctx, "C-1", v)
	if err != nil {
		t.Fatal(err)
	}
	newCriteria := "変更された完了条件"
	newExpected := `[{"kind":"behavior","scene":"新しい場面1","before":"旧","after":"新"},{"kind":"behavior","scene":"新しい場面2","before":"旧","after":"新"}]`
	if _, err := f.s.EditChallenge(ctx, ChannelCLI, "C-1", EditInput{DoneCriteria: &newCriteria, Expected: &newExpected}); err != nil {
		t.Fatal(err)
	}
	mapped, _, err := f.s.applyJ5Route(ctx, "R-1", "C-1", version, v, nil, rt, nil)
	if err != nil || mapped {
		t.Fatalf("old proof was mapped: mapped=%v, err=%v", mapped, err)
	}
	if detail := f.detail(t, "C-1"); detail.Status != StatusVerifying || len(detail.Actual) != 0 || detail.DoneCriteria != newCriteria {
		t.Fatalf("old proof changed current challenge: %+v", detail)
	}
}

func TestJ5Task_SupervisorRetryAllowsOnlyOneFormatFailure(t *testing.T) {
	f := newTaskVerifyFixture(t)
	f.agent.FailureLimit = 2
	f.j5.j5.result = j5Out("not_met", nil, nil)
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 2 || f.status(t, f.cid) != StatusAwaitingHuman {
		t.Fatalf("initial stop: runs=%d status=%s", len(f.j5.j5Inputs), f.status(t, f.cid))
	}
	res := superviseHand(t, f.s, f.agent, f.cycle(t, 300), "retry")
	if res.SuperviseHands[HandRetry] != 1 || f.status(t, f.cid) != StatusInProgress {
		t.Fatalf("retry did not reopen task: %+v", res)
	}
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 3 || f.status(t, f.cid) != StatusAwaitingHuman {
		t.Fatalf("retry must permit only one further judgment: runs=%d status=%s", len(f.j5.j5Inputs), f.status(t, f.cid))
	}
}

// 通常経路にも開始時の版を渡す。後発の検証は新しい版の入力で進められる。
func TestVerifyAutoJ5_EditDuringJudgmentRequiresFreshVerification(t *testing.T) {
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.setExpected(t, "C-1", 1)
	f.j5.result = j5OutWithActual("met", actualItems(1))
	inner := f.j5.onInvoke
	f.j5.onInvoke = func(in JudgmentLaunchInput) {
		inner(in)
		if len(f.j5Inputs) == 1 {
			newCriteria := "変更された条件"
			if _, err := f.s.EditChallenge(context.Background(), ChannelCLI, "C-1", EditInput{DoneCriteria: &newCriteria}); err != nil {
				t.Fatal(err)
			}
		}
	}
	res, err := f.verify(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Status != nil || f.detail(t, "C-1").Status != StatusVerifying {
		t.Fatalf("old judgment determined the state: %+v", res.Items)
	}
	if detail := f.detail(t, "C-1"); len(detail.Actual) != 0 {
		t.Fatalf("old actual was recorded: %+v", detail.Actual)
	}
	if got := f.queryString(t, verifiedHeadQuery); got != "NULL" {
		t.Fatalf("old head was marked verified: %s", got)
	}
	if _, err := f.verify(t, nil); err != nil {
		t.Fatal(err)
	}
	if detail := f.detail(t, "C-1"); detail.Status != StatusAwaitingCompletionApproval || len(detail.Actual) != 1 {
		t.Fatalf("fresh judgment was not mapped: %+v", detail)
	}
}

// 統合先の課題単位の確かめ（not_met）にも、古い結果で反映操作を閉じない保証が必要。
func TestChallengeCheck_EditDuringJudgmentDoesNotCloseRelease(t *testing.T) {
	f := newChkFixture(t)
	f.j5.j5.result = j5Out("not_met", "OLD-CRITERIA", nil)
	inner := f.j5.j5.onInvoke
	f.j5.j5.onInvoke = func(in JudgmentLaunchInput) {
		inner(in)
		newCriteria := "新しい達成条件"
		if _, err := f.s.EditChallenge(context.Background(), ChannelCLI, f.id, EditInput{DoneCriteria: &newCriteria}); err != nil {
			t.Fatal(err)
		}
	}
	res := f.verify(t)
	if len(res.Items) != 1 || res.Items[0].Status != nil || f.statusOf(t, f.id) != StatusVerifying {
		t.Fatalf("old verdict determined the state: %+v", res.Items)
	}
	if rels := f.releases(t); len(rels) != 1 || rels[0].state != "pending" {
		t.Fatalf("stale judgment closed release: %+v", rels)
	}
	if holds := f.count(t, "SELECT COUNT(*) FROM hold"); holds != 0 {
		t.Fatalf("stale judgment created %d hold(s)", holds)
	}
}

func TestJ5Task_SupervisorRetryDoesNotCountAgainstSiblingTask(t *testing.T) {
	for _, specified := range []bool{false, true} {
		name := "all challenges"
		if specified {
			name = "specified challenge"
		}
		t.Run(name, func(t *testing.T) {
			f := newTaskVerifyFixture(t)
			f.agent.FailureLimit = 2
			f.j5.j5.result = j5Out("not_met", nil, nil)
			if _, err := f.verifyTasks(t, nil); err != nil {
				t.Fatal(err)
			}
			res := superviseHand(t, f.s, f.agent, f.cycle(t, 300), "retry")
			if res.SuperviseHands[HandRetry] != 1 {
				t.Fatalf("retry did not execute: %+v", res)
			}
			f.addSecondVerifyingTask(t, "")
			var id *string
			if specified {
				id = &f.cid
			}
			if _, err := f.verifyTasks(t, id); err != nil {
				t.Fatal(err)
			}
			if count := f.count(t, "SELECT COUNT(*) FROM run WHERE judgment = 'J5' AND task_id = (SELECT id FROM task WHERE key = 'second')"); count != 2 {
				t.Fatalf("sibling task runs=%d, want 2", count)
			}
			if len(f.j5.j5Inputs) != 5 || f.count(t, "SELECT COUNT(*) FROM hold WHERE answer IS NULL") != 2 {
				t.Fatalf("task limits were mixed: runs=%d, open holds=%d", len(f.j5.j5Inputs), f.count(t, "SELECT COUNT(*) FROM hold WHERE answer IS NULL"))
			}
		})
	}
}

func TestJ5Task_OwnerAnswerResetsFormatFailureLimit(t *testing.T) {
	f := newTaskVerifyFixture(t)
	f.agent.FailureLimit = 2
	f.j5.j5.result = j5Out("not_met", nil, nil)
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	if res := superviseHand(t, f.s, f.agent, f.cycle(t, 300), "retry"); res.SuperviseHands[HandRetry] != 1 {
		t.Fatalf("retry did not execute: %+v", res)
	}
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	// 人の回答の後は、監督 retry の残り1回の数えを持ち越さない。
	f.answerHold(t, "検証をもう一度")
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.j5.j5Inputs) != 5 || f.status(t, f.cid) != StatusAwaitingHuman {
		t.Fatalf("owner's answer did not reset limit: runs=%d status=%s", len(f.j5.j5Inputs), f.status(t, f.cid))
	}
}

// run の結果が記録された直後、保留の作成前にサイクルが中断しても、retry の追加1回を超えない。
func TestJ5Task_SupervisorRetryStopsBeforeLaunchAfterInterruptedMapping(t *testing.T) {
	f := newTaskVerifyFixture(t)
	f.agent.FailureLimit = 2
	f.j5.j5.result = j5Out("not_met", nil, nil)
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	if res := superviseHand(t, f.s, f.agent, f.cycle(t, 300), "retry"); res.SuperviseHands[HandRetry] != 1 {
		t.Fatalf("retry did not execute: %+v", res)
	}
	// 入力を返した run の記録までは正常に終えたが、結果を課題に写す前にサイクル中断。
	f.j5.j5.result = JudgmentLaunchOutput{Result: RunResultInvalidOutput, ErrorSummary: "missing evidence", ReportedTotalCostUSD: float64Ptr(0.5)}
	tid := f.count(t, "SELECT id FROM task")
	run, err := f.s.RunJudgment(context.Background(), RunJudgmentInput{
		ChallengeID: f.cid, Judgment: JudgmentJ5, TaskID: &tid, MaxBudgetUSD: 1, Invoker: f.j5.j5,
	})
	if err != nil || run.Result != RunResultInvalidOutput {
		t.Fatalf("failed run not recorded: %+v, %v", run, err)
	}
	res, err := f.verifyTasks(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedFailureLimit ||
		len(f.j5.j5Inputs) != 3 || f.status(t, f.cid) != StatusAwaitingHuman {
		t.Fatalf("run launched beyond limit after interruption: runs=%d, status=%s, result=%+v", len(f.j5.j5Inputs), f.status(t, f.cid), res)
	}
}
