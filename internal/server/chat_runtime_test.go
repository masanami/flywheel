package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

func (f *fakeChat) ChatRuntimeInfo(ctx context.Context, _ string) (core.ChatRuntimeInfo, error) {
	return f.ChatRuntimeInfoForEngine(ctx, "", "claude")
}

func (f *fakeChat) ChatRuntimeInfoForEngine(_ context.Context, _, engine string) (core.ChatRuntimeInfo, error) {
	f.mu.Lock()
	f.runtimeEngines = append(f.runtimeEngines, engine)
	run := f.runtime
	f.mu.Unlock()
	if run != nil {
		return run()
	}
	return core.ChatRuntimeInfo{
		Models:     []core.ChatModel{{Value: "sonnet", Name: "Sonnet", Efforts: []string{"medium"}}},
		RateLimits: []core.ChatRateLimit{{Kind: "session", UsedPercent: 30, MeasuredAt: time.Now()}},
		MeasuredAt: time.Now(),
	}, nil
}

func (f *fakeChat) setRuntime(run func() (core.ChatRuntimeInfo, error)) {
	f.mu.Lock()
	f.runtime = run
	f.mu.Unlock()
}

func TestChatRuntimeInformationAndSettings(t *testing.T) {
	e := newChatEnv(t)
	code, body := apiGet(t, e.port, chatBase+"/runtime")
	var info view.ChatRuntimeInfo
	if code != 200 || json.Unmarshal([]byte(body), &info) != nil || len(info.Models) != 1 || len(info.RateLimits) != 1 {
		t.Fatalf("runtime: %d %s", code, body)
	}
	if c := getChat(t, e.port); c.SessionID != nil || e.inv.starts() != 0 {
		t.Fatal("information retrieval started a conversation")
	}
	code, body = apiPost(t, e.port, chatBase+"/messages", `{"text":"first","settings":{"model":"sonnet","effort":"medium"}}`)
	if code != 200 {
		t.Fatalf("send: %d %s", code, body)
	}
	conv := e.inv.conv(t, 0)
	want := core.ChatSettings{Model: "sonnet", Effort: "medium"}
	if conv.in.Settings != want || conv.waitSend(t).Settings != want {
		t.Fatal("settings did not reach engine")
	}
	conv.started()
	conv.emit(func(ev core.ChatConversationEvents) {
		ev.ReplyEnded(core.ChatReplyEnd{State: core.ChatStateDone, Usage: &core.ChatUsage{
			Model: "sonnet-real", Effort: "medium", InputTokens: 100, ContextWindow: 1000, MeasuredAt: time.Now(),
		}})
	})
	c := waitReply(t, e.port)
	if c.Settings == nil || c.Settings.Model != "sonnet" || c.Usage == nil || c.Usage.ContextWindow == nil || *c.Usage.ContextWindow != 1000 || c.Usage.Effort == nil || *c.Usage.Effort != "medium" {
		t.Fatalf("chat values: %+v", c)
	}
	code, body = apiPost(t, e.port, chatBase+"/messages", `{"text":"second","settings":{"model":"opus","effort":"high"}}`)
	if code != 200 {
		t.Fatalf("send: %d %s", code, body)
	}
	if u := conv.waitSend(t); u.Settings.Model != "opus" || u.Settings.Effort != "high" || e.inv.starts() != 1 {
		t.Fatalf("settings not changed in same conversation: %+v", u)
	}
	c2 := getChat(t, e.port)
	if *c2.SessionID != *c.SessionID || !reflect.DeepEqual(c2.Usage, c.Usage) {
		t.Fatalf("wrong conversation, or the values changed while the next reply was in progress: %+v", c2)
	}
	conv.reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	code, body = apiPost(t, e.port, chatBase+"/messages", `{"text":"reset model","settings":{"model":"","effort":"high"}}`)
	if code != 200 {
		t.Fatalf("reset: %d %s", code, body)
	}
	resumed := e.inv.conv(t, 1)
	if !resumed.in.Resume || resumed.in.SessionID != conv.in.SessionID ||
		resumed.in.Settings.Model != "" || resumed.in.Settings.Effort != "high" || !conv.isExited() {
		t.Fatalf("reset did not resume the same session with default model: %+v", resumed.in)
	}
	if u := resumed.waitSend(t); u.Settings != resumed.in.Settings {
		t.Fatalf("reset utterance settings: %+v", u)
	}
}

func runtimeGet(t *testing.T, port int) (int, view.ChatRuntimeInfo) {
	t.Helper()
	code, body := apiGet(t, port, chatBase+"/runtime")
	var info view.ChatRuntimeInfo
	if code == 200 {
		if err := json.Unmarshal([]byte(body), &info); err != nil {
			t.Fatalf("runtime body %s: %v", body, err)
		}
	}
	return code, info
}

func limitsByKind(limits []view.ChatRateLimit) map[string]view.ChatRateLimit {
	out := map[string]view.ChatRateLimit{}
	for _, l := range limits {
		out[l.Kind] = l
	}
	return out
}

func claudeLimits(limits ...core.ChatRateLimit) func() (core.ChatRuntimeInfo, error) {
	return func() (core.ChatRuntimeInfo, error) {
		return core.ChatRuntimeInfo{Models: []core.ChatModel{}, RateLimits: limits, MeasuredAt: time.Now()}, nil
	}
}

// AC-085226da・AC-54ebd891: 取り直しで片方だけ返った・何も返らなかった・誤りだったときも、返らなかった枠は前の値と時刻のまま
// 返り、取り直しを呼ばなくても GET …/chat の rate_limits[] に出る（会話が無くても）。誤りは 503 で、残してある値を変えない。
func TestChatRuntime_LimitsAreKeptAndMergedAcrossRefreshes(t *testing.T) {
	e := newChatEnv(t)
	t1 := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	t2 := time.Now().UTC().Truncate(time.Millisecond)
	reset := t2.Add(2 * time.Hour)
	e.inv.setRuntime(claudeLimits(
		core.ChatRateLimit{Kind: "session", UsedPercent: 30, ResetsAt: reset, MeasuredAt: t1},
		core.ChatRateLimit{Kind: "weekly_all", UsedPercent: 62, ResetsAt: reset, MeasuredAt: t1},
	))
	if code, info := runtimeGet(t, e.port); code != 200 || len(info.RateLimits) != 2 {
		t.Fatalf("both: %d %+v", code, info)
	}
	// 片方だけ返る: 週の枠は前の値と時刻のまま。
	e.inv.setRuntime(claudeLimits(core.ChatRateLimit{Kind: "session", UsedPercent: 41, MeasuredAt: t2}))
	code, info := runtimeGet(t, e.port)
	got := limitsByKind(info.RateLimits)
	if code != 200 || len(got) != 2 || got["session"].UsedPercent != 41 || got["session"].MeasuredAt != view.FormatTimestamp(t2) ||
		got["weekly_all"].UsedPercent != 62 || got["weekly_all"].MeasuredAt != view.FormatTimestamp(t1) {
		t.Fatalf("one returned: %d %+v", code, info.RateLimits)
	}
	// 何も返らない。
	e.inv.setRuntime(claudeLimits())
	if code, info := runtimeGet(t, e.port); code != 200 || !reflect.DeepEqual(limitsByKind(info.RateLimits), got) {
		t.Fatalf("none returned: %d %+v", code, info.RateLimits)
	}
	// 誤り: 503 で、残してある値は変わらない。
	e.inv.setRuntime(func() (core.ChatRuntimeInfo, error) { return core.ChatRuntimeInfo{}, os.ErrDeadlineExceeded })
	if code, _ := runtimeGet(t, e.port); code != 503 {
		t.Fatalf("error refresh = %d, want 503", code)
	}
	// 開いている会話は無いまま、取り直しを呼ばずに残してある値が返る。
	c := getChat(t, e.port)
	if c.SessionID != nil || !reflect.DeepEqual(limitsByKind(c.RateLimits), got) || len(c.RateLimits) != 2 || c.RateLimits[0].Kind != "session" {
		t.Fatalf("GET chat without a conversation: %+v", c)
	}
	// 要素の形は GET …/chat/runtime と同じ。
	if !reflect.DeepEqual(c.RateLimits, info.RateLimits) {
		t.Errorf("GET chat limits %+v differ from the runtime's %+v", c.RateLimits, info.RateLimits)
	}
}

// AC-54ebd891: サーバを作り直した後（同じワークスペース）も、会話の値と枠の値が、取り直しを待たずに出る。
func TestChatValues_SurviveARestartOfTheServer(t *testing.T) {
	e := newChatEnv(t)
	t1 := time.Now().Add(-time.Minute).UTC().Truncate(time.Millisecond)
	e.inv.setRuntime(claudeLimits(
		core.ChatRateLimit{Kind: "session", UsedPercent: 30, ResetsAt: t1.Add(time.Hour), MeasuredAt: t1},
		core.ChatRateLimit{Kind: "weekly_all", UsedPercent: 62, MeasuredAt: t1},
	))
	if code, _ := runtimeGet(t, e.port); code != 200 {
		t.Fatal(code)
	}
	conv := e.send(t, 0, "q")
	conv.started()
	conv.emit(func(ev core.ChatConversationEvents) {
		ev.ReplyEnded(core.ChatReplyEnd{State: core.ChatStateDone, Usage: &core.ChatUsage{Model: "m", Effort: "high", InputTokens: 10, ContextWindow: 100, MeasuredAt: t1}})
	})
	before := waitReply(t, e.port)
	if before.Usage == nil || before.Usage.Model == nil || len(before.RateLimits) != 2 {
		t.Fatalf("before the restart: %+v", before)
	}

	again := newFakeChat()
	again.setRuntime(func() (core.ChatRuntimeInfo, error) { return core.ChatRuntimeInfo{}, os.ErrDeadlineExceeded })
	_, port := startChatServer(t, again, eventsConfig{}, core.FleetWorkspace{Name: "w", Path: e.ws})
	after := getChat(t, port)
	if !reflect.DeepEqual(after.Usage, before.Usage) || !reflect.DeepEqual(after.RateLimits, before.RateLimits) {
		t.Errorf("after the restart: usage %+v limits %+v; before: usage %+v limits %+v", after.Usage, after.RateLimits, before.Usage, before.RateLimits)
	}
	if len(again.runtimeEngines) != 0 {
		t.Error("the restart refreshed the limits")
	}
}

// AC-5c14506a・AC-94c945c4: 2 通目の返事の途中と「止める」の後も 1 通目の値が出続け、新しい会話は空から始まる。
func TestChatValues_StayThroughTheNextReplyAndAStop(t *testing.T) {
	e := newChatEnv(t)
	at := time.Now().UTC().Truncate(time.Millisecond)
	conv := e.send(t, 0, "q")
	conv.started()
	conv.emit(func(ev core.ChatConversationEvents) {
		ev.ReplyEnded(core.ChatReplyEnd{State: core.ChatStateDone, Usage: &core.ChatUsage{Model: "m", Effort: "high", InputTokens: 10, ContextWindow: 100, MeasuredAt: at}})
	})
	first := waitReply(t, e.port)
	if first.Usage == nil {
		t.Fatal("no usage after the first reply")
	}
	if code, body := sendChat(t, e.port, "second"); code != 200 {
		t.Fatalf("send: %d %s", code, body)
	}
	conv.waitSend(t)
	if mid := getChat(t, e.port); mid.State != view.ChatStateReplying || !reflect.DeepEqual(mid.Usage, first.Usage) {
		t.Fatalf("in the middle of the next reply: %+v", mid)
	}
	e.post(t, "/stop", 204)
	stopped := waitReply(t, e.port)
	if !reflect.DeepEqual(stopped.Usage, first.Usage) {
		t.Fatalf("after stop: %+v, want %+v", stopped.Usage, first.Usage)
	}
	e.post(t, "/new", 204)
	e.send(t, 1, "fresh")
	if fresh := getChat(t, e.port); fresh.Usage != nil || *fresh.SessionID == *first.SessionID {
		t.Fatalf("new conversation: %+v", fresh)
	}
}

// AC-2374e71c: 枠は実行エンジンごとに残し、欄が使う実行エンジン（宣言の primary_engine）の値だけを GET …/chat で返す。
func TestChatRuntime_LimitsAreSeparatedByEngine(t *testing.T) {
	e := newChatEnv(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	e.inv.setRuntime(claudeLimits(core.ChatRateLimit{Kind: "session", UsedPercent: 30, MeasuredAt: now}))
	if code, _ := runtimeGet(t, e.port); code != 200 {
		t.Fatal(code)
	}
	if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "agent.json"), []byte(`{"primary_engine":"codex"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := getChat(t, e.port); len(c.RateLimits) != 0 || c.SessionID != nil || c.Engine != "codex" {
		t.Fatalf("the Codex field shows the Claude limits, or no engine without a conversation: %+v", c)
	}
	e.inv.setRuntime(claudeLimits(
		core.ChatRateLimit{Kind: "weekly_all", UsedPercent: 5, MeasuredAt: now},
		core.ChatRateLimit{Kind: "primary", UsedPercent: 9, MeasuredAt: now},
	))
	code, info := runtimeGet(t, e.port)
	if code != 200 || len(info.RateLimits) != 2 || info.RateLimits[0].Kind != "weekly_all" || info.RateLimits[1].Kind != "primary" {
		t.Fatalf("codex runtime: %d %+v", code, info.RateLimits)
	}
	if got := e.inv.runtimeEngines; got[len(got)-1] != "codex" {
		t.Errorf("engines = %v", got)
	}
	// Codex の追加の枠（primary）は残さない。Claude Code の枠は混ざらない。
	c := getChat(t, e.port)
	if len(c.RateLimits) != 1 || c.RateLimits[0].Kind != "weekly_all" || c.RateLimits[0].UsedPercent != 5 {
		t.Fatalf("codex GET chat: %+v", c.RateLimits)
	}
	if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "agent.json"), []byte(`{"primary_engine":"claude"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := getChat(t, e.port); c.Engine != "claude" || len(c.RateLimits) != 1 || c.RateLimits[0].Kind != "session" || c.RateLimits[0].UsedPercent != 30 {
		t.Fatalf("claude GET chat: %+v", c.RateLimits)
	}
}

// 残す書き込みが断られても（ここでは割合が範囲外）、取れた値は 200 で返し、残してある値は変えない。
func TestChatRuntime_ARecordFailureStillReturnsTheFetchedValues(t *testing.T) {
	e := newChatEnv(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	e.inv.setRuntime(claudeLimits(core.ChatRateLimit{Kind: "weekly_all", UsedPercent: 62, MeasuredAt: now}))
	if code, _ := runtimeGet(t, e.port); code != 200 {
		t.Fatal(code)
	}
	e.inv.setRuntime(claudeLimits(core.ChatRateLimit{Kind: "session", UsedPercent: 130, MeasuredAt: now}))
	code, info := runtimeGet(t, e.port)
	got := limitsByKind(info.RateLimits)
	if code != 200 || got["session"].UsedPercent != 130 || got["weekly_all"].UsedPercent != 62 {
		t.Fatalf("%d %+v", code, info.RateLimits)
	}
	if c := getChat(t, e.port); len(c.RateLimits) != 1 || c.RateLimits[0].Kind != "weekly_all" {
		t.Fatalf("stored limits changed: %+v", c.RateLimits)
	}
}

// 宣言が壊れていて会話も無いときも、GET …/chat は 200 で rate_limits は空（会話を読めることは変えない）。
func TestChat_GetWithABrokenDeclarationStillReads(t *testing.T) {
	e := newChatEnv(t)
	if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "agent.json"), []byte(`{"primary_engine":"gemini"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, body := apiGet(t, e.port, chatBase)
	if code != 200 || !strings.Contains(body, `"rate_limits":[]`) {
		t.Fatalf("%d %s", code, body)
	}
}

// 取り直しの間（最大 30 秒）はストアを借りたままにしない。待ち合わせはチャネルで行う（時間に頼らない）。
func TestChatRuntime_TheStoreIsNotLentWhileTheEngineIsAsked(t *testing.T) {
	e := newChatEnv(t)
	entered, release := make(chan struct{}), make(chan struct{})
	e.inv.setRuntime(func() (core.ChatRuntimeInfo, error) {
		close(entered)
		<-release
		return core.ChatRuntimeInfo{Models: []core.ChatModel{}, MeasuredAt: time.Now()}, nil
	})
	done := make(chan int, 1)
	go func() {
		code, _ := runtimeGet(t, e.port)
		done <- code
	}()
	<-entered
	entry := e.s.chat.fleet.entries[0]
	lent := !entry.mu.TryLock()
	if !lent {
		entry.mu.Unlock()
	}
	close(release)
	if code := <-done; code != 200 {
		t.Fatalf("runtime = %d", code)
	}
	if lent {
		t.Error("the store stayed lent while the engine was being asked")
	}
}

// AC-2374e71c: 開いている会話の実行エンジンが宣言（primary_engine）と違うときは、会話の実行エンジンの枠だけを、
// GET …/chat と GET …/chat/runtime の両方で返し、取り直した枠も会話の実行エンジンの下に残す。
func TestChatRuntime_TheOpenConversationsEngineWinsOverTheDeclaration(t *testing.T) {
	e := newChatEnv(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	e.inv.setRuntime(claudeLimits(core.ChatRateLimit{Kind: "session", UsedPercent: 30, MeasuredAt: now}))
	if code, _ := runtimeGet(t, e.port); code != 200 {
		t.Fatal(code)
	}
	conv := e.send(t, 0, "q") // 宣言が無いので claude の会話
	conv.started()
	conv.reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "agent.json"), []byte(`{"primary_engine":"codex"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := getChat(t, e.port); c.Engine != "claude" || len(c.RateLimits) != 1 || c.RateLimits[0].Kind != "session" || c.RateLimits[0].UsedPercent != 30 {
		t.Fatalf("GET chat with a Claude conversation under a Codex declaration: %+v", c.RateLimits)
	}
	e.inv.setRuntime(claudeLimits(core.ChatRateLimit{Kind: "weekly_all", UsedPercent: 5, MeasuredAt: now}))
	code, info := runtimeGet(t, e.port)
	got := limitsByKind(info.RateLimits)
	if code != 200 || len(got) != 2 || got["session"].UsedPercent != 30 || got["weekly_all"].UsedPercent != 5 {
		t.Fatalf("runtime: %d %+v", code, info.RateLimits)
	}
	if engines := e.inv.runtimeEngines; engines[len(engines)-1] != "claude" {
		t.Errorf("the runtime was read for %v, want the conversation's engine claude", engines)
	}
	// 取り直した枠は会話の実行エンジン（claude）の下に残り、Codex の下には残らない。
	e.post(t, "/new", 204)
	if c := getChat(t, e.port); len(c.RateLimits) != 0 {
		t.Fatalf("the Codex field shows limits recorded for Claude: %+v", c.RateLimits)
	}
}
