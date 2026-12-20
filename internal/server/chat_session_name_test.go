package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// docs/features/chat-session.md S5「名前」。名前を変える口 POST …/chat/sessions/{id}/name。

func nameBody(name string) string {
	b, _ := json.Marshal(map[string]string{"name": name})
	return string(b)
}

func namePath(id string) string { return chatBase + "/sessions/" + id + "/name" }

func getSessionsOf(t *testing.T, port int, agent string) []view.ChatSessionSummary {
	t.Helper()
	code, body := apiGet(t, port, "/api/v1/workspaces/"+agent+"/chat/sessions")
	if code != 200 {
		t.Fatalf("GET sessions = %d %s", code, body)
	}
	var out view.ChatSessionsResponse
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	return out.Sessions
}

func nameOf(t *testing.T, port int, id string) string {
	t.Helper()
	for _, s := range getSessions(t, port) {
		if s.ID == id {
			return s.Name
		}
	}
	t.Fatalf("session %s is not listed", id)
	return ""
}

// 開いている会話にも閉じた会話にも付けられ（204）、読み直しの一覧に出る。first_message と並びは変わらない。
// 空と空白だけ（全角を含む）で名前が無くなる。60 文字・絵文字 60 個・前後の空白を除いて 60 文字は受ける。
func TestChat_SessionNameSetsAndClears(t *testing.T) {
	e := newChatEnv(t)
	old, current := e.twoSessions(t)
	before := getSessions(t, e.port)
	for _, tc := range []struct{ id, in, want string }{
		{old.in.SessionID, "通知メールの再送の仕様", "通知メールの再送の仕様"},
		{current.in.SessionID, "<b>x</b> **y**", "<b>x</b> **y**"},
		{old.in.SessionID, strings.Repeat("あ", 60), strings.Repeat("あ", 60)},
		{old.in.SessionID, strings.Repeat("😀", 60), strings.Repeat("😀", 60)},
		{old.in.SessionID, "\u3000 " + strings.Repeat("a", 60) + " \u3000", strings.Repeat("a", 60)},
		{old.in.SessionID, "", ""},
		{old.in.SessionID, "x", "x"},
		{old.in.SessionID, " \u3000\t ", ""},
	} {
		if code, body := apiPost(t, e.port, namePath(tc.id), nameBody(tc.in)); code != http.StatusNoContent {
			t.Fatalf("POST name %q = %d %s, want 204", tc.in, code, body)
		}
		if got := nameOf(t, e.port, tc.id); got != tc.want {
			t.Errorf("name after %q = %q, want %q", tc.in, got, tc.want)
		}
	}
	after := getSessions(t, e.port)
	if len(after) != len(before) {
		t.Fatalf("sessions %d -> %d", len(before), len(after))
	}
	for i := range after {
		if after[i].ID != before[i].ID || after[i].FirstMessage != before[i].FirstMessage {
			t.Errorf("session %d changed beyond its name: %+v -> %+v", i, before[i], after[i])
		}
	}
	if current.isExited() || e.inv.starts() != 2 {
		t.Errorf("a process was stopped (%v) or started (%d starts)", current.isExited(), e.inv.starts())
	}
}

// 61 文字・途中の改行・形の誤った本文は 400 で、前の名前のまま。無い識別・ほかのエージェントの会話は 404。
func TestChat_SessionNameRefusalsChangeNothing(t *testing.T) {
	e := newChatEnv(t)
	old, _ := e.twoSessions(t)
	if code, body := apiPost(t, e.port, namePath(old.in.SessionID), nameBody("元の名前")); code != http.StatusNoContent {
		t.Fatalf("seed name = %d %s", code, body)
	}
	before := dumpChat(t, e.ws)
	for name, body := range map[string]string{
		"61 chars":         nameBody(strings.Repeat("あ", 61)),
		"61 emoji":         nameBody(strings.Repeat("😀", 61)),
		"newline":          nameBody("上\n下"),
		"name missing":     `{}`,
		"name null":        `{"name":null}`,
		"name a number":    `{"name":5}`,
		"name an array":    `{"name":["a"]}`,
		"case-variant key": `{"NAME":"x"}`,
		"unknown key":      `{"name":"x","extra":1}`,
		"empty body":       ``,
		"not JSON":         `name`,
		"trailing value":   `{"name":"x"} {"name":"y"}`,
	} {
		code, got := apiPost(t, e.port, namePath(old.in.SessionID), body)
		if code != http.StatusBadRequest || chatErrCode(t, got) != CodeValidationFailed {
			t.Errorf("%s: POST = %d %s, want 400 %s", name, code, got, CodeValidationFailed)
		}
	}
	if after := dumpChat(t, e.ws); after != before {
		t.Errorf("a refused request changed the record:\n%s\n->\n%s", before, after)
	}
	if got := nameOf(t, e.port, old.in.SessionID); got != "元の名前" {
		t.Errorf("name = %q, want the previous name", got)
	}
	if code, body := apiPost(t, e.port, namePath("00000000-0000-4000-8000-000000000000"), nameBody("x")); code != 404 || chatErrCode(t, body) != CodeNotFound {
		t.Errorf("unknown id = %d %s, want 404 %s", code, body, CodeNotFound)
	}
	if code, body := apiPost(t, e.port, "/api/v1/workspaces/none/chat/sessions/"+old.in.SessionID+"/name", nameBody("x")); code != 404 {
		t.Errorf("unknown agent = %d %s, want 404", code, body)
	}
}

// ほかのエージェントの会話の識別への要求は 404 で、その会話の名前も変わらない。
func TestChat_SessionNameOfAnotherAgentIs404(t *testing.T) {
	inv := newFakeChat()
	wsA, wsB := initWorkspace(t), initWorkspace(t)
	_, port := startChatServer(t, inv, eventsConfig{}, core.FleetWorkspace{Name: "a", Path: wsA}, core.FleetWorkspace{Name: "b", Path: wsB})
	if code, body := apiPost(t, port, "/api/v1/workspaces/b/chat/messages", `{"text":"B の発言"}`); code != 200 {
		t.Fatalf("send = %d %s", code, body)
	}
	var idB string
	for _, s := range getSessionsOf(t, port, "b") {
		idB = s.ID
	}
	if idB == "" {
		t.Fatal("agent b has no session")
	}
	if code, body := apiPost(t, port, "/api/v1/workspaces/a/chat/sessions/"+idB+"/name", nameBody("x")); code != 404 {
		t.Errorf("POST = %d %s, want 404", code, body)
	}
	if got := getSessionsOf(t, port, "b"); len(got) != 1 || got[0].Name != "" {
		t.Errorf("agent b sessions = %+v, want the name unchanged", got)
	}
}

// 返事が進行中の会話に名前を付けて 204。その返事は終わりまで続き、プロセスは止まらず起動し直されない。
func TestChat_SessionNameWhileReplyingKeepsTheReplyRunning(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "長い返事を頼む")
	conv.started()
	if c := getChat(t, e.port); c.State == view.ChatStateIdle {
		t.Fatalf("state = %s, want a reply in progress", c.State)
	}
	if code, body := apiPost(t, e.port, namePath(conv.in.SessionID), nameBody("返事中の名前")); code != http.StatusNoContent {
		t.Fatalf("POST name = %d %s, want 204", code, body)
	}
	if conv.isExited() || e.inv.starts() != 1 {
		t.Fatalf("the process was stopped (%v) or started again (%d)", conv.isExited(), e.inv.starts())
	}
	if c := getChat(t, e.port); c.State == view.ChatStateIdle {
		t.Errorf("state = %s, want the reply still in progress", c.State)
	}
	conv.reply(core.ChatStateDone, usdTotal(0.2))
	c := waitReply(t, e.port)
	if r := lastReply(c); r.State != string(core.ChatStateDone) {
		t.Errorf("last reply = %+v, want done", r)
	}
	if got := nameOf(t, e.port, conv.in.SessionID); got != "返事中の名前" || e.inv.starts() != 1 {
		t.Errorf("name %q, starts %d", got, e.inv.starts())
	}
}

// 名前はサーバを作り直した後（同じストア）も一覧の口から返る。
func TestChat_SessionNameSurvivesAServerRestart(t *testing.T) {
	e := newChatEnv(t)
	old, _ := e.twoSessions(t)
	if code, body := apiPost(t, e.port, namePath(old.in.SessionID), nameBody("再起動の後も")); code != http.StatusNoContent {
		t.Fatalf("POST name = %d %s", code, body)
	}
	_, port := startChatServer(t, newFakeChat(), eventsConfig{}, core.FleetWorkspace{Name: "w", Path: e.ws})
	if got := nameOf(t, port, old.in.SessionID); got != "再起動の後も" {
		t.Errorf("name after restart = %q", got)
	}
}

// 名前を変える口は、CSRF の値が無い・誤りの要求と、Host・Origin が同じマシンのものでない要求を断り、名前を変えない。
func TestChat_SessionNameNeedsCSRFHostAndOrigin(t *testing.T) {
	e := newChatEnv(t)
	old, current := e.twoSessions(t)
	path := namePath(old.in.SessionID)
	token, _ := fetchToken(t, e.port)
	before := dumpChat(t, e.ws)
	for name, tc := range map[string][2]string{
		"none": {"", ""}, "cookie only": {token, ""}, "header only": {"", token},
		"wrong header": {token, "wrong"}, "wrong pair": {"wrong", "wrong"},
	} {
		if code, body := post(t, e.port, path, tc[0], tc[1]); code != 403 || !strings.Contains(body, CodeForbiddenOrigin) {
			t.Errorf("POST (%s) = %d %s, want 403", name, code, body)
		}
	}
	p := strconv.Itoa(e.port)
	good := "127.0.0.1:" + p
	for name, tc := range map[string][2]string{
		"別の Host":        {"evil.example:" + p, ""},
		"別の Origin":      {good, "http://evil.example"},
		"Origin が null":  {good, "null"},
		"Origin のポートが違う": {good, "http://localhost"},
	} {
		if code, body := postWith(t, e.port, path, token, tc[0], tc[1]); code != 403 || !strings.Contains(body, CodeForbiddenOrigin) {
			t.Errorf("POST (%s) = %d %s, want 403", name, code, body)
		}
	}
	if after := dumpChat(t, e.ws); after != before || current.isExited() {
		t.Errorf("refused requests had effects (exited %v):\n%s\n->\n%s", current.isExited(), before, after)
	}
	if got := nameOf(t, e.port, old.in.SessionID); got != "" {
		t.Errorf("name = %q, want unchanged", got)
	}
	if code, body := apiGet(t, e.port, path); code != 404 {
		t.Errorf("GET = %d %s, want 404", code, body)
	}
}
