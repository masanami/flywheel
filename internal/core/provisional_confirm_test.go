package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// SV の仮決めの一覧・認める操作・課題の終わりとの関係（docs/features/supervisor-provisional-decisions.md の S1）を、実ストアで確かめる。

// pdStore は課題 C-1（未分類）と、そこへ種まきした未確認の仮決め n 件を持つストア。仮決めの ID は PD-1 から。
func pdStore(t *testing.T, n int) *Store {
	t.Helper()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	createAndAdvance(t, s, StatusUnclassified)
	cyc := coretest.InsertCycle(t, s.workspace, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	for i := 1; i <= n; i++ {
		coretest.SeedProvisionalDecision(t, s.workspace, cyc, 1, "answer", fmt.Sprintf(`["問い%d"]`, i), fmt.Sprintf("答え%d", i), fmt.Sprintf("2026-01-01T00:00:%02d.000Z", i))
	}
	return s
}

// 未確認は件数で切らず、記録した順（古い順）にすべて返す。
func TestListProvisionalDecisions_NoLimitAndOldestFirst(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 25)
	got, err := s.ListProvisionalDecisions(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 25 {
		t.Fatalf("decisions = %d, want 25", len(got))
	}
	for i, d := range got {
		if d.ID != fmt.Sprintf("PD-%d", i+1) || d.Decision != fmt.Sprintf("答え%d", i+1) || d.ChallengeTitle == "" {
			t.Fatalf("decision[%d] = %+v, want PD-%d in the recorded order with the challenge title", i, d, i+1)
		}
	}
}

func pdActivities(t *testing.T, s *Store) []Activity {
	t.Helper()
	all, err := s.ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []Activity
	for _, a := range all {
		if a.Entity == "provisional_decision" {
			out = append(out, a)
		}
	}
	return out
}

// AC-aede7dc5: 認めると、作業ログに entity=provisional_decision・action=provisional_confirm の 1 行が、前の状態 pending・後の状態 confirmed で書かれる。
func TestProvisionalConfirm_WritesOneActivityLineWithPendingAndConfirmed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("端末での確認", func(t *testing.T) {
		t.Parallel()
		s := pdStore(t, 1)
		d, err := s.ConfirmProvisionalDecision(ctx, "PD-1", verifiedAttestationForTest(t, "PD-1"))
		if err != nil {
			t.Fatal(err)
		}
		if d.Status != ProvisionalStatusConfirmed || d.ConfirmedAt == nil || d.ConfirmedRoute == nil || *d.ConfirmedRoute != "cli" ||
			d.ConfirmedMethod == nil || *d.ConfirmedMethod != "tty_confirm" || d.ConfirmedSession != nil || d.ConfirmedQuote != nil {
			t.Errorf("decision = %+v, want confirmed via cli/tty_confirm without a session or quote", d)
		}
		acts := pdActivities(t, s)
		if len(acts) != 1 || acts[0].EntityID != "PD-1" || acts[0].Action != "provisional_confirm" || acts[0].Channel != "cli" || acts[0].Verification != "tty_confirm" {
			t.Fatalf("activities = %+v, want one provisional_confirm line on PD-1", acts)
		}
		var before, after map[string]any
		if err := json.Unmarshal(acts[0].Before, &before); err != nil || before["status"] != "pending" {
			t.Errorf("before = %s, want status pending", acts[0].Before)
		}
		if err := json.Unmarshal(acts[0].After, &after); err != nil || after["status"] != "confirmed" {
			t.Errorf("after = %s, want status confirmed", acts[0].After)
		}
		if _, ok := after["relay_session"]; ok {
			t.Errorf("after = %s, want no relay_session for a terminal confirmation", acts[0].After)
		}
	})
	t.Run("対話で受けた記録", func(t *testing.T) {
		t.Parallel()
		s := pdStore(t, 1)
		d, err := s.ConfirmProvisionalDecision(ctx, "PD-1", relayedAttestation(t, "PD-1", "sess-9", "それで良い"))
		if err != nil {
			t.Fatal(err)
		}
		if d.ConfirmedMethod == nil || *d.ConfirmedMethod != "relayed" || d.ConfirmedSession == nil || *d.ConfirmedSession != "sess-9" ||
			d.ConfirmedQuote == nil || *d.ConfirmedQuote != "それで良い" {
			t.Errorf("decision = %+v, want relayed with the session and quote", d)
		}
		acts := pdActivities(t, s)
		var after map[string]any
		if len(acts) != 1 || json.Unmarshal(acts[0].After, &after) != nil || after["relay_session"] != "sess-9" || after["relay_quote"] != "それで良い" {
			t.Fatalf("activities = %+v, want one line with the relayed session and quote", acts)
		}
	})
}

// 経路 chat（対話の欄）の印でも認められ、経路 chat・方式 relayed で残る。
func TestProvisionalConfirm_ChatRouteRecordsRouteChat(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 1)
	f := newChatFix(t, s)
	d, err := s.ConfirmProvisionalDecision(context.Background(), "PD-1", f.mark(t, "PD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != ProvisionalStatusConfirmed || d.ConfirmedRoute == nil || *d.ConfirmedRoute != "chat" || d.ConfirmedMethod == nil || *d.ConfirmedMethod != "relayed" ||
		d.ConfirmedSession == nil || *d.ConfirmedSession != f.turn.EngineSession || d.ConfirmedQuote == nil || *d.ConfirmedQuote != chatOwnerText {
		t.Errorf("decision = %+v, want confirmed via chat/relayed with the conversation session and the owner's message", d)
	}
}

// 本人確認が別の対象向け・経路 invoker のものは断り、何も変えない。
func TestProvisionalConfirm_AttestationForAnotherIDOrTheInvokerRouteIsRejected(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 2)
	before := coretest.DumpTables(t, s.workspace, "provisional_decision", "activity")
	for name, att := range map[string]Attestation{
		"別の ID":   verifiedAttestationForTest(t, "PD-2"),
		"invoker": invokerAttestationForTest("PD-1"),
	} {
		if _, err := s.ConfirmProvisionalDecision(context.Background(), "PD-1", att); !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("%s: err = %v, want ErrVerificationRejected", name, err)
		}
	}
	if after := coretest.DumpTables(t, s.workspace, "provisional_decision", "activity"); after != before {
		t.Errorf("rows changed after the rejected confirmations")
	}
}

// AC-fd0e0612: 確かめ済みを認め直すと誤りで、確かめた時刻も作業ログの行数も変わらない。
func TestProvisionalConfirm_AlreadyConfirmedIsRefusedAndChangesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdStore(t, 1)
	first, err := s.ConfirmProvisionalDecision(ctx, "PD-1", verifiedAttestationForTest(t, "PD-1"))
	if err != nil {
		t.Fatal(err)
	}
	logs := len(pdActivities(t, s))
	before := coretest.DumpTables(t, s.workspace, "provisional_decision", "activity")
	if _, err := s.ConfirmProvisionalDecision(ctx, "PD-1", relayedAttestation(t, "PD-1", "s2", "q2")); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("err = %v, want ErrInvalidTransition", err)
	}
	if _, err := s.PrepareProvisionalConfirm(ctx, "PD-1"); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("PrepareProvisionalConfirm err = %v, want ErrInvalidTransition", err)
	}
	all, err := s.ListProvisionalDecisions(ctx, true)
	if err != nil || len(all) != 1 || !all[0].ConfirmedAt.Equal(*first.ConfirmedAt) {
		t.Errorf("decisions = %+v %v, want the first confirmed_at kept", all, err)
	}
	if got := len(pdActivities(t, s)); got != logs {
		t.Errorf("provisional activity lines = %d, want %d", got, logs)
	}
	if after := coretest.DumpTables(t, s.workspace, "provisional_decision", "activity"); after != before {
		t.Errorf("rows changed after the refused confirmation")
	}
}

// AC-3ce49002: 在らない ID・形の不正な ID は ErrNotFound。
func TestProvisionalConfirm_UnknownIDIsNotFound(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 1)
	for _, id := range []string{"PD-999", "PD-0", "pd-1", "1", ""} {
		if _, err := s.PrepareProvisionalConfirm(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("PrepareProvisionalConfirm(%q) err = %v, want ErrNotFound", id, err)
		}
		if _, err := s.ConfirmProvisionalDecision(context.Background(), id, verifiedAttestationForTest(t, id)); !errors.Is(err, ErrNotFound) {
			t.Errorf("ConfirmProvisionalDecision(%q) err = %v, want ErrNotFound", id, err)
		}
	}
}

// AC-6807e5a5: 認めても、課題・タスク・委譲・保留の状態は変わらない。
func TestProvisionalConfirm_LeavesChallengeTaskAndHoldsUnchanged(t *testing.T) {
	t.Parallel()
	f := newSBFixture(t)
	f.hold(t, StatusInProgress, StopKindDelegateStopped, true)
	cyc := coretest.InsertCycle(t, f.s.workspace, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	pd := coretest.SeedProvisionalDecision(t, f.s.workspace, cyc, int(f.cidInt), "replan", `["f"]`, "計画を作り直す", "2026-01-01T00:00:01.000Z")
	tables := []string{"challenge", "task", "hold", "contract_run", "run", "approval", "operation", "task_plan"}
	before := coretest.DumpTables(t, f.s.workspace, tables...)
	if _, err := f.s.ConfirmProvisionalDecision(context.Background(), pd, verifiedAttestationForTest(t, pd)); err != nil {
		t.Fatal(err)
	}
	if after := coretest.DumpTables(t, f.s.workspace, tables...); after != before {
		t.Errorf("challenge, task, hold, delegation or approval rows changed by confirming a provisional decision")
	}
}

func pdPendingIDs(t *testing.T, s *Store) []string {
	t.Helper()
	got, err := s.ListProvisionalDecisions(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, d := range got {
		if d.Status != ProvisionalStatusPending {
			t.Errorf("decision %s status = %s, want pending", d.ID, d.Status)
		}
		ids = append(ids, d.ID)
	}
	return ids
}

// AC-dc794602: 課題が完了しても、その課題の未確認の仮決めは一覧に残る。
func TestProvisional_StaysPendingWhenTheChallengeIsDone(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 2)
	coretest.Exec(t, s.workspace, `UPDATE challenge SET status = 'done' WHERE id = 1`)
	if ids := pdPendingIDs(t, s); len(ids) != 2 {
		t.Errorf("pending = %v, want PD-1 and PD-2", ids)
	}
}

// AC-d52a8f6d: 課題を取り下げても、その課題の未確認の仮決めは一覧に残る。
func TestProvisional_StaysPendingWhenTheChallengeIsWithdrawn(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 2)
	if _, err := withdrawForTest(t, s, "C-1", "やめる"); err != nil {
		t.Fatal(err)
	}
	if ids := pdPendingIDs(t, s); len(ids) != 2 {
		t.Errorf("pending = %v, want PD-1 and PD-2", ids)
	}
}

// AC-2eee55d5: オーナーが課題の完了確認を承認しても、その課題の未確認の仮決めは pending のまま残る。
func TestProvisional_StaysPendingWhenTheOwnerApprovesCompletion(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	cyc := coretest.InsertCycle(t, s.workspace, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	cid, _ := parseChallengeID(c.ID)
	coretest.SeedProvisionalDecision(t, s.workspace, cyc, int(cid), "answer", `["q"]`, "a", "2026-01-01T00:00:01.000Z")
	if got, _, err := approveCompletion(t, s, c.ID, false, verifiedAttestationForTest(t, c.ID)); err != nil || got.Status != StatusDone {
		t.Fatalf("approveCompletion = %+v, %v; want done", got, err)
	}
	if ids := pdPendingIDs(t, s); len(ids) != 1 {
		t.Errorf("pending = %v, want PD-1", ids)
	}
}

// 未確認の件数は Overview に出るが、あなた待ちの課題には数えない。
func TestOverview_ProvisionalPendingIsCountedButNotNeedsHuman(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 3)
	before, err := s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if before.ProvisionalPending != 3 {
		t.Errorf("ProvisionalPending = %d, want 3", before.ProvisionalPending)
	}
	if _, err := s.ConfirmProvisionalDecision(context.Background(), "PD-1", verifiedAttestationForTest(t, "PD-1")); err != nil {
		t.Fatal(err)
	}
	after, err := s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if after.ProvisionalPending != 2 || len(after.NeedsHumanChallenges) != len(before.NeedsHumanChallenges) {
		t.Errorf("ProvisionalPending = %d needs_human = %d (before %d), want 2 and an unchanged needs_human", after.ProvisionalPending,
			len(after.NeedsHumanChallenges), len(before.NeedsHumanChallenges))
	}
}

// `log <C-ID>` は、その課題の仮決めを認めた作業ログの行も含める（ほかの課題の仮決めの行は含めない）。
func TestProvisionalConfirm_ActivityLineAppearsInTheChallengeLog(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdStore(t, 1)
	createAndAdvance(t, s, StatusUnclassified) // C-2（仮決めを持たない課題）
	if _, err := s.ConfirmProvisionalDecision(ctx, "PD-1", verifiedAttestationForTest(t, "PD-1")); err != nil {
		t.Fatal(err)
	}
	count := func(c string) int {
		cid := c
		acts, err := s.ListActivities(ctx, &cid)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, a := range acts {
			if a.Entity == "provisional_decision" && a.EntityID == "PD-1" && a.Action == "provisional_confirm" {
				n++
			}
		}
		return n
	}
	if got := count("C-1"); got != 1 {
		t.Errorf("provisional_confirm lines in the log of C-1 = %d, want 1", got)
	}
	if got := count("C-2"); got != 0 {
		t.Errorf("provisional_confirm lines in the log of C-2 = %d, want 0", got)
	}
}
