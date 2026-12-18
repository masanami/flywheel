package invoker

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

func TestConversation_ChangeSettingsBeforeNextUtterance(t *testing.T) {
	log := filepath.Join(t.TempDir(), "stdin.log")
	chunks := splitAfterType(t, "chat_host_two_replies.jsonl", "result")
	conv, rec := startFake(t, fakeClaudeFixture{StdinLogPath: log, AppliedSettings: []byte(`{"applied":{"effort":"low","model":"claude-haiku-5-5"}}`), Script: []fakeStep{
		{Read: true, Out: chunks[0]},
		{Read: true, ControlResult: "success"},
		{Read: true, Out: chunks[1]},
		{Read: true, ControlResult: "error"},
	}}, startInput(t))
	send(t, conv, "first")
	rec.waitEnds(t, 1)
	settings := core.ChatSettings{Model: "sonnet", Effort: "medium"}
	if err := conv.Send(context.Background(), core.ChatUtterance{Text: "next", Settings: settings}); err != nil {
		t.Fatal(err)
	}
	rec.waitEnds(t, 2)
	if err := conv.Send(context.Background(), core.ChatUtterance{Text: "must not send", Settings: core.ChatSettings{Model: "haiku", Effort: "high"}}); err == nil {
		t.Fatal("rejected settings must fail before sending")
	}
	lines := stdinLines(t, log, 4)
	if len(lines) != 4 {
		t.Fatalf("unexpected input lines: %v", lines)
	}
	req := decodeJSON(t, lines[1])["request"].(map[string]any)
	got := req["settings"].(map[string]any)
	if req["subtype"] != "apply_flag_settings" || got["model"] != "sonnet" || got["effortLevel"] != "medium" {
		t.Fatalf("control request: %v", req)
	}
	if decodeJSON(t, lines[2])["type"] != "user" {
		t.Fatalf("next message not sent after acknowledgement")
	}
	if err := conv.Send(context.Background(), core.ChatUtterance{Text: "reset must resume"}); err == nil {
		t.Fatal("reset must not send in the same process")
	}
	for i, tokens := range []int64{32942, 33050} {
		u := rec.ends[i].Usage
		if u == nil || u.Model != "claude-haiku-5-5" || u.ContextWindow != 1000000 || u.InputTokens != tokens || u.Effort != "low" {
			t.Fatalf("reply %d usage: %+v", i, u)
		}
	}
}

func TestChatRuntimeInfo_ParseAndOmitUnknownLimits(t *testing.T) {
	now := time.Now()
	raw := []byte(`{"type":"control_response","response":{"request_id":"id","subtype":"success","response":{"models":[{"value":"sonnet","displayName":"Sonnet","supportedEffortLevels":["low","high"]}],"account":{"private":"not returned"}}}}
{"type":"assistant","usage_report":{"rate_limits":{"limits":[{"kind":"session","percent":55,"resets_at":"2026-12-01T00:00:00Z"},{"kind":"weekly_all","percent":0},{"kind":"weekly_scoped","percent":99},{"kind":"weekly_all","percent":null}]}}}`)
	info, err := parseChatRuntimeInfo(raw, "id", now)
	if err != nil || len(info.Models) != 1 || len(info.Models[0].Efforts) != 2 || len(info.RateLimits) != 2 {
		t.Fatalf("info=%+v, err=%v", info, err)
	}
	if info.RateLimits[0].UsedPercent != 55 || info.RateLimits[0].ResetsAt.IsZero() || info.RateLimits[1].UsedPercent != 0 || !info.RateLimits[1].ResetsAt.IsZero() {
		t.Fatalf("limits: %+v", info.RateLimits)
	}
	if _, err := parseChatRuntimeInfo(raw, "wrong", now); err == nil {
		t.Fatal("unknown control response accepted")
	}
}

func TestChatRuntimeInfo_OnlyUsesBuiltinUsage(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want int
	}{
		{"supported", `{"commands":[{"name":"usage","builtin":true}],"models":[{"value":"sonnet","displayName":"Sonnet"}]}`, 2},
		{"custom command", `{"commands":[{"name":"usage","builtin":false}],"models":[{"value":"sonnet","displayName":"Sonnet"}]}`, 1},
		{"not supported", `{"models":[{"value":"sonnet","displayName":"Sonnet"}]}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setFakeClaudePath(t, newFakeClaudeDir(t))
			log := filepath.Join(t.TempDir(), "input.log")
			fx := fakeClaudeFixture{StdinLogPath: log, Script: []fakeStep{
				{Read: true, ControlResult: "success", ControlData: []byte(tc.data)},
				{Read: true, Out: `{"type":"assistant","usage_report":{"rate_limits":{"limits":[{"kind":"session","percent":25}]}}}` + "\n"},
			}}
			t.Setenv(envFixture, writeFixture(t, fx))
			info, err := NewLauncher().ChatRuntimeInfo(context.Background(), t.TempDir())
			if err != nil || len(info.Models) != 1 {
				t.Fatalf("runtime: %+v, %v", info, err)
			}
			lines := stdinLines(t, log, tc.want)
			if len(lines) != tc.want {
				t.Fatalf("input: %q", lines)
			}
			if tc.want == 1 && len(info.RateLimits) != 0 || tc.want == 2 && len(info.RateLimits) != 1 {
				t.Fatalf("unexpected usage result: %+v", info)
			}
		})
	}
}

func TestConversation_EffortQueryRetriesAfterStartupTimeout(t *testing.T) {
	chunks := splitAfterType(t, "chat_host_two_replies.jsonl", "result")
	conv, rec := startFake(t, fakeClaudeFixture{
		AppliedSettings:      []byte(`{"applied":{"effort":"medium"}}`),
		FirstSettingsDelayMS: 2500,
		Script:               readSteps(chunks...),
	}, startInput(t))
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := conv.Send(ctx, core.ChatUtterance{Text: "first"}); err != nil {
		t.Fatal(err)
	}
	rec.waitEnds(t, 1)
	if u := rec.ends[0].Usage; u == nil || u.Effort != "" {
		t.Fatalf("timed-out info claimed as measured: %+v", u)
	}
	send(t, conv, "second")
	rec.waitEnds(t, 2)
	if u := rec.ends[1].Usage; u == nil || u.Effort != "medium" {
		t.Fatalf("retry did not retrieve effort: %+v", u)
	}
}

// 2 通目の返事の行（init・assistant・result）。
func secondReplyLines(t *testing.T) (init, assistant, result string) {
	t.Helper()
	var lines []string
	for _, l := range captureLines(t, "chat_host_two_replies.jsonl") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	n := len(lines)
	return lines[n-3], lines[n-2], lines[n-1]
}

const (
	compactBoundaryLine = `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":900000}}` + "\n"
	subagentLine        = `{"type":"assistant","parent_tool_use_id":"toolu_sub","message":{"model":"claude-sub","content":[{"type":"text","text":"sub"}],"usage":{"input_tokens":7}}}` + "\n"
)

// AC-5c14506a: 圧縮の境目の後に主会話の応答が無い返事は、値の無い終わりを渡す（前の値を残すのは core）。
// 境目の後に応答が届けばその値を渡す。サブエージェントの応答だけが届いても値は渡さない。
func TestConversation_CompactBoundaryWithoutAMainReplyEndsWithoutValues(t *testing.T) {
	initLine, assistant, result := secondReplyLines(t)
	for name, tc := range map[string]struct {
		body   string
		values bool
	}{
		"reply, boundary, no reply":      {initLine + assistant + compactBoundaryLine + result, false},
		"boundary, reply":                {initLine + compactBoundaryLine + assistant + result, true},
		"boundary, subagent reply only":  {initLine + assistant + compactBoundaryLine + subagentLine + result, false},
		"no boundary":                    {initLine + assistant + result, true},
		"boundary then reply then again": {initLine + assistant + compactBoundaryLine + assistant + compactBoundaryLine + result, false},
	} {
		t.Run(name, func(t *testing.T) {
			conv, rec := startFake(t, fakeClaudeFixture{Script: []fakeStep{{Read: true, Out: tc.body}}}, startInput(t))
			send(t, conv, "go")
			rec.waitEnds(t, 1)
			u := rec.ends[0].Usage
			if tc.values && (u == nil || u.Model != "claude-haiku-5-5" || u.ContextWindow != 1000000 || u.InputTokens != 33050) {
				t.Errorf("usage = %+v, want the reply's values", u)
			}
			if !tc.values && u != nil {
				t.Errorf("usage = %+v, want none", u)
			}
		})
	}
}

// 取り直した枠の各要素に取得時刻（取り直しが終わった時刻）が入る。
func TestChatRuntimeInfo_LimitsCarryTheirMeasurementTime(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	raw := []byte(`{"type":"control_response","response":{"request_id":"id","subtype":"success","response":{"models":[]}}}
{"type":"assistant","usage_report":{"rate_limits":{"limits":[{"kind":"session","percent":55},{"kind":"weekly_all","percent":3}]}}}`)
	info, err := parseChatRuntimeInfo(raw, "id", now)
	if err != nil || len(info.RateLimits) != 2 {
		t.Fatalf("info=%+v err=%v", info, err)
	}
	for _, l := range info.RateLimits {
		if !l.MeasuredAt.Equal(now) {
			t.Errorf("%s: MeasuredAt = %v, want %v", l.Kind, l.MeasuredAt, now)
		}
	}
}
