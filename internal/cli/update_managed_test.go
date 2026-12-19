package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

// Exercise the actual installed executable, not the in-process CLI test
// helper: it must atomically replace itself while a sibling server holds the
// common lease, and the original server PID must exec the new binary.
func TestManagedUpdateRestartsIdleServerAndBacksUpOnlyMigratingStores(t *testing.T) {
	if testing.Short() {
		t.Skip("builds two real executables and starts a loopback server")
	}
	// Darwin Unix domain sockets have a short path limit. Use a private,
	// short-lived fixture directly under /tmp, not the user's real HOME.
	dir, err := os.MkdirTemp("/tmp", "fwupdate-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home := filepath.Join(dir, "home")
	exe := filepath.Join(home, ".local", "bin", "flywheel")
	candidate := filepath.Join(dir, "candidate")
	legacy := filepath.Join(dir, "legacy-flywheel")
	if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
		t.Fatal(err)
	}
	const oldCommit = "1111111111111111111111111111111111111111"
	const newCommit = "2222222222222222222222222222222222222222"
	buildManagedUpdateBinary(t, exe, oldCommit, "2026-12-01T00:00:00Z")
	buildManagedUpdateBinary(t, candidate, newCommit, "2026-12-01T01:00:00Z")
	if err := os.Symlink(exe, legacy); err != nil {
		t.Fatal(err)
	}
	newBytes, err := os.ReadFile(candidate)
	if err != nil {
		t.Fatal(err)
	}
	oldBytes, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	asset, err := core.ReleaseAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	tools := filepath.Join(dir, "tools")
	if err := os.Mkdir(tools, 0o700); err != nil {
		t.Fatal(err)
	}
	metadata := fmt.Sprintf(`{"tagName":"v1.2.3","targetCommitish":%q,"isDraft":false,"isPrerelease":false}`, newCommit)
	gh := fmt.Sprintf(`#!/bin/sh
set -eu
case "$2" in
view) printf '%%s\n' %s ;;
download)
  while [ "$#" -gt 0 ]; do
    if [ "$1" = --dir ]; then
      cp %s "$2/%s"
      printf '%%s\n' %s > "$2/%s.sha256"
      exit 0
    fi
    shift
  done
  exit 1 ;;
*) exit 1 ;;
esac
`, shellSingleQuote(metadata), shellSingleQuote(candidate), asset, shellSingleQuote(fmt.Sprintf("%x", sha256.Sum256(newBytes))), asset)
	if err := os.WriteFile(filepath.Join(tools, "gh"), []byte(gh), 0o700); err != nil {
		t.Fatal(err)
	}
	configHome := filepath.Join(dir, "config")
	config := configHome
	if runtime.GOOS == "darwin" {
		config = filepath.Join(home, "Library", "Application Support")
	}
	config = filepath.Join(config, "flywheel")
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	env := make([]string, 0, len(os.Environ())+4)
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		switch key {
		case "HOME", "XDG_CONFIG_HOME", "PATH":
			continue
		}
		if strings.HasPrefix(key, "FLYWHEEL_") {
			continue
		}
		env = append(env, e)
	}
	env = append(env, "HOME="+home, "XDG_CONFIG_HOME="+configHome, "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	run := func(args ...string) ([]byte, []byte, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir, cmd.Env = dir, env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return out, stderr.Bytes(), err
	}
	served, migrating, extra := filepath.Join(dir, "served"), filepath.Join(dir, "migrating"), filepath.Join(dir, "extra")
	late := filepath.Join(dir, "late-mounted")
	for _, workspace := range []string{served, extra} {
		if _, stderr, err := run("init", "--workspace", workspace); err != nil {
			t.Fatalf("init: %v %s", err, stderr)
		}
	}
	schema, err := core.LatestSchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	coretest.CreateStoreAtSchema(t, migrating, schema-1)
	fleet := fmt.Sprintf(`{"version":1,"workspaces":[{"name":"served","path":%q},{"name":"migrating","path":%q}]}`, served, migrating)
	if err := os.WriteFile(filepath.Join(config, "fleet.json"), []byte(fleet), 0o600); err != nil {
		t.Fatal(err)
	}
	// Use a different config context for the server (Linux honors XDG),
	// with a custom fleet that contains a temporarily missing workspace.
	// The default fleet and registered CLI-only workspace must still be
	// included in the update, regardless of which config starts the server.
	customFleet := filepath.Join(dir, "custom-fleet.json")
	custom := fmt.Sprintf(`{"version":1,"workspaces":[{"name":"served","path":%q},{"name":"late","path":%q}]}`, served, late)
	if err := os.WriteFile(customFleet, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	serverEnv := append(append([]string{}, env...), "XDG_CONFIG_HOME="+filepath.Join(dir, "alternate-config"))
	cmd := exec.Command(legacy, "serve", "--fleet", customFleet, "--port", "0")
	cmd.Dir, cmd.Env = dir, serverEnv
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	lines := make(chan string, 1)
	go func() {
		reader := bufio.NewReader(stderr)
		line, _ := reader.ReadString('\n')
		lines <- line
		_, _ = io.Copy(io.Discard, reader)
	}()
	var port string
	select {
	case line := <-lines:
		port = strings.TrimSpace(strings.TrimPrefix(line, "listening on 127.0.0.1:"))
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start")
	}
	checkHTTP := func() {
		t.Helper()
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get("http://127.0.0.1:" + port + "/")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d", resp.StatusCode)
		}
	}
	checkHTTP()
	// The store appears after server startup, without any CLI or HTTP
	// store access beforehand. It must nevertheless be backed up.
	coretest.CreateStoreAtSchema(t, late, schema-1)
	// Editing a custom fleet while it is already serving does not change
	// the restart's served set. The newly declared DB was not enrolled
	// in the update and must not be migrated by the update restart.
	pending := filepath.Join(dir, "pending-fleet-change")
	coretest.CreateStoreAtSchema(t, pending, schema-1)
	edited := fmt.Sprintf(`{"version":1,"workspaces":[{"name":"served","path":%q},{"name":"late","path":%q},{"name":"pending","path":%q}]}`, served, late, pending)
	if err := os.WriteFile(customFleet, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	cycle := coretest.InsertCycle(t, extra, "manual", 1, "2026-12-01T00:00:00.000Z")
	if _, stderr, err := run("update", "--json"); err == nil || !bytes.Contains(stderr, []byte("unfinished work: cycle")) {
		t.Fatalf("active CLI workspace did not block update: %v %s", err, stderr)
	}
	checkHTTP()
	got, err := os.ReadFile(exe)
	if err != nil || !bytes.Equal(got, oldBytes) {
		t.Fatal("busy update replaced executable")
	}
	s, err := core.OpenWorkspace(extra)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndCycle(context.Background(), fmt.Sprintf("Y-%d", cycle), core.CycleResultCompleted); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	_ = s.Close()
	// served は移行の要らないストア。更新は、それにも .gitignore の足りない行を足す。
	servedIgnore := filepath.Join(served, ".flywheel", ".gitignore")
	dropIgnoreLines := func() {
		t.Helper()
		if err := os.WriteFile(servedIgnore, []byte("mine\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	checkIgnoreLines := func(what string) {
		t.Helper()
		data, err := os.ReadFile(servedIgnore)
		if err != nil || !strings.HasPrefix(string(data), "mine\n") || !strings.Contains(string(data), "\nflow/\n") {
			t.Fatalf("%s: .gitignore = %q, %v", what, data, err)
		}
	}
	dropIgnoreLines()
	out, errorOut, err := run("update", "--json")
	if err != nil {
		t.Fatalf("apply: %v stdout=%s stderr=%s", err, out, errorOut)
	}
	var result view.UpdateResponse
	if err := json.Unmarshal(out, &result); err != nil || !result.Applied || !result.ServerRestarted {
		t.Fatalf("apply response: %s: %v", out, err)
	}
	checkHTTP()
	checkIgnoreLines("release update")
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("original server PID no longer exists: %v", err)
	}
	got, err = os.ReadFile(exe)
	if err != nil || !bytes.Equal(got, newBytes) {
		t.Fatal("did not replace common executable")
	}
	manifest, err := os.ReadFile(filepath.Join(result.BackupDir, "update.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record core.InstalledUpdate
	if err := json.Unmarshal(manifest, &record); err != nil {
		t.Fatal(err)
	}
	if len(record.Workspaces) != 4 {
		t.Fatalf("workspace count: %+v", record.Workspaces)
	}
	backedUp := 0
	for _, ws := range record.Workspaces {
		if ws.Backup != "" {
			backedUp++
			if ws.SchemaVersion != schema-1 || coretest.InspectUpdateSchema(t, ws.Backup) != schema-1 {
				t.Fatalf("wrong backup schema: %+v", ws)
			}
		}
	}
	if backedUp != 2 {
		t.Fatalf("expected exactly two backups: %+v", record.Workspaces)
	}
	if coretest.InspectUpdateSchema(t, filepath.Join(late, ".flywheel", "flywheel.db")) != schema {
		t.Fatal("update did not migrate the late-mounted workspace under its exclusive lease")
	}
	if coretest.InspectUpdateSchema(t, filepath.Join(pending, ".flywheel", "flywheel.db")) != schema-1 {
		t.Fatal("restart migrated an unprotected workspace from an edited fleet")
	}

	// The update itself migrates every backed-up store (served or not) with the
	// new executable's explicit migration, before the server is restarted.
	if coretest.InspectUpdateSchema(t, filepath.Join(migrating, ".flywheel", "flywheel.db")) != schema {
		t.Fatal("update did not migrate the unserved workspace")
	}
	oldSaved, err := os.ReadFile(record.PreviousBinary)
	if err != nil || !bytes.Equal(oldSaved, oldBytes) {
		t.Fatal("old executable was not retained")
	}

	// A store added to the fleet later at an older schema is repaired by a
	// same-build update: backed up and migrated under the update lease (the
	// child migrate inherits it), with the server paused and restarted.
	added := filepath.Join(dir, "added")
	coretest.CreateStoreAtSchema(t, added, schema-1)
	fleet = fmt.Sprintf(`{"version":1,"workspaces":[{"name":"served","path":%q},{"name":"migrating","path":%q},{"name":"added","path":%q}]}`, served, migrating, added)
	if err := os.WriteFile(filepath.Join(config, "fleet.json"), []byte(fleet), 0o600); err != nil {
		t.Fatal(err)
	}
	dropIgnoreLines()
	out, errorOut, err = run("update", "--json")
	if err != nil {
		t.Fatalf("same-build repair: %v stdout=%s stderr=%s", err, out, errorOut)
	}
	var repair view.UpdateResponse
	if err := json.Unmarshal(out, &repair); err != nil || !repair.SameBuild || !repair.MigratedStores || repair.Applied || repair.BackupDir == "" || !repair.ServerRestarted {
		t.Fatalf("repair response: %s: %v", out, err)
	}
	if coretest.InspectUpdateSchema(t, filepath.Join(added, ".flywheel", "flywheel.db")) != schema {
		t.Fatal("same-build update did not migrate the old store")
	}
	checkIgnoreLines("same-build repair")
	checkHTTP()
	// Nothing left to migrate: the same-build update only adds missing .gitignore lines.
	dropIgnoreLines()
	out, errorOut, err = run("update", "--json")
	if err != nil || bytes.Contains(out, []byte(`"migrated_stores"`)) || bytes.Contains(out, []byte(`"server_restarted"`)) {
		t.Fatalf("idle same-build update: %v stdout=%s stderr=%s", err, out, errorOut)
	}
	checkIgnoreLines("idle same-build update")

	// Retirement is explicit and cannot run while the server holds a lease.
	if _, _, err := run("update", "--forget-workspace", extra); err == nil {
		t.Fatal("forgot workspace while server active")
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	out, errorOut, err = run("update", "--forget-workspace", extra, "--json")
	if err != nil {
		t.Fatalf("forget: %v %s %s", err, out, errorOut)
	}
	if _, err := os.Stat(filepath.Join(extra, ".flywheel", "flywheel.db")); err != nil {
		t.Fatalf("retiring registry deleted the workspace: %v", err)
	}
}

func buildManagedUpdateBinary(t *testing.T, out, commit, stampTime string) {
	t.Helper()
	const pkg = "github.com/masanami/flywheel/internal/core"
	flags := fmt.Sprintf("-X %s.stampRevision=%s -X %s.stampTime=%s -X %s.stampModified=false", pkg, commit, pkg, stampTime, pkg)
	cmd := exec.Command("go", "build", "-buildvcs=false", "-ldflags", flags, "-o", out, "./cmd/flywheel")
	cmd.Dir = "../.."
	// -trimpath はビルド情報から -ldflags の記録を消し、リリースの同一性の検査に通らなくなるため外す。
	// 既存の GOFLAGS（引用符つきを含む）はそのまま保ち、末尾の -trimpath=false で打ち消す。
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -trimpath=false"))
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build managed binary: %v %s", err, data)
	}
}
