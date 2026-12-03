package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/masanami/flywheel/internal/core/internal/store"
	_ "modernc.org/sqlite"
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

// leaveStaleWAL は db に、移行の後の書き込み（user_version を 999 にする）だけを含む WAL を残す。
// 自動の checkpoint を止めて書き、WAL を控えてから閉じ（閉じると checkpoint して WAL を消す）、控えを戻す。
// 残った WAL は、次に開いた接続が復旧して当てる（当たれば user_version が 999 に見える）。
func leaveStaleWAL(t *testing.T, db string) {
	t.Helper()
	conn, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA wal_autocheckpoint=0", "PRAGMA user_version=999"} {
		if _, err := conn.Exec(q); err != nil {
			_ = conn.Close()
			t.Fatal(err)
		}
	}
	wal, err := os.ReadFile(db + "-wal")
	if err != nil || len(wal) == 0 {
		_ = conn.Close()
		t.Fatalf("no WAL to leave behind: %d bytes, %v", len(wal), err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db+"-wal", wal, 0o600); err != nil {
		t.Fatal(err)
	}
}

// 置換の後の移行が 1 件でも失敗したら、その更新で移行したストアをすべて控えから戻し、旧バイナリを戻す。
// A・B・C のうち B が失敗したとき、移行に成功した A も元の版へ戻り、旧バイナリが残る。
// 移行の後に残った古い WAL は戻したストアに当たらない。戻したストアはファイルの同一性（device・inode）と
// 権限を保つので、止めたサーバーが控えた同一性の照合（RestoreUpdateFleet）を再起動のときに通る。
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
	if err := os.Chmod(storeDBPath(workspaces[0].Path), 0o640); err != nil {
		t.Fatal(err)
	}
	modes := map[string]os.FileMode{}
	for _, ws := range workspaces {
		info, err := os.Stat(storeDBPath(ws.Path))
		if err != nil {
			t.Fatal(err)
		}
		modes[ws.Path] = info.Mode()
	}
	frozen, err := FreezeUpdateFleet(workspaces)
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
		if _, err := MigrateWorkspace(ctx, workspace); err != nil {
			return err
		}
		if workspace == workspaces[0].Path {
			leaveStaleWAL(t, storeDBPath(workspace))
		}
		return nil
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
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Stat(db + suffix); !os.IsNotExist(err) {
				t.Fatalf("%s%s remains after restore (err=%v)", ws.Name, suffix, err)
			}
		}
		info, err := os.Stat(db)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != modes[ws.Path] {
			t.Fatalf("%s mode after restore = %v; want %v", ws.Name, info.Mode(), modes[ws.Path])
		}
	}
	if _, err := RestoreUpdateFleet(frozen); err != nil {
		t.Fatalf("a restarted server would refuse the restored stores: %v", err)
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

// 更新の排他を受け継いだ migrate（更新が起動する子）は、ワークスペース側の控えを取らずに移行する
// （更新がインストールの updates の下に控えを持つ）。普通の排他・排他なしでは控えを取る。
func TestMigrateWorkspaceUnderLease_UpdateLeaseTakesNoWorkspaceBackup(t *testing.T) {
	ctx := context.Background()
	latest, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	lease, err := AcquireInstallationLease(stateDir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	if lease.HeldByUpdate() {
		t.Fatal("the update's own lease is not an inherited one")
	}
	inherited, err := syscall.Dup(int(lease.file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	adopted, err := (&ManagedInstallation{StateDir: stateDir}).AdoptUpdateLease(strconv.Itoa(inherited))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adopted.Close() }()

	ws := closedStoreAtSchema(t, t.TempDir(), latest-1)
	res, err := MigrateWorkspaceUnderLease(ctx, ws.Path, adopted)
	if err != nil {
		t.Fatal(err)
	}
	if res.Backup != "" || res.FromVersion != latest-1 || res.ToVersion != latest {
		t.Fatalf("result = %+v, want migrated without a workspace backup", res)
	}
	if _, err := os.Stat(filepath.Join(ws.Path, flywheelDirName, migrationBackupDirName)); !os.IsNotExist(err) {
		t.Fatalf("workspace backup directory exists under the update lease (err=%v)", err)
	}
	if v, err := store.InspectUpdate(ctx, storeDBPath(ws.Path)); err != nil || v != latest {
		t.Fatalf("schema = %d, %v; want %d", v, err, latest)
	}

	// 更新が自分で取った排他（受け継いだものでない）と、排他なしでは控えを取る。
	for _, l := range []*InstallationLease{lease, nil} {
		other := closedStoreAtSchema(t, t.TempDir(), latest-1)
		if res, err := MigrateWorkspaceUnderLease(ctx, other.Path, l); err != nil || res.Backup == "" {
			t.Fatalf("migrate under lease %v = %+v, %v; want a workspace backup", l, res, err)
		}
	}
}

// 移行の途中で失敗した migrate の誤りは、移行の前に取った控えのパスを含む（手で戻せるように）。
func TestMigrateWorkspace_FailureNamesTheBackup(t *testing.T) {
	ctx := context.Background()
	latest, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	ws := closedStoreAtSchema(t, t.TempDir(), latest-1)
	// 次の移行の文を版を上げずに当てておき、移行を失敗させる（列・表を足す移行は 2 回目で失敗する）。
	migrations, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(storeDBPath(ws.Path), migrations[:latest-1])
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(migrations[latest-1].SQL)
		return err
	}); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = MigrateWorkspace(ctx, ws.Path)
	if err == nil {
		t.Fatal("migration succeeded; want a failure")
	}
	entries, rerr := os.ReadDir(filepath.Join(ws.Path, flywheelDirName, migrationBackupDirName))
	if rerr != nil || len(entries) != 1 {
		t.Fatalf("backups = %v, %v; want one", entries, rerr)
	}
	backup := filepath.Join(ws.Path, flywheelDirName, migrationBackupDirName, entries[0].Name())
	if !strings.Contains(err.Error(), backup) || !errors.Is(err, ErrStoreError) {
		t.Fatalf("error = %v; want a store error naming %s", err, backup)
	}
}
