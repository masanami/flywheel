package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// 仮決め（provisional_decision）に推奨による仮決めの印（by_recommendation）を足す移行（版 73）。既存の行は偽（0）になる。
const migrationProvisionalByRecommendation = 73

func TestMigrations_0073_ProvisionalByRecommendation_ExistingRowsAreFalse(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationProvisionalByRecommendation-1)
	old, err := Open(path, migrationsUpTo(t, migrationProvisionalByRecommendation-1))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tableColumnInfo(t, old, "provisional_decision")["by_recommendation"]; ok {
		t.Fatal("by_recommendation exists before the migration")
	}
	insertChallenge(t, old, "a")
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO cycle (id, trigger, started_at, budget_usd) VALUES (1, 'manual', '2026-01-01T00:00:00.000Z', 100)`); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at, questions)
			VALUES (1, 1, 'child_question', 'answer', 'f', '', '[]', 'executed', '2026-01-01T00:00:00.000Z', '[{"question":"q","answer":"a","basis":[]}]')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, question_index, kind, questions, decision, basis, recorded_at, status)
			VALUES (1, 1, 0, 'answer', '["q"]', 'a', '[]', '2026-01-01T00:00:00.000Z', 'pending')`)
		return err
	}); err != nil {
		t.Fatalf("seed an old provisional decision: %v", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationProvisionalByRecommendation))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationProvisionalByRecommendation {
		t.Errorf("user_version = %d, want %d", got, migrationProvisionalByRecommendation)
	}
	if notNull, ok := tableColumnInfo(t, db, "provisional_decision")["by_recommendation"]; !ok || !notNull {
		t.Errorf("by_recommendation: present=%v notnull=%v, want a NOT NULL column", ok, notNull)
	}
	var marks, rows int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM provisional_decision`).Scan(&rows); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT COUNT(*) FROM provisional_decision WHERE by_recommendation = 0`).Scan(&marks)
	}); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || marks != 1 {
		t.Errorf("rows = %d, rows with by_recommendation = 0: %d, want 1 and 1 (the old row is false)", rows, marks)
	}
	err = db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, question_index, kind, questions, decision, basis, by_recommendation, recorded_at, status)
			VALUES (1, 1, 1, 'answer', '[]', 'd', '[]', 2, '2026-01-01T00:00:00.000Z', 'pending')`)
		return err
	})
	if err == nil {
		t.Error("a by_recommendation outside 0/1 was accepted")
	}
}
