package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// 提案の見送り（#1575。T23）。

// newProposalForTest は出どころが Issue の計画の承認待ち（提案）の課題を作る。updatedAt が空でなければ、
// 取り込み元の結び付きの観測した更新日時にする。
func newProposalForTest(t *testing.T, s *Store, updatedAt string) *Challenge {
	t.Helper()
	c := createAndAdvance(t, s, StatusAwaitingPlanApproval)
	insertPlanRowForTest(t, s, c.ID, 1, "x")
	setPriorityForTest(t, s, c.ID, "P1")
	cid := mustChallengeInternalID(t, c.ID)
	var upd any
	if updatedAt != "" {
		upd = updatedAt
	}
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, upstream_updated_at, created_at, updated_at)
			VALUES (?, 'src', ?, 'https://example.invalid/1', 'v2:x', 'open', 'in_policy', ?, '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z')`,
			cid, fmt.Sprintf("o/r#%d", cid), upd)
		return err
	}); err != nil {
		t.Fatalf("insert source_binding: %v", err)
	}
	return c
}

// passForTest は見送りを att の経路で実行する。
func passForTest(s *Store, id string, version int, reason string, att Attestation) (*Challenge, *Approval, error) {
	return s.ExecutePass(context.Background(), PassRequest{ChallengeID: id, ExpectedVersion: version, Reason: reason}, att)
}

func ttyAttestationForTest(t *testing.T, id string) Attestation {
	t.Helper()
	att, err := Verify(ChannelCLI, &fakeVerifier{method: VerificationTTYConfirm, actor: "alice"}, "summary", id)
	if err != nil {
		t.Fatalf("Verify(cli, tty_confirm) error = %v", err)
	}
	return att
}

// passTraces は見送りが書く行の件数（承認の記録・見送りの作業ログ・発生）。
func passTraces(t *testing.T, s *Store) (approvals, logs, occurrences int) {
	t.Helper()
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT (SELECT COUNT(*) FROM approval), (SELECT COUNT(*) FROM activity WHERE action = 'pass'), (SELECT COUNT(*) FROM occurrence)`).
			Scan(&approvals, &logs, &occurrences)
	}); err != nil {
		t.Fatal(err)
	}
	return approvals, logs, occurrences
}

func TestExecutePass_ReturnsToClassifiedAsP4AndRecordsBoth(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := newProposalForTest(t, s, "2026-02-03T04:05:06Z")

	got, ap, err := passForTest(s, c.ID, c.Version, "いまはやらない", ttyAttestationForTest(t, c.ID))
	if err != nil {
		t.Fatalf("ExecutePass() error = %v", err)
	}
	if got.Status != StatusClassified || got.Priority == nil || *got.Priority != PriorityP4 || got.Version != c.Version+1 {
		t.Fatalf("challenge = status %s priority %v version %d", got.Status, got.Priority, got.Version)
	}
	if ap.Kind != ApprovalKindPlan || ap.Decision != ApprovalDecisionPassed || ap.PlanVersion != nil || ap.TargetVersion != c.Version ||
		ap.Reason == nil || *ap.Reason != "いまはやらない" || ap.Actor != "alice" || ap.Channel != "cli" || ap.Verification != "tty_confirm" {
		t.Fatalf("approval = %+v", ap)
	}
	detail, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Approvals) != 1 || detail.Approvals[0].Decision != ApprovalDecisionPassed || len(detail.Approvals[0].RejectedFields) != 0 {
		t.Fatalf("approvals = %+v", detail.Approvals)
	}
	acts := activitiesFor(t, s, c.ID)
	last := acts[len(acts)-1]
	before, after := string(last.Before), string(last.After)
	if last.Action != "pass" {
		t.Fatalf("action = %q", last.Action)
	}
	for _, want := range []string{`"status":"awaiting_plan_approval"`, `"priority":"P1"`} {
		if !strings.Contains(before, want) {
			t.Errorf("before = %s, want %s", before, want)
		}
	}
	for _, want := range []string{`"status":"classified"`, `"priority":"P4"`, `"reason":"いまはやらない"`, `"upstream_updated_at":"2026-02-03T04:05:06Z"`, `"decision":"passed"`} {
		if !strings.Contains(after, want) {
			t.Errorf("after = %s, want %s", after, want)
		}
	}
	if _, _, occ := passTraces(t, s); occ != 0 {
		t.Errorf("occurrences = %d, want 0（J8 の材料にしない）", occ)
	}
}

func TestExecutePass_BlankReasonIsNullAndAlreadyP4IsTreatedTheSame(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"", " \n　"} {
		s := newStoreForTest(t)
		fixedActor(t, "alice")
		c := newProposalForTest(t, s, "")
		setPriorityForTest(t, s, c.ID, "P4")
		got, ap, err := passForTest(s, c.ID, c.Version, reason, ttyAttestationForTest(t, c.ID))
		if err != nil {
			t.Fatalf("reason %q: error = %v", reason, err)
		}
		if got.Status != StatusClassified || *got.Priority != PriorityP4 || ap.Reason != nil {
			t.Fatalf("reason %q: challenge = %s %v approval reason = %v", reason, got.Status, got.Priority, ap.Reason)
		}
		acts := activitiesFor(t, s, c.ID)
		after := string(acts[len(acts)-1].After)
		for _, want := range []string{`"reason":null`, `"upstream_updated_at":null`, `"priority":"P4"`} {
			if !strings.Contains(after, want) {
				t.Errorf("after = %s, want %s", after, want)
			}
		}
	}
}

func TestExecutePass_FromUIAndRelayed(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	viaUI := newProposalForTest(t, s, "")
	if _, ap, err := passForTest(s, viaUI.ID, viaUI.Version, "", uiAttestationForTest(t, viaUI.ID)); err != nil || ap.Channel != "ui" || ap.Verification != "none" {
		t.Fatalf("ui: approval = %+v err = %v", ap, err)
	}
	acts := activitiesFor(t, s, viaUI.ID)
	if last := acts[len(acts)-1]; last.Channel != "ui" {
		t.Errorf("activity channel = %q, want ui", last.Channel)
	}

	relayed := newProposalForTest(t, s, "")
	att, err := Verify(ChannelCLI, &fakeVerifier{method: VerificationRelayed, actor: "alice", evidence: RelayEvidence{Session: "S", Quote: "見送って"}}, "summary", relayed.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, ap, err := passForTest(s, relayed.ID, relayed.Version, "", att)
	if err != nil {
		t.Fatalf("relayed: err = %v", err)
	}
	if ap.RelaySession == nil || *ap.RelaySession != "S" || ap.RelayQuote == nil || *ap.RelayQuote != "見送って" {
		t.Fatalf("relayed approval = %+v", ap)
	}
	acts = activitiesFor(t, s, relayed.ID)
	if after := string(acts[len(acts)-1].After); !strings.Contains(after, `"relay_session":"S"`) || !strings.Contains(after, `"relay_quote":"見送って"`) {
		t.Errorf("after = %s", after)
	}
}

// 改修の提案も「提案」なので、画面の「見送り」が通る。
func TestExecutePass_AcceptsAnImprovementProposal(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusAwaitingPlanApproval)
	insertPlanRowForTest(t, s, c.ID, 1, "x")
	if err := s.mutateAs(context.Background(), "alice", ChannelCLI, VerificationNone, func(tx *sql.Tx, _ *activityRecorder) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE challenge SET origin = ? WHERE id = ?`,
			string(ChallengeOriginImprovement), mustChallengeInternalID(t, c.ID))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	got, _, err := passForTest(s, c.ID, c.Version, "", uiAttestationForTest(t, c.ID))
	if err != nil {
		t.Fatalf("ExecutePass: %v", err)
	}
	if got.Status != StatusClassified || got.Priority == nil || *got.Priority != PriorityP4 {
		t.Errorf("challenge = %+v, want classified P4", got)
	}
}

// 対話の欄の依頼は提案ではないので、Issue が結び付いていても見送れない。
func TestExecutePass_RefusesAChallengeAskedInChat(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	ctx := context.Background()
	c := newProposalForTest(t, s, "")
	chat := newChatFix(t, s)
	if err := s.mutateAs(ctx, "alice", ChannelCLI, VerificationNone, func(tx *sql.Tx, rec *activityRecorder) error {
		mark, err := resolveChatMark(ctx, tx, chat.sessionMark().Session)
		if err != nil {
			return err
		}
		return linkChatChallenge(ctx, tx, mark, mustChallengeInternalID(t, c.ID), chatLinkIngest, formatTimestamp(rec.at))
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.PreparePass(ctx, c.ID); !errors.Is(err, ErrValidation) {
		t.Fatalf("PreparePass() error = %v, want ErrValidation", err)
	}
}

func TestExecutePass_RefusesWithoutWriting(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	ctx := context.Background()

	manual := createAndAdvance(t, s, StatusAwaitingPlanApproval) // 取り込み元の無い課題
	insertPlanRowForTest(t, s, manual.ID, 1, "x")
	held := newProposalForTest(t, s, "")
	setChallengeStatus(t, s, mustChallengeInternalID(t, held.ID), StatusAwaitingHuman)
	classified := newProposalForTest(t, s, "")
	setChallengeStatus(t, s, mustChallengeInternalID(t, classified.ID), StatusClassified)
	done := newProposalForTest(t, s, "")
	setChallengeStatus(t, s, mustChallengeInternalID(t, done.ID), StatusDone)
	stale := newProposalForTest(t, s, "")

	for _, tc := range []struct {
		name    string
		c       *Challenge
		version int
		want    error
		prepare error // PreparePass の誤り（版は見ないので stale は nil）
	}{
		{"出どころが Issue でない", manual, manual.Version, ErrValidation, ErrValidation},
		{"対応待ち", held, held.Version, ErrInvalidTransition, ErrInvalidTransition},
		{"分類済", classified, classified.Version, ErrInvalidTransition, ErrInvalidTransition},
		{"完了", done, done.Version, ErrTerminalState, ErrTerminalState},
		{"版が古い", stale, stale.Version + 1, ErrConflict, nil},
	} {
		if _, _, err := passForTest(s, tc.c.ID, tc.version, "", uiAttestationForTest(t, tc.c.ID)); !errors.Is(err, tc.want) {
			t.Errorf("%s: ExecutePass() error = %v, want %v", tc.name, err, tc.want)
		}
		if _, err := s.PreparePass(ctx, tc.c.ID); !errors.Is(err, tc.prepare) {
			t.Errorf("%s: PreparePass() error = %v, want %v", tc.name, err, tc.prepare)
		}
	}
	// 本人確認が成立しない（ゼロ値・別の課題向け）。
	other := newProposalForTest(t, s, "")
	for _, att := range []Attestation{{}, uiAttestationForTest(t, other.ID)} {
		if _, _, err := passForTest(s, stale.ID, stale.Version, "", att); !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("unverified: error = %v, want ErrVerificationRejected", err)
		}
	}
	if ap, logs, occ := passTraces(t, s); ap != 0 || logs != 0 || occ != 0 {
		t.Fatalf("approvals=%d logs=%d occurrences=%d, want 0", ap, logs, occ)
	}
	got, err := s.GetChallenge(ctx, manual.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusAwaitingPlanApproval || got.Version != manual.Version {
		t.Errorf("manual = %s v%d, want unchanged", got.Status, got.Version)
	}
}

// 見送った課題は P4 のいまの制御で計画の対象にならず、理由は J2 の「人間の計画の差し戻し」に入らない。
func TestExecutePass_PassedChallengeIsNotPlannedAgain_AndReasonStaysOutOfRejections(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := newProposalForTest(t, s, "")
	cid := mustChallengeInternalID(t, c.ID)
	if _, _, err := passForTest(s, c.ID, c.Version, "要らない", uiAttestationForTest(t, c.ID)); err != nil {
		t.Fatal(err)
	}
	if ids, _ := readTargets(t, s, selectJ2AutoTargetsNoDecl); len(ids) != 0 {
		t.Errorf("J2 targets = %v, want none", ids)
	}
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		got, err := loadRejectionsOfKind(context.Background(), tx, cid, ApprovalKindPlan)
		if len(got) != 0 {
			t.Errorf("plan rejections = %+v, want none", got)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	setPriorityForTest(t, s, c.ID, "P3")
	if ids, _ := readTargets(t, s, selectJ2AutoTargetsNoDecl); len(ids) != 1 || ids[0] != cid {
		t.Errorf("after raising: J2 targets = %v, want [%d]", ids, cid)
	}
}
