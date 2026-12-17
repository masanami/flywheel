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

	"github.com/masanami/flywheel/internal/core/internal/store"
)

var allIgnoreLines = []string{"flywheel.db", "flywheel.db-wal", "flywheel.db-shm", "runs/", "worktrees/", "flow/", "specs/", "requirements/", "request-inbox/", "migration-backup/", "benchmark/", "export.json"}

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
	want := []string{"flywheel.db-wal", "flywheel.db-shm", "specs/", "requirements/", "request-inbox/", "migration-backup/", "benchmark/", "export.json"}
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
	copyInitTemplate(t, ws) // Init 済みの雛形の複製（flywheel#1534）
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
	copyInitTemplate(t, ws) // Init 済みの雛形の複製（flywheel#1534）
	setUserVersion(t, storeDBPath(ws), latest+1)
	writeIgnore(t, ws, "mine\n")
	if _, err := MigrateWorkspace(context.Background(), ws); err == nil {
		t.Fatal("migrated a too-new store")
	}
	if got := readIgnore(t, ws); got != "mine\n" {
		t.Fatalf(".gitignore = %q", got)
	}
}

// adoptedUpdateLease は更新の排他を受け継いだ子と同じ lease（HeldByUpdate）を返す。
func adoptedUpdateLease(t *testing.T) *InstallationLease {
	t.Helper()
	stateDir := t.TempDir()
	lease, err := AcquireInstallationLease(stateDir, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	fd, err := syscall.Dup(int(lease.file.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	adopted, err := (&ManagedInstallation{StateDir: stateDir}).AdoptUpdateLease(strconv.Itoa(fd))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = adopted.Close() })
	return adopted
}

// 更新のために移行する子は .gitignore を変えない（巻き戻した更新で行だけが残らない）。
func TestMigrateWorkspaceUnderLease_UpdateMigrationLeavesGitignoreUnchanged(t *testing.T) {
	ctx := context.Background()
	latest, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	adopted := adoptedUpdateLease(t)
	ws := closedStoreAtSchema(t, t.TempDir(), latest-1)
	writeIgnore(t, ws.Path, "mine\n")
	res, err := MigrateWorkspaceUnderLease(ctx, ws.Path, adopted)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.GitignoreAdded) != 0 || readIgnore(t, ws.Path) != "mine\n" {
		t.Fatalf("added = %v, .gitignore = %q", res.GitignoreAdded, readIgnore(t, ws.Path))
	}
	if v := readSchemaVersionForTest(t, ws.Path); v != latest {
		t.Fatalf("schema = %d, want %d", v, latest)
	}
}

// 移行がすべて済んだ後の .gitignore の回（MarkUpdateGitignorePass）は行を足し、足せなければ失敗し、
// 移行の要るストアは移行しない。
func TestMigrateWorkspaceUnderLease_GitignorePass(t *testing.T) {
	ctx := context.Background()
	latest, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	adopted := adoptedUpdateLease(t)
	adopted.MarkUpdateGitignorePass()

	current := closedStoreAtSchema(t, t.TempDir(), latest)
	writeIgnore(t, current.Path, "mine\n")
	res, err := MigrateWorkspaceUnderLease(ctx, current.Path, adopted)
	if err != nil || !slices.Equal(res.GitignoreAdded, allIgnoreLines) {
		t.Fatalf("res = %+v, %v", res, err)
	}

	old := closedStoreAtSchema(t, t.TempDir(), latest-1)
	writeIgnore(t, old.Path, "mine\n")
	if _, err := MigrateWorkspaceUnderLease(ctx, old.Path, adopted); err == nil {
		t.Fatal("the .gitignore pass migrated a store")
	}
	if v := readSchemaVersionForTest(t, old.Path); v != latest-1 || readIgnore(t, old.Path) != "mine\n" {
		t.Fatalf("schema = %d, .gitignore = %q", v, readIgnore(t, old.Path))
	}

	broken := closedStoreAtSchema(t, t.TempDir(), latest)
	// ディレクトリにして、読めも書けもしないようにする。
	if err := os.Mkdir(gitignorePath(broken.Path), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateWorkspaceUnderLease(ctx, broken.Path, adopted); err == nil {
		t.Fatal("no error for a .gitignore that cannot be updated")
	}
	if _, err := MigrateWorkspace(ctx, broken.Path); err == nil {
		t.Fatal("standalone migrate ignored the failure")
	}
}

// 受け継いだ排他でない lease では印を付けず、単独の migrate と同じく控えを取って移行し、行を足す。
func TestMarkUpdateGitignorePass_IgnoredOnALeaseNotInheritedFromAnUpdate(t *testing.T) {
	latest, err := LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	var nilLease *InstallationLease
	nilLease.MarkUpdateGitignorePass() // panic しない
	own, err := AcquireInstallationLease(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = own.Close() }()
	own.MarkUpdateGitignorePass()
	ws := closedStoreAtSchema(t, t.TempDir(), latest-1)
	writeIgnore(t, ws.Path, "mine\n")
	res, err := MigrateWorkspaceUnderLease(context.Background(), ws.Path, own)
	if err != nil {
		t.Fatal(err)
	}
	if res.Backup == "" || readSchemaVersionForTest(t, ws.Path) != latest || !strings.Contains(readIgnore(t, ws.Path), "\nflow/\n") {
		t.Fatalf("res = %+v, .gitignore = %q", res, readIgnore(t, ws.Path))
	}
}

func readSchemaVersionForTest(t *testing.T, ws string) int {
	t.Helper()
	v, err := store.ReadSchemaVersion(context.Background(), storeDBPath(ws))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAddMissingGitignoreLines_Matching(t *testing.T) {
	ws := t.TempDir()
	// 打ち消した行（利用者の判断）・CRLF・末尾のスペースは同じとみなす。先頭の空白と末尾のタブは別の行（Git が無視しない）。
	const before = "!specs/\r\n!/requirements\r\nruns/  \r\n flow/\r\nworktrees/\t\r\n#flywheel.db\r\n"
	writeIgnore(t, ws, before)
	added, err := AddMissingGitignoreLines(ws)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"flywheel.db", "flywheel.db-wal", "flywheel.db-shm", "worktrees/", "flow/", "request-inbox/", "migration-backup/", "benchmark/", "export.json"}
	if !slices.Equal(added, want) {
		t.Fatalf("added = %v, want %v", added, want)
	}
	if got := readIgnore(t, ws); got != before+strings.Join(want, "\n")+"\n" {
		t.Fatalf(".gitignore = %q", got)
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
		copyInitTemplate(t, ws) // Init 済みの雛形の複製（flywheel#1534）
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

// 版の置き換えで移行がすべて済んだ後は、移行の要否に関わらず全ワークスペースで新しいバイナリの
// .gitignore の回を呼び、足した行を返し、失敗は警告にする。
func TestAddGitignoreLinesWithNewBinary_RunsEveryWorkspaceAndReportsFailures(t *testing.T) {
	lease, err := AcquireInstallationLease(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	var ran []string
	orig := runUpdateGitignore
	runUpdateGitignore = func(_ context.Context, exe, ws, _ string, l *os.File) ([]string, error) {
		if exe != "new" || l == nil {
			t.Errorf("exe=%q lease=%v", exe, l)
		}
		ran = append(ran, ws)
		switch ws {
		case "/a":
			return nil, os.ErrPermission
		case "/b":
			return []string{"flow/"}, nil
		}
		return nil, nil
	}
	defer func() { runUpdateGitignore = orig }()
	added, warnings := lease.addGitignoreLinesWithNewBinary(context.Background(), &InstalledUpdate{Executable: "new",
		Workspaces: []UpdateWorkspaceBackup{{Workspace: "/a"}, {Workspace: "/b", Backup: "x"}, {Workspace: "/c"}, {Workspace: ""}}})
	if !slices.Equal(ran, []string{"/a", "/b", "/c"}) || len(warnings) != 1 || !strings.Contains(warnings[0], "/a") {
		t.Fatalf("ran=%v warnings=%v", ran, warnings)
	}
	if len(added) != 1 || added[0].Workspace != "/b" || !slices.Equal(added[0].Added, []string{"flow/"}) {
		t.Fatalf("added = %+v", added)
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

// export.json の行（S5）: 無い .gitignore には足し、ほかの行は変えず、既にある・打ち消した行（!export.json）があれば足さない。
// update（AddFleetGitignoreLines）と migrate（MigrateWorkspace）の両方が同じ仕組みを通る。
func TestExportJSONLine_UpdateAndMigrate(t *testing.T) {
	cases := []struct {
		name, before string
		wantAdded    bool
	}{
		{"missing", "mine\n" + strings.Join(allIgnoreLines[:len(allIgnoreLines)-1], "\n") + "\n", true},
		{"present", "mine\n" + strings.Join(allIgnoreLines, "\n") + "\n", false},
		{"negated", "mine\n" + strings.Join(allIgnoreLines[:len(allIgnoreLines)-1], "\n") + "\n!export.json\n", false},
	}
	for _, c := range cases {
		for _, op := range []string{"update", "migrate"} {
			t.Run(c.name+"/"+op, func(t *testing.T) {
				ws := t.TempDir()
				copyInitTemplate(t, ws)
				writeIgnore(t, ws, c.before)
				var added []string
				if op == "update" {
					for _, u := range AddFleetGitignoreLines(context.Background(), []FleetWorkspace{{Path: ws}}) {
						if u.Err != nil {
							t.Fatal(u.Err)
						}
						added = append(added, u.Added...)
					}
				} else {
					res, err := MigrateWorkspace(context.Background(), ws)
					if err != nil {
						t.Fatal(err)
					}
					added = res.GitignoreAdded
				}
				want := c.before
				if c.wantAdded {
					want += "export.json\n"
					if !slices.Equal(added, []string{"export.json"}) {
						t.Fatalf("added = %v", added)
					}
				} else if len(added) != 0 {
					t.Fatalf("added = %v", added)
				}
				if got := readIgnore(t, ws); got != want {
					t.Fatalf(".gitignore = %q, want %q", got, want)
				}
			})
		}
	}
}
