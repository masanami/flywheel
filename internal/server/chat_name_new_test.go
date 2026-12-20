package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// docs/features/chat-session.md S5「発言の前のいまの会話の名前」。POST …/chat/name。

const newNamePath = chatBase + "/name"

// 名前を付けて 204。実行エンジンは起動せず、GET …/chat は session_id があり messages[] が空。一覧はその会話を先頭に
// 返し（first_message は空・last_message_at は null）、/chat/new で閉じると一覧から消えるが、記録と名前は残る。
func TestChat_NameNewSessionCreatesARecordWithoutStartingTheEngine(t *testing.T) {
	e := newChatEnv(t)
	if code, body := apiPost(t, e.port, newNamePath, nameBody("通知メールの再送の仕様")); code != http.StatusNoContent {
		t.Fatalf("POST = %d %s, want 204", code, body)
	}
	if e.inv.starts() != 0 {
		t.Errorf("starts = %d, want 0", e.inv.starts())
	}
	c := getChat(t, e.port)
	if c.SessionID == nil || len(c.Messages) != 0 {
		t.Fatalf("GET chat = %+v, want a session_id and no messages", c)
	}
	list := getSessions(t, e.port)
	if len(list) != 1 || list[0].ID != *c.SessionID || list[0].Name != "通知メールの再送の仕様" || !list[0].Open ||
		list[0].FirstMessage != "" || list[0].LastMessageAt != nil {
		t.Fatalf("sessions = %+v", list)
	}
	e.post(t, "/new", http.StatusNoContent)
	if got := getSessions(t, e.port); len(got) != 0 {
		t.Errorf("sessions after closing = %+v, want none", got)
	}
	if n := chatCount(t, e.ws, "sessions"); n != 0 {
		// 閉じた会話は ReadChat に出ない。記録は SQL で確かめる。
		t.Errorf("open sessions = %d", n)
	}
	if n := coreRows(t, e.ws, `SELECT COUNT(*) FROM chat_session WHERE name = '通知メールの再送の仕様' AND closed_at IS NOT NULL AND engine_started = 0`); n != 1 {
		t.Errorf("closed named rows = %d, want 1", n)
	}
	if e.inv.starts() != 0 {
		t.Errorf("starts = %d, want 0", e.inv.starts())
	}
}

func coreRows(t *testing.T, ws, query string) int {
	t.Helper()
	rows := coretest.QueryRows(t, ws, query)
	if len(rows) != 1 || len(rows[0]) != 1 {
		t.Fatalf("query %q returned %v", query, rows)
	}
	n, ok := rows[0][0].(int64)
	if !ok {
		t.Fatalf("query %q returned %T", query, rows[0][0])
	}
	return int(n)
}

// 開いている会話があるときは 409（conflict）で、その会話の名前も行も変わらない。
func TestChat_NameNewSessionConflictsWithAnOpenSession(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "最初")
	conv.reply(core.ChatStateDone, nil)
	id := *getChat(t, e.port).SessionID
	if code, body := apiPost(t, e.port, namePath(id), nameBody("元の名前")); code != http.StatusNoContent {
		t.Fatalf("seed = %d %s", code, body)
	}
	before := dumpChat(t, e.ws)
	code, body := apiPost(t, e.port, newNamePath, nameBody("別の名前"))
	if code != http.StatusConflict || chatErrCode(t, body) != CodeConflict {
		t.Fatalf("POST = %d %s, want 409 %s", code, body, CodeConflict)
	}
	if after := dumpChat(t, e.ws); after != before {
		t.Errorf("a refused request changed the record")
	}
	if got := nameOf(t, e.port, id); got != "元の名前" {
		t.Errorf("name = %q, want unchanged", got)
	}
}

// 空・空白だけは 204 で何も作らない。形の誤った本文・61 文字・改行は 400 で会話の行が増えない。
func TestChat_NameNewSessionEmptyAndMalformedCreateNothing(t *testing.T) {
	e := newChatEnv(t)
	for _, in := range []string{"", "  \u3000 "} {
		if code, body := apiPost(t, e.port, newNamePath, nameBody(in)); code != http.StatusNoContent {
			t.Errorf("%q: POST = %d %s, want 204", in, code, body)
		}
	}
	for name, body := range map[string]string{
		"61 chars":     nameBody(strings.Repeat("あ", 61)),
		"newline":      nameBody("上\n下"),
		"name missing": `{}`,
		"name null":    `{"name":null}`,
		"name number":  `{"name":5}`,
		"unknown key":  `{"name":"x","extra":1}`,
		"empty body":   ``,
	} {
		code, got := apiPost(t, e.port, newNamePath, body)
		if code != http.StatusBadRequest || chatErrCode(t, got) != CodeValidationFailed {
			t.Errorf("%s: POST = %d %s, want 400", name, code, got)
		}
	}
	if n := coreRows(t, e.ws, `SELECT COUNT(*) FROM chat_session`); n != 0 {
		t.Errorf("session rows = %d, want 0", n)
	}
}

// 宣言が読めないときは発言の口と同じ誤りで断り、会話を作らない。宣言の実行エンジンが codex なら codex の会話ができる。
func TestChat_NameNewSessionUsesTheDeclaredEngineAndRefusesAnUnreadableDeclaration(t *testing.T) {
	e := newChatEnv(t)
	agentJSON := filepath.Join(e.ws, ".flywheel", "agent.json")
	if err := os.WriteFile(agentJSON, []byte(`{"chat_tools":"restricted"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, body := apiPost(t, e.port, newNamePath, nameBody("名前"))
	if code == http.StatusNoContent || !strings.Contains(body, "config_invalid") {
		t.Fatalf("POST = %d %s, want a config_invalid refusal", code, body)
	}
	if n := coreRows(t, e.ws, `SELECT COUNT(*) FROM chat_session`); n != 0 {
		t.Fatalf("session rows = %d, want 0", n)
	}
	if err := os.WriteFile(agentJSON, []byte(`{"primary_engine":"codex"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, body := apiPost(t, e.port, newNamePath, nameBody("名前")); code != http.StatusNoContent {
		t.Fatalf("POST = %d %s, want 204", code, body)
	}
	if n := coreRows(t, e.ws, `SELECT COUNT(*) FROM chat_session WHERE engine = 'codex' AND engine_started = 0`); n != 1 {
		t.Errorf("codex rows = %d, want 1", n)
	}
}

// CSRF・Host・Origin に反する要求は断り、会話の行が増えない。
func TestChat_NameNewSessionNeedsCSRFHostAndOrigin(t *testing.T) {
	e := newChatEnv(t)
	token, _ := fetchToken(t, e.port)
	for name, tc := range map[string][2]string{
		"none": {"", ""}, "cookie only": {token, ""}, "header only": {"", token}, "wrong": {"wrong", "wrong"},
	} {
		if code, body := post(t, e.port, newNamePath, tc[0], tc[1]); code != 403 || !strings.Contains(body, CodeForbiddenOrigin) {
			t.Errorf("POST (%s) = %d %s, want 403", name, code, body)
		}
	}
	p := strconv.Itoa(e.port)
	good := "127.0.0.1:" + p
	for name, tc := range map[string][2]string{
		"別の Host":   {"evil.example:" + p, ""},
		"別の Origin": {good, "http://evil.example"},
		"null":      {good, "null"},
	} {
		if code, body := postWith(t, e.port, newNamePath, token, tc[0], tc[1]); code != 403 || !strings.Contains(body, CodeForbiddenOrigin) {
			t.Errorf("POST (%s) = %d %s, want 403", name, code, body)
		}
	}
	if n := coreRows(t, e.ws, `SELECT COUNT(*) FROM chat_session`); n != 0 {
		t.Errorf("session rows = %d, want 0", n)
	}
}

// 名前を付けた後の最初の発言は、その会話に入り、続きの指定にならない（実行エンジンはその会話の識別で新しく始まる）。
func TestChat_NameNewSessionThenFirstMessageJoinsTheSession(t *testing.T) {
	e := newChatEnv(t)
	if code, body := apiPost(t, e.port, newNamePath, nameBody("先に名前")); code != http.StatusNoContent {
		t.Fatalf("POST = %d %s", code, body)
	}
	id := *getChat(t, e.port).SessionID
	conv := e.send(t, 0, "最初の発言")
	conv.reply(core.ChatStateDone, nil)
	if got := getChat(t, e.port).SessionID; got == nil || *got != id {
		t.Errorf("session after the message = %v, want %q", got, id)
	}
	if list := getSessions(t, e.port); len(list) != 1 || list[0].Name != "先に名前" || list[0].LastMessageAt == nil {
		t.Errorf("sessions = %+v, want one named session with last_message_at", list)
	}
	if e.inv.starts() != 1 {
		t.Errorf("starts = %d, want 1", e.inv.starts())
	}
}
