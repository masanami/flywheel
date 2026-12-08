package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCycleScopePersistenceAndValidation(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	a := mustCreateChallenge(t, s, "a")
	b := mustCreateChallenge(t, s, "b")
	initial, err := s.ReadCycleScope(ctx)
	if err != nil || len(initial.Selected) != 0 {
		t.Fatalf("initial=%+v err=%v", initial, err)
	}
	want := []string{a.ID, b.ID}
	got, err := s.SetCycleScope(ctx, []string{b.ID, a.ID, b.ID}, false)
	if err != nil || !reflect.DeepEqual(got.Selected, want) {
		t.Fatalf("saved=%+v err=%v", got, err)
	}
	for _, bad := range [][]string{nil, {"bad"}, {a.ID, "C-99999"}} {
		if _, err := s.SetCycleScope(ctx, bad, false); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	reopened, err := OpenWorkspace(s.Workspace())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	got, err = reopened.ReadCycleScope(ctx)
	if err != nil || !reflect.DeepEqual(got.Selected, want) {
		t.Fatalf("reopened=%+v err=%v", got, err)
	}
	if _, err := reopened.SetCycleScope(ctx, nil, true); err != nil {
		t.Fatal(err)
	}
	got, err = s.ReadCycleScope(ctx)
	if err != nil || len(got.Selected) != 0 {
		t.Fatalf("clear=%+v err=%v", got, err)
	}
}

func TestCycleScopeSplitDescendantsAndDependencyWait(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	a := mustCreateChallenge(t, s, "root")
	child := mustCreateChallenge(t, s, "child")
	grand := mustCreateChallenge(t, s, "grandchild")
	outside := mustCreateChallenge(t, s, "outside")
	aid, _ := parseChallengeID(a.ID)
	cid, _ := parseChallengeID(child.ID)
	gid, _ := parseChallengeID(grand.ID)
	oid, _ := parseChallengeID(outside.ID)
	if _, err := s.SetCycleScope(ctx, []string{a.ID}, false); err != nil {
		t.Fatal(err)
	}
	oldRound, err := s.cycleScopedContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		for _, pair := range [][2]int64{{aid, cid}, {cid, gid}} {
			r, err := tx.ExecContext(ctx, `INSERT INTO requirement(origin,title,origin_challenge_id,evidence_path,created_at) VALUES ('issue','split',?,'p','2026-01-01')`, pair[0])
			if err != nil {
				return err
			}
			rid, err := r.LastInsertId()
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO slice_split(challenge_id,state,classify_reason,requirement_id,created_at,updated_at) VALUES (?,'split','r',?,'2026-01-01','2026-01-01')`, pair[0], rid); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE challenge SET requirement_id=?, origin=? WHERE id=?`, rid, string(ChallengeOriginSplit), pair[1]); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO challenge_parent(challenge_id,parent_id,created_at) VALUES (?,?,'2026-01-01')`, oid, aid); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO challenge_dependency(challenge_id,depends_on_id,created_at) VALUES (?,?,'2026-01-01')`, cid, oid)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if cycleScopeAllows(oldRound, cid) || cycleScopeAllows(oldRound, gid) {
		t.Fatal("current round widened")
	}
	nextRound, err := s.cycleScopedContext(ctx)
	if err != nil || !cycleScopeAllows(nextRound, cid) || !cycleScopeAllows(nextRound, gid) {
		t.Fatalf("next round did not include descendants: %v", err)
	}
	got, err := s.ReadCycleScope(ctx)
	if err != nil || !reflect.DeepEqual(got.Descendants, []string{child.ID, grand.ID}) || !reflect.DeepEqual(got.Waiting, []CycleScopeWait{{ChallengeID: child.ID, DependencyID: outside.ID}}) {
		t.Fatalf("scope=%+v err=%v", got, err)
	}
	work, err := s.CountCycleWork(ctx, &AgentDeclaration{}, nil)
	if err != nil || work.Stages.Classify != 3 {
		t.Fatalf("work=%+v err=%v", work, err)
	}
}

func TestCycleScopeRoundSnapshotAndAutomaticStart(t *testing.T) {
	ctx := context.Background()
	f := newCycleFixture(t)
	a := f.create(t, "scope-a")
	b := f.create(t, "scope-b")
	c := f.create(t, "scope-c")
	d := f.create(t, "scope-d")
	if _, err := f.s.SetCycleScope(ctx, []string{a.ID, b.ID}, false); err != nil {
		t.Fatal(err)
	}
	inv := mineThenPlanInvoker(t)
	base := inv.handle
	changed := false
	inv.handle = func(call cycleCall) JudgmentLaunchOutput {
		if call.Judgment == JudgmentJ1 && !changed {
			changed = true
			if _, err := f.s.SetCycleScope(ctx, []string{c.ID}, false); err != nil {
				t.Fatal(err)
			}
		}
		return base(call)
	}
	res := f.run(t, f.input(inv))
	if res.Cycle.Rounds < 2 || res.Cycle.EndReason != CycleEndSettled {
		t.Fatalf("cycle=%+v", res.Cycle)
	}
	if got := inv.titlesFor(JudgmentJ1); !reflect.DeepEqual(got, []string{"scope-a", "scope-b", "scope-c"}) {
		t.Fatalf("J1=%v", got)
	}
	for _, ch := range []*Challenge{a, b, c} {
		if got := f.status(t, ch.ID); got != StatusAwaitingPlanApproval {
			t.Fatalf("%s status=%s", ch.ID, got)
		}
	}
	if got := f.status(t, d.ID); got != StatusUnclassified {
		t.Fatalf("outside status=%s", got)
	}
	if got := checkStart(t, f.s, startAgent(true)); got != CycleStartNoWork {
		t.Fatalf("automatic start=%s", got)
	}
	if p := phaseOfResult(t, res, CyclePhaseImprove); !p.Skipped {
		t.Fatal("improve not skipped")
	}
	if _, err := f.s.SetCycleScope(ctx, nil, true); err != nil {
		t.Fatal(err)
	}
	if got := checkStart(t, f.s, startAgent(true)); got != CycleStartStarted {
		t.Fatalf("cleared start=%s", got)
	}
}

func TestCycleScopeMonitorsExistingRunWithoutStartingOutside(t *testing.T) {
	ctx := context.Background()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	ch := mustCreateChallenge(t, f.s, "selected")
	if _, err := f.s.SetCycleScope(ctx, []string{ch.ID}, false); err != nil {
		t.Fatal(err)
	}
	scoped, err := f.s.cycleScopedContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateSucceeded, nil, nil)}
	reports, err := f.s.PollContractRuns(scoped, ContractPollInput{AgentDecl: f.agent, ConnDecl: f.conn, Client: f.client, CycleID: f.cycle(t, 300), Reconcile: f.branches})
	if err != nil || len(reports) != 1 || reports[0].State != ContractStateSucceeded {
		t.Fatalf("reports=%+v err=%v", reports, err)
	}
	if len(f.client.statuses) != 1 || len(f.client.starts) != 1 || len(f.client.resumes) != 0 {
		t.Fatalf("starts=%v status=%v resumes=%v", f.client.starts, f.client.statuses, f.client.resumes)
	}
	if got := f.status(t, f.cid); got != StatusVerifying {
		t.Fatalf("existing result not recorded: %s", got)
	}
	w, err := f.s.CountCycleWork(ctx, f.agent, f.conn)
	if err != nil || w.Stages.Verify != 0 {
		t.Fatalf("outside verification work=%+v err=%v", w, err)
	}
}

func TestCycleScopeMissingSelectionNeverWidens(t *testing.T) {
	ctx := context.Background()
	s := newStoreForTest(t)
	mustCreateChallenge(t, s, "outside")
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO cycle_scope(id,selected) VALUES (1,'["C-999"]')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	scope, err := s.ReadCycleScope(ctx)
	if err != nil || !reflect.DeepEqual(scope.Missing, []string{"C-999"}) {
		t.Fatalf("scope=%+v err=%v", scope, err)
	}
	work, err := s.CountCycleWork(ctx, &AgentDeclaration{}, nil)
	if err != nil || work.Total != 0 {
		t.Fatalf("work=%+v err=%v", work, err)
	}
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE cycle_scope SET selected='[null]'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CountCycleWork(ctx, &AgentDeclaration{}, nil); err == nil {
		t.Fatal("invalid stored scope did not fail closed")
	}
}

func TestCycleScopeOutsideObservationContinues(t *testing.T) {
	ctx := context.Background()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	ch := mustCreateChallenge(t, f.s, "selected")
	if _, err := f.s.SetCycleScope(ctx, []string{ch.ID}, false); err != nil {
		t.Fatal(err)
	}
	scoped, err := f.s.cycleScopedContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	observe := waitingOut(&ContractRequestedAction{Kind: "observe", Decider: "any", Text: "observing"}, nil)
	f.client.queue = []ContractLaunchOutput{observe, observe}
	poll := func() []ContractRunReport {
		r, err := f.s.PollContractRuns(scoped, ContractPollInput{AgentDecl: f.agent, ConnDecl: f.conn, Client: f.client, CycleID: f.cycle(t, 300), Reconcile: f.branches})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	poll()
	w, err := f.s.CountRoundWork(ctx, f.agent, f.conn)
	if err != nil || w.Active != 1 {
		t.Fatalf("work=%+v err=%v", w, err)
	}
	if work, err := f.s.CountCycleWork(ctx, f.agent, f.conn); err != nil || work.Stages.Run == 0 {
		t.Fatalf("start work=%+v err=%v", work, err)
	}
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	r := poll()
	if len(r) != 1 || r[0].State != ContractStateRunning || len(f.client.resumes) != 1 {
		t.Fatalf("reports=%+v resumes=%v", r, f.client.resumes)
	}
}

func TestCycleScopeWithoutConnectorsSettles(t *testing.T) {
	ctx := context.Background()
	f := newCycleFixture(t)
	ch := f.classified(t, "selected", "P1")
	putSpecDraft(t, f.s, ch.ID, specDraftUpdate{State: SpecDraftStatePending})
	if _, err := f.s.SetCycleScope(ctx, []string{ch.ID}, false); err != nil {
		t.Fatal(err)
	}
	in := f.input(mineThenPlanInvoker(t))
	in.ConnDecl = nil
	if w, err := f.s.CountRoundWork(ctx, f.agent, nil); err != nil || w.Stages.Run != 0 {
		t.Fatalf("work=%+v err=%v", w, err)
	}
	res := f.run(t, in)
	if res.Cycle.EndReason != CycleEndSettled {
		t.Fatalf("cycle=%+v", res.Cycle)
	}
}

func TestCycleScopeLearnTargets(t *testing.T) {
	ctx := context.Background()
	f := newJ6Fixture(t)
	a := f.challenge(t, StatusAwaitingHuman)
	b := f.challenge(t, StatusAwaitingHuman)
	f.occ(t, a, "plan_rejected", "bad", nil)
	f.occ(t, b, "plan_rejected", "bad", nil)
	if _, err := f.s.SetCycleScope(ctx, []string{a}, false); err != nil {
		t.Fatal(err)
	}
	scoped, err := f.s.cycleScopedContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	aid, _ := parseChallengeID(a)
	if err := f.s.db.Read(ctx, func(tx *sql.Tx) error {
		ids, err := selectJ6AutoTargets(scoped, tx)
		if err == nil && !reflect.DeepEqual(ids, []int64{aid}) {
			t.Fatalf("targets=%v", ids)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCycleScopeReleaseMonitors(t *testing.T) {
	ctx := context.Background()
	f := newRelFixture(t)
	ch := mustCreateChallenge(t, f.s, "selected")
	if _, err := f.s.SetCycleScope(ctx, []string{ch.ID}, false); err != nil {
		t.Fatal(err)
	}
	scoped, err := f.s.cycleScopedContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ids, err := f.s.ListExecutableReleases(scoped); err != nil || len(ids) != 0 {
		t.Fatalf("releases=%v err=%v", ids, err)
	}
	if ids, err := f.s.listReleaseMonitors(scoped); err != nil || len(ids) != 0 {
		t.Fatalf("monitors=%v err=%v", ids, err)
	}
	f.insertContractRunForRelease(t, "running", false)
	if ids, err := f.s.listReleaseMonitors(scoped); err != nil || !reflect.DeepEqual(ids, []string{formatOperationID(f.opID)}) {
		t.Fatalf("monitors=%v err=%v", ids, err)
	}
}

func TestCycleScopeRunBudget(t *testing.T) {
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "lowbudget", "P1", planSpec(func(m map[string]any) { m["budget_impl_usd"] = 0.5 }))
	if _, err := f.s.SetCycleScope(context.Background(), []string{id}, false); err != nil {
		t.Fatal(err)
	}
	if w := countRound(t, f); w.Startable != 0 || w.Active != 0 {
		t.Fatalf("work=%+v", w)
	}
	notStartedReasonAfter(f, id, NotStartedRunBudget)(t)
}

func TestCycleScopeParkedOutsideStillOccupiesCapacity(t *testing.T) {
	ctx := context.Background()
	f := newOwnerWaitFixture(t, 1)
	f.startFirst(t)
	other := f.newOther(t)
	if _, err := f.s.SetCycleScope(ctx, []string{other}, false); err != nil {
		t.Fatal(err)
	}
	if w := countRound(t, f.delegateFixture); w.Active != 1 || w.Stages.Run != 0 {
		t.Fatalf("running work=%+v", w)
	}
	// A waiting run requiring a new answer (not an observation) remains in the shared capacity count.
	mexec(t, f.s, `UPDATE contract_run SET state='waiting', requested_kind='answer'`)
	if w := countRound(t, f.delegateFixture); w.Active != 0 || w.Stages.Run != 0 {
		t.Fatalf("parked work=%+v", w)
	}
	if err := f.s.db.Read(ctx, func(tx *sql.Tx) error {
		n, err := activeDelegationCount(ctx, tx)
		if err == nil && n != 1 {
			t.Fatalf("capacity count=%d", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCycleScopeExclusiveCycle(t *testing.T) {
	ctx := context.Background()
	f := newCycleFixture(t)
	ch := f.create(t, "selected")
	if _, err := f.s.SetCycleScope(ctx, []string{ch.ID}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.BeginCycle(ctx, BeginCycleInput{Trigger: "other", BudgetUSD: 10, Exclusive: true}); err != nil {
		t.Fatal(err)
	}
	inv := mineThenPlanInvoker(t)
	if _, err := f.s.RunCycle(ctx, f.input(inv)); !errors.Is(err, ErrLocked) {
		t.Fatalf("err=%v", err)
	}
	if len(inv.judgments()) != 0 {
		t.Fatalf("judgments=%v", inv.judgments())
	}
}

func TestCycleScopeReleaseReadsButDoesNotLandOutside(t *testing.T) {
	ctx := context.Background()
	f := newLandFixture(t)
	ch := mustCreateChallenge(t, f.s, "selected")
	if _, err := f.s.SetCycleScope(ctx, []string{ch.ID}, false); err != nil {
		t.Fatal(err)
	}
	scoped, err := f.s.cycleScopedContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.queueReview()
	before := len(f.client.statuses)
	opts := ReleaseExecOptions{
		Checks: f.fake, Connectors: f.conn, Agent: f.agent, Contract: f.client, Trigger: ReleaseExecTriggerCycle,
	}
	res, err := f.s.ExecuteReleases(scoped, nil, opts)
	if err != nil || len(res.Items) != 1 || res.Items[0].Result != ExecutionResultWaitingDelegate {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	if len(f.client.statuses) != before+1 || len(f.client.resumes) != 0 || f.opState(t) != "approved" {
		t.Fatalf("statuses=%v resumes=%v state=%s", f.client.statuses, f.client.resumes, f.opState(t))
	}
	// A review wait is monitored on the next pass too, but does not keep the cycle busy.
	work, err := f.s.CountRoundWork(scoped, f.agent, f.conn)
	if err != nil || work.Active != 0 || work.Stages.Release != 0 {
		t.Fatalf("work=%+v err=%v", work, err)
	}
	f.queueReview()
	res, err = f.s.ExecuteReleases(scoped, nil, opts)
	if err != nil || len(res.Items) != 1 || res.Items[0].Result != ExecutionResultWaitingDelegate {
		t.Fatalf("second result=%+v err=%v", res, err)
	}
	if len(f.client.statuses) != before+2 || len(f.client.resumes) != 0 || f.opState(t) != "approved" {
		t.Fatalf("statuses=%v resumes=%v state=%s", f.client.statuses, f.client.resumes, f.opState(t))
	}
	// If the existing external execution finishes, record its result without sending land.
	f.merged(f.head)
	f.client.queue = []ContractLaunchOutput{f.endedOut(ContractStateSucceeded)}
	res, err = f.s.ExecuteReleases(scoped, nil, opts)
	if err != nil || len(res.Items) != 1 || len(f.client.statuses) != before+3 || len(f.client.resumes) != 0 || !f.runEnded(t) || f.opState(t) != "executed" {
		t.Fatalf("terminal result=%+v err=%v, statuses=%v resumes=%v state=%s", res, err, f.client.statuses, f.client.resumes, f.opState(t))
	}
}

func TestCycleScopeReleaseKeepsOutsideReviewWaiting(t *testing.T) {
	for _, state := range []string{"closed", "merged"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			f := newLandFixture(t)
			ch := mustCreateChallenge(t, f.s, "selected")
			if _, err := f.s.SetCycleScope(ctx, []string{ch.ID}, false); err != nil {
				t.Fatal(err)
			}
			scoped, err := f.s.cycleScopedContext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			f.cancelsWith()
			if state == "merged" {
				f.merged(f.head)
			} else {
				f.fake.pr.State = state
			}
			f.queueReview()
			statuses, reads := len(f.client.statuses), f.fake.getCalls
			cancels, resumes := len(f.client.cancels), len(f.client.resumes)
			res, err := f.s.ExecuteReleases(scoped, nil, ReleaseExecOptions{
				Checks: f.fake, Connectors: f.conn, Agent: f.agent, Contract: f.client, Trigger: ReleaseExecTriggerCycle,
			})
			if err != nil {
				t.Fatal(err)
			}
			if n := len(f.client.statuses) - statuses; n != 1 {
				t.Errorf("status calls = %d, want 1", n)
			}
			if n := f.fake.getCalls - reads; n != 0 {
				t.Errorf("upstream reads = %d, want 0", n)
			}
			if n := len(f.client.cancels) - cancels; n != 0 {
				t.Errorf("cancel calls = %d, want 0", n)
			}
			if n := len(f.client.resumes) - resumes; n != 0 {
				t.Errorf("resume calls = %d, want 0", n)
			}
			if len(res.Items) != 1 || res.Items[0].Result != ExecutionResultWaitingDelegate {
				t.Errorf("result = %+v, want waiting_delegate", res)
			}
			if f.runEnded(t) || f.opState(t) != "approved" {
				t.Errorf("ended = %v, operation = %s, want open run and approved operation", f.runEnded(t), f.opState(t))
			}
		})
	}
}

func TestCycleScopeCycleBudget(t *testing.T) {
	f := newRoundsFixture(t)
	if _, err := f.s.SetCycleScope(context.Background(), []string{f.cid}, false); err != nil {
		t.Fatal(err)
	}
	f.startOut(contractOut(ContractStateRunning, nil, nil))
	f.reads(contractOut(ContractStateRunning, nil, nil), reviewWaitOut(), reviewWaitOut())
	f.verdicts = []string{"not_met", "met"}
	f.agent.CycleBudgetUSD = 300
	f.agent.JudgmentBudgetUSD.J5 = 299.8
	res := f.runCycle(t, f.input(f.invoker(t)))
	if res.Cycle.EndReason != CycleEndBudget || res.Cycle.Result != CycleResultCompleted || f.cancels() != 0 {
		t.Fatalf("cycle=%+v cancels=%d", res.Cycle, f.cancels())
	}
}

func TestCycleScopeLearnUsesLastRound(t *testing.T) {
	ctx := context.Background()
	f := newCycleFixture(t)
	learn := newJ6FixtureOn(t, f.s)
	a := learn.challenge(t, StatusDone)
	b := learn.challenge(t, StatusDone)
	learn.occ(t, a, "plan_rejected", "bad", nil)
	learn.occ(t, b, "plan_rejected", "bad", nil)
	first := f.create(t, "first-round")
	next := f.create(t, "next-round")
	if _, err := f.s.SetCycleScope(ctx, []string{a, first.ID}, false); err != nil {
		t.Fatal(err)
	}
	inv := mineThenPlanInvoker(t)
	base := inv.handle
	changed := false
	inv.handle = func(call cycleCall) JudgmentLaunchOutput {
		if call.Judgment == JudgmentJ1 && !changed {
			changed = true
			if _, err := f.s.SetCycleScope(ctx, []string{b, next.ID}, false); err != nil {
				t.Fatal(err)
			}
		}
		if call.Judgment == JudgmentJ6 {
			return j6Out(nil, nil, nil, nil)
		}
		return base(call)
	}
	res := f.run(t, f.input(inv))
	if res.Cycle.Rounds < 2 || res.Cycle.EndReason != CycleEndSettled {
		t.Fatalf("cycle=%+v", res.Cycle)
	}
	phase := phaseOfResult(t, res, CyclePhaseLearn)
	if phase.Skipped {
		t.Fatal("learning was skipped")
	}
	// The learning run records its challenge in the store, independent of prompt text.
	bid, _ := parseChallengeID(b)
	if err := f.s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT challenge_id FROM run WHERE kind='judgment' AND judgment='J6'`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		if !reflect.DeepEqual(ids, []int64{bid}) {
			t.Fatalf("learn ids=%v want=%d", ids, bid)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
}

// 範囲外でも観測を続けるが、その応答で生じた問いはオーナーへ渡す。
func TestCycleScopeOutsideObservationAnswerGoesToOwner(t *testing.T) {
	ctx := context.Background()
	f := newContractFixture(t)
	f.agent.Supervisor = true
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	ch := mustCreateChallenge(t, f.s, "selected")
	if _, err := f.s.SetCycleScope(ctx, []string{ch.ID}, false); err != nil {
		t.Fatal(err)
	}
	scoped, err := f.s.cycleScopedContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	router := &svRouter{}
	observe := waitingOut(&ContractRequestedAction{Kind: "observe", Decider: "any", Text: "observing"}, nil)
	f.client.queue = []ContractLaunchOutput{observe, observe}
	f.client.resumeOut = waitingOut(&ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "question"}, nil)
	in := ContractPollInput{AgentDecl: f.agent, ConnDecl: f.conn, Client: f.client, CycleID: f.cycle(t, 300), Reconcile: f.branches, Judgment: router}
	for i := 0; i < 2; i++ {
		reps, err := f.s.PollContractRuns(scoped, in)
		if err != nil || len(reps) != 1 || reps[0].Held != (i == 1) {
			t.Fatalf("round %d: reports=%+v err=%v", i, reps, err)
		}
	}
	if len(f.client.resumes) != 1 || len(router.svSeen) != 0 || f.status(t, f.cid) != StatusAwaitingHuman {
		t.Fatalf("resumes=%v SV calls=%d status=%s", f.client.resumes, len(router.svSeen), f.status(t, f.cid))
	}
	if got := f.queryString(t, "SELECT supervisor_state FROM hold"); got.Valid {
		t.Fatalf("supervisor state=%v, want NULL", got)
	}
}

// 観測の resume で統合先へ入れた実行の終わりを読んでも、範囲外なら
// 上流を読めないことによる保留をスーパーバイザー待ちにしない。
func TestCycleScopeOutsideObservationUnreadableGoesToOwner(t *testing.T) {
	ctx := context.Background()
	f := newIgLandFixture(t)
	f.agent.Supervisor = true
	f.landed(t)
	ch := mustCreateChallenge(t, f.s, "selected")
	if _, err := f.s.SetCycleScope(ctx, []string{ch.ID}, false); err != nil {
		t.Fatal(err)
	}
	scoped, err := f.s.cycleScopedContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.sql(t, "UPDATE contract_run SET upstream_unreadable_rounds = ?", upstreamUnreadableLimit-1)
	f.checks.err = errors.New("unreadable")
	observe := waitingOut(&ContractRequestedAction{Kind: "observe", Decider: "any", Text: "observing"}, nil)
	f.client.queue = []ContractLaunchOutput{observe, observe}
	f.client.resumeOut = contractOut(ContractStateSucceeded, nil, func(st *ContractStatus) { st.Artifacts = landedArts })
	in := ContractPollInput{AgentDecl: f.agent, ConnDecl: f.conn, Client: f.client, CycleID: f.cycle(t, 300), Reconcile: f.branches, Checks: f.checks, Compare: f.compare, Judgment: &svRouter{}}
	before := len(f.client.resumes)
	for i := 0; i < 2; i++ {
		reps, err := f.s.PollContractRuns(scoped, in)
		if err != nil || len(reps) != 1 || reps[0].Held != (i == 1) {
			t.Fatalf("round %d: reports=%+v err=%v", i, reps, err)
		}
	}
	if len(f.client.resumes) != before+1 {
		t.Fatalf("resumes=%v", f.client.resumes)
	}
	if got := f.text(t, "SELECT stop_kind || '/' || COALESCE(supervisor_state, 'NULL') FROM hold"); got != "upstream_unreadable/NULL" {
		t.Fatalf("hold=%q", got)
	}
	if got := f.text(t, "SELECT question FROM hold"); !strings.Contains(got, "上流を読めないラウンドが 3 回続いた") {
		t.Fatalf("question=%q", got)
	}
}

// 対象外の未作成の足す依頼だけでは、自動起動も回りの継続もしない。
func TestCycleScopeUnaddedExpandOutsideSettles(t *testing.T) {
	ctx := context.Background()
	f := newExpandFixture(t)
	f.setTaskStatus(t, "a", TaskStatusDone)
	if err := os.WriteFile(filepath.Join(f.s.Workspace(), ".flywheel", "connectors.json"), []byte(j2TestConnectorsJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	f.agent.AutoCycle = true
	selected := mustCreateChallenge(t, f.s, "selected")
	cid, _ := parseChallengeID(selected.ID)
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE challenge SET status='done' WHERE id=?", cid)
		return err
	})
	if w, err := f.s.CountRoundWork(ctx, f.agent, f.conn); err != nil || w.Stages.Plan == 0 {
		t.Fatalf("unfiltered expand work=%+v err=%v", w, err)
	}
	if got := checkStart(t, f.s, f.agent); got != CycleStartStarted {
		t.Fatalf("unfiltered automatic start=%s", got)
	}
	if _, err := f.s.SetCycleScope(ctx, []string{selected.ID}, false); err != nil {
		t.Fatal(err)
	}
	if w, err := f.s.CountRoundWork(ctx, f.agent, f.conn); err != nil || w.Startable != 0 {
		t.Fatalf("scoped work=%+v err=%v, want zero", w, err)
	}
	if w, err := f.s.CountCycleWork(ctx, f.agent, f.conn); err != nil || w.Stages.Plan != 0 {
		t.Fatalf("scoped cycle work=%+v err=%v", w, err)
	}
	if got := checkStart(t, f.s, f.agent); got != CycleStartNoWork {
		t.Fatalf("automatic start=%s", got)
	}
	cf := &cycleFixture{s: f.s, agent: f.agent, conn: f.conn, upstream: f.upstream}
	inv := mineThenPlanInvoker(t)
	res := cf.run(t, cf.input(inv))
	if res.Cycle.EndReason != CycleEndSettled || len(f.additions(t)) != 0 || len(inv.judgments()) != 0 {
		t.Fatalf("cycle=%+v additions=%v judgments=%v", res.Cycle, f.additions(t), inv.judgments())
	}
}
