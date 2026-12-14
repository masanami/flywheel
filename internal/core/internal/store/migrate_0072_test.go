package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// SV の仮決めの表（provisional_decision）を足す移行（版 72）。過去の対処の記録から行を作らない。
const migrationProvisionalDecision = 72

func TestMigrations_0072_ProvisionalDecision_CreatesAnEmptyTableFromExistingActions(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationProvisionalDecision-1)
	old, err := Open(path, migrationsUpTo(t, migrationProvisionalDecision-1))
	if err != nil {
		t.Fatal(err)
	}
	if tableExists(t, old, "provisional_decision") {
		t.Fatal("provisional_decision exists before the migration")
	}
	insertChallenge(t, old, "a")
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO cycle (id, trigger, started_at, budget_usd) VALUES (1, 'manual', '2026-01-01T00:00:00.000Z', 100)`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at, questions)
			VALUES (1, 1, 'child_question', 'answer', 'f', '', '[]', 'executed', '2026-01-01T00:00:00.000Z', '[{"question":"q","answer":"a","basis":[]}]')`)
		return err
	}); err != nil {
		t.Fatalf("seed an old executed answer action: %v", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationProvisionalDecision))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationProvisionalDecision {
		t.Errorf("user_version = %d, want %d", got, migrationProvisionalDecision)
	}
	if !tableExists(t, db, "provisional_decision") {
		t.Fatal("provisional_decision does not exist after the migration")
	}
	var rows, actions int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM provisional_decision`).Scan(&rows); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT COUNT(*) FROM supervisor_action`).Scan(&actions)
	}); err != nil {
		t.Fatal(err)
	}
	if rows != 0 || actions != 1 {
		t.Errorf("provisional_decision rows = %d (want 0), supervisor_action rows = %d (want 1 kept)", rows, actions)
	}
	info := tableColumnInfo(t, db, "provisional_decision")
	for col, wantNotNull := range map[string]bool{
		"challenge_id": true, "task_id": false, "supervisor_action_id": true, "question_index": false, "kind": true,
		"questions": true, "decision": true, "basis": true, "recorded_at": true, "status": true,
		"confirmed_at": false, "confirmed_route": false, "confirmed_method": false, "confirmed_session": false,
		"confirmed_quote": false, "correction": false,
	} {
		if notNull, ok := info[col]; !ok || notNull != wantNotNull {
			t.Errorf("provisional_decision.%s: present=%v notnull=%v, want notnull=%v", col, ok, notNull, wantNotNull)
		}
	}
	err = db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, kind, questions, decision, basis, recorded_at, status)
			VALUES (1, 1, 'answer', '[]', 'd', '[]', '2026-01-01T00:00:00.000Z', 'bogus')`)
		return err
	})
	if err == nil {
		t.Error("a status outside pending/confirmed/corrected was accepted")
	}
}
