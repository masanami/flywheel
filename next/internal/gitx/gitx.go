// Package gitx は、控えの bare リポジトリ・隔離した作業領域・提出版の合流を git コマンドで行う。
// 元のリポジトリは読むだけで、書き込む操作（push など）はこの版に置かない。
//
// 控えの中の ref: refs/remotes/source/*（元のリポジトリの写し）と refs/heads/flywheel/*（提出版）。
// 控えへの操作は利用者の git の設定と認証で動く。作業領域の .git はエージェントが触れた後なので、その設定・フックは信用しない。
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const (
	sourceRefs   = "refs/remotes/source/"
	flywheelRefs = "refs/heads/flywheel/"
)

// Repo は元のリポジトリ。Name は控えの名前（mirror なら mirror.git）。
type Repo struct{ Name, Source string }

// Git は 1 つのワークスペースの控えの置き場。
type Git struct {
	Root    string        // 控えを置くディレクトリ
	Timeout time.Duration // 1 つの git コマンドの上限。0 なら 10 分
}

// Conflict は合流できなかった組み合わせ。
type Conflict struct {
	Commit string   // 合流しようとしたコミット
	Files  []string // 競合したファイル
}

func (c *Conflict) Error() string {
	return fmt.Sprintf("%.12s の合流で競合しました: %s", c.Commit, strings.Join(c.Files, ", "))
}

// BareDir は控えの場所。
func (g *Git) BareDir(repo string) string { return filepath.Join(g.Root, repo+".git") }

// ---- 控え ----

// Sync は控えを作り、元のリポジトリの枝とタグを写す。元のリポジトリには書かない。提出版の枝は消さない。
func (g *Git) Sync(ctx context.Context, repo Repo) error {
	unlock, err := g.lock(ctx, repo.Name, syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer unlock()
	src, err := sourceOf(repo)
	if err != nil {
		return err
	}
	bare := g.BareDir(repo.Name)
	if _, err := os.Stat(bare); errors.Is(err, os.ErrNotExist) {
		// 途中で落ちても作りかけを控えとみなさないよう、別名で作ってから名前を変える。
		tmp, err := os.MkdirTemp(g.Root, repo.Name+".init-")
		if err != nil {
			return err
		}
		if _, err := g.git(ctx, "", nil, "init", "--quiet", "--bare", tmp); err != nil {
			return err
		}
		for _, kv := range [][2]string{
			{"gc.auto", "0"}, {"maintenance.auto", "false"}, // 合流の途中のコミットは ref を持たないので、掃除させない
			{"uploadpack.allowAnySHA1InWant", "true"},
		} {
			if _, err := g.git(ctx, tmp, nil, "config", kv[0], kv[1]); err != nil {
				return err
			}
		}
		if err := os.Rename(tmp, bare); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	_, err = g.git(ctx, bare, nil, "fetch", "--quiet", "--prune", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules",
		src, "+refs/heads/*:"+sourceRefs+"*", "+refs/tags/*:refs/tags/*")
	return err
}

// Resolve は、枝・提出版・タグ・コミットの名前をコミットにする。枝は元のリポジトリの写しを先に見る。
func (g *Git) Resolve(ctx context.Context, repo, ref string) (string, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return "", err
	}
	defer unlock()
	for _, name := range []string{sourceRefs + ref, "refs/heads/" + ref, "refs/tags/" + ref, ref} {
		out, err := g.git(ctx, g.BareDir(repo), nil, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
		if err == nil {
			return strings.TrimSpace(string(out)), nil
		}
		if exitCode(err) < 0 {
			return "", err
		}
	}
	return "", fmt.Errorf("%s に %s がありません", repo, ref)
}

// ChangedFiles は base から commit までに変わったファイル。名前の変更は、元と先の両方を返す（個別確認の対象を見落とさない）。
func (g *Git) ChangedFiles(ctx context.Context, repo, base, commit string) ([]string, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return nil, err
	}
	defer unlock()
	out, err := g.git(ctx, g.BareDir(repo), nil, "diff", "--name-only", "-z", "--no-renames", "--end-of-options", base, commit, "--")
	return splitZ(out), err
}

// Diff は base から commit までの差分（unified）。
func (g *Git) Diff(ctx context.Context, repo, base, commit string) (string, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return "", err
	}
	defer unlock()
	out, err := g.git(ctx, g.BareDir(repo), nil, "-c", "core.quotePath=false", "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--find-renames", "--end-of-options", base, commit, "--")
	return string(out), err
}

// Exists は、commit の版に file があるか。
func (g *Git) Exists(ctx context.Context, repo, commit, file string) (bool, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return false, err
	}
	defer unlock()
	out, err := g.git(ctx, g.BareDir(repo), nil, "ls-tree", "-z", "--name-only", commit, "--", file)
	return len(out) > 0, err
}

// Contains は、commit が head の履歴に含まれるか。どちらかが控えに無ければ誤り。
func (g *Git) Contains(ctx context.Context, repo, head, commit string) (bool, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return false, err
	}
	defer unlock()
	return g.isAncestor(ctx, g.BareDir(repo), commit, head)
}

func (g *Git) isAncestor(ctx context.Context, dir, old, new string) (bool, error) {
	_, err := g.git(ctx, dir, nil, "merge-base", "--is-ancestor", old, new)
	if exitCode(err) == 1 {
		return false, nil
	}
	return err == nil, err
}

// Pin は commit に名前を付けて残す（合流でできた版など、枝を持たないものを後からたどれるようにする）。
func (g *Git) Pin(ctx context.Context, repo, commit, name string) error {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer unlock()
	if err := g.checkBranch(ctx, name); err != nil {
		return err
	}
	_, err = g.git(ctx, g.BareDir(repo), nil, "update-ref", "refs/flywheel/"+name, commit)
	return err
}

// DefaultBranch は元のリポジトリの既定の枝。main があれば main、無ければ今の枝。
func (g *Git) DefaultBranch(ctx context.Context, repo Repo) (string, error) {
	src, err := sourceOf(repo)
	if err != nil {
		return "", err
	}
	if _, err := g.git(ctx, "", nil, "-C", src, "rev-parse", "--verify", "--quiet", "refs/heads/main"); err == nil {
		return "main", nil
	}
	out, err := g.git(ctx, "", nil, "-C", src, "symbolic-ref", "--short", "HEAD")
	return strings.TrimSpace(string(out)), err
}

// Ignored は、path が dir の作業ツリーの中にあり、Git の管理対象から外れているか。
func (g *Git) Ignored(ctx context.Context, dir, path string) bool {
	_, err := g.git(ctx, "", nil, "-C", dir, "check-ignore", "--quiet", "--", path)
	return err == nil
}

// Merge は、控えの中で base に commits を順に合流し、できたコミットを返す。作業ツリーは使わない。
// 競合したら Conflict を返す（コミットは作らない）。
func (g *Git) Merge(ctx context.Context, repo, base string, commits []string, message string) (string, *Conflict, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return "", nil, err
	}
	defer unlock()
	bare, cur := g.BareDir(repo), base
	for _, c := range commits {
		if in, err := g.isAncestor(ctx, bare, c, cur); err != nil {
			return "", nil, err
		} else if in {
			continue
		}
		if ff, err := g.isAncestor(ctx, bare, cur, c); err != nil {
			return "", nil, err
		} else if ff {
			cur = c
			continue
		}
		out, err := g.git(ctx, bare, nil, "merge-tree", "--write-tree", "-z", "--name-only", "--no-messages", cur, c)
		if exitCode(err) == 1 {
			files := splitZ(out)
			if len(files) > 0 {
				files = files[1:] // 先頭は途中の tree
			}
			return "", &Conflict{Commit: c, Files: files}, nil
		}
		if err != nil {
			return "", nil, err
		}
		tree := splitZ(out)[0]
		made, err := g.git(ctx, bare, strings.NewReader(message), "commit-tree", tree, "-p", cur, "-p", c)
		if err != nil {
			return "", nil, err
		}
		cur = strings.TrimSpace(string(made))
	}
	return cur, nil, nil
}

func (g *Git) checkBranch(ctx context.Context, branch string) error {
	if _, err := g.git(ctx, "", nil, "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("枝の名前 %q は使えません", branch)
	}
	return nil
}

var reURL = regexp.MustCompile(`^([a-z][a-z0-9+.-]*://|[^/]+@?[^/]*:)`)

// sourceOf は元のリポジトリの指定。相対パスは、動かす場所で指す先が変わるので受けない。
func sourceOf(repo Repo) (string, error) {
	s := repo.Source
	if rest, ok := strings.CutPrefix(s, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		s = filepath.Join(home, rest)
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "ext::") || (!filepath.IsAbs(s) && !reURL.MatchString(s)) {
		return "", fmt.Errorf("%s の元のリポジトリ %q は、絶対パスか URL で指定してください", repo.Name, repo.Source)
	}
	return s, nil
}

// ---- 実行 ----

// lock は同じ控えへの操作を、プロセスをまたいで直列にする。読むだけ・オブジェクトを足すだけの操作は共有で取る。
func (g *Git) lock(ctx context.Context, repo string, how int) (func(), error) {
	if repo == "" || repo != filepath.Base(repo) || strings.HasPrefix(repo, ".") || strings.HasPrefix(repo, "-") {
		return nil, fmt.Errorf("リポジトリの名前 %q は使えません", repo)
	}
	if err := os.MkdirAll(g.Root, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(g.Root, repo+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		if err == nil {
			// 閉じるだけだと、ちょうど起動中の子が exec するまで同じファイルを持ち、ロックが残る。
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Error は git の失敗。
type Error struct {
	Args   []string
	Stderr string
	Err    error
}

func (e *Error) Error() string {
	return fmt.Sprintf("git %s: %v: %s", e.Args[0], e.Err, strings.TrimSpace(e.Stderr))
}
func (e *Error) Unwrap() error { return e.Err }

// exitCode は git の終了コード。git が終了コードを返す前の失敗（制限時間など）は -1、成功は 0。
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		return ee.ExitCode()
	}
	return -1
}

// git は利用者の設定と認証で git を動かす。gitDir が空ならリポジトリの外の操作。
func (g *Git) git(ctx context.Context, gitDir string, stdin *strings.Reader, args ...string) ([]byte, error) {
	env := baseEnv()
	if gitDir != "" {
		env = append(env, "GIT_DIR="+gitDir)
	} else {
		// 控えの置き場はワークスペースのリポジトリの中にありうる。その設定を拾わない。
		env = append(env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(g.Root))
	}
	if args[0] == "commit-tree" { // 名義を調べるにも git を動かすので、要るときだけにする
		name, email := g.identity(ctx)
		env = append(env, "GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL="+email, "GIT_COMMITTER_NAME="+name, "GIT_COMMITTER_EMAIL="+email)
	}
	return g.exec(ctx, g.Root, env, stdin, args...)
}

// baseEnv は利用者の環境から、別のリポジトリを指す GIT_* を外したもの。設定を渡す GIT_CONFIG_* と接続の指定は残す。
func baseEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(k, "GIT_CONFIG"), k == "GIT_SSH", k == "GIT_SSH_COMMAND", k == "GIT_ASKPASS", k == "GIT_EXEC_PATH":
		case strings.HasPrefix(k, "GIT_"), k == "LANG", k == "LANGUAGE", strings.HasPrefix(k, "LC_"):
			continue
		}
		env = append(env, kv)
	}
	return append(env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LANG=C", "LC_ALL=C")
}

func (g *Git) exec(ctx context.Context, dir string, env []string, stdin *strings.Reader, args ...string) ([]byte, error) {
	limit := g.Timeout
	if limit == 0 {
		limit = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if err := os.MkdirAll(g.Root, 0o700); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env = dir, env
	if stdin != nil {
		cmd.Stdin = stdin
	}
	// 認証や転送の子プロセスも一緒に止める。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return stdout.Bytes(), &Error{Args: args, Stderr: stderr.String(), Err: err}
	}
	return stdout.Bytes(), nil
}

// identity はコミットの名義。利用者の設定があればそれを使う。
func (g *Git) identity(ctx context.Context) (name, email string) {
	get := func(key, def string) string {
		out, err := g.exec(ctx, g.Root, baseEnv(), nil, "config", "--global", "--get", key)
		if v := strings.TrimSpace(string(out)); err == nil && v != "" {
			return v
		}
		return def
	}
	return get("user.name", "Flywheel"), get("user.email", "flywheel@localhost")
}

func splitZ(b []byte) []string {
	out := []string{}
	for _, s := range strings.Split(string(b), "\x00") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// workConfig は作業領域の .git/config の決まった内容。
func workConfig(name, email string, ignoreCase bool) string {
	quote := func(s string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ").Replace(s) + `"`
	}
	c := "[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n\tlogallrefupdates = true\n"
	if ignoreCase {
		c += "\tignorecase = true\n"
	}
	if runtime.GOOS == "darwin" {
		c += "\tprecomposeunicode = true\n"
	}
	return c + "[user]\n\tname = " + quote(name) + "\n\temail = " + quote(email) + "\n[commit]\n\tgpgsign = false\n[gc]\n\tauto = 0\n[uploadpack]\n\tallowAnySHA1InWant = true\n"
}
