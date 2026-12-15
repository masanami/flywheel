package store

import (
	"path/filepath"
	"testing"
)

func TestMigrations_0074_HoldQuestionTitle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 73)
	db, err := Open(path, migrationsUpTo(t, 74))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if v := userVersion(t, db); v != 74 {
		t.Fatalf("version = %d, want 74", v)
	}
	if required, ok := tableColumnInfo(t, db, "hold")["question_title"]; !ok || required {
		t.Fatal("expected nullable hold.question_title")
	}
}
