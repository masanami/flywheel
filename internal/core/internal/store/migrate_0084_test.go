package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// 完了の承認のアンケートの答えの表 completion_survey を足す移行（版 84）。
const migrationCompletionSurvey = 84

// 版 83 のストアに行を作ってから移行すると、既存の行は保たれ、新しい表は空で、決まった値だけを受ける。
func TestMigrations_0084_CompletionSurvey_KeepsExistingRowsAndCreatesAnEmptyTable(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationCompletionSurvey-1)
	old, err := Open(path, migrationsUpTo(t, migrationCompletionSurvey-1))
	if err != nil {
		t.Fatal(err)
	}
	if len(tableColumnInfo(t, old, "completion_survey")) != 0 {
		t.Fatal("completion_survey exists before the migration")
	}
	insertChallenge(t, old, "a")
	insertChallenge(t, old, "b")
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationCompletionSurvey))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationCompletionSurvey {
		t.Errorf("user_version = %d, want %d", got, migrationCompletionSurvey)
	}
	var challenges, rows int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM challenge`).Scan(&challenges); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT COUNT(*) FROM completion_survey`).Scan(&rows)
	}); err != nil {
		t.Fatal(err)
	}
	if challenges != 2 || rows != 0 {
		t.Fatalf("challenges = %d (want 2), completion_survey rows = %d (want 0)", challenges, rows)
	}

	const at = "2026-12-01T00:00:00.000Z"
	insert := func(cid int, answer string, reason any) error {
		return db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO completion_survey (challenge_id, answer, reason, answered_at, updated_at) VALUES (?, ?, ?, ?, ?)`, cid, answer, reason, at, at)
			return err
		})
	}
	if err := insert(1, "fair", "too_much"); err != nil {
		t.Errorf("fair with a reason was rejected: %v", err)
	}
	if err := insert(2, "good", nil); err != nil {
		t.Errorf("good without a reason was rejected: %v", err)
	}
	for name, err := range map[string]error{
		"a second row for the same challenge": insert(1, "poor", nil),
		"an unknown answer":                   insert(2, "great", nil),
		"an unknown reason":                   insert(2, "poor", "boring"),
		"a good answer with a reason":         insert(2, "good", "too_much"),
		"a missing challenge":                 insert(99, "poor", nil),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
