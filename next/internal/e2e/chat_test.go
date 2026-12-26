package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/engine"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/view"
)

// 会話の試験は、実際の CLI と同じ入出力をする代役で、起動の回数・再開先・発言の回数を外から数える。

type chat struct {
	view.Chat
	engine.ChatState
}

func (a *app) chats() []chat {
	a.t.Helper()
	code, b := a.call("GET", "/api/state", nil, nil)
	if code != 200 {
		a.t.Fatalf("state → %d %s", code, b)
	}
	var s struct{ Conversations []chat }
	must(a.t, json.Unmarshal(b, &s))
	return s.Conversations
}

func (a *app) chat(id string) chat {
	a.t.Helper()
	for _, c := range a.chats() {
		if c.ID == id {
			return c
		}
	}
	a.t.Fatalf("会話 %s がない", id)
	return chat{}
}

func (a *app) waitChat(what, id string, ok func(chat) bool) chat {
	a.t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		c := a.chat(id)
		if ok(c) {
			return c
		}
		if time.Now().After(end) {
			a.t.Fatalf("待っても起きない: %s %+v", what, c)
		}
	}
}

type spoken struct{ ID, ConversationID string }

func (a *app) say(body h) spoken {
	a.t.Helper()
	body["action"] = "consult"
	code, b := a.call("POST", "/api/action", body, nil)
	if code != 200 {
		a.t.Fatalf("%v → %d %s", body, code, b)
	}
	var r spoken
	must(a.t, json.Unmarshal(b, &r))
	return r
}

// heard は、発言の応答が決まるのを待ち、発言とその後の応答を返す。
func (a *app) heard(id string) (said, reply domain.Message) {
	a.t.Helper()
	s := a.until(id+" への応答", func(s state) bool {
		i := slices.IndexFunc(s.Messages, func(m domain.Message) bool { return m.ID == id })
		return i >= 0 && s.Messages[i].Status != "pending"
	})
	for _, m := range s.Messages {
		if m.ID == id {
			said = m
		} else if said.ID != "" && m.Role == "ai" && m.ConversationID == said.ConversationID {
			reply = m
		}
	}
	return
}

// talk は発言して、応答を待つ。
func (a *app) talk(body h) (spoken, domain.Message) {
	a.t.Helper()
	r := a.say(body)
	said, reply := a.heard(r.ID)
	if said.Status != "answered" {
		a.t.Fatalf("応答が無い: %+v", said)
	}
	return r, reply
}

type talked struct {
	CLI, Event, Resume, Session, Text, Prompt, Cwd, Model string
	PID                                                   int
	Config                                                map[string]any
	Env                                                   []string
}

func stubs(t *testing.T) (string, []string) {
	t.Helper()
	bin := t.TempDir()
	stub, err := os.ReadFile("testdata/stub-ai")
	must(t, err)
	for _, n := range []string{"claude", "codex"} {
		must(t, os.WriteFile(filepath.Join(bin, n), stub, 0o755))
	}
	return bin, []string{"--claude", filepath.Join(bin, "claude"), "--codex", filepath.Join(bin, "codex")}
}

func talks(t *testing.T, bin, event string) []talked {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(bin, "talks.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	var out []talked
	for l := range bytes.Lines(b[:bytes.LastIndexByte(b, '\n')+1]) { // 書いている途中の行は、まだ数えない
		var x talked
		must(t, json.Unmarshal(l, &x))
		if x.Event == event {
			out = append(out, x)
		}
	}
	return out
}

// advisor は、相談の担当を cli にする。
func (a *app) advisor(cli string) {
	a.t.Helper()
	a.do(h{"action": "method", "id": "standard", "advise": h{"harness": cli, "model": "model-" + cli, "minutes": 20}})
}

func eachCLI(t *testing.T, fn func(t *testing.T, cli string)) {
	for _, cli := range []string{"claude", "codex"} {
		t.Run(cli, func(t *testing.T) { t.Parallel(); fn(t, cli) })
	}
}

// 会話 A の冒頭の条件は、直近 12 件の外へ出ても、画面と管理側を開き直しても、同じ会話で使える。会話 B と別のワークスペースには混ざらない。
func TestConversationsKeepTheirPremise(t *testing.T) {
	t.Parallel()
	eachCLI(t, func(t *testing.T, cli string) {
		bin, args := stubs(t)
		a := start(t, args...)
		a.advisor(cli)
		first, _ := a.talk(h{"text": "条件は青"})
		for i := range 13 {
			if i == 6 {
				a.kill() // 突然終わっても、会話のプロセスは続く
				a.serve()
			}
			a.talk(h{"conversationId": first.ConversationID, "text": fmt.Sprintf("発言 %d", i)})
		}
		other, reply := a.talk(h{"new": true, "text": "条件は赤"})
		if other.ConversationID == first.ConversationID || reply.Text != "条件: 条件は赤 / 発言 1 件" {
			t.Errorf("会話 B = %+v %q", other, reply.Text)
		}
		_, reply = a.talk(h{"conversationId": first.ConversationID, "text": "条件は？"})
		if reply.Text != "条件: 条件は青 / 発言 15 件" {
			t.Errorf("会話 A の応答 = %q", reply.Text)
		}
		launches, says := talks(t, bin, "launch"), talks(t, bin, "say")
		for _, e := range launches[0].Env {
			if !strings.HasPrefix(e, "GH_") && (strings.Contains(e, "TOKEN") || strings.Contains(e, "SECRET")) {
				t.Errorf("会話のプロセスに渡した環境変数 %s", e)
			}
		}
		if len(launches) != 2 || len(says) != 16 || launches[0].Session == launches[1].Session {
			t.Fatalf("起動 %d 回、発言 %d 回", len(launches), len(says))
		}
		// 続きの発言に、前のやり取りや変わらない記録を重ねない。
		if last := says[len(says)-1]; last.PID != says[0].PID || last.Prompt != "## 利用者の相談\n\n条件は？" || !strings.Contains(says[0].Prompt, "読むだけ") {
			t.Errorf("続きの依頼 = %q", last.Prompt)
		}
		for _, s := range says {
			if strings.Contains(s.Prompt, "青") && s.Session != launches[0].Session || strings.Contains(s.Prompt, "赤") && s.Session != launches[1].Session {
				t.Errorf("別の会話に混ざった: %+v", s)
			}
		}
		if l := a.chats(); len(l) != 2 || l[0].ID != first.ConversationID || l[0].Title != "条件は青" || l[0].Count != 30 || l[0].SessionID != launches[0].Session || l[0].Launches != 1 || !l[0].Alive {
			t.Errorf("一覧 = %+v", l)
		}

		b := start(t, args...)
		b.advisor(cli)
		_, reply = b.talk(h{"text": "別の場所"})
		if ls := talks(t, bin, "launch"); reply.Text != "条件: 別の場所 / 発言 1 件" || len(ls) != 3 || ls[2].Resume != "" || ls[2].Cwd == ls[0].Cwd {
			t.Errorf("別のワークスペース = %q %+v", reply.Text, ls)
		}
	})
}

// 休止は応答の終わりから計り、応答中と質問への答えを待つ間は数えない。休止の後は同じ識別子で続ける。
func TestIdleConversationsSleepAndResume(t *testing.T) {
	t.Parallel()
	eachCLI(t, func(t *testing.T, cli string) {
		bin, args := stubs(t)
		a := start(t, append(args, "--chat-idle", "1500ms")...)
		a.advisor(cli)
		first, _ := a.talk(h{"text": "条件は青"})
		id := first.ConversationID
		for i := range 3 { // 合計では休止の時間を超えるが、応答のたびに計り直す
			time.Sleep(800 * time.Millisecond)
			a.talk(h{"conversationId": id, "text": fmt.Sprint(i)})
		}
		a.talk(h{"conversationId": id, "text": "[[遅い]]"})
		asked := a.say(h{"conversationId": id, "text": "[[確認]]"})
		c := a.waitChat("質問", id, func(c chat) bool { return c.Ask != nil })
		time.Sleep(2500 * time.Millisecond)
		if c = a.chat(id); !c.Alive || c.Ask == nil || c.Launches != 1 {
			t.Fatalf("質問の間に休止した: %+v", c)
		}
		answer := h{"action": "consult-answer", "conversationId": id, "id": c.Ask.ID, "answers": h{c.Ask.Questions[0].Key: "乙"}}
		a.refused(h{"action": "consult-answer", "conversationId": id, "id": "other", "answers": h{}}, 409)
		a.refused(h{"action": "consult-answer", "conversationId": id, "id": c.Ask.ID, "answers": h{}}, 400)
		a.do(answer)
		a.refused(answer, 409)
		if _, reply := a.heard(asked.ID); reply.Text != "条件: 条件は青 / 発言 6 件 / 答え 乙" {
			t.Errorf("質問の後の応答 = %q", reply.Text)
		}
		if n := len(talks(t, bin, "launch")); n != 1 {
			t.Fatalf("起動 %d 回", n)
		}
		a.waitChat("休止", id, func(c chat) bool { return !c.Alive })
		if n := len(talks(t, bin, "exit")); n != 1 {
			t.Errorf("プロセスの終わり %d 回", n)
		}
		_, reply := a.talk(h{"conversationId": id, "text": "続き"})
		ls := talks(t, bin, "launch")
		if reply.Text != "条件: 条件は青 / 発言 7 件" || len(ls) != 2 || ls[1].Resume != ls[0].Session || ls[1].Cwd != ls[0].Cwd || a.chat(id).SessionID != ls[0].Session {
			t.Errorf("再開 = %q %+v", reply.Text, ls)
		}
		// 使用量は発言ごとに分け、休止をまたいでも二重に数えない。
		s := a.state()
		if n := s.Home.TotalUsage; n.Calls != 7 || n.Tokens == nil || *n.Tokens != map[string]int64{"claude": 124 * 7, "codex": 180 * 7}[cli] {
			t.Errorf("使用量 = %+v", n)
		}
		if len(s.Requests)+len(s.Issues)+len(s.Decisions) != 0 {
			t.Error("相談だけで仕事が始まった")
		}
	})
}

// 続きを開けないときは知らせ、新しい会話へ黙ってつながない。同じ発言は二重に実行しない。
func TestLostConversationIsNotReplaced(t *testing.T) {
	t.Parallel()
	eachCLI(t, func(t *testing.T, cli string) {
		bin, args := stubs(t)
		a := start(t, append(args, "--chat-idle", "300ms")...)
		a.advisor(cli)
		first, _ := a.talk(h{"text": "条件は青"})
		id := first.ConversationID
		session := a.waitChat("休止", id, func(c chat) bool { return !c.Alive }).SessionID
		file := filepath.Join(bin, "sessions", session+".json")
		kept, err := os.ReadFile(file)
		must(t, err)
		must(t, os.Remove(file))
		said, _ := a.heard(a.say(h{"conversationId": id, "text": "続き"}).ID)
		if said.Status != "failed" || said.Cause != domain.CauseSession || !strings.Contains(said.Reason, "新しい会話") {
			t.Fatalf("再開できない発言 = %+v", said)
		}
		time.Sleep(500 * time.Millisecond)
		ls := talks(t, bin, "launch")
		if c := a.chat(id); c.Lost == "" || c.SessionID != session || len(ls) != 2 || ls[1].Resume != session || len(talks(t, bin, "say")) != 1 {
			t.Errorf("失った会話 = %+v 起動 %+v", c, ls)
		}
		redo, reply := a.talk(h{"new": true, "text": "続き"})
		if redo.ConversationID == id || reply.Text != "条件: 続き / 発言 1 件" {
			t.Errorf("やり直し = %+v %q", redo, reply.Text)
		}
		// 会話が戻れば、元の会話も同じ識別子で続けられる。
		must(t, os.WriteFile(file, kept, 0o600))
		if _, reply = a.talk(h{"conversationId": id, "text": "戻った"}); reply.Text != "条件: 条件は青 / 発言 2 件" || a.chat(id).Lost != "" {
			t.Errorf("戻った会話 = %q", reply.Text)
		}
	})
}

// patch は、再開の情報の一部だけを書き換える。
func patch(change h) func(dir string) error {
	return func(dir string) error {
		file, now := filepath.Join(dir, "session.json"), h{}
		b, err := os.ReadFile(file)
		if err = errors.Join(err, json.Unmarshal(b, &now)); err != nil {
			return err
		}
		maps.Copy(now, change)
		b, err = json.Marshal(now)
		return errors.Join(err, os.WriteFile(file, b, 0o600))
	}
}

// 応答の後すぐに話せば、ほかの会話が枠を使っていて待たされても、同じプロセスで続ける。
func TestConversationWaitingForSlotStaysAwake(t *testing.T) {
	t.Parallel()
	bin, args := stubs(t)
	a := start(t, append(args, "--chat-idle", "1500ms")...)
	a.do(h{"action": "slots", "slots": map[string]int{"chat": 1}})
	one, _ := a.talk(h{"text": "条件は青"})
	busy := a.say(h{"new": true, "text": "[[遅い]] 別の会話"})
	a.until("枠", func(state) bool { return len(talks(t, bin, "say")) == 2 })
	next := a.say(h{"conversationId": one.ConversationID, "text": "続き"})
	if c := a.waitChat("待つ理由", one.ConversationID, func(c chat) bool { return c.Wait != "" }); !c.Alive {
		t.Errorf("待つ会話 = %+v", c)
	}
	a.heard(busy.ID)
	if _, reply := a.heard(next.ID); reply.Text != "条件: 条件は青 / 発言 2 件" || a.chat(one.ConversationID).Launches != 1 {
		t.Errorf("続き = %q %+v", reply.Text, a.chat(one.ConversationID))
	}
}

// 実行ファイルは、これまでどおり相対パスでも指定できる。
func TestConversationWithRelativeHarness(t *testing.T) {
	t.Parallel()
	eachCLI(t, func(t *testing.T, cli string) {
		bin, _ := stubs(t)
		wd, err := os.Getwd()
		must(t, err)
		rel, err := filepath.Rel(wd, bin)
		must(t, err)
		a := start(t, "--claude", filepath.Join(rel, "claude"), "--codex", filepath.Join(rel, "codex"))
		a.advisor(cli)
		if _, reply := a.talk(h{"text": "条件は青"}); reply.Text != "条件: 条件は青 / 発言 1 件" {
			t.Errorf("応答 = %q", reply.Text)
		}
	})
}

// 続けるための情報がこちら側で失われたときも、知らせる。ハーネスに会話が残っていても、別の会話を黙って始めない。
func TestConversationWithoutItsRecordIsNotReplaced(t *testing.T) {
	t.Parallel()
	eachCLI(t, func(t *testing.T, cli string) {
		bin, args := stubs(t)
		a := start(t, append(args, "--chat-idle", "300ms")...)
		a.advisor(cli)
		b, _ := a.talk(h{"text": "条件は赤"})
		other := a.waitChat("休止", b.ConversationID, func(c chat) bool { return !c.Alive })
		for i, damage := range []func(dir string) error{
			func(dir string) error { return os.Remove(filepath.Join(dir, "session.json")) },
			os.RemoveAll,
			func(dir string) error { return os.WriteFile(filepath.Join(dir, "session.json"), []byte("{"), 0o600) },
			func(dir string) error { return os.WriteFile(filepath.Join(dir, "session.json"), []byte("{}"), 0o600) },
			// 一部だけが欠けた・違う・別の会話のものと入れ替わった情報
			patch(h{"methodVersion": ""}), patch(h{"methodVersion": "none"}), patch(h{"method": "crosscheck"}), patch(h{"model": ""}), patch(h{"harness": "demo"}), patch(h{"sessionId": ""}), patch(h{"conversation": "M-9"}),
			func(dir string) error { return patch(h{"sessionId": other.SessionID})(dir) },
			func(dir string) error {
				b, err := os.ReadFile(filepath.Join(a.dir, "chats", other.ID, "session.json"))
				return errors.Join(err, os.WriteFile(filepath.Join(dir, "session.json"), b, 0o600))
			},
		} {
			first, _ := a.talk(h{"new": true, "text": "条件は青"})
			id := first.ConversationID
			a.waitChat("休止", id, func(c chat) bool { return !c.Alive })
			must(t, damage(filepath.Join(a.dir, "chats", id)))
			before := len(talks(t, bin, "launch"))
			for range 2 { // 知らせた後に重ねて話しても、始めない
				said, _ := a.heard(a.say(h{"conversationId": id, "text": "条件は？"}).ID)
				if said.Status != "failed" || said.Cause != domain.CauseSession {
					t.Fatalf("%d: 情報を失った会話 = %+v", i, said)
				}
			}
			if c := a.chat(id); c.Lost == "" || len(talks(t, bin, "launch")) != before {
				t.Errorf("%d: 起動した、または一覧に出ない: %+v", i, c)
			}
			if redo, reply := a.talk(h{"new": true, "text": "条件は？"}); redo.ConversationID == id || reply.Text != "条件: 条件は？ / 発言 1 件" {
				t.Errorf("%d: やり直し = %+v %q", i, redo, reply.Text)
			}
		}
	})
}

// 前の質問への答えを送り直しても、後の質問の答えにはならない。ハーネスは質問の ID を使い回す。
func TestConversationAnswersAreNotReused(t *testing.T) {
	t.Parallel()
	eachCLI(t, func(t *testing.T, cli string) {
		_, args := stubs(t)
		a := start(t, args...)
		a.advisor(cli)
		first := a.say(h{"text": "[[確認]]"})
		id := first.ConversationID
		one := a.waitChat("質問", id, func(c chat) bool { return c.Ask != nil }).Ask
		answer := h{"action": "consult-answer", "key": "k1", "conversationId": id, "id": one.ID, "answers": h{one.Questions[0].Key: "甲"}}
		a.do(answer)
		a.heard(first.ID)
		second := a.say(h{"conversationId": id, "text": "[[確認]] 2"})
		two := a.waitChat("次の質問", id, func(c chat) bool { return c.Ask != nil }).Ask
		if two.ID == one.ID {
			t.Fatal("質問の ID を使い回した")
		}
		if r := a.do(answer); !r.Already { // 同じ操作の再送
			t.Errorf("再送 = %+v", r)
		}
		a.refused(h{"action": "consult-answer", "conversationId": id, "id": one.ID, "answers": h{one.Questions[0].Key: "甲"}}, 409)
		a.refused(h{"action": "consult-answer", "key": "k1", "conversationId": id, "id": two.ID, "answers": h{two.Questions[0].Key: "甲"}}, 409)
		time.Sleep(300 * time.Millisecond)
		if c := a.chat(id); c.Ask == nil || c.Ask.ID != two.ID {
			t.Fatalf("前の答えで進んだ: %+v", c)
		}
		a.do(h{"action": "consult-answer", "conversationId": id, "id": two.ID, "answers": h{two.Questions[0].Key: "乙"}})
		if _, reply := a.heard(second.ID); !strings.HasSuffix(reply.Text, "/ 答え 乙") {
			t.Errorf("応答 = %q", reply.Text)
		}
	})
}

// 会話を分ける前の版が 1 回ごとの依頼で始めた相談は、入れ替えた後でも、その形のまま応答を受け取る。
func TestOldConsultationInFlightIsCollected(t *testing.T) {
	t.Parallel()
	bin, args := stubs(t)
	a := start(t, args...)
	a.talk(h{"kind": "improve", "text": "方法を記録する"})
	var dir string
	a.edit(func(tx *store.Tx) error {
		runs, err := store.List[domain.Run](tx)
		if err != nil {
			return err
		}
		m := domain.Message{Role: "user", Text: "前の版の相談", Status: "pending", At: tx.Now()}
		if err := store.Insert(tx, &m); err != nil {
			return err
		}
		r := domain.Run{Kind: domain.KindConsult, Status: domain.Running, Stage: domain.RoleAdvise, MessageID: m.ID, Method: runs[0].Method, MethodVersion: runs[0].MethodVersion, Base: runs[0].Base, StartedAt: tx.Now()}
		if err := store.Insert(tx, &r); err != nil {
			return err
		}
		x := domain.Attempt{RunID: r.ID, Role: domain.RoleAdvise, Try: 1, Status: domain.AttemptLive, Harness: "claude", Model: "m", SessionID: "old", Revision: r.Base, StartedAt: tx.Now()}
		if err := store.Insert(tx, &x); err != nil {
			return err
		}
		dir = filepath.Join(a.dir, "attempts", x.ID)
		res, err := json.Marshal(attempt.Result{Status: "exited", Commands: []attempt.CommandResult{{Label: "claude"}}, StartedAt: time.Now(), EndedAt: time.Now()})
		return errors.Join(err, os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "spec.json"), []byte("{}"), 0o600),
			os.WriteFile(filepath.Join(dir, "0.out"), []byte(`{"type":"result","subtype":"success","session_id":"old","structured_output":{"reply":"前の版の応答","draft":{"title":"下書き","body":"本文"}}}`), 0o600),
			os.WriteFile(filepath.Join(dir, "result.json"), res, 0o600))
	})
	s := a.until("前の版の応答", func(s state) bool { return len(s.Messages) == 4 && s.Messages[2].Status != "pending" })
	if m := s.Messages[3]; s.Messages[2].Status != "answered" || m.Text != "前の版の応答" || m.Draft == nil || m.Draft.Title != "下書き" {
		t.Errorf("回収した相談 = %+v", s.Messages[2:])
	}
	if n := len(talks(t, bin, "say")); n != 1 || len(s.Requests) != 0 {
		t.Errorf("発言をやり直した: %d 回", n)
	}
}

// 応答の途中でハーネスが終わっても、届いた発言を送り直さない。次の発言は同じ会話の続きになる。
func TestCrashedReplyIsNotRepeated(t *testing.T) {
	t.Parallel()
	eachCLI(t, func(t *testing.T, cli string) {
		bin, args := stubs(t)
		a := start(t, args...)
		a.advisor(cli)
		first, _ := a.talk(h{"text": "条件は青"})
		id := first.ConversationID
		said, _ := a.heard(a.say(h{"conversationId": id, "text": "[[落ちる]]"}).ID)
		if said.Status != "failed" || said.Cause != domain.CauseUnsure {
			t.Fatalf("途中で終わった発言 = %+v", said)
		}
		time.Sleep(time.Second)
		if n := len(talks(t, bin, "say")); n != 2 {
			t.Fatalf("発言 %d 回", n)
		}
		_, reply := a.talk(h{"conversationId": id, "text": "続き"})
		if ls := talks(t, bin, "launch"); reply.Text != "条件: 条件は青 / 発言 3 件" || len(ls) != 2 || ls[1].Resume != ls[0].Session {
			t.Errorf("続き = %q %+v", reply.Text, ls)
		}
	})
}

// 応答の途中で管理側が突然終わっても、応答を受け取り直し、発言は 1 度だけ実行する。静かに終わるときは、応答の後で休止する。
func TestReplySurvivesServer(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]func(*app){
		"突然": func(a *app) { a.kill() },
		"合図": func(a *app) { must(a.t, a.cmd.Process.Signal(os.Interrupt)); _ = a.cmd.Wait(); a.cmd = nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bin, args := stubs(t)
			a := start(t, args...)
			r := a.say(h{"text": "[[遅い]] 条件は青"})
			a.until("発言", func(state) bool { return len(talks(t, bin, "say")) == 1 })
			// 重ねて話しても、前の応答の後に順に届く。
			next := a.say(h{"conversationId": r.ConversationID, "text": "次"})
			stop(a)
			if name == "合図" {
				for end := time.Now().Add(15 * time.Second); len(talks(t, bin, "exit")) == 0; time.Sleep(50 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("応答の後に休止しない")
					}
				}
			}
			a.serve()
			if said, _ := a.heard(r.ID); said.Status != "answered" {
				t.Errorf("応答 = %+v", said)
			}
			if _, reply := a.heard(next.ID); reply.Text != "条件: [[遅い]] 条件は青 / 発言 2 件" || len(talks(t, bin, "say")) != 2 {
				t.Errorf("次の応答 = %q", reply.Text)
			}
		})
	}
}

// 質問のほかの確認は断り、相談でできることを増やさない。枠は応答の間だけ使い、休んでいる会話や質問の間は空ける。
func TestConversationPermissionsAndSlots(t *testing.T) {
	t.Parallel()
	bin, args := stubs(t)
	a := start(t, args...)
	a.do(h{"action": "slots", "slots": map[string]int{"chat": 1}})
	one, reply := a.talk(h{"text": "[[許可]]"})
	if !strings.HasSuffix(reply.Text, "/ 許可 deny") {
		t.Errorf("許可の確認 = %q", reply.Text)
	}
	asked := a.say(h{"conversationId": one.ConversationID, "text": "[[確認]]"})
	c := a.waitChat("質問", one.ConversationID, func(c chat) bool { return c.Ask != nil })
	two, _ := a.talk(h{"new": true, "text": "別の会話"}) // 枠が 1 本でも、休んでいる会話に止められない
	a.do(h{"action": "consult-answer", "conversationId": one.ConversationID, "id": c.Ask.ID})
	if _, reply := a.heard(asked.ID); !strings.HasSuffix(reply.Text, "/ 答え なし") {
		t.Errorf("答えずに続けた応答 = %q", reply.Text)
	}
	slow, other := a.say(h{"conversationId": one.ConversationID, "text": "[[遅い]]"}), a.say(h{"conversationId": two.ConversationID, "text": "[[遅い]] 同時"})
	a.until("枠", func(s state) bool { return len(talks(t, bin, "say")) >= 4 })
	time.Sleep(time.Second)
	if n := len(talks(t, bin, "say")); n != 4 {
		t.Errorf("枠を超えて %d 件目の発言が動いた", n)
	}
	a.heard(slow.ID)
	a.heard(other.ID)
	if n := len(talks(t, bin, "say")); n != 5 {
		t.Errorf("発言 %d 回", n)
	}
	// 届いたか分からずに送り直しても、同じ操作は 1 度だけ効く。
	again := h{"key": "k1", "conversationId": one.ConversationID, "text": "一度だけ"}
	x, _ := a.talk(again)
	if y := a.say(again); y != x || len(talks(t, bin, "say")) != 6 {
		t.Errorf("送り直し = %+v %+v", x, y)
	}
	a.refused(h{"action": "consult", "conversationId": one.ConversationID, "kind": "improve", "text": "x"}, 409)
	a.refused(h{"action": "consult", "conversationId": "M-999", "text": "x"}, 404)
	a.refused(h{"action": "consult", "conversationId": one.ConversationID, "new": true, "text": "x"}, 400)
}

// 仕事や判断からの相談は、その記録を添えて話題ごとに続く。変わった記録だけを伝え直し、相談では始まらない。
func TestConversationsAboutWork(t *testing.T) {
	t.Parallel()
	bin, args := stubs(t)
	a := start(t, args...)
	r := a.do(fix(h{"ask": true, "title": "境界値を直す"}))
	d := a.until("判断", func(s state) bool { return s.open(domain.AskStart) != nil }).open(domain.AskStart)
	on, _ := a.talk(h{"kind": "decision", "targetId": d.ID, "text": "承認する。始めて"})
	a.talk(h{"kind": "decision", "targetId": d.ID, "text": "続き"})
	req, _ := a.talk(h{"kind": "request", "targetId": r.RequestID, "text": "この仕事は？"})
	says := talks(t, bin, "say")
	if len(says) != 3 || !strings.Contains(says[0].Prompt, d.Question) || !strings.Contains(says[0].Prompt, "境界値を直す") || says[1].Session != says[0].Session || strings.Contains(says[1].Prompt, d.Question) || says[2].Session == says[0].Session {
		t.Fatalf("話題 = %+v", says)
	}
	if s := a.state(); s.open(domain.AskStart) == nil || len(s.runs(r.IssueID)) != 0 || req.ConversationID == on.ConversationID {
		t.Fatal("相談で仕事が動いた")
	}
	a.do(h{"action": "answer", "id": d.ID, "answer": "reject"})
	a.talk(h{"conversationId": on.ConversationID, "text": "見送った"})
	if says = talks(t, bin, "say"); !strings.Contains(says[3].Prompt, "変わりました") || !strings.Contains(says[3].Prompt, "取り下げ") || says[3].Session != says[0].Session {
		t.Errorf("変わった記録 = %q", says[3].Prompt)
	}
	// リポジトリが進んだら、同じ場所・同じプロセスのまま新しい版を読める。
	must(t, os.WriteFile(filepath.Join(a.repo, "NEW.md"), []byte("new\n"), 0o644))
	git(t, a.repo, "add", ".")
	git(t, a.repo, "commit", "-qm", "next")
	head := git(t, a.repo, "rev-parse", "HEAD")
	a.talk(h{"conversationId": on.ConversationID, "text": "最新は？"})
	last := talks(t, bin, "say")[4]
	if st, err := os.Stat(filepath.Join(last.Cwd, "NEW.md")); err != nil || st.Mode().Perm()&0o222 != 0 || !strings.Contains(last.Prompt, head) || last.PID != says[0].PID {
		t.Errorf("新しい版 = %v %+v", err, last)
	}
}

// 前の版で残した相談は消さず、読み返せる。続けるときは、そのやり取りを引き継いだ新しい会話にする。
func TestOldConsultationsAreKept(t *testing.T) {
	t.Parallel()
	bin, args := stubs(t)
	a := start(t, args...)
	a.edit(func(tx *store.Tx) error {
		q := domain.Message{Role: "user", Text: "昔の条件は緑", Status: "answered", At: tx.Now()}
		r := domain.Message{Role: "ai", Text: "分かりました", At: tx.Now()}
		if err := store.Insert(tx, &q); err != nil {
			return err
		}
		return store.Insert(tx, &r)
	})
	if l := a.chats(); len(l) != 1 || !l[0].Past || l[0].Count != 2 || l[0].ID != "past::" {
		t.Fatalf("一覧 = %+v", l)
	}
	next, _ := a.talk(h{"text": "続き"})
	a.talk(h{"conversationId": next.ConversationID, "text": "もう一つ"})
	a.talk(h{"new": true, "text": "新しい話"})
	says := talks(t, bin, "say")
	if !strings.Contains(says[0].Prompt, "昔の条件は緑") || strings.Contains(says[1].Prompt, "昔の条件") || strings.Contains(says[2].Prompt, "昔の条件") {
		t.Errorf("引き継ぎ = %+v", says)
	}
	if s := a.state(); s.Messages[0].Text != "昔の条件は緑" || s.Messages[0].ConversationID != "" || len(s.Messages) != 8 || len(a.chats()) != 3 {
		t.Errorf("前の相談が変わった: %+v", s.Messages)
	}
}

// 試験モードでも、質問と再開を含めて会話を続けられる。
func TestDemoConversation(t *testing.T) {
	t.Parallel()
	a := start(t, "--demo", "--chat-idle", "300ms")
	one, _ := a.talk(h{"text": "条件は青"})
	a.waitChat("休止", one.ConversationID, func(c chat) bool { return !c.Alive })
	r := a.say(h{"conversationId": one.ConversationID, "text": "直して [[確認]]"})
	c := a.waitChat("質問", one.ConversationID, func(c chat) bool { return c.Ask != nil })
	a.do(h{"action": "consult-answer", "conversationId": one.ConversationID, "id": c.Ask.ID, "answers": h{"tone": "早さ"}})
	_, reply := a.heard(r.ID)
	if !strings.Contains(reply.Text, "2 件") || !strings.Contains(reply.Text, "「条件は青」") || !strings.Contains(reply.Text, "答え: 早さ") || reply.Draft == nil {
		t.Errorf("応答 = %+v", reply)
	}
	if s := a.state(); len(s.Requests) != 0 {
		t.Error("下書きだけで仕事が始まった")
	}
}
