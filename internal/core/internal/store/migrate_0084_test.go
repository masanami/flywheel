package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// 会話に名前の列（版 84）を足す移行。いまの行（開いている会話と閉じた会話）の値は変わらず、名前は空の文字列になる。
func TestMigrations_0084_ChatSessionName_ExistingRowsKeepValuesAndGetEmptyName(t *testing.T) {
	const prev, at = 83, "2026-12-01T00:00:00.000Z"
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, prev)
	old, err := Open(path, migrationsUpTo(t, prev))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tableColumnInfo(t, old, "chat_session")["name"]; ok {
		t.Fatal("name exists before the migration")
	}
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at, engine, model) VALUES ('closed-1', 1, '` + at + `', '` + at + `', 'codex', 'm1')`,
			`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at) VALUES ('open-1', 0, '` + at + `', NULL)`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, migrationsUpTo(t, 84))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != 84 {
		t.Errorf("user_version = %d, want 84", got)
	}
	if notNull, ok := tableColumnInfo(t, db, "chat_session")["name"]; !ok || !notNull {
		t.Errorf("chat_session.name: exists=%v notNull=%v, want a NOT NULL column", ok, notNull)
	}
	type row struct {
		engineStarted       bool
		closed              sql.NullString
		engine, model, name string
		startedAt           string
	}
	got := map[string]row{}
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT engine_session, engine_started, closed_at, engine, model, name, started_at FROM chat_session`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			var r row
			if err := rows.Scan(&id, &r.engineStarted, &r.closed, &r.engine, &r.model, &r.name, &r.startedAt); err != nil {
				return err
			}
			got[id] = r
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if r := got["closed-1"]; !r.engineStarted || !r.closed.Valid || r.closed.String != at || r.engine != "codex" || r.model != "m1" || r.name != "" || r.startedAt != at {
		t.Errorf("closed row = %+v, want its values unchanged and an empty name", r)
	}
	if r := got["open-1"]; r.engineStarted || r.closed.Valid || r.engine != "claude" || r.name != "" || r.startedAt != at {
		t.Errorf("open row = %+v, want its values unchanged and an empty name", r)
	}
	if len(got) != 2 {
		t.Errorf("rows = %d, want 2", len(got))
	}
}
