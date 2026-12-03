package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// migrateCommands はストアを明示の操作として移行するコマンドの登録。ストアを開く他のコマンドは
// 古いストアを黙って移行せず store_too_old で止まる。M1 の IF/API の表（defaultCommands）には載せず、
// flow と同じく別の登録に置く。更新（`flywheel update`）は、排他を持ったまま新しいバイナリのこのコマンドを
// 呼んで移行する（排他の FD を子へ渡す。cli.go）。
// 移行が要らないストアでも、.flywheel/.gitignore の足りない行は足す。
func migrateCommands() []Command {
	return []Command{{Path: []string{"migrate"}, Run: runMigrate}}
}

// runMigrate は `flywheel migrate --workspace <dir>` の実装。--workspace は必須で、親ディレクトリへ
// 遡らない（開発中の作業ツリーから稼働中のストアに当たらないため）。移行の前に控えを取る（core.MigrateWorkspaceUnderLease。更新の排他を受け継いだ子では、更新が控えを持つので取らない）。
func runMigrate(a Args) (any, error) {
	ws := a.Values["workspace"]
	if ws == "" {
		return nil, NewError(CodeUsageError, "migrate には --workspace <ワークスペースのディレクトリ> が必須です（親ディレクトリへは遡りません）")
	}
	res, err := core.MigrateWorkspaceUnderLease(context.Background(), ws, a.InstallationLease)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	text := fmt.Sprintf("ストアは最新のスキーマ（版 %d）です。ストアは変えていません: %s\n", res.ToVersion, res.Workspace)
	if res.Backup != "" {
		text = fmt.Sprintf("ストアを版 %d から版 %d へ移行しました: %s\n移行前の控え: %s\n", res.FromVersion, res.ToVersion, res.Workspace, res.Backup)
	}
	if len(res.GitignoreAdded) > 0 {
		text += fmt.Sprintf(".flywheel/.gitignore へ足した行: %s\n", strings.Join(res.GitignoreAdded, " "))
	}
	return textOutput{
		json: view.MigrateResponse{Backup: res.Backup, FromVersion: res.FromVersion, GitignoreAdded: nonNilStrings(res.GitignoreAdded), ToVersion: res.ToVersion, Workspace: res.Workspace},
		text: text,
	}, nil
}

// nonNilStrings は nil を空の配列にする（JSON で null でなく [] を返すため）。
func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
