package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 試行の担当に見せない場所。元の課題の完成版、ほかの試行、ほかの版の資料を含み、自分の作業場所と題材は含まない。
func TestTrialCannotSeeOthers(t *testing.T) {
	for _, nested := range []bool{false, true} { // 保存先が、リポジトリの中にあることもある
		root := t.TempDir()
		repo := filepath.Join(root, "app")
		dir := filepath.Join(root, "ws")
		if nested {
			dir = filepath.Join(repo, "local", "ws")
		}
		for _, p := range []string{"work/E-1/repo", "bench/B-1-T1/repo", "bench/B-1-T2/repo", "suites/mine", "suites/other", "refs/knowledge/v1", "refs/knowledge/v2", "refs/extra/v1", "knowledge", "methods", "cache/ai"} {
			check(t, os.MkdirAll(filepath.Join(dir, p), 0o700))
		}
		check(t, os.MkdirAll(filepath.Join(repo, ".git"), 0o700))
		check(t, os.WriteFile(filepath.Join(repo, "solution.py"), nil, 0o600))
		e := &Engine{Dir: dir, Repo: gitx.Repo{Source: repo}}
		v := &view{run: domain.Run{ID: "B-1-T1", Kind: domain.KindTrial, Refs: []domain.Ref{{Name: "knowledge", Version: "v1", Source: filepath.Join(dir, "knowledge")}}}}
		v.bench.Subject.Suite.Hash = "mine"
		sees := func(role, p string) bool {
			p, _ = filepath.EvalSymlinks(p)
			return !slices.ContainsFunc(e.hidden(v, role), func(h string) bool {
				if real, err := filepath.EvalSymlinks(h); err == nil {
					h = real
				}
				return p == h || strings.HasPrefix(p, h+string(filepath.Separator))
			})
		}
		for _, role := range []string{domain.RoleDevelop, domain.RoleReview, domain.RoleGrade} {
			for _, p := range []string{"work/E-1/repo", "bench/B-1-T2/repo", "suites/other", "refs/knowledge/v2", "refs/extra", "knowledge", "methods", "cache/ai"} {
				if sees(role, filepath.Join(dir, p)) {
					t.Errorf("%v %s が %s を読める", nested, role, p)
				}
			}
			for _, p := range []string{".git", "solution.py"} {
				if sees(role, filepath.Join(repo, p)) {
					t.Errorf("%v %s が元のリポジトリの %s を読める", nested, role, p)
				}
			}
			for _, p := range []string{"bench/B-1-T1/repo", "refs/knowledge/v1"} {
				if !sees(role, filepath.Join(dir, p)) {
					t.Errorf("%v %s が自分の %s を読めない", nested, role, p)
				}
			}
			if sees(role, filepath.Join(dir, "suites/mine")) != (role != domain.RoleDevelop) {
				t.Errorf("%v %s の受入テストの見え方が違う", nested, role)
			}
		}
		v.run.Kind = domain.KindDevelop
		if e.hidden(v, domain.RoleDevelop) != nil {
			t.Error("通常の仕事の見え方が変わった")
		}
	}
}

// 読み取りを制限できないハーネスでは、見せない場所の名前が出力に残った試行を見分ける。
func TestLeakIsNoticed(t *testing.T) {
	dir := t.TempDir()
	req := harness.Request{Dir: dir, Hidden: []string{"/ws/work", "/ws/bench/B-1-T2"}}
	e := &Engine{}
	for text, want := range map[string]string{"cat /ws/bench/B-1-T1/repo/a": "", "cat /ws/work/E-1/repo/a": "/ws/work"} {
		check(t, os.WriteFile(filepath.Join(dir, "0.out"), []byte(text), 0o600))
		if got, err := e.leaked(req, "codex"); err != nil || got != want {
			t.Errorf("%q = %q %v", text, got, err)
		}
		if got, _ := e.leaked(req, "demo"); got != "" {
			t.Errorf("制限できる代役で %q", got)
		}
	}
}

func adopting(t *testing.T) *bench {
	b := newBench(t, false, domain.Settings{Method: "demo"})
	check(t, os.MkdirAll(filepath.Join(b.Dir, "knowledge"), 0o700))
	return b
}

func (b *bench) propose(c domain.Change) string {
	b.t.Helper()
	m := domain.Message{Kind: "improve", Role: "ai", Text: "案"}
	check(b.t, b.Store.Write(func(t *store.Tx) error {
		got, why, err := b.attachChange(t, m, &c)
		if err == nil && got == nil {
			b.t.Fatalf("案が使えない: %s", why)
		}
		m.Change = got
		if err != nil {
			return err
		}
		return store.Insert(t, &m)
	}))
	return m.ID
}

// 業務知識の置き場が保存先の外を指していても、外には書かず、何も消さない。
func TestChangeStaysInside(t *testing.T) {
	b, out := adopting(t), t.TempDir()
	secret := filepath.Join(out, "a.md")
	id := b.propose(domain.Change{Path: "knowledge/team/a.md", Body: "案", Reason: "理由"})
	check(t, os.WriteFile(secret, []byte("外の文書"), 0o600))
	check(t, os.Symlink(out, filepath.Join(b.Dir, "knowledge", "team")))
	if _, err := b.DecideChange("", id, true); err == nil {
		t.Error("外を指す場所への変更を受けた")
	}
	if got, _ := os.ReadFile(secret); string(got) != "外の文書" {
		t.Errorf("外の文書 = %q", got)
	}
	if left, _ := os.ReadDir(out); len(left) != 1 {
		t.Errorf("外に残したもの = %v", left)
	}
}

// 業務知識の案から個人情報を除き、会話の写しは受けない。
func TestChangeKeepsPeopleOut(t *testing.T) {
	b := adopting(t)
	check(t, b.Store.Write(func(tx *store.Tx) error {
		m := domain.Message{Kind: "improve", Role: "ai"}
		c, note, err := b.attachChange(tx, m, &domain.Change{Path: "knowledge/a.md", Body: "連絡は someone@example.com へ", Reason: "理由"})
		if err != nil || c == nil || strings.Contains(c.Body, "someone@") || note == "" {
			t.Errorf("案 = %+v %q %v", c, note, err)
		}
		return nil
	}))
}

// 壊れた設定になる案は、方法のファイルを変えない。終わっていない仕事が使う方法は整理しない。
func TestChangeKeepsMethodsUsable(t *testing.T) {
	b := adopting(t)
	for _, n := range []string{"demo", "other"} {
		check(t, os.MkdirAll(filepath.Join(b.Dir, "methods", n), 0o700))
		for _, f := range []string{"develop.md", "accept.md", "review.md", "advise.md"} {
			check(t, os.WriteFile(filepath.Join(b.Dir, "methods", n, f), []byte("指示\n"), 0o600))
		}
		check(t, os.WriteFile(filepath.Join(b.Dir, "methods", n, "method.yaml"), []byte("name: "+n+"\ntitle: "+n+"\ndevelop: {harness: demo, model: a}\naccept: {harness: demo, model: a}\nreview: {harness: demo, model: b}\nadvise: {harness: demo, model: a}\nrework: 1\n"), 0o600))
	}
	path := filepath.Join(b.Dir, "methods", "other", "method.yaml")
	before, _ := os.ReadFile(path)
	id := b.propose(domain.Change{Path: "methods/other/method.yaml", Body: strings.Replace(string(before), "model: b", "model: a", 1), Reason: "開発とレビューを同じにする"})
	if _, err := b.DecideChange("", id, true); err == nil {
		t.Error("独立したレビューの無い方法を受けた")
	}
	if now, _ := os.ReadFile(path); string(now) != string(before) {
		t.Errorf("設定 = %s", now)
	}
	id = b.propose(domain.Change{Path: "methods/other", Remove: true, Reason: "使っていない"})
	set := func(method string) {
		check(t, b.Store.Write(func(tx *store.Tx) error {
			is, err := store.List[domain.Issue](tx)
			check(t, err)
			is[0].Method = method
			return store.Update(tx, &is[0])
		}))
	}
	set("other")
	if _, err := b.DecideChange("", id, true); err == nil || !strings.Contains(err.Error(), "終わっていない課題") {
		t.Errorf("使用中の方法の整理 = %v", err)
	}
	set("")
	if _, err := b.DecideChange("", id, true); err != nil {
		t.Error(err)
	}
}

// 上限に達した利用制限があれば、試行の処理は起動しない。
func TestTrialObeysUsageLimit(t *testing.T) {
	b := newBench(t, false, domain.Settings{})
	m := domain.Method{Version: "m-1", Name: "m", Develop: domain.Agent{Harness: "claude", Model: "a"}, Review: domain.Agent{Harness: "codex", Model: "b"}}
	bn := domain.Bench{Status: domain.BenchRunning, TokenLimit: 100, Each: 1, Methods: []domain.BenchMethod{{Version: "m-1"}, {Version: "m-2"}}}
	check(t, b.Store.Write(func(tx *store.Tx) error {
		if err := store.Insert(tx, &m); err != nil {
			return err
		}
		if err := store.Insert(tx, &bn); err != nil {
			return err
		}
		if err := startTrial(tx, bn, domain.Slot{N: 1, Version: "m-1"}); err != nil {
			return err
		}
		if err := startTrial(tx, bn, domain.Slot{N: 1, Version: "m-1"}); err == nil {
			t.Error("同じ試行を 2 度始めた")
		}
		return store.Insert(tx, &domain.Attempt{RunID: "B-1-T1", Role: domain.RoleDevelop, Status: domain.AttemptOK, Usage: &domain.Usage{Input: 200}})
	}))
	v, err := b.load("B-1-T1")
	check(t, err)
	if why, limit := v.trialLaunch(); why == "" || !limit {
		t.Errorf("上限の後 = %q %v", why, limit)
	}
	check(t, b.limitBench(v, "上限"))
	check(t, b.Store.Read(func(tx *store.Tx) error {
		now, err := store.Get[domain.Bench](tx, bn.ID)
		if err != nil || now.Status != domain.BenchStopped {
			t.Errorf("ベンチマーク = %+v %v", now, err)
		}
		r, err := store.Get[domain.Run](tx, "B-1-T1")
		if err != nil || r.Outcome() != domain.TrialStopped {
			t.Errorf("試行 = %+v %v", r, err)
		}
		return nil
	}))
	svc := &work.Service{Store: b.Store}
	if _, err := svc.Do(work.Action{Action: "bench-start", ID: bn.ID}); err == nil {
		t.Error("止めたベンチマークを再開した")
	}
	if n, err := resource.New(filepath.Join(b.Dir, "fleet")).Limit("ai"); err != nil || n < 1 {
		t.Errorf("枠 = %d %v", n, err)
	}
}
