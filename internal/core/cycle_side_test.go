package core

// このファイルは、課題の受け持ちの側（ChallengeSide。docs/features/core-redesign.md §側と、課題の受け持ち）を、
// 実ストアで検証する。承認・差し戻し・回答は、本番の操作で記録する。

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

type sideFixture struct {
	s  *Store
	id string
}

// newSideFixture は未分類の課題を 1 件持つストアを作る。時計は呼ぶたびに 1 秒進む（記録の順を時刻で決められるようにする）。
func newSideFixture(t *testing.T) *sideFixture {
	t.Helper()
	fixedActor(t, "alice")
	s := newStoreForTest(t)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { now = now.Add(time.Second); return now }
	c, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "t"})
	if err != nil {
		t.Fatalf("CreateChallenge: %v", err)
	}
	return &sideFixture{s: s, id: c.ID}
}

func (f *sideFixture) classify(t *testing.T) {
	t.Helper()
	if _, err := f.s.ClassifyChallenge(context.Background(), ChannelCLI, f.id, ClassifyInput{Priority: "P1"}); err != nil {
		t.Fatalf("ClassifyChallenge: %v", err)
	}
}

func (f *sideFixture) plan(t *testing.T) {
	t.Helper()
	if _, _, err := f.s.PlanChallenge(context.Background(), ChannelCLI, f.id, PlanInput{Body: "plan"}); err != nil {
		t.Fatalf("PlanChallenge: %v", err)
	}
}

func (f *sideFixture) approve(t *testing.T) {
	t.Helper()
	if err := approvePlanForTest(t, f.s, f.id, verifiedAttestationForTest(t, f.id)); err != nil {
		t.Fatalf("approve: %v", err)
	}
}

func (f *sideFixture) inProgress(t *testing.T) {
	t.Helper()
	f.classify(t)
	f.plan(t)
	f.approve(t)
}

func (f *sideFixture) hold(t *testing.T) {
	t.Helper()
	if _, err := f.s.HoldChallenge(context.Background(), ChannelCLI, f.id, HoldInput{Question: "Q"}); err != nil {
		t.Fatalf("HoldChallenge: %v", err)
	}
}

func (f *sideFixture) answer(t *testing.T, replan bool) {
	t.Helper()
	ctx := context.Background()
	prev, err := f.s.PrepareAnswerHold(ctx, f.id, "", "A", "", false)
	if err != nil {
		t.Fatalf("PrepareAnswerHold: %v", err)
	}
	if _, _, err := f.s.ExecuteAnswer(ctx, AnswerRequest{ChallengeID: f.id, ExpectedVersion: prev.Version, Answer: "A", Replan: replan},
		relayedAttestation(t, f.id, "sess", "quote")); err != nil {
		t.Fatalf("ExecuteAnswer: %v", err)
	}
}

func (f *sideFixture) setStatus(t *testing.T, st Status) {
	t.Helper()
	cid, _ := parseChallengeID(f.id)
	setChallengeStatus(t, f.s, cid, st)
}

func assertSide(t *testing.T, s *Store, id string, want CycleSide) {
	t.Helper()
	got, err := s.ChallengeSide(context.Background(), id)
	if err != nil {
		t.Fatalf("ChallengeSide(%s): %v", id, err)
	}
	if got != want {
		t.Errorf("ChallengeSide(%s) = %q, want %q", id, got, want)
	}
}

func TestChallengeSide_BeforePlanApprovalIsPlan(t *testing.T) {
	t.Parallel()
	f := newSideFixture(t)
	assertSide(t, f.s, f.id, CycleSidePlan) // unclassified
	f.classify(t)
	assertSide(t, f.s, f.id, CycleSidePlan) // classified
	f.plan(t)
	assertSide(t, f.s, f.id, CycleSidePlan) // awaiting_plan_approval
}

func TestChallengeSide_ApprovedPlanIsExec(t *testing.T) {
	t.Parallel()
	for _, st := range []Status{StatusInProgress, StatusVerifying, StatusAwaitingCompletionApproval} {
		t.Run(string(st), func(t *testing.T) {
			f := newSideFixture(t)
			f.inProgress(t)
			f.setStatus(t, st)
			assertSide(t, f.s, f.id, CycleSideExec)
		})
	}
}

func TestChallengeSide_DoneAndWithdrawnAreNone(t *testing.T) {
	t.Parallel()
	for _, st := range []Status{StatusDone, StatusWithdrawn} {
		t.Run(string(st), func(t *testing.T) {
			f := newSideFixture(t)
			f.inProgress(t)
			f.setStatus(t, st)
			assertSide(t, f.s, f.id, CycleSideNone)
		})
	}
}

func TestChallengeSide_ReplanAnswerGoesBackToPlanUntilTheNewVersionIsApproved(t *testing.T) {
	t.Parallel()
	f := newSideFixture(t)
	f.inProgress(t)
	f.hold(t)
	f.answer(t, true)
	assertSide(t, f.s, f.id, CycleSidePlan) // --replan の回答の後
	f.plan(t)
	// 前の版に承認があり、最新の版に承認が無い。状態だけで決まる分岐を通らないよう、進行中へ置いて確かめる。
	f.setStatus(t, StatusInProgress)
	assertSide(t, f.s, f.id, CycleSidePlan)
	f.setStatus(t, StatusAwaitingPlanApproval)
	f.approve(t)
	assertSide(t, f.s, f.id, CycleSideExec) // 新しい版の承認
	// 最新の版の承認より前の作り直しの回答だけが残る状態で、進行中以外の実行の側の状態でも exec。
	f.setStatus(t, StatusVerifying)
	assertSide(t, f.s, f.id, CycleSideExec)
}

// assertReplanAnswerIsPlan は、作り直しの回答の後の課題を、記録の順の判定で plan になることまで確かめる
// （回答で戻る classified は状態だけで plan になるので、進行中へ置いて読み、戻す）。
func (f *sideFixture) assertReplanAnswerIsPlan(t *testing.T) {
	t.Helper()
	f.setStatus(t, StatusInProgress)
	assertSide(t, f.s, f.id, CycleSidePlan)
	f.setStatus(t, StatusClassified)
}

// 判定は記録の順で行う。時計が巻き戻っても、後から記録したものが後。
func TestChallengeSide_ClockGoingBackwardsDoesNotChangeTheRecordOrder(t *testing.T) {
	t.Parallel()
	f := newSideFixture(t)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	f.s.now = func() time.Time { now = now.Add(-time.Second); return now }
	f.inProgress(t)
	f.hold(t)
	f.answer(t, true)
	f.assertReplanAnswerIsPlan(t) // 承認より後に記録した回答（時刻は承認より前）
	f.plan(t)
	now = now.Add(-time.Hour)
	f.approve(t)
	assertSide(t, f.s, f.id, CycleSideExec) // 回答より後に記録した承認（時刻は回答より前）
}

// 時刻が同じ（ミリ秒の中で続けて記録した）ときは、記録の順で決める。
func TestChallengeSide_SameTimestampIsDecidedByTheRecordOrder(t *testing.T) {
	t.Parallel()
	f := newSideFixture(t)
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	f.s.now = func() time.Time { return at }
	f.inProgress(t)
	f.hold(t)
	f.answer(t, true)
	f.assertReplanAnswerIsPlan(t) // 承認の後に記録した作り直しの回答
	f.plan(t)
	f.approve(t)
	assertSide(t, f.s, f.id, CycleSideExec) // 作り直しの回答の後に記録した承認
}

func TestChallengeSide_PlanRejectionAfterTheApprovalIsPlan(t *testing.T) {
	t.Parallel()
	f := newSideFixture(t)
	f.inProgress(t)
	// 承認した版のまま計画の承認待ちに戻して差し戻す（差し戻しの記録を、本番の操作で残す）。
	f.setStatus(t, StatusAwaitingPlanApproval)
	ctx := context.Background()
	reason := "やり直し"
	prev, err := f.s.PrepareRejection(ctx, f.id, reason)
	if err != nil {
		t.Fatalf("PrepareRejection: %v", err)
	}
	if _, _, err := f.s.ExecuteApproval(ctx, ApprovalRequest{ChallengeID: f.id, ExpectedVersion: prev.Version, Decision: ApprovalDecisionRejected, Reason: &reason},
		verifiedAttestationForTest(t, f.id)); err != nil {
		t.Fatalf("reject: %v", err)
	}
	// 状態が classified であることではなく、差し戻しの記録で plan になることを確かめる。
	f.setStatus(t, StatusInProgress)
	assertSide(t, f.s, f.id, CycleSidePlan)
}

func TestChallengeSide_HoldFollowsTheApprovedPlan(t *testing.T) {
	t.Parallel()
	t.Run("承認済みの計画が無い", func(t *testing.T) {
		f := newSideFixture(t)
		f.classify(t)
		f.hold(t)
		assertSide(t, f.s, f.id, CycleSidePlan)
	})
	t.Run("承認済みの計画がある", func(t *testing.T) {
		f := newSideFixture(t)
		f.inProgress(t)
		f.hold(t)
		assertSide(t, f.s, f.id, CycleSideExec)
		f.answer(t, false)
		assertSide(t, f.s, f.id, CycleSideExec)
	})
}

func TestChallengeSide_ReplanOptionAnswerIsPlan(t *testing.T) {
	t.Parallel()
	f, _ := failedFlowRun(t)
	assertSide(t, f.s, f.cid, CycleSideExec)
	f.answerOption(t, "replan", "分け直す")
	assertSide(t, f.s, f.cid, CycleSidePlan)
	// 状態によらず、選択肢 replan の回答の記録で plan になる。
	cid, _ := parseChallengeID(f.cid)
	setChallengeStatus(t, f.s, cid, StatusInProgress)
	assertSide(t, f.s, f.cid, CycleSidePlan)
}

// 統合先を使う課題の完了の差し戻しは、承認済みの版のまま classified へ戻る。計画を作り直す側が受け持つ。
func TestChallengeSide_ClassifiedWithAnApprovedVersionIsPlan(t *testing.T) {
	t.Parallel()
	f := newSideFixture(t)
	f.inProgress(t)
	f.setStatus(t, StatusClassified)
	assertSide(t, f.s, f.id, CycleSidePlan)
}

func TestChallengeSide_UnknownChallengeIsNotFound(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	for _, id := range []string{"C-999", "nope"} {
		if _, err := s.ChallengeSide(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("ChallengeSide(%q) err = %v, want ErrNotFound", id, err)
		}
	}
}

// 側を決める読み取りは、何も書かない。
func TestChallengeSide_DoesNotWrite(t *testing.T) {
	t.Parallel()
	f := newSideFixture(t)
	f.inProgress(t)
	count := func() (n int) {
		if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
			return tx.QueryRow(`SELECT COUNT(*) FROM activity`).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	assertSide(t, f.s, f.id, CycleSideExec)
	if after := count(); after != before {
		t.Errorf("activity rows %d -> %d", before, after)
	}
}
