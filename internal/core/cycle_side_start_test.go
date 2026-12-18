package core

import (
	"context"
	"database/sql"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// AC-728a02d1: done の課題に承認済みで未実行の release だけがあるとき、実行の側の「いま始められるもの」は 1 件で、計画の側は 0 件。
func TestCountRoundWorkForSide_ApprovedReleaseOfADoneChallengeIsExecOnly(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	cid := doneChallengeForCycleWork(t, f.s)
	coretest.InsertApprovedRelease(t, f.s.workspace, int(cid), "https://github.com/o/r/pull/1", "a1b2c3", execTS(0))
	for side, want := range map[CycleSide]int{CycleSideExec: 1, CycleSidePlan: 0} {
		w, err := f.s.CountRoundWorkForSide(context.Background(), f.agent, f.conn, side)
		if err != nil || w.Startable != want {
			t.Errorf("%s: startable = %+v err=%v, want %d", side, w, err, want)
		}
	}
}

// 側ごとの数えは、側を分けない数えを取りこぼさない: 進むものがある状態は、どちらかの側にも進むものがある。
func TestCountCycleWorkForSide_CoversEveryKindOfWork(t *testing.T) {
	t.Parallel()
	for _, tc := range cycleWorkCases() {
		t.Run(tc.name, func(t *testing.T) {
			s, agent, conn, _ := tc.build(t)
			ctx := context.Background()
			all, err := s.CountCycleWork(ctx, agent, conn)
			if err != nil {
				t.Fatal(err)
			}
			idle := true
			for _, side := range []CycleSide{CycleSidePlan, CycleSideExec, CycleSideRetro} {
				w, err := s.CountCycleWorkForSide(ctx, agent, conn, side)
				if err != nil {
					t.Fatal(err)
				}
				idle = idle && w.Idle()
			}
			if idle != all.Idle() {
				t.Errorf("sides idle = %v, all = %+v", idle, all)
			}
		})
	}
}

// 自動の取り込みの確認の間隔は、取り込みの段を持つ周だけで数える（実行の側の周は、計画の側の確認を止めない）。
func TestAutoIngestDue_IgnoresExecSideCycles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fixedActor(t, "alice")
	s := newStoreForTest(t)
	sources := []SourceEntry{{ID: "src", AutoIngest: true}}
	due := func() bool {
		t.Helper()
		var got bool
		if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
			got, err = autoIngestDue(ctx, tx, sources, s.currentTime())
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, tc := range []struct {
		side CycleSide
		want bool
	}{{CycleSideExec, true}, {CycleSidePlan, false}} {
		if _, err := s.beginCyclePinned(ctx, BeginCycleInput{Trigger: "cron", BudgetUSD: 1, Exclusive: true, Side: tc.side}); err != nil {
			t.Fatal(err)
		}
		if got := due(); got != tc.want {
			t.Errorf("after a %s cycle: due = %v, want %v", tc.side, got, tc.want)
		}
	}
}
