package gitx

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Checkout は、控えの commit を dir に展開した独立のリポジトリを作る。remote は持たず、控えとオブジェクトも共有しない。
// branch が空なら枝を作らない。readOnly なら作業ツリーを書き込み不可にする。
// 同じ commit から作った dir が既にあれば、そのまま使う（途中で落ちた後のやり直し）。
func (g *Git) Checkout(ctx context.Context, repo, commit, dir, branch string, readOnly bool) error {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	defer unlock()
	if branch != "" {
		if err := g.checkBranch(ctx, branch); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(dir); err == nil {
		if ok, err := g.workHas(ctx, dir, commit); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("作業領域 %s は別の版で使われています", dir)
		}
		return protect(dir, readOnly)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	// 完成してから名前を変え、作りかけを作業領域とみなさない。
	tmp, err := os.MkdirTemp(filepath.Dir(dir), "."+filepath.Base(dir)+".making-")
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if _, err := g.git(ctx, "", nil, "init", "--quiet", "--template=", tmp); err != nil {
		return err
	}
	steps := [][]string{
		// clone と違い、この commit の履歴だけを写す（ほかの課題の提出版を渡さない）。
		{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", g.bareAbs(repo), commit},
		{"checkout", "--quiet", "--detach", commit},
	}
	if branch != "" {
		steps[1] = []string{"checkout", "--quiet", "-b", branch, commit}
	}
	for _, s := range steps {
		if _, err := g.work(ctx, tmp, s...); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		return err
	}
	return protect(dir, readOnly)
}

// Refresh は、Checkout で作った読むだけの作業領域を、同じ場所のまま commit の内容にする。無ければ作る。
// 会話を続けるプロセスの作業場所に使う。使う側が読んでいない間に呼ぶ。
func (g *Git) Refresh(ctx context.Context, repo, commit, dir string) error {
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return g.Checkout(ctx, repo, commit, dir, "", true)
	} else if err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dir, ".git", "index.lock")) // 前の更新が途中で終わった跡。更新するのは管理側だけで、会話ごとに 1 つずつ
	head, err := g.work(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(head)) == commit {
		return protect(dir, true)
	}
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	defer unlock()
	// 置き換えるファイルのあるディレクトリだけ、書けるように戻す。
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == filepath.Join(dir, ".git") {
			return fs.SkipDir
		}
		if d.IsDir() {
			return os.Chmod(p, 0o755)
		}
		return nil
	}); err != nil {
		return err
	}
	for _, s := range [][]string{
		{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", g.bareAbs(repo), commit},
		{"checkout", "--quiet", "--force", "--detach", commit},
	} {
		if _, err := g.work(ctx, dir, s...); err != nil {
			return err
		}
	}
	return protect(dir, true)
}

func (g *Git) bareAbs(repo string) string {
	p, err := filepath.Abs(g.BareDir(repo))
	if err != nil {
		return g.BareDir(repo)
	}
	return p
}

func (g *Git) workHas(ctx context.Context, dir, commit string) (bool, error) {
	_, err := g.work(ctx, dir, "merge-base", "--is-ancestor", commit, "HEAD")
	if c := exitCode(err); c == 1 || c == 128 {
		return false, nil
	}
	return err == nil, err
}

// protect は作業ツリーを書き込み不可にする。.git は、状態の確認のために書けるまま残す。
func protect(dir string, readOnly bool) error {
	if !readOnly {
		return nil
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == filepath.Join(dir, ".git") {
			return fs.SkipDir
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return os.Chmod(p, info.Mode().Perm()&^0o222)
	})
}

// junk は、リポジトリの .gitignore に無くても提出版に入れない実行時の副産物。
const junk = "__pycache__/\n*.pyc\n.pytest_cache/\n.DS_Store\n"

// CommitAll は、作業領域の変更を全部コミットする。changed は新しいコミットを作ったか。commit は常に今の先頭。
func (g *Git) CommitAll(ctx context.Context, dir, message string) (commit string, changed bool, err error) {
	excludes := filepath.Join(g.Root, "excludes")
	if err := os.WriteFile(excludes, []byte(junk), 0o600); err != nil {
		return "", false, err
	}
	// 止めたプロセスが残したロック。ここに来る時点で、作業領域を使うプロセスは終わっている。
	if err := os.Remove(filepath.Join(dir, ".git", "index.lock")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	if _, err := g.work(ctx, dir, "-c", "core.excludesFile="+excludes, "add", "--all"); err != nil {
		return "", false, err
	}
	raw, err := g.work(ctx, dir, "diff", "--cached", "--raw", "-z", "--no-renames", "HEAD")
	if err != nil {
		return "", false, err
	}
	if fields := splitZ(raw); len(fields) > 0 {
		for i := 0; i+1 < len(fields); i += 2 {
			if strings.HasPrefix(fields[i], ":000000 160000 ") {
				// そのままコミットすると中身が提出版に入らず、気付けない。
				return "", false, fmt.Errorf("作業領域の %s が別の Git リポジトリになっています", fields[i+1])
			}
		}
		if _, err := g.work(ctx, dir, "commit", "--quiet", "--no-verify", "-m", message); err != nil {
			return "", false, err
		}
		changed = true
	}
	out, err := g.work(ctx, dir, "rev-parse", "--verify", "HEAD")
	return strings.TrimSpace(string(out)), changed, err
}

// Import は、作業領域の commit を控えの refs/heads/flywheel/… へ入れる。ref は「refs/heads/flywheel/I-1」か「flywheel/I-1」。
// やり直した提出では、前の提出版の枝を置き換える（前のコミットは控えに残る）。
func (g *Git) Import(ctx context.Context, repo, dir, commit, ref string) error {
	if !strings.HasPrefix(ref, "refs/") {
		ref = "refs/heads/" + ref
	}
	if !strings.HasPrefix(ref, flywheelRefs) {
		return fmt.Errorf("提出版の枝は %s の下に作ります: %s", flywheelRefs, ref)
	}
	if err := g.checkBranch(ctx, strings.TrimPrefix(ref, "refs/heads/")); err != nil {
		return err
	}
	unlock, err := g.lock(ctx, repo, syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer unlock()
	if err := g.trust(ctx, dir); err != nil {
		return err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	_, err = g.git(ctx, g.BareDir(repo), nil, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules",
		filepath.Join(abs, ".git"), "+"+commit+":"+ref)
	return err
}

// trust は、作業領域の .git/config を決まった内容に戻す。エージェントが書いた設定（filter・fsmonitor など）は、
// 管理側が git を動かしたときに、サンドボックスの外で利用者の権限で実行されてしまう。
func (g *Git) trust(ctx context.Context, dir string) error {
	gd := filepath.Join(dir, ".git")
	if info, err := os.Lstat(gd); err != nil {
		return err
	} else if !info.IsDir() {
		return fmt.Errorf("作業領域 %s の .git が置き換えられています", dir)
	}
	for _, n := range []string{"commondir", "config.worktree"} {
		if _, err := os.Lstat(filepath.Join(gd, n)); err == nil {
			return fmt.Errorf("作業領域 %s の .git/%s は使えません", dir, n)
		}
	}
	_, err := os.Stat(filepath.Join(dir, ".GIT"))
	name, email := g.identity(ctx)
	tmp := filepath.Join(gd, "config.flywheel")
	_ = os.Remove(tmp) // 先に置かれたリンクをたどって書かない
	if err := os.WriteFile(tmp, []byte(workConfig(name, email, err == nil)), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(gd, "config"))
}

// work は作業領域で git を動かす。リポジトリの中のフックと設定は使わない。
func (g *Git) work(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if err := g.trust(ctx, dir); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	gd := filepath.Join(abs, ".git")
	env := append(baseEnv(), "GIT_DIR="+gd, "GIT_COMMON_DIR="+gd, "GIT_WORK_TREE="+abs)
	return g.exec(ctx, abs, env, nil, append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
}
