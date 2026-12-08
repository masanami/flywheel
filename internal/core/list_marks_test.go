package core

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func bindIssueKeyForTest(t *testing.T, s *Store, challengeID, key string) {
	t.Helper()
	cid := mustParseChallengeID(t, challengeID)
	writeForTest(t, s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO source_binding (challenge_id, source_id, external_key, url, fingerprint, upstream_state, policy_state, created_at, updated_at)
			VALUES (?, 's', ?, 'https://example.invalid/x', '1:a', 'open', 'in_policy', '2026-10-24T00:00:00.000Z', '2026-10-24T00:00:00.000Z')`, cid, key)
		return err
	})
}

// 完了確認待ちで未承認の main マージがある課題は影響が main マージ。取り込み元の Issue の番号も載る（実ストア）。
func TestOverviewImpact_CompletionWithPendingReleaseIsMainMerge(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	bindIssueKeyForTest(t, s, c.ID, "o/r#1472")
	// 未承認の main マージが無い完了確認待ちは、影響を載せない。
	plain := createAndAdvance(t, s, StatusUnclassified)
	setChallengeStatus(t, s, mustParseChallengeID(t, plain.ID), StatusAwaitingCompletionApproval)

	ov, err := s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if im, ok := ov.Impacts[c.ID]; !ok || !im.MainMerge || im.BudgetLimitUSD != nil {
		t.Errorf("impact of %s = %+v (present %v), want main merge only", c.ID, im, ok)
	}
	if im, ok := ov.Impacts[plain.ID]; ok {
		t.Errorf("impact of %s = %+v, want none (no pending release)", plain.ID, im)
	}
	if got, ok := ov.IssueNumbers[c.ID]; !ok || got != 1472 {
		t.Errorf("issue number of %s = %d (present %v), want 1472", c.ID, got, ok)
	}
	if got, ok := ov.IssueNumbers[plain.ID]; ok {
		t.Errorf("issue number of %s = %d, want none (no binding)", plain.ID, got)
	}
}

// 計画の承認待ちの課題は影響が費用の上限（課題の詳細の予算の上限と同じ値）。
func TestOverviewImpact_PlanApprovalIsTheBudgetLimit(t *testing.T) {
	f := newPAFixture(t, 3, true)
	ov, err := f.s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	im, ok := ov.Impacts[f.id]
	if !ok || im.MainMerge || im.BudgetLimitUSD == nil || *im.BudgetLimitUSD != 15 {
		t.Fatalf("impact = %+v (present %v), want budget limit 15", im, ok)
	}
	if d := f.detail(t, f.id); d.Budget.LimitUSD == nil || *d.Budget.LimitUSD != *im.BudgetLimitUSD {
		t.Errorf("detail limit = %v, want the same as the impact %v", d.Budget.LimitUSD, *im.BudgetLimitUSD)
	}
}

// 一覧の Issue の番号は、結び付きのある課題だけに載る。外部キーの形が違う結び付きは載せない。
func TestListIssueNumbers(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	a := mustCreateChallenge(t, s, "a")
	b := mustCreateChallenge(t, s, "b")
	c := mustCreateChallenge(t, s, "c")
	bindIssueKeyForTest(t, s, a.ID, "masanami/flywheel#1491")
	bindIssueKeyForTest(t, s, c.ID, "masanami/flywheel")
	got, err := s.ListIssueNumbers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[a.ID] != 1491 {
		t.Errorf("issue numbers = %v, want only %s: 1491 (%s has no binding, %s has a malformed key)", got, a.ID, b.ID, c.ID)
	}
}

// 最近の完了の完了の時刻は、完了へ進んだ作業ログの時刻。作業ログの無い完了の課題は nil（更新の時刻で代えない）。
// ツリーの課題は取り込み元の Issue の番号も持つ。
func TestChallengeTree_RecentDoneHasDoneAtAndIssueNumber(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	bindIssueKeyForTest(t, s, c.ID, "o/r#1472")
	prev, err := s.PrepareApproval(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Minute)
	if _, _, err := s.ExecuteApproval(context.Background(), ApprovalRequest{
		ChallengeID: c.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved, ReleaseHeads: headsForAll(prev),
	}, verifiedAttestationForTest(t, c.ID)); err != nil {
		t.Fatal(err)
	}
	// 作業ログを通さず完了にした課題（移行より前の記録の形）。
	legacy := mustCreateChallenge(t, s, "legacy")
	setChallengeStatus(t, s, mustParseChallengeID(t, legacy.ID), StatusDone)

	tr, err := s.ChallengeTree(context.Background(), nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]TreeChallenge{}
	for _, n := range tr.RecentDone {
		byID[n.ID] = n
	}
	done, ok := byID[c.ID]
	if !ok {
		t.Fatalf("recent_done = %v, want %s", tr.RecentDone, c.ID)
	}
	if done.DoneAt == nil || done.DoneAt.Before(before) {
		t.Errorf("done_at = %v, want the approval time", done.DoneAt)
	}
	if done.IssueNumber == nil || *done.IssueNumber != 1472 {
		t.Errorf("issue number = %v, want 1472", done.IssueNumber)
	}
	if l := byID[legacy.ID]; l.DoneAt != nil || l.IssueNumber != nil {
		t.Errorf("legacy done_at = %v, issue = %v; want both nil", l.DoneAt, l.IssueNumber)
	}
}
