package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// 返事が進行中の間の発言（追加の指示。flywheel#1475）。実ストアで確かめる。

func mustAdd(t *testing.T, s *Store, text string) *ChatAdditionTicket {
	t.Helper()
	a, err := s.AddChatAddition(context.Background(), text, nil)
	if err != nil {
		t.Fatalf("AddChatAddition(%q): %v", text, err)
	}
	return a
}

func owners(t *testing.T, s *Store) []string {
	t.Helper()
	chat, err := s.ReadChat(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range chat.Messages {
		if m.Role == ChatRoleOwner {
			out = append(out, m.Body+":"+string(m.Delivery))
		}
	}
	return out
}

// 返事が無いときは追加の指示として受けない。返事の進行中は受け、まだ読まれていない分がある間は、ふつうの発言も
// 「新しい会話」も断る（順を崩さない）。
func TestChatAddition_OnlyWhileReplyingAndBlocksNewTurns(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	if _, err := s.AddChatAddition(ctx, "x", nil); !errors.Is(err, ErrChatNotReplying) {
		t.Fatalf("without a session = %v", err)
	}
	turn := mustPost(t, s, "調べて", nil)
	if _, err := s.AddChatAddition(ctx, "  ", nil); !errors.Is(err, ErrValidation) {
		t.Errorf("blank = %v", err)
	}
	a := mustAdd(t, s, "追加")
	if a.EngineSession != turn.EngineSession || !uuidV4Lower.MatchString(a.Ref) {
		t.Errorf("ticket = %+v", a)
	}
	if err := s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PostChatMessageWithEngine(ctx, "次", nil, nil, "claude"); !errors.Is(err, ErrChatReplying) {
		t.Errorf("post with a pending addition = %v", err)
	}
	if err := s.CloseChat(ctx); !errors.Is(err, ErrChatReplying) {
		t.Errorf("close with a pending addition = %v", err)
	}
	// 返事が終わっていても、まだ読まれていない分があれば追加の指示として受ける。
	mustAdd(t, s, "もう 1 つ")
	chat, _ := s.ReadChat(ctx)
	if len(chat.Additions) != 2 || chat.Additions[0].State != ChatAdditionQueued || chat.Additions[0].Body != "追加" {
		t.Errorf("additions = %+v", chat.Additions)
	}
}

// 読まれたら発言の行になる: 進行中の返事の途中なら steered、返事の後なら next で、その後に返事の行ができる。
// 返す ChatTurn の設定は会話の設定のまま。
func TestChatAddition_ConsumeAndStartNext(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	turn, err := s.PostChatMessageWithEngine(ctx, "調べて", nil, &ChatSettings{Model: "sonnet"}, "claude")
	if err != nil {
		t.Fatal(err)
	}
	steered := mustAdd(t, s, "途中で")
	next := mustAdd(t, s, "後で")
	if ok, err := s.ConsumeChatAddition(ctx, steered.Ref, ChatDeliverySteered); !ok || err != nil {
		t.Fatalf("consume = %v, %v", ok, err)
	}
	if ok, _ := s.ConsumeChatAddition(ctx, steered.Ref, ChatDeliverySteered); ok {
		t.Error("consumed twice")
	}
	if _, err := s.StartChatReplyForAddition(ctx, next.Ref); !errors.Is(err, ErrChatReplying) {
		t.Errorf("start while replying = %v", err)
	}
	if err := s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil); err != nil {
		t.Fatal(err)
	}
	t2, err := s.StartChatReplyForAddition(ctx, next.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if t2.Text != "後で" || t2.Settings.Model != "sonnet" || t2.EngineSession != turn.EngineSession {
		t.Errorf("turn = %+v", t2)
	}
	if got := strings.Join(owners(t, s), ","); got != "調べて:,途中で:steered,後で:next" {
		t.Errorf("owners = %s", got)
	}
	chat, _ := s.ReadChat(ctx)
	if !chat.Replying || len(chat.Additions) != 0 || chat.Messages[len(chat.Messages)-1].ID != t2.ReplyMessageID {
		t.Errorf("chat = %+v", chat)
	}
}

// flywheel が持っている分は、返事が無く、渡した分も無いときに、古いものから 1 件ずつ次の返事にする。取り消せるのは
// 持っている分だけ。
func TestChatAddition_QueueOrderAndCancel(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	turn := mustPost(t, s, "調べて", nil)
	sent := mustAdd(t, s, "渡した")
	q1 := mustAdd(t, s, "1")
	q2 := mustAdd(t, s, "2")
	if err := s.MarkChatAdditionSent(ctx, sent.Ref); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelChatAddition(ctx, sent.ID); !errors.Is(err, ErrChatAdditionNotQueued) {
		t.Errorf("cancel sent = %v", err)
	}
	if err := s.CancelChatAddition(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancel unknown = %v", err)
	}
	if tr, err := s.StartNextQueuedChatReply(ctx); tr != nil || err != nil {
		t.Fatalf("while replying = %+v, %v", tr, err)
	}
	if err := s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil); err != nil {
		t.Fatal(err)
	}
	if tr, err := s.StartNextQueuedChatReply(ctx); tr != nil || err != nil {
		t.Fatalf("with a handed addition = %+v, %v", tr, err)
	}
	if err := s.RequeueChatAddition(ctx, sent.Ref); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelChatAddition(ctx, q1.ID); err != nil {
		t.Fatal(err)
	}
	tr, err := s.StartNextQueuedChatReply(ctx)
	if err != nil || tr == nil || tr.Text != "渡した" {
		t.Fatalf("next = %+v, %v", tr, err)
	}
	if err := s.FinishChatReplyWithUsage(ctx, tr.ReplyMessageID, ChatStateDone, nil, nil); err != nil {
		t.Fatal(err)
	}
	tr, err = s.StartNextQueuedChatReply(ctx)
	if err != nil || tr == nil || tr.Text != "2" {
		t.Fatalf("next = %+v, %v (q2 %s)", tr, err, q2.Ref)
	}
	if got := strings.Join(owners(t, s), ","); got != "調べて:,渡した:next,2:next" {
		t.Errorf("owners = %s", got)
	}
}

// 失敗・停止で返事が終わったら、持っていた分は dropped、渡した分は unknown の発言にし、次の返事は始めない。
// 起動の片付けも同じ。返事の合間にプロセスが終わったら、渡した分だけを unknown にする。
func TestChatAddition_SettleOnFailureStopAndExit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("failed", func(t *testing.T) {
		t.Parallel()
		s, _ := newWorkspaceStore(t)
		turn := mustPost(t, s, "調べて", nil)
		mustAdd(t, s, "持っていた")
		sent := mustAdd(t, s, "渡した")
		_ = s.MarkChatAdditionSent(ctx, sent.Ref)
		if err := s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateFailed, nil, nil); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(owners(t, s), ","); got != "調べて:,持っていた:dropped,渡した:unknown" {
			t.Errorf("owners = %s", got)
		}
		if tr, _ := s.StartNextQueuedChatReply(ctx); tr != nil {
			t.Error("a reply started after the failure")
		}
	})
	t.Run("startup cleanup", func(t *testing.T) {
		t.Parallel()
		s, _ := newWorkspaceStore(t)
		mustPost(t, s, "調べて", nil)
		mustAdd(t, s, "持っていた")
		if found, err := s.HasInterruptedChat(ctx); !found || err != nil {
			t.Fatalf("HasInterruptedChat = %v, %v", found, err)
		}
		if _, err := s.StopInterruptedChatReplies(ctx); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(owners(t, s), ","); got != "調べて:,持っていた:dropped" {
			t.Errorf("owners = %s", got)
		}
	})
	t.Run("exit between replies", func(t *testing.T) {
		t.Parallel()
		s, _ := newWorkspaceStore(t)
		turn := mustPost(t, s, "調べて", nil)
		q := mustAdd(t, s, "持っていた")
		sent := mustAdd(t, s, "渡した")
		_ = s.MarkChatAdditionSent(ctx, sent.Ref)
		_ = s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil)
		if queued, n, err := s.PendingChatAdditions(ctx); queued != 1 || n != 1 || err != nil {
			t.Fatalf("pending = %d/%d, %v", queued, n, err)
		}
		if err := s.SettleSentChatAdditions(ctx); err != nil {
			t.Fatal(err)
		}
		chat, _ := s.ReadChat(ctx)
		if len(chat.Additions) != 1 || chat.Additions[0].ID != q.ID {
			t.Errorf("additions = %+v", chat.Additions)
		}
		if got := strings.Join(owners(t, s), ","); got != "調べて:,渡した:unknown" {
			t.Errorf("owners = %s", got)
		}
	})
	t.Run("stop after the reply ended", func(t *testing.T) {
		t.Parallel()
		s, _ := newWorkspaceStore(t)
		turn := mustPost(t, s, "調べて", nil)
		mustAdd(t, s, "持っていた")
		sent := mustAdd(t, s, "渡した")
		_ = s.MarkChatAdditionSent(ctx, sent.Ref)
		_ = s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil)
		if err := s.SettleChatAdditions(ctx); err != nil {
			t.Fatal(err)
		}
		chat, _ := s.ReadChat(ctx)
		if len(chat.Additions) != 0 {
			t.Errorf("additions = %+v", chat.Additions)
		}
		if got := strings.Join(owners(t, s), ","); got != "調べて:,持っていた:dropped,渡した:unknown" {
			t.Errorf("owners = %s", got)
		}
	})
}

// 経路 chat の印の検査は、返事の途中で読まれた追加の指示があっても通り、記録の「発言」は返事を始めた発言に、
// 読まれた追加の指示を順につなげたもの（送らずに止めた分・読まれたか分からない分は入れない）。
func TestChatAddition_ChatMarkQuotesSteeredInstructions(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	turn := mustPost(t, s, "反映して", nil)
	a := mustAdd(t, s, "予算も上げて")
	if _, err := s.ConsumeChatAddition(ctx, a.Ref, ChatDeliverySteered); err != nil {
		t.Fatal(err)
	}
	u := mustAdd(t, s, "これは分からない")
	if _, err := s.ConsumeChatAddition(ctx, u.Ref, ChatDeliveryUnknown); err != nil {
		t.Fatal(err)
	}
	var quote string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		r, err := resolveChatMark(ctx, tx, turn.EngineSession)
		quote = r.evidence.Quote
		return err
	})
	if err != nil {
		t.Fatalf("resolveChatMark: %v", err)
	}
	if quote != "反映して\n\n予算も上げて" {
		t.Errorf("quote = %q", quote)
	}
	if err := s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckChatMark(ctx, turn.EngineSession); !errors.Is(err, ErrChatMarkInvalid) {
		t.Errorf("mark after the reply = %v", err)
	}
}
