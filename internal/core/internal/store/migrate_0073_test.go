package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// 仮決めを直した後の操作の列（correction_effect・correction_challenge_id）を足す移行（版 73）。
const migrationProvisionalCorrection = 73

func TestMigrations_0073_ProvisionalCorrection_AddsTheColumnsAndKeepsExistingRowsNull(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationProvisionalCorrection-1)
	old, err := Open(path, migrationsUpTo(t, migrationProvisionalCorrection-1))
	if err != nil {
		t.Fatal(err)
	}
	insertChallenge(t, old, "a")
	insertChallenge(t, old, "b")
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO cycle (id, trigger, started_at, budget_usd) VALUES (1, 'manual', '2026-01-01T00:00:00.000Z', 100)`); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at, questions)
			VALUES (1, 1, 'child_question', 'answer', 'f', '', '[]', 'executed', '2026-01-01T00:00:00.000Z', '[{"question":"q","answer":"a","basis":[]}]')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, kind, questions, decision, basis, recorded_at, status)
			VALUES (1, 1, 'answer', '[]', 'd', '[]', '2026-01-01T00:00:00.000Z', 'pending')`)
		return err
	}); err != nil {
		t.Fatalf("seed a pending provisional decision: %v", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationProvisionalCorrection))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationProvisionalCorrection {
		t.Errorf("user_version = %d, want %d", got, migrationProvisionalCorrection)
	}
	info := tableColumnInfo(t, db, "provisional_decision")
	for _, col := range []string{"correction", "correction_effect", "correction_challenge_id"} {
		if notNull, ok := info[col]; !ok || notNull {
			t.Errorf("provisional_decision.%s: present=%v notnull=%v, want a nullable column", col, ok, notNull)
		}
	}
	var effect, challenge sql.NullString
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT correction_effect, correction_challenge_id FROM provisional_decision WHERE id = 1`).Scan(&effect, &challenge)
	}); err != nil {
		t.Fatal(err)
	}
	if effect.Valid || challenge.Valid {
		t.Errorf("existing row: correction_effect=%v correction_challenge_id=%v, want both NULL", effect, challenge)
	}
	exec := func(q string, args ...any) error {
		return db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(q, args...)
			return err
		})
	}
	// 直していない行（pending）には、操作も課題も入れられない。
	if err := exec(`UPDATE provisional_decision SET correction_effect = 'none' WHERE id = 1`); err == nil {
		t.Error("a correction_effect on a pending row was accepted")
	}
	if err := exec(`UPDATE provisional_decision SET status = 'corrected', correction_effect = 'bogus' WHERE id = 1`); err == nil {
		t.Error("a correction_effect outside replan/new_challenge/none was accepted")
	}
	for _, c := range []struct {
		name, set string
		ok        bool
	}{
		{"none without a challenge", `correction_effect = 'none', correction_challenge_id = NULL`, true},
		{"replan without a challenge", `correction_effect = 'replan', correction_challenge_id = NULL`, true},
		{"new_challenge with a challenge", `correction_effect = 'new_challenge', correction_challenge_id = 2`, true},
		{"new_challenge without a challenge", `correction_effect = 'new_challenge', correction_challenge_id = NULL`, false},
		{"none with a challenge", `correction_effect = 'none', correction_challenge_id = 2`, false},
		{"replan with a challenge", `correction_effect = 'replan', correction_challenge_id = 2`, false},
		{"a challenge without an effect", `correction_effect = NULL, correction_challenge_id = 2`, false},
		{"new_challenge pointing at a missing challenge", `correction_effect = 'new_challenge', correction_challenge_id = 999`, false},
	} {
		err := exec(`UPDATE provisional_decision SET status = 'corrected', ` + c.set + ` WHERE id = 1`)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want success=%v", c.name, err, c.ok)
		}
	}
}
