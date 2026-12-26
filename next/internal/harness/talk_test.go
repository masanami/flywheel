package harness

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const replySchema = `{"type":"object","additionalProperties":false,"required":["reply"],"properties":{"reply":{"type":"string"}}}`

func talkWith(t *testing.T, req Request) (Talk, *bytes.Buffer) {
	t.Helper()
	w := &bytes.Buffer{}
	req.Schema = json.RawMessage(replySchema)
	k, err := NewTalk(req, w, func() string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return k, w
}

func feed(t *testing.T, k Talk, lines ...string) (out []TalkEvent) {
	t.Helper()
	for _, l := range lines {
		es, err := k.Line([]byte(l))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, es...)
	}
	return out
}

func done(t *testing.T, es []TalkEvent) *Outcome {
	t.Helper()
	i := slices.IndexFunc(es, func(e TalkEvent) bool { return e.Done != nil })
	if i < 0 {
		t.Fatalf("応答の終わりがない: %+v", es)
	}
	return es[i].Done
}

func TestClaudeTalkReadsReplies(t *testing.T) {
	k, w := talkWith(t, Request{Harness: "claude", SessionID: "s", SessionCostUSD: 2})
	result := func(cost, output string) string {
		return `{"type":"result","subtype":"success","session_id":"s","result":"文","total_cost_usd":` + cost + `,"structured_output":` + output + `}`
	}
	// 費用は会話の累計で届く。再開の後の最初の応答も、前までの分を引く。
	if o := done(t, feed(t, k, result("2.5", `{"reply":"a"}`))); o.Error != nil || *o.CostUSD != 0.5 || string(o.Output) != `{"reply":"a"}` {
		t.Errorf("応答 = %+v", o)
	}
	if o := done(t, feed(t, k, result("2.75", `{"other":1}`))); o.Error != nil || *o.CostUSD != 0.25 || o.Output != nil || o.Text != "文" {
		t.Errorf("形の合わない応答は文章として残す: %+v", o)
	}
	// 別の会話が開いたら、応答として扱わない。
	if o := done(t, feed(t, k, `{"type":"system","subtype":"init","session_id":"other"}`)); o.Error == nil || o.Error.Kind != "session" {
		t.Errorf("別の会話 = %+v", o)
	}
	if o := done(t, feed(t, k, `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"s","errors":["No conversation found with session ID: s"]}`)); o.Error == nil || o.Error.Kind != "session" {
		t.Errorf("無い会話 = %+v", o.Error)
	}
	w.Reset()
	feed(t, k, `{"type":"control_request","request_id":"r","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"x"}}}`)
	if !strings.Contains(w.String(), `"behavior":"deny"`) {
		t.Errorf("質問でない確認への返事 = %s", w)
	}
	w.Reset()
	es := feed(t, k, `{"type":"control_request","request_id":"q","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"色は？","options":[{"label":"青"}]}],"keep":1}}}`,
		`{"type":"control_cancel_request","request_id":"q"}`)
	if len(es) != 2 || es[0].Ask == nil || es[1].Unasked != "q" {
		t.Errorf("取り下げた質問 = %+v", es)
	}
	if err := k.Answer("q", map[string]string{"色は？": "青"}); err != nil || w.Len() > 0 {
		t.Errorf("取り下げた質問に答えた: %s %v", w, err)
	}
}

func TestCodexTalkStopsUserServers(t *testing.T) {
	home := t.TempDir()
	env := []string{"CODEX_HOME=" + home}
	open := func() (Talk, *bytes.Buffer) {
		k, w := talkWith(t, Request{Harness: "codex", Env: env, Access: "read", Resume: true, SessionID: "th", Config: Config{Sandbox: true}})
		if ready, err := k.Open(); ready || err != nil {
			t.Fatal(ready, err)
		}
		w.Reset()
		feed(t, k, `{"id":1,"result":{}}`)
		return k, w
	}
	if _, w := open(); strings.Contains(w.String(), "config/read") || !strings.Contains(w.String(), `"threadId":"th"`) {
		t.Errorf("設定が無いとき = %s", w)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[mcp_servers.\"a.b\"]\ncommand='x'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	k, w := open()
	if !strings.Contains(w.String(), "config/read") || strings.Contains(w.String(), "thread/") {
		t.Fatalf("止める前に開いた: %s", w)
	}
	w.Reset()
	feed(t, k, `{"id":2,"result":{"config":{"mcp_servers":{"a.b":{"command":"x"}}}}}`)
	if !strings.Contains(w.String(), `"mcp_servers":{"a.b":{"enabled":false}}`) || !strings.Contains(w.String(), "thread/resume") {
		t.Errorf("開き方 = %s", w)
	}
	if o := done(t, feed(t, k, `{"id":3,"result":{"thread":{"id":"other"}}}`)); o.Error == nil || o.Error.Kind != "session" {
		t.Errorf("別の会話 = %+v", o)
	}
	// 止められるか分からなければ、会話を始めない。
	k, w = open()
	w.Reset()
	if o := done(t, feed(t, k, `{"id":2,"error":{"message":"no"}}`)); o.Error == nil || w.Len() > 0 {
		t.Errorf("確かめられないとき = %+v %s", o, w)
	}
}
