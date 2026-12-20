package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// docs/features/chat-session.md の S5「会話を要約して続ける（/compact）」の、口と、圧縮中の決まり。偽にするのは対話の実行の
// インターフェース（テスト用の実行エンジン）と休ませるための時計だけで、ストアは実物を使う。

const compactPath = "/compact"

func (e *chatEnvT) compact(t *testing.T, body string) (int, string) {
	t.Helper()
	return apiPost(t, e.port, chatBase+compactPath, body)
}

// compactOK は圧縮の口へ要求を送り、成功を確かめて、結果の行の識別を返す。
func (e *chatEnvT) compactOK(t *testing.T, instructions string) int64 {
	t.Helper()
	b, _ := json.Marshal(view.ChatCompactRequest{Instructions: instructions})
	code, body := e.compact(t, string(b))
	if code != 200 {
		t.Fatalf("POST compact = %d %s", code, body)
	}
	var out view.ChatCompactResponse
	if err := json.Unmarshal([]byte(body), &out); err != nil || out.ID == 0 {
		t.Fatalf("response = %q (%v)", body, err)
	}
	return out.ID
}

// waitCompact は会話が圧縮を頼まれるのを待ち、その「残してほしいこと」を返す。
func waitCompact(t *testing.T, c *fakeConv) string {
	t.Helper()
	select {
	case keep := <-c.compacts:
		return keep
	case <-time.After(10 * time.Second):
		t.Fatal("no compaction was requested from the engine")
		return ""
	}
}

func noCompact(t *testing.T, c *fakeConv) {
	t.Helper()
	if len(c.compacts) != 0 || len(c.sent) != 0 {
		t.Errorf("the engine received %d compactions and %d utterances, want none", len(c.compacts), len(c.sent))
	}
}

// end は圧縮（返事）の終わりを、理由つきで渡す。
func (c *fakeConv) endWithoutOutput(state core.ChatMessageState, summary string) {
	c.emit(func(ev core.ChatConversationEvents) {
		ev.ReplyEnded(core.ChatReplyEnd{State: state, ErrorSummary: summary})
	})
}

func (c *fakeConv) end(state core.ChatMessageState, total *float64, summary string) {
	c.emit(func(ev core.ChatConversationEvents) {
		ev.OutputAfterSend() // 実行エンジンは、終わりの行より前に出力の行を読んでいる
		ev.ReplyEnded(core.ChatReplyEnd{State: state, CostTotalUSD: total, ErrorSummary: summary})
	})
}

func lastTwo(c view.ChatResponse) (owner, result view.ChatMessage) {
	m := c.Messages
	return m[len(m)-2], m[len(m)-1]
}

// startedEnv は、会話の始まりの行が出て、返事 1 つが累計 0.25 USD で終わった会話（プロセスは動いたまま）を作る。
func startedEnv(t *testing.T) (*chatEnvT, *fakeConv) {
	t.Helper()
	e := newChatEnv(t)
	conv := e.send(t, 0, "最初の発言")
	conv.started()
	conv.speech("最初の返事")
	conv.reply(core.ChatStateDone, usdTotal(0.25))
	waitReply(t, e.port)
	return e, conv
}

func recordFlywheel(t *testing.T, ws, text string) {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := st.RecordChatFlywheelMessage(context.Background(), text, "claude"); err != nil {
		t.Fatal(err)
	}
}

func openChatStore(t *testing.T, ws string) *core.Store {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// 動いているプロセスへ頼み、進行中は返事と同じ（replying・止める）。圧縮の間に送った発言は送信待ちで、実行エンジンへ渡らず
// （Steer も呼ばない）、完了の後に古い順に 1 件ずつ渡る。まだ渡していない flywheel の文は最初の 1 件だけと一緒に 1 回渡る。
// 費用は累計の差で、実行モデル・effort・コンテキストは次の返事まで変わらない。圧縮より前の messages[] は変わらない。
func TestChatCompact_RunningProcessCompactsAndQueuedUtterancesFollowInOrder(t *testing.T) {
	e, conv := startedEnv(t)
	recordFlywheel(t, e.ws, "flywheel の文")
	before := getChat(t, e.port)

	id := e.compactOK(t, "  決めたことは必ず残して \n")
	if keep := waitCompact(t, conv); keep != "決めたことは必ず残して" || e.inv.starts() != 1 {
		t.Fatalf("keep = %q, starts = %d", keep, e.inv.starts())
	}
	during := getChat(t, e.port)
	owner, result := lastTwo(during)
	if during.State != "replying" || owner.Kind != "compact" || owner.Role != "owner" || owner.Body != "/compact 決めたことは必ず残して" ||
		result.Kind != "compact" || result.Role != "orchestrator" || result.State != "replying" || result.ID != id {
		t.Fatalf("during the compaction: state %q, rows %+v %+v", during.State, owner, result)
	}
	if !reflect.DeepEqual(during.Messages[:len(before.Messages)], before.Messages) {
		t.Errorf("messages before the compaction changed")
	}
	// 圧縮の間は新しい会話を作れず、同じ口からもう 1 つの圧縮も頼めない。
	e.post(t, "/new", 409)
	if code, body := e.compact(t, `{}`); code != 409 || strings.Contains(body, CodeChatNothingToCompact) {
		t.Errorf("second compaction = %d %s, want 409 conflict", code, body)
	}

	for _, text := range []string{"一", "二"} {
		if code, body := sendChat(t, e.port, text); code != 200 || !strings.Contains(body, `"addition_id"`) {
			t.Fatalf("send during the compaction = %d %s", code, body)
		}
	}
	if c := getChat(t, e.port); len(c.Additions) != 2 || c.Additions[0].State != "queued" || c.Additions[1].State != "queued" {
		t.Fatalf("additions = %+v, want two queued", c.Additions)
	}
	if len(conv.steers) != 0 || len(conv.sent) != 0 {
		t.Fatalf("the engine received %d steers and %d utterances during the compaction", len(conv.steers), len(conv.sent))
	}

	conv.end(core.ChatStateDone, usdTotal(0.75), "")
	u := conv.waitSend(t)
	if u.Text != "一" || !reflect.DeepEqual(u.FlywheelTexts, []string{"flywheel の文"}) {
		t.Fatalf("first utterance after the compaction = %+v", u)
	}
	// 圧縮の行は完了で、費用は累計の差（0.75 - 0.25）。実行モデル・effort・コンテキストは変わらない。
	mid := getChat(t, e.port)
	if mid.Usage != nil && before.Usage != nil && !reflect.DeepEqual(mid.Usage, before.Usage) {
		t.Errorf("usage changed by the compaction: %+v -> %+v", before.Usage, mid.Usage)
	}
	var compactResult view.ChatMessage
	for _, m := range mid.Messages {
		if m.ID == id {
			compactResult = m
		}
	}
	if compactResult.State != "done" || compactResult.CostUSD != 0.5 || compactResult.Body != "" || compactResult.Kind != "compact" {
		t.Errorf("result row = %+v", compactResult)
	}
	conv.reply(core.ChatStateDone, usdTotal(1.0))
	u = conv.waitSend(t)
	if u.Text != "二" || len(u.FlywheelTexts) != 0 {
		t.Fatalf("second utterance = %+v, want 二 without the flywheel text again", u)
	}
	conv.reply(core.ChatStateDone, usdTotal(1.0))
	final := waitReply(t, e.port)
	if final.CostUSD != 1.0 || len(final.Additions) != 0 || e.inv.starts() != 1 {
		t.Errorf("cost = %v, additions = %v, starts = %d", final.CostUSD, final.Additions, e.inv.starts())
	}
}

// 失敗（理由あり・なし）・利用上限・途中終了では、プロセスを止めず会話も閉じない。待っていた発言は渡らず、送っていない
// 発言（dropped）として残る。次の発言は同じプロセスへ、まだ渡していない flywheel の文と一緒に渡る。
func TestChatCompact_FailureKeepsTheProcessAndDropsTheQueue(t *testing.T) {
	long := strings.Repeat("あ", 1200)
	cases := []struct {
		name     string
		state    core.ChatMessageState
		summary  string
		wantBody string
	}{
		{"failed with a reason", core.ChatStateFailed, "Not enough messages to compact.", "Not enough messages to compact."},
		{"failed without a reason", core.ChatStateFailed, "", ""},
		{"rate limited", core.ChatStateRateLimited, "利用上限に達しました", "利用上限に達しました"},
		{"a long reason is cut", core.ChatStateFailed, long, strings.Repeat("あ", 1000)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, conv := startedEnv(t)
			recordFlywheel(t, e.ws, "flywheel の文")
			id := e.compactOK(t, "")
			waitCompact(t, conv)
			if code, _ := sendChat(t, e.port, "待っていた発言"); code != 200 {
				t.Fatal(code)
			}
			conv.end(tc.state, usdTotal(0.3), tc.summary)
			c := waitReply(t, e.port)
			var result view.ChatMessage
			var dropped []view.ChatMessage
			for _, m := range c.Messages {
				if m.ID == id {
					result = m
				}
				if m.Delivery == "dropped" {
					dropped = append(dropped, m)
				}
			}
			if result.State != string(tc.state) || result.Body != tc.wantBody || result.Kind != "compact" {
				t.Errorf("result row = %+v, want state %s body %q", result, tc.state, tc.wantBody)
			}
			if len(dropped) != 1 || dropped[0].Body != "待っていた発言" || len(c.Additions) != 0 || c.SessionID == nil {
				t.Errorf("dropped = %+v, additions = %+v, session = %v", dropped, c.Additions, c.SessionID)
			}
			if len(conv.sent) != 0 || conv.isExited() || conv.stops != 0 {
				t.Errorf("the process was used or stopped: sent %d, exited %v, stops %d", len(conv.sent), conv.isExited(), conv.stops)
			}
			// 次の発言は、同じ会話の続きとして同じプロセスへ。まだ渡していない flywheel の文もここで 1 回渡る。
			if got := e.send(t, 0, "続き"); got != conv {
				t.Fatal("the next utterance did not go to the same process")
			}
			if conv.in.Resume || e.inv.starts() != 1 {
				t.Errorf("starts = %d, resume = %v", e.inv.starts(), conv.in.Resume)
			}
		})
	}
}

// 失敗の後の最初の発言に、flywheel の文が付く（送らなかった発言は区切りに数えない）。
func TestChatCompact_UnsentFlywheelTextGoesWithTheNextUtteranceAfterAFailure(t *testing.T) {
	e, conv := startedEnv(t)
	recordFlywheel(t, e.ws, "flywheel の文")
	e.compactOK(t, "")
	waitCompact(t, conv)
	sendChat(t, e.port, "待っていた発言")
	conv.end(core.ChatStateFailed, nil, "理由")
	waitReply(t, e.port)
	if code, body := sendChat(t, e.port, "続き"); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if u := conv.waitSend(t); u.Text != "続き" || !reflect.DeepEqual(u.FlywheelTexts, []string{"flywheel の文"}) {
		t.Fatalf("utterance = %+v", u)
	}
}

// 「止める」は圧縮でも返事と同じ: プロセスとその子を止め、結果の行は stopped（費用 0・本文なし）、待っていた発言は渡さず
// dropped。次の発言は --resume で続ける。
func TestChatCompact_StopStopsTheProcessAndTheNextUtteranceResumes(t *testing.T) {
	e, conv := startedEnv(t)
	id := e.compactOK(t, "")
	waitCompact(t, conv)
	sendChat(t, e.port, "待っていた発言")
	e.post(t, "/stop", 204)
	c := waitReply(t, e.port)
	var result view.ChatMessage
	for _, m := range c.Messages {
		if m.ID == id {
			result = m
		}
	}
	if result.State != "stopped" || result.CostUSD != 0 || result.Body != "" || !conv.isExited() || len(conv.sent) != 0 {
		t.Errorf("result = %+v, exited %v, sent %d", result, conv.isExited(), len(conv.sent))
	}
	if last := lastReply(c); last.Delivery != "dropped" || last.Body != "待っていた発言" {
		t.Errorf("last message = %+v, want the dropped utterance", last)
	}
	next := e.send(t, 1, "続き")
	if !next.in.Resume || next.in.SessionID != conv.in.SessionID {
		t.Errorf("next process input = %+v, want a resume of the same conversation", next.in)
	}
}

// 圧縮の最中にプロセスが終わったときは失敗にして、終わり方の文を残す。止めた分の終わりの値が先に届いても、サーバが止めた
// ものは stopped で、費用は 0。続けられなかった会話（session_lost）は閉じる。
func TestChatCompact_ExitSessionLostAndStoppedCost(t *testing.T) {
	t.Run("exit with a summary", func(t *testing.T) {
		e, conv := startedEnv(t)
		id := e.compactOK(t, "")
		waitCompact(t, conv)
		conv.started() // 出力を読んだ後に終わった（読まれる前に終わったのではない）
		conv.exit("exit status 1")
		c := waitReply(t, e.port)
		if r := messageByID(c, id); r.State != "failed" || r.Body != "exit status 1" {
			t.Errorf("result = %+v", r)
		}
		next := e.send(t, 1, "続き")
		if !next.in.Resume {
			t.Error("the next utterance did not resume")
		}
	})
	t.Run("exit without a summary", func(t *testing.T) {
		e, conv := startedEnv(t)
		id := e.compactOK(t, "")
		waitCompact(t, conv)
		conv.started()
		conv.exit("")
		if r := messageByID(waitReply(t, e.port), id); r.State != "failed" || r.Body != chatCompactExitedReason {
			t.Errorf("result = %+v", r)
		}
	})
	t.Run("session lost closes the conversation", func(t *testing.T) {
		e, conv := startedEnv(t)
		e.compactOK(t, "")
		waitCompact(t, conv)
		conv.end(core.ChatStateSessionLost, usdTotal(0.3), "")
		c := getChat(t, e.port)
		if c.SessionID != nil || len(c.Messages) != 0 {
			t.Errorf("the conversation is still open: %+v", c)
		}
		st := openChatStore(t, e.ws)
		if n, err := st.ListChatSessions(context.Background(), nil); err != nil || len(n) != 1 || n[0].ClosedAt == nil {
			t.Errorf("sessions = %+v (%v), want one closed", n, err)
		}
	})
}

func messageByID(c view.ChatResponse, id int64) view.ChatMessage {
	for _, m := range c.Messages {
		if m.ID == id {
			return m
		}
	}
	return view.ChatMessage{}
}

// 30 分の放置でプロセスが止まった会話は、--resume で起動してから圧縮する。圧縮の後の発言は同じ会話の同じプロセスで続く。
func TestChatCompact_RestingConversationIsResumedAndTheNextUtteranceContinues(t *testing.T) {
	e, conv := startedEnv(t)
	e.clock.advance(testIdle)
	if !conv.isExited() {
		t.Fatal("the idle process was not stopped")
	}
	id := e.compactOK(t, "残して")
	next := e.inv.conv(t, 1)
	if keep := waitCompact(t, next); keep != "残して" || !next.in.Resume || next.in.SessionID != conv.in.SessionID || e.inv.starts() != 2 {
		t.Fatalf("keep %q, input %+v, starts %d", keep, next.in, e.inv.starts())
	}
	if len(next.sent) != 0 {
		t.Error("an utterance was sent with the compaction")
	}
	next.end(core.ChatStateDone, usdTotal(0.01), "")
	c := waitReply(t, e.port)
	// 続きの起動では累計が 0 から数え直されるので、累計が前より小さければ、返った値そのものが費用になる。
	if r := messageByID(c, id); r.State != "done" || r.CostUSD != 0.01 {
		t.Errorf("result = %+v", r)
	}
	if got := e.send(t, 1, "続き"); got != next || e.inv.starts() != 2 {
		t.Fatalf("the next utterance started %d processes", e.inv.starts())
	}
}

// 前の返事を終えたプロセスが圧縮の文を読む前に終わったときは、起動し直して 1 回だけ、圧縮として送り直す（普通の発言には
// ならない）。送り直した先がまた終わったら失敗にする。
func TestChatCompact_DyingProcessGetsTheCompactionAgainOnlyOnce(t *testing.T) {
	e, conv := startedEnv(t)
	id := e.compactOK(t, "残して")
	waitCompact(t, conv)
	conv.exit("")
	deadline := time.Now().Add(10 * time.Second)
	for e.inv.starts() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("no second process: %+v", getChat(t, e.port))
		}
		time.Sleep(10 * time.Millisecond)
	}
	next := e.inv.conv(t, 1)
	if keep := waitCompact(t, next); keep != "残して" || !next.in.Resume || len(next.sent) != 0 {
		t.Fatalf("redelivered keep %q, resume %v, utterances %d", keep, next.in.Resume, len(next.sent))
	}
	if c := getChat(t, e.port); lastReply(c).State != "replying" || len(c.Messages) != 4 {
		t.Fatalf("the redelivery changed the rows: %+v", c.Messages)
	}
	next.exit("exit status 1")
	c := waitReply(t, e.port)
	if r := messageByID(c, id); r.State != "failed" || e.inv.starts() != 2 {
		t.Errorf("result = %+v, starts = %d", r, e.inv.starts())
	}
}

// 頼めなかった（実行エンジンが受けない）プロセスは止め、結果の行は失敗で終わる。
func TestChatCompact_AnEngineThatRefusesTheRequestEndsTheCompactionAsFailed(t *testing.T) {
	e, conv := startedEnv(t)
	conv.compactErr = errors.New("書き込めない")
	e.inv.compactErr = conv.compactErr // 送り直した先でも頼めない
	id := e.compactOK(t, "")
	c := waitReply(t, e.port)
	if r := messageByID(c, id); r.State != "failed" || !conv.isExited() {
		t.Errorf("result = %+v, exited %v", r, conv.isExited())
	}
}

// 口の判定の順と、誤りでは会話の行も会話の数も変わらず、実行エンジンへ何も渡らない。
func TestChatCompact_RefusalsChangeNothingAndFollowTheOrder(t *testing.T) {
	declare := func(t *testing.T, e *chatEnvT, engine string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "agent.json"), []byte(`{"primary_engine":"`+engine+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// codexConversation は、Codex の開いている会話（始まりの行が出て、返事は終わっている）をストアに作る。
	codexConversation := func(t *testing.T, e *chatEnvT, replying bool) {
		t.Helper()
		st := openChatStore(t, e.ws)
		ctx := context.Background()
		turn, err := st.PostChatMessageWithEngine(ctx, "x", nil, nil, "codex")
		if err != nil {
			t.Fatal(err)
		}
		if err := st.MarkChatEngineStarted(ctx, turn.SessionID); err != nil {
			t.Fatal(err)
		}
		if !replying {
			if err := st.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, core.ChatStateDone, usdTotal(0.1), nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	cases := []struct {
		name     string
		setup    func(t *testing.T, e *chatEnvT)
		wantCode int
		wantErr  string
	}{
		{"open Codex conversation", func(t *testing.T, e *chatEnvT) { codexConversation(t, e, false) }, 409, CodeChatCompactUnsupported},
		{"open Codex conversation that is replying is refused as unsupported first", func(t *testing.T, e *chatEnvT) { codexConversation(t, e, true) }, 409, CodeChatCompactUnsupported},
		{"no conversation and a Codex declaration", func(t *testing.T, e *chatEnvT) { declare(t, e, "codex") }, 409, CodeChatCompactUnsupported},
		{"a Codex declaration and an open Codex conversation", func(t *testing.T, e *chatEnvT) {
			declare(t, e, "codex")
			codexConversation(t, e, false)
		}, 409, CodeChatCompactUnsupported},
		{"no conversation", func(*testing.T, *chatEnvT) {}, 409, CodeChatNothingToCompact},
		{"a conversation whose first line has not appeared", func(t *testing.T, e *chatEnvT) { recordFlywheel(t, e.ws, "flywheel の文") }, 409, CodeChatNothingToCompact},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newChatEnv(t)
			tc.setup(t, e)
			startsBefore := e.inv.starts()
			messages, sessions := chatCount(t, e.ws, "messages"), chatCount(t, e.ws, "sessions")
			code, body := e.compact(t, `{"instructions":"残して"}`)
			if code != tc.wantCode || !strings.Contains(body, `"code":"`+tc.wantErr+`"`) {
				t.Fatalf("compact = %d %s, want %d %s", code, body, tc.wantCode, tc.wantErr)
			}
			if got := chatCount(t, e.ws, "messages"); got != messages {
				t.Errorf("messages %d -> %d", messages, got)
			}
			if got := chatCount(t, e.ws, "sessions"); got != sessions {
				t.Errorf("sessions %d -> %d", sessions, got)
			}
			if e.inv.starts() != startsBefore {
				t.Errorf("the engine was started")
			}
		})
	}

	t.Run("the engine is missing", func(t *testing.T) {
		e, conv := startedEnv(t)
		e.inv.availErr = errors.New("claude が見つからない")
		messages := chatCount(t, e.ws, "messages")
		code, body := e.compact(t, `{}`)
		if code != 503 || !strings.Contains(body, `"code":"`+CodeEngineUnavailable+`"`) {
			t.Fatalf("compact = %d %s", code, body)
		}
		if got := chatCount(t, e.ws, "messages"); got != messages {
			t.Errorf("messages %d -> %d (a compaction row was left)", messages, got)
		}
		noCompact(t, conv)
	})
	t.Run("a Codex declaration with an open Claude Code conversation can compact", func(t *testing.T) {
		e, conv := startedEnv(t)
		declare(t, e, "codex")
		e.compactOK(t, "")
		waitCompact(t, conv)
	})
	t.Run("reply or addition in progress", func(t *testing.T) {
		e := newChatEnv(t)
		conv := e.send(t, 0, "x")
		conv.started()
		before := getChat(t, e.port)
		if code, body := e.compact(t, `{}`); code != 409 || !strings.Contains(body, `"code":"conflict"`) {
			t.Fatalf("while replying = %d %s", code, body)
		}
		if got := getChat(t, e.port); !reflect.DeepEqual(got.Messages, before.Messages) {
			t.Errorf("the refusal changed the rows")
		}
		noCompact(t, conv)
	})
	t.Run("the body and the guards", func(t *testing.T) {
		e, conv := startedEnv(t)
		messages := chatCount(t, e.ws, "messages")
		for _, body := range []string{`{"text":"x"}`, `{"instructions":1}`, `[]`, ``, `{} {}`} {
			if code, _ := e.compact(t, body); code != 400 {
				t.Errorf("body %q = %d, want 400", body, code)
			}
		}
		// CSRF の値が無い要求・Origin だけが誤りの要求・Host だけが誤りの要求は、どれも断られ、会話の行も会話の数も変えず、
		// 実行エンジンへ何も渡さない。Origin と Host の要求には、正しい CSRF の値と Cookie を付ける（CSRF の検査で
		// 断られたのでは、Origin・Host の検査の有無を見分けられない）。
		allSessions := func() int {
			n, err := openChatStore(t, e.ws).ListChatSessions(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			return len(n)
		}
		sessions := allSessions()
		token, _ := fetchToken(t, e.port)
		withToken := func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "flywheel_csrf_" + strconv.Itoa(e.port), Value: token})
			r.Header.Set(CSRFHeader, token)
		}
		for _, tc := range []struct {
			name   string
			mutate func(*http.Request)
		}{
			{"no CSRF token", func(*http.Request) {}},
			{"foreign origin with a valid CSRF token", func(r *http.Request) {
				withToken(r)
				r.Header.Set("Origin", "http://evil.example")
			}},
			{"foreign host with a valid CSRF token", func(r *http.Request) {
				withToken(r)
				r.Host = "evil.example:" + strconv.Itoa(e.port)
			}},
		} {
			req, _ := http.NewRequest("POST", "http://127.0.0.1:"+itoa(e.port)+chatBase+compactPath, strings.NewReader(`{}`))
			tc.mutate(req)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != 403 {
				t.Errorf("%s = %d, want 403", tc.name, resp.StatusCode)
			}
		}
		if got := chatCount(t, e.ws, "messages"); got != messages {
			t.Errorf("messages %d -> %d", messages, got)
		}
		if got := allSessions(); got != sessions {
			t.Errorf("sessions %d -> %d", sessions, got)
		}
		noCompact(t, conv)
	})
}

// POST …/chat/messages に /compact で始まる文が届いても、圧縮にしない（見出しを付けた普通の発言として渡す）。
func TestChatCompact_TheMessagesRouteNeverCompacts(t *testing.T) {
	e, conv := startedEnv(t)
	for _, text := range []string{"/compact 残して", "/compactはできる？"} {
		if got := e.send(t, 0, text); got != conv {
			t.Fatal("the utterance went to another process")
		}
		conv.reply(core.ChatStateDone, usdTotal(0.5))
		waitReply(t, e.port)
	}
	c := getChat(t, e.port)
	for _, m := range c.Messages {
		if m.Kind != "" {
			t.Errorf("message %+v has a kind", m)
		}
	}
	if len(conv.compacts) != 0 {
		t.Error("the engine was asked to compact")
	}
}

// 圧縮の間に届いた許可の確認と問いは、返事の合間と同じ文で自動で断り、denied として結果の行に付ける（答え待ちを残さない）。
// 圧縮の行より前の行は変わらない。欄の印を持つ記録（承認・回答・課題の作成）は圧縮の間は断られ、圧縮の後の返事の中では通る。
func TestChatCompact_PromptsAreDeniedAndTheMarkIsRefusedDuringACompaction(t *testing.T) {
	e, conv := startedEnv(t)
	before := getChat(t, e.port)
	id := e.compactOK(t, "")
	waitCompact(t, conv)
	conv.prompt(permissionPrompt("p1"))
	conv.prompt(core.ChatPromptRequest{RequestID: "q1", Kind: core.ChatPromptQuestion, Tool: "AskUserQuestion", Questions: []core.ChatQuestion{{Question: "どれ？", Options: []core.ChatQuestionOption{{Label: "A"}}}}})
	for _, want := range []string{"p1", "q1"} {
		select {
		case a := <-conv.answers:
			if a.requestID != want || a.answer.Decision != core.ChatDecisionDeny || a.answer.Message != chatBetweenRepliesDenyMessage {
				t.Errorf("answer = %+v, want a denial of %s with the between-replies message", a, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no denial of %s", want)
		}
	}
	during := getChat(t, e.port)
	result := messageByID(during, id)
	if len(result.Prompts) != 2 || result.Prompts[0].State != "denied" || result.Prompts[1].State != "denied" {
		t.Fatalf("prompts on the result row = %+v, want two denied", result.Prompts)
	}
	if !reflect.DeepEqual(during.Messages[:len(before.Messages)], before.Messages) {
		t.Error("rows before the compaction changed")
	}

	st := openChatStore(t, e.ws)
	ctx := context.Background()
	session := *during.SessionID
	if err := st.CheckChatMark(ctx, session); !errors.Is(err, core.ErrChatMarkInvalid) {
		t.Fatalf("mark during the compaction: %v, want ErrChatMarkInvalid", err)
	}
	if _, err := st.CreateChallenge(ctx, core.ChannelCLI, core.CreateInput{Title: "x", Chat: &core.ChatSessionMark{Session: session}}); !errors.Is(err, core.ErrChatMarkInvalid) {
		t.Fatalf("create during the compaction: %v, want ErrChatMarkInvalid", err)
	}
	if list, err := st.ListChallenges(ctx, core.ListOptions{}); err != nil || len(list) != 0 {
		t.Errorf("challenges = %d (%v), want none", len(list), err)
	}

	conv.end(core.ChatStateDone, usdTotal(0.3), "")
	conv = e.send(t, 0, "次の発言")
	if err := st.CheckChatMark(ctx, session); err != nil {
		t.Errorf("mark in the reply after the compaction: %v", err)
	}
	if _, err := st.CreateChallenge(ctx, core.ChannelCLI, core.CreateInput{Title: "圧縮の後", Chat: &core.ChatSessionMark{Session: session}}); err != nil {
		t.Errorf("create in the reply after the compaction: %v", err)
	}
	_ = conv
}

// サーバの停止と、強制終了の後の起動は、進行中の圧縮を stopped（費用 0・本文なし）にし、圧縮を自動でやり直さない。
func TestChatCompact_ShutdownAndRestartStopTheCompactionWithoutRedoingIt(t *testing.T) {
	t.Run("shutdown", func(t *testing.T) {
		e, conv := startedEnv(t)
		id := e.compactOK(t, "")
		waitCompact(t, conv)
		sendChat(t, e.port, "待っていた発言")
		e.s.chat.stopAll()
		st := openChatStore(t, e.ws)
		chat, err := st.ReadChat(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range chat.Messages {
			if m.ID == id && (m.State != core.ChatStateStopped || m.CostUSD != 0 || m.Body != "") {
				t.Errorf("result row = %+v", m)
			}
		}
		if chat.Replying || len(chat.Additions) != 0 || chat.Messages[len(chat.Messages)-1].Delivery != core.ChatDeliveryDropped {
			t.Errorf("replying %v, additions %v, last %+v", chat.Replying, chat.Additions, chat.Messages[len(chat.Messages)-1])
		}
	})
	t.Run("restart after the server was killed", func(t *testing.T) {
		ws := initWorkspace(t)
		ctx := context.Background()
		st, err := core.OpenWorkspace(ws)
		if err != nil {
			t.Fatal(err)
		}
		turn, err := st.PostChatMessageWithEngine(ctx, "x", nil, nil, "claude")
		if err != nil {
			t.Fatal(err)
		}
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		must(st.MarkChatEngineStarted(ctx, turn.SessionID))
		must(st.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, core.ChatStateDone, usdTotal(0.1), nil))
		compact, err := st.StartChatCompact(ctx, "")
		must(err)
		must(st.Close())

		inv := newFakeChat()
		_, port := startChatServer(t, inv, eventsConfig{}, core.FleetWorkspace{Name: "w", Path: ws})
		c := getChat(t, port)
		if r := messageByID(c, compact.ResultMessageID); r.State != "stopped" || r.CostUSD != 0 || c.State != view.ChatStateIdle {
			t.Errorf("result row after the restart = %+v, state %q", r, c.State)
		}
		time.Sleep(50 * time.Millisecond)
		if inv.starts() != 0 {
			t.Errorf("the engine was started %d times after the restart", inv.starts())
		}
	})
}

// 前のタスクの実物の写し（internal/invoker/testdata）の完了と失敗を、写しを出すテスト用の実行エンジンからサーバまで通す。
func TestChatCompact_TranscriptCopiesGoThroughTheEngineToTheServer(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		state      string
		body       string
		cost       float64
	}{
		{"success", "chat_compact_success.jsonl", "done", "", 0.007212},
		{"failure", "chat_compact_failed.jsonl", "failed", "Not enough messages to compact.", 0.004871},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newChatEnv(t)
			e.inv.onCompact = replayCompactCopy(t, tc.file)
			conv := e.send(t, 0, "最初の発言")
			conv.started()
			conv.reply(core.ChatStateDone, usdTotal(1.0))
			waitReply(t, e.port)
			id := e.compactOK(t, "残して")
			c := waitReply(t, e.port)
			r := messageByID(c, id)
			if r.State != tc.state || r.Body != tc.body || r.CostUSD != tc.cost {
				t.Fatalf("result = %+v, want state %s body %q cost %v", r, tc.state, tc.body, tc.cost)
			}
			// 失敗しても成功しても、次の発言は同じ会話の続きとして同じプロセスへ渡る。
			if got := e.send(t, 0, "続き"); got != conv || e.inv.starts() != 1 {
				t.Errorf("starts = %d", e.inv.starts())
			}
		})
	}
}

// replayCompactCopy は、写し（internal/invoker/testdata の file）から、invoker が圧縮の終わりとして渡す値（終わり方・
// 失敗の理由・費用の累計）を読み、圧縮を頼まれた会話の終わりとして出す。
func replayCompactCopy(t *testing.T, file string) func(*fakeConv, string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "invoker", "testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	end := core.ChatReplyEnd{State: core.ChatStateDone}
	sawResult := false
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		if m["compact_result"] == "failed" {
			end.State = core.ChatStateFailed
			end.ErrorSummary, _ = m["compact_error"].(string)
		}
		if m["type"] == "result" {
			sawResult = true
			if v, ok := m["total_cost_usd"].(float64); ok {
				end.CostTotalUSD = &v
			}
		}
	}
	if !sawResult || end.CostTotalUSD == nil {
		t.Fatalf("%s has no result line with a cost", file)
	}
	return func(c *fakeConv, _ string) {
		c.emit(func(ev core.ChatConversationEvents) {
			ev.OutputAfterSend()
			ev.ReplyEnded(end)
		})
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// 実行エンジンは、圧縮の文が読まれる前にプロセスが終わると、Exited より先に理由つきの失敗の終わりを渡す。その順でも、
// 起動し直して 1 回だけ圧縮として送り直し、待っていた発言は dropped にならない。
func TestChatCompact_DyingProcessWithTheEngineOrderIsSentAgain(t *testing.T) {
	e, conv := startedEnv(t)
	id := e.compactOK(t, "残して")
	waitCompact(t, conv)
	sendChat(t, e.port, "待っていた発言")
	conv.endWithoutOutput(core.ChatStateFailed, "実行エンジンが途中で終わりました")
	conv.exit("")
	deadline := time.Now().Add(10 * time.Second)
	for e.inv.starts() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("no second process: %+v", getChat(t, e.port))
		}
		time.Sleep(10 * time.Millisecond)
	}
	next := e.inv.conv(t, 1)
	if keep := waitCompact(t, next); keep != "残して" || !next.in.Resume {
		t.Fatalf("redelivered keep %q resume %v", keep, next.in.Resume)
	}
	if c := getChat(t, e.port); messageByID(c, id).State != "replying" || len(c.Additions) != 1 {
		t.Fatalf("after the redelivery: %+v", c)
	}
	next.end(core.ChatStateDone, usdTotal(0.01), "")
	if u := next.waitSend(t); u.Text != "待っていた発言" {
		t.Errorf("sent %+v", u)
	}
}

// サーバが止めた圧縮は、実行エンジンが理由つきの失敗を渡しても stopped で、本文は空・費用は 0。
func TestChatCompact_StoppedCompactionKeepsNoReasonText(t *testing.T) {
	e, conv := startedEnv(t)
	id := e.compactOK(t, "")
	waitCompact(t, conv)
	conv.onStop = func() { conv.end(core.ChatStateFailed, usdTotal(0.9), "signal: killed") }
	e.post(t, "/stop", 204)
	if r := messageByID(waitReply(t, e.port), id); r.State != "stopped" || r.Body != "" || r.CostUSD != 0 {
		t.Errorf("result = %+v, want stopped with no body and no cost", r)
	}
}

// 送り直しの起動に失敗したときは、その理由を結果の行に残す。
func TestChatCompact_RedeliveryStartFailureKeepsTheReason(t *testing.T) {
	e, conv := startedEnv(t)
	id := e.compactOK(t, "")
	waitCompact(t, conv)
	e.inv.mu.Lock()
	e.inv.startErr = errors.New("起動できない理由")
	e.inv.mu.Unlock()
	conv.exit("")
	if r := messageByID(waitReply(t, e.port), id); r.State != "failed" || !strings.Contains(r.Body, "起動できない理由") {
		t.Errorf("result = %+v, want failed with the start error", r)
	}
}

// Codex の判定は、本文の誤りより先。
func TestChatCompact_CodexIsRefusedBeforeTheBodyIsChecked(t *testing.T) {
	e := newChatEnv(t)
	if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "agent.json"), []byte(`{"primary_engine":"codex"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, body := e.compact(t, `{"text":"x"}`)
	if code != 409 || !strings.Contains(body, CodeChatCompactUnsupported) {
		t.Errorf("compact = %d %s, want 409 %s", code, body, CodeChatCompactUnsupported)
	}
}

// 圧縮の最中に続けられなくなった（session_lost）会話は閉じる。その会話を「続ける」で開くと、GET …/chat には、圧縮のオーナーの
// 行（kind が compact）と、state が session_lost の結果の行が返り、圧縮より前の messages[] は変わらない。サーバを作り直した後
// （同じストア）も同じ。
func TestChatCompact_SessionLostRowsAreShownAfterResumingTheClosedSession(t *testing.T) {
	e, conv := startedEnv(t)
	engineSession := conv.in.SessionID
	before := getChat(t, e.port).Messages
	id := e.compactOK(t, "残して")
	waitCompact(t, conv)
	conv.end(core.ChatStateSessionLost, usdTotal(0.3), "")
	if c := getChat(t, e.port); c.SessionID != nil || len(c.Messages) != 0 {
		t.Fatalf("the conversation is still open: %+v", c)
	}

	e.inv.setTranscript(engineSession)
	e.post(t, "/sessions/"+engineSession+"/resume", http.StatusNoContent)
	check := func(t *testing.T, c view.ChatResponse) {
		t.Helper()
		if c.SessionID == nil || *c.SessionID != engineSession {
			t.Fatalf("open session = %+v", c.SessionID)
		}
		if len(c.Messages) != len(before)+2 {
			t.Fatalf("messages = %d, want %d: %+v", len(c.Messages), len(before)+2, c.Messages)
		}
		if !reflect.DeepEqual(c.Messages[:len(before)], before) {
			t.Errorf("messages before the compaction changed:\n%+v\n%+v", before, c.Messages[:len(before)])
		}
		owner, result := lastTwo(c)
		if owner.Kind != "compact" || owner.Role != "owner" || owner.Body != "/compact 残して" {
			t.Errorf("owner row = %+v", owner)
		}
		if result.Kind != "compact" || result.State != "session_lost" || result.ID != id {
			t.Errorf("result row = %+v", result)
		}
	}
	check(t, getChat(t, e.port))

	_, port := startChatServer(t, newFakeChat(), eventsConfig{}, core.FleetWorkspace{Name: "w", Path: e.ws})
	check(t, getChat(t, port))
}
