package core

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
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
