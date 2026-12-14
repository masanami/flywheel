package core

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// docs/features/chat-speaks-first.md S1「flywheel の文」。実ストアで確かめる。

func mustFlywheel(t *testing.T, s *Store, text string) *ChatMessage {
	t.Helper()
	m, err := s.RecordChatFlywheelMessage(context.Background(), text, "claude")
	if err != nil {
		t.Fatalf("RecordChatFlywheelMessage(%q): %v", text, err)
	}
	return m
}

func chatMessageCount(t *testing.T, s *Store) int {
	t.Helper()
	return chatCount(t, s, `SELECT COUNT(*) FROM chat_message`)
}

// AC-399d3def・AC-c627f605: 返事が進行中でない会話に、flywheel の文が 1 行（done）で最後に並ぶ。
func TestChatFlywheel_RecordsOneDoneRowAtTheEndOfAnOpenChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	turn := mustPost(t, s, "最初", nil)
	must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, usd(0.1), nil))

	m := mustFlywheel(t, s, "仮決めが 1 件あります")
	chat, err := s.ReadChat(ctx)
	must(t, err)
	last := chat.Messages[len(chat.Messages)-1]
	if len(chat.Messages) != 3 || last.ID != m.ID || last.Role != ChatRoleFlywheel || last.State != ChatStateDone ||
		last.Body != "仮決めが 1 件あります" || last.CostUSD != 0 || last.Viewing != nil || last.Delivery != "" ||
		last.EndedAt == nil || !last.EndedAt.Equal(last.CreatedAt) {
		t.Errorf("messages = %+v, want a done flywheel row at the end", chat.Messages)
	}
}

// AC-dbd197b2・AC-eab66d85: 開いている会話が無ければ、渡した実行エンジンの会話を作って 1 行だけ書く。engine_started は偽。
func TestChatFlywheel_CreatesTheSessionWithoutStartingTheEngine(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	if _, err := s.RecordChatFlywheelMessage(ctx, "最初の文", "codex"); err != nil {
		t.Fatal(err)
	}
	chat, err := s.ReadChat(ctx)
	must(t, err)
	if chat.Session == nil || chat.Session.Engine != "codex" || chat.Session.EngineStarted || len(chat.Messages) != 1 ||
		chat.Messages[0].Role != ChatRoleFlywheel || chat.Replying {
		t.Errorf("chat = %+v, want one codex session with engine_started=false and one flywheel row", chat)
	}
}

// AC-b51c859b・AC-54d98ada: 返事が進行中、または読まれていない追加の指示があれば ErrChatReplying で断り、何も書かない。
func TestChatFlywheel_RefusesWhileReplyingOrAdditionPending(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	turn := mustPost(t, s, "最初", nil)
	before := chatMessageCount(t, s)
	if _, err := s.RecordChatFlywheelMessage(ctx, "x", "claude"); !errors.Is(err, ErrChatReplying) {
		t.Fatalf("while replying err = %v, want ErrChatReplying", err)
	}
	if got := chatMessageCount(t, s); got != before {
		t.Errorf("rows while replying = %d, want %d", got, before)
	}
	mustAdd(t, s, "追加")
	must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, usd(0), nil))
	before = chatMessageCount(t, s)
	if _, err := s.RecordChatFlywheelMessage(ctx, "x", "claude"); !errors.Is(err, ErrChatReplying) {
		t.Fatalf("with a pending addition err = %v, want ErrChatReplying", err)
	}
	if got := chatMessageCount(t, s); got != before {
		t.Errorf("rows = %d, want %d (nothing written)", got, before)
	}
}

// AC-bd471064: 空白だけの文は ErrValidation で、会話も発言も作らない。
func TestChatFlywheel_BlankTextIsRejectedWithoutCreatingAnything(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	if _, err := s.RecordChatFlywheelMessage(context.Background(), " \n\t", "claude"); !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
	if chatCount(t, s, `SELECT COUNT(*) FROM chat_session`) != 0 || chatMessageCount(t, s) != 0 {
		t.Error("a session or message was created")
	}
}

// AC-d3ccb1cc（core 側）・AC-2575c2de: 前のオーナーの発言より後の flywheel の文だけを、記録した順に渡す。
func TestChatFlywheel_TurnCarriesOnlyTheTextsAfterTheLastOwnerMessage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	mustFlywheel(t, s, "古い文")
	first := mustPost(t, s, "答え 1", nil)
	if !reflect.DeepEqual(first.FlywheelTexts, []string{"古い文"}) {
		t.Errorf("first turn texts = %v", first.FlywheelTexts)
	}
	must(t, s.MarkChatEngineStarted(ctx, first.SessionID))
	must(t, s.FinishChatReplyWithUsage(ctx, first.ReplyMessageID, ChatStateDone, usd(0), nil))
	mustFlywheel(t, s, "新しい文 1")
	mustFlywheel(t, s, "新しい文 2")
	second := mustPost(t, s, "答え 2", nil)
	if !reflect.DeepEqual(second.FlywheelTexts, []string{"新しい文 1", "新しい文 2"}) {
		t.Errorf("second turn texts = %v, want the two newer ones in order", second.FlywheelTexts)
	}
	must(t, s.FinishChatReplyWithUsage(ctx, second.ReplyMessageID, ChatStateDone, usd(0), nil))
	if third := mustPost(t, s, "答え 3", nil); len(third.FlywheelTexts) != 0 {
		t.Errorf("third turn texts = %v, want none", third.FlywheelTexts)
	}
}

// AC-a8fe7329・AC-8a96dfc4・AC-ca8734c3: flywheel の文で作った会話の最初のオーナーの発言は新しい会話の指定で起動し、
// 取り消すと発言と返事の行だけが消えて、flywheel の文と会話は残る。
func TestChatFlywheel_CancelKeepsTheFlywheelTextAndItsSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	mustFlywheel(t, s, "問い")
	turn := mustPost(t, s, "はい", nil)
	if turn.Resume {
		t.Error("Resume = true, want a new-session start (--session-id)")
	}
	must(t, s.CancelChatTurn(ctx, turn))
	chat, err := s.ReadChat(ctx)
	must(t, err)
	if chat.Session == nil || len(chat.Messages) != 1 || chat.Messages[0].Role != ChatRoleFlywheel {
		t.Errorf("chat = %+v, want the session and only the flywheel row", chat)
	}
}

// AC-80bd957a: flywheel の文だけの会話は、会話の一覧の最初の発言が空。
func TestChatFlywheel_SessionListFirstMessageIsEmptyWithoutAnOwnerMessage(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	mustFlywheel(t, s, "問い")
	got, err := s.ListChatSessions(context.Background(), nil)
	must(t, err)
	if len(got) != 1 || got[0].FirstMessage != "" {
		t.Errorf("sessions = %+v, want one with an empty first message", got)
	}
}

// AC-d48b1395: 書き出して読み込むと、flywheel の発言は同じ主・同じ本文で戻る。
func TestChatFlywheel_ExportImportRoundTrip(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	mustFlywheel(t, s, "往復する文")
	dst, _ := newWorkspaceStore(t)
	if _, err := dst.Import(context.Background(), mustExport(t, s)); err != nil {
		t.Fatalf("Import: %v", err)
	}
	chat, err := dst.ReadChat(context.Background())
	must(t, err)
	if len(chat.Messages) != 1 || chat.Messages[0].Role != ChatRoleFlywheel || chat.Messages[0].Body != "往復する文" {
		t.Errorf("imported messages = %+v", chat.Messages)
	}
}

// 実行エンジンが起動していない会話（起動に失敗して返事が failed になった後）の送り直しでは、
// まだ渡っていない flywheel の文を、残ったオーナーの発言より前のものも含めて渡す。
func TestChatFlywheel_RetryAfterAFailedStartStillCarriesTheTexts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	mustFlywheel(t, s, "問い")
	failed := mustPost(t, s, "はい", nil)
	must(t, s.FinishChatReplyWithUsage(ctx, failed.ReplyMessageID, ChatStateFailed, nil, nil))
	retry := mustPost(t, s, "はい", nil)
	if !reflect.DeepEqual(retry.FlywheelTexts, []string{"問い"}) {
		t.Errorf("retry texts = %v, want the unsent question", retry.FlywheelTexts)
	}
}
