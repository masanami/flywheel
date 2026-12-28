package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

// 頼まれた提案と振り返りも、準備の間に全体か、その仕事だけが止められたら起動しない。再開すると、同じ実行の続きとして起動する。
func TestPauseDuringPreparationHoldsRequestedAdvice(t *testing.T) {
	for _, action := range []string{"propose", "retrospect"} {
		for _, how := range []string{"この仕事を止める", "全体を止める", "別の仕事を止める"} {
			t.Run(action+"/"+how, func(t *testing.T) {
				dir := newModelDir(t)
				check(t, os.MkdirAll(dir, 0o700))
				e := newModelEngine(t, dir, true)
				own, other := domain.Request{Status: domain.Adopted, Title: "対象"}, domain.Request{Status: domain.Adopted, Title: "別"}
				check(t, e.Store.Write(func(t *store.Tx) error {
					if err := t.SetSettings(domain.Settings{Revision: 1, Mode: "auto", Method: "demo", Branch: "main"}); err != nil {
						return err
					}
					if err := store.Insert(t, &own); err != nil {
						return err
					}
					return store.Insert(t, &other)
				}))
				w := newService(e.Store)
				r, err := w.Do(work.Action{Action: action, ID: own.ID})
				check(t, err)
				target := map[string]string{"この仕事を止める": own.ID, "別の仕事を止める": other.ID}[how]
				load := func() *view {
					t.Helper()
					v, err := e.load(r.ID)
					check(t, err)
					return v
				}
				launch := func(during func()) {
					t.Helper()
					prepared := false
					check(t, e.launch(context.Background(), load(), job{role: domain.RoleAdvise, slot: "ai", agent: &domain.Agent{Harness: "demo"}, prepare: func(context.Context, *domain.Attempt) error {
						prepared = true
						during()
						return nil
					}, ai: func(*domain.Attempt) (aiCall, error) {
						return aiCall{prompt: "提案する", workDir: dir, access: "read"}, nil
					}}))
					if !prepared {
						t.Fatal("準備まで進んでいない")
					}
				}
				started := func(a domain.Attempt) bool {
					_, err := os.Stat(e.path("attempts", a.ID, "spec.json"))
					return err == nil
				}
				launch(func() {
					_, err := w.Do(work.Action{Action: "pause", ID: target})
					check(t, err)
				})
				v := load()
				if len(v.attempts) != 1 {
					t.Fatalf("試行 = %+v", v.attempts)
				}
				if how == "別の仕事を止める" {
					if !started(v.attempts[0]) {
						t.Error("別の仕事の停止で、起動しなかった")
					}
					return
				}
				if a := v.attempts[0]; started(a) || a.Status != domain.AttemptCancelled || !a.NeverRan() {
					t.Fatalf("止めた後の試行 = %+v 起動 %v", a, started(a))
				}
				if held, err := e.hold(v); err != nil || !held || load().run.Status != domain.Paused {
					t.Fatalf("停止の表示 = %v %v %+v", held, err, load().run)
				}
				_, err = w.Do(work.Action{Action: "resume", ID: target})
				check(t, err)
				if held, err := e.hold(load()); err != nil || !held || load().run.Status != domain.Running {
					t.Fatalf("再開 = %v %v %+v", held, err, load().run)
				}
				launch(func() {})
				if v = load(); len(v.attempts) != 2 || !started(v.attempts[1]) {
					t.Errorf("再開した後の試行 = %+v", v.attempts)
				}
			})
		}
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

// documentReady は、業務知識への記録を頼み、SV の答えが出たところまで進めた engine。
func documentReady(t *testing.T, exclusions string) (*Engine, *work.Service, *view, domain.Attempt) {
	t.Helper()
	dir := newModelDir(t)
	check(t, os.MkdirAll(dir, 0o700))
	e := newModelEngine(t, dir, true)
	check(t, e.Store.Write(func(t *store.Tx) error {
		return t.SetSettings(domain.Settings{Revision: 1, Mode: "auto", Method: "demo", Branch: "main"})
	}))
	w := newService(e.Store)
	base, err := w.Do(work.Action{Action: "delegate", Title: "仕事", Exclusions: &exclusions})
	check(t, err)
	r, err := w.Do(work.Action{Action: "order", Kind: "request", TargetID: base.RequestID, Confirmed: true, Checked: &exclusions, Order: &domain.Draft{Kind: domain.OrderDocument, Title: "決定", Body: "10 を許可", Reason: "案内と合わせる", Place: domain.PlaceKnowledge}})
	check(t, err)
	v, err := e.load(r.RunID)
	check(t, err)
	return e, w, v, domain.Attempt{Output: json.RawMessage(`{"summary":"","personal":[],"basis":[],"unconfirmed":[]}`)}
}

func (e *Engine) lastReport(t *testing.T) (m domain.Message) {
	t.Helper()
	check(t, e.Store.Read(func(t *store.Tx) error {
		all, err := store.List[domain.Message](t)
		for _, x := range all {
			if x.Report != nil {
				m = x
			}
		}
		return err
	}))
	return m
}

func (e *Engine) noKnowledge(t *testing.T) {
	t.Helper()
	if files, err := os.ReadDir(e.path("knowledge", "decisions")); err == nil && len(files) > 0 {
		t.Errorf("書かれた業務知識 = %v", files)
	}
}

// SV が答えた後、結果を取り込む直前に止められたら書かない。再開すれば書く。
func TestStopBeforeApplyWritesNothing(t *testing.T) {
	for name, one := range map[string]bool{"全体": false, "この仕事": true} {
		t.Run(name, func(t *testing.T) {
			e, w, v, a := documentReady(t, "")
			id := ""
			if one {
				id = v.req.ID
			}
			_, err := w.Do(work.Action{Action: "pause", ID: id})
			check(t, err)
			check(t, e.apply(v, a))
			e.noKnowledge(t)
			if now, err := e.load(v.run.ID); err != nil || !now.run.Active() || e.lastReport(t).Report != nil {
				t.Errorf("停止中の実行 = %v %+v", err, now.run)
			}
			_, err = w.Do(work.Action{Action: "resume", ID: id})
			check(t, err)
			check(t, e.apply(v, a))
			if m := e.lastReport(t); m.Report == nil || m.Report.Status != domain.Done {
				t.Errorf("再開した後 = %+v", m)
			}
		})
	}
}

// 確かめた除外事項のままなら書く。依頼の後に変わっていたら、書かずに確かめ直してもらう。
func TestChangedExclusionsStopTheKnowledge(t *testing.T) {
	for next, done := range map[string]bool{"料金には触れない": true, "": true, "境界の決定は残さない": false} {
		e, w, v, a := documentReady(t, "料金には触れない")
		_, err := w.Do(work.Action{Action: "scope", ID: v.req.ID, Exclusions: &next})
		check(t, err)
		check(t, e.apply(v, a))
		if m := e.lastReport(t); (m.Report.Status == domain.Done) != done || !done && !strings.Contains(m.Text, "除外事項") {
			t.Errorf("%q: %+v %+v", next, m, m.Report)
		}
		if !done {
			e.noKnowledge(t)
		}
	}
}

// 置き場がワークスペースの外を指していれば、書かずに終える。中を指すリンクには書く。
func TestKnowledgeStaysInTheWorkspace(t *testing.T) {
	for name, c := range map[string]struct {
		link    string
		outside bool
	}{"knowledge が外": {"knowledge", true}, "decisions が外": {"knowledge/decisions", true}, "knowledge が中の別の場所": {"knowledge", false}} {
		t.Run(name, func(t *testing.T) {
			e, _, v, a := documentReady(t, "")
			to := e.path("notes")
			if c.outside {
				to = t.TempDir()
			}
			check(t, os.MkdirAll(to, 0o700))
			check(t, os.MkdirAll(filepath.Dir(e.path(c.link)), 0o700))
			check(t, os.Symlink(to, e.path(c.link)))
			check(t, e.apply(v, a))
			var files []string
			check(t, filepath.WalkDir(to, func(p string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					files = append(files, p)
				}
				return err
			}))
			m := e.lastReport(t)
			if c.outside && (len(files) != 0 || m.Report.Status != domain.Failed || !strings.Contains(m.Text, "ワークスペースの外")) || !c.outside && (len(files) != 1 || m.Report.Status != domain.Done) {
				t.Errorf("%v %+v %+v", files, m, m.Report)
			}
		})
	}
	// 記録の名前が外へのリンクでも、たどって書かない。
	e, _, v, a := documentReady(t, "")
	secret := filepath.Join(t.TempDir(), "outside.md")
	check(t, os.WriteFile(secret, []byte("外の文書"), 0o600))
	check(t, os.MkdirAll(e.path("knowledge", "decisions"), 0o700))
	check(t, os.Symlink(secret, e.path("knowledge", "decisions", time.UnixMilli(v.run.StartedAt).Format("2006-01-02")+"-"+v.run.ID+".md")))
	check(t, e.apply(v, a))
	if b, err := os.ReadFile(secret); err != nil || string(b) != "外の文書" || !strings.HasSuffix(e.lastReport(t).Report.File, "-2.md") {
		t.Errorf("外の文書 = %q %v %+v", b, err, e.lastReport(t).Report)
	}
}

// 記録が長くなっても、いちばん新しい依頼の結果は必ず相談の AI に渡る。省いたことも示す。
func TestLongTalksKeepTheNewestResults(t *testing.T) {
	dir := newModelDir(t)
	check(t, os.MkdirAll(dir, 0o700))
	e := newModelEngine(t, dir, true)
	var q domain.Message
	say := func(n int, size int) string {
		var out string
		check(t, e.Store.Write(func(t *store.Tx) (err error) {
			m := domain.Message{Role: "user", ConversationID: "M-1", Order: &domain.Order{Draft: domain.Draft{Kind: domain.OrderResearch, Title: fmt.Sprintf("調査%d番", n)}, RunID: "E-1"}}
			if err := store.Insert(t, &m); err != nil {
				return err
			}
			q = m
			if err := work.Tell(t, m, fmt.Sprintf("結果%d番", n), domain.Report{Status: domain.Done, Basis: []string{fmt.Sprintf("根拠%d番 ", n) + strings.Repeat("長", size)}, Unconfirmed: []string{fmt.Sprintf("未確認%d番", n)}}); err != nil {
				return err
			}
			out, err = orders(t, q)
			return err
		}))
		return out
	}
	if out := say(1, 100); strings.Contains(out, "載せていません") || !strings.Contains(out, "調査1番") {
		t.Errorf("短い記録 = %s", out)
	}
	var out string
	for n := 2; n <= 90; n++ {
		out = say(n, 160)
		for _, want := range []string{"調査", "結果", "根拠", "未確認"} {
			if !strings.Contains(out, fmt.Sprintf("%s%d番", want, n)) {
				t.Fatalf("%d 件目の%sが渡らない", n, want)
			}
		}
	}
	if strings.Contains(out, "結果1番") || !strings.Contains(out, "載せていません") || len(out) > 31_000 || strings.Index(out, "結果89番") > strings.Index(out, "結果90番") {
		t.Errorf("省いた記録（%d バイト）= %s", len(out), clip(out, 500))
	}
}
