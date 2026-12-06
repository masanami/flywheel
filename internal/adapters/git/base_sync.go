package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/masanami/flywheel/internal/core"
)

// このファイルは core.BaseCloneSync（サイクルの始めの、手元のリポジトリの取得と早送り）の実装を持つ。
// 進めてよいか（未コミットの変更・ブランチ）の判断は core が行い、ここは git の起動だけを担う。
// 強制しない: reset・force・clean・checkout -- をせず、早送りは `merge --ff-only` だけ。

var _ core.BaseCloneSync = (*Git)(nil)

func cloneGitDir(clone string) (string, error) {
	gd := filepath.Join(clone, ".git")
	if _, err := os.Stat(gd); err != nil {
		return "", fmt.Errorf("%s is not a clone", clone)
	}
	return gd, nil
}

// FetchOrigin は core.BaseCloneSync の実装。origin の ref だけを更新する（タグは取らず、ローカルのブランチ・作業ツリーは変えない）。
func (*Git) FetchOrigin(ctx context.Context, clone string) error {
	gd, err := cloneGitDir(clone)
	if err != nil {
		return err
	}
	_, err = run(ctx, gd, clone, "-c", "gc.auto=0", "-c", "maintenance.auto=false",
		"fetch", "--no-tags", "--no-recurse-submodules", "--prune", "origin")
	return err
}

// CountBehind は core.BaseCloneSync の実装。
func (*Git) CountBehind(ctx context.Context, clone, branch string) (int, error) {
	gd, err := cloneGitDir(clone)
	if err != nil {
		return 0, err
	}
	out, err := run(ctx, gd, clone, "rev-list", "--count", "refs/heads/"+branch+"..refs/remotes/origin/"+branch)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// FastForward は core.BaseCloneSync の実装。
func (*Git) FastForward(ctx context.Context, clone, branch string) error {
	gd, err := cloneGitDir(clone)
	if err != nil {
		return err
	}
	// rebase・am・merge・cherry-pick・revert の途中では進めない（作業ツリーが clean でも）。
	for _, mark := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
		if _, statErr := os.Lstat(filepath.Join(gd, mark)); statErr == nil {
			return fmt.Errorf("an operation is in progress (%s); not fast-forwarding", mark)
		}
	}
	_, err = run(ctx, gd, clone, "merge", "--ff-only", "--quiet", "refs/remotes/origin/"+branch)
	return err
}
