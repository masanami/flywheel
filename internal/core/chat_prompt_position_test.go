package core

import (
	"context"
	"reflect"
	"testing"
)

// 問いが返事のどこで出たかの記録（docs/features/chat-session.md の S3。AC-75188a2a）の試験。実ストアで見る。

func speak(t *testing.T, s *Store, reply int64, text string) {
	t.Helper()
	must(t, s.AppendChatSpeech(context.Background(), reply, text))
}

func promptsOf(t *testing.T, s *Store, reply int64) []ChatPrompt {
	t.Helper()
	return replyOf(t, s, reply).Prompts
}

func wantPosition(t *testing.T, p ChatPrompt, body, tools int) {
	t.Helper()
	if p.Position == nil {
		t.Fatalf("prompt %d: Position = nil, want {%d %d}", p.ID, body, tools)
	}
	if *p.Position != (ChatPromptPosition{BodyChars: body, ActivityCount: tools}) {
		t.Errorf("prompt %d: Position = %+v, want {BodyChars:%d ActivityCount:%d}", p.ID, *p.Position, body, tools)
	}
}

// 位置は問いを記録した時点の本文の文字数と道具の数で、後から文と道具が足されても、道具の状態が変わっても、
// 問いに答えても、返事を終えても変わらない。
func TestChatPromptPosition_FixedAtTheRecordAndKeptAfterTheReplyGrows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	turn := mustPost(t, s, "q", nil)
	reply := turn.ReplyMessageID
	speak(t, s, reply, "確かめます。") // 6 文字
	startTool(t, s, reply, "t1", "Bash", "ls")
	id := mustPrompt(t, s, reply, questionRequest("r1"))
	wantPosition(t, promptsOf(t, s, reply)[0], 6, 1)

	must(t, s.FinishChatTool(ctx, reply, "t1", true)) // 状態が変わる
	speak(t, s, reply, "続きです。")
	startTool(t, s, reply, "t2", "Read", "f")
	_, err := s.AnswerChatPrompt(ctx, id, ChatPromptAnswer{Answers: map[string]string{"色は？": "赤", "形は？": "丸"}})
	must(t, err)
	must(t, s.FinishChatReplyWithUsage(ctx, reply, ChatStateDone, nil, nil))
	got := promptsOf(t, s, reply)
	if len(got) != 1 || got[0].State != ChatPromptAnswered {
		t.Fatalf("prompts = %+v", got)
	}
	wantPosition(t, got[0], 6, 1)
}

// 本文はコードポイントの数で数える（バイト数でも UTF-16 の単位でもない）。区切りの空行も本文の文字に入る。
func TestChatPromptPosition_CountsUnicodeCodePoints(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	turn := mustPost(t, s, "q", nil)
	reply := turn.ReplyMessageID
	speak(t, s, reply, "🎉あ") // 2 コードポイント（UTF-8 で 7 バイト、UTF-16 で 3 単位）
	speak(t, s, reply, "é")  // 1 コードポイント。前の文との間の空行 2 文字が入る
	mustPrompt(t, s, reply, questionRequest("r1"))
	wantPosition(t, promptsOf(t, s, reply)[0], 2+2+1, 0)
}

// 本文も道具も無いうちの問いは 0 と 0 で、位置は空ではない。文だけ・道具だけのうちの問いも数える。
func TestChatPromptPosition_ZeroIsNotEmpty(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	turn := mustPost(t, s, "q", nil)
	reply := turn.ReplyMessageID
	mustPrompt(t, s, reply, questionRequest("r1"))
	speak(t, s, reply, "abc")
	mustPrompt(t, s, reply, questionRequest("r2"))
	startTool(t, s, reply, "t1", "Bash", "ls")
	mustPrompt(t, s, reply, questionRequest("r3"))

	got := promptsOf(t, s, reply)
	if len(got) != 3 {
		t.Fatalf("prompts = %+v", got)
	}
	wantPosition(t, got[0], 0, 0)
	wantPosition(t, got[1], 3, 0)
	wantPosition(t, got[2], 3, 1)
}

func TestChatPromptPosition_OnlyToolsBeforeTheQuestion(t *testing.T) {
	t.Parallel()
	s, _ := newWorkspaceStore(t)
	reply := mustPost(t, s, "q", nil).ReplyMessageID
	startTool(t, s, reply, "t1", "Bash", "ls")
	mustPrompt(t, s, reply, questionRequest("r1"))
	wantPosition(t, promptsOf(t, s, reply)[0], 0, 1)
}

// 道具は状態を問わず数える（running・ok・error が混ざっていても）。
func TestChatPromptPosition_CountsToolsOfAnyState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	reply := mustPost(t, s, "q", nil).ReplyMessageID
	startTool(t, s, reply, "t1", "Bash", "a")
	startTool(t, s, reply, "t2", "Bash", "b")
	startTool(t, s, reply, "t3", "Bash", "c")
	must(t, s.FinishChatTool(ctx, reply, "t1", true))
	must(t, s.FinishChatTool(ctx, reply, "t2", false))
	mustPrompt(t, s, reply, questionRequest("r1"))
	wantPosition(t, promptsOf(t, s, reply)[0], 0, 3)
}

// 1 回の返事に問いが 2 回出ると、2 件目の位置は進み、1 件目は変わらない。
func TestChatPromptPosition_TwoQuestionsInOneReply(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	reply := mustPost(t, s, "q", nil).ReplyMessageID
	speak(t, s, reply, "前")
	first := mustPrompt(t, s, reply, questionRequest("r1"))
	_, err := s.AnswerChatPrompt(ctx, first, ChatPromptAnswer{Answers: map[string]string{"色は？": "赤", "形は？": "丸"}})
	must(t, err)
	speak(t, s, reply, "後ろ")
	startTool(t, s, reply, "t1", "Bash", "ls")
	mustPrompt(t, s, reply, questionRequest("r2"))
	got := promptsOf(t, s, reply)
	wantPosition(t, got[0], 1, 0)
	wantPosition(t, got[1], 1+2+2, 1)
}

// 許可の確認は位置を持たない。返事の合間に断った確認（問いを含む）は、本文のある返事でも位置を持たない。
func TestChatPromptPosition_NilForPermissionsAndDeniedPrompts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	reply := mustPost(t, s, "q", nil).ReplyMessageID
	speak(t, s, reply, "本文")
	startTool(t, s, reply, "t1", "Bash", "ls")
	mustPrompt(t, s, reply, permissionRequest("r1"))
	must(t, s.RecordDeniedChatPrompt(ctx, reply, permissionRequest("r2"), "後で"))
	must(t, s.RecordDeniedChatPrompt(ctx, reply, questionRequest("r3"), "後で"))
	got := promptsOf(t, s, reply)
	if len(got) != 3 {
		t.Fatalf("prompts = %+v", got)
	}
	for _, p := range got {
		if p.Position != nil {
			t.Errorf("prompt %d (%s, %s): Position = %+v, want nil", p.ID, p.Kind, p.State, *p.Position)
		}
	}
}

// 位置は、答えた問い・取り下げた問い・止めて答えられなかった問いでも残る。
func TestChatPromptPosition_KeptForEveryEndState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, _ := newWorkspaceStore(t)
	reply := mustPost(t, s, "q", nil).ReplyMessageID
	speak(t, s, reply, "ab")
	a := mustPrompt(t, s, reply, questionRequest("r1"))
	mustPrompt(t, s, reply, questionRequest("r2"))
	startTool(t, s, reply, "t1", "Bash", "ls")
	mustPrompt(t, s, reply, questionRequest("r3"))
	_, err := s.AnswerChatPrompt(ctx, a, ChatPromptAnswer{Answers: map[string]string{"色は？": "赤", "形は？": "丸"}})
	must(t, err)
	n, err := s.ExpireChatPromptByRequest(ctx, reply, "r2")
	must(t, err)
	if n != 1 {
		t.Fatalf("expired = %d, want 1", n)
	}
	n, err = s.StopInterruptedChatReplies(ctx)
	must(t, err)
	if n != 1 {
		t.Fatalf("stopped = %d, want 1", n)
	}
	got := promptsOf(t, s, reply)
	wantStates := []ChatPromptState{ChatPromptAnswered, ChatPromptExpired, ChatPromptExpired}
	for i, p := range got {
		if p.State != wantStates[i] {
			t.Errorf("prompt %d state = %s, want %s", i, p.State, wantStates[i])
		}
	}
	wantPosition(t, got[0], 2, 0)
	wantPosition(t, got[1], 2, 0)
	wantPosition(t, got[2], 2, 1)
}

// ストアを開き直した後と、会話を閉じて別の会話を挟み「続ける」で開いた後で、会話の文・問い・回答・位置が同じ（AC-75188a2a）。
func TestChatPromptPosition_SameAfterReopenAndResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, dir := newWorkspaceStore(t)
	reply := mustPost(t, s, "q", nil).ReplyMessageID
	speak(t, s, reply, "🎉前")
	startTool(t, s, reply, "t1", "Bash", "ls")
	id := mustPrompt(t, s, reply, questionRequest("r1"))
	_, err := s.AnswerChatPrompt(ctx, id, ChatPromptAnswer{Answers: map[string]string{"色は？": "赤", "形は？": "丸"}})
	must(t, err)
	speak(t, s, reply, "続き")
	must(t, s.FinishChatTool(ctx, reply, "t1", true))
	must(t, s.FinishChatReplyWithUsage(ctx, reply, ChatStateDone, nil, nil))
	before, err := s.ReadChat(ctx)
	must(t, err)
	engineSession := before.Session.EngineSession
	wantPosition(t, before.Messages[1].Prompts[0], 2, 1)

	must(t, s.Close())
	reopened, err := OpenWorkspace(dir)
	must(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	after, err := reopened.ReadChat(ctx)
	must(t, err)
	if !reflect.DeepEqual(before.Messages, after.Messages) {
		t.Errorf("messages after reopening differ:\nbefore %+v\nafter  %+v", before.Messages, after.Messages)
	}

	must(t, reopened.CloseChat(ctx))
	mustPost(t, reopened, "別の会話", nil)
	other, err := reopened.ReadChat(ctx)
	must(t, err)
	must(t, reopened.FinishChatReplyWithUsage(ctx, other.Messages[1].ID, ChatStateDone, nil, nil))
	must(t, reopened.ResumeChatSession(ctx, engineSession, true))
	resumed, err := reopened.ReadChat(ctx)
	must(t, err)
	if resumed.Session.EngineSession != engineSession {
		t.Fatalf("resumed session = %s, want %s", resumed.Session.EngineSession, engineSession)
	}
	if !reflect.DeepEqual(before.Messages, resumed.Messages) {
		t.Errorf("messages after resuming differ:\nbefore  %+v\nresumed %+v", before.Messages, resumed.Messages)
	}
}
