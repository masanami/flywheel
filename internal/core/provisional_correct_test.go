package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// SV の仮決めを直す操作（docs/features/supervisor-provisional-decisions.md の「直す（S2）」）を、実ストアで確かめる。

const pdDonePlanBody = "通知をまとめて送る計画"

// pdDoneStore は課題 C-1（完了確認の承認を経て完了。本番反映の操作を持つ）と、そこへ種まきした未確認の仮決め n 件を持つストア。
func pdDoneStore(t *testing.T, n int) *Store {
	t.Helper()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	coretest.Exec(t, s.workspace,
		`INSERT INTO task_plan (challenge_id, version, body, created_at) VALUES (?, 1, ?, ?)`,
		mustParseChallengeID(t, c.ID), pdDonePlanBody, "2026-01-01T00:00:00.000Z")
	// 人の完了の承認は、その課題の未確認の見てほしいものを認める。完了した課題の未確認の仮決めは、承認の後に種まきする
	// （完了の後に残る仮決め。経路 invoker の完了と同じ状態）。
	if got, _, err := approveCompletion(t, s, c.ID, false, verifiedAttestationForTest(t, c.ID)); err != nil || got.Status != StatusDone {
		t.Fatalf("approveCompletion = %+v, %v; want done", got, err)
	}
	seedPDs(t, s, n)
	return s
}

func seedPDs(t *testing.T, s *Store, n int) {
	t.Helper()
	cyc := coretest.InsertCycle(t, s.workspace, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	for i := 1; i <= n; i++ {
		coretest.SeedProvisionalDecision(t, s.workspace, cyc, 1, "answer", fmt.Sprintf(`["問い%d"]`, i), fmt.Sprintf("答え%d", i), fmt.Sprintf("2026-01-01T00:00:%02d.000Z", i))
	}
}

// pdWithdrawnStore は課題 C-1（取り下げ）と、未確認の仮決め n 件を持つストア。
func pdWithdrawnStore(t *testing.T, n int) *Store {
	t.Helper()
	s := pdStore(t, n)
	if _, err := withdrawForTest(t, s, "C-1", "やめる"); err != nil {
		t.Fatal(err)
	}
	return s
}

func challengeCount(t *testing.T, s *Store) int {
	t.Helper()
	list, err := s.ListChallenges(context.Background(), ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func provisionalLines(t *testing.T, s *Store, action string) []Activity {
	t.Helper()
	var out []Activity
	for _, a := range pdActivities(t, s) {
		if a.Action == action {
			out = append(out, a)
		}
	}
	return out
}

// 取り下げた課題の仮決めを直すと、記録だけが残る（effect none・課題は取り下げのまま・課題の数は変わらない）。
func TestProvisionalCorrect_WithdrawnChallengeKeepsOnlyTheRecord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdWithdrawnStore(t, 1)
	before := challengeCount(t, s)
	d, err := s.CorrectProvisionalDecision(ctx, "PD-1", "正しくは B", relayedAttestation(t, "PD-1", "sess-1", "違う"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != ProvisionalStatusCorrected || d.CorrectionText == nil || *d.CorrectionText != "正しくは B" ||
		d.CorrectionEffect == nil || *d.CorrectionEffect != ProvisionalCorrectionNone || d.CorrectionChallengeID != nil {
		t.Errorf("decision = %+v, want corrected with the text, effect none and no challenge", d)
	}
	if d.ConfirmedAt == nil || d.ConfirmedRoute == nil || *d.ConfirmedRoute != "cli" || d.ConfirmedMethod == nil || *d.ConfirmedMethod != "relayed" ||
		d.ConfirmedSession == nil || *d.ConfirmedSession != "sess-1" || d.ConfirmedQuote == nil || *d.ConfirmedQuote != "違う" {
		t.Errorf("decision = %+v, want the confirmation columns of a relayed correction", d)
	}
	c, err := s.GetChallenge(ctx, "C-1")
	if err != nil || c.Status != StatusWithdrawn {
		t.Errorf("challenge = %+v, %v; want withdrawn", c, err)
	}
	if got := challengeCount(t, s); got != before {
		t.Errorf("challenges = %d, want %d (unchanged)", got, before)
	}
}

// 直すと、作業ログに provisional_correct の 1 行が、前の状態 pending・後の状態 corrected・直しの文・effect つきで書かれる。
func TestProvisionalCorrect_WritesOneActivityLine(t *testing.T) {
	t.Parallel()
	s := pdWithdrawnStore(t, 1)
	if _, err := s.CorrectProvisionalDecision(context.Background(), "PD-1", "  正しくは B\n", relayedAttestation(t, "PD-1", "sess-1", "違う")); err != nil {
		t.Fatal(err)
	}
	lines := provisionalLines(t, s, "provisional_correct")
	if len(lines) != 1 || lines[0].EntityID != "PD-1" || lines[0].Channel != "cli" || lines[0].Verification != "relayed" {
		t.Fatalf("lines = %+v, want one provisional_correct line on PD-1", lines)
	}
	var before, after map[string]any
	if err := json.Unmarshal(lines[0].Before, &before); err != nil || !reflect.DeepEqual(before, map[string]any{"status": "pending"}) {
		t.Errorf("before = %s, want only status pending", lines[0].Before)
	}
	want := map[string]any{"status": "corrected", "correction_text": "  正しくは B\n", "correction_effect": "none", "relay_session": "sess-1", "relay_quote": "違う"}
	if err := json.Unmarshal(lines[0].After, &after); err != nil || !reflect.DeepEqual(after, want) {
		t.Errorf("after = %s, want %v", lines[0].After, want)
	}
}

// 直しの文は入力のまま（先頭・末尾の空白・改行も）保存する。
func TestProvisionalCorrect_StoresTheTextAsGiven(t *testing.T) {
	t.Parallel()
	s := pdWithdrawnStore(t, 1)
	text := "  一行目\n二行目  \n"
	if _, err := s.CorrectProvisionalDecision(context.Background(), "PD-1", text, verifiedAttestationForTest(t, "PD-1")); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListProvisionalDecisions(context.Background(), true)
	if err != nil || len(all) != 1 || all[0].CorrectionText == nil || *all[0].CorrectionText != text {
		t.Errorf("decisions = %+v, %v; want the text kept as given", all, err)
	}
}

// 直した仮決めは未確認の一覧と件数から外れ、全件の一覧には残る。
func TestProvisionalCorrect_LeavesThePendingListAndCount(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdWithdrawnStore(t, 2)
	if _, err := s.CorrectProvisionalDecision(ctx, "PD-1", "直し", verifiedAttestationForTest(t, "PD-1")); err != nil {
		t.Fatal(err)
	}
	if ids := pdPendingIDs(t, s); len(ids) != 1 || ids[0] != "PD-2" {
		t.Errorf("pending = %v, want only PD-2", ids)
	}
	ov, err := s.GetOverviewFor(ctx, nil)
	if err != nil || ov.ProvisionalPending != 1 {
		t.Errorf("ProvisionalPending = %d, %v; want 1", ov.ProvisionalPending, err)
	}
	if all, err := s.ListProvisionalDecisions(ctx, true); err != nil || len(all) != 2 {
		t.Errorf("all = %d, %v; want 2", len(all), err)
	}
}

// 完了した課題の仮決めを直すと、直しの文を本文の先頭にした新しい課題が、未分類・優先度なし・出どころ followup・元の課題を前提にして 1 件できる。
func TestProvisionalCorrect_DoneChallengeCreatesTheCorrectionChallenge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdDoneStore(t, 1)
	orig, err := s.GetChallenge(ctx, "C-1")
	if err != nil {
		t.Fatal(err)
	}
	before := challengeCount(t, s)
	text := "通知はまとめて出す"
	d, err := s.CorrectProvisionalDecision(ctx, "PD-1", text, verifiedAttestationForTest(t, "PD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != ProvisionalStatusCorrected || d.CorrectionEffect == nil || *d.CorrectionEffect != ProvisionalCorrectionNewChallenge ||
		d.CorrectionChallengeID == nil || *d.CorrectionChallengeID == "C-1" {
		t.Fatalf("decision = %+v, want corrected with effect new_challenge and the new challenge's ID", d)
	}
	if got := challengeCount(t, s); got != before+1 {
		t.Errorf("challenges = %d, want %d", got, before+1)
	}
	n, err := s.GetChallenge(ctx, *d.CorrectionChallengeID)
	if err != nil {
		t.Fatal(err)
	}
	if n.Status != StatusUnclassified || n.Priority != nil {
		t.Errorf("new challenge status/priority = %s/%v, want unclassified without a priority", n.Status, n.Priority)
	}
	if want := orig.Title + "の直し（PD-1）"; n.Title != want {
		t.Errorf("title = %q, want %q", n.Title, want)
	}
	if !strings.HasPrefix(n.Description, text) {
		t.Errorf("description = %q, want it to start with the correction text", n.Description)
	}
	for _, want := range []string{"PD-1", "C-1", "問い1", "答え1"} {
		if !strings.Contains(n.Description, want) {
			t.Errorf("description = %q, want it to mention %q", n.Description, want)
		}
	}
	var origin string
	nid, _ := parseChallengeID(n.ID)
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT origin FROM challenge WHERE id = ?`, nid).Scan(&origin)
	}); err != nil {
		t.Fatal(err)
	}
	if origin != string(ChallengeOriginFollowup) || n.FollowupOf == nil || *n.FollowupOf != "C-1" {
		t.Errorf("origin/followup_of = %s/%v, want followup / C-1", origin, n.FollowupOf)
	}
	if len(n.Dependencies) != 1 || n.Dependencies[0].ChallengeID != "C-1" {
		t.Errorf("dependencies = %+v, want only C-1", n.Dependencies)
	}
}

// 課題の作成の作業ログ（出どころ followup・followup_of）と dep_add と provisional_correct が、この順で 1 行ずつ書かれる。
func TestProvisionalCorrect_DoneChallengeWritesCreateDepAddAndCorrectLines(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdDoneStore(t, 1)
	all, err := s.ListActivities(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	base := len(all)
	d, err := s.CorrectProvisionalDecision(ctx, "PD-1", "直し", verifiedAttestationForTest(t, "PD-1"))
	if err != nil {
		t.Fatal(err)
	}
	all, err = s.ListActivities(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	added := all[base:]
	if len(added) != 3 {
		t.Fatalf("added activity lines = %+v, want 3", added)
	}
	nid := *d.CorrectionChallengeID
	if added[0].Entity != "challenge" || added[0].EntityID != nid || added[0].Action != "create" ||
		added[1].Entity != "challenge" || added[1].EntityID != nid || added[1].Action != ActivityActionDepAdd ||
		added[2].Entity != "provisional_decision" || added[2].Action != "provisional_correct" {
		t.Fatalf("lines = %+v, want create, dep_add, provisional_correct in order", added)
	}
	var create, correct map[string]any
	if err := json.Unmarshal(added[0].After, &create); err != nil || create["origin"] != "followup" || create["followup_of"] != "C-1" {
		t.Errorf("create after = %s, want origin followup and followup_of C-1", added[0].After)
	}
	if err := json.Unmarshal(added[2].After, &correct); err != nil || correct["correction_effect"] != "new_challenge" || correct["correction_challenge_id"] != nid {
		t.Errorf("correct after = %s, want effect new_challenge and the new challenge's ID", added[2].After)
	}
}

// 完了した課題の仮決めを直しても、元の課題の状態・版・計画・本番反映の記録は変わらない。
func TestProvisionalCorrect_DoneChallengeLeavesTheOriginalUntouched(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdDoneStore(t, 1)
	orig, err := s.GetChallenge(ctx, "C-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(orig.Plans) != 1 || orig.Plans[0].Version != 1 || orig.Plans[0].Body != pdDonePlanBody {
		t.Fatalf("original plans = %+v, want version 1 with body %q", orig.Plans, pdDonePlanBody)
	}
	if len(orig.Operations) == 0 {
		t.Fatal("the original challenge has no operations, want the seeded ones")
	}
	tables := []string{"task_plan", "operation", "operation_execution", "approval", "task", "hold"}
	dump := coretest.DumpTables(t, s.workspace, tables...)
	if _, err := s.CorrectProvisionalDecision(ctx, "PD-1", "直し", verifiedAttestationForTest(t, "PD-1")); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetChallenge(ctx, "C-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusDone || got.Version != orig.Version || !reflect.DeepEqual(got.Plans, orig.Plans) || !got.UpdatedAt.Equal(orig.UpdatedAt) {
		t.Errorf("original = %s v%d plans=%v, want done v%d with the same plans", got.Status, got.Version, got.Plans, orig.Version)
	}
	if !reflect.DeepEqual(got.Operations, orig.Operations) {
		t.Errorf("operations = %+v, want unchanged %+v", got.Operations, orig.Operations)
	}
	if after := coretest.DumpTables(t, s.workspace, tables...); after != dump {
		t.Errorf("plan, operation, approval, task or hold rows changed")
	}
}

// 同じ完了した課題の仮決め 2 件を順に直すと、新しい課題が 2 件できる（題名・課題の ID が別）。
func TestProvisionalCorrect_TwoDecisionsOfTheSameDoneChallengeCreateTwoChallenges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdDoneStore(t, 2)
	before := challengeCount(t, s)
	a, err := s.CorrectProvisionalDecision(ctx, "PD-1", "直し 1", verifiedAttestationForTest(t, "PD-1"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CorrectProvisionalDecision(ctx, "PD-2", "直し 2", verifiedAttestationForTest(t, "PD-2"))
	if err != nil {
		t.Fatal(err)
	}
	if got := challengeCount(t, s); got != before+2 {
		t.Errorf("challenges = %d, want %d", got, before+2)
	}
	if *a.CorrectionChallengeID == *b.CorrectionChallengeID {
		t.Fatalf("both corrections point at %s, want different challenges", *a.CorrectionChallengeID)
	}
	ca, _ := s.GetChallenge(ctx, *a.CorrectionChallengeID)
	cb, _ := s.GetChallenge(ctx, *b.CorrectionChallengeID)
	if ca.Title == cb.Title || !strings.HasSuffix(ca.Title, "の直し（PD-1）") || !strings.HasSuffix(cb.Title, "の直し（PD-2）") {
		t.Errorf("titles = %q, %q; want one per decision", ca.Title, cb.Title)
	}
}

// 直せないものは誤りで、仮決め・課題・作業ログのどれも変えない。
func TestProvisionalCorrect_RefusalsChangeNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tables := []string{"provisional_decision", "challenge", "activity", "challenge_dependency"}
	t.Run("空・空白だけの文", func(t *testing.T) {
		t.Parallel()
		s := pdDoneStore(t, 1)
		before := coretest.DumpTables(t, s.workspace, tables...)
		for _, text := range []string{"", "  ", "\n\t "} {
			if _, err := s.CorrectProvisionalDecision(ctx, "PD-1", text, verifiedAttestationForTest(t, "PD-1")); !errors.Is(err, ErrValidation) {
				t.Errorf("CorrectProvisionalDecision(%q) err = %v, want ErrValidation", text, err)
			}
			if _, _, err := s.PrepareProvisionalCorrect(ctx, "PD-1", text); !errors.Is(err, ErrValidation) {
				t.Errorf("PrepareProvisionalCorrect(%q) err = %v, want ErrValidation", text, err)
			}
		}
		if after := coretest.DumpTables(t, s.workspace, tables...); after != before {
			t.Errorf("rows changed")
		}
	})
	t.Run("在らない・形の不正な ID", func(t *testing.T) {
		t.Parallel()
		s := pdDoneStore(t, 1)
		before := coretest.DumpTables(t, s.workspace, tables...)
		for _, id := range []string{"PD-999", "PD-0", "pd-1", "C-1", "1", ""} {
			if _, err := s.CorrectProvisionalDecision(ctx, id, "直し", verifiedAttestationForTest(t, id)); !errors.Is(err, ErrNotFound) {
				t.Errorf("CorrectProvisionalDecision(%q) err = %v, want ErrNotFound", id, err)
			}
			if _, _, err := s.PrepareProvisionalCorrect(ctx, id, "直し"); !errors.Is(err, ErrNotFound) {
				t.Errorf("PrepareProvisionalCorrect(%q) err = %v, want ErrNotFound", id, err)
			}
		}
		if after := coretest.DumpTables(t, s.workspace, tables...); after != before {
			t.Errorf("rows changed")
		}
	})
	t.Run("認めた・直した仮決め", func(t *testing.T) {
		t.Parallel()
		s := pdDoneStore(t, 2)
		if _, err := s.ConfirmProvisionalDecision(ctx, "PD-1", verifiedAttestationForTest(t, "PD-1")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CorrectProvisionalDecision(ctx, "PD-2", "直し", verifiedAttestationForTest(t, "PD-2")); err != nil {
			t.Fatal(err)
		}
		before := coretest.DumpTables(t, s.workspace, tables...)
		for _, id := range []string{"PD-1", "PD-2"} {
			if _, err := s.CorrectProvisionalDecision(ctx, id, "もう一度", verifiedAttestationForTest(t, id)); !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("CorrectProvisionalDecision(%s) err = %v, want ErrInvalidTransition", id, err)
			}
			if _, _, err := s.PrepareProvisionalCorrect(ctx, id, "もう一度"); !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("PrepareProvisionalCorrect(%s) err = %v, want ErrInvalidTransition", id, err)
			}
		}
		if after := coretest.DumpTables(t, s.workspace, tables...); after != before {
			t.Errorf("rows changed")
		}
	})
	t.Run("対応待ちの課題", func(t *testing.T) {
		t.Parallel()
		s := pdStore(t, 1)
		setChallengeStatus(t, s, 1, StatusAwaitingHuman)
		before := coretest.DumpTables(t, s.workspace, tables...)
		if _, err := s.CorrectProvisionalDecision(ctx, "PD-1", "直し", verifiedAttestationForTest(t, "PD-1")); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("err = %v, want ErrInvalidTransition", err)
		}
		if _, _, err := s.PrepareProvisionalCorrect(ctx, "PD-1", "直し"); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("PrepareProvisionalCorrect err = %v, want ErrInvalidTransition", err)
		}
		if after := coretest.DumpTables(t, s.workspace, tables...); after != before {
			t.Errorf("rows changed")
		}
	})
	t.Run("別の ID・経路 invoker の本人確認", func(t *testing.T) {
		t.Parallel()
		s := pdDoneStore(t, 2)
		before := coretest.DumpTables(t, s.workspace, tables...)
		for name, att := range map[string]Attestation{"別の ID": verifiedAttestationForTest(t, "PD-2"), "invoker": invokerAttestationForTest("PD-1")} {
			if _, err := s.CorrectProvisionalDecision(ctx, "PD-1", "直し", att); !errors.Is(err, ErrVerificationRejected) {
				t.Errorf("%s: err = %v, want ErrVerificationRejected", name, err)
			}
		}
		if after := coretest.DumpTables(t, s.workspace, tables...); after != before {
			t.Errorf("rows changed")
		}
	})
}

// 直しの課題の作成の書き込み（課題・前提の辺・作業ログ）が失敗したら、直しの記録も残らない（仮決めは pending のまま。課題の数・作業ログも変わらない）。
func TestProvisionalCorrect_AFailedWriteRollsEverythingBack(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, trigger string }{
		{"課題の作成", `CREATE TRIGGER inject BEFORE INSERT ON challenge BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		{"前提の辺の作成（課題の作成の後）", `CREATE TRIGGER inject BEFORE INSERT ON challenge_dependency BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		{"作業ログ（課題の作成の後）", `CREATE TRIGGER inject BEFORE INSERT ON activity WHEN NEW.action = 'dep_add' BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		{"作業ログ（直しの記録）", `CREATE TRIGGER inject BEFORE INSERT ON activity WHEN NEW.action = 'provisional_correct' BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		{"仮決めの更新", `CREATE TRIGGER inject BEFORE UPDATE ON provisional_decision BEGIN SELECT RAISE(ABORT, 'injected'); END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			s := pdDoneStore(t, 1)
			tables := []string{"provisional_decision", "challenge", "activity", "challenge_dependency"}
			before := coretest.DumpTables(t, s.workspace, tables...)
			coretest.Exec(t, s.workspace, tc.trigger)
			if _, err := s.CorrectProvisionalDecision(ctx, "PD-1", "直し", verifiedAttestationForTest(t, "PD-1")); err == nil || !strings.Contains(err.Error(), "injected") {
				t.Fatalf("err = %v, want the injected write failure", err)
			}
			if after := coretest.DumpTables(t, s.workspace, tables...); after != before {
				t.Errorf("rows changed after the failed correction")
			}
			if ids := pdPendingIDs(t, s); len(ids) != 1 {
				t.Errorf("pending = %v, want PD-1 still pending", ids)
			}
		})
	}
}

// 経路 chat（対話の欄）の印でも直せ、経路 chat・方式 relayed で残る。宣言の chat_approvable_operations が空でも通る（承認の扱いではない）。
func TestProvisionalCorrect_ChatRouteRecordsRouteChat(t *testing.T) {
	t.Parallel()
	s := pdWithdrawnStore(t, 1)
	f := newChatFix(t, s)
	d, err := s.CorrectProvisionalDecision(context.Background(), "PD-1", "直し", f.mark(t, "PD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != ProvisionalStatusCorrected || d.ConfirmedRoute == nil || *d.ConfirmedRoute != "chat" || d.ConfirmedMethod == nil || *d.ConfirmedMethod != "relayed" ||
		d.ConfirmedSession == nil || *d.ConfirmedSession != f.turn.EngineSession || d.ConfirmedQuote == nil || *d.ConfirmedQuote != chatOwnerText {
		t.Errorf("decision = %+v, want corrected via chat/relayed with the conversation session and the owner's message", d)
	}
}

// 経路 chat で完了した課題の仮決めを直すと、作った直しの課題に、その会話が紐づく。
func TestProvisionalCorrect_ChatRouteLinksTheConversationToTheNewChallenge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdDoneStore(t, 1)
	f := newChatFix(t, s)
	d, err := s.CorrectProvisionalDecision(ctx, "PD-1", "直し", f.mark(t, "PD-1"))
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.GetChallenge(ctx, *d.CorrectionChallengeID)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.ChatSessions) != 1 || n.ChatSessions[0].EngineSession != f.turn.EngineSession {
		t.Errorf("chat sessions of the new challenge = %+v, want the conversation %s linked", n.ChatSessions, f.turn.EngineSession)
	}
}

// 本人確認の要約で見せた後の操作が、確認を待つ間に変わっていたら、ErrConflict で何も書かない（仮決めは pending のまま）。
func TestProvisionalCorrect_ExpectedEffectChangedWhileConfirmingIsAConflict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdDoneStore(t, 1)
	_, shown, err := s.PrepareProvisionalCorrect(ctx, "PD-1", "直し")
	if err != nil || shown != ProvisionalCorrectionNewChallenge {
		t.Fatalf("shown = %q, %v; want new_challenge", shown, err)
	}
	setChallengeStatus(t, s, 1, StatusWithdrawn) // 確認を待つ間に、課題が取り下げられた
	tables := []string{"provisional_decision", "challenge", "activity", "challenge_dependency"}
	before := coretest.DumpTables(t, s.workspace, tables...)
	if _, err := s.CorrectProvisionalDecisionExpecting(ctx, "PD-1", "直し", shown, verifiedAttestationForTest(t, "PD-1")); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if after := coretest.DumpTables(t, s.workspace, tables...); after != before {
		t.Errorf("rows changed after the conflicting correction")
	}
	// 見せた操作と同じなら通る。
	if d, err := s.CorrectProvisionalDecisionExpecting(ctx, "PD-1", "直し", ProvisionalCorrectionNone, verifiedAttestationForTest(t, "PD-1")); err != nil || *d.CorrectionEffect != ProvisionalCorrectionNone {
		t.Errorf("decision = %+v, %v; want corrected with effect none", d, err)
	}
}
