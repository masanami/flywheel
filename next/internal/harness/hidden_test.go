package harness

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 読ませない場所は、claude のファイル操作とコマンドの両方の制限に入る。
func TestClaudeHidesPaths(t *testing.T) {
	bin, err := exec.LookPath("true")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	other := filepath.Join(dir, "work", "E-1")
	req := Request{AttemptID: "A-1", Dir: filepath.Join(dir, "attempt"), PrivateDir: dir, WorkDir: filepath.Join(dir, "bench", "B-1-T1"), Access: "read", Schema: json.RawMessage(`{"type":"object"}`), Hidden: []string{other}, Config: Config{Enabled: true, Command: bin, Sandbox: true}}
	for _, d := range []string{req.Dir, req.WorkDir, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := New("claude").Spec(req); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(req.Dir, "claude-settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Permissions struct{ Deny []string }
		Sandbox     struct {
			Filesystem struct{ DenyRead []string }
		}
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(s.Sandbox.Filesystem.DenyRead, other) || !slices.ContainsFunc(s.Permissions.Deny, func(d string) bool { return strings.HasPrefix(d, "Read(") && strings.Contains(d, other) }) {
		t.Errorf("制限 = %s", raw)
	}
	if HideReads(t.Context(), "claude", Config{Sandbox: true}, "", nil) != nil || HideReads(t.Context(), "claude", Config{}, "", nil) == nil {
		t.Error("読ませない仕組みの有無")
	}
}
