package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

// 「<元の課題>のフォローアップ」の課題（flywheel#1669）を実ストアで確かめる。

// appendFollowupItemsForTest は items を元の課題 origID の「<元の課題>のフォローアップ」の課題へ足し、足した先の ID を返す。
func appendFollowupItemsForTest(t *testing.T, s *Store, origID string, items ...FollowupItem) string {
	t.Helper()
	cid := mustParseChallengeID(t, origID)
	var got int64
	err := s.mutate(context.Background(), ChannelInvoker, func(tx *sql.Tx, rec *activityRecorder) error {
		var err error
		got, err = appendFollowupItems(context.Background(), tx, rec, cid, items)
		return err
	})
	if err != nil {
		t.Fatalf("appendFollowupItems: %v", err)
	}
	if got == 0 {
		return ""
	}
	return formatChallengeID(got)
}

func TestFollowupChallenge_CreatedWithP4UnclassifiedAndDependency(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	orig := fuChallenge(t, s, "ログの整理")
	fid := appendFollowupItemsForTest(t, s, orig.ID,
		FollowupItem{Title: "一つ目", Detail: "説明の 1 行目\n説明の 2 行目"},
		FollowupItem{Title: "二つ目"})
	if fid == "" {
		t.Fatal("no challenge was created")
	}
	d, err := s.GetChallenge(ctx, fid)
	if err != nil {
		t.Fatal(err)
	}
	c := d.Challenge
	if c.Title != "ログの整理のフォローアップ" {
		t.Errorf("title = %q", c.Title)
	}
	if want := "- 一つ目\n  説明の 1 行目\n  説明の 2 行目\n- 二つ目"; c.Description != want {
		t.Errorf("description = %q, want %q", c.Description, want)
	}
	if c.Priority == nil || *c.Priority != PriorityP4 {
		t.Errorf("priority = %v, want P4", c.Priority)
	}
	if c.Status != StatusUnclassified {
		t.Errorf("status = %s, want unclassified", c.Status)
	}
	if d.FollowupOf == nil || *d.FollowupOf != orig.ID {
		t.Errorf("followup_of = %v, want %s", d.FollowupOf, orig.ID)
	}
	if len(d.Dependencies) != 1 || d.Dependencies[0].ChallengeID != orig.ID {
		t.Errorf("dependencies = %+v, want [%s]", d.Dependencies, orig.ID)
	}
	od, err := s.GetChallenge(ctx, orig.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(od.Dependents) != 1 || od.Dependents[0] != fid {
		t.Errorf("dependents of the original = %v, want [%s]", od.Dependents, fid)
	}
	var creates int
	for _, a := range fuActs(t, s, "challenge", "create") {
		var after map[string]any
		if err := json.Unmarshal(a.After, &after); err != nil {
			t.Fatal(err)
		}
		if after["followup_of"] == orig.ID && after["priority"] == "P4" {
			creates++
		}
	}
	if creates != 1 {
		t.Errorf("create activities for the follow-up challenge = %d, want 1", creates)
	}
	if n := len(fuActs(t, s, "challenge", ActivityActionDepAdd)); n != 1 {
		t.Errorf("dep_add activities = %d, want 1", n)
	}
}

func TestFollowupChallenge_NoItemsCreatesNothing(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	orig := fuChallenge(t, s, "元")
	if got := appendFollowupItemsForTest(t, s, orig.ID); got != "" {
		t.Fatalf("created %s for no items", got)
	}
	all, err := s.ListChallenges(context.Background(), ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Fatalf("challenges = %d, want 1", len(all))
	}
}

func TestFollowupChallenge_AppendsToTheOpenOneAndCreatesAgainAfterItCloses(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	orig := fuChallenge(t, s, "元")
	first := appendFollowupItemsForTest(t, s, orig.ID, FollowupItem{Title: "a"})
	again := appendFollowupItemsForTest(t, s, orig.ID, FollowupItem{Title: "b", Detail: "bの説明"})
	if again != first {
		t.Fatalf("second append went to %s, want the open one %s", again, first)
	}
	d, err := s.GetChallenge(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if want := "- a\n- b\n  bの説明"; d.Challenge.Description != want {
		t.Errorf("description = %q, want %q", d.Challenge.Description, want)
	}
	if d.Challenge.Version != 2 {
		t.Errorf("version = %d, want 2", d.Challenge.Version)
	}
	if n := len(fuActs(t, s, "challenge", "edit")); n != 1 {
		t.Errorf("edit activities = %d, want 1", n)
	}
	// 別の元の課題には別の課題を作る。
	other := fuChallenge(t, s, "別")
	if got := appendFollowupItemsForTest(t, s, other.ID, FollowupItem{Title: "c"}); got == first || got == "" {
		t.Errorf("follow-up of another challenge = %q", got)
	}
	// 閉じた（取り下げた）後は新しく作る。
	setChallengeStatus(t, s, mustParseChallengeID(t, first), StatusWithdrawn)
	if got := appendFollowupItemsForTest(t, s, orig.ID, FollowupItem{Title: "d"}); got == first || got == "" {
		t.Errorf("after the follow-up challenge was withdrawn, appended to %q", got)
	}
}

func TestFollowupChallenge_RejectsMultiLineTitle(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	orig := fuChallenge(t, s, "元")
	cid := mustParseChallengeID(t, orig.ID)
	err := s.mutate(context.Background(), ChannelInvoker, func(tx *sql.Tx, rec *activityRecorder) error {
		_, err := appendFollowupItems(context.Background(), tx, rec, cid, []FollowupItem{{Title: "a\nb"}})
		return err
	})
	if err == nil {
		t.Fatal("a multi-line title was accepted")
	}
}

// P4 の未分類の課題は、分類の判断点の自動の対象に入らない（優先度を上げれば入る）。
func TestFollowupChallenge_ClassifyAutoSkipsP4(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	orig := fuChallenge(t, s, "元")
	setChallengeStatus(t, s, mustParseChallengeID(t, orig.ID), StatusDone)
	fid := appendFollowupItemsForTest(t, s, orig.ID, FollowupItem{Title: "a"})
	targets := func() []int64 {
		var ids []int64
		if err := s.db.Read(ctx, func(tx *sql.Tx) error {
			var err error
			ids, _, err = selectJ1AutoTargets(ctx, tx)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if got := targets(); len(got) != 0 {
		t.Fatalf("J1 targets = %v, want none (P4)", got)
	}
	// オーナーが優先度を上げる（classify --priority）と分類済になり、計画の判断点の対象になる。
	if _, err := s.ClassifyChallenge(ctx, ChannelCLI, fid, ClassifyInput{Priority: "P3"}); err != nil {
		t.Fatalf("raise the priority: %v", err)
	}
	d, err := s.GetChallenge(ctx, fid)
	if err != nil {
		t.Fatal(err)
	}
	if d.Challenge.Status != StatusClassified || d.Challenge.Priority == nil || *d.Challenge.Priority != PriorityP3 {
		t.Errorf("after raising: status=%s priority=%v", d.Challenge.Status, d.Challenge.Priority)
	}
}

// 計画の承認へ進んだ後の「<元の課題>のフォローアップ」の課題と、旧 followup promote が作った課題（題名がフォローアップの題名）には
// 足さず、新しく作る（承認した計画の外の項目が黙って増えない。進めている課題に混ざらない）。
func TestFollowupChallenge_DoesNotAppendToPlannedOrOldPromotedChallenges(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	orig := fuChallenge(t, s, "元")
	first := appendFollowupItemsForTest(t, s, orig.ID, FollowupItem{Title: "a"})
	// 分類済（計画の前）なら足す。
	if _, err := s.ClassifyChallenge(ctx, ChannelCLI, first, ClassifyInput{Priority: "P3"}); err != nil {
		t.Fatal(err)
	}
	if got := appendFollowupItemsForTest(t, s, orig.ID, FollowupItem{Title: "b"}); got != first {
		t.Fatalf("append to the classified one went to %q, want %s", got, first)
	}
	// 進行中になったら足さない。
	setChallengeStatus(t, s, mustParseChallengeID(t, first), StatusInProgress)
	second := appendFollowupItemsForTest(t, s, orig.ID, FollowupItem{Title: "c"})
	if second == first || second == "" {
		t.Fatalf("append to the in-progress one went to %q", second)
	}
	// 旧 followup promote の形（同じ出どころ・followup_of で題名が違う）の未分類の課題にも足さない。
	setChallengeStatus(t, s, mustParseChallengeID(t, second), StatusWithdrawn)
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET title = '旧の上げた課題', status = 'unclassified' WHERE id = ?`, mustParseChallengeID(t, first))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := appendFollowupItemsForTest(t, s, orig.ID, FollowupItem{Title: "d"}); got == first || got == second || got == "" {
		t.Errorf("append went to %q (old promoted %s / withdrawn %s)", got, first, second)
	}
}
