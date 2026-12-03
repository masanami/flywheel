package cli

import (
	"fmt"

	"github.com/masanami/flywheel/internal/core"
)

// migrateCommands はストアを明示の操作として移行するコマンドの登録。ストアを開く他のコマンドは
// 古いストアを黙って移行せず store_too_old で止まる。M1 の IF/API の表（defaultCommands）には載せず、
// flow と同じく別の登録に置く。更新（`flywheel update`）は、排他を持ったまま新しいバイナリのこのコマンドを呼んで移行する。
func migrateCommands() []Command {
	return []Command{{Path: []string{"migrate"}, Run: runMigrate}}
}

// runMigrate は `flywheel migrate` の実装。core.MigrateWorkspace を呼ぶだけ。
func runMigrate(a Args) (any, error) {
	ws, err := core.MigrateWorkspace(a.Values["workspace"])
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{
		json: map[string]string{"workspace": ws},
		text: fmt.Sprintf("ストアを最新のスキーマへ移行しました（移行済みなら何も変えていません）: %s\n", ws),
	}, nil
}
