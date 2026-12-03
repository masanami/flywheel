package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// closedStoreAtSchema は version のストアを dir に作って閉じる。
func closedStoreAtSchema(t *testing.T, dir string, version int) FleetWorkspace {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(storeDBPath(dir)), 0o700); err != nil {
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
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return FleetWorkspace{Name: filepath.Base(dir), Path: dir}
}

// 置換の後の移行が 1 件でも失敗したら、その更新で移行したストアをすべて控えから戻し、旧バイナリを戻す。
// A・B・C のうち B が失敗したとき、移行に成功した A も元の版へ戻り、旧バイナリが残る。
func TestMigrateOrRollback_OneFailureRestoresEveryStoreAndTheOldExecutable(t *testing.T) {
	ctx := context.Background()
	latest, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	var workspaces []FleetWorkspace
	for _, name := range []string{"a", "b", "c"} {
		workspaces = append(workspaces, closedStoreAtSchema(t, filepath.Join(root, name), latest-1))
	}
	stateDir := t.TempDir()
	lease, err := AcquireInstallationLease(stateDir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	backupDir := t.TempDir()
	binDir := t.TempDir()
	record := &InstalledUpdate{BackupDir: backupDir, Executable: filepath.Join(binDir, "flywheel"),
		PreviousBinary: filepath.Join(backupDir, "flywheel"), TargetSchema: latest}
	if err := os.WriteFile(record.Executable, []byte("new"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.PreviousBinary, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	record.Workspaces, err = PrepareUpdateWorkspaces(ctx, workspaces, latest, latest, backupDir)
	if err != nil {
		t.Fatal(err)
	}

	failing := workspaces[1].Path
	var ran []string
	orig := runUpdateMigration
	runUpdateMigration = func(ctx context.Context, _, workspace, _ string, l *os.File) error {
		if l == nil {
			t.Error("the live migration must receive the update lease")
		}
		ran = append(ran, workspace)
		if workspace == failing {
			return errors.New("injected migration failure")
		}
		_, err := MigrateWorkspace(ctx, workspace)
		return err
	}
	defer func() { runUpdateMigration = orig }()

	err = lease.migrateOrRollback(ctx, record, true)
	var rolledBack *UpdateRolledBackError
	if !errors.As(err, &rolledBack) {
		t.Fatalf("migrateOrRollback() error = %v, want UpdateRolledBackError", err)
	}
	if len(rolledBack.Failures) != 1 || !strings.Contains(rolledBack.Failures[0], failing) {
		t.Fatalf("failures = %v, want only %s", rolledBack.Failures, failing)
	}
	if len(ran) != 3 {
		t.Fatalf("attempted %v, want every workspace so that all failures are reported", ran)
	}
	for _, ws := range workspaces {
		db := storeDBPath(ws.Path)
		if v, err := store.InspectUpdate(ctx, db); err != nil || v != latest-1 {
			t.Fatalf("%s schema = %d, %v; want restored %d", ws.Name, v, err, latest-1)
		}
		for _, suffix := range []string{"-wal", "-shm"} {
			if _, err := os.Stat(db + suffix); !os.IsNotExist(err) {
				t.Fatalf("%s%s remains after restore (err=%v)", ws.Name, suffix, err)
			}
		}
	}
	if got, err := os.ReadFile(record.Executable); err != nil || string(got) != "old" {
		t.Fatalf("executable = %q, %v; want the previous executable restored", got, err)
	}
}

// 巻き戻しそのものが失敗したら、手で直す手順（update.json・旧バイナリ・控え）を返す。
func TestMigrateOrRollback_FailedRollbackReportsManualRecovery(t *testing.T) {
	ctx := context.Background()
	latest, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	ws := closedStoreAtSchema(t, t.TempDir(), latest-1)
	lease, err := AcquireInstallationLease(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	backupDir := t.TempDir()
	record := &InstalledUpdate{BackupDir: backupDir, Executable: filepath.Join(t.TempDir(), "flywheel"),
		PreviousBinary: filepath.Join(backupDir, "missing-flywheel"), TargetSchema: latest}
	record.Workspaces, err = PrepareUpdateWorkspaces(ctx, []FleetWorkspace{ws}, latest, latest, backupDir)
	if err != nil {
		t.Fatal(err)
	}
	orig := runUpdateMigration
	runUpdateMigration = func(context.Context, string, string, string, *os.File) error { return errors.New("injected") }
	defer func() { runUpdateMigration = orig }()
	err = lease.migrateOrRollback(ctx, record, true)
	var rolledBack *UpdateRolledBackError
	if err == nil || errors.As(err, &rolledBack) {
		t.Fatalf("error = %v, want a rollback failure", err)
	}
	for _, want := range []string{"Manual recovery", filepath.Join(backupDir, "update.json"), record.PreviousBinary, record.Workspaces[0].Backup} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error does not mention %q:\n%v", want, err)
		}
	}
}

// 更新が子へ渡す排他（同じ open file description）は、子で受け継いで排他のまま使える。排他を持たない FD は、
// 更新が排他を持っている間は受け継げない（ぶつかる）。
func TestAdoptUpdateLease_AcceptsOnlyTheUpdatesOwnLock(t *testing.T) {
	stateDir := t.TempDir()
	m := &ManagedInstallation{StateDir: stateDir}
	lease, err := AcquireInstallationLease(stateDir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	// 子が受け継ぐ FD は親の FD の複製（同じ open file description）。
	inherited, err := syscall.Dup(int(lease.file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	adopted, err := m.AdoptUpdateLease(strconv.Itoa(inherited))
	if err != nil {
		t.Fatalf("AdoptUpdateLease(inherited) error = %v", err)
	}
	_ = adopted.Close()
	// 受け継いだ側が閉じても、親の排他は残る（普通のコマンドは入れない）。
	if l, err := AcquireInstallationLease(stateDir, false); !errors.Is(err, ErrUpdateInUse) {
		_ = l.Close()
		t.Fatalf("command lease after child close = %v, want ErrUpdateInUse", err)
	}
	// 別に開いた FD は、親が排他を持つ間は受け継げない。
	f, err := os.OpenFile(filepath.Join(stateDir, "installation.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	other, err := syscall.Dup(int(f.Fd()))
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if l, err := m.AdoptUpdateLease(strconv.Itoa(other)); !errors.Is(err, ErrUpdateInUse) {
		_ = l.Close()
		t.Fatalf("AdoptUpdateLease(unrelated) error = %v, want ErrUpdateInUse", err)
	}
	// 他のファイルの FD は拒否する。
	g, err := os.CreateTemp(stateDir, "other-")
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := syscall.Dup(int(g.Fd()))
	_ = g.Close()
	if err != nil {
		t.Fatal(err)
	}
	if l, err := m.AdoptUpdateLease(strconv.Itoa(wrong)); err == nil {
		_ = l.Close()
		t.Fatal("AdoptUpdateLease accepted a descriptor of another file")
	}
}
