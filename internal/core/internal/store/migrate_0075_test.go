package store

import (
	"path/filepath"
	"testing"
)

func TestMigrations_0075_HoldQuestionTitle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 74)
	db, err := Open(path, migrationsUpTo(t, 75))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if v := userVersion(t, db); v != 75 {
		t.Fatalf("version = %d, want 75", v)
	}
	if required, ok := tableColumnInfo(t, db, "hold")["question_title"]; !ok || required {
		t.Fatal("expected nullable hold.question_title")
	}
}
