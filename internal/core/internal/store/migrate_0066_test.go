package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// スキーマ版 65 のストアを開くと 0066 が当たり、表 request_document が足されて空のまま、既存の課題・要求の記録の行は変わらず、版は 66 になる。
func TestMigrations_0066_RequestDocument(t *testing.T) {
	const ts = "'2026-12-01T00:00:00Z'"
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	old, err := Open(path, migrationsUpTo(t, 65))
	if err != nil {
		t.Fatal(err)
	}
	if len(tableColumnInfo(t, old, "request_document")) != 0 {
		t.Fatal("request_document exists before the migration")
	}
	insertChallenge(t, old, "a")
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO requirement (origin, title, evidence_path, created_at) VALUES ('manual', 'r', '.flywheel/requirements/RQ-1.md', ` + ts + `)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, 66))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != 66 {
		t.Errorf("user_version = %d, want 66", got)
	}
	cols := tableColumnInfo(t, db, "request_document")
	for name, notNull := range map[string]bool{"challenge_id": false, "requirement_id": false, "body": true, "fingerprint": true, "created_at": true} {
		if nn, ok := cols[name]; !ok || nn != notNull {
			t.Errorf("request_document.%s: present=%v notnull=%v, want notnull=%v", name, ok, nn, notNull)
		}
	}
	var docs, challenges, requirements int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		for q, dst := range map[string]*int{
			`SELECT COUNT(*) FROM request_document`: &docs, `SELECT COUNT(*) FROM challenge`: &challenges, `SELECT COUNT(*) FROM requirement`: &requirements,
		} {
			if err := tx.QueryRow(q).Scan(dst); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if docs != 0 || challenges != 1 || requirements != 1 {
		t.Errorf("request_document = %d rows, challenge = %d, requirement = %d, want 0/1/1", docs, challenges, requirements)
	}

	// 指す先は課題か要求の記録のどちらか 1 つだけで、指す先ごとに 1 件まで。ハッシュは 64 桁。
	fp := strings.Repeat("0", 64)
	for name, q := range map[string][]any{
		"both":       {`INSERT INTO request_document (challenge_id, requirement_id, body, fingerprint, created_at) VALUES (1, 1, 'x', '` + fp + `', ` + ts + `)`},
		"neither":    {`INSERT INTO request_document (body, fingerprint, created_at) VALUES ('x', '` + fp + `', ` + ts + `)`},
		"short-hash": {`INSERT INTO request_document (challenge_id, body, fingerprint, created_at) VALUES (1, 'x', 'abc', ` + ts + `)`},
	} {
		if err := db.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(q[0].(string)); return err }); err == nil {
			t.Errorf("%s: the row was accepted", name)
		}
	}
	ok := `INSERT INTO request_document (challenge_id, body, fingerprint, created_at) VALUES (1, 'x', '` + fp + `', ` + ts + `)`
	if err := db.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(ok); return err }); err != nil {
		t.Fatalf("a valid row was rejected: %v", err)
	}
	if err := db.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(ok); return err }); err == nil {
		t.Error("a second document for the same challenge was accepted")
	}
}
