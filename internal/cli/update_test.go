package cli

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

const releaseCommit = "0123456789abcdef0123456789abcdef01234567"
const releaseMetadata = `{"tagName":"v1.2.3","targetCommitish":"` + releaseCommit + `","isDraft":false,"isPrerelease":false}`

func TestUpdateCheckAndDownload(t *testing.T) {
	parallelTools(t, false)
	dir := t.TempDir()
	tools := t.TempDir()
	asset, err := core.ReleaseAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	fixture := coretest.ReleaseBinaryFixture(t, runtime.GOOS, runtime.GOARCH, releaseCommit, false)
	payload, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(payload))
	gh := `#!/bin/sh
set -eu
case "$2" in
view)
  printf '%s\n' '` + releaseMetadata + `'
  ;;
download)
  [ "$3" = v1.2.3 ]
  while [ "$#" -gt 0 ]; do
    if [ "$1" = --dir ]; then
      cp ` + shellSingleQuote(fixture) + ` "$2/` + asset + `"
      printf '%s\n' '` + hash + `' > "$2/` + asset + `.sha256"
      exit 0
    fi
    shift
  done
  exit 1;;
*) exit 1;;
esac
`
	if err := writeExecutable(filepath.Join(tools, "gh"), []byte(gh)); err != nil {
		t.Fatal(err)
	}
	addToolDir(t, tools)
	execUpdate := func(args ...string) (int, string, string) {
		var out, stderr bytes.Buffer
		code := runWithLookPath(append([]string{"update", "--workspace", filepath.Join(dir, "absent"), "--json"}, args...), strings.NewReader(""), &out, &stderr, defaultCommands(), lookPathFor(t))
		return code, out.String(), stderr.String()
	}
	if code, out, errOut := execUpdate("--check"); code != 0 || !strings.Contains(out, `"available_tag":"v1.2.3"`) || errOut != "" {
		t.Fatalf("check: %d %s %s", code, out, errOut)
	}
	target := filepath.Join(dir, "download")
	if code, out, errOut := execUpdate("--download-to", target); code != 0 || !strings.Contains(out, `"staged_binary":`) || errOut != "" {
		t.Fatalf("download: %d %s %s", code, out, errOut)
	}
	if data, err := os.ReadFile(filepath.Join(target, "flywheel")); err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("staged data: %q %v", data, err)
	}
	if code, _, _ := execUpdate("--download-to", target); code == 0 {
		t.Fatal("overwrote staged binary")
	}
	if code, _, _ := execUpdate("--check", "--download-to", target); code != 2 {
		t.Fatal("accepted conflicting modes")
	}
	if code, _, _ := execUpdate("--version", "../bad"); code != 2 {
		t.Fatal("accepted invalid version")
	}
	if _, err := os.Stat(filepath.Join(dir, "absent")); !os.IsNotExist(err) {
		t.Fatalf("opened workspace: %v", err)
	}
}

func TestUpdateWorksWithoutOpeningTooNewStore(t *testing.T) {
	parallelTools(t, false)
	ws := t.TempDir()
	if _, err := core.Init(ws); err != nil {
		t.Fatal(err)
	}
	coretest.SetStoreVersion(t, ws, 999999)
	db := filepath.Join(ws, ".flywheel", "flywheel.db")
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	withFakeGHRoutesOnPATH(t, []fakeGHRoute{{match: "tagName,targetCommitish,isDraft,isPrerelease", stdout: releaseMetadata}})
	var out, stderr bytes.Buffer
	if code := runWithLookPath([]string{"update", "--check", "--workspace", ws}, strings.NewReader(""), &out, &stderr, defaultCommands(), lookPathFor(t)); code != 0 {
		t.Fatalf("check: %d %s", code, stderr.String())
	}
	after, err := os.ReadFile(db)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("store changed: %v", err)
	}
}

func TestUpdateDownloadUpstreamFailure(t *testing.T) {
	parallelTools(t, false)
	dir := t.TempDir()
	path := filepath.Join(dir, "tools")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	gh := `#!/bin/sh
case "$2" in
view) printf '%s\n' '` + releaseMetadata + `';;
download) printf '%s\n' 'HTTP 401: Bad credentials' >&2; exit 1;;
*) exit 1;;
esac
`
	if err := writeExecutable(filepath.Join(path, "gh"), []byte(gh)); err != nil {
		t.Fatal(err)
	}
	addToolDir(t, path)
	var out, stderr bytes.Buffer
	target := filepath.Join(dir, "candidate")
	if code := runWithLookPath([]string{"update", "--download-to", target, "--json"}, strings.NewReader(""), &out, &stderr, defaultCommands(), lookPathFor(t)); code != 2 ||
		!strings.Contains(stderr.String(), `"code":"upstream_unavailable"`) ||
		!strings.Contains(stderr.String(), "authentication") {
		t.Fatalf("download failure not classified: %d %s %s", code, out.String(), stderr.String())
	}
	if _, err := os.Stat(filepath.Join(target, "flywheel")); !os.IsNotExist(err) {
		t.Fatalf("failed download placed candidate: %v", err)
	}
}
