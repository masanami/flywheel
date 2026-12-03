package core

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

var allIgnoreLines = []string{"flywheel.db", "flywheel.db-wal", "flywheel.db-shm", "runs/", "worktrees/", "flow/", "specs/", "requirements/", "migration-backup/"}

func gitignorePath(ws string) string { return filepath.Join(ws, flywheelDirName, ".gitignore") }

func writeIgnore(t *testing.T, ws, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(ws, flywheelDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gitignorePath(ws), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readIgnore(t *testing.T, ws string) string {
	t.Helper()
	data, err := os.ReadFile(gitignorePath(ws))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAddMissingGitignoreLines_AppendsOnlyMissingAndKeepsExistingLines(t *testing.T) {
	ws := t.TempDir()
	// 利用者の行・順序の違う行・別の書き方の行・末尾の改行なし。
	const before = "# mine\nruns/\n/flywheel.db\n*.log\n/flow\nworktrees\n!keep.log"
	writeIgnore(t, ws, before)
	added, err := AddMissingGitignoreLines(ws)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"flywheel.db-wal", "flywheel.db-shm", "specs/", "requirements/", "migration-backup/"}
	if !slices.Equal(added, want) {
		t.Fatalf("added = %v, want %v", added, want)
	}
	if got := readIgnore(t, ws); got != before+"\n"+strings.Join(want, "\n")+"\n" {
		t.Fatalf(".gitignore = %q", got)
	}
	after := readIgnore(t, ws)
	if added, err := AddMissingGitignoreLines(ws); err != nil || len(added) != 0 || readIgnore(t, ws) != after {
		t.Fatalf("second call added %v, %v", added, err)
	}
}

func TestAddMissingGitignoreLines_CreatesTheInitContentWhenAbsent(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, flywheelDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	added, err := AddMissingGitignoreLines(ws)
	if err != nil || !slices.Equal(added, allIgnoreLines) {
		t.Fatalf("added = %v, %v", added, err)
	}
	if got := readIgnore(t, ws); got != gitignoreContents {
		t.Fatalf(".gitignore = %q", got)
	}
}

// 移行が要らないストアでも migrate は足りない行を足し、開くだけでは足さない。
func TestMigrateWorkspace_CurrentStoreGetsMissingLinesButOpeningDoesNot(t *testing.T) {
	ws := t.TempDir()
	if _, err := Init(ws); err != nil {
		t.Fatal(err)
	}
	writeIgnore(t, ws, "mine\n")
	s, err := OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if got := readIgnore(t, ws); got != "mine\n" {
		t.Fatalf("opening changed .gitignore: %q", got)
	}
	res, err := MigrateWorkspace(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.GitignoreAdded, allIgnoreLines) || readIgnore(t, ws) != "mine\n"+strings.Join(allIgnoreLines, "\n")+"\n" {
		t.Fatalf("added = %v, .gitignore = %q", res.GitignoreAdded, readIgnore(t, ws))
	}
}

func TestMigrateWorkspace_TooNewStoreLeavesGitignoreUnchanged(t *testing.T) {
	latest, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	if _, err := Init(ws); err != nil {
		t.Fatal(err)
	}
	setUserVersion(t, storeDBPath(ws), latest+1)
	writeIgnore(t, ws, "mine\n")
	if _, err := MigrateWorkspace(context.Background(), ws); err == nil {
		t.Fatal("migrated a too-new store")
	}
	if got := readIgnore(t, ws); got != "mine\n" {
		t.Fatalf(".gitignore = %q", got)
	}
}

// 行を足せないとき、migrate は失敗する。ただし更新の子が移行した回は、更新全体を巻き戻させないために成功する
// （その後の、移行が要らない回では失敗して更新が警告を出せる）。
func TestMigrateWorkspaceUnderLease_UnwritableGitignore(t *testing.T) {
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
	fd, err := syscall.Dup(int(lease.file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	adopted, err := (&ManagedInstallation{StateDir: stateDir}).AdoptUpdateLease(strconv.Itoa(fd))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adopted.Close() }()

	ws := closedStoreAtSchema(t, t.TempDir(), latest-1)
	// ディレクトリにして、読めも書けもしないようにする。
	if err := os.Mkdir(gitignorePath(ws.Path), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateWorkspaceUnderLease(ctx, ws.Path, adopted); err != nil {
		t.Fatalf("migrating child of an update failed: %v", err)
	}
	if _, err := MigrateWorkspaceUnderLease(ctx, ws.Path, adopted); err == nil {
		t.Fatal("no error for a current store whose .gitignore cannot be updated")
	}
	if _, err := MigrateWorkspace(ctx, ws.Path); err == nil {
		t.Fatal("standalone migrate ignored the failure")
	}
}

func TestAddFleetGitignoreLines_SkipsMissingAndTooNewStores(t *testing.T) {
	latest, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	current, newer, broken := t.TempDir(), t.TempDir(), t.TempDir()
	missing := filepath.Join(t.TempDir(), "gone")
	for _, ws := range []string{current, newer, broken} {
		if _, err := Init(ws); err != nil {
			t.Fatal(err)
		}
		writeIgnore(t, ws, "mine\n")
	}
	setUserVersion(t, storeDBPath(newer), latest+1)
	if err := os.Remove(gitignorePath(broken)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(gitignorePath(broken), 0o755); err != nil {
		t.Fatal(err)
	}
	got := AddFleetGitignoreLines(context.Background(), []FleetWorkspace{{Path: missing}, {Path: newer}, {Path: broken}, {Path: current}, {Path: current}})
	if len(got) != 2 || got[0].Workspace != broken || got[0].Err == nil || got[1].Workspace != current || got[1].Err != nil || !slices.Equal(got[1].Added, allIgnoreLines) {
		t.Fatalf("results = %+v", got)
	}
	if readIgnore(t, newer) != "mine\n" {
		t.Fatal("changed a too-new workspace")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("created a missing workspace: %v", err)
	}
}

// 版の置き換えの後は、移行の要否に関わらず全ワークスペースで新しいバイナリの migrate を呼び、失敗は警告にする。
func TestAddGitignoreLinesWithNewBinary_RunsEveryWorkspaceAndReportsFailures(t *testing.T) {
	lease, err := AcquireInstallationLease(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	var ran []string
	orig := runUpdateMigration
	runUpdateMigration = func(_ context.Context, exe, ws, _ string, l *os.File) error {
		if exe != "new" || l == nil {
			t.Errorf("exe=%q lease=%v", exe, l)
		}
		ran = append(ran, ws)
		if ws == "/a" {
			return os.ErrPermission
		}
		return nil
	}
	defer func() { runUpdateMigration = orig }()
	warnings := lease.addGitignoreLinesWithNewBinary(context.Background(), &InstalledUpdate{Executable: "new",
		Workspaces: []UpdateWorkspaceBackup{{Workspace: "/a"}, {Workspace: "/b", Backup: "x"}}})
	if !slices.Equal(ran, []string{"/a", "/b"}) || len(warnings) != 1 || !strings.Contains(warnings[0], "/a") {
		t.Fatalf("ran=%v warnings=%v", ran, warnings)
	}
}

func setUserVersion(t *testing.T, db string, version int) {
	t.Helper()
	conn, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Exec("PRAGMA user_version=" + strconv.Itoa(version)); err != nil {
		t.Fatal(err)
	}
}
