package git

// このファイルは core.BenchmarkRepoGit（ベンチマークの試行の題材のリポジトリ）の実装。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/masanami/flywheel/internal/core"
)

var (
	_ core.BenchmarkRepoGit  = (*Git)(nil)
	_ core.BenchmarkPatchGit = (*Git)(nil)
)

// CreateBenchmarkRepo は core.BenchmarkRepoGit の実装。spec.Dir（まだ無い場所）に新しいリポジトリを作り、spec.Source から
// 起点のコミット 1 つだけを取って（浅い fetch。後のコミットは持ち込まない）、基点のブランチと作業ブランチを置く。
//
// remote は登録しないので、push できる先は無い。差分を origin/<基点> で取る手順のために、追跡の ref だけを起点に置く。
// 取得元を書き残す FETCH_HEAD は消す。
func (g *Git) CreateBenchmarkRepo(ctx context.Context, spec core.BenchmarkRepoSpec) error {
	if spec.Source == "" || spec.Commit == "" || strings.HasPrefix(spec.Source, "-") || strings.HasPrefix(spec.Commit, "-") {
		return fmt.Errorf("the repository source %q and the base commit %q are needed", spec.Source, spec.Commit)
	}
	if err := os.MkdirAll(spec.Dir, 0o755); err != nil {
		return err
	}
	gitDir := filepath.Join(spec.Dir, ".git")
	for _, args := range [][]string{
		{"init", "-q"},
		{"fetch", "-q", "--no-tags", "--depth", "1", spec.Source, spec.Commit},
		{"update-ref", "refs/heads/" + spec.BaseBranch, spec.Commit},
		{"update-ref", "refs/remotes/origin/" + spec.BaseBranch, spec.Commit},
		{"symbolic-ref", "HEAD", "refs/heads/" + spec.WorkBranch},
		{"update-ref", "refs/heads/" + spec.WorkBranch, spec.Commit},
		{"reset", "-q", "--hard", spec.Commit},
	} {
		if _, err := run(ctx, gitDir, spec.Dir, args...); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(gitDir, "FETCH_HEAD")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// HeadCommit は core.BenchmarkRepoGit の実装。
func (g *Git) HeadCommit(ctx context.Context, dir string) (string, error) {
	out, err := run(ctx, filepath.Join(dir, ".git"), dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// DiffBinary は core.BenchmarkPatchGit の実装。2 つのコミットの間だけを比べるので、作業ツリーと index は含まない。
// 試行の作業がリポジトリに書いた設定（外部の diff・textconv・接頭辞の変更）に、差分の形を変えさせない。
func (g *Git) DiffBinary(ctx context.Context, dir, base, head string) ([]byte, error) {
	if base == "" || head == "" || strings.HasPrefix(base, "-") || strings.HasPrefix(head, "-") {
		return nil, fmt.Errorf("the base commit %q and the head commit %q are needed", base, head)
	}
	out, err := run(ctx, filepath.Join(dir, ".git"), dir, "diff", "--binary", "--no-ext-diff", "--no-textconv", "--no-color",
		"--src-prefix=a/", "--dst-prefix=b/", base, head, "--")
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}
