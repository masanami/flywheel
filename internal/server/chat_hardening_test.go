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
	r := lastReply(waitReply(t, e.port))
	// 返事の失敗の記録とプロセスの停止は別々に起きるので、停止は待って見る。
	for end := time.Now().Add(30 * time.Second); !conv.isExited() && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if r.State != "failed" || !conv.isExited() {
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
		if _, err := st.PostChatMessageWithEngine(context.Background(), "次", nil, nil, "claude"); err != nil {
			t.Error(err)
		}
	}
	conv.prompt(permissionPrompt("late"))
	m := getChat(t, e.port).Messages
	if len(m) != 4 || len(m[1].Prompts) != 1 || len(m[3].Prompts) != 0 {
		t.Errorf("messages = %+v", m)
	}
}

// 前の返事を終えたプロセスが、次の発言を読まずに終わったら、新しいプロセスへ送り直し、返事は失敗にしない。
// 送り直す発言には、元の発言の設定と見ているものを引き継ぐ。
func TestChat_UtteranceToADyingProcessIsSentAgain(t *testing.T) {
	e := newChatEnv(t)
	st, err := core.OpenWorkspace(e.ws)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "課題の題名", DoneCriteria: "d"}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	conv := e.send(t, 0, "x")
	conv.started()
	conv.reply(core.ChatStateDone, nil)
	if code, body := apiPost(t, e.port, chatBase+"/messages", `{"text":"y","settings":{"model":"opus","effort":"high"},"viewing":{"challenge_id":"C-1"}}`); code != 200 {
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
	} else {
		want := core.ChatSettings{Model: "opus", Effort: "high"}
		if u.Settings != want || next.in.Settings != want {
			t.Errorf("settings: sent %+v, started with %+v, want %+v", u.Settings, next.in.Settings, want)
		}
		if u.Viewing == nil || u.Viewing.ChallengeID != "C-1" || u.Viewing.Title != "課題の題名" {
			t.Errorf("viewing = %+v", u.Viewing)
		}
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

// 発言の後に、途中の分にならない行（考えている途中の分など）だけを出して終わったら、発言は読まれたので送り直さない。
func TestChat_ExitAfterAQuietLineOnAReusedProcessIsFailed(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "x")
	conv.reply(core.ChatStateDone, nil)
	if code, body := sendChat(t, e.port, "y"); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	conv.waitSend(t)
	conv.emit(func(ev core.ChatConversationEvents) { ev.OutputAfterSend() })
	conv.exit("exit status 1")
	if r := lastReply(waitReply(t, e.port)); r.State != "failed" || e.inv.starts() != 1 {
		t.Errorf("reply = %+v, starts = %d", r, e.inv.starts())
	}
}

// dyingReuse は、使い回したプロセスへ 2 つ目の発言を送り、何も出さずに終わらせる。送り直しが op を取る前に
// window を呼ぶ。
func dyingReuse(t *testing.T, e *chatEnvT, window func()) {
	t.Helper()
	done := make(chan struct{})
	e.s.chat.beforeRedeliver = func() {
		defer close(done)
		window()
	}
	conv := e.send(t, 0, "x")
	conv.reply(core.ChatStateDone, nil)
	if code, body := sendChat(t, e.port, "y"); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	conv.waitSend(t)
	conv.exit("")
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the resend did not start")
	}
}

// 送り直しの前に「止める」を受けたら、返事は stopped で、新しいプロセスは起動しない。
func TestChat_StopBeforeTheResendStopsTheReply(t *testing.T) {
	e := newChatEnv(t)
	var code int
	var readErr error
	var chat *core.Chat
	dyingReuse(t, e, func() {
		// 「止める」が戻った直後（送り直しが動く前）に、ストアの返事が止めた状態になっていることを見る。
		code, _ = apiPost(t, e.port, chatBase+"/stop", "")
		st, err := core.OpenWorkspace(e.ws)
		if err != nil {
			readErr = err
			return
		}
		defer func() { _ = st.Close() }()
		chat, readErr = st.ReadChat(context.Background())
	})
	if code != http.StatusNoContent {
		t.Fatalf("stop = %d", code)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	if chat.Replying || chat.Messages[len(chat.Messages)-1].State != core.ChatStateStopped {
		t.Errorf("chat right after stop = %+v", chat)
	}
	if r := lastReply(waitReply(t, e.port)); r.State != "stopped" {
		t.Errorf("reply = %+v", r)
	}
	time.Sleep(100 * time.Millisecond) // 送り直しが起動しないことを見る
	if e.inv.starts() != 1 {
		t.Errorf("starts = %d", e.inv.starts())
	}
}

// 送り直しの前にサーバを止めたら、返事は stopped を記録してからストアを閉じ（送り直しが動く前に記録済み）、
// 新しいプロセスは起動しない。
func TestChat_ShutdownBeforeTheResendStopsTheReply(t *testing.T) {
	e := newChatEnv(t)
	var shutdownErr, readErr error
	var chat *core.Chat
	dyingReuse(t, e, func() {
		if shutdownErr = e.s.Shutdown(); shutdownErr != nil {
			return
		}
		st, err := core.OpenWorkspace(e.ws)
		if err != nil {
			readErr = err
			return
		}
		defer func() { _ = st.Close() }()
		chat, readErr = st.ReadChat(context.Background())
	})
	if shutdownErr != nil || readErr != nil {
		t.Fatal(shutdownErr, readErr)
	}
	if chat.Replying || chat.Messages[len(chat.Messages)-1].State != core.ChatStateStopped {
		t.Errorf("chat at shutdown = %+v", chat)
	}
	time.Sleep(100 * time.Millisecond)
	if e.inv.starts() != 1 {
		t.Errorf("starts = %d", e.inv.starts())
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

// 終了の待ちを過ぎてから書きに来た者（止まらなかったプロセスの後始末）は、閉じたストアを開き直さない
// （開き直すと、サーバが終わった後もワークスペースの .flywheel にファイルが書かれる。flywheel#1693）。
func TestChat_WriteAfterShutdownDoesNotReopenTheStore(t *testing.T) {
	ws := initWorkspace(t)
	s, _ := startChatServer(t, newFakeChat(), eventsConfig{}, core.FleetWorkspace{Name: "w", Path: ws})
	s.chat.withStore("w", func(*core.Store) {})
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	wrote := false
	s.chat.withStore("w", func(*core.Store) { wrote = true })
	if wrote {
		t.Error("a write after shutdown borrowed the store")
	}
	if e := s.fleet.byName["w"]; e.store != nil {
		t.Error("the store was reopened after shutdown")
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
