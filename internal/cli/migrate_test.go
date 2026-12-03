package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

func runCLIForMigrateTest(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runWithLookPath(args, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))
	return code, stdout.String(), stderr.String()
}

// 古いストアは、読み取りを含むストアを開くどのコマンドでも黙って移行されず、store_too_old（終了コード 2）で止まる。
// 明示の migrate だけが移行する。
func TestStoreTooOld_CommandsDoNotMigrateButMigrateDoes(t *testing.T) {
	dir := t.TempDir()
	latest, err := core.LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	coretest.CreateStoreAtSchema(t, dir, latest-1)
	db := dir + "/.flywheel/flywheel.db"
	before := snapshotStoreFiles(t, db)

	for _, args := range [][]string{{"list"}, {"status"}, {"init"}, {"export", "--out", dir + "/x.json"}} {
		code, _, stderr := runCLIForMigrateTest(t, append(append([]string{}, args...), "--workspace", dir, "--json")...)
		if code != 2 || !strings.Contains(stderr, `"code":"store_too_old"`) {
			t.Errorf("args=%v exit=%d stderr=%s, want exit 2 store_too_old", args, code, stderr)
		}
		if after := snapshotStoreFiles(t, db); after != before {
			t.Fatalf("args=%v changed the store files: before=%+v after=%+v", args, before, after)
		}
	}

	code, _, stderr := runCLIForMigrateTest(t, "migrate", "--workspace", dir, "--json")
	if code != 0 {
		t.Fatalf("migrate exit=%d stderr=%s", code, stderr)
	}
	if got := coretest.InspectUpdateSchema(t, db); got != latest {
		t.Fatalf("schema after migrate = %d, want %d", got, latest)
	}
	if code, _, stderr := runCLIForMigrateTest(t, "list", "--workspace", dir, "--json"); code != 0 {
		t.Fatalf("list after migrate exit=%d stderr=%s", code, stderr)
	}
}

func TestMigrate_MissingStoreIsNotCreated(t *testing.T) {
	dir := t.TempDir()
	code, _, stderr := runCLIForMigrateTest(t, "migrate", "--workspace", dir, "--json")
	if code != 2 || !strings.Contains(stderr, `"code":"store_not_found"`) {
		t.Fatalf("exit=%d stderr=%s, want store_not_found", code, stderr)
	}
}

// --workspace の無い migrate は、親ディレクトリにストアがあっても遡らずに usage_error で止まり、何も移行しない
// （開発中の作業ツリーから稼働中のストアに当たる経路を残さない）。
func TestMigrate_RequiresWorkspaceFlagAndNeverSearchesParents(t *testing.T) {
	dir := t.TempDir()
	latest, err := core.LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	coretest.CreateStoreAtSchema(t, dir, latest-1)
	sub := dir + "/sub"
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	t.Setenv(core.WorkspaceEnvVar, dir)
	code, _, stderr := runCLIForMigrateTest(t, "migrate", "--json")
	if code != 2 || !strings.Contains(stderr, `"code":"usage_error"`) {
		t.Fatalf("migrate without --workspace exit=%d stderr=%s, want usage_error", code, stderr)
	}
	if got := coretest.InspectUpdateSchema(t, dir+"/.flywheel/flywheel.db"); got != latest-1 {
		t.Fatalf("schema = %d, want %d (unchanged)", got, latest-1)
	}
}

// migrate は移行の前に控え（移行前の版の 1 ファイル）を .flywheel/migration-backup/ の下へ取る。
// 古い内容の .gitignore（migration-backup/ の行が無い）には、控えを書く前に行を足す（ストア全体の写しを Git に見せない）。
func TestMigrate_BacksUpBeforeMigrating(t *testing.T) {
	dir := t.TempDir()
	latest, err := core.LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	coretest.CreateStoreAtSchema(t, dir, latest-1)
	gitignore := filepath.Join(dir, ".flywheel", ".gitignore")
	const oldGitignore = "flywheel.db\nflywheel.db-wal\nflywheel.db-shm\nruns/\n"
	if err := os.WriteFile(gitignore, []byte(oldGitignore), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCLIForMigrateTest(t, "migrate", "--workspace", dir, "--json")
	if code != 0 {
		t.Fatalf("migrate exit=%d stderr=%s", code, stderr)
	}
	var res view.MigrateResponse
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("decode %q: %v", stdout, err)
	}
	if res.FromVersion != latest-1 || res.ToVersion != latest || filepath.Dir(res.Backup) != filepath.Join(dir, ".flywheel", "migration-backup") {
		t.Fatalf("response = %+v", res)
	}
	if got := coretest.InspectUpdateSchema(t, res.Backup); got != latest-1 {
		t.Fatalf("backup schema = %d, want %d", got, latest-1)
	}
	if data, err := os.ReadFile(gitignore); err != nil || !strings.HasPrefix(string(data), oldGitignore) || !strings.Contains(string(data), "\nmigration-backup/\n") {
		t.Fatalf(".gitignore = %q, %v; want the old lines plus migration-backup/", data, err)
	}
	if data, err := os.ReadFile(gitignore); err != nil || !strings.Contains(string(data), "\nflow/\n") {
		t.Fatalf(".gitignore = %q, %v; want every missing init line", data, err)
	}
	if !slices.Contains(res.GitignoreAdded, "flow/") || slices.Contains(res.GitignoreAdded, "runs/") {
		t.Fatalf("gitignore_added = %v", res.GitignoreAdded)
	}
	// 移行済みなら控えを取らず、何も変えない（足した行は空の配列）。
	code, stdout, stderr = runCLIForMigrateTest(t, "migrate", "--workspace", dir, "--json")
	if code != 0 || !strings.Contains(stdout, `"backup":""`) || !strings.Contains(stdout, `"gitignore_added":[]`) {
		t.Fatalf("second migrate exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}

// store_too_new のストアを migrate に渡すと、store_too_new（終了コード 2）で止まり、ファイル（-wal・-shm の有無と
// journal_mode を含む）も控えの置き場も変えない。
func TestMigrate_TooNewStoreIsRefusedAndUnchanged(t *testing.T) {
	dir := t.TempDir()
	if _, err := core.Init(dir); err != nil {
		t.Fatal(err)
	}
	coretest.SetStoreVersion(t, dir, 999999)
	db := filepath.Join(dir, ".flywheel", "flywheel.db")
	before := snapshotStoreFiles(t, db)
	code, _, stderr := runCLIForMigrateTest(t, "migrate", "--workspace", dir, "--json")
	if code != 2 || !strings.Contains(stderr, `"code":"store_too_new"`) {
		t.Fatalf("exit=%d stderr=%s, want store_too_new", code, stderr)
	}
	if after := snapshotStoreFiles(t, db); after != before {
		t.Fatalf("store files changed: before=%+v after=%+v", before, after)
	}
	if _, err := os.Stat(filepath.Join(dir, ".flywheel", "migration-backup")); !os.IsNotExist(err) {
		t.Fatalf("backup directory was created for a too-new store (err=%v)", err)
	}
}

// storeFiles はストアのファイルの状態（本体の内容のハッシュ・ヘッダの journal_mode の印・-wal と -shm の有無）。
type storeFiles struct {
	sum      [32]byte
	walMode  bool
	wal, shm bool
}

func snapshotStoreFiles(t *testing.T, db string) storeFiles {
	t.Helper()
	data, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	// SQLite のヘッダのバイト 18・19 は書き込み・読み取りの形式（2 は WAL、1 は rollback journal）。
	wal := len(data) > 19 && data[18] == 2 && data[19] == 2
	return storeFiles{sum: sha256.Sum256(data), walMode: wal, wal: exists(db + "-wal"), shm: exists(db + "-shm")}
}
