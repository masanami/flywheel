package core

// このファイルは、両側の合計で見る費用の上限・止まりの印・両側で共有する同時に走らせる数を、実ストアで確かめる
// （docs/features/core-redesign.md 受入基準「費用・利用上限・同時に走らせる数」）。

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"
)

// sideCycle は上限 10 USD の側の周を始める。
func sideCycle(t *testing.T, s *Store, side CycleSide, trigger string) string {
	t.Helper()
	return sideCycleWith(t, s, side, trigger, 10)
}

func sideCycleWith(t *testing.T, s *Store, side CycleSide, trigger string, budget float64) string {
	t.Helper()
	c, err := s.BeginCycle(context.Background(), BeginCycleInput{Trigger: trigger, BudgetUSD: budget, Exclusive: true, Side: side})
	if err != nil {
		t.Fatalf("BeginCycle(%s): %v", side, err)
	}
	return c.ID
}

// callJudgment は周 cycleID で評価額 estimate の判断点を呼ぶ（使った額は cost）。起動しなかったら理由を返し、invoked は偽。
func callJudgment(t *testing.T, s *Store, cycleID string, estimate, cost float64, rateLimited bool) (reason NotStartedReason, invoked bool) {
	t.Helper()
	inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{
		Result: RunResultSucceeded, StructuredOutput: []byte(`{}`), ReportedTotalCostUSD: float64Ptr(cost), RateLimited: rateLimited,
	}}
	inv.onInvoke = func(JudgmentLaunchInput) { invoked = true }
	_, ns, err := NewJudgmentCycle(cycleID).RunJudgment(context.Background(), s, RunJudgmentInput{
		ChallengeID: createChallengeForJudgmentTest(t, s), Judgment: JudgmentJ1, MaxBudgetUSD: estimate, Stdin: []byte("x"), Invoker: inv,
	})
	if err != nil {
		t.Fatalf("RunJudgment: %v", err)
	}
	if ns != nil {
		return ns.Reason, invoked
	}
	return "", invoked
}

// reserve は周 cycleID に、終わっていない run（予約額 usd）を残す。
func reserve(t *testing.T, s *Store, cycleID string, usd float64) {
	t.Helper()
	ctx := context.Background()
	cid, _ := parseChallengeID(createChallengeForJudgmentTest(t, s))
	cyid, _ := parseCycleID(cycleID)
	now := s.currentTime()
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := insertRun(ctx, tx, cid, insertRunInput{
			CycleID: &cyid, Kind: runKindJudgment, Judgment: JudgmentJ1, ChallengeVersion: 1, SessionID: "reserved-" + cycleID,
			PID: 1, Host: "other-host", HeartbeatAt: now, StartedAt: now, MaxBudgetUSD: usdToMicros(usd), BudgetBucket: budgetBucketImpl,
		})
		return err
	}); err != nil {
		t.Fatalf("insertRun: %v", err)
	}
}

func haltReasonOf(t *testing.T, s *Store, cycleID string) string {
	t.Helper()
	cyid, _ := parseCycleID(cycleID)
	var reason, at sql.NullString
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT halt_reason, halted_at FROM cycle WHERE id = ?`, cyid).Scan(&reason, &at)
	}); err != nil {
		t.Fatalf("read halt: %v", err)
	}
	if reason.Valid != at.Valid {
		t.Fatalf("halt_reason = %v, halted_at = %v: want both or neither", reason, at)
	}
	return reason.String
}

// AC-36331ef1・AC-a8599d89・AC-2ff403f9・AC-05f738ca: 開いている両側の使った額と予約額の合計で評価し、等号は起動してよい。
// 起動しなかった側は止まりの印を書く。flywheel run の周も実行の側として合計に入る。
func TestSharedBudget_SumsBothOpenSides(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		trigger   string
		launcher  CycleSide
		estimate  float64
		want      NotStartedReason
		wantHalt  string
		wantStart bool
	}{
		{name: "over", trigger: "manual", launcher: CycleSideExec, estimate: 1.5, want: NotStartedCycleBudget, wantHalt: "budget"},
		{name: "equal", trigger: "manual", launcher: CycleSideExec, estimate: 1, wantStart: true},
		{name: "run command counts for the plan side", trigger: "run", launcher: CycleSidePlan, estimate: 1.5, want: NotStartedCycleBudget, wantHalt: "budget"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			plan := sideCycle(t, s, CycleSidePlan, "manual")
			exec := sideCycle(t, s, CycleSideExec, tc.trigger)
			callJudgment(t, s, plan, 4, 4, false)
			reserve(t, s, plan, 2)
			callJudgment(t, s, exec, 3, 3, false)
			launcher := map[CycleSide]string{CycleSidePlan: plan, CycleSideExec: exec}[tc.launcher]

			reason, invoked := callJudgment(t, s, launcher, tc.estimate, 0, false)

			if reason != tc.want || invoked != tc.wantStart {
				t.Errorf("reason = %q invoked = %v, want %q %v", reason, invoked, tc.want, tc.wantStart)
			}
			if got := haltReasonOf(t, s, launcher); got != tc.wantHalt {
				t.Errorf("halt_reason = %q, want %q", got, tc.wantHalt)
			}
		})
	}
}

// AC-13f313e2: 終わった側の周の使った額と予約額は、もう片方の評価に入れない。
func TestSharedBudget_EndedCycleIsNotCounted(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	plan := sideCycle(t, s, CycleSidePlan, "manual")
	exec := sideCycle(t, s, CycleSideExec, "manual")
	callJudgment(t, s, plan, 4, 4, false)
	reserve(t, s, plan, 2)
	callJudgment(t, s, exec, 3, 3, false)
	if _, err := s.EndCycle(context.Background(), plan, CycleResultCompleted); err != nil {
		t.Fatal(err)
	}

	if reason, invoked := callJudgment(t, s, exec, 7, 0, false); !invoked {
		t.Errorf("the launch was refused (%q): the ended cycle must not be counted", reason)
	}
}

// AC-ca8535df: 合わせると上限を超える 2 つの起動を同時に試みても、記録される実行は上限に収まる分だけ。
func TestSharedBudget_ConcurrentReservationsStayWithinTheLimit(t *testing.T) {
	t.Parallel()
	for range 5 {
		s := newStoreForTest(t)
		cycles := []string{sideCycle(t, s, CycleSidePlan, "manual"), sideCycle(t, s, CycleSideExec, "manual")}
		challenges := []string{createChallengeForJudgmentTest(t, s), createChallengeForJudgmentTest(t, s)}
		errs := make([]error, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range cycles {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = s.RunJudgment(context.Background(), RunJudgmentInput{
					ChallengeID: challenges[i], Judgment: JudgmentJ1, MaxBudgetUSD: 6, Stdin: []byte("x"), CycleID: &cycles[i],
					Invoker: &fakeJudgmentInvoker{result: JudgmentLaunchOutput{
						Result: RunResultSucceeded, StructuredOutput: []byte(`{}`), ReportedTotalCostUSD: float64Ptr(6),
					}},
				})
			}()
		}
		close(start)
		wg.Wait()

		refused := 0
		for _, err := range errs {
			switch {
			case errors.Is(err, ErrBudgetExceeded):
				refused++
			case err != nil:
				t.Fatalf("RunJudgment: %v", err)
			}
		}
		if n := countRows(t, s, `SELECT COUNT(*) FROM run`); n != 1 || refused != 1 {
			t.Fatalf("runs = %d refused = %d, want 1 and 1", n, refused)
		}
	}
}

// AC-9d767984・AC-af305dbe・AC-76ad4c9b: もう片方の側の印があれば、残りに収まる起動もしない（印を書いた周が終わった後も）。
// 印で起動しなかった側は、自分の周に印を書かない。
func TestHaltMarker_StopsTheOtherSide(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		estimate    float64
		rateLimited bool
		want        NotStartedReason
	}{
		{name: "budget", estimate: 11, want: NotStartedCycleBudget},
		{name: "usage limit", estimate: 1, rateLimited: true, want: NotStartedRateLimited},
	} {
		for _, ended := range []bool{false, true} {
			s := newStoreForTest(t)
			plan := sideCycle(t, s, CycleSidePlan, "manual")
			exec := sideCycle(t, s, CycleSideExec, "manual")
			callJudgment(t, s, exec, tc.estimate, 0, tc.rateLimited)
			if ended {
				if _, err := s.EndCycle(context.Background(), exec, CycleResultCompleted); err != nil {
					t.Fatal(err)
				}
			}

			reason, invoked := callJudgment(t, s, plan, 0.1, 0, false)

			if invoked || reason != tc.want {
				t.Errorf("%s ended=%v: reason = %q invoked = %v, want %q", tc.name, ended, reason, invoked, tc.want)
			}
			if got := haltReasonOf(t, s, plan); got != "" {
				t.Errorf("%s: the stopped side wrote its own marker %q", tc.name, got)
			}
		}
	}
}

// AC-dce0664e: 自分の周が始まる前に書かれた印は、起動を止めない。
func TestHaltMarker_WrittenBeforeTheCycleStartedDoesNotStop(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	clock := time.Now()
	s.now = func() time.Time { return clock }
	exec := sideCycle(t, s, CycleSideExec, "manual")
	callJudgment(t, s, exec, 1, 0, true)
	if _, err := s.EndCycle(context.Background(), exec, CycleResultCompleted); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Second)
	plan := sideCycle(t, s, CycleSidePlan, "manual")

	if reason, invoked := callJudgment(t, s, plan, 1, 0, false); !invoked {
		t.Errorf("the launch was refused: %q", reason)
	}
}

// もう片方の側が始まった後にもう一度当たれば、印の時刻が進み、後から始まった側も止まる。
func TestHaltMarker_LaterHitStopsASideStartedAfterTheFirstHit(t *testing.T) {
	t.Parallel()
	for _, rateLimited := range []bool{false, true} {
		s := newStoreForTest(t)
		clock := time.Now()
		s.now = func() time.Time { return clock }
		exec := sideCycle(t, s, CycleSideExec, "manual")
		estimate := 11.0
		if rateLimited {
			estimate = 1
		}
		callJudgment(t, s, exec, estimate, 0, rateLimited)
		clock = clock.Add(time.Second)
		plan := sideCycle(t, s, CycleSidePlan, "manual")
		clock = clock.Add(time.Second)
		// 走り続けていた実行が後から当たる（利用上限は run の終了の記録、費用の上限は起動の評価）。
		cyid, _ := parseCycleID(exec)
		if rateLimited {
			if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
				return s.haltCycleTx(context.Background(), tx, cyid, CycleEndRateLimited)
			}); err != nil {
				t.Fatal(err)
			}
		} else {
			callJudgment(t, s, exec, estimate, 0, false)
		}

		if reason, invoked := callJudgment(t, s, plan, 0.1, 0, false); invoked {
			t.Errorf("rateLimited=%v: the launch was not refused (%q)", rateLimited, reason)
		}
	}
}

// AC-6fa4e214: 利用上限に当たった側は、自分の周に印を書く。費用の上限の印は利用上限の印に置き換わるが、逆は起きない。
func TestHaltMarker_UsageLimitIsRecordedAndOutranksBudget(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	plan := sideCycle(t, s, CycleSidePlan, "manual")
	callJudgment(t, s, plan, 11, 0, false)
	callJudgment(t, s, plan, 1, 0, true)
	if got := haltReasonOf(t, s, plan); got != "rate_limited" {
		t.Fatalf("halt_reason = %q, want rate_limited", got)
	}
	if reason, _ := callJudgment(t, s, plan, 11, 0, false); reason != NotStartedCycleBudget {
		t.Fatalf("reason = %q, want cycle_budget", reason)
	}
	if got := haltReasonOf(t, s, plan); got != "rate_limited" {
		t.Errorf("halt_reason = %q, want rate_limited to remain", got)
	}
}

// AC-0cd98984: 実行の側の費用の上限の印の後、計画の側は判断点を呼ばず、その回りの後に budget で終わる。
func TestRunCycle_OtherSideBudgetHaltEndsTheCycle(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	newSideUnclassified(t, f.s, "b")
	inv := sidesInvoker(t, f, nil)
	in := f.sideInput(CycleSidePlan, inv)
	in.OnBegin = func(string) { callJudgment(t, f.s, sideCycle(t, f.s, CycleSideExec, "manual"), 1000, 0, false) }

	res := f.runCycle(t, in)

	if res.Cycle.EndReason != CycleEndBudget {
		t.Errorf("end reason = %q, want budget", res.Cycle.EndReason)
	}
	if n := f.judgedCount(JudgmentJ1); n != 0 {
		t.Errorf("J1 calls = %d, want 0", n)
	}
}

// AC-76ad4c9b・AC-0126cfea: 計画の側の利用上限の印の後、実行の側は委譲を起動せず、その回りの後に rate_limited で終わる。
func TestRunCycle_OtherSideUsageLimitHaltEndsTheCycle(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	in := f.sideInput(CycleSideExec, sidesInvoker(t, f, nil))
	in.OnBegin = func(string) { callJudgment(t, f.s, sideCycle(t, f.s, CycleSidePlan, "manual"), 1, 0, true) }

	res := f.runCycle(t, in)

	if res.Cycle.EndReason != CycleEndRateLimited {
		t.Errorf("end reason = %q, want rate_limited", res.Cycle.EndReason)
	}
	if len(f.client.starts) != 0 {
		t.Errorf("starts = %v, want none", f.client.starts)
	}
}

// 委譲が利用上限に当たれば実行の側が印を書き、ID を指定した個別の委譲も、もう片方の側の印では理由つきで起動しない。
func TestHaltMarker_Delegation(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "a", "P1", planSpec(nil))
	exec := sideCycleWith(t, f.s, CycleSideExec, "run", 300)
	f.deleg.result = JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}
	if _, err := f.s.RunDelegation(context.Background(), f.input(exec, &id)); err != nil {
		t.Fatalf("RunDelegation: %v", err)
	}
	if got := haltReasonOf(t, f.s, exec); got != "rate_limited" {
		t.Errorf("exec halt_reason = %q, want rate_limited", got)
	}

	g := newDelegateFixture(t)
	other := g.newInProgress(t, "b", "P1", planSpec(nil))
	run := sideCycleWith(t, g.s, CycleSideExec, "run", 300)
	callJudgment(t, g.s, sideCycleWith(t, g.s, CycleSidePlan, "manual", 300), 1, 0, true)
	res, err := g.s.RunDelegation(context.Background(), g.input(run, &other))
	if err != nil {
		t.Fatalf("RunDelegation: %v", err)
	}
	if len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedRateLimited || len(g.delegateRuns(t)) != 0 {
		t.Errorf("result = %+v, delegate runs = %d, want not started (rate_limited)", res, len(g.delegateRuns(t)))
	}
}

// 止まりの印を書けなかった失敗は、費用の上限の拒否（起動しなかった理由）に紛れず、エラーになる。run も記録しない。
func TestHaltMarker_WriteFailureIsReported(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	exec := sideCycle(t, s, CycleSideExec, "manual")
	mexec(t, s, `CREATE TRIGGER fail_halt BEFORE UPDATE OF halt_reason ON cycle BEGIN SELECT RAISE(ABORT, 'no halt marker'); END`)

	_, ns, err := NewJudgmentCycle(exec).RunJudgment(context.Background(), s, RunJudgmentInput{
		ChallengeID: createChallengeForJudgmentTest(t, s), Judgment: JudgmentJ1, MaxBudgetUSD: 11, Stdin: []byte("x"),
		Invoker: &fakeJudgmentInvoker{},
	})

	if err == nil || errors.Is(err, ErrBudgetExceeded) || ns != nil {
		t.Errorf("not started = %+v err = %v, want the write failure", ns, err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM run`); n != 0 {
		t.Errorf("runs = %d, want 0", n)
	}
}

// 回りの後の終わりの段の間に書かれたもう片方の側の印でも、終わった理由は印の理由になる。
func TestRunCycle_HaltDuringTheEndPhasesSetsTheEndReason(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	f.startOut(contractOut(ContractStateRunning, nil, nil))
	f.reads(reviewWaitOut())
	f.seedLearnAndImprove(t)
	var once sync.Once
	inv := sidesInvoker(t, f, func(j JudgmentPoint) {
		if j == JudgmentJ6 {
			once.Do(func() { callJudgment(t, f.s, sideCycleWith(t, f.s, CycleSidePlan, "manual", 1000), 1, 0, true) })
		}
	})

	res := f.runCycle(t, f.sideInput(CycleSideExec, inv))

	if res.Cycle.EndReason != CycleEndRateLimited {
		t.Errorf("end reason = %q, want rate_limited", res.Cycle.EndReason)
	}
	if n := f.judgedCount(JudgmentJ8); n != 0 {
		t.Errorf("J8 calls = %d, want 0", n)
	}
}

// 計画の側の判断点が利用上限に当たった後は、同じ回りでも仕様の下書きの実行を起動しない。
func TestRunCycle_UsageLimitStopsSpecDraftStarts(t *testing.T) {
	t.Parallel()
	f := newSDSFixture(t)
	f.agent.PositionFile = newAgentDeclForJ1Test(t, f.s, "担当範囲").PositionFile
	f.record(t, "needs spec", SpecDraft{})
	newSideUnclassified(t, f.s, "b")
	inv := &cycleFakeInvoker{handle: func(cycleCall) JudgmentLaunchOutput {
		return JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}
	}}

	res, err := f.s.RunCycle(context.Background(), CycleRunInput{
		Trigger: "manual", Side: CycleSidePlan, AgentDecl: f.agent, ConnDecl: f.conn, Invoker: inv, Upstream: f.upstream,
		Delegate: f.deleg, Git: f.git, Reconcile: f.branches, Checks: newFakeChecks(), Diffs: &fakeDiffs{}, HeadGit: &noHeadGit{},
		Contract: f.client, WorkspaceGit: &fakeWorkspaceGit{},
	})
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}

	if len(f.client.starts) != 0 {
		t.Errorf("starts = %v, want none", f.client.starts)
	}
	if res.Cycle.EndReason != CycleEndRateLimited {
		t.Errorf("end reason = %q, want rate_limited", res.Cycle.EndReason)
	}
}

// AC-856d4ab7: 同時に走らせる数の枠は両側で 1 つ。実行の側の作業中が 1 件で、計画の側が下書きを始めると、次のタスクは起動しない。
// プロセスの中の予約を通らない起動も、run を記録する書き込みの中の数えで止まる。
func TestSharedParallelRuns_SpecDraftTakesTheSlot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newSDSFixture(t)
	f.agent.MaxParallelRuns = 2
	working := f.newInProgress(t, "working", "P1", planSpec(nil))
	draft := f.record(t, "needs spec", SpecDraft{})
	exec := sideCycleWith(t, f.s, CycleSideExec, "manual", 300)
	plan := sideCycleWith(t, f.s, CycleSidePlan, "manual", 300)
	cyid, _ := parseCycleID(exec)
	if _, err := f.s.beginContractRun(ctx, mustChallengeID(t, working), &cyid, nil, "working-session", usdToMicros(1), true); err != nil {
		t.Fatal(err)
	}
	in := f.input(plan, nil)
	in.Contract = f.client
	if sc, reason, err := f.s.beginSpecDraftRun(ctx, in, mustChallengeID(t, draft)); err != nil || sc == nil {
		t.Fatalf("beginSpecDraftRun = %v %q %v", sc, reason, err)
	}

	next := f.newInProgress(t, "next", "P1", planSpec(nil))
	res, err := f.s.RunDelegation(ctx, f.input(exec, nil))
	if err != nil {
		t.Fatalf("RunDelegation: %v", err)
	}
	if len(f.delegateRuns(t)) != 0 {
		t.Errorf("delegate runs = %d, want 0", len(f.delegateRuns(t)))
	}
	found := false
	for _, ns := range res.NotStarted {
		found = found || (ns.ChallengeID == next && ns.Reason == NotStartedSlotUnavailable)
	}
	if !found {
		t.Errorf("not started = %+v, want %s waiting for a slot", res.NotStarted, next)
	}

	// プロセスの中の予約（delegationScheduler）を持たない起動。
	ch, err := f.s.GetChallenge(ctx, next)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.delegateOne(ctx, f.input(exec, &next), nil, ch.Challenge, nil); !errors.Is(err, ErrSlotUnavailable) {
		t.Errorf("delegateOne error = %v, want ErrSlotUnavailable", err)
	}
	if got := haltReasonOf(t, f.s, exec); got != "" {
		t.Errorf("a full slot pool wrote a halt marker %q", got)
	}
}

// AC-a87c33df: 枠が 1 で両側が同時に起動を試みても、終わっていない実行は 1 件を超えない。
func TestSharedParallelRuns_ConcurrentStarts(t *testing.T) {
	t.Parallel()
	for range 3 {
		f := newContractFixture(t)
		f.agent.MaxParallelRuns = 1
		ids := []string{f.cid, f.newInProgress(t, "second", "P2", planSpec(nil))}
		cycles := []string{sideCycleWith(t, f.s, CycleSidePlan, "manual", 300), sideCycleWith(t, f.s, CycleSideExec, "manual", 300)}
		clients := []*fakeContractClient{{startOut: contractOut(ContractStateRunning, nil, nil)}, {startOut: contractOut(ContractStateRunning, nil, nil)}}
		branches := []*fakeBranchSource{newFakeBranchSource(), newFakeBranchSource()}
		errs := make([]error, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = f.s.StartContractDelegation(context.Background(), ContractStartInput{
					ChallengeID: ids[i], ConnectorID: "tool", AgentDecl: f.agent, ConnDecl: f.conn, Client: clients[i],
					CycleID: cycles[i], MaxBudgetUSD: 1, Reconcile: branches[i],
				})
			}()
		}
		close(start)
		wg.Wait()

		refused := 0
		for _, err := range errs {
			switch {
			case errors.Is(err, ErrSlotUnavailable):
				refused++
			case err != nil:
				t.Fatalf("StartContractDelegation: %v", err)
			}
		}
		if started := len(clients[0].starts) + len(clients[1].starts); started != 1 || refused != 1 {
			t.Fatalf("started = %d refused = %d, want 1 and 1", started, refused)
		}
	}
}
