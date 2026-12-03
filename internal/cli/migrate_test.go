package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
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

	for _, args := range [][]string{{"list"}, {"status"}, {"init"}, {"export", "--out", dir + "/x.json"}} {
		code, _, stderr := runCLIForMigrateTest(t, append(append([]string{}, args...), "--workspace", dir, "--json")...)
		if code != 2 || !strings.Contains(stderr, `"code":"store_too_old"`) {
			t.Errorf("args=%v exit=%d stderr=%s, want exit 2 store_too_old", args, code, stderr)
		}
		if got := coretest.InspectUpdateSchema(t, db); got != latest-1 {
			t.Fatalf("args=%v migrated the store: schema %d, want %d", args, got, latest-1)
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

func TestMigrate_WithoutWorkspaceFlagFindsStoreFromSubdirectory(t *testing.T) {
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
	if code, _, stderr := runCLIForMigrateTest(t, "migrate", "--json"); code != 0 {
		t.Fatalf("migrate exit=%d stderr=%s", code, stderr)
	}
	if got := coretest.InspectUpdateSchema(t, dir+"/.flywheel/flywheel.db"); got != latest {
		t.Fatalf("schema = %d, want %d", got, latest)
	}
}
