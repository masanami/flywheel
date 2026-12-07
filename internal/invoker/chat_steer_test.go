package invoker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// このファイルは、返事が進行中の間の追加の指示（Steer。flywheel#1475）の試験。Claude Code の出力の形は実物
// （2.1.337 の -p --input-format stream-json --output-format stream-json --verbose --replay-user-messages）で
// 確かめた形: 標準入力から受けた発言は、読んだときに同じ uuid と isReplay: true を持つ user の行で返る。道具の
// 結果の後に読めば、その返事の結果の行より前に返り、間に合わなければ結果の行の後に次の返事の始まり（system/init）
// に続いて返る。

const steerRef = "11111111-2222-4333-8444-555555555555"

func replayLine(ref, text string) string {
	return `{"type":"user","message":{"role":"user","content":` + quoteJSON(text) + `},"session_id":"s","parent_tool_use_id":null,"uuid":"` + ref + `","isReplay":true}` + "\n"
}

func quoteJSON(s string) string {
	b, _ := jsonLine(s)
	return strings.TrimSuffix(string(b), "\n")
}

func steer(t *testing.T, conv core.ChatConversation, ref, text string) core.ChatSteerOutcome {
	t.Helper()
	outcome, err := conv.Steer(context.Background(), core.ChatAddition{Ref: ref, Text: text})
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	return outcome
}

// 追加の指示は uuid を付けた発言の行として書き（設定の変更の要求は書かない）、返事の途中で読まれたら
// AdditionRead(ref, true) を、その返事の終わりより先に呼ぶ。
func TestConversation_SteerReadIntoTheReply(t *testing.T) {
	stdinLog := t.TempDir() + "/stdin"
	conv, rec := startFake(t, fakeClaudeFixture{StdinLogPath: stdinLog, Script: []fakeStep{
		{Read: true, Out: initLine + replayLine("cli-made-uuid", "x") + assistantText("調べます")},
		{Read: true, Out: replayLine(steerRef, "追加") + assistantText("B も見ました") + resultLine("success", false, "x", "0.1", "completed")},
	}}, startInput(t))
	send(t, conv, "x")
	rec.waitFor(t, "speech", func() bool { return slices.Contains(rec.log, "speech 調べます") })
	if got := steer(t, conv, steerRef, "追加"); got != core.ChatSteerHanded {
		t.Fatalf("outcome = %q", got)
	}
	rec.waitEnds(t, 1)
	want := []string{"started", "speech 調べます", "read " + steerRef + " true", "speech B も見ました", "end done"}
	if got := rec.snapshot(); !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	lines := stdinLines(t, stdinLog, 2)
	m := decodeJSON(t, lines[1])
	msg, _ := m["message"].(map[string]any)
	if m["type"] != "user" || m["uuid"] != steerRef || !strings.Contains(msg["content"].(string), "追加") {
		t.Errorf("steer line = %s", lines[1])
	}
	for _, l := range lines {
		if strings.Contains(l, "set_model") || strings.Contains(l, "apply_flag_settings") {
			t.Errorf("a settings request was written: %s", l)
		}
	}
}

// 返事の後に読まれたら（Claude Code が次の返事を始めた）、AdditionRead(ref, false) を呼び、その返事の終わりも渡す。
func TestConversation_SteerReadAsTheNextReply(t *testing.T) {
	conv, rec := startFake(t, fakeClaudeFixture{Script: []fakeStep{
		{Read: true, Out: initLine},
		{Read: true, Out: resultLine("success", false, "x", "0.1", "completed") + initLine + replayLine(steerRef, "次") + assistantText("次の返事") + resultLine("success", false, "x", "0.2", "completed")},
	}}, startInput(t))
	send(t, conv, "x")
	rec.waitFor(t, "started", func() bool { return len(rec.log) > 0 })
	steer(t, conv, steerRef, "次")
	rec.waitEnds(t, 2)
	want := []string{"started", "end done", "read " + steerRef + " false", "speech 次の返事", "end done"}
	if got := rec.snapshot(); !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
}

// 失敗で終わった返事の後に、まだ読まれていない追加の指示があれば、Claude Code が次の返事を始めないようにプロセスを止める。
func TestConversation_FailedReplyWithUnreadSteerStopsTheProcess(t *testing.T) {
	conv, rec := startFake(t, fakeClaudeFixture{Script: []fakeStep{
		{Read: true, Out: initLine},
		{Read: true, Out: resultLine("error_during_execution", true, "boom", "0.1", "completed")},
		{Read: true, Out: initLine + replayLine(steerRef, "次") + resultLine("success", false, "x", "0.2", "completed")},
	}}, startInput(t))
	send(t, conv, "x")
	rec.waitFor(t, "started", func() bool { return len(rec.log) > 0 })
	steer(t, conv, steerRef, "次")
	rec.waitExit(t)
	got := rec.snapshot()
	if !slices.Contains(got, "end failed") || slices.ContainsFunc(got, func(l string) bool { return strings.HasPrefix(l, "read ") }) {
		t.Errorf("events = %q", got)
	}
}

// プロセスが終わった後は、受けられない（渡していない）誤り。
func TestConversation_SteerAfterExitIsUnavailable(t *testing.T) {
	conv, rec := startFake(t, fakeClaudeFixture{Script: []fakeStep{{Read: true, Out: initLine, Exit: true}}}, startInput(t))
	send(t, conv, "x")
	rec.waitExit(t)
	if _, err := conv.Steer(context.Background(), core.ChatAddition{Ref: steerRef, Text: "y"}); !errors.Is(err, core.ErrChatSteerUnavailable) {
		t.Errorf("Steer after exit = %v, want ErrChatSteerUnavailable", err)
	}
}

// 書く前に待ちが尽きたら、渡していない（受けられない）誤りにして、渡した分として覚えない（後の失敗でプロセスを
// 止める理由にしない）。
func TestConversation_SteerNotWrittenIsUnavailable(t *testing.T) {
	conv, rec := startFake(t, fakeClaudeFixture{Script: []fakeStep{{Read: true, Out: initLine}}}, startInput(t))
	send(t, conv, "x")
	rec.waitFor(t, "started", func() bool { return len(rec.log) > 0 })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := conv.Steer(ctx, core.ChatAddition{Ref: steerRef, Text: "y"}); !errors.Is(err, core.ErrChatSteerUnavailable) {
		t.Errorf("Steer with an expired context = %v, want ErrChatSteerUnavailable", err)
	}
	if c, ok := conv.(*conversation); !ok || c.hasAdditions() {
		t.Error("the unwritten addition is still remembered")
	}
}
