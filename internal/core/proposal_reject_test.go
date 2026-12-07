package core

import (
	"context"
	"database/sql"
	"testing"
)

// 改修の提案を画面（経路 ui）から却下すると、上限に数える提案の数が減ることの試験（実ストア）。

func waitingProposalCount(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		n, err = countWaitingProposals(context.Background(), tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRejectImprovementProposal_ByUI_FreesAProposalLimitSlot(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	ctx := context.Background()
	c := createAndAdvance(t, s, StatusAwaitingPlanApproval)
	insertPlanRowForTest(t, s, c.ID, 1, "x")
	if err := s.mutateAs(ctx, "alice", ChannelCLI, VerificationNone, func(tx *sql.Tx, _ *activityRecorder) error {
		_, err := tx.ExecContext(ctx, `UPDATE challenge SET origin = ? WHERE id = ?`,
			string(ChallengeOriginImprovement), mustChallengeInternalID(t, c.ID))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := waitingProposalCount(t, s); got != 1 {
		t.Fatalf("却下の前の提案の数 = %d, want 1", got)
	}

	reason := "もう要らない"
	prev, err := s.PrepareRejection(ctx, c.ID, reason)
	if err != nil {
		t.Fatalf("PrepareRejection: %v", err)
	}
	if _, _, err := s.ExecuteApproval(ctx, ApprovalRequest{ChallengeID: c.ID, ExpectedVersion: prev.Version,
		Decision: ApprovalDecisionRejected, Reason: &reason}, uiAttestationForTest(t, c.ID)); err != nil {
		t.Fatalf("ExecuteApproval(reject, ui): %v", err)
	}
	if got := waitingProposalCount(t, s); got != 0 {
		t.Errorf("却下の後の提案の数 = %d, want 0（上限の枠から外れる）", got)
	}
}
