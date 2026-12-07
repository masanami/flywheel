package core

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
	"time"
)

// このファイルは、サーバがプロセスの寿命のために使う core の口の試験（実ストア）。

func TestChat_HasInterruptedChat(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	want := func(w bool) {
		t.Helper()
		if got, err := s.HasInterruptedChat(ctx); err != nil || got != w {
			t.Fatalf("HasInterruptedChat = %v, %v; want %v", got, err, w)
		}
	}
	want(false)
	turn := mustPost(t, s, "q", nil)
	want(true)
	must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil))
	want(false)
	// 返事が進行中でないのに答えを待ったまま残った確認も、片付けの対象。
	must(t, s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_prompt (message_id, request_id, kind, tool, target, state, created_at)
			VALUES (?, 'r', 'permission', 'Bash', 'ls', 'pending', '2026-11-25T00:00:00.000Z')`, turn.ReplyMessageID)
		return err
	}))
	want(true)
	if _, err := s.StopInterruptedChatReplies(ctx); err != nil {
		t.Fatal(err)
	}
	want(false)
}

// 断った確認は、指定した返事の行に付く。後から次の返事の行ができていても、そちらには付かない。
func TestChat_RecordDeniedChatPromptOnTheGivenReply(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	first := mustPost(t, s, "1", nil)
	must(t, s.FinishChatReplyWithUsage(ctx, first.ReplyMessageID, ChatStateDone, nil, nil))
	second := mustPost(t, s, "2", nil)

	permission := ChatPromptRequest{RequestID: "r1", Kind: ChatPromptPermission, Tool: "Bash", Target: "rm x"}
	question := ChatPromptRequest{RequestID: "r2", Kind: ChatPromptQuestion, Tool: "AskUserQuestion", Questions: []ChatQuestion{{Question: "どちら?", Options: []ChatQuestionOption{}}}}
	for _, req := range []ChatPromptRequest{permission, question} {
		must(t, s.RecordDeniedChatPrompt(ctx, first.ReplyMessageID, req, "後で"))
	}
	chat, err := s.ReadChat(ctx)
	must(t, err)
	old, newest := chat.Messages[1], chat.Messages[3]
	if old.ID != first.ReplyMessageID || len(old.Prompts) != 2 || newest.ID != second.ReplyMessageID || len(newest.Prompts) != 0 {
		t.Fatalf("prompts = %+v", chat.Messages)
	}
	for _, p := range old.Prompts {
		if p.State != ChatPromptDenied || p.AnsweredAt == nil || p.Answer == nil || p.Answer.Decision != ChatDecisionDeny || p.Answer.Message != "後で" {
			t.Errorf("prompt = %+v", p)
		}
	}
	for _, id := range []int64{999, first.OwnerMessageID} {
		if err := s.RecordDeniedChatPrompt(ctx, id, permission, "x"); !errors.Is(err, ErrNotFound) {
			t.Errorf("message %d = %v, want ErrNotFound", id, err)
		}
	}
	if err := s.RecordDeniedChatPrompt(ctx, first.ReplyMessageID, ChatPromptRequest{}, "x"); !errors.Is(err, ErrValidation) {
		t.Errorf("invalid request = %v, want ErrValidation", err)
	}
}

// 取り消した発言は、発言と返事の行を残さない。この発言で作った会話も残さない。
func TestChat_CancelChatTurnRemovesTheNewSession(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	turn := mustPost(t, s, "1", nil)
	must(t, s.CancelChatTurn(ctx, turn))
	chat, err := s.ReadChat(ctx)
	must(t, err)
	if chat.Session != nil || len(chat.Messages) != 0 {
		t.Fatalf("chat = %+v", chat)
	}
	if list, err := s.ListChatSessions(ctx, nil); err != nil || len(list) != 0 {
		t.Fatalf("sessions = %+v (%v)", list, err)
	}
}

// 続きの会話の発言を取り消すと、会話の設定と使用量は発言の前の値に戻る。
func TestChat_CancelChatTurnRestoresTheSession(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	first, err := s.PostChatMessageWithEngine(ctx, "1", nil, &ChatSettings{Model: "sonnet", Effort: "low"}, "claude")
	must(t, err)
	usage := &ChatUsage{Model: "sonnet", Effort: "low", InputTokens: 10, ContextWindow: 100, MeasuredAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	must(t, s.FinishChatReplyWithUsage(ctx, first.ReplyMessageID, ChatStateDone, nil, usage))
	before, err := s.ReadChat(ctx)
	must(t, err)
	second, err := s.PostChatMessageWithEngine(ctx, "2", nil, &ChatSettings{Model: "opus", Effort: "high"}, "claude")
	must(t, err)
	must(t, s.CancelChatTurn(ctx, second))
	after, err := s.ReadChat(ctx)
	must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("after = %+v (session %+v), want %+v (session %+v)", after, after.Session, before, before.Session)
	}
}

// 返事に何か書かれた後や、終わった後の発言は取り消せない。
func TestChat_CancelChatTurnRefusesAReplyWithContent(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	turn := mustPost(t, s, "1", nil)
	must(t, s.AppendChatSpeech(ctx, turn.ReplyMessageID, "途中"))
	if err := s.CancelChatTurn(ctx, turn); !errors.Is(err, ErrValidation) {
		t.Errorf("with speech = %v", err)
	}
	must(t, s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil))
	if err := s.CancelChatTurn(ctx, turn); !errors.Is(err, ErrValidation) {
		t.Errorf("finished = %v", err)
	}
	chat, err := s.ReadChat(ctx)
	must(t, err)
	if len(chat.Messages) != 2 {
		t.Errorf("messages = %+v", chat.Messages)
	}
}

// PostChatMessage が返したものでない ChatTurn（戻す値を持たない）は、同じ行を指していても取り消さない。
func TestChat_CancelChatTurnRefusesATurnWithoutTheSavedSettings(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	first := mustPost(t, s, "1", nil)
	must(t, s.FinishChatReplyWithUsage(ctx, first.ReplyMessageID, ChatStateDone, nil, nil))
	second := mustPost(t, s, "2", nil)
	forged := &ChatTurn{SessionID: second.SessionID, OwnerMessageID: second.OwnerMessageID, ReplyMessageID: second.ReplyMessageID}
	if err := s.CancelChatTurn(ctx, forged); !errors.Is(err, ErrValidation) {
		t.Errorf("forged = %v", err)
	}
	if err := s.CancelChatTurn(ctx, nil); !errors.Is(err, ErrValidation) {
		t.Errorf("nil = %v", err)
	}
	after, err := s.ReadChat(ctx)
	must(t, err)
	if len(after.Messages) != 4 || !after.Replying {
		t.Errorf("messages = %+v", after.Messages)
	}
}
