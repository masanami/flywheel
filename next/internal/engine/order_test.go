package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 依頼を読んでから起動を確定するまでに止められたら、始めない。止めた結果の後に、記録も起動もしない。
func TestStoppedInquiryIsNotRevived(t *testing.T) {
	for _, d := range []domain.Draft{{Kind: domain.OrderResearch, Title: "境界を調べる", Body: "場所"}, {Kind: domain.OrderDocument, Title: "決定", Body: "10 を許可", Reason: "案内と合わせる", Place: domain.PlaceKnowledge}} {
		dir := newModelDir(t)
		check(t, os.MkdirAll(dir, 0o700))
		e := newModelEngine(t, dir, true)
		check(t, e.Store.Write(func(t *store.Tx) error {
			return t.SetSettings(domain.Settings{Revision: 1, Mode: "auto", Method: "demo", Branch: "main"})
		}))
		w := newService(e.Store)
		r, err := w.Do(work.Action{Action: "order", New: true, Order: &d})
		check(t, err)
		v, err := e.load(r.RunID)
		check(t, err)
		_, err = w.Do(work.Action{Action: "stop-order", ID: r.RunID})
		check(t, err)
		check(t, e.launch(context.Background(), v, job{role: domain.RoleAdvise, slot: "ai", prepare: func(context.Context, *domain.Attempt) error {
			t.Error("止めた後に準備した")
			return nil
		}}))
		if v, err = e.load(r.RunID); err != nil || v.run.Status != domain.Cancelled || len(v.attempts) != 0 {
			t.Errorf("%s: %v %+v %+v", d.Kind, err, v.run, v.attempts)
		}
	}
}

// 試行を記録した後でも、準備の間に止めたり休止したりしたら AI を起動しない。使用量の分からない処理として残さず、再開すれば始められる。
func TestStopDuringPreparationStartsNoAI(t *testing.T) {
	const stop, pause, scope = "この依頼を止める", "全体を休止する", "範囲を変える"
	for _, how := range []string{"そのまま", stop, pause, scope} {
		t.Run(how, func(t *testing.T) {
			dir := newModelDir(t)
			check(t, os.MkdirAll(dir, 0o700))
			e := newModelEngine(t, dir, true)
			check(t, e.Store.Write(func(t *store.Tx) error {
				return t.SetSettings(domain.Settings{Revision: 1, Mode: "auto", Method: "demo", Branch: "main"})
			}))
			w := newService(e.Store)
			var id string
			if how == scope { // 委譲の版を持つ、開発の実行で確かめる
				check(t, e.Store.Write(func(t *store.Tx) error {
					q := domain.Request{Status: domain.Adopted, Delegation: &domain.Delegation{Version: 1, TokenLimit: 100}}
					if err := store.Insert(t, &q); err != nil {
						return err
					}
					i := domain.Issue{RequestID: q.ID, Status: domain.Running}
					if err := store.Insert(t, &i); err != nil {
						return err
					}
					run := domain.Run{Kind: domain.KindDevelop, RequestID: q.ID, IssueID: i.ID, Status: domain.Running, Delegation: 1}
					if err := store.Insert(t, &run); err != nil {
						return err
					}
					id, i.RunID = run.ID, run.ID
					return store.Update(t, &i)
				}))
			} else {
				r, err := w.Do(work.Action{Action: "order", New: true, Order: &domain.Draft{Kind: domain.OrderResearch, Title: "境界を調べる", Body: "場所"}})
				check(t, err)
				id = r.RunID
			}
			v, err := e.load(id)
			check(t, err)
			prepared := false
			check(t, e.launch(context.Background(), v, job{role: domain.RoleAdvise, slot: "ai", agent: &domain.Agent{Harness: "demo"}, prepare: func(context.Context, *domain.Attempt) error {
				prepared = true
				var err error
				switch how {
				case stop:
					_, err = w.Do(work.Action{Action: "stop-order", ID: id})
				case pause:
					_, err = w.Do(work.Action{Action: "pause"})
				case scope:
					ask := true
					_, err = w.Do(work.Action{Action: "scope", ID: v.req.ID, Ask: &ask})
				}
				return err
			}, ai: func(*domain.Attempt) (aiCall, error) {
				return aiCall{prompt: "調べる", workDir: dir, access: "read"}, nil
			}}))
			v, err = e.load(id)
			check(t, err)
			if !prepared || len(v.attempts) != 1 {
				t.Fatalf("準備 %v 試行 %+v", prepared, v.attempts)
			}
			a := v.attempts[0]
			_, err = os.Stat(e.path("attempts", a.ID, "spec.json"))
			if started := err == nil; started != (how == "そのまま") {
				t.Errorf("起動 = %v", started)
			}
			if how == "そのまま" {
				return
			}
			if a.Status != domain.AttemptCancelled || !a.NeverRan() || a.SessionID != "" || a.StopAt == 0 {
				t.Errorf("止めた試行 = %+v", a)
			}
			if how == pause {
				_, err = w.Do(work.Action{Action: "resume"})
				check(t, err)
				if v, err = e.load(id); err != nil || !v.startable(0) {
					t.Errorf("再開しても始められない: %v %+v", err, v.run)
				}
			}
		})
	}
}

// SV が挙げた名前は、書き方が違っても除いてから残す。見つからなければ何も書かず、書き直しを頼む。
func TestKnowledgeIsNotWrittenWithUnfoundNames(t *testing.T) {
	for found, done := range map[string]bool{"山本太郎": true, "山元太郎": false} {
		dir := newModelDir(t)
		check(t, os.MkdirAll(dir, 0o700))
		e := newModelEngine(t, dir, true)
		w := newService(e.Store)
		r, err := w.Do(work.Action{Action: "order", New: true, Text: "決定\n山本 太郎の案", Order: &domain.Draft{Kind: domain.OrderDocument, Title: "決定", Body: "山本 太郎の案で 10 を許可", Reason: "案内と合わせる", Place: domain.PlaceKnowledge}})
		check(t, err)
		v, err := e.load(r.RunID)
		check(t, err)
		out, err := json.Marshal(map[string]any{"summary": "山本 太郎の案です", "personal": []string{found}, "basis": []string{}, "unconfirmed": []string{"山本 太郎の了解"}})
		check(t, err)
		var text string
		check(t, e.Store.Write(func(t *store.Tx) (err error) {
			text, err = e.concludeOrder(t, v, domain.Attempt{Output: out})
			return err
		}))
		files, err := os.ReadDir(e.path("knowledge", "decisions"))
		if done {
			check(t, err)
			b, err := os.ReadFile(e.path("knowledge", "decisions", files[0].Name()))
			check(t, err)
			var ms []domain.Message
			check(t, e.Store.Read(func(t *store.Tx) (err error) { ms, err = store.List[domain.Message](t); return err }))
			all, err := json.Marshal(ms)
			check(t, err)
			if strings.Contains(string(b)+text+string(all), "太郎") || !strings.Contains(string(b), "10 を許可") {
				t.Errorf("名前が残った: %s\n%s\n%s", b, text, all)
			}
		} else if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(text, "書き直し") || !strings.Contains(text, found) {
			t.Errorf("見つからない名前 = %q %v %v", text, files, err)
		}
	}
}

// 業務知識は、同じ名前の別の文書を置き換えない。同じ記録のやり直しでは増えない。
func TestKnowledgeIsNeverReplaced(t *testing.T) {
	e := &Engine{Dir: t.TempDir()}
	d := domain.Draft{Title: "決定", Body: "10 を許可", Reason: "案内と合わせる"}
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local)
	r := domain.Run{ID: "E-1", StartedAt: at.UnixMilli()}
	put(t, e.path("knowledge", "decisions", "2026-01-02-E-1.md"), "引き継いだ文書")
	for range 2 {
		name, err := e.writeKnowledge(d, r)
		check(t, err)
		b, err := os.ReadFile(e.path("knowledge", name))
		check(t, err)
		if name != "decisions/2026-01-02-E-1-2.md" || !strings.Contains(string(b), "10 を許可") {
			t.Errorf("%s = %s", name, b)
		}
	}
	old, err := os.ReadFile(e.path("knowledge", "decisions", "2026-01-02-E-1.md"))
	check(t, err)
	if all, err := os.ReadDir(e.path("knowledge", "decisions")); err != nil || len(all) != 2 || string(old) != "引き継いだ文書" {
		t.Errorf("残った文書 = %v %v %s", all, err, old)
	}
}
