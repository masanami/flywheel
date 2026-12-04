package core_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

func TestApplyInstalledUpdateReplacesAndRetainsOldBinary(t *testing.T) {
	ctx := context.Background()
	const oldCommit = "0123456789abcdef0123456789abcdef01234567"
	const newCommit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	schema, err := core.LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	oldFixture := coretest.ReleaseVersionBinaryFixture(t, runtime.GOOS, runtime.GOARCH, oldCommit, schema)
	newFixture := coretest.ReleaseVersionBinaryFixture(t, runtime.GOOS, runtime.GOARCH, newCommit, schema)
	old, err := os.ReadFile(oldFixture)
	if err != nil {
		t.Fatal(err)
	}
	newBinary, err := os.ReadFile(newFixture)
	if err != nil {
		t.Fatal(err)
	}
	source := testReleaseDownloader(func(_ context.Context, _, asset, dir string) error {
		if err := os.WriteFile(filepath.Join(dir, asset), newBinary, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, asset+".sha256"), []byte(fmt.Sprintf("%x\n", sha256.Sum256(newBinary))), 0o600)
	})

	exe := filepath.Join(t.TempDir(), "flywheel")
	if err := os.WriteFile(exe, old, 0o700); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	core.CopyInitTemplate(t, ws) // Init 済みの雛形の複製（flywheel#1534）
	state := t.TempDir()
	l, err := core.AcquireInstallationLease(state, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	release := core.ReleaseInfo{Tag: "v1.2.3", Commit: newCommit}
	current := core.VersionInfo{Commit: oldCommit, SchemaVersion: schema, Time: "2026-12-01T00:00:00Z"}
	workspaces := []core.FleetWorkspace{{Name: "test", Path: ws}}
	record, err := l.ApplyInstalledUpdate(ctx, source, release, exe, current, workspaces)
	if err != nil {
		t.Fatal(err)
	}
	if record.TargetCommit != newCommit || len(record.Workspaces) != 1 || record.Workspaces[0].Backup != "" {
		t.Fatalf("unexpected record: %+v", record)
	}
	for path, want := range map[string][]byte{exe: newBinary, record.PreviousBinary: old} {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("wrong contents at %s: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(record.BackupDir, "update.json")); err != nil {
		t.Fatal(err)
	}

	// A failed candidate verification does not replace the installed image.
	current.Commit = newCommit
	release.Commit = oldCommit
	if _, err := l.ApplyInstalledUpdate(ctx, source, release, exe, current, workspaces); err == nil {
		t.Fatal("accepted a candidate with mismatched commit")
	}
	got, err := os.ReadFile(exe)
	if err != nil || !bytes.Equal(got, newBinary) {
		t.Fatalf("failed update changed executable: %v", err)
	}

	// A candidate that claims a schema change but cannot actually migrate
	// a disposable copy is rejected before replacement.
	const migrationCommit = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	migrationFixture := coretest.ReleaseVersionBinaryFixture(t, runtime.GOOS, runtime.GOARCH, migrationCommit, schema+1)
	newBinary, err = os.ReadFile(migrationFixture)
	if err != nil {
		t.Fatal(err)
	}
	release.Commit = migrationCommit
	release.Tag = "v1.2.4"
	dbPath := filepath.Join(ws, ".flywheel", "flywheel.db")
	before, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	record, err = l.ApplyInstalledUpdate(ctx, source, release, exe, current, workspaces)
	if err == nil || record != nil {
		t.Fatalf("invalid migration candidate applied: %+v %v", record, err)
	}
	after, err := os.ReadFile(dbPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("update itself changed the workspace: %v", err)
	}
	got, err = os.ReadFile(exe)
	if err != nil || bytes.Equal(got, newBinary) {
		t.Fatalf("invalid migration binary replaced the old executable: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(state, "updates"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("failed attempt left incomplete backups: %v %v", entries, err)
	}

}

func TestApplyInstalledUpdateRequiresExclusiveLease(t *testing.T) {
	l, err := core.AcquireInstallationLease(t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if _, err := l.ApplyInstalledUpdate(context.Background(), nil, core.ReleaseInfo{}, "", core.VersionInfo{}, nil); err == nil {
		t.Fatal("shared lease allowed apply")
	}
}
