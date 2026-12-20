package core

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// docs/features/chat-session.md S5「発言の前のいまの会話の名前」。実ストアで確かめる。

func sessionRows(t *testing.T, s *Store) int {
	t.Helper()
	return chatCount(t, s, `SELECT COUNT(*) FROM chat_session`)
}

// 開いている会話が無いストアで名前を付けると、開いている会話が 1 つでき、名前が入り、発言の行は 0・engine_started は偽・
// 実行エンジンは渡したもの。続けて記録したオーナーの発言と flywheel の文は同じ会話に入り、続きの指定にならない。
func TestNameNewChatSession_CreatesAnOpenSessionWithoutMessages(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, engine := range []string{"claude", "codex"} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s, _ := newWorkspaceStore(t)
			must(t, s.NameNewChatSession(ctx, "  通知メールの再送  ", engine))
			chat, err := s.ReadChat(ctx)
			must(t, err)
			if chat.Session == nil || chat.Session.ClosedAt != nil || chat.Session.EngineStarted || chat.Session.Engine != engine || len(chat.Messages) != 0 {
				t.Fatalf("chat = %+v, want one open, not-started %s session without messages", chat, engine)
			}
			if got := sessionName(t, s, chat.Session.EngineSession); got != "通知メールの再送" {
				// 発言の無い開いている会話は一覧に出る（先頭）。
				t.Errorf("name = %q", got)
			}
			if n := sessionRows(t, s); n != 1 {
				t.Fatalf("sessions = %d, want 1", n)
			}

			// flywheel の文を先に記録しても、オーナーの発言を続けて記録しても、同じ会話に入る。
			if _, err := s.RecordChatFlywheelMessage(ctx, "仮決めがあります", engine); err != nil {
				t.Fatal(err)
			}
			turn, err := s.PostChatMessageWithEngine(ctx, "最初の発言", nil, nil, engine)
			must(t, err)
			if turn.NewSession || turn.Resume || turn.EngineSession != chat.Session.EngineSession || turn.Engine != engine {
				t.Errorf("turn = %+v, want the named session, not new, not a resume", turn)
			}
			if n := sessionRows(t, s); n != 1 {
				t.Errorf("sessions = %d, want 1", n)
			}
			if got := sessionName(t, s, turn.EngineSession); got != "通知メールの再送" {
				t.Errorf("name after the first message = %q", got)
			}
		})
	}
}

// 名前を付けた会話の最初の発言を取り消しても、会話と名前が残る（発言が作った会話だけが消える）。
func TestNameNewChatSession_SurvivesCancellingTheFirstMessage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	must(t, s.NameNewChatSession(ctx, "残る名前", "claude"))
	turn, err := s.PostChatMessageWithEngine(ctx, "最初の発言", nil, nil, "claude")
	must(t, err)
	if turn.NewSession {
		t.Fatal("the turn created a session, want the named one")
	}
	must(t, s.CancelChatTurn(ctx, turn))
	chat, err := s.ReadChat(ctx)
	must(t, err)
	if chat.Session == nil || len(chat.Messages) != 0 || sessionRows(t, s) != 1 {
		t.Fatalf("chat = %+v, want the session kept without messages", chat)
	}
	if got := sessionName(t, s, turn.EngineSession); got != "残る名前" {
		t.Errorf("name = %q, want kept", got)
	}
}

// 空・空白だけ（全角を含む）では何も作らずに成功する。61 文字・途中に改行・不正な実行エンジンは断り、会話の行が増えない。
func TestNameNewChatSession_EmptyCreatesNothingAndInvalidIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	for _, in := range []string{"", "   ", "\u3000 \t"} {
		if err := s.NameNewChatSession(ctx, in, "claude"); err != nil {
			t.Errorf("%q: err = %v, want nil", in, err)
		}
	}
	for name, in := range map[string]string{
		"61 chars": strings.Repeat("あ", 61),
		"LF":       "上\n下",
		"CRLF":     "上\r\n下",
		"bad UTF8": "a\xffb",
	} {
		if err := s.NameNewChatSession(ctx, in, "claude"); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", name, err)
		}
	}
	if err := s.NameNewChatSession(ctx, "x", "gemini"); !errors.Is(err, ErrValidation) {
		t.Errorf("bad engine: err = %v, want ErrValidation", err)
	}
	if n := sessionRows(t, s); n != 0 {
		t.Errorf("sessions = %d, want 0", n)
	}
	// 60 文字ちょうどは受ける。
	must(t, s.NameNewChatSession(ctx, strings.Repeat("あ", 60), "claude"))
	if n := sessionRows(t, s); n != 1 {
		t.Errorf("sessions = %d, want 1", n)
	}
}

// 開いている会話がすでにあれば ErrConflict で断り、その会話の名前も行も変えない。
func TestNameNewChatSession_ConflictsWithAnOpenSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	turn := mustPost(t, s, "最初", nil)
	must(t, s.SetChatSessionName(ctx, turn.EngineSession, "元の名前"))
	if err := s.NameNewChatSession(ctx, "別の名前", "codex"); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if n := sessionRows(t, s); n != 1 {
		t.Errorf("sessions = %d, want 1", n)
	}
	if got := sessionName(t, s, turn.EngineSession); got != "元の名前" {
		t.Errorf("name = %q, want unchanged", got)
	}
	// 閉じた後なら受ける。
	must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, usd(0.1), nil))
	must(t, s.CloseChat(ctx))
	must(t, s.NameNewChatSession(ctx, "次の会話", "codex"))
	if n := sessionRows(t, s); n != 2 {
		t.Errorf("sessions = %d, want 2", n)
	}
}
