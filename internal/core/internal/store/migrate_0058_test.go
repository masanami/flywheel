package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// スキーマ版 57 のストアを開くと 0058 が当たり、slot.attention_at が足されて、過去の行は NULL のまま残る（#1556）。
func TestMigrations_0058_SlotAttentionAt(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	old, err := Open(path, migrationsUpTo(t, 57))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tableColumnInfo(t, old, "slot")["attention_at"]; ok {
		t.Fatal("slot.attention_at exists before the migration")
	}
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO slot (repo, provider, path, state, attention_reason) VALUES ('r', 'clone', '/a', 'needs_attention', 'x')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, migrationsUpTo(t, 58))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != 58 {
		t.Errorf("user_version = %d, want 58", got)
	}
	if _, ok := tableColumnInfo(t, db, "slot")["attention_at"]; !ok {
		t.Fatal("slot.attention_at is missing after the migration")
	}
	var g sql.NullString
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT attention_at FROM slot WHERE id = 1`).Scan(&g)
	}); err != nil {
		t.Fatal(err)
	}
	if g.Valid {
		t.Errorf("attention_at of a past row = %q, want NULL", g.String)
	}
}
