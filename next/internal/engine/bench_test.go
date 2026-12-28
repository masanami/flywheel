package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/work"
)

// 試行の担当に見せない場所。元の課題の完成版、ほかの試行、ほかの版の資料を含み、自分の作業場所と題材は含まない。
func TestTrialCannotSeeOthers(t *testing.T) {
	for _, nested := range []bool{false, true} { // 保存先が、リポジトリの中にあることもある
		root := filepath.Join(t.TempDir(), "ws[1]*") // パターンとして読むと、別の名前に当たる
		repo := filepath.Join(root, "app")
		dir := filepath.Join(root, "ws")
		if nested {
			dir = filepath.Join(repo, "local", "ws")
		}
		for _, p := range []string{"work/E-1/repo", "bench/B-1-T1/repo", "bench/B-1-T2/repo", "suites/mine", "suites/other", "refs/knowledge/v1", "refs/knowledge/v2", "refs/extra/v1", "knowledge", "methods", "cache/ai", "mirror.git", "old.git"} {
			check(t, os.MkdirAll(filepath.Join(dir, p), 0o700))
		}
		check(t, os.MkdirAll(filepath.Join(repo, ".git"), 0o700))
		check(t, os.WriteFile(filepath.Join(repo, "solution.py"), nil, 0o600))
		e := &Engine{Dir: dir, Git: &gitx.Git{Root: dir}, Repo: gitx.Repo{Source: repo}}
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
			for _, p := range []string{"work/E-1/repo", "bench/B-1-T2/repo", "suites/other", "refs/knowledge/v2", "refs/extra", "knowledge", "methods", "cache/ai", "mirror.git", "old.git"} {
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

// 試行の検査では試行の AI が書いたコードが動く。前の会話の記録とほかの試行を、検査からも読ませない。通常の仕事の検査の制限は変えない。
func TestTrialChecksCannotSeeTalks(t *testing.T) {
	root := t.TempDir()
	home, moved, dir := filepath.Join(root, "home"), filepath.Join(root, "moved"), filepath.Join(root, "ws")
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(moved, "claude"))
	t.Setenv("CODEX_HOME", filepath.Join(moved, "codex"))
	check(t, os.MkdirAll(filepath.Join(dir, "bench/B-1-T2/repo"), 0o700))
	e := &Engine{Dir: dir, Git: &gitx.Git{Root: dir}, Repo: gitx.Repo{Source: filepath.Join(root, "app")}}
	got := e.checkHidden("B-1-T1", "mine", nil)
	for _, p := range append(isolate.SecretPaths(dir), filepath.Join(home, ".claude/projects"), filepath.Join(home, ".codex/sessions"), filepath.Join(moved, "claude/projects"), filepath.Join(moved, "codex/sessions")) {
		if !slices.Contains(got, p) {
			t.Errorf("試行の検査が %s を読める: %v", p, got)
		}
	}
	if !slices.ContainsFunc(got, func(h string) bool { return isolate.Overlaps(h, filepath.Join(dir, "bench/B-1-T2/repo")) }) {
		t.Errorf("試行の検査がほかの試行を読める: %v", got)
	}
	usual := e.checkHidden("E-1", "mine", nil)
	if !slices.Equal(usual, isolate.SecretPaths(dir)) {
		t.Errorf("通常の仕事の検査の制限が変わった: %v", usual)
	}
	for _, p := range []string{filepath.Join(home, ".claude/.credentials.json"), filepath.Join(home, ".codex/auth.json"), filepath.Join(moved, "claude/.credentials.json"), filepath.Join(moved, "codex/auth.json")} {
		if !slices.Contains(got, p) || !slices.Contains(usual, p) {
			t.Errorf("検査が認証ファイル %s を読める: 試行 %v、通常 %v", p, got, usual)
		}
	}
}

// 読み取りを制限せずに動かした試行では、見せない場所の名前が出力に残った試行を見分ける。
func TestLeakIsNoticed(t *testing.T) {
	dir := t.TempDir()
	req := harness.Request{Dir: dir, Exposed: true, Hidden: []string{"/ws/work", "/ws/bench/B-1-T2"}}
	for text, want := range map[string]string{"cat /ws/bench/B-1-T1/repo/a": "", "cat /ws/work/E-1/repo/a": "/ws/work"} {
		check(t, os.WriteFile(filepath.Join(dir, "0.out"), []byte(text), 0o600))
		if got, err := leaked(req); err != nil || got != want {
			t.Errorf("%q = %q %v", text, got, err)
		}
		shut := req
		shut.Exposed = false
		if got, _ := leaked(shut); got != "" { // 塞いだ場所の名前は、断られた跡としても残る
			t.Errorf("塞いだ試行で %q", got)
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

// 保存先の中を指すリンクでも、業務知識の案で別のものを変えない。リンクは、案を示す前でも、採用までの間でも見つける。
func TestChangeRefusesLinks(t *testing.T) {
	b := adopting(t)
	target := filepath.Join(b.Dir, "methods", "demo", "develop.md")
	check(t, os.MkdirAll(filepath.Dir(target), 0o700))
	check(t, os.WriteFile(target, []byte("指示\n"), 0o600))
	team := filepath.Join(b.Dir, "knowledge", "team")
	check(t, os.MkdirAll(team, 0o700))
	check(t, os.WriteFile(filepath.Join(team, "develop.md"), []byte("指示\n"), 0o600))
	drop := b.propose(domain.Change{Path: "knowledge/team/develop.md", Remove: true, Reason: "使っていない"})
	edit := b.propose(domain.Change{Path: "knowledge/team/develop.md", Body: "書き換え", Reason: "理由"})
	check(t, os.RemoveAll(team))
	check(t, os.Symlink(filepath.Join("..", "methods", "demo"), team))
	check(t, os.Symlink(filepath.Join("..", "methods", "demo", "develop.md"), filepath.Join(b.Dir, "knowledge", "one.md")))
	for _, id := range []string{drop, edit} {
		if _, err := b.DecideChange("", id, true); err == nil || !strings.Contains(err.Error(), "リンク") {
			t.Errorf("採用 = %v", err)
		}
	}
	check(t, b.Store.Write(func(tx *store.Tx) error {
		for _, c := range []domain.Change{{Path: "knowledge/team/develop.md", Remove: true, Reason: "理由"}, {Path: "knowledge/team/new.md", Body: "案", Reason: "理由"}, {Path: "knowledge/one.md", Body: "案", Reason: "理由"}} {
			if got, why, err := b.attachChange(tx, domain.Message{Kind: "improve"}, &c); err != nil || got != nil || !strings.Contains(why, "リンク") {
				t.Errorf("%s = %+v %q %v", c.Path, got, why, err)
			}
		}
		return nil
	}))
	if got, _ := os.ReadFile(target); string(got) != "指示\n" {
		t.Errorf("開発方法の指示文 = %q", got)
	}
}

// 整理した方法の置き場がリンクなら、中を指すものも外を指すものも、何も動かさない。
func TestRetireRefusesLinks(t *testing.T) {
	for _, outside := range []bool{true, false} {
		dir := t.TempDir()
		methods, to := filepath.Join(dir, "methods"), t.TempDir()
		if !outside {
			to = filepath.Join(dir, "methods", "keep")
		}
		check(t, os.MkdirAll(filepath.Join(methods, "old"), 0o700))
		check(t, os.MkdirAll(filepath.Join(to, "old"), 0o700))
		check(t, os.Symlink(to, filepath.Join(methods, ".retired")))
		if err := method.Retire(methods, "old"); err == nil || !strings.Contains(err.Error(), "リンク") {
			t.Errorf("外 %v = %v", outside, err)
		}
		if left, _ := os.ReadDir(to); len(left) != 1 || left[0].Name() != "old" {
			t.Errorf("リンクの先 = %v", left)
		}
		if _, err := os.Stat(filepath.Join(methods, "old")); err != nil {
			t.Error(err)
		}
		check(t, os.Remove(filepath.Join(methods, ".retired")))
		for range 2 { // 前に整理したものは残す
			check(t, os.MkdirAll(filepath.Join(methods, "old"), 0o700))
			check(t, method.Retire(methods, "old"))
		}
		if kept, _ := os.ReadDir(filepath.Join(methods, ".retired")); len(kept) != 2 {
			t.Errorf("残したもの = %v", kept)
		}
	}
}

// 見せない場所を塞げない Codex は、利用者が受け入れるまで動かさない。塞げれば、そのまま塞いで動かす。
func TestTrialHoldsWhenReadsAreOpen(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	b := newBench(t, false, domain.Settings{})
	codex := filepath.Join(t.TempDir(), "codex")
	script := func(body string) { check(t, os.WriteFile(codex, []byte("#!/bin/sh\n"+body+"\n"), 0o700)) }
	b.Harness = map[string]harness.Config{"codex": {Enabled: true, Sandbox: true, Command: codex}}
	agent := domain.Agent{Harness: "codex", Model: "a"}
	m := domain.Method{Version: "m-1", Name: "m", Develop: agent, Review: domain.Agent{Harness: "codex", Model: "b"}, Advise: agent}
	script("echo refused >&2; exit 71")
	bn := domain.Bench{Status: domain.BenchReady, Each: 1, Methods: []domain.BenchMethod{{Version: "m-1"}, {Version: "m-2"}}, Open: b.openReads(t.Context(), agent, []domain.Method{m})}
	if len(bn.Open) != 1 || bn.Open[0].Harness != "codex" || !strings.Contains(bn.Open[0].Why, "refused") {
		t.Fatalf("塞げないもの = %+v", bn.Open)
	}
	check(t, b.Store.Write(func(tx *store.Tx) error { return errors.Join(store.Insert(tx, &m), store.Insert(tx, &bn)) }))
	svc := &work.Service{Store: b.Store}
	if _, err := svc.Do(work.Action{Action: "bench-start", ID: bn.ID}); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("受け入れずに開始 = %v", err)
	}
	set := func(open []domain.OpenRead, accepted []string) {
		check(t, b.Store.Write(func(tx *store.Tx) error {
			now, err := store.Get[domain.Bench](tx, bn.ID)
			check(t, err)
			now.Status, now.Open, now.Accepted = domain.BenchRunning, open, accepted
			return store.Update(tx, now)
		}))
	}
	set(nil, nil) // 作ったときは塞げたが、動かすときに塞げなくなった
	check(t, b.Store.Write(func(tx *store.Tx) error { return startTrial(tx, bn, domain.Slot{N: 1, Version: "m-1"}) }))
	launch := func(role string) (domain.Run, []domain.Attempt) {
		t.Helper()
		v, err := b.load("B-1-T1")
		check(t, err)
		check(t, b.launch(t.Context(), v, job{role: role, slot: "ai", agent: &agent, prepare: func(context.Context, *domain.Attempt) error { return nil }, ai: func(*domain.Attempt) (aiCall, error) {
			return aiCall{prompt: "依頼", workDir: b.Dir, access: "read"}, nil
		}}))
		v, err = b.load("B-1-T1")
		check(t, err)
		return v.run, v.attempts
	}
	if r, as := launch(domain.RoleDevelop); len(as) != 0 || !strings.Contains(r.Wait, "保留") || r.Waits[0].Kind != domain.WaitSetup {
		t.Fatalf("塞げないとき = %q %+v", r.Wait, as)
	}
	if got, err := svc.Do(work.Action{Action: "bench-start", ID: bn.ID}); err != nil || !got.Already {
		t.Errorf("受け入れない開始の送り直し = %+v %v", got, err)
	}
	if _, as := launch(domain.RoleDevelop); len(as) != 0 {
		t.Fatal("受け入れていないのに動かした")
	}
	_, err := svc.Do(work.Action{Action: "bench-start", ID: bn.ID, Exposed: true})
	check(t, err)
	argv := func(id string) string {
		b, _ := os.ReadFile(filepath.Join(b.Dir, "attempts", id, "spec.json"))
		return string(b)
	}
	if r, as := launch(domain.RoleDevelop); len(as) != 1 || !as[0].Exposed || r.Wait != "" || strings.Contains(argv(as[0].ID), "permissions.flywheel") {
		t.Fatalf("受け入れた後 = %q %+v", r.Wait, as)
	}
	// 塞げるようになれば、受け入れた後でも塞ぐ。
	b.hideFailed = nil
	script(`while [ "$1" != -- ]; do shift; done; echo FLYWHEEL-OPEN; echo END`)
	if _, as := launch(domain.RoleReview); len(as) != 2 || as[1].Exposed || !strings.Contains(argv(as[1].ID), "permissions.flywheel") {
		t.Fatalf("塞げるとき = %+v %s", as, argv(as[len(as)-1].ID))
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
		for path, ok := range map[string]bool{"knowledge/someone@example.com.md": false, "knowledge/someone@example.com/a.md": false, "knowledge/2026-12-28-境界値.md": true} {
			c, why, err := b.attachChange(tx, m, &domain.Change{Path: path, Body: "案", Reason: "理由"})
			if err != nil || (c != nil) != ok || strings.Contains(why, "someone@") {
				t.Errorf("%s = %+v %q %v", path, c, why, err)
			}
		}
		return nil
	}))
}

// ほかの会話を貼った写しも、文書の依頼と同じ照合で断る。示した後にできた会話や、前の版で示した案は、採用のときに照らす。
func TestChangeRefusesOtherConversations(t *testing.T) {
	b := adopting(t)
	asked, said := "十件ちょうどの注文を許可するか、担当と相談したいです", "境界を含めて許可する案と、含めない案の二つがあります"
	c := domain.Change{Path: "knowledge/a.md", Body: "# 記録\n\n" + asked + "\n\n" + said + "\n", Reason: "残したい"}
	id := b.propose(c)
	check(t, b.Store.Write(func(tx *store.Tx) error {
		return errors.Join(store.Insert(tx, &domain.Message{Kind: "workspace", ConversationID: "C-9", Role: "user", Text: asked}), store.Insert(tx, &domain.Message{Kind: "workspace", ConversationID: "C-9", Role: "ai", Text: said}))
	}))
	check(t, b.Store.Write(func(tx *store.Tx) error {
		here := domain.Message{Kind: "improve", ConversationID: "C-10", Role: "ai"}
		if got, why, err := b.attachChange(tx, here, &c); err != nil || got != nil || !strings.Contains(why, "写し") {
			t.Errorf("別の会話の写し = %+v %q %v", got, why, err)
		}
		short := domain.Change{Path: "knowledge/b.md", Body: "十件ちょうどは許可する。境界の扱いを揃えるため。", Reason: "合意"}
		if got, why, err := b.attachChange(tx, here, &short); err != nil || got == nil {
			t.Errorf("合意だけの案 = %q %v", why, err)
		}
		return nil
	}))
	if _, err := b.DecideChange("", id, true); err == nil || !strings.Contains(err.Error(), "写し") {
		t.Errorf("採用 = %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(b.Dir, "knowledge")); len(left) != 0 {
		t.Errorf("残したもの = %v", left)
	}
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
	id = b.propose(domain.Change{Path: "methods/other/method.yaml", Body: strings.Replace(string(before), "model: b}", "model: b, minutes: -1}", 1), Reason: "時間切れを無くす"})
	if _, err := b.DecideChange("", id, true); err == nil || !strings.Contains(err.Error(), "minutes") {
		t.Errorf("負の時間 = %v", err)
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
