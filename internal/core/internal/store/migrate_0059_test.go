package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// スキーマ版 58 のストアを開くと 0059 が当たり、goal の表が足される。状態は active・withdrawn の 2 値だけを受ける。
func TestMigrations_0059_Goal(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	old, err := Open(path, migrationsUpTo(t, 58))
	if err != nil {
		t.Fatal(err)
	}
	if len(tableColumnInfo(t, old, "goal")) != 0 {
		t.Fatal("goal exists before the migration")
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, migrationsUpTo(t, 59))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	cols := tableColumnInfo(t, db, "goal")
	for _, c := range []string{"id", "statement", "due_date", "status", "withdraw_reason", "created_at", "updated_at", "withdrawn_at"} {
		if _, ok := cols[c]; !ok {
			t.Errorf("goal.%s missing", c)
		}
	}
	err = db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO goal (statement, status, created_at, updated_at) VALUES ('s', 'active', 't', 't')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO goal (statement, status, created_at, updated_at) VALUES ('s', 'bogus', 't', 't')`)
		return err
	})
	if err == nil {
		t.Error("status outside active|withdrawn was accepted")
	}
}
