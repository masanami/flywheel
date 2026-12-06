package core

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 課題と目標のつながりの付ける・外す・読み取りと作業ログ（実ストア）。

func attach(t *testing.T, s *Store, cid, gid string) {
	t.Helper()
	if err := s.AttachGoal(context.Background(), cid, gid, relayedAttestation(t, cid, "sess", "quote")); err != nil {
		t.Fatalf("AttachGoal(%s, %s): %v", cid, gid, err)
	}
}

func goalIDsOf(t *testing.T, s *Store, cid string) []string {
	t.Helper()
	d, err := s.GetChallenge(context.Background(), cid)
	if err != nil {
		t.Fatal(err)
	}
	if d.Goals == nil {
		t.Fatal("detail.Goals is nil, want empty slice")
	}
	var ids []string
	for _, g := range d.Goals {
		ids = append(ids, g.ID)
	}
	return ids
}

func linkActs(t *testing.T, s *Store, action string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, a := range fuActs(t, s, "challenge", action) {
		var m map[string]any
		if err := json.Unmarshal(a.After, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestAttachDetachGoal_LinksAreRecordedAndLoggedWithRelayEvidence(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	c := fuChallenge(t, s, "c")
	g1 := goalAdd(t, s, "目標 1", "")
	g2 := goalAdd(t, s, "目標 2", "")
	if ids := goalIDsOf(t, s, c.ID); len(ids) != 0 {
		t.Fatalf("goals before = %v", ids)
	}
	attach(t, s, c.ID, g2.ID)
	attach(t, s, c.ID, g1.ID)
	if ids := goalIDsOf(t, s, c.ID); len(ids) != 2 || ids[0] != "G-1" || ids[1] != "G-2" {
		t.Fatalf("goals = %v, want [G-1 G-2] in goal order", ids)
	}
	acts := fuActs(t, s, "challenge", ActivityActionChallengeGoalAttach)
	if len(acts) != 2 || acts[0].EntityID != c.ID || acts[0].Verification != string(VerificationRelayed) {
		t.Fatalf("activities = %+v", acts)
	}
	after := linkActs(t, s, ActivityActionChallengeGoalAttach)[0]
	if after["goal_id"] != "G-2" || after["relay_session"] != "sess" || after["relay_quote"] != "quote" {
		t.Errorf("after = %v", after)
	}

	if err := s.DetachGoal(ctx, c.ID, g2.ID, relayedAttestation(t, c.ID, "s2", "q2")); err != nil {
		t.Fatal(err)
	}
	if ids := goalIDsOf(t, s, c.ID); len(ids) != 1 || ids[0] != "G-1" {
		t.Errorf("goals after detach = %v", ids)
	}
	d := linkActs(t, s, ActivityActionChallengeGoalDetach)
	if len(d) != 1 || d[0]["goal_id"] != "G-2" || d[0]["relay_session"] != "s2" {
		t.Errorf("detach log = %v", d)
	}
}

func TestAttachDetachGoal_AreIdempotentAndLogNothingWhenNothingChanges(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	c := fuChallenge(t, s, "c")
	g := goalAdd(t, s, "目標", "")
	if err := s.DetachGoal(ctx, c.ID, g.ID, relayedAttestation(t, c.ID, "s", "q")); err != nil {
		t.Fatal(err)
	}
	attach(t, s, c.ID, g.ID)
	attach(t, s, c.ID, g.ID)
	if n := len(fuActs(t, s, "challenge", ActivityActionChallengeGoalAttach)); n != 1 {
		t.Errorf("attach activities = %d, want 1", n)
	}
	if n := len(fuActs(t, s, "challenge", ActivityActionChallengeGoalDetach)); n != 0 {
		t.Errorf("detach activities = %d, want 0 (nothing was attached when detaching first)", n)
	}
}

func TestAttachGoal_RejectsWithdrawnGoalButKeepsAndAllowsDetachingExistingLink(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	c := fuChallenge(t, s, "c")
	g := goalAdd(t, s, "やめる", "")
	other := goalAdd(t, s, "別の目標", "")
	attach(t, s, c.ID, g.ID)
	if _, err := s.WithdrawGoal(ctx, g.ID, "r", relayedAttestation(t, g.ID, "s", "q")); err != nil {
		t.Fatal(err)
	}
	// 取り下げた目標を指す既存のつながりは残り、読める。
	if ids := goalIDsOf(t, s, c.ID); len(ids) != 1 || ids[0] != g.ID {
		t.Fatalf("goals = %v, want the withdrawn link to remain", ids)
	}
	c2 := fuChallenge(t, s, "c2")
	if err := s.AttachGoal(ctx, c2.ID, g.ID, relayedAttestation(t, c2.ID, "s", "q")); !errors.Is(err, ErrValidation) {
		t.Errorf("attach withdrawn: %v, want ErrValidation", err)
	}
	if ids := goalIDsOf(t, s, c2.ID); len(ids) != 0 {
		t.Errorf("withdrawn goal was attached: %v", ids)
	}
	if _, _, err := s.PrepareChallengeGoal(ctx, c2.ID, g.ID, true); !errors.Is(err, ErrValidation) {
		t.Errorf("prepare attach withdrawn: %v", err)
	}
	attach(t, s, c.ID, other.ID)
	// 外すのは取り下げた目標でもできる。
	if err := s.DetachGoal(ctx, c.ID, g.ID, relayedAttestation(t, c.ID, "s", "q")); err != nil {
		t.Fatalf("detach withdrawn: %v", err)
	}
	if ids := goalIDsOf(t, s, c.ID); len(ids) != 1 || ids[0] != other.ID {
		t.Errorf("goals = %v", ids)
	}
}

func TestAttachGoal_RejectsUnverifiedUnknownTargetsWithoutWriting(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	ctx := context.Background()
	c := fuChallenge(t, s, "c")
	g := goalAdd(t, s, "目標", "")
	if err := s.AttachGoal(ctx, c.ID, g.ID, Attestation{}); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("zero attestation: %v", err)
	}
	if err := s.AttachGoal(ctx, c.ID, g.ID, relayedAttestation(t, g.ID, "s", "q")); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("wrong target: %v", err)
	}
	ui, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "alice"}, "s", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AttachGoal(ctx, c.ID, g.ID, ui); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("screen route must not write links: %v", err)
	}
	if err := s.DetachGoal(ctx, c.ID, g.ID, ui); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("screen route must not remove links: %v", err)
	}
	if err := s.AttachGoal(ctx, "C-999", g.ID, relayedAttestation(t, "C-999", "s", "q")); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown challenge: %v", err)
	}
	if err := s.AttachGoal(ctx, c.ID, "G-999", relayedAttestation(t, c.ID, "s", "q")); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown goal: %v", err)
	}
	if ids := goalIDsOf(t, s, c.ID); len(ids) != 0 {
		t.Errorf("links written by rejected calls: %v", ids)
	}
	if n := len(fuActs(t, s, "challenge", ActivityActionChallengeGoalAttach)); n != 0 {
		t.Errorf("activities written by rejected calls: %d", n)
	}
}

func TestListChallengeGoals_GroupsByChallengeInGoalOrder(t *testing.T) {
	t.Parallel()
	s := newFollowupStore(t)
	c1 := fuChallenge(t, s, "c1")
	c2 := fuChallenge(t, s, "c2")
	fuChallenge(t, s, "c3")
	g1 := goalAdd(t, s, "目標 1", "")
	g2 := goalAdd(t, s, "目標 2", "")
	attach(t, s, c2.ID, g2.ID)
	attach(t, s, c1.ID, g2.ID)
	attach(t, s, c1.ID, g1.ID)
	m, err := s.ListChallengeGoals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || len(m[c1.ID]) != 2 || m[c1.ID][0].ID != "G-1" || m[c1.ID][1].ID != "G-2" || len(m[c2.ID]) != 1 || m[c2.ID][0].Statement != "目標 2" {
		t.Errorf("map = %+v", m)
	}
}

// 書き出しと再構築で、つながりの全列が失われない。
func TestChallengeGoals_SurviveExportImportRoundTrip(t *testing.T) {
	t.Parallel()
	src, srcDir := newWorkspaceStore(t)
	c := fuChallenge(t, src, "c")
	g1 := goalAdd(t, src, "A", "")
	g2 := goalAdd(t, src, "B", "")
	attach(t, src, c.ID, g1.ID)
	attach(t, src, c.ID, g2.ID)
	if _, err := src.WithdrawGoal(context.Background(), g2.ID, "r", relayedAttestation(t, g2.ID, "s", "q")); err != nil {
		t.Fatal(err)
	}
	dst, dstDir := newWorkspaceStore(t)
	if _, err := dst.Import(context.Background(), mustExport(t, src)); err != nil {
		t.Fatalf("Import: %v", err)
	}
	want := coretest.DumpTables(t, srcDir, "challenge_goal")
	if got := coretest.DumpTables(t, dstDir, "challenge_goal"); got != want {
		t.Errorf("challenge_goal rows differ after the round trip:\nwant:\n%s\ngot:\n%s", want, got)
	}
	if ids := goalIDsOf(t, dst, c.ID); len(ids) != 2 {
		t.Errorf("goals after import = %v", ids)
	}
}
