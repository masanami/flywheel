package engine

import (
	"bytes"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// worktreeEntries は read_only: true の llm ステップの前後で比べる作業ツリーの状態: `git status --porcelain` の 1 件
// （状態の 2 文字とパス）を 1 要素にした集合。追跡しているファイルの変更・追跡していないファイル（ディレクトリは中の
// ファイルまで）・ステージした変更が入る。.gitignore で除かれるファイルは入らない。比べるのは一覧（パスと状態）だけで、
// ステップの始まりから既に変わっていたパスの中身がさらに変わったことは見ない。
type worktreeEntries map[string]struct{}

// worktreeSnapshot は dir の作業ツリーの状態を取る（git status を `--porcelain -z --untracked-files=all` で 1 回起動する）。
// ロックを取らない（GIT_OPTIONAL_LOCKS=0）ので、読むだけで作業ツリーとインデックスを変えない。
func (e *Engine) worktreeSnapshot(dir string) (worktreeEntries, error) {
	cmd := exec.Command(e.gitBin(), "status", "--porcelain", "-z", "--untracked-files=all")
	cmd.Dir = dir
	cmd.Env = append(e.childEnv(), "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s status --porcelain in %s: %w: %s", e.gitBin(), dir, err, strings.TrimSpace(stderr.String()))
	}
	return parsePorcelainZ(out), nil
}

// readOnlyBaseline は read_only のステップの実行の始まりの基準を返す。ラウンドの最初の実行は、いまの状態を取って覚える。
// 同じラウンドの retry は、覚えた最初の実行の始まりの状態を使う（前の実行が変えたまま終わっても、その変更を基準にしない）。
// 覚えていないとき（別のプロセスで再開した等）は、いまの状態を取る。
func (e *Engine) readOnlyBaseline(dir string, u *runstate.Unit, step *workflow.Step) (worktreeEntries, error) {
	key, retry := "", false
	if r := u.CurrentRound(); r != nil {
		key = fmt.Sprintf("%s/%s/%d", u.Key, step.ID, len(u.Rounds))
		retry = r.Retries[step.ID] > 0
	}
	e.readOnlyBaseMu.Lock()
	base, ok := e.readOnlyBase[key]
	e.readOnlyBaseMu.Unlock()
	if retry && ok {
		return base, nil
	}
	now, err := e.worktreeSnapshot(dir)
	if err != nil {
		return nil, err
	}
	if key != "" {
		e.readOnlyBaseMu.Lock()
		if e.readOnlyBase == nil {
			e.readOnlyBase = map[string]worktreeEntries{}
		}
		e.readOnlyBase[key] = now
		e.readOnlyBaseMu.Unlock()
	}
	return now, nil
}

// parsePorcelainZ は `git status --porcelain -z` の出力を集合にする。要素は「状態の 2 文字 + 空白 + パス」で、
// 名前の変更・コピー（状態に R か C を含む）は元のパスも付ける（-z では元のパスが次の NUL 区切りの要素に来る）。
func parsePorcelainZ(out []byte) worktreeEntries {
	set := worktreeEntries{}
	toks := strings.Split(string(out), "\x00")
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if len(t) < 4 {
			continue
		}
		if (t[0] == 'R' || t[0] == 'C' || t[1] == 'R' || t[1] == 'C') && i+1 < len(toks) {
			i++
			t += "\x00" + toks[i]
		}
		set[t] = struct{}{}
	}
	return set
}

// changedPaths は before と after で違う要素（片方にしか無い・状態が違う）のパスを、重複なく辞書順に返す。
func changedPaths(before, after worktreeEntries) []string {
	seen := map[string]struct{}{}
	for _, side := range []struct{ a, b worktreeEntries }{{before, after}, {after, before}} {
		for entry := range side.a {
			if _, ok := side.b[entry]; ok {
				continue
			}
			path := entry[3:]
			if i := strings.IndexByte(path, 0); i >= 0 {
				path = path[:i]
			}
			seen[path] = struct{}{}
		}
	}
	paths := make([]string, 0, len(seen))
	for p := range seen {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// readOnlyViolation は read_only: true のステップが作業ツリーを変えたときの失敗の理由（変わったパスを含める）。
func readOnlyViolation(paths []string) string {
	const maxListed = 20
	listed, more := paths, ""
	if len(paths) > maxListed {
		listed, more = paths[:maxListed], fmt.Sprintf(" (and %d more)", len(paths)-maxListed)
	}
	return fmt.Sprintf("the step is read_only but the working tree changed during the step: %s%s", strings.Join(listed, ", "), more)
}
