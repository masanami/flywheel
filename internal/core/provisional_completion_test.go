package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 人の完了の承認で見てほしいものをまとめて認め、計画にまだ入っていない直しが残っている間は断る規則
// （docs/features/supervisor-provisional-decisions.md の §9・§13・§14・決定 15・16・17・22）を、実ストアで確かめる。

// pdAwaitingStore は課題 C-1（完了確認待ち）と、そこへ種まきした未確認の見てほしいもの n 件（PD-1 から）を持つストア。
func pdAwaitingStore(t *testing.T, n int) *Store {
	t.Helper()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	createAndAdvance(t, s, StatusAwaitingCompletionApproval)
	seedPDs(t, s, n)
	return s
}

// seedPDOnChallenge は課題 cid（内部の整数）へ未確認の仮決めを 1 件足し、ID を返す。
func seedPDOnChallenge(t *testing.T, s *Store, cid int64) string {
	t.Helper()
	cyc := coretest.InsertCycle(t, s.workspace, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	return coretest.SeedProvisionalDecision(t, s.workspace, cyc, int(cid), "answer", `["他の問い"]`, "他の答え", "2026-01-01T00:00:09.000Z")
}

// markCorrected は仮決め pd を、効果 effect で confirmedAt に直した状態にする（直しの記録の行を直接置く。直す操作の規則は provisional_correct_test が確かめる）。
func markCorrected(t *testing.T, s *Store, pd string, effect ProvisionalCorrectionEffect, confirmedAt string) {
	t.Helper()
	n, _ := parseProvisionalDecisionID(pd)
	var challengeCol any
	if effect == ProvisionalCorrectionNewChallenge {
		// 直しの課題を指す。自分自身の課題でよい（この試験は直しの課題の中身を見ない）。
		challengeCol = 1
	}
	coretest.Exec(t, s.workspace,
		`UPDATE provisional_decision SET status = 'corrected', confirmed_at = ?, confirmed_route = 'cli', confirmed_method = 'tty_confirm', correction = '直し', correction_effect = ?, correction_challenge_id = ? WHERE id = ?`,
		confirmedAt, string(effect), challengeCol, n)
}

// prepareOf は PrepareApproval を読んで返す。
func prepareOf(t *testing.T, s *Store, id string) *ApprovalPreview {
	t.Helper()
	prev, err := s.PrepareApproval(context.Background(), id)
	if err != nil {
		t.Fatalf("PrepareApproval: %v", err)
	}
	return prev
}

// approveWithIDs は完了確認の承認の ② を、ids を見せた組として呼ぶ（nil は組の無い要求）。
func approveWithIDs(t *testing.T, s *Store, id string, hold bool, att Attestation, ids []string) (*Challenge, *Approval, error) {
	t.Helper()
	prev := prepareOf(t, s, id)
	req := ApprovalRequest{ChallengeID: id, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved, HoldRelease: hold, ProvisionalIDs: ids}
	if !hold {
		req.ReleaseHeads = headsForAll(prev)
	}
	return s.ExecuteApproval(context.Background(), req, att)
}

type pdStored struct {
	status                            string
	at, route, method, session, quote sql.NullString
}

func pdRowOf(t *testing.T, s *Store, pd string) pdStored {
	t.Helper()
	n, _ := parseProvisionalDecisionID(pd)
	var r pdStored
	readForTest(t, s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT status, confirmed_at, confirmed_route, confirmed_method, confirmed_session, confirmed_quote FROM provisional_decision WHERE id = ?`, n).
			Scan(&r.status, &r.at, &r.route, &r.method, &r.session, &r.quote)
	})
	return r
}

type approvalStored struct {
	id                               int64
	decidedAt, channel, verification string
	session, quote                   sql.NullString
}

func completionApprovalRow(t *testing.T, s *Store) approvalStored {
	t.Helper()
	var a approvalStored
	readForTest(t, s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT id, decided_at, channel, verification, relay_session, relay_quote FROM approval
			WHERE kind = 'completion' AND decision = 'approved' ORDER BY id DESC LIMIT 1`).Scan(&a.id, &a.decidedAt, &a.channel, &a.verification, &a.session, &a.quote)
	})
	return a
}

func confirmLines(t *testing.T, s *Store) []Activity {
	t.Helper()
	all, err := s.ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []Activity
	for _, a := range all {
		if a.Entity == "provisional_decision" && a.Action == ActivityActionProvisionalConfirm {
			out = append(out, a)
		}
	}
	return out
}

var completionTables = []string{"challenge", "approval", "provisional_decision", "activity", "operation", "task", "hold"}

// AC-015df682・AC-2be01f7d: 人が完了を承認すると（端末・relayed・対話の欄・画面。保留つき・保留なしの両方）、その課題の未確認の見てほしいものだけが、
// 承認と同じ時刻・経路・方式・会話の識別・発言の要旨で認めた状態になる。記録だけのものと、ほかの課題の仮決めは変わらない。
// 作業ログは 1 件ごとに provisional_confirm の 1 行で、まとめて認めた完了の承認の ID を持つ。
func TestProvisionalCompletionApproval_ConfirmsEveryReviewOfTheChallengeAcrossRoutes(t *testing.T) {
	t.Parallel()
	routes := []struct {
		name string
		att  func(t *testing.T, s *Store, id string) Attestation
	}{
		{"cli tty_confirm", func(t *testing.T, _ *Store, id string) Attestation { return verifiedAttestationForTest(t, id) }},
		{"cli relayed", func(t *testing.T, _ *Store, id string) Attestation {
			return relayedAttestation(t, id, "sess-7", "承認してください")
		}},
		{"chat", func(t *testing.T, s *Store, id string) Attestation { return newChatFix(t, s).mark(t, id) }},
		{"ui", func(t *testing.T, _ *Store, id string) Attestation { return uiAttestationForTest(t, id) }},
	}
	for _, rt := range routes {
		for _, hold := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/hold=%v", rt.name, hold), func(t *testing.T) {
				t.Parallel()
				s := pdAwaitingStore(t, 3)
				coretest.SetProvisionalReviewClass(t, s.workspace, "PD-3", "record_only", "", "", "") // 記録だけ
				other := createAndAdvance(t, s, StatusUnclassified)                                   // C-2（ほかの課題）
				pdOther := seedPDOnChallenge(t, s, mustParseChallengeID(t, other.ID))
				att := rt.att(t, s, "C-1")

				prev := prepareOf(t, s, "C-1")
				if got := prev.ProvisionalIDs(); len(got) != 2 || got[0] != "PD-1" || got[1] != "PD-2" {
					t.Fatalf("summary ids = %v, want [PD-1 PD-2]", got)
				}
				c, _, err := approveWithIDs(t, s, "C-1", hold, att, prev.ProvisionalIDs())
				if err != nil || c.Status != StatusDone {
					t.Fatalf("approve = %+v, %v; want done", c, err)
				}
				ap := completionApprovalRow(t, s)
				for _, pd := range []string{"PD-1", "PD-2"} {
					r := pdRowOf(t, s, pd)
					if r.status != "confirmed" || r.at.String != ap.decidedAt || r.route.String != ap.channel || r.method.String != ap.verification ||
						r.session != ap.session || r.quote != ap.quote {
						t.Errorf("%s = %+v, want confirmed with the approval's time/route/method/session/quote %+v", pd, r, ap)
					}
				}
				if ap.verification == string(VerificationRelayed) && (!ap.session.Valid || !ap.quote.Valid) {
					t.Errorf("relayed approval has no session/quote: %+v", ap)
				}
				for _, pd := range []string{"PD-3", pdOther} {
					if r := pdRowOf(t, s, pd); r.status != "pending" || r.at.Valid {
						t.Errorf("%s = %+v, want untouched pending", pd, r)
					}
				}
				lines := confirmLines(t, s)
				if len(lines) != 2 || lines[0].EntityID != "PD-1" || lines[1].EntityID != "PD-2" {
					t.Fatalf("provisional_confirm lines = %+v, want one each for PD-1 and PD-2", lines)
				}
				for _, l := range lines {
					var after map[string]any
					if err := json.Unmarshal(l.After, &after); err != nil {
						t.Fatal(err)
					}
					if after["status"] != "confirmed" || after["completion_approval"] != formatApprovalID(ap.id) {
						t.Errorf("%s after = %v, want status confirmed and completion_approval %s", l.EntityID, after, formatApprovalID(ap.id))
					}
					if l.Channel != ap.channel || l.Verification != ap.verification {
						t.Errorf("%s line route/method = %s/%s, want %s/%s", l.EntityID, l.Channel, l.Verification, ap.channel, ap.verification)
					}
				}
			})
		}
	}
}

// 見てほしいものが無い課題は、組の無い要求・空の組のどちらでも承認が通り、仮決めの作業ログは増えない。
func TestProvisionalCompletionApproval_WithoutReviewsAcceptsAMissingOrEmptySet(t *testing.T) {
	t.Parallel()
	for name, ids := range map[string][]string{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := pdAwaitingStore(t, 1)
			coretest.SetProvisionalReviewClass(t, s.workspace, "PD-1", "record_only", "", "", "")
			if c, _, err := approveWithIDs(t, s, "C-1", false, verifiedAttestationForTest(t, "C-1"), ids); err != nil || c.Status != StatusDone {
				t.Fatalf("approve = %+v, %v; want done", c, err)
			}
			if lines := confirmLines(t, s); len(lines) != 0 {
				t.Errorf("provisional_confirm lines = %+v, want none", lines)
			}
			if r := pdRowOf(t, s, "PD-1"); r.status != "pending" {
				t.Errorf("record-only decision = %+v, want pending", r)
			}
		})
	}
}

// 見せた後に増えたのが記録だけのものなら、組は変わらないので承認が通り、記録だけのものは未確認のまま残る。組の順序は問わない。
func TestProvisionalCompletionApproval_RecordOnlyAddedLaterAndSetOrderDoNotMatter(t *testing.T) {
	t.Parallel()
	s := pdAwaitingStore(t, 2)
	prev := prepareOf(t, s, "C-1")
	added := seedPDOnChallenge(t, s, 1)
	coretest.SetProvisionalReviewClass(t, s.workspace, added, "record_only", "", "", "")
	if c, _, err := approveWithIDs(t, s, "C-1", false, verifiedAttestationForTest(t, "C-1"), []string{prev.ProvisionalIDs()[1], prev.ProvisionalIDs()[0]}); err != nil || c.Status != StatusDone {
		t.Fatalf("approve = %+v, %v; want done", c, err)
	}
	if r := pdRowOf(t, s, added); r.status != "pending" {
		t.Errorf("%s = %+v, want pending", added, r)
	}
	if r := pdRowOf(t, s, "PD-1"); r.status != "confirmed" {
		t.Errorf("PD-1 = %+v, want confirmed", r)
	}
}

// AC-d9808099: 見せた組と書き込みの時点の組が違えば、ErrConflict で断り、課題・仮決め・承認・作業ログのどれも変えない
// （見せた後に見てほしいものが増えた・別の口で認めた・直した・組が無い・重複・知らない ID・形の不正）。
func TestProvisionalCompletionApproval_RefusesWhenTheShownSetDiffersAndChangesNothing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// run は、① の後に組を変える操作をして、② に渡す組を返す。
		run func(t *testing.T, s *Store, shown []string) []string
	}{
		{"見せた後に見てほしいものが 1 件増えた", func(t *testing.T, s *Store, shown []string) []string {
			seedPDOnChallenge(t, s, 1)
			return shown
		}},
		{"見せた後に別の口で 1 件認めた", func(t *testing.T, s *Store, shown []string) []string {
			if _, err := s.ConfirmProvisionalDecision(context.Background(), "PD-1", verifiedAttestationForTest(t, "PD-1")); err != nil {
				t.Fatal(err)
			}
			return shown
		}},
		{"見せた後に 1 件を直した（課題の版が進む）", func(t *testing.T, s *Store, shown []string) []string {
			if _, err := s.CorrectProvisionalDecision(context.Background(), "PD-1", "直し", verifiedAttestationForTest(t, "PD-1")); err != nil {
				t.Fatal(err)
			}
			return shown
		}},
		{"組の無い要求", func(_ *testing.T, _ *Store, _ []string) []string { return nil }},
		{"空の組", func(_ *testing.T, _ *Store, _ []string) []string { return []string{} }},
		{"足りない", func(_ *testing.T, _ *Store, shown []string) []string { return shown[:1] }},
		{"重複", func(_ *testing.T, _ *Store, _ []string) []string { return []string{"PD-1", "PD-1"} }},
		{"知らない ID", func(_ *testing.T, _ *Store, _ []string) []string { return []string{"PD-1", "PD-99"} }},
		{"形の不正", func(_ *testing.T, _ *Store, _ []string) []string { return []string{"PD-1", "x"} }},
		{"多すぎる", func(_ *testing.T, _ *Store, shown []string) []string {
			return append(append([]string{}, shown...), "PD-3")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := pdAwaitingStore(t, 2)
			prev := prepareOf(t, s, "C-1")
			ids := c.run(t, s, prev.ProvisionalIDs())
			before := coretest.DumpTables(t, s.workspace, completionTables...)
			// ExpectedVersion は ① の版のまま（直す操作では版が進むので、その場合は版の違いでも ErrConflict になる）。
			_, _, err := s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: "C-1", ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved,
				HoldRelease: true, ProvisionalIDs: ids}, verifiedAttestationForTest(t, "C-1"))
			if !errors.Is(err, ErrConflict) {
				t.Fatalf("err = %v, want ErrConflict", err)
			}
			if after := coretest.DumpTables(t, s.workspace, completionTables...); after != before {
				t.Errorf("rows changed by the refused approval")
			}
		})
	}
}

// 組の違いの断りの文は、要約を読み直す案内を持ち、コマンドを案内しない。
func TestProvisionalCompletionApproval_ConflictMessageAsksToReadTheSummaryAgain(t *testing.T) {
	t.Parallel()
	s := pdAwaitingStore(t, 1)
	_, _, err := approveWithIDs(t, s, "C-1", true, verifiedAttestationForTest(t, "C-1"), nil)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "要約を読み直して") || !strings.Contains(err.Error(), "何も変えていません") {
		t.Fatalf("err = %v, want a conflict that asks to read the summary again and says nothing changed", err)
	}
	if strings.Contains(err.Error(), "flywheel ") {
		t.Errorf("err = %v, must not point at a command", err)
	}
}

// AC-9f708d29: 経路 invoker の完了の承認（自動の完了を含む）は、仮決めに触れず、見せた組も照らさない。見てほしいものは未確認のまま既定の一覧に残る。
func TestProvisionalCompletionApproval_InvokerRouteLeavesTheReviewsPending(t *testing.T) {
	t.Parallel()
	s := pdAwaitingStore(t, 2)
	att := autoCompletionAttestation("alice", "C-1")
	if c, _, err := approveWithIDs(t, s, "C-1", false, att, []string{"PD-99"}); err != nil || c.Status != StatusDone {
		t.Fatalf("approve = %+v, %v; want done (the shown set is not compared on the invoker route)", c, err)
	}
	if ids := pdPendingIDs(t, s); len(ids) != 2 {
		t.Errorf("pending = %v, want PD-1 and PD-2 left in the default list", ids)
	}
	if lines := confirmLines(t, s); len(lines) != 0 {
		t.Errorf("provisional_confirm lines = %+v, want none", lines)
	}
}

// 計画の承認には組の照らし合わせを当てない（組を付けても無視され、承認が通る。仮決めは変わらない）。要約の組は計画の承認では空の配列。
func TestProvisionalCompletionApproval_PlanApprovalIgnoresTheSet(t *testing.T) {
	t.Parallel()
	f := newPAFixture(t, 1, false)
	seedPDOn(t, f.s, "Q", "D")
	prev := prepareOf(t, f.s, f.id)
	if ids := prev.ProvisionalIDs(); ids == nil || len(ids) != 0 {
		t.Fatalf("plan summary ids = %#v, want an empty (non-nil) slice", ids)
	}
	if _, _, err := f.s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: f.id, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved,
		ProvisionalIDs: []string{"PD-99"}}, verifiedAttestationForTest(t, f.id)); err != nil {
		t.Fatalf("plan approval with a set: %v", err)
	}
	if r := pdRowOf(t, f.s, "PD-1"); r.status != "pending" {
		t.Errorf("PD-1 = %+v, want pending", r)
	}
}

// 要約の組は、未確認の見てほしいものの ID だけ（記録だけ・確かめ済みは入らない）。見てほしいものが無ければ空の配列。
func TestPrepareApproval_ProvisionalIDsAreTheUnconfirmedReviewsOnly(t *testing.T) {
	t.Parallel()
	s := pdAwaitingStore(t, 4)
	coretest.SetProvisionalReviewClass(t, s.workspace, "PD-2", "record_only", "", "", "")
	if _, err := s.ConfirmProvisionalDecision(context.Background(), "PD-3", verifiedAttestationForTest(t, "PD-3")); err != nil {
		t.Fatal(err)
	}
	got := prepareOf(t, s, "C-1").ProvisionalIDs()
	if len(got) != 2 || got[0] != "PD-1" || got[1] != "PD-4" {
		t.Errorf("ids = %v, want [PD-1 PD-4]", got)
	}
	empty := newStoreForTest(t)
	fixedActor(t, "alice")
	createAndAdvance(t, empty, StatusAwaitingCompletionApproval)
	if ids := prepareOf(t, empty, "C-1").ProvisionalIDs(); ids == nil || len(ids) != 0 {
		t.Errorf("ids = %#v, want an empty non-nil slice", ids)
	}
}

// AC-2552220a: 完了を差し戻しても、その課題の仮決めは認めた状態にならない（進行中へ戻る・統合先を使う課題・親が直接行った完了のどれでも）。
func TestProvisionalCompletionRejection_DoesNotConfirmInAnyDestination(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setUp func(t *testing.T) *Store
		want  Status
	}{
		{"進行中へ戻る", func(t *testing.T) *Store { return pdAwaitingStore(t, 2) }, StatusInProgress},
		{"統合先を使う課題は分類済", func(t *testing.T) *Store {
			s := pdAwaitingStore(t, 2)
			coretest.Exec(t, s.workspace, `UPDATE challenge SET uses_integration = 1 WHERE id = 1`)
			return s
		}, StatusClassified},
		{"親が直接行った完了は対応待ち", func(t *testing.T) *Store {
			s := newStoreForTest(t)
			fixedActor(t, "alice")
			holdAsParentDirect(t, s, StatusClassified)
			if _, _, err := s.CompleteDirect(context.Background(), ChannelCLI, "C-1", completeDirectInput("https://example.com/1")); err != nil {
				t.Fatal(err)
			}
			seedPDs(t, s, 2)
			return s
		}, StatusAwaitingHuman},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := c.setUp(t)
			rejectCompletionNow(t, s, "C-1", "直す")
			if got := challengeStatusOf(t, s, "C-1"); got != c.want {
				t.Fatalf("status = %s, want %s", got, c.want)
			}
			if ids := pdPendingIDs(t, s); len(ids) != 2 {
				t.Errorf("pending = %v, want PD-1 and PD-2 unchanged", ids)
			}
			if lines := confirmLines(t, s); len(lines) != 0 {
				t.Errorf("provisional_confirm lines = %+v, want none", lines)
			}
		})
	}
}

func challengeStatusOf(t *testing.T, s *Store, id string) Status {
	t.Helper()
	c, err := s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c.Status
}

// 書き込みの途中が失敗したら、承認も仮決めの更新も作業ログも、release の承認も、全部巻き戻る（1 件目・2 件目の更新・作業ログの行・後に続く release の承認の行）。
func TestProvisionalCompletionApproval_AFailedWriteRollsEverythingBack(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, trigger string }{
		{"2 件目の仮決めの更新", `CREATE TRIGGER inject BEFORE UPDATE ON provisional_decision WHEN NEW.id = 2 BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		{"作業ログ（仮決めを認めた行）", `CREATE TRIGGER inject BEFORE INSERT ON activity WHEN NEW.action = 'provisional_confirm' BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		{"後に続く release の承認の行", `CREATE TRIGGER inject BEFORE INSERT ON approval WHEN NEW.operation_id IS NOT NULL BEGIN SELECT RAISE(ABORT, 'injected'); END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			fixedActor(t, "alice")
			c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
			seedPDs(t, s, 2)
			before := coretest.DumpTables(t, s.workspace, completionTables...)
			coretest.Exec(t, s.workspace, tc.trigger)
			if _, _, err := approveCompletion(t, s, c.ID, false, verifiedAttestationForTest(t, c.ID)); err == nil || !strings.Contains(err.Error(), "injected") {
				t.Fatalf("err = %v, want the injected write failure", err)
			}
			if after := coretest.DumpTables(t, s.workspace, completionTables...); after != before {
				t.Errorf("rows changed after the failed approval")
			}
			if got := challengeStatusOf(t, s, c.ID); got != StatusAwaitingCompletionApproval {
				t.Errorf("status = %s, want awaiting_completion_approval", got)
			}
		})
	}
}

// --- 直しが残っている間（決定 16） ---

// directCompletionWithCorrection は課題 C-1（親が直接行った完了で完了確認待ち）と、計画を作り直す直しが残っている仮決め PD-1・未確認の仮決め PD-2 を持つストア。
// 計画が無いので、直しは全部が計画に入っていない。
func directCompletionWithCorrection(t *testing.T) *Store {
	t.Helper()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	createAndAdvance(t, s, StatusClassified)
	seedPDs(t, s, 2)
	if _, err := s.CorrectProvisionalDecision(context.Background(), "PD-1", "直し", verifiedAttestationForTest(t, "PD-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HoldChallenge(context.Background(), ChannelCLI, "C-1", HoldInput{Question: "親が直接行う", Kind: string(HoldKindParentDirect)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CompleteDirect(context.Background(), ChannelCLI, "C-1", completeDirectInput("https://example.com/1")); err != nil {
		t.Fatal(err)
	}
	return s
}

// AC-ed740d11: 計画にまだ入っていない直しが残る課題の完了は、人の承認（保留つき・保留なし・どの経路でも）で成立しない。invalid_transition で、
// 文に件数と差し戻せば計画を作り直せることが書かれ、課題・仮決め・承認・作業ログは変わらない。要約の読み取りは成功し、承認できないことを返す。
func TestCompletionApproval_RefusesWhileCorrectionsRemain(t *testing.T) {
	t.Parallel()
	atts := map[string]func(t *testing.T, s *Store) Attestation{
		"cli":  func(t *testing.T, _ *Store) Attestation { return verifiedAttestationForTest(t, "C-1") },
		"chat": func(t *testing.T, s *Store) Attestation { return newChatFix(t, s).mark(t, "C-1") },
		"ui":   func(t *testing.T, _ *Store) Attestation { return uiAttestationForTest(t, "C-1") },
	}
	for name, mk := range atts {
		for _, hold := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/hold=%v", name, hold), func(t *testing.T) {
				t.Parallel()
				s := directCompletionWithCorrection(t)
				prev := prepareOf(t, s, "C-1")
				if prev.CorrectionsNotInPlan != 1 {
					t.Fatalf("CorrectionsNotInPlan = %d, want 1", prev.CorrectionsNotInPlan)
				}
				cerr := prev.CheckApprovable()
				if !errors.Is(cerr, ErrInvalidTransition) {
					t.Fatalf("CheckApprovable = %v, want ErrInvalidTransition", cerr)
				}
				before := coretest.DumpTables(t, s.workspace, completionTables...)
				_, _, err := s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: "C-1", ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved,
					HoldRelease: hold, ProvisionalIDs: prev.ProvisionalIDs()}, mk(t, s))
				if !errors.Is(err, ErrInvalidTransition) || !strings.Contains(err.Error(), "1 件") || !strings.Contains(err.Error(), "差し戻すと、直しを入れて計画を作り直せます") {
					t.Fatalf("err = %v, want invalid_transition naming 1 correction and that rejecting replans", err)
				}
				if strings.Contains(err.Error(), "flywheel ") {
					t.Errorf("err = %v, must not point at a command", err)
				}
				if after := coretest.DumpTables(t, s.workspace, completionTables...); after != before {
					t.Errorf("rows changed by the refused approval")
				}
			})
		}
	}
}

// 直しの数え方は、計画を作る判断点の区画「仮決めの直し」と同じ（共通の関数）。効果が replan の直しだけを、最新の計画の作成時刻より後のものだけ数える
// （同時刻は計画に入っている側。計画が無ければ全部。new_challenge・none は数えない）。直しの後に新しい計画ができれば、残っていない。
func TestCorrectionsNotInPlan_CountsLikeTheJ2SectionAtTheBoundaries(t *testing.T) {
	t.Parallel()
	const planAt = "2026-02-01T00:00:00.000Z"
	cases := []struct {
		name        string
		effect      ProvisionalCorrectionEffect
		plan        bool
		correctedAt string
		want        int
	}{
		{"計画が無い", ProvisionalCorrectionReplan, false, "2026-01-01T00:00:00.000Z", 1},
		{"計画より前", ProvisionalCorrectionReplan, true, "2026-01-31T23:59:59.999Z", 0},
		{"計画と同時刻", ProvisionalCorrectionReplan, true, planAt, 0},
		{"計画の 1 ミリ秒後", ProvisionalCorrectionReplan, true, "2026-02-01T00:00:00.001Z", 1},
		{"new_challenge は数えない", ProvisionalCorrectionNewChallenge, false, "2026-01-01T00:00:00.000Z", 0},
		{"none は数えない", ProvisionalCorrectionNone, false, "2026-01-01T00:00:00.000Z", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := pdAwaitingStore(t, 1)
			if c.plan {
				coretest.Exec(t, s.workspace, `INSERT INTO task_plan (challenge_id, version, body, created_at) VALUES (1, 1, 'plan', ?)`, planAt)
			}
			markCorrected(t, s, "PD-1", c.effect, c.correctedAt)
			prev := prepareOf(t, s, "C-1")
			var noteItems int
			readForTest(t, s, func(tx *sql.Tx) error {
				n, err := loadProvisionalCorrectionNote(context.Background(), tx, 1)
				if n != nil {
					noteItems = len(n.Items)
				}
				return err
			})
			if prev.CorrectionsNotInPlan != c.want || noteItems != c.want {
				t.Errorf("approval count = %d, J2 section items = %d, want both %d", prev.CorrectionsNotInPlan, noteItems, c.want)
			}
			if err := prev.CheckApprovable(); (err != nil) != (c.want > 0) {
				t.Errorf("CheckApprovable = %v, want an error exactly when %d > 0", err, c.want)
			}
		})
	}
}

// 直しの後に新しい計画の版ができたら（計画を作り直して承認した後）、直しは残っていない。承認が通り、未確認の見てほしいものは認められる。
func TestCompletionApproval_PassesOnceANewPlanIncludesTheCorrection(t *testing.T) {
	t.Parallel()
	s := pdAwaitingStore(t, 2)
	markCorrected(t, s, "PD-1", ProvisionalCorrectionReplan, "2026-02-01T00:00:00.000Z")
	if err := prepareOf(t, s, "C-1").CheckApprovable(); err == nil {
		t.Fatal("CheckApprovable = nil with a correction not in the plan")
	}
	coretest.Exec(t, s.workspace, `INSERT INTO task_plan (challenge_id, version, body, created_at) VALUES (1, 1, 'plan', '2026-03-01T00:00:00.000Z')`)
	if c, _, err := approveCompletion(t, s, "C-1", true, verifiedAttestationForTest(t, "C-1")); err != nil || c.Status != StatusDone {
		t.Fatalf("approve = %+v, %v; want done", c, err)
	}
	if r := pdRowOf(t, s, "PD-2"); r.status != "confirmed" {
		t.Errorf("PD-2 = %+v, want confirmed with the completion", r)
	}
	if r := pdRowOf(t, s, "PD-1"); r.status != "corrected" {
		t.Errorf("PD-1 = %+v, want still corrected", r)
	}
}

// 差し戻しの行き先の条件（遷移表）: 直しの条件を持つ行は T15 だけで、閉包の検査は条件つきの行き先も辿る。
func TestTable_T15AloneHasTheCorrectionsDestination(t *testing.T) {
	t.Parallel()
	tr, ok := Lookup(StatusAwaitingCompletionApproval, OpReject)
	if !ok || tr.ID != "T15" || tr.Target.IfCorrectionsNotInPlan != StatusClassified {
		t.Fatalf("T15 = %+v, ok=%v, want IfCorrectionsNotInPlan = classified", tr, ok)
	}
	for _, row := range Table {
		if row.ID != "T15" && row.Target.IfCorrectionsNotInPlan != NoStatus {
			t.Errorf("%s has IfCorrectionsNotInPlan = %q, want only T15", row.ID, row.Target.IfCorrectionsNotInPlan)
		}
	}
	bad := []Transition{{ID: "Tx", From: StatusUnclassified, Op: OpClassify, Target: TransitionTarget{Fixed: StatusClassified, IfCorrectionsNotInPlan: Status("no_such_status")}}}
	if got := UnknownStatusesReferencedByTable(bad, StatusVocabulary); len(got) != 1 {
		t.Errorf("UnknownStatusesReferencedByTable = %v, want the unknown destination reported", got)
	}
}

// AC-02b521a7: 計画にまだ入っていない直しがある課題を差し戻すと、行き先が統合先の使用や親が直接行った完了かに関わらず、課題は計画の作り直し（分類済）へ戻る。
// 新しい保留を立てず、済みのタスクは残り、仮決めは認めた状態にならない。作り直しの印が付き、計画を作る判断点の入力に「仮決めの直し」と差し戻しの理由が入る。
func TestCompletionRejection_WithCorrectionsGoesBackToReplanning(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"ふつう", "統合先を使う", "親が直接行った完了"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			var s *Store
			var f *paFixture
			if kind == "親が直接行った完了" {
				s = directCompletionWithCorrection(t)
			} else {
				f = newPAFixture(t, 1, kind == "統合先を使う")
				if err := f.approve(t, ttyAtt(t, f.id)); err != nil {
					t.Fatal(err)
				}
				s = f.s
				f.setTaskStatus(t, f.tasks(t)[0].Key, TaskStatusDone)
				f.setChallengeStatus(t, StatusAwaitingCompletionApproval)
				seedPDOn(t, s, "Q", "D")
				seedPDOn(t, s, "Q2", "D2")
				markCorrected(t, s, "PD-1", ProvisionalCorrectionReplan, "2999-01-01T00:00:00.000Z")
			}
			holdsBefore, doneBefore := pdCountRows(t, s, `SELECT COUNT(*) FROM hold`), pdCountRows(t, s, `SELECT COUNT(*) FROM task WHERE status = 'done'`)
			rejectCompletionNow(t, s, "C-1", "REJECT-REASON")
			if got := challengeStatusOf(t, s, "C-1"); got != StatusClassified {
				t.Fatalf("status = %s, want classified", got)
			}
			if n := pdCountRows(t, s, `SELECT COUNT(*) FROM hold`); n != holdsBefore {
				t.Errorf("holds = %d, want %d (no new hold)", n, holdsBefore)
			}
			if n := pdCountRows(t, s, `SELECT COUNT(*) FROM task WHERE status = 'done'`); n != doneBefore {
				t.Errorf("done tasks = %d, want %d (kept)", n, doneBefore)
			}
			if r := pdRowOf(t, s, "PD-2"); r.status != "pending" {
				t.Errorf("PD-2 = %+v, want pending", r)
			}
			var replanned bool
			readForTest(t, s, func(tx *sql.Tx) (err error) {
				replanned, err = replannedAfterApproval(context.Background(), tx, 1)
				return
			})
			if !replanned {
				t.Errorf("replannedAfterApproval = false, want true (the replan mark)")
			}
			if f == nil {
				return
			}
			in, _ := f.j2Input(t, paPlanOut(1, kind == "統合先を使う"))
			if _, ok := j2SectionText(in, ProvisionalCorrectionSectionLabel); !ok {
				t.Errorf("J2 input lacks the section %q:\n%s", ProvisionalCorrectionSectionLabel, allSectionsText(in.Sections))
			}
			rej, ok := j2SectionText(in, CompletionRejectionsForReplanSectionLabel)
			if !ok || !strings.Contains(rej, "REJECT-REASON") {
				t.Fatalf("J2 input lacks the rejection reason in %q:\n%s", CompletionRejectionsForReplanSectionLabel, allSectionsText(in.Sections))
			}
			if got := strings.Contains(rej, "済みのタスクはやり直さず"); got != (kind == "統合先を使う") {
				t.Errorf("section keeps-done-tasks sentence = %v for %s:\n%s", got, kind, rej)
			}
		})
	}
}

// 直しが残っていない課題の差し戻しの行き先は変わらない（直接の完了は対応待ち・統合先を使う課題は分類済・ほかは進行中）。
// 効果が new_challenge の直しや、計画に入った直しがあっても同じ。
func TestCompletionRejection_WithoutRemainingCorrectionsKeepsTheDestinations(t *testing.T) {
	t.Parallel()
	s := pdAwaitingStore(t, 1)
	markCorrected(t, s, "PD-1", ProvisionalCorrectionNewChallenge, "2999-01-01T00:00:00.000Z")
	rejectCompletionNow(t, s, "C-1", "直す")
	if got := challengeStatusOf(t, s, "C-1"); got != StatusInProgress {
		t.Errorf("status = %s, want in_progress", got)
	}
}

func pdCountRows(t *testing.T, s *Store, q string) int {
	t.Helper()
	var n int
	readForTest(t, s, func(tx *sql.Tx) error { return tx.QueryRow(q).Scan(&n) })
	return n
}

// --- 自動の完了・委譲・検証・main マージ（決定 17） ---

func seedReviewsOn(t *testing.T, s *Store, cid string, n int) {
	t.Helper()
	cyc := coretest.InsertCycle(t, s.workspace, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	for i := 1; i <= n; i++ {
		coretest.SeedProvisionalDecision(t, s.workspace, cyc, int(mustParseChallengeID(t, cid)), "answer", fmt.Sprintf(`["問い%d"]`, i), "答え", fmt.Sprintf("2026-01-01T00:00:%02d.000Z", i))
	}
}

// AC-8939ca61・AC-9f708d29: 未確認の見てほしいものがあっても、完了の検証を満たした課題は自動で完了する。仮決めは未確認のまま既定の一覧に残る。
func TestCompleteWithoutApproval_CompletesWithPendingReviewsAndLeavesThemPending(t *testing.T) {
	t.Parallel()
	f := newAutoCompletionFixture(t)
	seedReviewsOn(t, f.s, f.cid, 3)
	if _, err := f.s.VerifyAutoJ5(context.Background(), f.autoInput(t)); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, f.cid); got != StatusDone {
		t.Fatalf("status = %s, want done", got)
	}
	if ids := pdPendingIDs(t, f.s); len(ids) != 3 {
		t.Errorf("pending = %v, want the 3 reviews left in the default list", ids)
	}
	if lines := confirmLines(t, f.s); len(lines) != 0 {
		t.Errorf("provisional_confirm lines = %+v, want none", lines)
	}
}

// AC-ed740d11: 計画にまだ入っていない直しがある課題は、完了の検証を満たしても自動の完了が成立せず、完了確認待ちに残る（承認の記録も増えない）。
func TestCompleteWithoutApproval_StaysAwaitingWhileCorrectionsRemain(t *testing.T) {
	t.Parallel()
	f := newAutoCompletionFixture(t)
	seedReviewsOn(t, f.s, f.cid, 2)
	markCorrected(t, f.s, "PD-1", ProvisionalCorrectionReplan, "2999-01-01T00:00:00.000Z")
	if _, err := f.s.VerifyAutoJ5(context.Background(), f.autoInput(t)); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, f.cid); got != StatusAwaitingCompletionApproval {
		t.Fatalf("status = %s, want awaiting_completion_approval", got)
	}
	if rows := f.approvalRows(t); len(rows) != 0 {
		t.Errorf("approval rows = %v, want none", rows)
	}
	if r := pdRowOf(t, f.s, "PD-2"); r.status != "pending" {
		t.Errorf("PD-2 = %+v, want pending", r)
	}
}

// AC-4116e33d（検証）: 未確認の見てほしいものがあっても、完了の検証は同じ結果になる（満たした → 完了確認待ちへ進む）。
func TestVerification_ProceedsToCompletionApprovalWithPendingReviews(t *testing.T) {
	t.Parallel()
	f := newAutoCompletionFixture(t)
	seedReviewsOn(t, f.s, f.cid, 2)
	in := f.autoInput(t)
	in.CompleteWithoutApproval = false
	if _, err := f.s.VerifyAutoJ5(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, f.cid); got != StatusAwaitingCompletionApproval {
		t.Fatalf("status = %s, want awaiting_completion_approval", got)
	}
	if ids := pdPendingIDs(t, f.s); len(ids) != 2 {
		t.Errorf("pending = %v, want 2", ids)
	}
}

// AC-4116e33d（委譲）: 未確認の見てほしいものがある課題でも、委譲は同じように始まる。
func TestRunDelegation_StartsWithPendingReviews(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	seedReviewsOn(t, f.s, id, 2)
	if _, err := f.run(t, nil); err != nil {
		t.Fatalf("RunDelegation: %v", err)
	}
	if runs := f.delegateRuns(t); len(runs) != 1 {
		t.Fatalf("delegate runs = %d, want 1", len(runs))
	}
}

// AC-4116e33d（main マージ）: 未確認の見てほしいものがあっても、周は満たした課題を自動で完了にし、次のラウンドで委譲先へ「入れてよい」を返す
// （仮決めの無い課題の TestRunCycle_MetCompletesWithoutApprovalAndReturnsLandInTheNextRound と同じ結果）。
func TestRunCycle_MergesAndLandsWithPendingReviews(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newAutoCompletionFixture(t)
	seedReviewsOn(t, f.s, f.cid, 3)
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	addRunningContractRun(t, f.s, "ext-9")
	pr := openPR()
	pr.URL, pr.HeadSHA = reviewPRURL, reviewContentArtifact.Ref
	calls := 0
	wait := func(wctx context.Context, _ time.Duration) error {
		calls++
		if calls >= 2 {
			return context.Canceled
		}
		return wctx.Err()
	}
	in := f.delegateCycleInput(routedClient{ContractClient: f.client, running: map[string]bool{"ext-9": true}}, wait, &fakeRelease{pr: pr})
	in.Invoker = &cycleFakeInvoker{handle: func(c cycleCall) JudgmentLaunchOutput {
		if c.Judgment == JudgmentJ5 {
			return j5Out("met", nil, nil)
		}
		return JudgmentLaunchOutput{Result: RunResultErrored}
	}}
	_, _ = f.s.RunCycle(ctx, in)
	if got := f.status(t, f.cid); got != StatusDone {
		t.Fatalf("status = %s, want done", got)
	}
	if got := f.approvalRows(t); len(got) != 2 || !strings.HasPrefix(got[0], "completion/approved/invoker/none/") || !strings.HasPrefix(got[1], "release/approved/invoker/none/") {
		t.Fatalf("approval rows = %v, want the completion and the release approved by the invoker channel", got)
	}
	lands := 0
	for _, r := range f.client.resumes {
		if strings.Contains(strings.Join(r, " "), "--choice land") {
			lands++
		}
	}
	if lands != 1 {
		t.Fatalf("land returned %d times, want 1 (resumes %v)", lands, f.client.resumes)
	}
	if ids := pdPendingIDs(t, f.s); len(ids) != 3 {
		t.Errorf("pending = %v, want the 3 reviews still pending", ids)
	}
}
