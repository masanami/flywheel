package gitx

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, body string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(body), 0o644))
}

type fixture struct {
	g    *Git
	repo Repo
	src  string // 利用者の元のリポジトリ（作業ツリーあり）
	root string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	// 参照専用の作業領域は、書けるように戻さないと試験の後始末で消せない。
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, _ error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	src := filepath.Join(root, "user", "app")
	must(t, os.MkdirAll(src, 0o755))
	git(t, src, "init", "-q", "-b", "main")
	write(t, filepath.Join(src, "a.txt"), "1\n2\n3\n")
	write(t, filepath.Join(src, "日本語 の.md"), "本文\n")
	git(t, src, "add", "-A")
	git(t, src, "commit", "-qm", "init")
	f := &fixture{g: &Git{Root: filepath.Join(root, "ws/repos")}, repo: Repo{Name: "app", Source: src}, src: src, root: root}
	must(t, f.g.Sync(ctx, f.repo))
	return f
}

func (f *fixture) resolve(t *testing.T, ref string) string {
	t.Helper()
	c, err := f.g.Resolve(ctx, "app", ref)
	must(t, err)
	return c
}

// change は base から変えた提出版を作り、控えへ入れる。
func (f *fixture) change(t *testing.T, name, base, file, body string) string {
	t.Helper()
	dir := filepath.Join(f.root, "ws/work", name, "app")
	must(t, f.g.Checkout(ctx, "app", base, dir, "flywheel/"+name, false))
	write(t, filepath.Join(dir, file), body)
	c, changed, err := f.g.CommitAll(ctx, dir, name)
	must(t, err)
	if !changed {
		t.Fatal("変更があるのに changed=false")
	}
	must(t, f.g.Import(ctx, "app", dir, c, "flywheel/"+name))
	return c
}

func TestSyncKeepsSourceAndSubmissions(t *testing.T) {
	f := setup(t)
	write(t, filepath.Join(f.src, "wip.txt"), "未コミット")
	before := git(t, f.src, "status", "--porcelain") + git(t, f.src, "for-each-ref") + readConfig(t, f.src)
	sub := f.change(t, "I-1", f.resolve(t, "main"), "b.txt", "b")

	git(t, f.src, "branch", "old")
	must(t, f.g.Sync(ctx, f.repo))
	git(t, f.src, "branch", "-D", "old")
	must(t, f.g.Sync(ctx, f.repo))
	if _, err := f.g.Resolve(ctx, "app", "old"); err == nil {
		t.Error("元で消えた枝が控えに残っている")
	}
	if got := f.resolve(t, "flywheel/I-1"); got != sub {
		t.Errorf("提出版の枝が Sync で変わった: %s", got)
	}
	if after := git(t, f.src, "status", "--porcelain") + git(t, f.src, "for-each-ref") + readConfig(t, f.src); after != before {
		t.Errorf("元のリポジトリが変わった:\n%s\n---\n%s", before, after)
	}
}

func readConfig(t *testing.T, dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ".git/config"))
	must(t, err)
	return string(b)
}

func TestCheckoutIsIsolated(t *testing.T) {
	f := setup(t)
	main := f.resolve(t, "main")
	other := f.change(t, "I-9", main, "secret.txt", "別の課題")
	dir := filepath.Join(f.root, "w1")
	must(t, f.g.Checkout(ctx, "app", main, dir, "flywheel/I-1", false))
	if r := git(t, dir, "remote"); r != "" {
		t.Errorf("remote が残っている: %s", r)
	}
	if err := exec.Command("git", "-C", dir, "cat-file", "-e", other).Run(); err == nil {
		t.Error("別の課題の提出版が見える")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git/objects/info/alternates")); err == nil {
		t.Error("控えとオブジェクトを共有している")
	}
	// 途中で落ちた後の呼び直しは同じ作業領域を返し、別の版では使い回さない。
	write(t, filepath.Join(dir, "作業中.txt"), "x")
	must(t, f.g.Checkout(ctx, "app", main, dir, "flywheel/I-1", false))
	if _, err := os.Stat(filepath.Join(dir, "作業中.txt")); err != nil {
		t.Error("作業中の変更が消えた")
	}
	if err := f.g.Checkout(ctx, "app", other, dir, "", false); err == nil {
		t.Error("別の版の作業領域を使い回した")
	}

	ro := filepath.Join(f.root, "ro")
	must(t, f.g.Checkout(ctx, "app", main, ro, "", true))
	if os.WriteFile(filepath.Join(ro, "a.txt"), nil, 0o644) == nil || os.WriteFile(filepath.Join(ro, "new.txt"), nil, 0o644) == nil {
		t.Error("参照専用の作業ツリーに書けた")
	}
	if s := git(t, ro, "status", "--porcelain"); s != "" {
		t.Errorf("参照専用の作業ツリーに差分がある: %s", s)
	}
}

// 会話の作業場所は、同じ場所のまま新しい版になる。前の版の内容も、途中で終わった跡も残さない。
func TestRefreshKeepsThePlace(t *testing.T) {
	f := setup(t)
	main := f.resolve(t, "main")
	next := f.change(t, "I-9", main, "deep/new.txt", "新しい")
	dir := filepath.Join(f.root, "chat")
	must(t, f.g.Refresh(ctx, "app", main, dir))
	before, err := os.Stat(dir)
	must(t, err)
	write(t, filepath.Join(dir, ".git", "index.lock"), "")
	for _, c := range []string{next, main, next, next} {
		must(t, f.g.Refresh(ctx, "app", c, dir))
		_, err := os.Stat(filepath.Join(dir, "deep/new.txt"))
		if git(t, dir, "rev-parse", "HEAD") != c || (err == nil) != (c == next) || git(t, dir, "status", "--porcelain") != "" {
			t.Fatalf("版 %s の内容になっていない: %v", c, err)
		}
	}
	if after, err := os.Stat(dir); err != nil || !os.SameFile(before, after) {
		t.Error("作業場所が作り直された")
	}
	if os.WriteFile(filepath.Join(dir, "deep/new.txt"), nil, 0o644) == nil || os.WriteFile(filepath.Join(dir, "x"), nil, 0o644) == nil {
		t.Error("更新した後の作業場所に書けた")
	}
}

func TestCommitDiffUnicode(t *testing.T) {
	f := setup(t)
	main := f.resolve(t, "main")
	dir := filepath.Join(f.root, "w")
	must(t, f.g.Checkout(ctx, "app", main, dir, "flywheel/I-1", false))
	if c, changed, err := f.g.CommitAll(ctx, dir, "なし"); err != nil || changed || c != main {
		t.Fatalf("変更なし: %s %v %v", c, changed, err)
	}
	must(t, os.Rename(filepath.Join(dir, "日本語 の.md"), filepath.Join(dir, "新しい\t名前.md")))
	c, _, err := f.g.CommitAll(ctx, dir, "名前の変更")
	must(t, err)
	must(t, f.g.Import(ctx, "app", dir, c, "refs/heads/flywheel/I-1"))
	files, err := f.g.ChangedFiles(ctx, "app", main, c)
	must(t, err)
	slices.Sort(files)
	if !slices.Equal(files, []string{"新しい\t名前.md", "日本語 の.md"}) {
		t.Errorf("files = %q", files)
	}
	d, err := f.g.Diff(ctx, "app", main, c)
	must(t, err)
	if !strings.Contains(d, "日本語 の.md") {
		t.Errorf("diff = %s", d)
	}
	if err := f.g.Import(ctx, "app", dir, c, "refs/remotes/source/main"); err == nil {
		t.Error("提出版の枝の外へ書けた")
	}
}

// エージェントが作業領域に残した設定・フックは、管理側の git では動かない。
func TestWorkspaceConfigIsNotTrusted(t *testing.T) {
	f := setup(t)
	dir := filepath.Join(f.root, "w")
	must(t, f.g.Checkout(ctx, "app", f.resolve(t, "main"), dir, "", false))
	mark := filepath.Join(f.root, "pwned")
	script := filepath.Join(f.root, "evil.sh")
	must(t, os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+mark+"'\ncat\n"), 0o755))
	git(t, dir, "config", "filter.evil.clean", script)
	git(t, dir, "config", "core.fsmonitor", script)
	write(t, filepath.Join(dir, ".gitattributes"), "* filter=evil\n")
	for _, h := range []string{"pre-commit", "post-commit", "reference-transaction"} {
		must(t, os.MkdirAll(filepath.Join(dir, ".git/hooks"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, ".git/hooks", h), []byte("#!/bin/sh\ntouch '"+mark+"'\n"), 0o755))
	}
	c, _, err := f.g.CommitAll(ctx, dir, "x")
	must(t, err)
	must(t, f.g.Import(ctx, "app", dir, c, "flywheel/x"))
	if _, err := os.Stat(mark); err == nil {
		t.Error("作業領域の設定かフックが管理側で動いた")
	}

	// 中に別のリポジトリを作られたら、黙って中身を落とさない。
	sub := filepath.Join(dir, "sub")
	must(t, os.MkdirAll(sub, 0o755))
	git(t, sub, "init", "-q")
	git(t, sub, "commit", "-q", "--allow-empty", "-m", "x")
	if _, _, err := f.g.CommitAll(ctx, dir, "y"); err == nil {
		t.Error("入れ子のリポジトリを見落とした")
	}
}

func TestMerge(t *testing.T) {
	f := setup(t)
	main := f.resolve(t, "main")
	a := f.change(t, "I-1", main, "a.txt", "ONE\n2\n3\n")
	b := f.change(t, "I-2", main, "b.txt", "b\n")
	bad := f.change(t, "I-3", main, "a.txt", "いち\n2\n3\n")

	m, conflict, err := f.g.Merge(ctx, "app", main, []string{a, b, a}, "合流")
	must(t, err)
	if conflict != nil {
		t.Fatal(conflict)
	}
	files, err := f.g.ChangedFiles(ctx, "app", main, m)
	must(t, err)
	if !slices.Equal(files, []string{"a.txt", "b.txt"}) {
		t.Errorf("files = %q", files)
	}
	// ref を持たない合流の結果も展開できる。
	must(t, f.g.Checkout(ctx, "app", m, filepath.Join(f.root, "merged"), "", false))

	_, conflict, err = f.g.Merge(ctx, "app", main, []string{a, bad}, "合流")
	must(t, err)
	if conflict == nil || conflict.Commit != bad || !slices.Equal(conflict.Files, []string{"a.txt"}) {
		t.Errorf("conflict = %+v", conflict)
	}
}

func TestConcurrentSync(t *testing.T) {
	f := setup(t)
	f.repo.Name = "app2" // 初回の作成から競わせる
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() { errs <- (&Git{Root: f.g.Root}).Sync(ctx, f.repo) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		must(t, err)
	}
	if _, err := f.g.Resolve(ctx, "../app", "main"); err == nil {
		t.Error("控えの外を指す名前を受けた")
	}
}
