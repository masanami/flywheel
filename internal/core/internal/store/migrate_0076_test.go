package store

import (
	"path/filepath"
	"testing"
)

func TestMigrations_0076_HoldQuestionTitle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 75)
	db, err := Open(path, migrationsUpTo(t, 76))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if v := userVersion(t, db); v != 76 {
		t.Fatalf("version = %d, want 76", v)
	}
	if required, ok := tableColumnInfo(t, db, "hold")["question_title"]; !ok || required {
		t.Fatal("expected nullable hold.question_title")
	}
}
