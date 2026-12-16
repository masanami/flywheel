package core

import (
	"bytes"
	"context"
	"database/sql"
	"reflect"
	"testing"
	"time"
)

// 最新のサイクルだけが判定対象なので、停止理由ごとに全経路を同居させる。
func TestOverviewWaitingRoutes(t *testing.T) {
	t.Parallel()
	for _, reason := range []CycleEndReason{CycleEndRateLimited, CycleEndInterrupted} {
		t.Run(string(reason), func(t *testing.T) {
			checkWaitingRoutes(t, reason)
		})
	}
}

func checkWaitingRoutes(t *testing.T, reason CycleEndReason) {
	t.Helper()
	ctx := context.Background()
	s := newStoreForTest(t)
	s.now = stalledBase
	start := stalledBase()
	// newPlanApprovalFixture が開始する個別操作の周は停止判定から除外される。
	f := &planApprovalFixture{svFixture: &svFixture{j6Fixture: newJ6FixtureOn(t, s)}}
	f.agent.Supervisor = true
	f.setMode(t, AutonomyDelegated)
	verify := createAndAdvance(t, s, StatusVerifying)
	release := createAndAdvance(t, s, StatusClassified)
	f.exec(t, `INSERT INTO operation (challenge_id,kind,summary,ref,state,created_at)
 VALUES (2,'release','s','o/r#1','approved',?)`, formatTimestamp(start))
	stuckAttempt(t, s, 1, 0, "waiting_checks", "first")
	a := createAndAdvance(t, s, StatusClassified)
	b := createAndAdvance(t, s, StatusClassified)
	insertDepEdge(t, s, 3, 4)
	insertDepEdge(t, s, 4, 3)
	sv := f.pendingHold(t, StopKindVerifyUncertain)
	plan := f.awaiting(t, "plan", paSpec(nil))
	parent := holdAsParentDirect(t, s, StatusClassified).ID
	cycleID := endedCycle(t, s, reason)

	// Export は保留の回答・supervisor_state、版、試行、サイクル、作業ログを含む全行を主キー順に返す。
	before := mustExport(t, s)
	type visible struct{ supervisor, parentHold, verifying, releaseChecks, haltedCycle bool }
	check := func(age time.Duration, limits waitingThresholds, want visible) {
		t.Helper()
		var ov *Overview
		err := s.db.Read(ctx, func(tx *sql.Tx) error {
			var err error
			ov, err = overviewTx(ctx, tx, f.agent, start.Add(age), limits)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		wait := WaitTime{Since: &start, Stalled: age >= 24*time.Hour}
		challenges := map[string]WaitTime{}
		if want.supervisor {
			challenges[sv], challenges[plan] = wait, wait
		}
		if want.parentHold {
			challenges[parent] = wait
		}
		if !reflect.DeepEqual(ov.Waiting.Challenges, challenges) || len(ov.NeedsHumanChallenges) != len(challenges) {
			t.Errorf("age=%v challenges=%+v, want %+v", age, ov.Waiting.Challenges, challenges)
		}

		var stuck []Stuck
		if want.verifying {
			stuck = append(stuck, Stuck{Reason: "verifying", ChallengeID: verify.ID, ChallengeTitle: verify.Title, WaitTime: wait})
		}
		if want.releaseChecks {
			stuck = append(stuck, Stuck{Reason: "release_checks", ChallengeID: release.ID, ChallengeTitle: release.Title,
				OperationID: "OP-1", LastExecutionDetail: "first", WaitTime: wait})
		}
		stuck = append(stuck, Stuck{Reason: "dependency_cycle", ChallengeID: a.ID, ChallengeIDs: []string{a.ID, b.ID}})
		if !reflect.DeepEqual(ov.NeedsHumanStuck, stuck) {
			t.Errorf("age=%v stuck=%+v, want %+v", age, ov.NeedsHumanStuck, stuck)
		}

		cycles := []HaltedCycle{}
		times := map[string]WaitTime{}
		if want.haltedCycle {
			cycles = append(cycles, HaltedCycle{CycleID: cycleID, EndReason: reason, EndedAt: start})
			times[cycleID] = wait
		}
		if !reflect.DeepEqual(ov.NeedsHumanHaltedCycles, cycles) || !reflect.DeepEqual(ov.Waiting.HaltedCycles, times) {
			t.Errorf("age=%v cycles=%+v times=%+v, want %+v %+v", age, ov.NeedsHumanHaltedCycles, ov.Waiting.HaltedCycles, cycles, times)
		}
		if !bytes.Equal(before, mustExport(t, s)) {
			t.Fatalf("age=%v limits=%+v: overview changed store contents", age, limits)
		}
	}

	defaults := defaultWaitingThresholds()
	const due = 2 * time.Hour
	all := visible{true, true, true, true, true}
	check(due-time.Millisecond, defaults, visible{})
	check(due, defaults, all)
	check(due+time.Millisecond, defaults, all)
	check(24*time.Hour-time.Millisecond, defaults, all)
	check(24*time.Hour, defaults, all)
	check(due-time.Millisecond, defaults, visible{})
	check(due, defaults, all)

	const later = 3 * time.Hour
	limits, want := defaults, all
	limits.supervisor, want.supervisor = later, false
	check(due, limits, want)
	limits, want = defaults, all
	limits.parentHold, want.parentHold = later, false
	check(due, limits, want)
	limits, want = defaults, all
	limits.verifying, want.verifying = later, false
	check(due, limits, want)
	limits, want = defaults, all
	limits.releaseChecks, want.releaseChecks = later, false
	check(due, limits, want)
	limits, want = defaults, all
	limits.haltedCycle, want.haltedCycle = later, false
	check(due, limits, want)
}
