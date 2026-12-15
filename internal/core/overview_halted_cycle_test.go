package core

import (
	"context"
	"testing"
)

// 止まったサイクル（S3）: いちばん新しいサイクルが budget・stalled・error で終わっているときだけ、人の一覧に 1 件返る。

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
	for _, reason := range []CycleEndReason{CycleEndRateLimited, CycleEndInterrupted, CycleEndSettled, CycleEndStopped} {
		s := newStoreForTest(t)
		endedCycle(t, s, reason)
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
