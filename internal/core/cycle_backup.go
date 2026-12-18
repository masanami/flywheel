package core

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
// Archive はストアの控え（gzip）の絶対パスで、作らなかったときは空。
// Detail は failed では理由を持ち（空にしない）、ignored では書き出しをコミットしていないこと
// （と、memory_dir を対象から外したときはその旨）を持つ。古い控えを消せなかったときも持つ。ほかは空。
type BackupResult struct {
	Outcome BackupOutcome
	Commit  string
	Archive string
	Detail  string
}

// backupKeep は残す控えの世代の数（固定）。
const backupKeep = 7

// backupDefaultDirRel は backup_dir を書かないときの置き場（ホームからの相対パス。XDG_DATA_HOME は読まない）。
var backupDefaultDirRel = filepath.Join(".local", "share", "flywheel", "backups")

// backupArchiveNameRe は控えの名前の形。消す対象はこの形に合う普通のファイルだけ。
var backupArchiveNameRe = regexp.MustCompile(`^export-\d{8}T\d{6}\.\d{9}Z-Y-\d+\.json\.gz$`)

// テストが差し替える口。
var (
	// backupNow は控えの名前に入れる時刻。
	backupNow = time.Now
	// backupChunkSize は圧縮へ渡す 1 回の長さ。1 回ごとに期限を見る。
	backupChunkSize = 1 << 20
	// backupChunkHook は圧縮の 1 回ごとの前に呼ぶ（nil でなければ）。エラーを返すと作成が失敗する。
	backupChunkHook func(ctx context.Context, chunk int) error
	// backupRemove は古い控えを消す関数。
	backupRemove = os.Remove
)

// BackupWorkspace は backup の段の本体。ストアを 1 回読み、書き出しをワークスペースへ書き、同じ中身を gzip で
// 圧縮した控えを Git の外の置き場へ作って古い控えを消し、Git の作業ツリーなら（宣言されていれば）memory_dir だけを
// コミットする。書き出しはコミットしない。ストアを書かない（読むだけ）。
// 失敗はエラーにせず outcome=failed の結果で返す（cycle の終了コードとほかの段を変えない）。
func (s *Store) BackupWorkspace(ctx context.Context, git WorkspaceGit, agent *AgentDeclaration, cycleID string) BackupResult {
	ctx, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()
	ws := s.Workspace()
	exportAbs := filepath.Join(ws, filepath.FromSlash(backupExportRel))
	if err := os.MkdirAll(filepath.Dir(exportAbs), 0o755); err != nil {
		return backupFailedCtx(ctx, "export: ", err)
	}
	data, _, err := s.Export(ctx)
	if err != nil {
		return backupFailedCtx(ctx, "export: ", err)
	}
	if err := writeFileAtomic(exportAbs, data); err != nil {
		return backupFailedCtx(ctx, "export: ", err)
	}

	archive, dir, archiveErr := s.writeArchive(ctx, agent, cycleID, data)
	if archiveErr != nil && ctx.Err() != nil {
		return backupFailedCtx(ctx, "", archiveErr)
	}
	var pruneErr error
	if archiveErr == nil {
		pruneErr = pruneArchives(ctx, dir, archive)
		if ctx.Err() != nil {
			res := backupFailedCtx(ctx, "archive prune: ", errOrDeadline(ctx, pruneErr))
			res.Archive = archive
			return res
		}
	}

	res := s.commitMemory(ctx, git, agent, cycleID)
	res.Archive = archive
	if archiveErr == nil && pruneErr == nil {
		return res
	}
	// 理由の並べ方: 期限切れが先頭（detail の先頭が timeout）、ほかは控え・削除・コミットの順。
	var reasons []string
	gitFailed := res.Outcome == BackupFailed
	timedOut := gitFailed && strings.HasPrefix(res.Detail, "timeout")
	if timedOut {
		reasons = append(reasons, res.Detail)
	}
	if !gitFailed && res.Detail != "" {
		reasons = append(reasons, res.Detail)
	}
	if archiveErr != nil {
		reasons = append(reasons, archiveErr.Error())
		res.Outcome = BackupFailed
	}
	if pruneErr != nil {
		reasons = append(reasons, "archive prune: "+pruneErr.Error())
	}
	if gitFailed && !timedOut {
		reasons = append(reasons, res.Detail)
	}
	res.Detail = strings.Join(reasons, "; ")
	return res
}

func errOrDeadline(ctx context.Context, err error) error {
	if err != nil {
		return err
	}
	return ctx.Err()
}

// backupBaseDir は控えの置き場（ワークスペースごとのフォルダの親）を返す。declared なら、指定したフォルダが
// あるかを確かめるだけで作らない。既定の置き場は無ければ作る（0700）。
func backupBaseDir(agent *AgentDeclaration) (string, error) {
	if agent != nil && agent.BackupDirDeclared {
		dir := agent.BackupDir
		info, err := os.Stat(dir)
		if err != nil {
			return dir, err
		}
		if !info.IsDir() {
			return dir, errors.New("not a directory")
		}
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home directory: %w", err)
	}
	dir := filepath.Join(home, backupDefaultDirRel)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return dir, err
	}
	return dir, nil
}

// backupWorkspaceDirName は置き場の下の、ワークスペースごとのフォルダの名前
// （<フォルダの名前>-<解決した絶対パスの SHA-256 の先頭 8 桁>）。
func backupWorkspaceDirName(ws string) string {
	abs, err := filepath.Abs(ws)
	if err != nil {
		abs = ws
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Base(abs) + "-" + hex.EncodeToString(sum[:])[:8]
}

// writeArchive は data を gzip で圧縮した控えを置き場に作り、その絶対パスとフォルダを返す。
// 失敗の理由には置き場のパスを含める。ほかの場所へは書かない。
func (s *Store) writeArchive(ctx context.Context, agent *AgentDeclaration, cycleID string, data []byte) (string, string, error) {
	id, ok := parseCycleID(cycleID)
	if !ok {
		return "", "", fmt.Errorf("archive: invalid cycle id %q", cycleID)
	}
	base, err := backupBaseDir(agent)
	if err != nil {
		return "", "", fmt.Errorf("archive: %s: %w", base, err)
	}
	dir := filepath.Join(base, backupWorkspaceDirName(s.Workspace()))
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", "", fmt.Errorf("archive: %s: %w", dir, err)
	}
	// 既にあるフォルダは、シンボリックリンクでない本物のフォルダで、ワークスペースの外でなければ使わない
	// （リンク先のワークスペースや別の置き場へ書き、消してしまうのを防ぐ）。
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return "", "", fmt.Errorf("archive: %s: not a plain directory (symbolic link or file)", dir)
	}
	if backupDirInsideWorkspace(s.Workspace(), dir) {
		return "", "", fmt.Errorf("archive: %s: resolves inside the workspace", dir)
	}
	name := fmt.Sprintf("export-%s-Y-%d.json.gz", backupNow().UTC().Format("20060102T150405.000000000Z"), id)
	final := filepath.Join(dir, name)
	f, err := os.CreateTemp(dir, ".export-*.tmp")
	if err != nil {
		return "", "", fmt.Errorf("archive: %s: %w", dir, err)
	}
	tmp := f.Name()
	fail := func(err error) (string, string, error) {
		_ = f.Close()
		_ = os.Remove(tmp)
		return "", "", fmt.Errorf("archive: %s: %w", dir, err)
	}
	zw := gzip.NewWriter(f)
	for i, off := 0, 0; off < len(data); i++ {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if backupChunkHook != nil {
			if err := backupChunkHook(ctx, i); err != nil {
				return fail(err)
			}
		}
		end := min(off+backupChunkSize, len(data))
		if _, err := zw.Write(data[off:end]); err != nil {
			return fail(err)
		}
		off = end
	}
	if err := zw.Close(); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", "", fmt.Errorf("archive: %s: %w", dir, err)
	}
	if err := ctx.Err(); err != nil {
		_ = os.Remove(tmp)
		return "", "", fmt.Errorf("archive: %s: %w", dir, err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return "", "", fmt.Errorf("archive: %s: %w", dir, err)
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return "", "", fmt.Errorf("archive: %s: %w", dir, err)
	}
	return final, dir, nil
}

// pruneArchives は dir の中の、控えの名前の形に合う普通のファイルを、keepNew（作ったばかりの控え）を必ず残して
// 合わせて backupKeep 世代になるよう、名前（日時）の古い方から消す。消せなかったものがあっても続け、理由をまとめて返す。
func pruneArchives(ctx context.Context, dir, keepNew string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && backupArchiveNameRe.MatchString(e.Name()) && filepath.Join(dir, e.Name()) != keepNew {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	if len(names) <= backupKeep-1 {
		return nil
	}
	var errs []error
	for _, n := range names[backupKeep-1:] {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := backupRemove(filepath.Join(dir, n)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// commitMemory は Git の作業ツリーなら（宣言されていれば）memory_dir だけをコミットする。書き出しはコミットしない。
func (s *Store) commitMemory(ctx context.Context, git WorkspaceGit, agent *AgentDeclaration, cycleID string) BackupResult {
	ws := s.Workspace()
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
	var commit, detail, archive any
	if res.Archive != "" {
		archive = res.Archive
	}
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
			"archive": archive,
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
