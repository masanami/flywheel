package core

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func haltedCycles(t *testing.T, s *Store) []HaltedCycle {
	t.Helper()
	ov, err := s.GetOverviewFor(context.Background(), &AgentDeclaration{})
	if err != nil {
		t.Fatalf("GetOverviewFor: %v", err)
	}
	return ov.NeedsHumanHaltedCycles
}

func endedCycle(t *testing.T, s *Store, reason CycleEndReason) string {
	t.Helper()
	id := sideCycle(t, s, "", "cycle")
	if _, err := s.EndCycleWithReason(context.Background(), id, CycleResultCompleted, reason); err != nil {
		t.Fatalf("EndCycleWithReason(%s): %v", reason, err)
	}
	return id
}

func TestOverview_HaltedCycles_BudgetStalledErrorAppear(t *testing.T) {
	t.Parallel()
	for _, reason := range []CycleEndReason{CycleEndBudget, CycleEndStalled, CycleEndError} {
		s := newStoreForTest(t)
		id := endedCycle(t, s, reason)
		got := haltedCycles(t, s)
		if len(got) != 1 || got[0].CycleID != id || got[0].EndReason != reason || got[0].EndedAt.IsZero() {
			t.Errorf("%s: got %+v, want one entry for %s", reason, got, id)
		}
	}
}

func TestOverview_HaltedCycles_OtherEndsDoNotAppear(t *testing.T) {
	t.Parallel()
	for _, reason := range []CycleEndReason{CycleEndSettled, CycleEndStopped} {
		s := newStoreForTest(t)
		s.now = func() time.Time { return statusBase }
		endedCycle(t, s, reason)
		s.now = func() time.Time { return statusBase.Add(25 * time.Hour) }
		if got := haltedCycles(t, s); len(got) != 0 {
			t.Errorf("%s: got %+v, want none", reason, got)
		}
	}
	if got := haltedCycles(t, newStoreForTest(t)); len(got) != 0 {
		t.Errorf("no cycle: got %+v, want none", got)
	}
}

func TestOverview_HaltedCycles_NextCycleStartRemovesIt(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	endedCycle(t, s, CycleEndError)
	if len(haltedCycles(t, s)) != 1 {
		t.Fatal("want one before the next cycle")
	}
	next := sideCycle(t, s, "", "cycle")
	if got := haltedCycles(t, s); len(got) != 0 {
		t.Errorf("after next cycle began: got %+v, want none", got)
	}
	if _, err := s.EndCycleWithReason(context.Background(), next, CycleResultCompleted, CycleEndSettled); err != nil {
		t.Fatal(err)
	}
	if got := haltedCycles(t, s); len(got) != 0 {
		t.Errorf("after next cycle settled: got %+v, want none", got)
	}
}

func TestOverview_HaltedCycles_Delayed(t *testing.T) {
	t.Parallel()
	for _, reason := range []CycleEndReason{CycleEndRateLimited, CycleEndInterrupted} {
		t.Run(string(reason), func(t *testing.T) {
			s := newStoreForTest(t)
			now := statusBase
			s.now = func() time.Time { return now }
			id := sideCycle(t, s, "", "cycle")
			now = now.Add(time.Minute)
			ended := now
			if _, err := s.EndCycleWithReason(context.Background(), id, CycleResultCompleted, reason); err != nil {
				t.Fatal(err)
			}
			op := sideCycle(t, s, "", "run")
			if _, err := s.EndCycleWithReason(context.Background(), op, CycleResultCompleted, CycleEndError); err != nil {
				t.Fatal(err)
			}
			for _, age := range []time.Duration{0, 2*time.Hour - time.Second, 2 * time.Hour, 2*time.Hour + time.Second, 24*time.Hour - time.Second, 24 * time.Hour} {
				now = ended.Add(age)
				for _, agent := range []AgentDeclaration{
					{SupervisorDeclared: true, Supervisor: false}, {SupervisorDeclared: true, Supervisor: true},
					{Autonomy: AutonomyCautious}, {Autonomy: AutonomyStandard}, {Autonomy: AutonomyDelegated},
				} {
					ov, err := s.GetOverviewFor(context.Background(), &agent)
					if err != nil {
						t.Fatal(err)
					}
					got := ov.NeedsHumanHaltedCycles
					if age < 2*time.Hour {
						if len(got) != 0 {
							t.Fatalf("age %v: unexpected %+v", age, got)
						}
						continue
					}
					if len(got) != 1 || got[0].CycleID != id || got[0].EndReason != reason || !got[0].EndedAt.Equal(ended) {
						t.Fatalf("age %v, mode %s: got %+v, want %s at %v", age, agent.Mode(), got, id, ended)
					}
					w := ov.Waiting.HaltedCycles[id]
					if w.Since == nil || !w.Since.Equal(ended) || w.Stalled != (age >= 24*time.Hour) {
						t.Fatalf("age %v: wait %+v", age, w)
					}
				}
			}
			next := sideCycle(t, s, "", "cycle")
			if got := haltedCycles(t, s); len(got) != 0 {
				t.Fatalf("next started: %+v", got)
			}
			if _, err := s.EndCycleWithReason(context.Background(), next, CycleResultCompleted, CycleEndSettled); err != nil {
				t.Fatal(err)
			}
			if got := haltedCycles(t, s); len(got) != 0 {
				t.Fatalf("next settled: %+v", got)
			}
		})
	}
}

func TestWaitingThresholds(t *testing.T) {
	t.Parallel()
	defaults := defaultWaitingThresholds()
	want := waitingThresholds{
		supervisor: 2 * time.Hour, parentHold: 2 * time.Hour, verifying: 2 * time.Hour,
		releaseChecks: 2 * time.Hour, haltedCycle: 2 * time.Hour,
	}
	if defaults != want {
		t.Fatalf("defaults %+v, want %+v", defaults, want)
	}
	shorter := defaults
	shorter.haltedCycle = time.Hour
	s := newStoreForTest(t)
	s.now = func() time.Time { return statusBase }
	endedCycle(t, s, CycleEndRateLimited)
	ctx := context.Background()
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		for _, tc := range []struct {
			thresholds waitingThresholds
			count      int
		}{{shorter, 1}, {defaults, 0}} {
			ov, err := overviewTx(ctx, tx, &AgentDeclaration{}, statusBase.Add(time.Hour), tc.thresholds)
			if err != nil {
				return err
			}
			if got := len(ov.NeedsHumanHaltedCycles); got != tc.count {
				t.Errorf("threshold %v: got %d, want %d", tc.thresholds.haltedCycle, got, tc.count)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
