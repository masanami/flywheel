package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupUpdateIncludesWALWithoutMigrating(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")
	s, err := Open(path, v1OnlyMigrations(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	insertChallenge(t, s, "committed in WAL")
	if info, err := os.Stat(path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("WAL fixture: %v", err)
	}
	dest := filepath.Join(dir, "backup.db")
	if made, err := BackupUpdate(ctx, path, dest, 2); err != nil || !made {
		t.Fatalf("backup: %v, %v", made, err)
	}
	if version, err := InspectUpdate(ctx, path); err != nil || version != 1 {
		t.Fatalf("source migrated: %d %v", version, err)
	}
	b, err := OpenExisting(dest, v1OnlyMigrations(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	if count := countChallenges(t, b); count != 1 {
		t.Fatalf("backup lost WAL content: %d", count)
	}
	if _, err := BackupUpdate(ctx, path, dest, 2); err == nil {
		t.Fatal("overwrote previous backup")
	}
}

func TestBackupUpdateNoBackupIfSchemaSameOrTooNew(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path, dest := filepath.Join(dir, "live.db"), filepath.Join(dir, "backup.db")
	s, err := Open(path, v1OnlyMigrations(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, target := range []int{0, 1} {
		made, err := BackupUpdate(ctx, path, dest, target)
		if made || (target == 0 && !errors.Is(err, ErrTooNew)) || (target == 1 && err != nil) {
			t.Fatalf("target %d: %v %v", target, made, err)
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatalf("unexpected backup: %v", err)
		}
	}
}

func TestBackupUpdateRejectsActiveCycle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path, dest := filepath.Join(dir, "live.db"), filepath.Join(dir, "backup.db")
	copyProdStore(t, path) // 最新の版まで適用済みの雛形の複製（flywheel#1534）
	s, err := Open(path, prodMigrations(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO cycle (trigger, started_at, budget_usd) VALUES ('manual', 'now', 1)")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectUpdate(ctx, path); !errors.Is(err, ErrUpdateActive) {
		t.Fatalf("active inspection: %v", err)
	}
	if made, err := BackupUpdate(ctx, path, dest, 100); made || !errors.Is(err, ErrUpdateActive) {
		t.Fatalf("active backup: %v %v", made, err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("unexpected backup: %v", err)
	}
}

func TestInspectUpdateMissingDoesNotCreateStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.db")
	if _, err := InspectUpdate(context.Background(), path); err == nil {
		t.Fatal("accepted missing store")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("created missing store: %v", err)
	}
}

func TestInspectUpdateRejectsChatReplyAndPendingPrompt(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "live.db")
	copyProdStore(t, path) // 最新の版まで適用済みの雛形の複製（flywheel#1534）
	db, err := Open(path, prodMigrations(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	write := func(query string) {
		t.Helper()
		if err := db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(query)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	write("INSERT INTO chat_session (id, engine_session, started_at) VALUES (1, 'session', 'now')")
	write("INSERT INTO chat_message (id, session_id, role, body, state, created_at) VALUES (1, 1, 'orchestrator', '', 'replying', 'now')")
	if _, err := InspectUpdate(ctx, path); !errors.Is(err, ErrUpdateActive) {
		t.Fatalf("active reply allowed: %v", err)
	}
	write("UPDATE chat_message SET state = 'done' WHERE id = 1")
	if _, err := InspectUpdate(ctx, path); err != nil {
		t.Fatalf("completed reply blocked: %v", err)
	}
	write("INSERT INTO chat_prompt (message_id, request_id, kind, tool, target, state, created_at) VALUES (1, 'id', 'permission', 'tool', 'target', 'pending', 'now')")
	if _, err := InspectUpdate(ctx, path); !errors.Is(err, ErrUpdateActive) {
		t.Fatalf("pending prompt allowed: %v", err)
	}
	write("UPDATE chat_prompt SET state = 'answered'")
	if _, err := InspectUpdate(ctx, path); err != nil {
		t.Fatalf("resolved prompt blocked: %v", err)
	}
}

func TestVerifyUpdateImageAcceptsFutureSchemaWithDifferentTables(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "future.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE entirely_new_model (id INTEGER PRIMARY KEY); PRAGMA user_version = 999"); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectUpdate(ctx, path); err == nil {
		t.Fatal("old activity checks unexpectedly understood the future schema")
	}
	if err := VerifyUpdateImage(ctx, path, 999); err != nil {
		t.Fatalf("future SQLite image rejected: %v", err)
	}
	if err := VerifyUpdateImage(ctx, path, 998); err == nil {
		t.Fatal("wrong schema accepted")
	}
}

// 待ち（レビュー・回答・予算の待ち）の委譲も終わっていない作業として扱う。
func TestInspectUpdateRejectsWaitingDelegation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "live.db")
	copyProdStore(t, path) // 最新の版まで適用済みの雛形の複製（flywheel#1534）
	db, err := Open(path, prodMigrations(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	insertChallenge(t, db, "t")
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO run (kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket)
			VALUES ('contract', 1, 1, 's', 1, 'h', '2026-11-01T00:00:00.000Z', '2026-11-01T00:00:00.000Z', '2026-11-01T00:00:01.000Z', 'success', 1, 'impl')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd, started_at, observed_at)
			VALUES (1, 'tool', 'ext-1', 1, 'waiting', 'レビュー待ち', 0, 5000000, '2026-11-01T00:00:00.000Z', '2026-11-01T00:00:00.000Z')`)
		return err
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := InspectUpdate(ctx, path); !errors.Is(err, ErrUpdateActive) {
		t.Fatalf("waiting delegation accepted: %v", err)
	}
}
