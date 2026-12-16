package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrations_0077_RequestDocumentPrototypeName(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 76)
	old, err := Open(path, migrationsUpTo(t, 76))
	if err != nil {
		t.Fatal(err)
	}
	const at = "2026-12-16T00:00:00.000Z"
	hash := strings.Repeat("0", 64)
	err = old.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('課題', 'unclassified', 'alice', ?, ?)`, at, at); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO request_document (challenge_id, body, fingerprint, created_at) VALUES (1, '本文', ?, ?)`, hash, at)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, 77))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if v := userVersion(t, db); v != 77 {
		t.Fatalf("version = %d, want 77", v)
	}
	if required, ok := tableColumnInfo(t, db, "request_document")["prototype_name"]; !ok || required {
		t.Fatal("expected nullable request_document.prototype_name")
	}
	err = db.Read(ctx, func(tx *sql.Tx) error {
		var body, fp string
		var name sql.NullString
		if err := tx.QueryRow(`SELECT body, fingerprint, prototype_name FROM request_document WHERE challenge_id = 1`).Scan(&body, &fp, &name); err != nil {
			return err
		}
		if body != "本文" || fp != hash || name.Valid {
			t.Fatalf("existing row = %q, %q, %v; want the body and hash kept and prototype_name NULL", body, fp, name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE request_document SET prototype_name = '' WHERE challenge_id = 1`); err == nil {
			t.Error("an empty prototype_name must be rejected")
		}
		_, err := tx.Exec(`UPDATE request_document SET prototype_name = 'notify' WHERE challenge_id = 1`)
		return err
	})
	if err != nil {
		t.Fatalf("a name must be accepted: %v", err)
	}
}
