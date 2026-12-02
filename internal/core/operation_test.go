package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

// --- CreateOperation (`op add`) ---

func TestCreateOperation_RegistersPendingOperationAndReturnsID(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	ref := "https://example.com/pr/1"

	op, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{
		ChallengeID: c.ID, Kind: "release", Summary: "ship it", Ref: &ref,
	})
	if err != nil {
		t.Fatalf("CreateOperation() error = %v", err)
	}
	if op.ID != "OP-1" {
		t.Errorf("ID = %q, want OP-1", op.ID)
	}
	if op.ChallengeID != c.ID || op.Kind != OperationKindRelease || op.Summary != "ship it" {
		t.Errorf("operation = %+v, unexpected fields", op)
	}
	if op.Ref == nil || *op.Ref != ref {
		t.Errorf("Ref = %v, want %q", op.Ref, ref)
	}
	if op.State != "pending" {
		t.Errorf("State = %q, want pending", op.State)
	}
	if op.Version != 1 {
		t.Errorf("Version = %d, want 1", op.Version)
	}
}

// AC: 続けて登録した不可逆操作の ID は課題をまたいで作成順に単調増加する。
func TestCreateOperation_IDsAreMonotonicAcrossChallenges(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c1 := createAndAdvance(t, s, StatusUnclassified)
	c2 := createAndAdvance(t, s, StatusUnclassified)

	op1, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: c1.ID, Kind: "release", Summary: "a"})
	if err != nil {
		t.Fatalf("CreateOperation() 1 error = %v", err)
	}
	op2, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: c2.ID, Kind: "delete", Summary: "b"})
	if err != nil {
		t.Fatalf("CreateOperation() 2 error = %v", err)
	}
	if op1.ID != "OP-1" || op2.ID != "OP-2" {
		t.Errorf("IDs = %s, %s, want OP-1, OP-2", op1.ID, op2.ID)
	}
}

// op add はその課題の版を1増やす（親要件チケット #4 §アーキテクチャ決定）。
func TestCreateOperation_BumpsChallengeVersion(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified) // version=1

	if _, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: c.ID, Kind: "other", Summary: "x"}); err != nil {
		t.Fatalf("CreateOperation() error = %v", err)
	}

	detail, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatalf("GetChallenge() error = %v", err)
	}
	if detail.Version != 2 {
		t.Errorf("Version = %d, want 2", detail.Version)
	}
	if len(detail.Operations) != 1 || detail.Operations[0].ID != "OP-1" {
		t.Errorf("Operations = %+v, want 1 entry OP-1", detail.Operations)
	}
}

// S2（Issue #39）: op add は課題の版を上げるので、不可逆操作自身の
// entity="operation" のエントリに加え、entity="challenge" のエントリも
// 同じトランザクションで作業ログへ残す（log <C-ID> で課題のエントリの
// version が飛ばないようにするため）。
func TestCreateOperation_RecordsChallengeEntityActivityEntry(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified) // version=1

	op, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: c.ID, Kind: "release", Summary: "x"})
	if err != nil {
		t.Fatalf("CreateOperation() error = %v", err)
	}

	acts := activitiesFor(t, s, c.ID)
	var found *Activity
	for i := range acts {
		if acts[i].Entity == "challenge" && acts[i].Action == "op_add" {
			found = &acts[i]
		}
	}
	if found == nil {
		t.Fatalf("no entity=challenge op_add activity entry found: %+v", acts)
	}
	if found.EntityID != c.ID {
		t.Errorf("EntityID = %q, want %q", found.EntityID, c.ID)
	}
	if found.Before != nil {
		t.Errorf("Before = %s, want null", found.Before)
	}
	var after map[string]any
	if err := json.Unmarshal(found.After, &after); err != nil {
		t.Fatalf("unmarshal After: %v", err)
	}
	if after["version"] != float64(2) {
		t.Errorf("After[version] = %v, want 2", after["version"])
	}
	if after["operation_id"] != op.ID {
		t.Errorf("After[operation_id] = %v, want %q", after["operation_id"], op.ID)
	}
}

func TestCreateOperation_InvalidKindIsValidationError(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)

	_, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: c.ID, Kind: "bogus", Summary: "x"})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
}

func TestCreateOperation_EmptySummaryIsValidationError(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)

	for _, summary := range []string{"", "   ", "\t\n"} {
		_, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: c.ID, Kind: "release", Summary: summary})
		if !errors.Is(err, ErrValidation) {
			t.Errorf("summary=%q: err = %v, want ErrValidation", summary, err)
		}
	}
}

func TestCreateOperation_NotFoundForMissingOrMalformedChallengeID(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")

	for _, id := range []string{"C-999", "OP-1", "foo"} {
		_, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: id, Kind: "release", Summary: "x"})
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("id=%q: err = %v, want ErrNotFound", id, err)
		}
	}
}

func TestCreateOperation_DoneChallengeIsTerminalState(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusDone)

	_, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: c.ID, Kind: "release", Summary: "x"})
	if !errors.Is(err, ErrTerminalState) {
		t.Fatalf("err = %v, want ErrTerminalState", err)
	}

	detail, getErr := s.GetChallenge(context.Background(), c.ID)
	if getErr != nil {
		t.Fatalf("GetChallenge() error = %v", getErr)
	}
	if len(detail.Operations) != 0 {
		t.Errorf("Operations = %+v, want none (rejected op add must not register)", detail.Operations)
	}
}

// --- PrepareOperationApproval / PrepareOperationRejection ---

func createPendingOperation(t *testing.T, s *Store, challengeID string, kind string) *IrreversibleOperation {
	t.Helper()
	op, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: challengeID, Kind: kind, Summary: "s"})
	if err != nil {
		t.Fatalf("CreateOperation() error = %v", err)
	}
	if kind == "release" {
		// release は課題が完了確認待ちになってから承認できる（#1484）。承認の試験のために状態だけ進める（版は変えない）。
		setChallengeStatus(t, s, mustParseChallengeID(t, challengeID), StatusAwaitingCompletionApproval)
	}
	return op
}

func TestPrepareOperationApproval_ReturnsPreviewFields(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	ref := "r"
	op, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: c.ID, Kind: "delete", Summary: "remove x", Ref: &ref})
	if err != nil {
		t.Fatalf("CreateOperation() error = %v", err)
	}

	prev, err := s.PrepareOperationApproval(context.Background(), op.ID)
	if err != nil {
		t.Fatalf("PrepareOperationApproval() error = %v", err)
	}
	if prev.OperationID != op.ID || prev.Kind != OperationKindDelete || prev.Summary != "remove x" {
		t.Errorf("preview = %+v, unexpected", prev)
	}
	if prev.Ref == nil || *prev.Ref != ref {
		t.Errorf("Ref = %v, want %q", prev.Ref, ref)
	}
	if prev.ChallengeID != c.ID || prev.ChallengeTitle != c.Title || prev.ChallengeStatus != c.Status {
		t.Errorf("preview challenge fields = %+v, want %s/%s/%s", prev, c.ID, c.Title, c.Status)
	}
	if prev.Version != 1 {
		t.Errorf("Version = %d, want 1", prev.Version)
	}
}

func TestPrepareOperationApproval_NotFoundForMissingOrMalformedID(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	for _, id := range []string{"OP-999", "C-1", "foo"} {
		_, err := s.PrepareOperationApproval(context.Background(), id)
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("id=%q: err = %v, want ErrNotFound", id, err)
		}
	}
}

func TestPrepareOperationApproval_AlreadyDecidedIsInvalidTransition(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "release")

	prev, err := s.PrepareOperationApproval(context.Background(), op.ID)
	if err != nil {
		t.Fatalf("PrepareOperationApproval() error = %v", err)
	}
	att := verifiedAttestationForTest(t, op.ID)
	if _, _, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved, HeadSHA: "head1",
	}, att); err != nil {
		t.Fatalf("ExecuteOperationApproval() error = %v", err)
	}

	_, err = s.PrepareOperationApproval(context.Background(), op.ID)
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("err = %v, want ErrInvalidTransition (already approved)", err)
	}
}

func TestPrepareOperationRejection_EmptyReasonIsValidationErrorBeforeTouchingStore(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "release")

	for _, reason := range []string{"", "   ", "\t\n"} {
		_, err := s.PrepareOperationRejection(context.Background(), op.ID, reason)
		if !errors.Is(err, ErrValidation) {
			t.Errorf("reason=%q: err = %v, want ErrValidation", reason, err)
		}
	}
}

// --- ExecuteOperationApproval ---

func TestExecuteOperationApproval_ApprovedRecordsApprovalAndBumpsChallengeVersion(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified) // version=1
	op := createPendingOperation(t, s, c.ID, "release")

	beforeDetail, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatalf("GetChallenge() error = %v", err)
	}
	// create=1 -> op add=2.
	if beforeDetail.Version != 2 {
		t.Fatalf("precondition: challenge version = %d, want 2", beforeDetail.Version)
	}

	prev, err := s.PrepareOperationApproval(context.Background(), op.ID)
	if err != nil {
		t.Fatalf("PrepareOperationApproval() error = %v", err)
	}
	att := verifiedAttestationForTest(t, op.ID)
	opOut, approval, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved, HeadSHA: "head1",
	}, att)
	if err != nil {
		t.Fatalf("ExecuteOperationApproval() error = %v", err)
	}
	if opOut.State != "approved" || opOut.Version != 2 {
		t.Errorf("operation = %+v, want state=approved version=2", opOut)
	}
	if approval.Kind != ApprovalKindRelease || approval.Decision != ApprovalDecisionApproved {
		t.Errorf("approval = %+v, want kind=release decision=approved", approval)
	}
	if approval.OperationID == nil || *approval.OperationID != op.ID {
		t.Errorf("approval.OperationID = %v, want %q", approval.OperationID, op.ID)
	}
	if approval.Actor != "alice" || approval.Channel != string(ChannelCLI) || approval.Verification != string(VerificationTTYConfirm) {
		t.Errorf("approval actor/channel/verification = %+v, unexpected", approval)
	}

	afterDetail, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatalf("GetChallenge() error = %v", err)
	}
	if afterDetail.Version != 3 {
		t.Errorf("challenge version after approval = %d, want 3 (op add bumped to 2, approval bumps to 3)", afterDetail.Version)
	}
}

// S2（Issue #39）: approve <OP-ID> も課題の版を上げるので、entity="operation"
// のエントリに加え entity="challenge" のエントリ（action=op_approve）も残す。
func TestExecuteOperationApproval_ApprovedRecordsChallengeEntityActivityEntry(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "release") // challenge version: 1 -> 2

	prev, err := s.PrepareOperationApproval(context.Background(), op.ID)
	if err != nil {
		t.Fatalf("PrepareOperationApproval() error = %v", err)
	}
	att := verifiedAttestationForTest(t, op.ID)
	if _, _, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved, HeadSHA: "head1",
	}, att); err != nil {
		t.Fatalf("ExecuteOperationApproval() error = %v", err)
	}

	acts := activitiesFor(t, s, c.ID)
	var found *Activity
	for i := range acts {
		if acts[i].Entity == "challenge" && acts[i].Action == "op_approve" {
			found = &acts[i]
		}
	}
	if found == nil {
		t.Fatalf("no entity=challenge op_approve activity entry found: %+v", acts)
	}
	if found.Before != nil {
		t.Errorf("Before = %s, want null", found.Before)
	}
	var after map[string]any
	if err := json.Unmarshal(found.After, &after); err != nil {
		t.Fatalf("unmarshal After: %v", err)
	}
	if after["version"] != float64(3) {
		t.Errorf("After[version] = %v, want 3 (create=1 -> op add=2 -> approve=3)", after["version"])
	}
	if after["operation_id"] != op.ID {
		t.Errorf("After[operation_id] = %v, want %q", after["operation_id"], op.ID)
	}
}

// S2（Issue #39）: reject <OP-ID> も同様に entity="challenge" のエントリ
// （action=op_reject）を残す。
func TestExecuteOperationApproval_RejectedRecordsChallengeEntityActivityEntry(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "external_send")

	prev, err := s.PrepareOperationRejection(context.Background(), op.ID, "not ready")
	if err != nil {
		t.Fatalf("PrepareOperationRejection() error = %v", err)
	}
	att := verifiedAttestationForTest(t, op.ID)
	reason := "not ready"
	if _, _, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionRejected, Reason: &reason,
	}, att); err != nil {
		t.Fatalf("ExecuteOperationApproval() error = %v", err)
	}

	acts := activitiesFor(t, s, c.ID)
	var found *Activity
	for i := range acts {
		if acts[i].Entity == "challenge" && acts[i].Action == "op_reject" {
			found = &acts[i]
		}
	}
	if found == nil {
		t.Fatalf("no entity=challenge op_reject activity entry found: %+v", acts)
	}
	if found.Before != nil {
		t.Errorf("Before = %s, want null", found.Before)
	}
	var after map[string]any
	if err := json.Unmarshal(found.After, &after); err != nil {
		t.Fatalf("unmarshal After: %v", err)
	}
	if after["version"] != float64(3) {
		t.Errorf("After[version] = %v, want 3", after["version"])
	}
	if after["operation_id"] != op.ID {
		t.Errorf("After[operation_id] = %v, want %q", after["operation_id"], op.ID)
	}
}

func TestExecuteOperationApproval_RejectedRecordsReason(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "external_send")

	prev, err := s.PrepareOperationRejection(context.Background(), op.ID, "not ready")
	if err != nil {
		t.Fatalf("PrepareOperationRejection() error = %v", err)
	}
	att := verifiedAttestationForTest(t, op.ID)
	reason := "not ready"
	opOut, approval, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionRejected, Reason: &reason,
	}, att)
	if err != nil {
		t.Fatalf("ExecuteOperationApproval() error = %v", err)
	}
	if opOut.State != "rejected" {
		t.Errorf("State = %q, want rejected", opOut.State)
	}
	if approval.Reason == nil || *approval.Reason != "not ready" {
		t.Errorf("Reason = %v, want %q", approval.Reason, "not ready")
	}
}

// AC: 課題が完了した後でも、残った未承認の release を単独に承認できる（保留した本番反映のため）。
func TestExecuteOperationApproval_WorksAfterChallengeIsDone(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "release")
	setChallengeStatus(t, s, mustParseChallengeID(t, c.ID), StatusDone)

	prev, err := s.PrepareOperationApproval(context.Background(), op.ID)
	if err != nil {
		t.Fatalf("PrepareOperationApproval() error = %v", err)
	}
	att := verifiedAttestationForTest(t, op.ID)
	opOut, _, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved, HeadSHA: "head1",
	}, att)
	if err != nil {
		t.Fatalf("ExecuteOperationApproval() error = %v", err)
	}
	if opOut.State != "approved" {
		t.Errorf("State = %q, want approved", opOut.State)
	}
}

func TestExecuteOperationApproval_VersionMismatchIsConflict(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "release")

	prev, err := s.PrepareOperationApproval(context.Background(), op.ID)
	if err != nil {
		t.Fatalf("PrepareOperationApproval() error = %v", err)
	}

	// ① の後に操作の版が進んだ（pending のまま）場合、古い版のままの ② は conflict。
	// 別プロセスが先に承認・差し戻した場合は pending でなくなるため invalid_transition
	// （判定の順は 存在 → pending → merged_unapproved → 版）。
	att := verifiedAttestationForTest(t, op.ID)
	_, _, err = s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version + 1, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved, HeadSHA: "head1",
	}, att)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}

	if _, _, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved, HeadSHA: "head1",
	}, verifiedAttestationForTest(t, op.ID)); err != nil {
		t.Fatalf("first ExecuteOperationApproval() error = %v", err)
	}
	_, _, err = s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved, HeadSHA: "head1",
	}, verifiedAttestationForTest(t, op.ID))
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("err = %v, want ErrInvalidTransition for an already-decided operation", err)
	}
}

// TestExecuteOperationApproval_ChallengeChangedIsConflict は、①②の間に
// 「課題だけ」が変わった場合の conflict を固定する（self-review 指摘: 上の
// テストは不可逆操作の版と課題の版を同時に古くするため、operation.version の
// 比較で先に conflict になり、課題側の比較へ到達していなかった）。要約は
// 課題の ID・タイトル・状態も見せるため、その前提が崩れたまま本番反映の承認を
// 成立させてはならない（仕様 §承認の conflict 条項）。
func TestExecuteOperationApproval_ChallengeChangedIsConflict(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "release")

	prev, err := s.PrepareOperationApproval(context.Background(), op.ID)
	if err != nil {
		t.Fatalf("PrepareOperationApproval() error = %v", err)
	}

	// 別プロセスが課題だけを変える（不可逆操作の版は変わらない）。
	newTitle := "retitled while the summary was on screen"
	if _, err := s.EditChallenge(context.Background(), ChannelCLI, c.ID, EditInput{Title: &newTitle}); err != nil {
		t.Fatalf("EditChallenge() error = %v", err)
	}

	att := verifiedAttestationForTest(t, op.ID)
	_, _, err = s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved, HeadSHA: "head1",
	}, att)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}

	// 不可逆操作は未承認のまま（承認が成立していない）。
	detail, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatalf("GetChallenge() error = %v", err)
	}
	var found *IrreversibleOperation
	for i, o := range detail.Operations {
		if o.ID == op.ID {
			found = &detail.Operations[i]
		}
	}
	if found == nil {
		t.Fatalf("operation %s not found in %+v", op.ID, detail.Operations)
	}
	if found.State != OperationStatePending {
		t.Errorf("operation %s state = %q, want pending (conflict must not approve it)", found.ID, found.State)
	}
}

func TestExecuteOperationApproval_RejectedWithEmptyReasonIsValidationError(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "release")
	att := verifiedAttestationForTest(t, op.ID)

	_, _, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: op.ID, ExpectedVersion: 1, Decision: ApprovalDecisionRejected,
	}, att)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
}

func mustParseChallengeID(t *testing.T, id string) int64 {
	t.Helper()
	n, ok := parseChallengeID(id)
	if !ok {
		t.Fatalf("parseChallengeID(%q) failed", id)
	}
	return n
}

// S2（Issue #39）: op add と <OP-ID> への approve／reject を重ねても、
// log <C-ID> の entity="challenge" のエントリの version は飛ばずに 1 ずつ
// 増え、最後のエントリの version が課題の現在の版と一致する。
func TestListActivities_ChallengeEntryVersionsAreConsecutiveAcrossOperationChanges(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified) // version=1
	op1 := createPendingOperation(t, s, c.ID, "release")
	op2 := createPendingOperation(t, s, c.ID, "delete")

	decide := func(opID string, decision ApprovalDecision) {
		t.Helper()
		var prev *OperationApprovalPreview
		var err error
		var reason *string
		if decision == ApprovalDecisionApproved {
			prev, err = s.PrepareOperationApproval(context.Background(), opID)
		} else {
			r := "r"
			reason = &r
			prev, err = s.PrepareOperationRejection(context.Background(), opID, r)
		}
		if err != nil {
			t.Fatalf("Prepare(%s) error = %v", opID, err)
		}
		if _, _, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
			OperationID: opID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: decision, Reason: reason, HeadSHA: "head1",
		}, verifiedAttestationForTest(t, opID)); err != nil {
			t.Fatalf("ExecuteOperationApproval(%s) error = %v", opID, err)
		}
	}
	decide(op1.ID, ApprovalDecisionApproved)
	decide(op2.ID, ApprovalDecisionRejected)

	var versions []float64
	for _, a := range activitiesFor(t, s, c.ID) {
		if a.Entity != "challenge" || a.Action == "create" {
			continue
		}
		var after map[string]any
		if err := json.Unmarshal(a.After, &after); err != nil {
			t.Fatalf("unmarshal After of %+v: %v", a, err)
		}
		v, ok := after["version"].(float64)
		if !ok {
			t.Fatalf("After[version] of %+v = %v, want a number", a, after["version"])
		}
		versions = append(versions, v)
	}
	want := []float64{2, 3, 4, 5} // op add ×2 → approve OP-1 → reject OP-2
	if !reflect.DeepEqual(versions, want) {
		t.Errorf("challenge entry versions = %v, want %v", versions, want)
	}

	detail, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatalf("GetChallenge() error = %v", err)
	}
	if detail.Version != 5 {
		t.Errorf("Version = %d, want 5 (the last challenge entry's version)", detail.Version)
	}
}

// failSecondChallengeEntry は、entity="operation" のエントリは実際に書き込み、
// その後の entity="challenge" のエントリの書き込みだけを失敗させるフック
// （S2〔Issue #39〕で 1 トランザクションに 2 件のエントリを書くようになった経路の
// 「1 件目は成功し 2 件目が失敗する」場合を作る）。
func failSecondChallengeEntry(tx *sql.Tx, row activityRow) error {
	if row.Entity == "challenge" {
		return errors.New("boom: injected challenge entry insert failure")
	}
	return defaultInsertActivity(tx, row)
}

// op add で課題のエントリの書き込みだけが失敗しても、不可逆操作の登録・課題の
// 版・不可逆操作のエントリはすべて残らない（同じトランザクションでロールバック）。
func TestCreateOperation_ChallengeEntryFailureRollsBackEverything(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified) // version=1
	before := activitiesFor(t, s, c.ID)

	s.insertActivity = failSecondChallengeEntry
	if _, err := s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: c.ID, Kind: "release", Summary: "s"}); err == nil {
		t.Fatal("CreateOperation() error = nil, want an error from the injected failure")
	}
	s.insertActivity = nil

	detail, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatalf("GetChallenge() error = %v", err)
	}
	if detail.Version != 1 || len(detail.Operations) != 0 {
		t.Errorf("op add was not rolled back: version=%d operations=%+v", detail.Version, detail.Operations)
	}
	if got := activitiesFor(t, s, c.ID); len(got) != len(before) {
		t.Errorf("activities = %+v, want unchanged %+v", got, before)
	}
}

// approve／reject <OP-ID> で課題のエントリの書き込みだけが失敗しても、不可逆操作の
// 状態・版、承認の記録、課題の版、不可逆操作のエントリはすべて残らない。
func TestExecuteOperationApproval_ChallengeEntryFailureRollsBackEverything(t *testing.T) {
	t.Parallel()
	for _, decision := range []ApprovalDecision{ApprovalDecisionApproved, ApprovalDecisionRejected} {
		t.Run(string(decision), func(t *testing.T) {
			s := newStoreForTest(t)
			fixedActor(t, "alice")
			c := createAndAdvance(t, s, StatusUnclassified)
			op := createPendingOperation(t, s, c.ID, "release") // challenge version: 1 -> 2
			before := activitiesFor(t, s, c.ID)

			prev, err := s.PrepareOperationApproval(context.Background(), op.ID)
			if err != nil {
				t.Fatalf("PrepareOperationApproval() error = %v", err)
			}
			var reason *string
			if decision == ApprovalDecisionRejected {
				r := "r"
				reason = &r
			}
			s.insertActivity = failSecondChallengeEntry
			if _, _, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
				OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: decision, Reason: reason, HeadSHA: "head1",
			}, verifiedAttestationForTest(t, op.ID)); err == nil {
				t.Fatal("ExecuteOperationApproval() error = nil, want an error from the injected failure")
			}
			s.insertActivity = nil

			detail, err := s.GetChallenge(context.Background(), c.ID)
			if err != nil {
				t.Fatalf("GetChallenge() error = %v", err)
			}
			if detail.Version != 2 {
				t.Errorf("challenge Version = %d, want 2 (rolled back)", detail.Version)
			}
			if len(detail.Operations) != 1 || detail.Operations[0].State != OperationStatePending || detail.Operations[0].Version != 1 {
				t.Errorf("Operations = %+v, want OP-1 pending version 1 (rolled back)", detail.Operations)
			}
			if len(detail.Approvals) != 0 {
				t.Errorf("Approvals = %+v, want none (rolled back)", detail.Approvals)
			}
			if got := activitiesFor(t, s, c.ID); len(got) != len(before) {
				t.Errorf("activities = %+v, want unchanged %+v", got, before)
			}
		})
	}
}
