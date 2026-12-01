package cli

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// Test a fresh install using locally generated release assets. No network,
// installed binary, user config or workspace is touched.
func TestInstallerVerifiesAndNeverOverwrites(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	asset, err := core.ReleaseAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	for _, scenario := range []string{"valid", "bad digest", "wrong commit", "existing", "race", "draft"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			binDir := filepath.Join(dir, "bin with spaces")
			toolDir := filepath.Join(dir, "tools")
			if err := os.MkdirAll(toolDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(binDir, "flywheel")
			commit := releaseCommit
			if scenario == "wrong commit" {
				commit = strings.Repeat("a", 40)
			}
			payload := "#!/bin/sh\nprintf '%s\\n' 'commit: " + commit + "' 'modified: false'\n"
			hash := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
			if scenario == "bad digest" {
				hash = strings.Repeat("0", 64)
			}
			draft := "false"
			if scenario == "draft" {
				draft = "true"
			}
			assetsDir := filepath.Join(dir, "assets")
			if err := os.Mkdir(assetsDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(assetsDir, asset), []byte(payload), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(assetsDir, asset+".sha256"), []byte(hash+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			race := ""
			if scenario == "race" {
				race = "printf old > " + shellSingleQuote(dest) + "\n"
			}
			if scenario == "existing" {
				if err := os.WriteFile(dest, []byte("old"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			gh := `#!/bin/sh
set -eu
case "$2" in
view) printf 'v1.2.3\t%s\t%s\tfalse\n' '` + releaseCommit + `' '` + draft + `';;
download)
  [ "$3" = v1.2.3 ]
  while [ "$#" -gt 0 ]; do
    if [ "$1" = --dir ]; then
      cp ` + shellSingleQuote(filepath.Join(assetsDir, asset)) + ` "$2/` + asset + `"
      cp ` + shellSingleQuote(filepath.Join(assetsDir, asset+".sha256")) + ` "$2/` + asset + `.sha256"
      ` + race + `
      exit 0
    fi
    shift
  done
  exit 1;;
*) exit 1;;
esac
`
			if err := writeExecutable(filepath.Join(toolDir, "gh"), []byte(gh)); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/sh", filepath.Join(root, "scripts", "install-flywheel.sh"), "--bin-dir", binDir)
			cmd.Env = append(os.Environ(), "PATH="+toolDir+":"+os.Getenv("PATH"), "HOME="+dir)
			out, err := cmd.CombinedOutput()
			if (err == nil) != (scenario == "valid") {
				t.Fatalf("installer: %v %s", err, out)
			}
			switch scenario {
			case "valid":
				if data, err := os.ReadFile(dest); err != nil || string(data) != payload {
					t.Fatalf("installed: %q %v", data, err)
				}
			case "existing", "race":
				if data, err := os.ReadFile(dest); err != nil || string(data) != "old" {
					t.Fatalf("existing binary changed: %q %v", data, err)
				}
			default:
				if _, err := os.Lstat(dest); !os.IsNotExist(err) {
					t.Fatalf("unexpected installed binary: %v", err)
				}
			}
			entries, err := os.ReadDir(binDir)
			if err != nil || len(entries) > 1 || (len(entries) == 1 && entries[0].Name() != "flywheel") {
				t.Fatalf("unexpected staging files: %v, %v", entries, err)
			}
		})
	}
}
