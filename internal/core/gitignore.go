package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// gitignoreEntries は gitignoreContents のうち、除外の行（コメントと空行を除く）。
func gitignoreEntries() []string {
	var out []string
	for _, line := range strings.Split(gitignoreContents, "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

// AddMissingGitignoreLines は workspace の .flywheel/.gitignore に、init が書く行のうち足りないものを末尾へ足し、
// 足した行を返す。既存の行は消さず並べ替えない。ファイルが無ければ init と同じ内容で作る。
// 呼ぶのは明示の操作（`flywheel update`・`flywheel migrate`）だけで、ストアを開く操作からは呼ばない。
func AddMissingGitignoreLines(workspace string) ([]string, error) {
	path := filepath.Join(workspace, flywheelDirName, ".gitignore")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := EnsureWorkspaceGitignore(workspace); err != nil {
			return nil, err
		}
		return gitignoreEntries(), nil
	}
	return appendMissingGitignoreLines(path, gitignoreEntries())
}

// gitignoreLineCovers は .gitignore の 1 行 line が、足したい行 want と同じ対象を指すか。
// 末尾のスペースと \r（CRLF）だけを削る。先頭の空白と末尾のタブは削らない（Git は行末のスペースだけを無視し、先頭の空白とタブはパターンの一部とみなす）。
// 先頭の / の有無と、ディレクトリの末尾の / の有無の違いは同じとみなす。`!` で打ち消した行
// （例 `!specs/`）も同じとみなし、利用者がそれを Git に見せると決めた判断を残すため、その行は足さない。
func gitignoreLineCovers(line, want string) bool {
	t := strings.TrimRight(line, " \r")
	t = strings.TrimPrefix(t, "!")
	t = strings.TrimPrefix(t, "/")
	return t == want || t == strings.TrimSuffix(want, "/")
}

// appendMissingGitignoreLines は path の既存のファイルに、wanted のうち無い行を足して返す
// （同じとみなす行は gitignoreLineCovers）。
func appendMissingGitignoreLines(path string, wanted []string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %w", ErrStoreError, path, err)
	}
	lines := strings.Split(string(data), "\n")
	var missing []string
	for _, want := range wanted {
		if !slices.ContainsFunc(lines, func(line string) bool { return gitignoreLineCovers(line, want) }) {
			missing = append(missing, want)
		}
	}
	if len(missing) == 0 {
		return nil, nil
	}
	add := strings.Join(missing, "\n") + "\n"
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		add = "\n" + add
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("%w: open %s: %w", ErrStoreError, path, err)
	}
	_, writeErr := f.WriteString(add)
	if closeErr := f.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		return nil, fmt.Errorf("%w: write %s: %w", ErrStoreError, path, writeErr)
	}
	return missing, nil
}

// GitignoreUpdate は 1 つのワークスペースの .gitignore へ行を足した結果（足した行か、失敗）。
type GitignoreUpdate struct {
	Workspace string
	Added     []string
	Err       error
}

// AddFleetGitignoreLines は workspaces それぞれに AddMissingGitignoreLines を当て、行を足したか失敗した
// ものだけを返す。ストアが無いワークスペースと、このバイナリより新しいストアのワークスペースは変えない。
// 同じビルドの更新（`flywheel update`）が、更新の排他を持たずに呼ぶ。別の更新や migrate と重なっても、
// 起こりうるのは同じ行が 2 回入ることだけで（追記だけで既存の行を消さない）、Git の除外としては無害なので、
// 排他は取らない。
func AddFleetGitignoreLines(ctx context.Context, workspaces []FleetWorkspace) []GitignoreUpdate {
	latest, latestErr := LatestSchemaVersion()
	var out []GitignoreUpdate
	seen := map[string]bool{}
	for _, ws := range workspaces {
		path := filepath.Clean(ws.Path)
		if seen[path] || !storeExistsAt(path) {
			continue
		}
		seen[path] = true
		result := GitignoreUpdate{Workspace: ws.Path}
		version, err := store.ReadSchemaVersion(ctx, storeDBPath(path))
		switch {
		case latestErr != nil:
			result.Err = latestErr
		case err != nil:
			result.Err = wrapStoreErr(err)
		case version > latest:
			continue
		default:
			result.Added, result.Err = AddMissingGitignoreLines(path)
		}
		if result.Err != nil || len(result.Added) > 0 {
			out = append(out, result)
		}
	}
	return out
}
