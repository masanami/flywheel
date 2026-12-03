package server

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// このファイルは、対話の欄のまれな場面の試験（ストアは実物。偽は実行エンジンだけ）。

// loseStore はワークスペースのストアを借りられなくし、戻す関数を返す。
func loseStore(t *testing.T, ws string) (restore func()) {
	t.Helper()
	dir := filepath.Join(ws, ".flywheel")
	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Rename(dir+".away", dir); err != nil {
			t.Error(err)
		}
	}
}

func TestChat_PromptWithoutAStoreIsDeniedToTheEngine(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "x")
	restore := loseStore(t, e.ws)
	conv.prompt(permissionPrompt("r1"))
	restore()
	select {
	case a := <-conv.answers:
		if a.requestID != "r1" || a.answer.Decision != core.ChatDecisionDeny {
			t.Errorf("answer = %+v", a)
		}
	default:
		t.Fatal("the engine is still waiting for an answer")
	}
}

// 返事の途中の確認を記録も断りもできなければ、プロセスを止めて返事を終える。
func TestChat_PromptThatCanNeitherBeRecordedNorDeniedStopsTheProcess(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "x")
	conv.answerErr = errChatAnswerNotSent
	conv.prompt(core.ChatPromptRequest{RequestID: "bad"}) // 記録できない形
	if r := lastReply(waitReply(t, e.port)); r.State != "failed" || !conv.isExited() {
		t.Errorf("reply = %+v, exited = %v", r, conv.isExited())
	}
}

// 返事の合間の確認を断っている間に次の発言が記録されても、断った記録は前の返事の行に付く。
func TestChat_DeniedBetweenRepliesStaysOnTheFinishedReply(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "x")
	conv.reply(core.ChatStateDone, nil)
	conv.onAnswer = func() {
		// サーバのメモリがまだ合間のうちに、ストアには次の返事の行ができる。
		st, err := core.OpenWorkspace(e.ws)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = st.Close() }()
		if _, err := st.PostChatMessage(context.Background(), "次", nil); err != nil {
			t.Error(err)
		}
	}
	conv.prompt(permissionPrompt("late"))
	m := getChat(t, e.port).Messages
	if len(m) != 4 || len(m[1].Prompts) != 1 || len(m[3].Prompts) != 0 {
		t.Errorf("messages = %+v", m)
	}
}

// 送れた答えの記録は、ストアが戻るまでやり直す。
func TestChat_SentAnswerIsRecordedAfterTheStoreComesBack(t *testing.T) {
	e := newChatEnv(t)
	conv, p := e.askPrompt(t, permissionPrompt("r1"))
	restored := make(chan struct{})
	conv.onAnswer = func() {
		restore := loseStore(t, e.ws)
		go func() {
			defer close(restored)
			time.Sleep(300 * time.Millisecond)
			restore()
		}()
	}
	if code, body := e.answer(t, p.ID, `{"decision":"allow"}`); code != http.StatusNoContent {
		t.Fatalf("answer = %d %s", code, body)
	}
	<-restored
	if got := onlyPrompt(t, e.port); got.State != "allowed" {
		t.Errorf("prompt = %+v", got)
	}
}

// 上限まで記録できなければ、送った答えを応答とログに残す。
func TestChat_SentAnswerThatCannotBeRecordedIsReported(t *testing.T) {
	e := newChatEnv(t)
	var logged []string
	e.s.chat.recordWait = 200 * time.Millisecond
	e.s.chat.logf = func(format string, _ ...any) { logged = append(logged, format) }
	conv, p := e.askPrompt(t, permissionPrompt("r1"))
	var restore func()
	conv.onAnswer = func() { restore = loseStore(t, e.ws) }
	code, body := e.answer(t, p.ID, `{"decision":"allow"}`)
	restore()
	if code != http.StatusInternalServerError || !strings.Contains(body, "許可した") || !strings.Contains(body, "Bash") {
		t.Errorf("answer = %d %s", code, body)
	}
	if len(logged) != 1 {
		t.Errorf("logged = %q", logged)
	}
}

// 前の返事を終えたプロセスが、次の発言を読まずに終わったら、新しいプロセスへ送り直し、返事は失敗にしない。
func TestChat_UtteranceToADyingProcessIsSentAgain(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "x")
	conv.started()
	conv.reply(core.ChatStateDone, nil)
	if code, body := sendChat(t, e.port, "y"); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	conv.waitSend(t)
	conv.exit("")
	deadline := time.Now().Add(10 * time.Second)
	for e.inv.starts() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("no second process: %+v", getChat(t, e.port))
		}
		time.Sleep(10 * time.Millisecond)
	}
	next := e.inv.conv(t, 1)
	if u := next.waitSend(t); u.Text != "y" || !next.in.Resume || next.in.SessionID != conv.in.SessionID {
		t.Fatalf("sent %+v with %+v", u, next.in)
	}
	// 送り直しは 1 回だけ。
	next.exit("exit status 1")
	if r := lastReply(waitReply(t, e.port)); r.State != "failed" {
		t.Errorf("reply = %+v", r)
	}
	if e.inv.starts() != 2 {
		t.Errorf("starts = %d", e.inv.starts())
	}
}

// 途中の分が届いた後の終わりは、送り直さず failed。
func TestChat_ExitAfterOutputOnAReusedProcessIsFailed(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "x")
	conv.reply(core.ChatStateDone, nil)
	if code, body := sendChat(t, e.port, "y"); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	conv.waitSend(t)
	conv.speech("途中")
	conv.exit("exit status 1")
	if r := lastReply(waitReply(t, e.port)); r.State != "failed" || e.inv.starts() != 1 {
		t.Errorf("reply = %+v, starts = %d", r, e.inv.starts())
	}
}

// slowStopInvoker は、止めても終わりを渡さない実行エンジン（出力の管を読み切れていない状態）。
type slowStopInvoker struct{ *fakeChat }

func (s slowStopInvoker) StartConversation(ctx context.Context, in core.ChatStartInput, ev core.ChatConversationEvents) (core.ChatConversation, error) {
	conv, err := s.fakeChat.StartConversation(ctx, in, ev)
	if err != nil {
		return nil, err
	}
	return slowStopConv{conv}, nil
}

type slowStopConv struct{ core.ChatConversation }

func (slowStopConv) Stop(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// プロセスの終わりが停止の待ちに間に合わなくても、返事は stopped を記録してからストアを閉じる。
func TestChat_ShutdownRecordsStoppedEvenIfTheProcessIsSlowToEnd(t *testing.T) {
	ws := initWorkspace(t)
	inv := newFakeChat()
	s, port := startChatServer(t, slowStopInvoker{inv}, eventsConfig{}, core.FleetWorkspace{Name: "w", Path: ws})
	if code, body := sendChat(t, port, "x"); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	chat, err := st.ReadChat(context.Background())
	if err != nil || chat.Messages[1].State != core.ChatStateStopped {
		t.Errorf("chat = %+v (%v)", chat, err)
	}
}

// 起動の片付けは、終わったサーバの一時のディレクトリだけを消す。
func TestChat_StartupRemovesOnlyDeadServersPathDirectories(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	dead := filepath.Join(tmp, chatBinPrefix+strconv.Itoa(ended.Process.Pid)+"-1")
	alive := filepath.Join(tmp, chatBinPrefix+strconv.Itoa(os.Getpid())+"-1")
	other := filepath.Join(tmp, chatBinPrefix+"12345")
	for _, d := range []string{dead, alive, other} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/bin/sh", filepath.Join(d, "flywheel")); err != nil {
			t.Fatal(err)
		}
	}
	startChatServer(t, newFakeChat(), eventsConfig{})
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Errorf("the dead server's directory remains: %v", err)
	}
	for _, d := range []string{alive, other} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s was removed: %v", d, err)
		}
	}
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Errorf("the link target was removed: %v", err)
	}
	dir, cleanup, err := newChatRunner(nil).prepareChatBin()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if !strings.HasPrefix(filepath.Base(dir), chatBinPrefix+strconv.Itoa(os.Getpid())+"-") {
		t.Errorf("dir = %q", dir)
	}
}
