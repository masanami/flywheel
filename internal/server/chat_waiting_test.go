package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

const (
	waitingPath = chatBase + "/waiting"
	planItem    = `{"key":"a","kind_label":"計画の承認","challenge_id":"C-1","challenge_title":"検索"}`
	doneItem    = `{"key":"b","kind_label":"完了の承認","challenge_id":"C-2","challenge_title":"集計"}`
)

func waitingBody(items ...string) string { return `{"waiting":[` + strings.Join(items, ",") + `]}` }

func waitingState(t *testing.T, e *chatEnvT) string {
	t.Helper()
	return coretest.DumpTables(t, e.ws, "chat_session", "chat_message", "chat_addition", "chat_waiting_notified", "chat_provisional_prompt")
}

func notifyWaiting(t *testing.T, e *chatEnvT, body string) view.ChatMessage {
	t.Helper()
	before := getChat(t, e.port)
	code, out := apiPost(t, e.port, waitingPath, body)
	if code != 200 {
		t.Fatalf("waiting = %d %.300s", code, out)
	}
	var m view.ChatMessage
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	after := getChat(t, e.port)
	if m.Role != "flywheel" || m.State != "done" || len(after.Messages) != len(before.Messages)+1 || !reflect.DeepEqual(lastReply(after), m) || after.SessionID == nil || (before.SessionID != nil && *before.SessionID != *after.SessionID) {
		t.Fatalf("waiting response %.300s, messages %d -> %d", out, len(before.Messages), len(after.Messages))
	}
	return m
}

func waitingNull(t *testing.T, e *chatEnvT, body string) {
	t.Helper()
	before := getChat(t, e.port)
	if code, out := apiPost(t, e.port, waitingPath, body); code != 200 || strings.TrimSpace(out) != "null" {
		t.Fatalf("waiting = %d %.300s, want 200 null", code, out)
	}
	if !reflect.DeepEqual(before, getChat(t, e.port)) {
		t.Fatal("chat changed")
	}
}

func TestChatWaitingOpenSession(t *testing.T) {
	e := newChatEnv(t)
	e.send(t, 0, "質問").reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	m := notifyWaiting(t, e, waitingBody(planItem))
	if !strings.Contains(m.Body, "計画の承認") || !strings.Contains(m.Body, "検索") {
		t.Fatal(m.Body)
	}
}

func TestChatWaitingBatch(t *testing.T) {
	e := newChatEnv(t)
	m := notifyWaiting(t, e, waitingBody(`{"key":"a","kind_label":"回答","challenge_id":"C-9","challenge_title":null}`, `{"key":"b","kind_label":"スロットの片付け","challenge_id":null,"challenge_title":null}`))
	for _, s := range []string{"2 件", "回答", "C-9", "スロットの片付け"} {
		if !strings.Contains(m.Body, s) {
			t.Errorf("%q lacks %q", m.Body, s)
		}
	}
	rows := coretest.QueryRows(t, e.ws, "SELECT waiting_key,message_id,notified_at FROM chat_waiting_notified ORDER BY waiting_key")
	if !reflect.DeepEqual(rows, [][]any{{"a", m.ID, m.CreatedAt}, {"b", m.ID, m.CreatedAt}}) {
		t.Fatal(rows)
	}
}

func TestChatWaitingCreatesIdleSession(t *testing.T) {
	e := newChatEnv(t)
	if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "agent.json"), []byte(`{"primary_engine":"codex"}`), 0644); err != nil {
		t.Fatal(err)
	}
	m := notifyWaiting(t, e, waitingBody(planItem))
	rows := coretest.QueryRows(t, e.ws, "SELECT engine,engine_started FROM chat_session")
	if !reflect.DeepEqual(rows, [][]any{{"codex", int64(0)}}) || e.inv.starts() != 0 {
		t.Fatalf("sessions %v starts %d", rows, e.inv.starts())
	}
	if code, out := sendChat(t, e.port, "はい"); code != 200 {
		t.Fatal(out)
	}
	if u := e.inv.conv(t, 0).waitSend(t); !reflect.DeepEqual(u.FlywheelTexts, []string{m.Body}) {
		t.Fatal(u)
	}
}

func TestChatWaitingDelta(t *testing.T) {
	e := newChatEnv(t)
	notifyWaiting(t, e, waitingBody(planItem))
	before := waitingState(t, e)
	waitingNull(t, e, waitingBody(planItem))
	waitingNull(t, e, `{"returned":true,"waiting":null}`)
	if waitingState(t, e) != before {
		t.Fatal("repeated or unavailable snapshot changed state")
	}
	m := notifyWaiting(t, e, waitingBody(planItem, doneItem))
	if strings.Contains(m.Body, "検索") || !strings.Contains(m.Body, "集計") {
		t.Fatal(m.Body)
	}
	waitingNull(t, e, waitingBody(doneItem))
	if m := notifyWaiting(t, e, waitingBody(planItem, doneItem)); !strings.Contains(m.Body, "検索") || strings.Contains(m.Body, "集計") {
		t.Fatal(m.Body)
	}
	waitingNull(t, e, `{"returned":true,"waiting":[]}`)
	notifyWaiting(t, e, `{"returned":true,"waiting":[`+planItem+`]}`)
}

func TestChatWaitingFirstKeyWins(t *testing.T) {
	e := newChatEnv(t)
	m := notifyWaiting(t, e, waitingBody(planItem, strings.Replace(doneItem, `"b"`, `"a"`, 1)))
	if !strings.Contains(m.Body, "計画の承認") || strings.Contains(m.Body, "完了の承認") || !strings.Contains(m.Body, "1 件") {
		t.Fatal(m.Body)
	}
	waitingNull(t, e, waitingBody(planItem))
}

func TestChatWaitingAcrossSessions(t *testing.T) {
	e := newChatEnv(t)
	notifyWaiting(t, e, waitingBody(planItem))
	e.post(t, "/new", http.StatusNoContent)
	if got := getChat(t, e.port); got.SessionID != nil || len(got.Messages) != 0 {
		t.Fatalf("chat still open: %+v", got)
	}
	waitingNull(t, e, waitingBody(planItem))
}

func TestChatWaitingRoundTrip(t *testing.T) {
	e := newChatEnv(t)
	notifyWaiting(t, e, waitingBody(planItem))
	data, _, err := openStore(t, e.ws).Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newChatEnv(t)
	if _, err := openStore(t, dst.ws).Import(t.Context(), data); err != nil {
		t.Fatal(err)
	}
	if waitingState(t, e) != waitingState(t, dst) {
		t.Fatal("import changed waiting state")
	}
	waitingNull(t, dst, waitingBody(planItem))
}

func rejectWaiting(t *testing.T, e *chatEnvT, body string, status int, reason string) {
	t.Helper()
	before := waitingState(t, e)
	if code, out := apiPost(t, e.port, waitingPath, body); code != status || !strings.Contains(out, reason) {
		t.Errorf("waiting = %d %.200s, want %d %s", code, out, status, reason)
	}
	if waitingState(t, e) != before {
		t.Fatal("refused request changed state")
	}
}

func TestChatWaitingReplyConflict(t *testing.T) {
	e := newChatEnv(t)
	notifyWaiting(t, e, waitingBody(planItem))
	c := e.send(t, 0, "質問")
	rejectWaiting(t, e, waitingBody(doneItem), 409, CodeConflict)
	waitingNull(t, e, waitingBody(planItem))
	c.reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	notifyWaiting(t, e, waitingBody(doneItem))
}

func TestChatWaitingPendingAddition(t *testing.T) {
	e := newChatEnv(t)
	notifyWaiting(t, e, waitingBody(planItem))
	s := openStore(t, e.ws)
	ctx := t.Context()
	turn, err := s.PostChatMessageWithEngine(ctx, "質問", nil, nil, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddChatAddition(ctx, "追加", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, core.ChatStateDone, nil, nil); err != nil {
		t.Fatal(err)
	}
	rejectWaiting(t, e, waitingBody(doneItem), 409, CodeConflict)
}

func TestChatWaitingEmptyWhileReplying(t *testing.T) {
	e := newChatEnv(t)
	waitingNull(t, e, waitingBody())
	notifyWaiting(t, e, waitingBody(planItem, doneItem))
	e.send(t, 0, "質問")
	waitingNull(t, e, waitingBody(planItem))
	waitingNull(t, e, waitingBody())
	if rows := coretest.QueryRows(t, e.ws, "SELECT * FROM chat_waiting_notified"); len(rows) != 0 {
		t.Fatal(rows)
	}
}

func TestChatWaitingLimits(t *testing.T) {
	e := newChatEnv(t)
	notifyWaiting(t, e, waitingBody(planItem))
	items := make([]string, 201)
	for i := range items {
		items[i] = strings.Replace(doneItem, `"b"`, fmt.Sprintf(`"%d"`, i), 1)
	}
	rejectWaiting(t, e, waitingBody(items...), 400, CodeValidationFailed)
	rejectWaiting(t, e, waitingBody(append(items[:200], items[0])...), 400, CodeValidationFailed)
	for _, key := range []string{"key", "kind_label", "challenge_id", "challenge_title"} {
		t.Run(key, func(t *testing.T) {
			var item map[string]string
			if err := json.Unmarshal([]byte(doneItem), &item); err != nil {
				t.Fatal(err)
			}
			item[key] = strings.Repeat("字", 501)
			raw, _ := json.Marshal(item)
			rejectWaiting(t, e, waitingBody(string(raw)), 400, CodeValidationFailed)
		})
	}
}

func TestChatWaitingMaximum(t *testing.T) {
	e := newChatEnv(t)
	var items []string
	s := strings.Repeat("字", 500)
	for i := range 200 {
		items = append(items, fmt.Sprintf(`{"key":%q,"kind_label":%q,"challenge_id":%q,"challenge_title":%q}`, string(rune('一'+i))+strings.Repeat("字", 499), s, s, s))
	}
	notifyWaiting(t, e, waitingBody(items...))
	if rows := coretest.QueryRows(t, e.ws, "SELECT waiting_key FROM chat_waiting_notified"); len(rows) != 200 {
		t.Fatal(len(rows))
	}
}

func TestChatWaitingInvalid(t *testing.T) {
	e := newChatEnv(t)
	notifyWaiting(t, e, waitingBody(planItem))
	for name, body := range map[string]string{
		"repeatedField": `{"waiting":[1],"waiting":[]}`,
		"wrongType":     waitingBody(strings.Replace(doneItem, `"C-2"`, "12", 1)),
		"nullItem":      waitingBody("null"),
		"object":        `{"waiting":{}}`,
		"null":          `{"waiting":null}`,
		"false":         `{"returned":false,"waiting":null}`,
		"missing":       `{"returned":true}`,
		"unknown":       `{"waiting":[],"other":1}`,
		"case":          `{"Waiting":[]}`,
		"returned":      `{"waiting":[],"returned":null}`,
		"string":        `{"waiting":[],"returned":"true"}`,
		"extra":         waitingBody() + "{}", "bytes": waitingBody() + strings.Repeat(" ", 5<<20),
		"key":       waitingBody(strings.Replace(doneItem, `"b"`, `""`, 1)),
		"label":     waitingBody(strings.Replace(doneItem, "完了の承認", "", 1)),
		"duplicate": waitingBody(doneItem, strings.Replace(doneItem, "完了の承認", " ", 1)),
		"kind":      waitingBody(strings.Replace(doneItem, `"key"`, `"kind":"x","key"`, 1)),
		"absent":    waitingBody(strings.Replace(doneItem, `,"challenge_title":"集計"`, "", 1)),
		"wrongCase": waitingBody(strings.Replace(doneItem, "challenge_title", "CHALLENGE_TITLE", 1)),
	} {
		t.Run(name, func(t *testing.T) { rejectWaiting(t, e, body, 400, CodeValidationFailed) })
	}
}

func TestChatWaitingGuards(t *testing.T) {
	e := newChatEnv(t)
	notifyWaiting(t, e, waitingBody(planItem))
	token, _ := fetchToken(t, e.port)
	before := waitingState(t, e)
	for _, test := range []string{"csrf", "host", "origin"} {
		req, err := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", e.port, waitingPath), strings.NewReader(waitingBody(doneItem)))
		if err != nil {
			t.Fatal(err)
		}
		if test != "csrf" {
			req.AddCookie(&http.Cookie{Name: fmt.Sprintf("flywheel_csrf_%d", e.port), Value: token})
			req.Header.Set(CSRFHeader, token)
		}
		if test == "host" {
			req.Host = "other.invalid"
		}
		if test == "origin" {
			req.Header.Set("Origin", "https://other.invalid")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != 403 || !strings.Contains(string(body), CodeForbiddenOrigin) || waitingState(t, e) != before {
			t.Fatalf("%s: %d %s", test, res.StatusCode, body)
		}
	}
}

func TestChatWaitingAgentScope(t *testing.T) {
	ws, other := initWorkspace(t), initWorkspace(t)
	_, port := startChatServer(t, nil, eventsConfig{}, core.FleetWorkspace{Name: "w", Path: ws}, core.FleetWorkspace{Name: "other", Path: other})
	for _, name := range []string{"w", "other", "unknown"} {
		code, out := apiPost(t, port, "/api/v1/workspaces/"+name+"/chat/waiting", waitingBody(planItem))
		if name == "unknown" {
			if code != 404 {
				t.Fatalf("%s: %d %s", name, code, out)
			}
		} else if code != 200 || !strings.Contains(out, "計画の承認") {
			t.Fatalf("%s: %d %s", name, code, out)
		}
	}
	for _, dir := range []string{ws, other} {
		if n := chatCount(t, dir, "messages"); n != 1 {
			t.Fatalf("messages = %d", n)
		}
	}
}

func TestChatWaitingRequiresDeclaration(t *testing.T) {
	e := newChatEnv(t)
	notifyWaiting(t, e, waitingBody(planItem))
	if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "agent.json"), []byte(`{"chat_tools":"restricted"}`), 0644); err != nil {
		t.Fatal(err)
	}
	code, _ := sendChat(t, e.port, "質問")
	rejectWaiting(t, e, waitingBody(doneItem), code, CodeConfigInvalid)
}

const returnedEmpty = `{"returned":true,"waiting":[]}`

func seedChatPending(t *testing.T, e *chatEnvT) int64 {
	t.Helper()
	coretest.InsertChallenge(t, e.ws, "対象の課題")
	cycle := coretest.InsertCycle(t, e.ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	coretest.SeedProvisionalDecision(t, e.ws, cycle, 1, "proceed", `["どこで？","いつ？"]`, "東京で明日", "2026-01-01T00:00:01.000Z")
	return cycle
}

const decisionsLink = "[任せた判断](#/a/w/decisions)"

// AC-d1933995: 文は見てほしいものの件数・一覧へのリンク・急ぎではないことだけ。問い・決めたこと・根拠・ID・記録だけのものの件数は出ない。実行エンジンは起動しない。
func TestChatWaitingReturnedCountAndLinkOnly(t *testing.T) {
	e := newChatEnv(t)
	cycle := seedChatPending(t, e)
	coretest.Exec(t, e.ws, `UPDATE provisional_decision SET basis='[{"path":"docs/a.md","locator":"第3節"}]'`)
	coretest.SeedProvisionalDecision(t, e.ws, cycle, 1, "answer", `["誰が？"]`, "担当者", "2026-01-01T00:00:02.000Z")
	// 記録だけのもの（件数にも文にも入らない）
	coretest.SeedProvisionalDecision(t, e.ws, cycle, 1, "answer", `["記録だけの問い"]`, "記録だけの決定", "2026-01-01T00:00:03.000Z")
	coretest.Exec(t, e.ws, `UPDATE provisional_decision SET review_class='record_only' WHERE id=3`)
	m := notifyWaiting(t, e, returnedEmpty)
	want := "代わりに決めたことが 2 件あります。急ぎではないので、時間のあるときに" + decisionsLink + "で確かめてください。"
	if m.Body != want {
		t.Fatalf("body %q, want %q", m.Body, want)
	}
	if e.inv.starts() != 0 {
		t.Fatalf("starts %d", e.inv.starts())
	}
}

// AC-63c9968a, AC-936ff392, AC-81eed44e
func TestChatWaitingReturnedNoPending(t *testing.T) {
	e := newChatEnv(t)
	waitingNull(t, e, returnedEmpty)
	seedChatPending(t, e)
	coretest.Exec(t, e.ws, `UPDATE provisional_decision SET status='confirmed', confirmed_at=recorded_at, confirmed_route='cli', confirmed_method='verified'`)
	waitingNull(t, e, returnedEmpty)
}

// AC-fcae829d, AC-9b9e5a90
func TestChatWaitingReturnedCombined(t *testing.T) {
	e := newChatEnv(t)
	seedChatPending(t, e)
	body := `{"returned":true,"waiting":[` + planItem + `]}`
	m := notifyWaiting(t, e, body)
	if !strings.Contains(m.Body, decisionsLink) || !strings.Contains(m.Body, "計画の承認") || strings.Contains(m.Body, "PD-1") {
		t.Fatal(m.Body)
	}
	if rows := coretest.QueryRows(t, e.ws, "SELECT message_id FROM chat_provisional_prompt"); !reflect.DeepEqual(rows, [][]any{{m.ID}}) {
		t.Fatal(rows)
	}
	waitingNull(t, e, body)
	m = notifyWaiting(t, e, `{"returned":true,"waiting":[`+planItem+","+doneItem+`]}`)
	if strings.Contains(m.Body, decisionsLink) || !strings.Contains(m.Body, "完了の承認") {
		t.Fatal(m.Body)
	}
	waitingNull(t, e, returnedEmpty)
}

// AC-9bba77a4, AC-bee28573, AC-022a85fe, AC-25f45c29
func TestChatWaitingReturnedNullSnapshot(t *testing.T) {
	e := newChatEnv(t)
	seedChatPending(t, e)
	waitingNull(t, e, waitingBody())
	m := notifyWaiting(t, e, waitingBody(planItem))
	if strings.Contains(m.Body, decisionsLink) || !strings.Contains(m.Body, "計画の承認") {
		t.Fatal(m.Body)
	}
	before := coretest.DumpTables(t, e.ws, "chat_waiting_notified")
	m = notifyWaiting(t, e, `{"returned":true,"waiting":null}`)
	if !strings.Contains(m.Body, decisionsLink) || coretest.DumpTables(t, e.ws, "chat_waiting_notified") != before {
		t.Fatal(m.Body)
	}
}

// AC-c7bb254c, AC-3248ae2d
func TestChatWaitingReturnedAfterOwnerOrNewSession(t *testing.T) {
	e := newChatEnv(t)
	seedChatPending(t, e)
	check := func() {
		t.Helper()
		if m := notifyWaiting(t, e, returnedEmpty); !strings.Contains(m.Body, decisionsLink) {
			t.Fatal(m.Body)
		}
		waitingNull(t, e, returnedEmpty)
	}
	check()
	e.send(t, 0, "後で").reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	check()
	e.post(t, "/new", http.StatusNoContent)
	check()
}

// AC-3582ccfa
func TestChatWaitingReturnedReplyConflict(t *testing.T) {
	e := newChatEnv(t)
	seedChatPending(t, e)
	notifyWaiting(t, e, waitingBody(planItem))
	c := e.send(t, 0, "質問")
	rejectWaiting(t, e, returnedEmpty, 409, CodeConflict)
	c.reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	notifyWaiting(t, e, returnedEmpty)
}
