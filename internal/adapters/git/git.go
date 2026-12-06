// Package git は core の SlotGit（internal/core/slot_git.go）を `git` の子プロセスで
// 実装する adapter である（親要件チケット #98 §実行スロット・§プロバイダ worktree。
// M3H8・M3P45・M3P47）。
//
// ワークスペースの Git（作業ツリーの判定・除外・差の有無・パス指定のコミット。push なし）は
// core の WorkspaceGit（internal/core/workspace_git.go）の実装（workspace.go）が担う。
//
// 規則（何を満たせば割り当てるか・origin の正規化と比較）は core が持ち、ここは
// 入出力だけを担う。ストアを import せず、core の IF（SlotGit とその型）だけに
// 依存する（internal/adapters/github と同じ形）。
//
// 守ること:
//   - 作業ツリーの外側から呼ぶ git は、必ず GIT_DIR と GIT_WORK_TREE を明示する
//     （作業ツリーの .git は書き換え可能なポインタのファイルのため。worktree は
//     元のクローンが持つ管理ディレクトリを自分で突き止めて GIT_DIR にする）。
//   - git clone を実行しない。git fetch を実行してよいのは FetchHead（J5 が PR の head の 1 コミットを
//     一時の ref へ取る口）と FetchOrigin（サイクルの始めに、手元の元のクローンの origin の ref を取る口。base_sync.go）だけで、
//     他の口は fetch しない。早送りは FastForward（`merge --ff-only`）だけ。作業ツリーの変更を消さない（reset・
//     clean・checkout -- をしない〔SwitchTree のブランチの切り替えは強制せず、変更を消さない〕。例外は Workspace.CommitPaths がコミットの後に本物の
//     index の対象パスを HEAD に合わせる `reset -q -- <パス>` だけで、作業ツリーには触れない）。
//     ネットワークを使うのも FetchHead と FetchOrigin だけ。
//   - `git worktree add` は、同じ元のクローンについてプロセスをまたいで直列に
//     実行する（共有の .git を触るため。元のクローンの .git 配下のロックファイルで
//     排他する）。
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// ErrGitNotFound は `git` が PATH に無いことを表す。
var ErrGitNotFound = fmt.Errorf("git: git executable not found in PATH: %w", core.ErrGitUnavailable)

// lockFileName は元のクローンの .git 配下に置く、払い出しの排他用のファイル名。
const lockFileName = "flywheel-worktree-add.lock"

// lockPollInterval は排他の取得を待つ間隔（ctx の取り消しに応じられるよう
// ブロックせずに待つ）。
const lockPollInterval = 10 * time.Millisecond

// Git は core.SlotGit の実装。ゼロ値で使える。
type Git struct{}

// New は Git を返す。
func New() *Git { return &Git{} }

var _ core.SlotGit = (*Git)(nil)

// clearedEnv は子プロセスへ引き継がない git の環境変数（呼び出し元の環境が
// 作業ツリーの解決を変えないようにする）。
var clearedEnv = map[string]bool{
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_COMMON_DIR": true,
	"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_NAMESPACE": true, "GIT_PREFIX": true, "GIT_CEILING_DIRECTORIES": true,
	"GIT_DISCOVERY_ACROSS_FILESYSTEM": true, "GIT_OPTIONAL_LOCKS": true, "GIT_TERMINAL_PROMPT": true,
}

func gitEnv(gitDir, workTree string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !clearedEnv[name] {
			env = append(env, kv)
		}
	}
	return append(env,
		"GIT_DIR="+gitDir,
		"GIT_WORK_TREE="+workTree,
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
	)
}

// run は GIT_DIR・GIT_WORK_TREE を明示して git を実行し、標準出力を返す。
// PATH は呼び出しごとに引く。
func run(ctx context.Context, gitDir, workTree string, args ...string) (string, error) {
	cmd, err := newCmd(ctx, gitDir, workTree, args...)
	if err != nil {
		return "", err
	}
	return execute(cmd, args)
}

// waitDelay は、ctx の取り消し（期限切れ）で git を止めた後、git の子プロセス（フック・署名の
// プログラム等）が出力の管を握り続けていても待つ最長の時間。テストで縮めるため var にする。
var waitDelay = 5 * time.Second

// newCmd は GIT_DIR・GIT_WORK_TREE を明示した git のコマンドを組み立てる。PATH は呼び出しごとに引く。
func newCmd(ctx context.Context, gitDir, workTree string, args ...string) (*exec.Cmd, error) {
	exe, err := exec.LookPath("git")
	if err != nil {
		return nil, ErrGitNotFound
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = workTree
	cmd.Env = gitEnv(gitDir, workTree)
	// 期限切れでは、まず SIGTERM で止める（git が index.lock を自分で消せるように）。止まらなければ
	// waitDelay の後に強制終了される。
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = waitDelay
	return cmd, nil
}

// execute は cmd を実行し、標準出力を返す。失敗は runError にする。
func execute(cmd *exec.Cmd, args []string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil && !exitedOKButPipesHeld(cmd, err) {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), &runError{args: args, msg: msg, err: err}
	}
	return stdout.String(), nil
}

// exitedOKButPipesHeld は、git 自身は 0 で終わったが、子孫のプロセス（フックが裏で起動した
// 処理など）が出力の管を waitDelay を超えて握っていたために Wait が exec.ErrWaitDelay を返した
// ことを示す。git の処理は済んでいるため成功として扱う。
func exitedOKButPipesHeld(cmd *exec.Cmd, err error) bool {
	return errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success()
}

// checkedOutElsewhere は、checkout の失敗が「そのブランチを他の作業ツリーが checkout している」
// ことによるかを返す（git の版で文言が違う: "is already checked out at"〔古い版〕と
// "is already used by worktree at"〔2.42 以降〕）。
func checkedOutElsewhere(err error) bool {
	var re *runError
	if !errors.As(err, &re) {
		return false
	}
	return strings.Contains(re.msg, "is already checked out at") || strings.Contains(re.msg, "is already used by worktree at")
}

// heldWorktreePath は checkedOutElsewhere の失敗が報告した、ブランチを持つ作業ツリーのパスを返す
// （"... at '<path>'" の形。読み取れなければ ""）。
func heldWorktreePath(err error) string {
	var re *runError
	if !errors.As(err, &re) {
		return ""
	}
	i := strings.Index(re.msg, " at '")
	if i < 0 {
		return ""
	}
	rest := re.msg[i+len(" at '"):]
	j := strings.LastIndex(rest, "'")
	if j <= 0 {
		return ""
	}
	return rest[:j]
}

type runError struct {
	args []string
	msg  string
	err  error
}

func (e *runError) Error() string { return fmt.Sprintf("git %s: %s", e.args[0], e.msg) }
func (e *runError) Unwrap() error { return e.err }

func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// realPath は p のシンボリックリンクを解決した絶対パス（解決できなければ Clean した p）。
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// verifyWorktreePointer は worktree の作業ツリー path の .git のポインタが、元の
// クローン base のその作業ツリーを指していることを確かめる。OK なら元のクローンが
// 持つその作業ツリーの管理ディレクトリ（GIT_DIR に使う）を返す。違えば problem に
// 理由を返す。ポインタの内容を GIT_DIR に使わず、元のクローン側の登録から突き
// 止める。
func verifyWorktreePointer(base, path string) (adminDir, problem string) {
	baseGit := filepath.Join(base, ".git")
	if fi, err := os.Stat(baseGit); err != nil || !fi.IsDir() {
		return "", "the base clone has no .git directory: " + base
	}
	pointer := filepath.Join(path, ".git")
	data, err := os.ReadFile(pointer)
	if err != nil {
		return "", "the working tree has no .git pointer file: " + pointer
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !ok {
		return "", "the .git file is not a gitdir pointer"
	}
	target = strings.TrimSpace(target)
	if !filepath.IsAbs(target) {
		// git は相対パスを両端の実パスから作る。シンボリックリンクを解決してから結合する。
		target = filepath.Join(realPath(path), target)
	}

	entries, _ := os.ReadDir(filepath.Join(baseGit, "worktrees"))
	for _, e := range entries {
		admin := filepath.Join(baseGit, "worktrees", e.Name())
		back, err := os.ReadFile(filepath.Join(admin, "gitdir"))
		if err != nil {
			continue
		}
		backPath := strings.TrimSpace(string(back))
		if !filepath.IsAbs(backPath) {
			backPath = filepath.Join(realPath(admin), backPath) // worktree.useRelativePaths
		}
		if realPath(backPath) != realPath(pointer) {
			continue
		}
		if realPath(target) != realPath(admin) {
			return "", fmt.Sprintf("the .git pointer points at %s, not at %s", target, admin)
		}
		return admin, ""
	}
	return "", fmt.Sprintf("%s is not a worktree registered in the base clone %s (the .git pointer points at %s)", path, base, target)
}

// Inspect は core.SlotGit の実装。
func (*Git) Inspect(ctx context.Context, tree core.SlotTree) (core.SlotTreeState, error) {
	var st core.SlotTreeState
	if _, err := os.Lstat(tree.Path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return st, err
	}
	st.Exists = true

	gitDir := filepath.Join(tree.Path, ".git")
	if tree.BaseClone != "" {
		admin, problem := verifyWorktreePointer(tree.BaseClone, tree.Path)
		if problem != "" {
			st.PointerProblem = problem
			return st, nil
		}
		gitDir = admin
	}
	st.PointerOK = true

	out, err := run(ctx, gitDir, tree.Path, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return st, err
	}
	st.Dirty = strings.TrimSpace(out) != ""

	// 現在のブランチ。detached HEAD は symbolic-ref が終了コード 1 で終わる。
	branch, err := run(ctx, gitDir, tree.Path, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil && exitCode(err) != 1 {
		return st, err
	}
	if err == nil {
		st.Branch = strings.TrimSpace(branch)
	}

	url, err := run(ctx, gitDir, tree.Path, "config", "--get", "remote.origin.url")
	if err != nil {
		if exitCode(err) == 1 { // origin が無い
			return st, nil
		}
		return st, err
	}
	st.OriginURL = strings.TrimSpace(url)
	return st, nil
}

// EnsureWorktree は core.SlotGit の実装。
func (*Git) EnsureWorktree(ctx context.Context, req core.WorktreeRequest) (bool, error) {
	baseGit := filepath.Join(req.BaseClone, ".git")
	if fi, err := os.Stat(baseGit); err != nil || !fi.IsDir() {
		return false, fmt.Errorf("the base clone has no .git directory: %s", req.BaseClone)
	}
	unlock, err := lockDir(ctx, baseGit)
	if err != nil {
		return false, err
	}
	defer unlock()

	// 払い出し済み（作業ツリーの .git のポインタのファイルがある）なら作り直さない。
	// ポインタが元のクローンのその作業ツリーを指しているかは作り直す理由ではなく、
	// Inspect が検査して割り当てずに知らせる（ポインタが書き換わった作業ツリーを
	// git worktree add で上書きしようとしない）。パスがファイルなど、払い出し済みと
	// 言えないものは git worktree add に任せ、失敗はそのまま返す。
	if fi, err := os.Lstat(filepath.Join(req.Path, ".git")); err == nil && !fi.IsDir() {
		return false, nil
	}
	if _, err := run(ctx, baseGit, req.BaseClone, "worktree", "add", "--detach", req.Path, req.Ref); err != nil {
		return false, err
	}
	return true, nil
}

// lockDir は dir の下のロックファイルへ排他ロック（flock）を取り、解放関数を返す。
func lockDir(ctx context.Context, dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, lockFileName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				_ = f.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(lockPollInterval):
		}
	}
}

// ChangedPaths は core.SlotGit の実装。名前の変更は追わず（--no-renames）、元と先の 2 つのパスとして返す。
func (*Git) ChangedPaths(ctx context.Context, tree core.SlotTree) ([]string, error) {
	gitDir := filepath.Join(tree.Path, ".git")
	if tree.BaseClone != "" {
		admin, problem := verifyWorktreePointer(tree.BaseClone, tree.Path)
		if problem != "" {
			return nil, fmt.Errorf("git: %s", problem)
		}
		gitDir = admin
	}
	// -z は、パスを引用せずに NUL で区切る。
	out, err := run(ctx, gitDir, tree.Path, "status", "--porcelain", "-z", "--no-renames", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range strings.Split(out, "\x00") {
		// 1 件は「状態の 2 文字・空白・パス」。
		if len(entry) > 3 {
			paths = append(paths, entry[3:])
		}
	}
	return paths, nil
}

// SwitchTree は core.SlotGit の実装。強制せず（`-f`・reset を使わず）、ネットワークも使わない。
func (*Git) SwitchTree(ctx context.Context, tree core.SlotTree, req core.SlotSwitch) error {
	gitDir := filepath.Join(tree.Path, ".git")
	if tree.BaseClone != "" {
		admin, problem := verifyWorktreePointer(tree.BaseClone, tree.Path)
		if problem != "" {
			return errors.New(problem)
		}
		gitDir = admin
	}
	if req.Branch != "" {
		if strings.HasPrefix(req.Branch, "-") {
			return fmt.Errorf("invalid branch name %q", req.Branch)
		}
		ref := "refs/heads/" + req.Branch
		if _, err := run(ctx, gitDir, tree.Path, "show-ref", "--verify", "--quiet", ref); err == nil {
			_, err := run(ctx, gitDir, tree.Path, "checkout", "-q", req.Branch, "--")
			if err != nil && checkedOutElsewhere(err) {
				return fmt.Errorf("%w: %w", &core.BranchCheckedOutElsewhereError{Path: heldWorktreePath(err)}, err)
			}
			return err
		} else if exitCode(err) != 1 {
			return err
		}
	}
	_, err := run(ctx, gitDir, tree.Path, "checkout", "-q", "--detach", req.Ref, "--")
	return err
}
