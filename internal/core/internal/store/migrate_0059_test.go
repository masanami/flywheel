package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// スキーマ版 58 のストアを開くと 0059 が当たり、goal の表が足される。状態は active・withdrawn の 2 値だけを受ける。
func TestMigrations_0059_Goal(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	old, err := Open(path, migrationsUpTo(t, 58))
	if err != nil {
		t.Fatal(err)
	}
	if len(tableColumnInfo(t, old, "goal")) != 0 {
		t.Fatal("goal exists before the migration")
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, migrationsUpTo(t, 59))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	cols := tableColumnInfo(t, db, "goal")
	for _, c := range []string{"id", "statement", "due_date", "status", "withdraw_reason", "created_at", "updated_at", "withdrawn_at"} {
		if _, ok := cols[c]; !ok {
			t.Errorf("goal.%s missing", c)
		}
	}
	err = db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO goal (statement, status, created_at, updated_at) VALUES ('s', 'active', 't', 't')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO goal (statement, status, created_at, updated_at) VALUES ('s', 'bogus', 't', 't')`)
		return err
	})
	if err == nil {
		t.Error("status outside active|withdrawn was accepted")
	}
}

// スキーマ版 59 のストアを開くと 0060 が当たり、challenge_goal の表が足される。同じ課題と目標の組は 2 行にならない。
func TestMigrations_0060_ChallengeGoal(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	old, err := Open(path, migrationsUpTo(t, 59))
	if err != nil {
		t.Fatal(err)
	}
	if len(tableColumnInfo(t, old, "challenge_goal")) != 0 {
		t.Fatal("challenge_goal exists before the migration")
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, migrationsUpTo(t, 60))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	cols := tableColumnInfo(t, db, "challenge_goal")
	for _, c := range []string{"challenge_id", "goal_id", "created_at"} {
		if _, ok := cols[c]; !ok {
			t.Errorf("challenge_goal.%s missing", c)
		}
	}
	err = db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO goal (statement, status, created_at, updated_at) VALUES ('s', 'active', 't', 't')`); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO challenge (title, description, done_criteria, status, reporter, created_at, updated_at, version) VALUES ('t', '', '', 'unclassified', 'r', 't', 't', 1)`); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO challenge_goal (challenge_id, goal_id, created_at) VALUES (1, 1, 't')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO challenge_goal (challenge_id, goal_id, created_at) VALUES (1, 1, 't')`)
		return err
	})
	if err == nil {
		t.Error("the same (challenge, goal) pair was accepted twice")
	}
}
