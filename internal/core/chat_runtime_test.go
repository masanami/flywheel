package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestChatRuntimeSettingsAndUsageStayWithConversation(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	settings := ChatSettings{Model: "sonnet", Effort: "high"}
	turn, err := s.PostChatMessageWithSettings(ctx, "first", nil, &settings)
	if err != nil || turn.Settings != settings {
		t.Fatalf("turn=%+v err=%v", turn, err)
	}
	if _, err := s.PostChatMessageWithSettings(ctx, "busy", nil, &ChatSettings{}); !errors.Is(err, ErrChatReplying) {
		t.Fatalf("busy: %v", err)
	}
	usage := &ChatUsage{Model: "sonnet-real", Effort: "medium", InputTokens: 12000, ContextWindow: 100000, MeasuredAt: time.Now()}
	if err := s.MarkChatEngineStarted(ctx, turn.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, usage); err != nil {
		t.Fatal(err)
	}
	chat, err := s.ReadChat(ctx)
	if err != nil || chat.Session.Settings != settings || chat.Session.Usage == nil || chat.Session.Usage.InputTokens != usage.InputTokens || chat.Session.Usage.Effort != usage.Effort {
		t.Fatalf("chat=%+v err=%v", chat, err)
	}
	next, err := s.PostChatMessage(ctx, "continue", nil)
	if err != nil || next.EngineSession != turn.EngineSession || !next.Resume || next.Settings != settings {
		t.Fatalf("next=%+v err=%v", next, err)
	}
	chat, err = s.ReadChat(ctx)
	if err != nil || chat.Session.Usage != nil {
		t.Fatalf("superseded usage: %+v, %v", chat, err)
	}
	if err := s.FinishChatReplyWithTotal(ctx, next.ReplyMessageID, ChatStateDone, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseChat(ctx); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.PostChatMessage(ctx, "new", nil)
	if err != nil || fresh.EngineSession == turn.EngineSession || fresh.Settings != (ChatSettings{}) {
		t.Fatalf("fresh=%+v err=%v", fresh, err)
	}
}
