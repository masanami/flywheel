package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// このファイルは `cycle` の最後の段 backup（docs/features/m5-tom-migration-and-switchover.md
// §書き出しと記憶のコミット・M5P3・S5）を持つ。書き出し（.flywheel/export.json）を書き、
// memory_dir だけをパス指定でコミットする（書き出しはコミットしない）。push しない。LLM を呼ばない。

// BackupOutcome は backup の段の結果（outcome）の閉集合。
type BackupOutcome string

// BackupOutcome の 5 値。S5 の後の backup の段は BackupCommitted と BackupUnchanged を返さないが、
// 前の版の作業ログと、同じ型を使う設定・フローの保存の結果（settings_update.go・flow_save.go）のために値は残す。
const (
	BackupCommitted BackupOutcome = "committed"
	BackupUnchanged BackupOutcome = "unchanged"
	BackupNotGit    BackupOutcome = "not_git"
	BackupIgnored   BackupOutcome = "ignored"
	BackupFailed    BackupOutcome = "failed"
)

// backupTimeout は backup の段全体（書き出し・git の起動）の期限。期限切れは failed（detail に timeout）。
// フックや署名で git が止まっても周を閉じるための上限で、テストが差し替える。
var backupTimeout = 120 * time.Second

// backupExportRel は書き出しの置き場（ワークスペースからの相対パス）。
const backupExportRel = ".flywheel/export.json"

// BackupResult は backup の段の結果。Commit が空ならコミットを作っていない（コミットは memory_dir の差だけ）。
// Detail は failed では理由を持ち（空にしない）、ignored では書き出しをコミットしていないこと
// （と、memory_dir を対象から外したときはその旨）を持つ。ほかは空。
type BackupResult struct {
	Outcome BackupOutcome
	Commit  string
	Detail  string
}

// BackupWorkspace は backup の段の本体。書き出しをワークスペースへ書き、Git の作業ツリーなら
// （宣言されていれば）memory_dir だけをコミットする。書き出しはコミットしない。ストアを書かない（読むだけ）。
// 失敗はエラーにせず outcome=failed の結果で返す（cycle の終了コードとほかの段を変えない）。
func (s *Store) BackupWorkspace(ctx context.Context, git WorkspaceGit, agent *AgentDeclaration, cycleID string) BackupResult {
	ctx, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()
	ws := s.Workspace()
	exportAbs := filepath.Join(ws, filepath.FromSlash(backupExportRel))
	if err := os.MkdirAll(filepath.Dir(exportAbs), 0o755); err != nil {
		return backupFailedCtx(ctx, "export: ", err)
	}
	if _, err := s.ExportToFile(ctx, exportAbs); err != nil {
		return backupFailedCtx(ctx, "export: ", err)
	}

	isTree, err := git.IsWorkTree(ctx, ws)
	if err != nil {
		return backupFailedCtx(ctx, "git: ", err)
	}
	if !isTree {
		return BackupResult{Outcome: BackupNotGit}
	}
	// 書き出しは、Git の除外の対象か・追跡されているか・どちらでもないかにかかわらずコミットしない
	// （S5・flywheel#2103。書き出しは大きくなり、Git に入れ続けると push できなくなる）。
	// コミットの対象は memory_dir だけで、追跡から外す操作・.flywheel/.gitignore の書き換えもしない。
	var paths []string
	// memory_dir がワークスペース自身・.flywheel を含む場所、または .flywheel の配下（書き出し自身を含む）を指すときは対象にしない
	// （ワークスペース全体〈オーナーの未コミットの変更を含む〉を巻き込まないため）。外したことは detail に出す。
	notes := []string{"export is not committed: " + backupExportRel}
	if agent != nil && agent.MemoryDirDeclared && agent.MemoryDir != "" {
		mem := filepath.Join(ws, agent.MemoryDir)
		overlaps := pathsOverlap(mem, filepath.Join(ws, ".flywheel"))
		if overlaps {
			notes = append(notes, "memory_dir is excluded because it overlaps .flywheel: "+agent.MemoryDir)
		} else {
			paths = append(paths, mem)
		}
	}

	res := BackupResult{Outcome: BackupIgnored, Detail: strings.Join(notes, "; ")}
	if len(paths) == 0 {
		return res
	}
	changed, err := git.HasChanges(ctx, ws, paths)
	if err != nil {
		return backupFailedCtx(ctx, "git: ", err)
	}
	if !changed {
		return res
	}
	// detached HEAD・rebase の途中・merge の途中ではコミットしない（コミットがどのブランチにも載らない・
	// 途中の状態を壊すため）。記憶に差があるときだけ検査する（差が無ければ ignored のまま）。
	reason, err := git.InterruptedState(ctx, ws)
	if err != nil {
		return backupFailedCtx(ctx, "git: ", err)
	}
	if reason != "" {
		return backupFailed("not committed: " + reason)
	}
	sha, err := git.CommitPaths(ctx, ws, "chore(flywheel): backup "+cycleID, paths)
	if err != nil {
		return backupFailedCtx(ctx, "git commit: ", err)
	}
	res.Commit = sha
	return res
}

// backupFailedCtx は err を failed にする。ctx の期限が切れていれば、detail の先頭を timeout にする。
func backupFailedCtx(ctx context.Context, prefix string, err error) BackupResult {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return backupFailed(fmt.Sprintf("timeout: backup exceeded %s: %s%s", backupTimeout, prefix, err))
	}
	return backupFailed(prefix + err.Error())
}

func backupFailed(detail string) BackupResult {
	if strings.TrimSpace(detail) == "" {
		detail = "unknown error"
	}
	return BackupResult{Outcome: BackupFailed, Detail: detail}
}

// recordBackup は backup の結果を作業ログ（entity=cycle・action=backup）に残す。
// after は outcome・commit・detail を持つ（version は持たない。空は null）。
func (s *Store) recordBackup(ctx context.Context, cycleID string, res BackupResult) error {
	id, ok := parseCycleID(cycleID)
	if !ok {
		return ErrValidation
	}
	var commit, detail any
	if res.Commit != "" {
		commit = res.Commit
	}
	if res.Detail != "" {
		detail = res.Detail
	}
	return s.mutate(ctx, ChannelCLI, func(_ *sql.Tx, rec *activityRecorder) error {
		return rec.record("cycle", id, ActivityActionBackup, nil, map[string]any{
			"outcome": string(res.Outcome),
			"commit":  commit,
			"detail":  detail,
		})
	})
}

// pathsOverlap は a と b が同じ場所か、一方が他方の配下かを返す。存在する最も近い親までシンボリックリンクを解決して比べる。
func pathsOverlap(a, b string) bool {
	a, b = resolveExistingPrefix(a), resolveExistingPrefix(b)
	within := func(base, p string) bool {
		rel, err := filepath.Rel(base, p)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return within(a, b) || within(b, a)
}

func resolveExistingPrefix(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for cur := p; ; cur = filepath.Dir(cur) {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest)
		}
		if filepath.Dir(cur) == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
}
