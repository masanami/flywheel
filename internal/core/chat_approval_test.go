package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// docs/features/core-redesign-s4d.md S4d-1「欄から受ける承認・回答」（AC-107・109・112〜118・130・132〜139・142）。
// 実ストアで確かめる。会話・発言の投入は PostChatMessage などの core の API を使う。

const chatOwnerText = "反映してください。予算も上げて"

type chatFix struct {
	s    *Store
	turn *ChatTurn
}

// newChatFix は会話を 1 つ開き、オーナーの発言 1 つと、進行中の返事を作る（印の発言への返事が進行中の状態）。
func newChatFix(t *testing.T, s *Store) *chatFix {
	t.Helper()
	turn, err := s.PostChatMessageWithEngine(context.Background(), chatOwnerText, nil, nil, "claude")
	if err != nil {
		t.Fatalf("PostChatMessage: %v", err)
	}
	return &chatFix{s: s, turn: turn}
}

// mark はこの会話・この発言の印から経路 chat の Attestation を作る。
func (f *chatFix) mark(t *testing.T, id string) Attestation {
	t.Helper()
	return f.markOf(t, f.turn.EngineSession, id)
}

func (f *chatFix) markOf(t *testing.T, session, id string) Attestation {
	t.Helper()
	att, err := Verify(ChannelChat, NewChatMarkVerifier(session), "s", id)
	if err != nil {
		t.Fatalf("Verify(chat, relayed) error = %v", err)
	}
	return att
}

func writeChatDecl(t *testing.T, s *Store, content string) {
	t.Helper()
	dir := filepath.Join(s.workspace, ".flywheel")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func challengeVersion(t *testing.T, s *Store, id string) (version int, status Status) {
	t.Helper()
	cid, _ := parseChallengeID(id)
	var st string
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT version, status FROM challenge WHERE id = ?`, cid).Scan(&version, &st)
	}); err != nil {
		t.Fatal(err)
	}
	return version, Status(st)
}

func approveCompletion(t *testing.T, s *Store, id string, hold bool, att Attestation) (*Challenge, *Approval, error) {
	t.Helper()
	prev, err := s.PrepareApproval(context.Background(), id)
	if err != nil {
		t.Fatalf("PrepareApproval: %v", err)
	}
	// 端末・画面と同じく、① が見せた見てほしいものの組をそのまま ② へ渡す。
	req := ApprovalRequest{ChallengeID: id, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved, HoldRelease: hold, ProvisionalIDs: prev.ProvisionalIDs()}
	if !hold {
		req.ReleaseHeads = headsForAll(prev)
	}
	return s.ExecuteApproval(context.Background(), req, att)
}

func opState(t *testing.T, s *Store, opID string) string {
	t.Helper()
	oid, _ := parseOperationID(opID)
	st, _ := opStateReason(t, s, oid)
	return st
}

// AC-107・AC-109・AC-130: 既定の宣言で、反映の承認を含む完了確認が成立し、記録の発言は印の発言の body、
// 会話の識別は印の会話の識別になる。
func TestChatApproval_CompletionWithReleaseRecordsTheOwnerMessageAndSession(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c, releases, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	f := newChatFix(t, s)

	c2, approval, err := approveCompletion(t, s, c.ID, false, f.mark(t, c.ID))
	if err != nil {
		t.Fatalf("ExecuteApproval error = %v", err)
	}
	if c2.Status != StatusDone {
		t.Errorf("status = %q, want done", c2.Status)
	}
	for _, r := range releases {
		if got := opState(t, s, r.ID); got != "approved" {
			t.Errorf("release %s state = %q, want approved", r.ID, got)
		}
	}
	if approval.Channel != "chat" || approval.Verification != "relayed" {
		t.Errorf("approval channel/verification = %q/%q, want chat/relayed", approval.Channel, approval.Verification)
	}
	if approval.RelayQuote == nil || *approval.RelayQuote != chatOwnerText || approval.RelaySession == nil || *approval.RelaySession != f.turn.EngineSession {
		t.Errorf("returned relay = %v/%v, want %q/%q", approval.RelaySession, approval.RelayQuote, f.turn.EngineSession, chatOwnerText)
	}
	// 完了確認と、release ごとの承認のすべての記録に、同じ文面・会話の識別が入る。
	rows := 0
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rs, err := tx.Query(`SELECT channel, verification, relay_session, relay_quote FROM approval`)
		if err != nil {
			return err
		}
		defer func() { _ = rs.Close() }()
		for rs.Next() {
			var ch, v, sess, quote sql.NullString
			if err := rs.Scan(&ch, &v, &sess, &quote); err != nil {
				return err
			}
			rows++
			if ch.String != "chat" || v.String != "relayed" || sess.String != f.turn.EngineSession || quote.String != chatOwnerText {
				t.Errorf("approval row = %v/%v/%v/%v", ch, v, sess, quote)
			}
		}
		return rs.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if rows != 1+len(releases) {
		t.Errorf("approval rows = %d, want %d", rows, 1+len(releases))
	}
	after := lastAfter(t, s, c.ID)
	if after["relay_session"] != f.turn.EngineSession || after["relay_quote"] != chatOwnerText {
		t.Errorf("activity after = %v, want relay_session/relay_quote from the store", after)
	}
}

// rejectedAndUnchanged は err が断りで、課題の状態と版が変わっていない（AC-113）ことを確かめる。
func rejectedAndUnchanged(t *testing.T, s *Store, id string, err error, wantIs error, v0 int, st0 Status) {
	t.Helper()
	if !errors.Is(err, ErrVerificationRejected) || (wantIs != nil && !errors.Is(err, wantIs)) {
		t.Fatalf("error = %v, want ErrVerificationRejected (and %v)", err, wantIs)
	}
	if v, st := challengeVersion(t, s, id); v != v0 || st != st0 {
		t.Errorf("challenge = v%d/%s, want unchanged v%d/%s", v, st, v0, st0)
	}
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error { return tx.QueryRow(`SELECT COUNT(*) FROM approval`).Scan(&n) }); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("approval rows = %d, want 0", n)
	}
}

// 印の検査（AC-112・115 と、会話の識別だけの印の検査）。断るときは課題の状態を変えない（AC-113）。
func TestChatApproval_MarkChecksRejectAndChangeNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		arrange func(t *testing.T, f *chatFix) Attestation
	}{
		{"AC-112 会話が閉じている", func(t *testing.T, f *chatFix) Attestation {
			if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec(`UPDATE chat_session SET closed_at = '2026-11-22T00:00:00Z'`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return f.mark(t, "")
		}},
		{"AC-115 返事が進行中でない", func(t *testing.T, f *chatFix) Attestation {
			if err := f.s.FinishChatReplyWithUsage(context.Background(), f.turn.ReplyMessageID, ChatStateDone, nil, nil); err != nil {
				t.Fatal(err)
			}
			return f.mark(t, "")
		}},
		{"最後のオーナーの発言への返事が進行中でない（前の返事だけが進行中）", func(t *testing.T, f *chatFix) Attestation {
			if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
				_, err := tx.Exec(`INSERT INTO chat_message (session_id, role, body, state, created_at) VALUES (?, 'owner', '次の発言', 'done', '2026-11-22T00:00:00.000Z')`, f.turn.SessionID)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return f.mark(t, "")
		}},
		{"印の会話がストアに無い", func(t *testing.T, f *chatFix) Attestation {
			return f.markOf(t, "00000000-0000-4000-8000-000000000000", "")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			fixedActor(t, "alice")
			c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
			f := newChatFix(t, s)
			att := tt.arrange(t, f)
			// 印の 2 値は空でないので Verify は通り、core の処理が断る。対象の ID は Verify の後に差し替えられないので作り直す。
			att.target = c.ID
			v0, st0 := challengeVersion(t, s, c.ID)
			_, _, err := approveCompletion(t, s, c.ID, false, att)
			rejectedAndUnchanged(t, s, c.ID, err, ErrChatMarkInvalid, v0, st0)
		})
	}
}

// 空の印（FLYWHEEL_CHAT_SESSION が空）は、Verify が断る。
func TestChatApproval_BlankMarkIsRejectedByVerify(t *testing.T) {
	t.Parallel()
	for _, session := range []string{"", "  "} {
		_, err := Verify(ChannelChat, NewChatMarkVerifier(session), "s", "C-1")
		if !errors.Is(err, ErrRelayEvidenceMissing) || !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("Verify(%q) error = %v, want ErrRelayEvidenceMissing", session, err)
		}
	}
}

// 印の Verifier は経路 chat だけに使え、chat の経路は印の Verifier だけを受ける（手がかりを偽れない）。
func TestChatApproval_MarkVerifierAndChannelArePairedOnly(t *testing.T) {
	t.Parallel()
	if _, err := Verify(ChannelCLI, NewChatMarkVerifier("s"), "s", "C-1"); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("mark verifier on cli: error = %v, want ErrVerificationRejected", err)
	}
	fv := &fakeVerifier{method: VerificationRelayed, actor: "alice", evidence: RelayEvidence{Session: "s", Quote: "偽の発言"}}
	if _, err := Verify(ChannelChat, fv, "s", "C-1"); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("fake verifier on chat: error = %v, want ErrVerificationRejected", err)
	}
	if fv.confirmCalls != 0 {
		t.Error("Confirm was called for a rejected pair")
	}
}

// AC-118: 1 つの発言への返事が進行中の間に、承認のコマンドと予算の増額のコマンドを続けて実行すると、どちらも成立する。
func TestChatApproval_ApproveThenRaiseBudgetUnderOneMessage(t *testing.T) {
	t.Parallel()
	d := newDelegateFixture(t)
	s := d.s
	id := d.newInProgress(t, "t", "P1", budgetSpec(50, 30))
	d.mustRun(t, nil)
	d.refreshInProgress(t, id)
	pc := createAndAdvance(t, s, StatusAwaitingPlanApproval)
	insertPlanRowForTest(t, s, pc.ID, 1, "x")
	f := newChatFix(t, s)

	pprev, err := s.PrepareApproval(context.Background(), pc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: pc.ID, ExpectedVersion: pprev.Version, Decision: ApprovalDecisionApproved}, f.mark(t, pc.ID)); err != nil {
		t.Fatalf("approve error = %v", err)
	}
	bprev, err := s.PrepareBudgetForTask(context.Background(), id, "", d.agent, 80, nil)
	if err != nil {
		t.Fatal(err)
	}
	ap, err := s.ExecuteBudget(context.Background(), BudgetRequest{ChallengeID: id, ExpectedVersion: bprev.Version, PlanVersion: bprev.PlanVersion, ImplUSD: 80}, f.mark(t, id))
	if err != nil {
		t.Fatalf("budget error = %v", err)
	}
	if ap.Channel != "chat" || ap.RelayQuote == nil || *ap.RelayQuote != chatOwnerText || ap.RelaySession == nil || *ap.RelaySession != f.turn.EngineSession {
		t.Errorf("budget approval = %+v, want chat with the owner message", ap)
	}
	if _, st := challengeVersion(t, s, pc.ID); st != StatusInProgress {
		t.Errorf("plan-approved challenge status = %q, want in_progress", st)
	}
}

// AC-132・AC-133・AC-137: chat_approvable_operations が空の一覧のとき、反映の承認を含む完了確認は断られ、
// 反映を保留にした完了確認は成立する。断りの文言はターミナルで行う旨。
func TestChatApproval_EmptyListRejectsCompletionWithReleaseButAcceptsHold(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	writeChatDecl(t, s, `{"chat_approvable_operations": []}`)
	c, releases, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	f := newChatFix(t, s)

	v0, st0 := challengeVersion(t, s, c.ID)
	_, _, err := approveCompletion(t, s, c.ID, false, f.mark(t, c.ID))
	rejectedAndUnchanged(t, s, c.ID, err, ErrChatNotApprovable, v0, st0)
	if !strings.Contains(err.Error(), "対話の欄からは承認できません。ターミナルで行ってください") {
		t.Errorf("error text = %q, want the terminal guidance", err.Error())
	}
	for _, r := range releases {
		if got := opState(t, s, r.ID); got != "pending" {
			t.Errorf("release %s state = %q, want pending", r.ID, got)
		}
	}

	c2, _, err := approveCompletion(t, s, c.ID, true, f.mark(t, c.ID))
	if err != nil {
		t.Fatalf("hold approval error = %v", err)
	}
	if c2.Status != StatusDone {
		t.Errorf("status = %q, want done", c2.Status)
	}
	for _, r := range releases {
		if got := opState(t, s, r.ID); got != "pending" {
			t.Errorf("release %s state = %q, want pending (held)", r.ID, got)
		}
	}
}

func approveOp(t *testing.T, s *Store, opID string, att Attestation) error {
	t.Helper()
	prev, err := s.PrepareOperationApproval(context.Background(), opID)
	if err != nil {
		t.Fatalf("PrepareOperationApproval: %v", err)
	}
	_, _, err = s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
		OperationID: opID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved, HeadSHA: "head1",
	}, att)
	return err
}

// AC-134〜136・AC-138・AC-139: 宣言に項目が無ければ、すべての種類の承認が成立する。宣言で外した種類の承認は断られ、
// 差し戻しは種類によらず成立する。宣言に足した種類の承認は成立する。
func TestChatApproval_OperationKindsFollowTheDeclaration(t *testing.T) {
	t.Parallel()
	allKinds := []string{"release", "delete", "external_send", "other"}

	// 項目が無い宣言（ファイルなし・項目の無いファイル）では、4 種類とも成立し、経路 chat と発言が残る。
	for _, decl := range []struct{ name, content string }{{"no agent.json", ""}, {"no key", `{"version": 1}`}} {
		for _, kind := range allKinds {
			t.Run("default ("+decl.name+") accepts "+kind, func(t *testing.T) {
				t.Parallel()
				s := newStoreForTest(t)
				fixedActor(t, "alice")
				if decl.content != "" {
					writeChatDecl(t, s, decl.content)
				}
				c := createAndAdvance(t, s, StatusUnclassified)
				op := createPendingOperation(t, s, c.ID, kind)
				f := newChatFix(t, s)
				if err := approveOp(t, s, op.ID, f.mark(t, op.ID)); err != nil {
					t.Fatalf("error = %v", err)
				}
				if got := opState(t, s, op.ID); got != "approved" {
					t.Errorf("state = %q, want approved", got)
				}
				var n int
				if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
					return tx.QueryRow(`SELECT COUNT(*) FROM approval WHERE operation_id IS NOT NULL`).Scan(&n)
				}); err != nil {
					t.Fatal(err)
				}
				if n != 1 {
					t.Errorf("operation approvals = %d, want 1", n)
				}
				c2 := s.approvalRelayCols(t, "operation_id IS NOT NULL")
				if c2.channel.String != "chat" || c2.verification.String != "relayed" || c2.quote.String != chatOwnerText || c2.session.String != f.turn.EngineSession {
					t.Errorf("approval cols = %+v", c2)
				}
			})
		}
	}

	// 宣言で外した種類（絞った一覧・空の一覧。足していない既定の release も含む）は断られ、操作は承認待ちのまま。
	for _, tc := range []struct {
		decl string
		kind string
	}{
		{`["release"]`, "external_send"}, {`["release"]`, "delete"}, {`["release"]`, "other"},
		{`[]`, "release"}, {`[]`, "delete"}, {`[]`, "external_send"}, {`[]`, "other"},
		{`["external_send"]`, "release"},
	} {
		t.Run("declared "+tc.decl+" rejects "+tc.kind, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			fixedActor(t, "alice")
			writeChatDecl(t, s, `{"chat_approvable_operations": `+tc.decl+`}`)
			c := createAndAdvance(t, s, StatusUnclassified)
			op := createPendingOperation(t, s, c.ID, tc.kind)
			v0, st0 := challengeVersion(t, s, c.ID)
			f := newChatFix(t, s)
			err := approveOp(t, s, op.ID, f.mark(t, op.ID))
			if !errors.Is(err, ErrChatNotApprovable) {
				t.Fatalf("error = %v, want ErrChatNotApprovable", err)
			}
			rejectedAndUnchanged(t, s, c.ID, err, ErrChatNotApprovable, v0, st0)
			if got := opState(t, s, op.ID); got != "pending" {
				t.Errorf("state = %q, want pending", got)
			}
		})
	}

	t.Run("AC-138 declared kind is accepted", func(t *testing.T) {
		t.Parallel()
		s := newStoreForTest(t)
		fixedActor(t, "alice")
		writeChatDecl(t, s, `{"chat_approvable_operations": ["release", "external_send"]}`)
		c := createAndAdvance(t, s, StatusUnclassified)
		op := createPendingOperation(t, s, c.ID, "external_send")
		f := newChatFix(t, s)
		if err := approveOp(t, s, op.ID, f.mark(t, op.ID)); err != nil {
			t.Fatalf("error = %v", err)
		}
		if got := opState(t, s, op.ID); got != "approved" {
			t.Errorf("state = %q, want approved", got)
		}
		if c := s.approvalRelayCols(t, "operation_id IS NOT NULL"); c.channel.String != "chat" || c.quote.String != chatOwnerText || c.session.String != f.turn.EngineSession {
			t.Errorf("approval cols = %+v", c)
		}
	})

	for _, kind := range allKinds {
		t.Run("AC-139 reject "+kind+" is accepted even when the declaration approves nothing", func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			fixedActor(t, "alice")
			writeChatDecl(t, s, `{"chat_approvable_operations": []}`)
			c := createAndAdvance(t, s, StatusUnclassified)
			op := createPendingOperation(t, s, c.ID, kind)
			f := newChatFix(t, s)
			prev, err := s.PrepareOperationApproval(context.Background(), op.ID)
			if err != nil {
				t.Fatal(err)
			}
			reason := "見送る"
			if _, _, err := s.ExecuteOperationApproval(context.Background(), OperationApprovalRequest{
				OperationID: op.ID, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionRejected, Reason: &reason,
			}, f.mark(t, op.ID)); err != nil {
				t.Fatalf("reject error = %v", err)
			}
			if got := opState(t, s, op.ID); got != "rejected" {
				t.Errorf("state = %q, want rejected", got)
			}
		})
	}
}

// 宣言が読めないときは、経路 chat の絞りが要る承認を断る（既定へ倒して通さない）。
func TestChatApproval_InvalidDeclarationFailsClosed(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	writeChatDecl(t, s, `{"chat_approvable_operations": ["bogus"]}`)
	c := createAndAdvance(t, s, StatusUnclassified)
	op := createPendingOperation(t, s, c.ID, "release")
	f := newChatFix(t, s)
	if err := approveOp(t, s, op.ID, f.mark(t, op.ID)); !errors.Is(err, ErrConfigInvalid) {
		t.Fatalf("error = %v, want ErrConfigInvalid", err)
	}
	if got := opState(t, s, op.ID); got != "pending" {
		t.Errorf("state = %q, want pending", got)
	}
}

// 印の検査は承認以外の本人確認つきの操作（回答・取り下げ・フォローアップ）にも同じにかかる。
func TestChatApproval_MarkCheckAppliesToWithdrawAndFollowups(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusUnclassified)
	f := newChatFix(t, s)
	if err := s.FinishChatReplyWithUsage(context.Background(), f.turn.ReplyMessageID, ChatStateDone, nil, nil); err != nil {
		t.Fatal(err)
	}
	prev, err := s.PrepareWithdraw(context.Background(), c.ID, "やめる")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.ExecuteWithdraw(context.Background(), WithdrawRequest{ChallengeID: c.ID, ExpectedVersion: prev.Version, Reason: "やめる"}, f.mark(t, c.ID))
	if !errors.Is(err, ErrChatMarkInvalid) {
		t.Fatalf("withdraw error = %v, want ErrChatMarkInvalid", err)
	}
	if _, st := challengeVersion(t, s, c.ID); st != StatusUnclassified {
		t.Errorf("status = %q, want unchanged", st)
	}
}

// S4d-2 の AC-191: 知らせが出ている（知らせの元の記録がある）ときも、欄からの承認の印の検査の結果は変わらない。
// 最後のオーナーの発言への返事が進行中なら通り、そうでなければ断る。知らせは発言の表に入らないので、「最後の発言」を動かさない。
func TestChatApproval_MarkCheckIsUnchangedWhileNoticesExist(t *testing.T) {
	t.Parallel()
	for _, inProgress := range []bool{true, false} {
		name := "返事が進行中でない"
		if inProgress {
			name = "返事が進行中"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			fixedActor(t, "alice")
			c := createAndAdvance(t, s, StatusUnclassified)
			f := newChatFix(t, s)
			// 発言の後に、知らせの元の記録を作る: 走っているサイクルを、本番の口で、理由つきで終える（終わりの時刻は発言より後）。
			cycle := seedCycle(t, s, time.Now().Add(-time.Minute), nil, "")
			// 記録する時刻はミリ秒の精度なので、終わりの時刻が発言と同じ値にならないように間を空ける。
			time.Sleep(2 * time.Millisecond)
			if _, err := s.EndCycleWithReason(context.Background(), formatCycleID(cycle), CycleResultCompleted, CycleEndBudget); err != nil {
				t.Fatal(err)
			}
			notices, err := s.ListNotices(context.Background())
			if err != nil || len(notices) != 1 || notices[0].Kind != NoticeCycleEnded {
				t.Fatalf("notices = %+v, %v; want 1 cycle_ended", notices, err)
			}
			chat, err := s.ReadChat(context.Background())
			if err != nil || len(chat.Messages) == 0 || !notices[0].At.After(chat.Messages[0].CreatedAt) {
				t.Fatalf("the notice (%v) must come after the owner's message (%+v, %v)", notices[0].At, chat, err)
			}
			if !inProgress {
				if err := s.FinishChatReplyWithUsage(context.Background(), f.turn.ReplyMessageID, ChatStateDone, nil, nil); err != nil {
					t.Fatal(err)
				}
			}
			prev, err := s.PrepareWithdraw(context.Background(), c.ID, "やめる")
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.ExecuteWithdraw(context.Background(), WithdrawRequest{ChallengeID: c.ID, ExpectedVersion: prev.Version, Reason: "やめる"}, f.mark(t, c.ID))
			_, st := challengeVersion(t, s, c.ID)
			if inProgress {
				if err != nil || st != StatusWithdrawn {
					t.Errorf("withdraw with notices = %v (status %q), want accepted", err, st)
				}
				return
			}
			if !errors.Is(err, ErrChatMarkInvalid) || st != StatusUnclassified {
				t.Errorf("withdraw with notices = %v (status %q), want ErrChatMarkInvalid and unchanged", err, st)
			}
		})
	}
}

// 経路 chat の計画の問いへの答え（分類済へ戻る答えも記録だけの答えも）は、plan_answer に印の発言の body と
// 会話の識別を残す。
func TestChatApproval_PlanAnswerRecordsTheOwnerMessage(t *testing.T) {
	t.Parallel()
	for name, items := range map[string][]PlanAnswerItem{"returns": {choiceItem(1, 1)}, "record only": {choiceItem(1, 2)}} {
		f := newPAFixture(t, 2, true)
		cf := newChatFix(t, f.s)
		att := func(t *testing.T, id string) Attestation { return cf.mark(t, id) }
		if _, err := f.answer(t, att, items...); err != nil {
			t.Fatalf("%s: answer: %v", name, err)
		}
		got := f.answers(t)
		if len(got) != 1 || got[0].RelaySession != cf.turn.EngineSession || got[0].RelayQuote != chatOwnerText || got[0].Channel != ChannelChat {
			t.Errorf("%s: row = %+v, want chat with the owner message", name, got)
		}
	}
}
