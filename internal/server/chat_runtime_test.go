package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

func (f *fakeChat) ChatRuntimeInfo(_ context.Context, _ string) (core.ChatRuntimeInfo, error) {
	return core.ChatRuntimeInfo{
		Models:     []core.ChatModel{{Value: "sonnet", Name: "Sonnet", Efforts: []string{"medium"}}},
		RateLimits: []core.ChatRateLimit{{Kind: "session", UsedPercent: 30}},
		MeasuredAt: time.Now(),
	}, nil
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
	if c.Settings == nil || c.Settings.Model != "sonnet" || c.Usage == nil || c.Usage.ContextWindow != 1000 || c.Usage.Effort != "medium" {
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
	if *c2.SessionID != *c.SessionID || c2.Usage != nil {
		t.Fatalf("wrong conversation or stale usage: %+v", c2)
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
