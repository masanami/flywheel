package core

// plan_run_limit_test.go の続き。実際に渡した枠の額・同じサイクルの次のラウンド・契約の再開・上げる依頼を確かめる。

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

func insertFrameReplacement(t *testing.T, s *Store, cid int64) {
	t.Helper()
	tid, _ := parseTaskID(taskRows(t, s, cid)[0].ID)
	execForTest(t, s, `INSERT INTO approval (challenge_id, kind, decision, target_version, actor, channel, verification, decided_at, task_id, limit_only)
		VALUES (?, 'budget', 'approved', 1, 'alice', 'cli', 'tty_confirm', '2026-09-26T00:00:00.000Z', ?, 0)`, cid, tid)
}

// 古いタスク（計画にも記録にも額が無い）は、その時点の大きさごとの枠で始まり、子へ渡る額もその枠から決まる。
func TestRunDelegation_OldTaskPassesTheCurrentSizeBudget(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", nil)))
	cid, _ := parseChallengeID(id)
	execForTest(t, f.s, `UPDATE task SET budget_impl_micros = NULL, budget_review_micros = NULL WHERE challenge_id = ?`, cid)
	pinSizeImpl(t, f.s, 60)
	pinRunLimit(t, f.s, 80)
	if res, err := f.run(t, nil); err != nil || len(res.Items) != 1 {
		t.Fatalf("res = %+v err = %v, want it to start with frame 60", res, err)
	}
	if got := f.deleg.launched()[0].MaxBudgetUSD; got != 60 {
		t.Errorf("MaxBudgetUSD = %v, want the current size budget 60 (not the cycle's start value)", got)
	}
}

// 置き直したタスクは、上限 110 でも 80 でも始まり、子へ渡る額は置き直した 120 USD の枠から決まる。
// 例外は計画の版に付くので、別の計画の版（再計画後の別のタスク）には引き継がれない。
func TestRunDelegation_ReplacedFramePassesTheReplacedAmountAndExpiresWithThePlan(t *testing.T) {
	t.Parallel()
	for _, limit := range []float64{110, 80} {
		f := newDelegateFixture(t)
		id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", nil)))
		cid, _ := parseChallengeID(id)
		execForTest(t, f.s, `UPDATE task SET budget_impl_micros = 120000000 WHERE challenge_id = ?`, cid)
		insertFrameReplacement(t, f.s, cid)
		pinRunLimit(t, f.s, limit)
		if res, err := f.run(t, nil); err != nil || len(res.Items) != 1 {
			t.Fatalf("limit %v: res = %+v err = %v, want the replaced task to start", limit, res, err)
		}
		if got := f.deleg.launched()[0].MaxBudgetUSD; got != 120 {
			t.Errorf("limit %v: MaxBudgetUSD = %v, want 120", limit, got)
		}
	}
	// 再計画: 計画の版 2 のタスク（置き直しの記録は版 1 のタスクを指す）には引き継がれず、記録した額 100 で比べる。
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", nil)))
	cid, _ := parseChallengeID(id)
	insertFrameReplacement(t, f.s, cid)
	execForTest(t, f.s, `UPDATE task SET status = 'cancelled' WHERE challenge_id = ?`, cid)
	execForTest(t, f.s, `INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (?, 2, 'p2', '2026-09-27T00:00:00.000Z', ?)`, cid, planWithTasks(taskWithImpl("t1", nil)))
	execForTest(t, f.s, `UPDATE approval SET plan_version = 2 WHERE challenge_id = ? AND kind = 'plan'`, cid)
	seedPlanTasks(t, f.s, cid, 2)
	execForTest(t, f.s, `UPDATE task SET budget_impl_micros = 100000000 WHERE challenge_id = ? AND plan_version = 2`, cid)
	pinRunLimit(t, f.s, 80)
	res, err := f.run(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	ns := notStartedOf(res, id)
	if len(res.Items) != 0 || len(ns) != 1 || !strings.Contains(ns[0].Detail, "実装の枠 100 USD") {
		t.Fatalf("after replanning: res = %+v, want the new version's task not started with frame 100", res)
	}
}

// 契約の実行（form: cli）に渡す上限額は、置き直した 120 USD の枠とレビューの枠 20 USD の合計。
func TestRunDelegation_ReplacedFrameIsPassedToTheContractRun(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	cid, _ := parseChallengeID(f.cid)
	execForTest(t, f.s, `UPDATE task SET budget_impl_micros = 120000000, budget_review_micros = 20000000 WHERE challenge_id = ?`, cid)
	insertFrameReplacement(t, f.s, cid)
	pinRunLimit(t, f.s, 80)
	in := f.input(f.cycle(t, 300), nil)
	in.Contract = f.client
	if res, err := f.s.RunDelegation(context.Background(), in); err != nil || len(res.Items) != 1 {
		t.Fatalf("res = %+v err = %v, want the replaced task to start", res, err)
	}
	if got := f.count(t, `SELECT max_budget_usd FROM contract_run`); got != 140_000_000 {
		t.Errorf("contract_run.max_budget_usd = %d, want 140000000", got)
	}
}

// 上限を戻すと、同じサイクルの次のラウンドで始まる（サイクルの記録は 1 件のまま）。
func TestRunDelegation_RestoredLimitStartsInTheSameCycle(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(100))))
	cycleID := f.cycle(t, 300)
	pinRunLimit(t, f.s, 80)
	res, err := f.s.RunDelegation(context.Background(), f.input(cycleID, nil))
	if err != nil || len(res.Items) != 0 || len(notStartedOf(res, id)) != 1 {
		t.Fatalf("round 1: res = %+v err = %v, want not started", res, err)
	}
	pinRunLimit(t, f.s, 100)
	res, err = f.s.RunDelegation(context.Background(), f.input(cycleID, nil))
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("round 2: res = %+v err = %v, want it to start in the same cycle", res, err)
	}
	var n int
	readForTest(t, f.s, func(tx *sql.Tx) error { return tx.QueryRow(`SELECT COUNT(*) FROM cycle`).Scan(&n) })
	if n != 1 {
		t.Errorf("cycles = %d, want 1", n)
	}
}

// 候補を集めた後に上限が下がったとき、複数タスクの計画の同じ理由は 1 件にまとまる。
func TestExecutePlan_SameLimitReasonOfAPlanIsReportedOnce(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, contractConnectorsJSON)
	f.client.uniqueRunIDs = true
	id := f.newInProgress(t, "two", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(100)), taskWithImpl("t2", ptrUSD(50))))
	cid, _ := parseChallengeID(id)
	in := f.input(f.cycle(t, 300), nil)
	in.Contract = f.client
	plan, err := f.s.planDelegation(context.Background(), in, []int64{cid})
	if err != nil || len(plan.candidates) != 2 {
		t.Fatalf("plan = %+v err = %v, want 2 candidates", plan, err)
	}
	pinRunLimit(t, f.s, 80)
	res, err := f.s.executePlan(context.Background(), in, nil, plan)
	if err != nil {
		t.Fatal(err)
	}
	if ns := notStartedOf(res, id); len(res.Items) != 0 || len(ns) != 1 {
		t.Fatalf("result = %+v, want exactly one reason and no start", res)
	}
}

// 課題を指定した実行で、複数タスクの計画の全部が上限を超えたときも、枠の額・上限・直し方が誤りの文に出る。
func TestRunDelegation_ExplicitRunOfAMultiTaskPlanNamesTheRunLimit(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, contractConnectorsJSON)
	id := f.newInProgress(t, "two", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(100)), taskWithImpl("t2", ptrUSD(50))))
	pinRunLimit(t, f.s, 80)
	in := f.input(f.cycle(t, 300), &id)
	in.Contract = f.client
	_, err := f.s.RunDelegation(context.Background(), in)
	if err == nil || !strings.Contains(err.Error(), "実装の枠 100 USD") || !strings.Contains(err.Error(), "上限を 100 USD 以上に戻すか、計画を作り直してください") {
		t.Fatalf("err = %v, want the frame, the limit and the remedy", err)
	}
}

// 契約の実行が回答を待つ間に上限を枠より下げてから回答しても、再開のコマンドが呼ばれる。
func TestPollContractRuns_AnswerResumesUnderALoweredRunLimit(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{waitingOut(&ContractRequestedAction{Kind: "approve", Decider: "human", Text: "承認して"}, nil)}
	f.poll(t)
	pinRunLimit(t, f.s, 1) // 枠（50 USD 前後）より下げる
	f.answerLatestHold(t, f.cid, "ANSWER-MARKER")
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	f.poll(t)
	if len(f.client.resumes) != 1 {
		t.Fatalf("resumes = %v, want the resume to be called under the lowered limit", f.client.resumes)
	}
}

// 上げる依頼（統合先の反映）の実行記録の上限額は、直前に変えた 1 回の実行の上限になる。
func TestStartIntegrationReflect_BudgetFollowsTheRunLimitChangedJustBefore(t *testing.T) {
	t.Parallel()
	f, _ := newUpFixture(t, upConnectorsJSON())
	pinRunLimit(t, f.s, 33)
	f.runDelegationStage(t, nil)
	if len(f.reflectStarts()) != 1 {
		t.Fatalf("starts = %v, want one reflect", f.client.starts)
	}
	var got int64
	readForTest(t, f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT max_budget_usd FROM run WHERE reflect = 1 ORDER BY id DESC LIMIT 1`).Scan(&got)
	})
	if got != usdToMicros(33) {
		t.Fatalf("reflect run max_budget_usd = %d, want %d", got, usdToMicros(33))
	}
}
