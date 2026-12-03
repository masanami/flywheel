package coretest

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// CreateStoreAtSchema creates a real historical schema for update tests.
func CreateStoreAtSchema(t *testing.T, workspace string, version int) {
	t.Helper()
	path := dbPathFor(workspace)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	migrations, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path, migrations[:version])
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// InspectUpdateSchema reads a historical store without migrating it.
func InspectUpdateSchema(t *testing.T, database string) int {
	t.Helper()
	v, err := store.InspectUpdate(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
