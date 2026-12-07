package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// #1484: 課題が完了確認待ちになる前の本番反映（release）は、単独の承認の ① も ② も拒む
// （完了確認の後に承認できる）。差し戻しは通す。承認の検査と approvable は同じ関数を共有する。

func assertApprovalNotYet(t *testing.T, err error) {
	t.Helper()
	var ne *ApprovalNotYetError
	if !errors.As(err, &ne) {
		t.Fatalf("err = %v, want *ApprovalNotYetError", err)
	}
	if !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("err must satisfy errors.Is(ErrVerificationRejected)")
	}
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalidTransition) {
		t.Errorf("err must not be conflict/invalid_transition")
	}
	if !strings.Contains(err.Error(), "完了確認の後に承認できます") {
		t.Errorf("message %q must state when approval becomes possible", err.Error())
	}
}

func raiseHoldFrom(t *testing.T, s *Store, cid int64, from Status) {
	t.Helper()
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE challenge SET status = ? WHERE id = ?`, string(StatusAwaitingHuman), cid); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at) VALUES (?, 'q', ?, '2026-12-02T00:00:00.000Z')`, cid, string(from))
		return err
	}); err != nil {
		t.Fatalf("raiseHoldFrom: %v", err)
	}
}

func TestOperationApproval_BeforeCompletionIsRejectedInPrepareAndExecuteButRejectionPasses(t *testing.T) {
	t.Parallel()
	f := newHeadFixture(t)
	ctx := context.Background()
	cid := mustParseChallengeID(t, f.c.ID)
	for _, st := range []Status{StatusUnclassified, StatusClassified, StatusAwaitingPlanApproval, StatusInProgress, StatusVerifying} {
		setChallengeStatus(t, f.s, cid, st)
		_, err := f.s.PrepareOperationApproval(ctx, f.relA.ID)
		assertApprovalNotYet(t, err)
		before := f.dump(t)
		// 版が古くても、完了確認の前の拒否が先（conflict にならない）。
		_, _, err = f.s.ExecuteOperationApproval(ctx, OperationApprovalRequest{
			OperationID: f.relA.ID, ExpectedVersion: 1, ExpectedChallengeVersion: 1, Decision: ApprovalDecisionApproved, HeadSHA: "h",
		}, verifiedAttestationForTest(t, f.relA.ID))
		assertApprovalNotYet(t, err)
		if f.dump(t) != before {
			t.Errorf("status %s: the store changed on a rejected approval", st)
		}
		// 差し戻しは通る。
		if _, err := f.s.PrepareOperationRejection(ctx, f.relA.ID, "r"); err != nil {
			t.Errorf("status %s: PrepareOperationRejection() error = %v, want nil", st, err)
		}
	}
}

func TestOperationApproval_FromCompletionOnwardIsNotBlocked(t *testing.T) {
	t.Parallel()
	f := newHeadFixture(t)
	ctx := context.Background()
	cid := mustParseChallengeID(t, f.c.ID)
	for _, st := range []Status{StatusAwaitingCompletionApproval, StatusDone} {
		setChallengeStatus(t, f.s, cid, st)
		if _, err := f.s.PrepareOperationApproval(ctx, f.relA.ID); err != nil {
			t.Errorf("status %s: PrepareOperationApproval() error = %v, want nil", st, err)
		}
	}
}

func TestOperationApproval_AwaitingHumanFollowsTheStatusBeforeTheHold(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	f := newHeadFixture(t)
	cid := mustParseChallengeID(t, f.c.ID)
	raiseHoldFrom(t, f.s, cid, StatusVerifying)
	_, err := f.s.PrepareOperationApproval(ctx, f.relA.ID)
	assertApprovalNotYet(t, err)
	ov, err := f.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range ov.NeedsHumanOperations {
		if o.ID == f.relA.ID && (o.Approvable() || o.ApprovalBlockedReason != ApprovalBlockedBeforeCompletion) {
			t.Errorf("検証中から保留に入った release = %+v, want before_completion", o)
		}
	}

	g := newHeadFixture(t)
	gcid := mustParseChallengeID(t, g.c.ID)
	raiseHoldFrom(t, g.s, gcid, StatusAwaitingCompletionApproval)
	if _, err := g.s.PrepareOperationApproval(ctx, g.relA.ID); err != nil {
		t.Errorf("完了確認待ちから保留に入った release: PrepareOperationApproval() error = %v, want nil", err)
	}
	ov, err = g.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range ov.NeedsHumanOperations {
		if o.ID == g.relA.ID && !o.Approvable() {
			t.Errorf("完了確認待ちから保留に入った release = %+v, want 承認できる", o)
		}
	}
}
