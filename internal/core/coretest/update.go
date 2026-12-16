package coretest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// CreateStoreAtSchema creates a real historical schema for update tests.
func CreateStoreAtSchema(t *testing.T, workspace string, version int) {
	t.Helper()
	path := dbPathFor(workspace)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	migrations, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path, migrations[:version])
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// InspectUpdateSchema reads a historical store without migrating it.
func InspectUpdateSchema(t *testing.T, database string) int {
	t.Helper()
	v, err := store.InspectUpdate(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// LegacyQuestionWorkspace は移行前の実スキーマに未回答・回答済み・閉鎖済みの保留を置く。
func LegacyQuestionWorkspace(t *testing.T, version int) string {
	t.Helper()
	ws := t.TempDir()
	CreateStoreAtSchema(t, ws, version)
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenExisting(dbPathFor(ws), ms[:version])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	err = db.Write(context.Background(), func(tx *sql.Tx) error {
		const at = "2026-11-22T00:00:00.000Z"
		const opts = `[{"id":"o1","label":"はい","description":"進める"},{"id":"o2","label":"いいえ","description":"戻す"}]`
		if _, err := tx.Exec(`INSERT INTO challenge(title,status,reporter,created_at,updated_at) VALUES ('旧課題','awaiting_human','tester',?,?)`, at, at); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO hold(challenge_id,question,from_status,raised_at,options,option_required,answer,answer_option,answered_at,answered_by,answered_channel,answered_verification,closed_at) VALUES
 (1,'未回答','unclassified',?,?,1,NULL,NULL,NULL,NULL,NULL,NULL,NULL),
 (1,'回答済み','unclassified',?,?,0,'いいえ','o2',?,'tester','ui','none',NULL),
 (1,'閉鎖済み','unclassified',?,?,0,NULL,NULL,NULL,NULL,NULL,NULL,?)`, at, opts, at, opts, at, at, opts, at)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return ws
}
