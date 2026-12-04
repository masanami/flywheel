package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrations_0051_ExistingChatRemainsClaude(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 50) // 旧い版までの適用済みの雛形の複製（flywheel#1534）
	old, err := Open(path, migrationsUpTo(t, 50))
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO chat_session (engine_session,engine_started,started_at,engine_cost_total,model,effort)
			VALUES ('old-session',1,'2026-11-22T00:00:00Z',12000,'sonnet','high')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path, migrationsUpTo(t, 51))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()
	if err := upgraded.Read(ctx, func(tx *sql.Tx) error {
		var provider, model, effort, id string
		var cost, started, unknown int
		if err := tx.QueryRow(`SELECT engine_session,engine_started,engine_cost_total,model,effort,engine,cost_unknown FROM chat_session`).Scan(&id, &started, &cost, &model, &effort, &provider, &unknown); err != nil {
			return err
		}
		if id != "old-session" || started != 1 || cost != 12000 || model != "sonnet" || effort != "high" || provider != "claude" || unknown != 0 {
			t.Fatal("old session was not preserved as Claude")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
