package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrations_0050_ChatRuntimeKeepsExistingSession(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 49) // 旧い版までの適用済みの雛形の複製（flywheel#1534）
	old, err := Open(path, migrationsUpTo(t, 49))
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO chat_session (engine_session, engine_started, started_at, engine_cost_total)
			VALUES ('33333333-3333-4333-8333-333333333333', 1, '2026-11-22T00:00:00.000Z', 12000)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path, migrationsUpTo(t, 50))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()
	if err := upgraded.Read(ctx, func(tx *sql.Tx) error {
		var model, effort, actual, actualEffort, measured string
		var started, cost, tokens, window int
		if err := tx.QueryRow(`SELECT engine_started, engine_cost_total, model, effort, actual_model, actual_effort, context_input_tokens, context_window, usage_measured_at FROM chat_session`).Scan(
			&started, &cost, &model, &effort, &actual, &actualEffort, &tokens, &window, &measured); err != nil {
			return err
		}
		if started != 1 || cost != 12000 || model != "" || effort != "" || actual != "" || actualEffort != "" || measured != "" || tokens != 0 || window != 0 {
			t.Errorf("migration changed existing session or incorrectly populated metadata")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
