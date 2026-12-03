package coretest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// ReleaseBinaryFixture builds a tiny executable with the same Go build
// information as the actual release builder. It does not run the executable.
func ReleaseBinaryFixture(t *testing.T, goos, goarch, commit string, dirty bool) string {
	t.Helper()
	return releaseBinaryFixture(t, goos, goarch, commit, dirty, 0)
}

// ReleaseVersionBinaryFixture also implements the read-only version command.
func ReleaseVersionBinaryFixture(t *testing.T, goos, goarch, commit string, schema int) string {
	t.Helper()
	return releaseBinaryFixture(t, goos, goarch, commit, false, schema)
}

func releaseBinaryFixture(t *testing.T, goos, goarch, commit string, dirty bool, schema int) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module github.com/masanami/flywheel\n\ngo 1.23\n",
		"cmd/flywheel/main.go": fmt.Sprintf(`package main
import ("fmt"; "os"; "github.com/masanami/flywheel/internal/core")
func main() {
	if len(os.Args) == 3 && os.Args[1] == "version" && os.Args[2] == "--json" {
		fmt.Println(%q)
		return
	}
	fmt.Println(core.Stamps())
}
`, fmt.Sprintf(`{"commit":"%s","modified":%t,"schema_version":%d,"time":"2026-12-01T00:00:00Z"}`, commit, dirty, schema)),
		"internal/core/stamps.go": `package core
var stampRevision, stampTime, stampModified string
func Stamps() string { return stampRevision + stampTime + stampModified }
`,
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const corePkg = "github.com/masanami/flywheel/internal/core"
	out := filepath.Join(dir, "fixture")
	flags := fmt.Sprintf("-X %s.stampRevision=%s -X %s.stampTime=2026-12-01T00:00:00Z -X %s.stampModified=%t", corePkg, commit, corePkg, corePkg, dirty)
	cmd := exec.Command("go", "build", "-buildvcs=false", "-ldflags", flags, "-o", out, "./cmd/flywheel")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build release fixture: %v: %s", err, data)
	}
	return out
}
