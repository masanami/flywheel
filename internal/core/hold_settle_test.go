package core

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"
)

// answeredHoldForTest は課題 cid に、回答済みで閉じていない保留を 1 件足す（回答・回答者・回答の時刻を持つ）。
func answeredHoldForTest(t *testing.T, s *Store, cid int64) {
	t.Helper()
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, answer, answered_at, answered_by)
			VALUES (?, 'q', 'in_progress', '2026-12-01T00:00:00.000Z', 'a', '2026-12-01T01:00:00.000Z', 'alice')`, cid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func assertHoldClosedKeepingAnswer(t *testing.T, s *Store, id string) {
	t.Helper()
	d, err := s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Holds) != 1 {
		t.Fatalf("holds = %+v, want 1", d.Holds)
	}
	h := d.Holds[0]
	if h.ClosedAt == nil || h.ClosedReason != holdClosedReasonSettled {
		t.Errorf("closed_at=%v closed_reason=%q, want closed with reason %q", h.ClosedAt, h.ClosedReason, holdClosedReasonSettled)
	}
	if h.Answer == nil || *h.Answer != "a" || h.AnsweredBy == nil || *h.AnsweredBy != "alice" || h.AnsweredAt == nil {
		t.Errorf("answer history was changed: %+v", h)
	}
}

func TestExecuteApproval_Completion_ClosesAnsweredHoldWithReasonAndKeepsHistory(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusAwaitingCompletionApproval)
	cid, _ := parseChallengeID(c.ID)
	answeredHoldForTest(t, s, cid)

	prev, err := s.PrepareApproval(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	c2, _, err := s.ExecuteApproval(context.Background(), ApprovalRequest{
		ChallengeID: c.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved, ReleaseHeads: headsForAll(prev),
	}, verifiedAttestationForTest(t, c.ID))
	if err != nil {
		t.Fatal(err)
	}
	if c2.Status != StatusDone {
		t.Fatalf("status = %q, want done", c2.Status)
	}
	assertHoldClosedKeepingAnswer(t, s, c.ID)
}

func TestWithdraw_ClosesAnsweredHoldFromAnyStatusWithReason(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusClassified)
	cid, _ := parseChallengeID(c.ID)
	answeredHoldForTest(t, s, cid)

	if _, err := withdrawForTest(t, s, c.ID, "r"); err != nil {
		t.Fatal(err)
	}
	assertHoldClosedKeepingAnswer(t, s, c.ID)
}

func TestReadCycleStatus_ReapsOrphanCycleOnlyWhenNoProcessIsAlive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStoreForTest(t)
	old := time.Now().Add(-48 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	var orphan, fresh int64
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		r, err := tx.Exec(`INSERT INTO cycle (trigger, started_at, budget_usd) VALUES ('release', ?, 1)`, old)
		if err != nil {
			return err
		}
		orphan, _ = r.LastInsertId()
		r, err = tx.Exec(`INSERT INTO cycle (trigger, started_at, budget_usd) VALUES ('release', ?, 1)`, formatTimestamp(time.Now()))
		if err != nil {
			return err
		}
		fresh, _ = r.LastInsertId()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadCycleStatus(ctx); err != nil {
		t.Fatal(err)
	}
	var endedOld, endedFresh, result, reason sql.NullString
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT ended_at, result, end_reason FROM cycle WHERE id = ?`, orphan).Scan(&endedOld, &result, &reason); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT ended_at FROM cycle WHERE id = ?`, fresh).Scan(&endedFresh)
	}); err != nil {
		t.Fatal(err)
	}
	if !endedOld.Valid || result.String != string(CycleResultInterrupted) || reason.String != string(CycleEndInterrupted) {
		t.Errorf("orphan: ended=%v result=%q reason=%q, want interrupted", endedOld, result.String, reason.String)
	}
	if endedFresh.Valid {
		t.Errorf("fresh cycle was closed")
	}
}

func TestReapOrphanCycles_KeepsCycleWhileAnOperationExecutionProcessIsAlive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	old := time.Now().Add(-48 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	// 生きているプロセス（この試験自身）の試行があれば閉じない。
	c := createAndAdvance(t, s, StatusDone)
	cid, _ := parseChallengeID(c.ID)
	host, _ := os.Hostname()
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO cycle (trigger, started_at, budget_usd) VALUES ('op exec', ?, 1)`, old); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO operation (challenge_id, kind, summary, state, created_at) VALUES (?, 'release', 's', 'approved', ?)`, cid, old); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO operation_execution (operation_id, started_at, pid, host) VALUES (last_insert_rowid(), ?, ?, ?)`, old, int64(os.Getpid()), host)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadCycleStatus(ctx); err != nil {
		t.Fatal(err)
	}
	var ended sql.NullString
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT ended_at FROM cycle ORDER BY id DESC LIMIT 1`).Scan(&ended)
	}); err != nil {
		t.Fatal(err)
	}
	if ended.Valid {
		t.Error("cycle was closed while a live operation execution exists")
	}
}

func TestWithdraw_ClosesHoldsFromInProgressToo(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusInProgress)
	cid, _ := parseChallengeID(c.ID)
	answeredHoldForTest(t, s, cid)

	if _, err := withdrawForTest(t, s, c.ID, "r"); err != nil {
		t.Fatal(err)
	}
	assertHoldClosedKeepingAnswer(t, s, c.ID)
}

func TestPrepareWithdraw_ListsEveryHoldItWillClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusInProgress)
	cid, _ := parseChallengeID(c.ID)
	answeredHoldForTest(t, s, cid)
	answeredHoldForTest(t, s, cid)
	if _, err := s.HoldChallenge(ctx, ChannelCLI, c.ID, HoldInput{Question: "open?"}); err != nil {
		t.Fatal(err)
	}

	p, err := s.PrepareWithdraw(ctx, c.ID, "r")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ClosedHolds) != 3 {
		t.Fatalf("ClosedHolds = %+v, want 3", p.ClosedHolds)
	}
	if !p.ClosedHolds[0].Answered || !p.ClosedHolds[1].Answered || p.ClosedHolds[2].Answered || p.ClosedHolds[2].Question != "open?" {
		t.Errorf("ClosedHolds = %+v, want two answered then the open one", p.ClosedHolds)
	}
}
