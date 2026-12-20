package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// 計画・対話の AI への指示の変更の記録の表 instruction_record を足す移行（版 84）。
const migrationInstructionRecord = 84

// 版 83 のストアに行を作ってから移行すると、既存の行は保たれ、新しい表は空で、決まった値だけを受ける。
func TestMigrations_0084_InstructionRecord_KeepsExistingRowsAndCreatesAnEmptyTable(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationInstructionRecord-1)
	old, err := Open(path, migrationsUpTo(t, migrationInstructionRecord-1))
	if err != nil {
		t.Fatal(err)
	}
	if len(tableColumnInfo(t, old, "instruction_record")) != 0 {
		t.Fatal("instruction_record exists before the migration")
	}
	insertChallenge(t, old, "a")
	insertChallenge(t, old, "b")
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationInstructionRecord))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationInstructionRecord {
		t.Errorf("user_version = %d, want %d", got, migrationInstructionRecord)
	}
	var challenges, records int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM challenge`).Scan(&challenges); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT COUNT(*) FROM instruction_record`).Scan(&records)
	}); err != nil {
		t.Fatal(err)
	}
	if challenges != 2 || records != 0 {
		t.Fatalf("challenges = %d (want 2), instruction_record rows = %d (want 0)", challenges, records)
	}

	const at = "2026-12-01T00:00:00.000Z"
	h := strings.Repeat("a", 64)
	insert := func(target, kind string, p, sha any) error {
		return db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO instruction_record (target, kind, path, content_sha256, recorded_at) VALUES (?, ?, ?, ?, ?)`, target, kind, p, sha, at)
			return err
		})
	}
	for name, err := range map[string]error{
		"planner flywheel":                insert("planner", "flywheel", nil, h),
		"chat user document":              insert("chat", "user_document", "CLAUDE.md", h),
		"user document that is absent":    insert("chat", "user_document", "AGENTS.md", nil),
		"user document in a subdirectory": insert("planner", "user_document", "positions/harness.md", h),
	} {
		if err != nil {
			t.Errorf("%s was rejected: %v", name, err)
		}
	}
	for name, err := range map[string]error{
		"an unknown target":             insert("spec_draft", "flywheel", nil, h),
		"an unknown kind":               insert("chat", "other", nil, h),
		"a flywheel row with a path":    insert("chat", "flywheel", "CLAUDE.md", h),
		"a flywheel row without a hash": insert("chat", "flywheel", nil, nil),
		"an absolute path":              insert("chat", "user_document", "/Users/x/CLAUDE.md", h),
		"an empty path":                 insert("chat", "user_document", "", h),
		"a hash that is not 64 letters": insert("chat", "user_document", "CLAUDE.md", "abc"),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
