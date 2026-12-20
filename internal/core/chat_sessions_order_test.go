package core

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// docs/features/chat-session.md S5「並びと、出さない会話」「課題」。実ストアで確かめる。

func setMessageTime(t *testing.T, dir string, id int64, at string) {
	t.Helper()
	coretest.Exec(t, dir, `UPDATE chat_message SET created_at = ? WHERE id = ?`, at, id)
}

func sessionIDs(list []ChatSessionSummary) []string {
	out := []string{}
	for _, s := range list {
		out = append(out, s.EngineSession)
	}
	return out
}

// AC-297a8bec・AC-c8d279ee・AC-abd82184: いまの会話が先頭。ほかは最後のオーナーの発言の新しい順
// （始めた順と違う。同じ時刻は後に記録した発言の会話が上）。返事・flywheel の文では最後の発言の時刻が変わらない。
func TestChatSessions_OrderedByLastOwnerMessageWithOpenFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, dir := newWorkspaceStore(t)
	a := mustPost(t, s, "A", nil) // 最初に始めた会話。最後の発言は最も新しい
	must(t, s.FinishChatReplyWithUsage(ctx, a.ReplyMessageID, ChatStateDone, usd(0.1), nil))
	must(t, s.CloseChat(ctx))
	b := mustPost(t, s, "B", nil)
	must(t, s.FinishChatReplyWithUsage(ctx, b.ReplyMessageID, ChatStateDone, usd(0.1), nil))
	must(t, s.CloseChat(ctx))
	c := mustPost(t, s, "C", nil) // B と同じ時刻。後に記録した発言の会話が上
	must(t, s.FinishChatReplyWithUsage(ctx, c.ReplyMessageID, ChatStateDone, usd(0.1), nil))
	must(t, s.CloseChat(ctx))
	cur := mustPost(t, s, "いま", nil) // いまの会話の最後の発言は、ほかより古い
	must(t, s.FinishChatReplyWithUsage(ctx, cur.ReplyMessageID, ChatStateDone, usd(0.1), nil))
	setMessageTime(t, dir, a.OwnerMessageID, "2026-12-10T00:00:00.000Z")
	setMessageTime(t, dir, b.OwnerMessageID, "2026-12-05T00:00:00.000Z")
	setMessageTime(t, dir, c.OwnerMessageID, "2026-12-05T00:00:00.000Z")
	setMessageTime(t, dir, cur.OwnerMessageID, "2026-12-01T00:00:00.000Z")

	list, err := s.ListChatSessions(ctx, nil)
	must(t, err)
	if want := []string{cur.EngineSession, a.EngineSession, c.EngineSession, b.EngineSession}; !reflect.DeepEqual(sessionIDs(list), want) {
		t.Fatalf("order = %v, want %v", sessionIDs(list), want)
	}

	// 返事の終わり・flywheel の文を後から記録しても、最後の発言の時刻は変わらない。
	must(t, s.CloseChat(ctx))
	must(t, s.ResumeChatSession(ctx, a.EngineSession, true))
	mustFlywheel(t, s, "待ちの知らせ")
	setMessageTime(t, dir, a.ReplyMessageID, "2026-12-19T00:00:00.000Z")
	list, err = s.ListChatSessions(ctx, nil)
	must(t, err)
	want := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	if list[0].EngineSession != a.EngineSession || list[0].LastMessageAt == nil || !list[0].LastMessageAt.Equal(want) {
		t.Errorf("last message = %+v, want unchanged %v", list[0].LastMessageAt, want)
	}
}

// 「送っていない」「読まれたか確かめられないまま」の発言（発言の行）は数え、送信待ちの追加の指示（発言の行にならない）は数えない。
func TestChatSessions_LastMessageCountsDroppedAndUnknownButNotPendingAdditions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, dir := newWorkspaceStore(t)
	turn := mustPost(t, s, "最初", nil)
	setMessageTime(t, dir, turn.OwnerMessageID, "2026-12-01T00:00:00.000Z")
	// 送信待ちの追加の指示（返事が進行中）は、発言の行ではないので数えない。
	if _, err := s.AddChatAddition(ctx, "追加の指示", nil); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListChatSessions(ctx, nil)
	must(t, err)
	if got := list[0].LastMessageAt; got == nil || !got.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("pending addition must not count: last = %v", got)
	}
	for i, delivery := range []string{"dropped", "unknown"} {
		at := time.Date(2026, 12, 2+i, 0, 0, 0, 0, time.UTC)
		coretest.Exec(t, dir, `INSERT INTO chat_message (session_id, role, body, state, created_at, ended_at, delivery) VALUES (?, 'owner', 'x', 'done', ?, ?, ?)`,
			turn.SessionID, formatTimestamp(at), formatTimestamp(at), delivery)
		list, err = s.ListChatSessions(ctx, nil)
		must(t, err)
		if got := list[0].LastMessageAt; got == nil || !got.Equal(at) {
			t.Errorf("%s: last = %v, want %v", delivery, got, at)
		}
	}
}

// AC-15247011・AC-aa549928・AC-925e6d6a: オーナーの発言が無い閉じた会話は返らず、記録はストアに残る。開いている間は返る。
func TestChatSessions_ClosedSessionsWithoutOwnerMessagesAreHiddenButKept(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, dir := newWorkspaceStore(t)
	chatTaskFixture(t, s)
	mustFlywheel(t, s, "待ちの知らせ")
	list, err := s.ListChatSessions(ctx, nil)
	must(t, err)
	if len(list) != 1 || !list[0].Open || list[0].FirstMessage != "" || list[0].LastMessageAt != nil {
		t.Fatalf("open flywheel-only session = %+v", list)
	}
	coretest.Exec(t, dir, `INSERT INTO chat_link (session_id, challenge_id, action, message_id, created_at)
		VALUES (1, 1, 'create', 1, '2026-11-25T00:00:00.000Z')`)
	must(t, s.CloseChat(ctx))
	list, err = s.ListChatSessions(ctx, nil)
	must(t, err)
	if len(list) != 0 {
		t.Fatalf("closed session without owner messages must be hidden: %+v", list)
	}
	if n := chatCount(t, s, `SELECT COUNT(*) FROM chat_session`); n != 1 {
		t.Errorf("sessions in store = %d, want 1", n)
	}
	if n := chatCount(t, s, `SELECT COUNT(*) FROM chat_message`); n != 1 {
		t.Errorf("messages in store = %d, want 1", n)
	}
	if n := chatCount(t, s, `SELECT COUNT(*) FROM chat_link`); n != 1 {
		t.Errorf("links in store = %d, want 1", n)
	}
	if ok, err := s.ChatSessionExists(ctx, "unknown"); err != nil || ok {
		t.Errorf("unknown exists = %v, %v", ok, err)
	}
	var id string
	if err := s.db.Read(ctx, func(tx *sql.Tx) error { return tx.QueryRow(`SELECT engine_session FROM chat_session`).Scan(&id) }); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ChatSessionExists(ctx, id); err != nil || !ok {
		t.Errorf("hidden session exists = %v, %v", ok, err)
	}
}

// AC-9c2c509e: 課題は完了と取り下げ以外が先で、それぞれの中は紐づいた順。状態は core の値のまま返る。
func TestChatSessions_ChallengesOpenFirstThenDoneAndWithdrawnInLinkOrder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, dir := newWorkspaceStore(t)
	turn := mustPost(t, s, "q", nil)
	statuses := []Status{StatusInProgress, StatusDone, StatusAwaitingHuman, StatusWithdrawn}
	for i, st := range statuses {
		_, err := s.CreateChallenge(ctx, ChannelCLI, CreateInput{Title: string(st), DoneCriteria: "d"})
		must(t, err)
		coretest.Exec(t, dir, `UPDATE challenge SET status = ? WHERE id = ?`, string(st), i+1)
		coretest.Exec(t, dir, `INSERT INTO chat_link (session_id, challenge_id, action, message_id, created_at) VALUES (?, ?, 'create', ?, '2026-11-25T00:00:00.000Z')`,
			turn.SessionID, i+1, turn.ReplyMessageID)
	}
	list, err := s.ListChatSessions(ctx, nil)
	must(t, err)
	got := []Status{}
	for _, c := range list[0].Challenges {
		got = append(got, c.Status)
	}
	if want := []Status{StatusInProgress, StatusAwaitingHuman, StatusDone, StatusWithdrawn}; !reflect.DeepEqual(got, want) {
		t.Errorf("challenge order = %v, want %v", got, want)
	}
}
