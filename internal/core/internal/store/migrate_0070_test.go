package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// 計画の欄「取り込み元の範囲」の列（版 70）。challenge.source_issue_scope。
const migrationSourceIssueScopeVersion = 70

// AC-d677a1c1: 列を足す移行の後、移行の前からある課題の source_issue_scope は NULL。ほかの列の値は変わらず、'whole'・'partial' 以外は入れられない。
func TestMigrations_0070_ChallengeSourceIssueScope(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationSourceIssueScopeVersion-1)
	old, err := Open(path, migrationsUpTo(t, migrationSourceIssueScopeVersion-1))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tableColumnInfo(t, old, "challenge")["source_issue_scope"]; ok {
		t.Fatal("challenge.source_issue_scope exists before the migration")
	}
	insertChallenge(t, old, "a")
	insertChallenge(t, old, "b")
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationSourceIssueScopeVersion))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationSourceIssueScopeVersion {
		t.Errorf("user_version = %d, want %d", got, migrationSourceIssueScopeVersion)
	}
	if notNull, ok := tableColumnInfo(t, db, "challenge")["source_issue_scope"]; !ok || notNull {
		t.Errorf("challenge.source_issue_scope: present=%v notnull=%v, want a nullable column", ok, notNull)
	}
	var total, nulls int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*), COUNT(*) - COUNT(source_issue_scope) FROM challenge`).Scan(&total, &nulls)
	}); err != nil {
		t.Fatal(err)
	}
	if total != 2 || nulls != 2 {
		t.Errorf("challenges = %d, NULL source_issue_scope = %d, want 2 and 2", total, nulls)
	}
	for _, v := range []string{"whole", "partial"} {
		if err := db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE challenge SET source_issue_scope = ? WHERE id = 1`, v)
			return err
		}); err != nil {
			t.Errorf("writing %q: %v", v, err)
		}
	}
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET source_issue_scope = 'some' WHERE id = 1`)
		return err
	}); err == nil {
		t.Error("source_issue_scope = 'some' was accepted, want a CHECK failure")
	}
}
