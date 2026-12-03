package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

func updateWorkspaceFixture(t *testing.T, version int) (FleetWorkspace, *store.DB) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Dir(storeDBPath(dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	migrations, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(storeDBPath(dir), migrations[:version])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return FleetWorkspace{Name: filepath.Base(dir), Path: dir}, db
}

func TestPrepareUpdateWorkspacesBacksUpOnlyMigratingStores(t *testing.T) {
	ctx := context.Background()
	current, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	old, _ := updateWorkspaceFixture(t, current-1)
	upToDate, _ := updateWorkspaceFixture(t, current)
	backupDir := t.TempDir()
	records, err := PrepareUpdateWorkspaces(ctx, []FleetWorkspace{old, upToDate, old}, current, current, backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].SchemaVersion != current-1 || records[0].Backup == "" ||
		records[1].SchemaVersion != current || records[1].Backup != "" {
		t.Fatalf("unexpected backup manifest: %+v", records)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected backup files: %v %v", entries, err)
	}
	for _, record := range records {
		if version, err := store.InspectUpdate(ctx, record.Database); err != nil || version != record.SchemaVersion {
			t.Fatalf("source schema changed: %d %v", version, err)
		}
	}
}

func TestPrepareUpdateWorkspacesChecksAllBeforeBackup(t *testing.T) {
	ctx := context.Background()
	current, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	old, _ := updateWorkspaceFixture(t, current-1)
	busy, db := updateWorkspaceFixture(t, current)
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO cycle (trigger, started_at, budget_usd) VALUES ('manual', 'now', 1)")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	backupDir := t.TempDir()
	if _, err := PrepareUpdateWorkspaces(ctx, []FleetWorkspace{old, busy}, current, current, backupDir); !errors.Is(err, store.ErrUpdateActive) {
		t.Fatalf("active workspace not rejected: %v", err)
	}
	if entries, err := os.ReadDir(backupDir); err != nil || len(entries) != 0 {
		t.Fatalf("preflight created backups: %v %v", entries, err)
	}
}

func TestRestoreUpdateFleetRejectsReplacedDatabase(t *testing.T) {
	current, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	ws, db := updateWorkspaceFixture(t, current)
	frozen, err := FreezeUpdateFleet([]FleetWorkspace{ws})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreUpdateFleet(frozen); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	path := storeDBPath(ws.Path)
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreUpdateFleet(frozen); err == nil {
		t.Fatal("restart accepted an unprotected replacement DB")
	}
}
