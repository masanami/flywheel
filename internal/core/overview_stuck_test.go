package core

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func stuckStore(t *testing.T) *Store {
	t.Helper()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	s.now = stalledBase
	createAndAdvance(t, s, StatusVerifying)
	execForTest(t, s, `INSERT INTO operation (challenge_id,kind,summary,ref,state,created_at)
 VALUES (1,'release','s','o/r#1','approved',?)`, formatTimestamp(stalledBase()))
	return s
}

func stuckAttempt(t *testing.T, s *Store, op int, offset time.Duration, result, detail string) {
	t.Helper()
	at := formatTimestamp(stalledBase().Add(offset))
	execForTest(t, s, `INSERT INTO operation_execution(operation_id,started_at,ended_at,result,detail,pid,host)
 VALUES (?,?,CASE WHEN ? <> '' THEN ? END,NULLIF(?,''),?,1,'h')`, op, at, result, at, result, detail)
}

func TestOverviewStuckBoundariesAndModes(t *testing.T) {
	t.Parallel()
	s := stuckStore(t)
	stuckAttempt(t, s, 1, 0, "waiting_checks", "first")
	for _, d := range []time.Duration{2*time.Hour - time.Millisecond, 2 * time.Hour, 24*time.Hour - time.Millisecond, 24 * time.Hour, 25 * time.Hour} {
		ov := overviewAt(t, s, stalledBase().Add(d))
		got := ov.NeedsHumanStuck
		if d < 2*time.Hour {
			if len(got) != 0 {
				t.Fatalf("early: %+v", got)
			}
			continue
		}
		if len(got) != 2 || got[0].Reason != "verifying" || got[0].PRURL != "" || got[1].Reason != "release_checks" || got[1].OperationID != "OP-1" || got[1].LastExecutionDetail != "first" {
			t.Fatalf("%v: %+v", d, got)
		}
		for _, item := range got {
			if item.ChallengeID != "C-1" || item.ChallengeTitle != "t" || item.Since == nil || !item.Since.Equal(stalledBase()) || item.Stalled != (d >= 24*time.Hour) {
				t.Fatalf("%v: %+v", d, item)
			}
		}
		if len(ov.NeedsHumanChallenges) != 0 || len(ov.NeedsHumanOperations) != 0 || len(ov.ApprovedOperations) != 1 || ov.ApprovedOperations[0].State != OperationStateApproved {
			t.Fatal("unexpected challenge or approval state")
		}
		for _, agent := range []AgentDeclaration{{SupervisorDeclared: true}, {SupervisorDeclared: true, Supervisor: true}, {Autonomy: AutonomyDelegated}, {Autonomy: AutonomyStandard}, {Autonomy: AutonomyCautious}} {
			other, err := s.GetOverviewFor(context.Background(), &agent)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(other.NeedsHumanStuck, got) {
				t.Fatalf("%+v: %+v", agent, other.NeedsHumanStuck)
			}
		}
	}
	execForTest(t, s, "UPDATE challenge SET priority='P4'")
	if got := overviewAt(t, s, stalledBase().Add(25*time.Hour)).NeedsHumanStuck; len(got) != 0 {
		t.Fatalf("P4: %+v", got)
	}
}

func TestOverviewStuckVerifyingRunsAndReentry(t *testing.T) {
	t.Parallel()
	s := stuckStore(t)
	at := formatTimestamp(stalledBase())
	for i := 1; i <= 2; i++ {
		execForTest(t, s, `INSERT INTO task(challenge_id,plan_version,title,body,done_criteria,repo,operation,status,created_at,updated_at)
 VALUES (1,1,'t','b','d','r','impl','verifying',?,?)`, at, at)
		execForTest(t, s, `INSERT INTO run(task_id,challenge_id,kind,challenge_version,pid,host,heartbeat_at,started_at,max_budget_usd,budget_bucket)
 VALUES (?,1,'delegate',1,1,'h',?,?,0,'impl')`, i, at, at)
		execForTest(t, s, "UPDATE run SET result='succeeded', ended_at=? WHERE id=?", at, i)
	}
	check := func(d time.Duration, n int, url string) {
		t.Helper()
		got := overviewAt(t, s, stalledBase().Add(d)).NeedsHumanStuck
		if len(got) != n || (n > 0 && got[0].PRURL != url) {
			t.Fatalf("%v: %+v, want %d url %q", d, got, n, url)
		}
	}
	execForTest(t, s, `INSERT INTO run_artifact(run_id,kind,ref,role) VALUES
 (2,'pr','https://old',''),(1,'pr','https://new','integration'),(2,'branch','https://ignored','')`)
	execForTest(t, s, "UPDATE run SET result=NULL,ended_at=NULL WHERE id=1")
	check(3*time.Hour, 0, "")
	execForTest(t, s, "UPDATE run SET result='succeeded',ended_at=? WHERE id=1", at)
	check(3*time.Hour, 1, "https://new")
	execForTest(t, s, "INSERT INTO run_artifact(run_id,kind,ref) VALUES (2,'pr','http://bad')")
	check(3*time.Hour, 1, "")
	ctx := context.Background()
	if _, err := s.VerifyChallenge(ctx, ChannelCLI, "C-1", VerifyInput{Result: "not_met"}); err != nil {
		t.Fatal(err)
	}
	check(4*time.Hour, 0, "")
	if _, err := s.SubmitChallenge(ctx, ChannelCLI, "C-1"); err != nil {
		t.Fatal(err)
	}
	check(6*time.Hour-time.Millisecond, 0, "")
	check(6*time.Hour, 1, "")
}

func TestOverviewStuckReleaseSequence(t *testing.T) {
	t.Parallel()
	s := stuckStore(t)
	setChallengeStatus(t, s, 1, StatusInProgress)
	execForTest(t, s, `INSERT INTO operation(challenge_id,kind,summary,ref,state,created_at) VALUES
 (1,'release','s','o/r#2','approved',?),(1,'release','s','o/r#3','pending',?)`, formatTimestamp(stalledBase()), formatTimestamp(stalledBase()))
	stuckAttempt(t, s, 1, 0, "waiting_checks", "old")
	stuckAttempt(t, s, 1, time.Hour, "checks_failed", "failed")
	stuckAttempt(t, s, 2, 0, "waiting_checks", "other")
	stuckAttempt(t, s, 3, 0, "waiting_checks", "pending")
	check := func(d time.Duration, n int) {
		t.Helper()
		ov := overviewAt(t, s, stalledBase().Add(d))
		got := ov.NeedsHumanStuck
		if len(got) != n || got[n-1].OperationID != "OP-2" || got[n-1].LastExecutionDetail != "other" {
			t.Fatalf("%v: %+v", d, got)
		}
		if n == 2 && (got[0].OperationID != "OP-1" || !got[0].Since.Equal(stalledBase().Add(3*time.Hour)) || got[0].LastExecutionDetail != "latest") {
			t.Fatalf("sequence: %+v", got)
		}
		if len(ov.NeedsHumanOperations) == 0 || ov.NeedsHumanOperations[len(ov.NeedsHumanOperations)-1].ApprovalBlockedReason != ApprovalBlockedBeforeCompletion {
			t.Fatal("before_completion lost")
		}
	}
	check(3*time.Hour, 1)
	stuckAttempt(t, s, 1, 3*time.Hour, "waiting_checks", "restart")
	stuckAttempt(t, s, 1, 4*time.Hour, "", "running")
	stuckAttempt(t, s, 1, 4*time.Hour, "waiting_checks", "latest")
	check(5*time.Hour-time.Millisecond, 1)
	check(5*time.Hour, 2)
	execForTest(t, s, "UPDATE operation_execution SET ended_at=started_at,result='waiting_checks' WHERE ended_at IS NULL")
	stuckAttempt(t, s, 1, 5*time.Hour, "", "running")
	check(6*time.Hour, 2)
	execForTest(t, s, "UPDATE operation SET state='pending' WHERE id=1")
	check(6*time.Hour, 1)
}

func TestOverviewStuckDependencyCycleModesAndResolution(t *testing.T) {
	t.Parallel()
	s := depFixture(t, 10)
	insertDepEdge(t, s, 2, 10)
	insertDepEdge(t, s, 10, 3)
	insertDepEdge(t, s, 3, 2)
	insertBindingForTest(t, s, 2, "closed", "in_policy")
	execForTest(t, s, "UPDATE challenge SET priority='P4' WHERE id=10")
	want := []Stuck{{Reason: "dependency_cycle", ChallengeID: "C-2", ChallengeIDs: []string{"C-2", "C-3", "C-10"}}}
	for _, agent := range []*AgentDeclaration{nil, {SupervisorDeclared: true}, {SupervisorDeclared: true, Supervisor: true}, {Autonomy: AutonomyDelegated}, {Autonomy: AutonomyStandard}, {Autonomy: AutonomyCautious}} {
		ov, err := s.GetOverviewFor(context.Background(), agent)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(ov.NeedsHumanStuck, want) {
			t.Fatalf("%+v: stuck = %+v, want %+v", agent, ov.NeedsHumanStuck, want)
		}
	}
	if _, err := s.RemoveDependencies(context.Background(), ChannelCLI, "C-3", []string{"C-2"}); err != nil {
		t.Fatal(err)
	}
	ov, err := s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.NeedsHumanStuck) != 0 || len(ov.Discrepancies) != 1 || !reflect.DeepEqual(ov.Discrepancies[0].Kinds, []DiscrepancyKind{DiscrepancyKindUpstreamClosed}) {
		t.Fatalf("after repair: stuck = %+v, discrepancies = %+v", ov.NeedsHumanStuck, ov.Discrepancies)
	}
}

func TestOverviewStuckDependencyCyclesOnlyUnfinishedP4(t *testing.T) {
	t.Parallel()
	s := depFixture(t, 4)
	insertDepEdge(t, s, 1, 4)
	insertDepEdge(t, s, 4, 1)
	insertDepEdge(t, s, 2, 3)
	insertDepEdge(t, s, 3, 2)
	execForTest(t, s, "UPDATE challenge SET status='done' WHERE id=1")
	execForTest(t, s, "UPDATE challenge SET status='withdrawn' WHERE id=2")
	execForTest(t, s, "UPDATE challenge SET priority='P4' WHERE id IN (3,4)")
	execForTest(t, s, "UPDATE challenge SET status='awaiting_human' WHERE id=4")
	check := func(want []Stuck) {
		t.Helper()
		ov, err := s.GetOverviewFor(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(ov.NeedsHumanStuck, want) || len(ov.Discrepancies) != 4 {
			t.Fatalf("stuck = %+v, want %+v, discrepancies = %+v", ov.NeedsHumanStuck, want, ov.Discrepancies)
		}
	}
	want := []Stuck{
		{Reason: "dependency_cycle", ChallengeID: "C-1", ChallengeIDs: []string{"C-1", "C-4"}},
		{Reason: "dependency_cycle", ChallengeID: "C-2", ChallengeIDs: []string{"C-2", "C-3"}},
	}
	check(want)
	execForTest(t, s, "UPDATE challenge SET status='withdrawn' WHERE id=4")
	check(want[1:])
	execForTest(t, s, "UPDATE challenge SET status='done' WHERE id=3")
	check(nil)
}
