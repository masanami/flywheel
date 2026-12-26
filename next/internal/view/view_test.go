package view

import (
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
)

// 応答の途中の質問に答えても、答えの前に送った発言が再開に失敗したことを隠さない。
func TestAnswersDoNotHideLostConversation(t *testing.T) {
	said := func(id string, m domain.Message) domain.Message {
		m.ID, m.ConversationID = id, "M-1"
		return m
	}
	ms := []domain.Message{
		said("M-1", domain.Message{Role: "user", Text: "一つ目", Status: "answered"}),
		said("M-2", domain.Message{Role: "user", Text: "二つ目", Status: "failed", Cause: domain.CauseSession, Reason: "再開できない"}),
		said("M-3", domain.Message{Role: "ai", Text: "どちら？"}),
		said("M-4", domain.Message{Role: "user", Text: "甲", Status: "answered", Answer: true}),
		said("M-5", domain.Message{Role: "ai", Text: "応答"}),
	}
	if c := chats(ms); len(c) != 1 || c[0].Broken != "再開できない" {
		t.Errorf("会話 = %+v", c)
	}
	ms = append(ms, said("M-6", domain.Message{Role: "user", Text: "三つ目", Status: "answered"}))
	if c := chats(ms); c[0].Broken != "" {
		t.Errorf("続けられた会話 = %+v", c)
	}
}
