package core

// このファイルは、状況の読み取りの側ごとの要素（sides）・共有の費用の上限（shared_budget）と、側ごとの止める指示を、
// 実ストアで検証する（docs/features/core-redesign.md §コマンドと API）。

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func readStatusForTest(t *testing.T, s *Store) *CycleStatus {
	t.Helper()
	cs, err := s.ReadCycleStatus(context.Background())
	if err != nil {
		t.Fatalf("ReadCycleStatus: %v", err)
	}
	if len(cs.Sides) != 3 || cs.Sides[0].Side != CycleSidePlan || cs.Sides[1].Side != CycleSideExec || cs.Sides[2].Side != CycleSideRetro {
		t.Fatalf("sides = %+v, want plan, exec and retro", cs.Sides)
	}
	return cs
}

func endCycleForSidesTest(t *testing.T, s *Store, cycleID string, reason CycleEndReason) {
	t.Helper()
	if _, err := s.EndCycleWithReason(context.Background(), cycleID, CycleResultCompleted, reason); err != nil {
		t.Fatalf("EndCycle: %v", err)
	}
}

func haltForTest(t *testing.T, s *Store, cycleID string, reason CycleEndReason) {
	t.Helper()
	cyid, _ := parseCycleID(cycleID)
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		return s.haltCycleTx(context.Background(), tx, cyid, reason)
	}); err != nil {
		t.Fatalf("haltCycleTx: %v", err)
	}
}

func execForTest(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(query, args...)
		return err
	}); err != nil {
		t.Fatalf("exec %s: %v", query, err)
	}
}

func stopRequestedForTest(t *testing.T, s *Store, cycleID string) bool {
	t.Helper()
	cyid, _ := parseCycleID(cycleID)
	var at sql.NullString
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT stop_requested_at FROM cycle WHERE id = ?`, cyid).Scan(&at)
	}); err != nil {
		t.Fatalf("read stop_requested_at: %v", err)
	}
	return at.Valid
}

// AC-996337d9・AC-6d84e519: 両側が走っていれば sides の 2 要素に running があり、トップの running は実行の側の値。
func TestCycleStatusSides_BothRunning(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	sideCycle(t, s, CycleSidePlan, "ui")
	sideCycle(t, s, CycleSideExec, "continue")
	cs := readStatusForTest(t, s)
	for _, side := range cs.Sides[:2] {
		if side.State != CycleStateRunning || side.Running == nil {
			t.Fatalf("%s = %+v, want running", side.Side, side)
		}
	}
	if cs.Sides[0].Running.Trigger != "ui" || cs.Sides[1].Running.Trigger != "continue" {
		t.Errorf("side triggers = %q, %q", cs.Sides[0].Running.Trigger, cs.Sides[1].Running.Trigger)
	}
	if cs.State != CycleStateRunning || cs.Running == nil || cs.Running.Trigger != "continue" {
		t.Errorf("top = %s %+v, want the exec side", cs.State, cs.Running)
	}
}

// AC-1cb819e3・AC-90ade911・AC-1ca94633: 片方だけが走っていれば、トップは running でその側の値。側の state はその側の排他だけで決まる。
func TestCycleStatusSides_OneRunning(t *testing.T) {
	t.Parallel()
	for i, side := range []CycleSide{CycleSidePlan, CycleSideExec} {
		t.Run(string(side), func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			sideCycle(t, s, side, "ui")
			cs := readStatusForTest(t, s)
			if cs.State != CycleStateRunning || cs.Running == nil || cs.Running.Trigger != "ui" {
				t.Errorf("top = %s %+v", cs.State, cs.Running)
			}
			if got := cs.Sides[i]; got.State != CycleStateRunning || got.Running == nil {
				t.Errorf("%s = %+v, want running", side, got)
			}
			if got := cs.Sides[1-i]; got.State != CycleStateIdle || got.Running != nil {
				t.Errorf("other = %+v, want idle", got)
			}
		})
	}
}

// AC-db5bc498・AC-5ff76fff: どちらも走っていなければ idle で running は無い。
func TestCycleStatusSides_NoneRunning(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	cs := readStatusForTest(t, s)
	if cs.State != CycleStateIdle || cs.Running != nil {
		t.Errorf("top = %s %+v, want idle", cs.State, cs.Running)
	}
	for _, side := range cs.Sides {
		if side.State != CycleStateIdle || side.Running != nil {
			t.Errorf("%s = %+v, want idle", side.Side, side)
		}
	}
}

// AC-61b212a4・AC-3c0fbbb5・AC-d7c43136: 生きている排他があれば running、無くて古い排他があれば stale。古い名前の排他も数える。
func TestCycleStatusSides_TopStateFromAllLocks(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		live     []string
		stale    []string
		want     CycleState
		wantSide [2]CycleState
	}{
		{"exec live, plan stale", []string{cycleExecLockName}, []string{cyclePlanLockName}, CycleStateRunning, [2]CycleState{CycleStateStale, CycleStateRunning}},
		{"plan stale only", nil, []string{cyclePlanLockName}, CycleStateStale, [2]CycleState{CycleStateStale, CycleStateIdle}},
		{"exec stale only", nil, []string{cycleExecLockName}, CycleStateStale, [2]CycleState{CycleStateIdle, CycleStateStale}},
		{"legacy live", []string{cycleLockName}, nil, CycleStateRunning, [2]CycleState{CycleStateIdle, CycleStateIdle}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			for _, n := range c.live {
				holdLockForTest(t, s, n, false)
			}
			for _, n := range c.stale {
				holdLockForTest(t, s, n, true)
			}
			cs := readStatusForTest(t, s)
			if cs.State != c.want {
				t.Errorf("state = %s, want %s", cs.State, c.want)
			}
			if got := [2]CycleState{cs.Sides[0].State, cs.Sides[1].State}; got != c.wantSide {
				t.Errorf("side states = %v, want %v", got, c.wantSide)
			}
			if (cs.Running != nil) != (c.want == CycleStateRunning) {
				t.Errorf("running = %+v with state %s", cs.Running, cs.State)
			}
		})
	}
}

// AC-9448316e・AC-662af618: sides の last_* には flywheel run の周と side の無い周を入れない。トップの last_* には side の無い周を入れる。
func TestCycleStatusSides_LastValues(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	endCycleForSidesTest(t, s, sideCycle(t, s, CycleSideExec, "manual"), CycleEndSettled)
	endCycleForSidesTest(t, s, sideCycle(t, s, CycleSideExec, "run"), CycleEndStalled)
	before := readStatusForTest(t, s)
	exec := before.Sides[1]
	if exec.LastStartedAt == nil || exec.LastEndedAt == nil || exec.LastResult == nil || exec.LastEndReason == nil || *exec.LastEndReason != CycleEndSettled {
		t.Fatalf("exec = %+v, want the manual cycle", exec)
	}
	if plan := before.Sides[0]; plan.LastStartedAt != nil || plan.LastEndedAt != nil || plan.LastResult != nil || plan.LastEndReason != nil {
		t.Errorf("plan = %+v, want no values", plan)
	}

	legacyStart := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	legacyEnd := legacyStart.Add(time.Minute)
	seedCycle(t, s, legacyStart, &legacyEnd, CycleResultAborted)
	after := readStatusForTest(t, s)
	if after.LastStartedAt == nil || !after.LastStartedAt.Equal(legacyStart) || after.LastEndedAt == nil || !after.LastEndedAt.Equal(legacyEnd) ||
		after.LastResult == nil || *after.LastResult != CycleResultAborted {
		t.Errorf("top last = %+v, want the side-less cycle", after)
	}
	if got := after.Sides[1]; !got.LastStartedAt.Equal(*exec.LastStartedAt) || !got.LastEndedAt.Equal(*exec.LastEndedAt) || *got.LastResult != *exec.LastResult {
		t.Errorf("exec = %+v, want unchanged %+v", got, exec)
	}
	if after.Sides[0].LastStartedAt != nil {
		t.Errorf("plan = %+v, want no values", after.Sides[0])
	}
}

// AC-f087f621・AC-9793acd7・AC-06acfacb: 開いている両側の周の使った額と予約額の合計と、宣言の上限。
func TestCycleStatusSharedBudget_SumsOpenSides(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	if err := os.WriteFile(filepath.Join(s.Workspace(), ".flywheel", "agent.json"), []byte(`{"cycle_budget_usd": 42}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// 終わった周の額は入らない。
	old := sideCycle(t, s, CycleSideExec, "manual")
	callJudgment(t, s, old, 4, 4, false)
	endCycleForSidesTest(t, s, old, CycleEndSettled)

	plan := sideCycle(t, s, CycleSidePlan, "manual")
	callJudgment(t, s, plan, 1, 1, false)
	reserve(t, s, plan, 0.5)
	callJudgment(t, s, sideCycle(t, s, CycleSideExec, "manual"), 2, 2, false)

	got := readStatusForTest(t, s).SharedBudget
	if got.SpentUSD != 3 || got.ReservedUSD != 0.5 || got.LimitUSD == nil || *got.LimitUSD != 42 || got.HaltedBy != "" {
		t.Errorf("shared budget = %+v (limit %v)", got, got.LimitUSD)
	}
}

// 宣言が不備でも、走っていなければ状況は読める（上限は値なし）。
func TestCycleStatusSharedBudget_BrokenDeclarationWhileIdle(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	if err := os.WriteFile(filepath.Join(s.Workspace(), ".flywheel", "agent.json"), []byte(`{`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readStatusForTest(t, s).SharedBudget; got.LimitUSD != nil {
		t.Errorf("limit = %v, want nil", *got.LimitUSD)
	}
}

// AC-3ca19812・AC-e7bd0ded・AC-0b5c0d1f: halted_by は、開いている周の行の印と、その周の開始以後のもう片方の側の印。
func TestCycleStatusSharedBudget_HaltedBy(t *testing.T) {
	t.Parallel()
	t.Run("own mark of an open cycle", func(t *testing.T) {
		t.Parallel()
		s := newStoreForTest(t)
		haltForTest(t, s, sideCycle(t, s, CycleSidePlan, "manual"), CycleEndBudget)
		if got := readStatusForTest(t, s).SharedBudget.HaltedBy; got != CycleEndBudget {
			t.Errorf("halted_by = %q, want budget", got)
		}
	})
	t.Run("the marking side already ended", func(t *testing.T) {
		t.Parallel()
		s := newStoreForTest(t)
		sideCycle(t, s, CycleSidePlan, "manual")
		exec := sideCycle(t, s, CycleSideExec, "manual")
		haltForTest(t, s, exec, CycleEndRateLimited)
		endCycleForSidesTest(t, s, exec, CycleEndRateLimited)
		if got := readStatusForTest(t, s).SharedBudget.HaltedBy; got != CycleEndRateLimited {
			t.Errorf("halted_by = %q, want rate_limited", got)
		}
	})
	t.Run("marked before the open cycle started", func(t *testing.T) {
		t.Parallel()
		s := newStoreForTest(t)
		exec := sideCycle(t, s, CycleSideExec, "manual")
		haltForTest(t, s, exec, CycleEndBudget)
		endCycleForSidesTest(t, s, exec, CycleEndBudget)
		execForTest(t, s, `UPDATE cycle SET halted_at = '2000-01-01T00:00:00.000Z' WHERE halted_at IS NOT NULL`)
		sideCycle(t, s, CycleSidePlan, "manual")
		if got := readStatusForTest(t, s).SharedBudget.HaltedBy; got != "" {
			t.Errorf("halted_by = %q, want none", got)
		}
	})
	t.Run("no open cycle", func(t *testing.T) {
		t.Parallel()
		s := newStoreForTest(t)
		exec := sideCycle(t, s, CycleSideExec, "manual")
		haltForTest(t, s, exec, CycleEndBudget)
		endCycleForSidesTest(t, s, exec, CycleEndBudget)
		if got := readStatusForTest(t, s).SharedBudget.HaltedBy; got != "" {
			t.Errorf("halted_by = %q, want none", got)
		}
	})
	t.Run("the newest mark wins", func(t *testing.T) {
		t.Parallel()
		s := newStoreForTest(t)
		plan := sideCycle(t, s, CycleSidePlan, "manual")
		exec := sideCycle(t, s, CycleSideExec, "manual")
		haltForTest(t, s, plan, CycleEndRateLimited)
		haltForTest(t, s, exec, CycleEndBudget)
		execForTest(t, s, `UPDATE cycle SET halted_at = '2999-01-01T00:00:00.000Z' WHERE side = 'plan'`)
		if got := readStatusForTest(t, s).SharedBudget.HaltedBy; got != CycleEndRateLimited {
			t.Errorf("halted_by = %q, want rate_limited", got)
		}
	})
}

// 両側が走っていても、running.watching は終わっていない実行ごとに 1 要素で、active_runs は working の件数と同じ
// （側で絞らない。トップと両側の running で同じ）。
func TestCycleStatusSides_WatchingCoversEveryUnfinishedRun(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	sideCycle(t, s, CycleSidePlan, "manual")
	sideCycle(t, s, CycleSideExec, "manual")
	ids := map[string]string{}
	for i, r := range []struct {
		name, bucket string
		kind         runKind
	}{{"draft", string(budgetBucketSpec), runKindContract}, {"impl", string(budgetBucketImpl), runKindDelegate}} {
		id := createChallengeForJudgmentTest(t, s)
		ids[r.name] = id
		cid, _ := parseChallengeID(id)
		now := s.currentTime()
		execForTest(t, s, `INSERT INTO run (challenge_id, kind, challenge_version, session_id, pid, host, heartbeat_at, started_at, max_budget_usd, budget_bucket)
			VALUES (?, ?, 1, ?, 1, 'other-host', ?, ?, 0, ?)`, cid, string(r.kind), []string{"s-draft", "s-impl"}[i], formatTimestamp(now), formatTimestamp(now), r.bucket)
	}
	cs := readStatusForTest(t, s)
	for name, r := range map[string]*RunningCycle{"top": cs.Running, "plan": cs.Sides[0].Running, "exec": cs.Sides[1].Running} {
		if r == nil {
			t.Fatalf("%s running = nil", name)
		}
		var got []string
		working := 0
		for _, w := range r.Watching {
			got = append(got, w.ChallengeID)
			if w.State == WatchStateWorking {
				working++
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, []string{ids["draft"], ids["impl"]}) || r.ActiveRuns != working {
			t.Errorf("%s watching = %v (working %d), active_runs = %d", name, got, working, r.ActiveRuns)
		}
	}
}

// AC-88224043・AC-a87526c1・AC-1e5baaa5: --side はその側の周の行だけ、指定なしは両側。flywheel run の周は exec で止められる。
func TestRequestCycleStop_Sides(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		side        CycleSide
		execTrigger string
		wantPlan    bool
		wantExec    bool
	}{
		{"plan", CycleSidePlan, "manual", true, false},
		{"exec", CycleSideExec, "manual", false, true},
		{"both", CycleSideNone, "manual", true, true},
		{"flywheel run", CycleSideExec, "run", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			plan := sideCycle(t, s, CycleSidePlan, "manual")
			exec := sideCycle(t, s, CycleSideExec, c.execTrigger)
			res, err := s.RequestCycleStop(context.Background(), c.side)
			if err != nil || !res.Requested {
				t.Fatalf("RequestCycleStop = %+v, %v", res, err)
			}
			if got := stopRequestedForTest(t, s, plan); got != c.wantPlan {
				t.Errorf("plan stop = %v, want %v", got, c.wantPlan)
			}
			if got := stopRequestedForTest(t, s, exec); got != c.wantExec {
				t.Errorf("exec stop = %v, want %v", got, c.wantExec)
			}
			var want []string
			if c.wantExec {
				want = append(want, exec)
			}
			if c.wantPlan {
				want = append(want, plan)
			}
			if len(res.CycleIDs) != len(want) || res.CycleID != want[0] {
				t.Errorf("cycle ids = %q %v, want %v", res.CycleID, res.CycleIDs, want)
			}
		})
	}
}

// 側を指定した止める指示は、側の無い周には書かない。知らない側は断る。
func TestRequestCycleStop_SideDoesNotTouchSidelessCycleAndRejectsUnknownSide(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	legacy := holdLockForTest(t, s, cycleLockName, false)
	res, err := s.RequestCycleStop(context.Background(), CycleSideExec)
	if err != nil || res.Requested || stopRequestedForTest(t, s, legacy) {
		t.Errorf("RequestCycleStop(exec) = %+v, %v", res, err)
	}
	if _, err := s.RequestCycleStop(context.Background(), CycleSide("both")); !errors.Is(err, ErrValidation) {
		t.Errorf("err = %v, want ErrValidation", err)
	}
	if stopRequestedForTest(t, s, legacy) {
		t.Error("an unknown side wrote a stop request")
	}
}

// AC-0f328fcf: 計画の側を止めた後も、実行の側は回りを続ける。
func TestRequestCycleStop_PlanSideLeavesTheExecSideRunning(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	f.startOut(contractOut(ContractStateRunning, nil, nil))
	f.reads(contractOut(ContractStateRunning, nil, nil))
	inv := sidesInvoker(t, f, nil)

	g := newGate()
	execIn := f.sideInput(CycleSideExec, inv)
	execIn.Wait = func(ctx context.Context, _ time.Duration) error { g.pass(); return ctx.Err() }
	finishExec := startSide(t, f.s, execIn, g)

	plan := sideCycle(t, f.s, CycleSidePlan, "manual")
	res, err := f.s.RequestCycleStop(context.Background(), CycleSidePlan)
	if err != nil || res.CycleID != plan {
		t.Fatalf("RequestCycleStop(plan) = %+v, %v", res, err)
	}

	f.client.mu.Lock()
	f.client.queue = []ContractLaunchOutput{reviewWaitOut()}
	f.client.mu.Unlock()
	execRes := finishExec()
	if execRes.Cycle.EndReason == CycleEndStopped {
		t.Errorf("exec end reason = %q", execRes.Cycle.EndReason)
	}
	if got := f.status(t, f.cid); got != StatusAwaitingCompletionApproval {
		t.Errorf("A = %s, want awaiting_completion_approval", got)
	}
}
