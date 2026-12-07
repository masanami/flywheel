package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// このファイルは、返事が進行中の間に送った発言（追加の指示。flywheel#1475）の試験。

func (c *fakeConv) waitSteer(t *testing.T) core.ChatAddition {
	t.Helper()
	select {
	case a := <-c.steers:
		return a
	case <-time.After(10 * time.Second):
		t.Fatal("no additional instruction was handed to the engine")
		return core.ChatAddition{}
	}
}

func (c *fakeConv) additionRead(ref string, intoReply bool) {
	c.emit(func(ev core.ChatConversationEvents) { ev.AdditionRead(ref, intoReply) })
}

// sendAddition は返事が進行中の間に送り、追加の指示として受けたことを確かめて、その識別を返す。
func sendAddition(t *testing.T, port int, text string) int64 {
	t.Helper()
	code, body := sendChat(t, port, text)
	if code != 200 || !strings.Contains(body, `"addition_id"`) {
		t.Fatalf("send while replying = %d %s", code, body)
	}
	for _, a := range getChat(t, port).Additions {
		if a.Body == text {
			return a.ID
		}
	}
	return 0
}

// waitChat は cond が真になるまで会話を読み直す。
func waitChat(t *testing.T, port int, what string, cond func(view.ChatResponse) bool) view.ChatResponse {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		c := getChat(t, port)
		if cond(c) {
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %+v", what, c)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func ownerDeliveries(c view.ChatResponse) []string {
	var out []string
	for _, m := range c.Messages {
		if m.Role == "owner" {
			out = append(out, m.Body+":"+m.Delivery)
		}
	}
	return out
}

// Claude Code の形: 渡した追加の指示は sent（取り消せない）で、進行中の返事の途中で読まれたら steered の発言になる。
// 設定は変えず、返事の行は増えない。
func TestChatAddition_HandedThenReadIntoTheReply(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "調べて")
	id := sendAddition(t, e.port, "ついでに B も")
	add := conv.waitSteer(t)
	if add.Text != "ついでに B も" || add.Ref == "" {
		t.Fatalf("steer = %+v", add)
	}
	c := getChat(t, e.port)
	if len(c.Additions) != 1 || c.Additions[0].State != "sent" {
		t.Fatalf("additions = %+v", c.Additions)
	}
	if code, body := apiPost(t, e.port, fmt.Sprintf("%s/additions/%d/cancel", chatBase, id), `{}`); code != 409 {
		t.Errorf("cancel after handing = %d %s, want 409", code, body)
	}
	conv.additionRead(add.Ref, true)
	conv.reply(core.ChatStateDone, nil)
	c = waitReply(t, e.port)
	if got := ownerDeliveries(c); strings.Join(got, ",") != "調べて:,ついでに B も:steered" {
		t.Errorf("owner messages = %v", got)
	}
	if len(c.Messages) != 3 || len(c.Additions) != 0 || e.inv.starts() != 1 {
		t.Errorf("messages = %d, additions = %+v, starts = %d", len(c.Messages), c.Additions, e.inv.starts())
	}
}

// Claude Code が返事の後に、渡した追加の指示から次の返事を始めたら、その発言（next）と返事の行を作り、以後の途中の
// 分はその返事へ書く。flywheel は同じ指示を送り直さない。
func TestChatAddition_EngineStartsTheNextReply(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "調べて")
	sendAddition(t, e.port, "次にこれ")
	add := conv.waitSteer(t)
	conv.reply(core.ChatStateDone, nil)
	waitChat(t, e.port, "the first reply did not end", func(c view.ChatResponse) bool { return c.Messages[1].State == "done" })
	conv.additionRead(add.Ref, false)
	conv.speech("次の返事")
	c := getChat(t, e.port)
	if c.State != "replying" || len(c.Messages) != 4 || lastReply(c).Body != "次の返事" {
		t.Fatalf("chat = %+v", c)
	}
	conv.reply(core.ChatStateDone, nil)
	c = waitReply(t, e.port)
	if got := ownerDeliveries(c); strings.Join(got, ",") != "調べて:,次にこれ:next" {
		t.Errorf("owner messages = %v", got)
	}
	select {
	case u := <-conv.sent:
		t.Errorf("the addition was sent again: %+v", u)
	default:
	}
}

// 受けられない（Codex でターンが無い等）ときは flywheel が持ち（queued・取り消せる）、返事が正常に終わったら、
// 残っている分を 1 件ずつ、順に次の発言として送る。
func TestChatAddition_QueuedIsCancellableAndSentInOrderAfterADoneReply(t *testing.T) {
	e := newChatEnv(t)
	e.inv.steerErr = core.ErrChatSteerUnavailable
	conv := e.send(t, 0, "調べて")
	first := sendAddition(t, e.port, "1 つ目")
	dropped := sendAddition(t, e.port, "取り消す分")
	sendAddition(t, e.port, "2 つ目")
	c := getChat(t, e.port)
	if len(c.Additions) != 3 || c.Additions[0].State != "queued" {
		t.Fatalf("additions = %+v", c.Additions)
	}
	if code, body := apiPost(t, e.port, fmt.Sprintf("%s/additions/%d/cancel", chatBase, dropped), `{}`); code != 204 {
		t.Fatalf("cancel = %d %s", code, body)
	}
	if code, _ := apiPost(t, e.port, fmt.Sprintf("%s/additions/%d/cancel", chatBase, dropped), `{}`); code != 404 {
		t.Errorf("cancel again = %d, want 404", code)
	}
	if first == 0 {
		t.Fatal("no addition id")
	}
	conv.reply(core.ChatStateDone, nil)
	if u := conv.waitSend(t); u.Text != "1 つ目" {
		t.Fatalf("sent %q first", u.Text)
	}
	conv.reply(core.ChatStateDone, nil)
	if u := conv.waitSend(t); u.Text != "2 つ目" {
		t.Fatalf("sent %q second", u.Text)
	}
	conv.reply(core.ChatStateDone, nil)
	c = waitChat(t, e.port, "the queue was not drained", func(c view.ChatResponse) bool {
		return c.State == view.ChatStateIdle && len(c.Additions) == 0 && len(c.Messages) == 6
	})
	if got := ownerDeliveries(c); strings.Join(got, ",") != "調べて:,1 つ目:next,2 つ目:next" {
		t.Errorf("owner messages = %v", got)
	}
	if e.inv.starts() != 1 {
		t.Errorf("starts = %d", e.inv.starts())
	}
}

// 失敗・停止で返事が終わったら、まだ読まれていない分を送らない: flywheel が持っていた分は dropped、渡した分は
// unknown の発言になり、次の返事は始まらない。
func TestChatAddition_FailedReplyDoesNotStartTheNext(t *testing.T) {
	for _, tc := range []struct {
		name     string
		steerErr error
		want     string
	}{
		{"queued", core.ErrChatSteerUnavailable, "dropped"},
		{"handed", nil, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newChatEnv(t)
			e.inv.steerErr = tc.steerErr
			conv := e.send(t, 0, "調べて")
			sendAddition(t, e.port, "追加")
			if tc.steerErr == nil {
				conv.waitSteer(t)
			}
			conv.reply(core.ChatStateFailed, nil)
			c := waitReply(t, e.port)
			if got := ownerDeliveries(c); strings.Join(got, ",") != "調べて:,追加:"+tc.want {
				t.Errorf("owner messages = %v", got)
			}
			if len(c.Additions) != 0 || len(c.Messages) != 3 {
				t.Errorf("chat = %+v", c)
			}
			time.Sleep(50 * time.Millisecond)
			select {
			case u := <-conv.sent:
				t.Errorf("an utterance was sent after the failure: %+v", u)
			default:
			}
		})
	}
}

// 止めるボタンも同じ（返事は stopped、持っていた分は dropped）。
func TestChatAddition_StopDropsTheQueue(t *testing.T) {
	e := newChatEnv(t)
	e.inv.steerErr = core.ErrChatSteerUnavailable
	e.send(t, 0, "調べて")
	sendAddition(t, e.port, "追加")
	e.post(t, "/stop", 204)
	c := waitReply(t, e.port)
	if got := ownerDeliveries(c); strings.Join(got, ",") != "調べて:,追加:dropped" || c.Messages[1].State != "stopped" {
		t.Errorf("chat = %+v", c)
	}
}

// Codex の形: 受けたことが確かなら、その場で steered の発言にする。渡せたか分からない誤りは、送り直さずに unknown。
func TestChatAddition_AppliedAndUnknownOutcomes(t *testing.T) {
	e := newChatEnv(t)
	e.inv.steerOutcome = core.ChatSteerApplied
	conv := e.send(t, 0, "調べて")
	sendAddition(t, e.port, "確かに入る")
	conv.waitSteer(t)
	conv.mu.Lock()
	conv.steerErr = errors.New("write: broken pipe")
	conv.mu.Unlock()
	sendAddition(t, e.port, "分からない")
	c := getChat(t, e.port)
	if got := ownerDeliveries(c); strings.Join(got, ",") != "調べて:,確かに入る:steered,分からない:unknown" {
		t.Errorf("owner messages = %v", got)
	}
	if len(c.Additions) != 0 || c.State != "replying" {
		t.Errorf("chat = %+v", c)
	}
}

// 返事の合間にプロセスが終わったら、渡して読まれていない分は unknown にする（次の発言として送り直さない）。
func TestChatAddition_ExitBetweenRepliesSettlesHandedOnes(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "調べて")
	sendAddition(t, e.port, "渡した")
	conv.waitSteer(t)
	conv.reply(core.ChatStateDone, nil)
	waitChat(t, e.port, "the reply did not end", func(c view.ChatResponse) bool { return c.Messages[1].State == "done" })
	conv.exit("")
	c := waitChat(t, e.port, "the handed addition was not settled", func(c view.ChatResponse) bool { return len(c.Additions) == 0 })
	if got := ownerDeliveries(c); strings.Join(got, ",") != "調べて:,渡した:unknown" {
		t.Errorf("owner messages = %v", got)
	}
	if e.inv.starts() != 1 {
		t.Errorf("starts = %d", e.inv.starts())
	}
}

// 追加の指示を、返事を始めた発言と同じプロセス・同じ会話へ渡し、設定の変更は送らない（本文の settings は無視する）。
func TestChatAddition_DoesNotChangeSettings(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "調べて")
	code, body := apiPost(t, e.port, chatBase+"/messages", `{"text":"追加","settings":{"model":"other","effort":"high"}}`)
	if code != 200 {
		t.Fatalf("POST = %d %s", code, body)
	}
	conv.waitSteer(t)
	if c := getChat(t, e.port); c.Settings != nil {
		t.Errorf("settings changed to %+v", c.Settings)
	}
	st, err := core.OpenWorkspace(e.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	chat, err := st.ReadChat(context.Background())
	if err != nil || chat.Session.Settings != (core.ChatSettings{}) {
		t.Errorf("session settings = %+v (%v)", chat.Session.Settings, err)
	}
}

// 先に flywheel が持っている分があれば、後から送った分も実行エンジンへ渡さずに後ろへ並べる（古い順に読ませる）。
func TestChatAddition_KeepsOrderBehindHeldOnes(t *testing.T) {
	e := newChatEnv(t)
	e.inv.steerErr = core.ErrChatSteerUnavailable
	conv := e.send(t, 0, "調べて")
	sendAddition(t, e.port, "A")
	conv.mu.Lock()
	conv.steerErr, conv.steerOutcome = nil, core.ChatSteerApplied
	conv.mu.Unlock()
	sendAddition(t, e.port, "B")
	select {
	case a := <-conv.steers:
		t.Fatalf("the later addition was handed ahead of the held one: %+v", a)
	default:
	}
	c := getChat(t, e.port)
	if len(c.Additions) != 2 || c.Additions[0].Body != "A" || c.Additions[1].State != "queued" {
		t.Fatalf("additions = %+v", c.Additions)
	}
	conv.reply(core.ChatStateDone, nil)
	if u := conv.waitSend(t); u.Text != "A" {
		t.Fatalf("sent %q first", u.Text)
	}
}

// 実行エンジンが読んだ追加の指示から返事を記録できなければ（止めた後で、もう発言にした等）、記録の無い返事を
// 続けさせないよう、プロセスを止める。
func TestChatAddition_UnrecordableNextReplyStopsTheEngine(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "調べて")
	conv.reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	conv.additionRead("no-such-ref", false)
	deadline := time.Now().Add(10 * time.Second)
	for !conv.isExited() {
		if time.Now().After(deadline) {
			t.Fatal("the engine was not stopped")
		}
		time.Sleep(10 * time.Millisecond)
	}
	c := getChat(t, e.port)
	if c.State != view.ChatStateIdle || len(c.Messages) != 2 {
		t.Errorf("chat = %+v", c)
	}
}

// 返事の合間にプロセスが終わったら、渡した分を unknown にしたうえで、flywheel が持っている分を次の発言として送る
// （取り残さない）。
func TestChatAddition_ExitBetweenRepliesSendsTheHeldOnes(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "調べて")
	sendAddition(t, e.port, "渡した")
	conv.waitSteer(t)
	conv.reply(core.ChatStateDone, nil)
	waitChat(t, e.port, "the reply did not end", func(c view.ChatResponse) bool { return c.Messages[1].State == "done" })
	conv.mu.Lock()
	conv.steerErr = core.ErrChatSteerUnavailable
	conv.mu.Unlock()
	sendAddition(t, e.port, "持っている")
	conv.exit("")
	waitChat(t, e.port, "the held addition was not started", func(view.ChatResponse) bool { return e.inv.starts() == 2 })
	next := e.inv.conv(t, 1)
	if u := next.waitSend(t); u.Text != "持っている" {
		t.Fatalf("sent %q", u.Text)
	}
	next.reply(core.ChatStateDone, nil)
	c := waitChat(t, e.port, "the held addition was not sent", func(c view.ChatResponse) bool {
		return c.State == view.ChatStateIdle && len(c.Additions) == 0 && len(c.Messages) == 5
	})
	if got := ownerDeliveries(c); strings.Join(got, ",") != "調べて:,渡した:unknown,持っている:next" {
		t.Errorf("owner messages = %v", got)
	}
}
