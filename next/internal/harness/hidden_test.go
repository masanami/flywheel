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

// 見せない場所のある依頼では、前の会話の記録も含めて、claude のファイル操作とコマンドの両方の制限に入る。ほかの依頼の制限は変えない。
func TestClaudeHidesPaths(t *testing.T) {
	bin, err := exec.LookPath("true")
	if err != nil {
		t.Skip(err)
	}
	for _, name := range []string{"ws", "ws[1]"} {
		dir := filepath.Join(t.TempDir(), name)
		other, home, moved := filepath.Join(dir, "work", "E-1"), filepath.Join(dir, "home"), filepath.Join(dir, "claude")
		t.Setenv("HOME", home)
		t.Setenv("CLAUDE_CONFIG_DIR", moved)
		t.Setenv("CODEX_HOME", "")
		req := Request{AttemptID: "A-1", Dir: filepath.Join(dir, "attempt"), PrivateDir: dir, WorkDir: filepath.Join(dir, "bench", "B-1-T1"), Access: "read", Schema: json.RawMessage(`{"type":"object"}`), Hidden: []string{other}, Config: Config{Enabled: true, Command: bin, Sandbox: true}}
		for _, d := range []string{req.Dir, req.WorkDir, other, home} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		denied := func(req Request) (files, commands []string) {
			t.Helper()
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
			return s.Permissions.Deny, s.Sandbox.Filesystem.DenyRead
		}
		files, commands := denied(req)
		for _, p := range []string{other, filepath.Join(moved, "projects"), filepath.Join(home, ".claude", "projects"), filepath.Join(home, ".claude", "file-history"), filepath.Join(home, ".codex", "sessions")} {
			loose := strings.NewReplacer("[", "?", "]", "?").Replace(p) // [1] は、実物の Claude Code でも 1 という名前に当たる
			if !slices.Contains(commands, p) || !slices.Contains(commands, loose) || !slices.Contains(files, "Read(/"+loose+"/**)") {
				t.Errorf("%s が制限に無い: %v %v", p, files, commands)
			}
			if loose != p && !slices.Contains(commands, loose+"/**") {
				t.Errorf("%s の中が制限に無い: %v", p, commands)
			}
		}
		if slices.ContainsFunc(commands, func(p string) bool {
			ok, _ := filepath.Match(p, req.WorkDir)
			return ok || strings.HasPrefix(req.WorkDir, p+"/")
		}) {
			t.Errorf("作業場所まで塞いだ: %v", commands)
		}
		req.Hidden = nil
		if files, commands := denied(req); !slices.Equal(commands, literalPatterns(secretPaths(req))) || name == "ws" && !slices.Equal(commands, secretPaths(req)) || slices.ContainsFunc(files, func(f string) bool { return strings.Contains(f, "projects") }) {
			t.Errorf("通常の依頼の制限が変わった: %v %v", files, commands)
		} else {
			for _, p := range []string{filepath.Join(moved, ".credentials.json"), filepath.Join(home, ".claude", ".credentials.json"), filepath.Join(home, ".codex", "auth.json")} {
				loose := strings.NewReplacer("[", "?", "]", "?").Replace(p)
				if !slices.Contains(commands, p) || !slices.Contains(commands, loose) || !slices.Contains(files, "Read(/"+loose+")") {
					t.Errorf("通常の依頼が認証ファイル %s を読める: %v %v", p, files, commands)
				}
			}
		}
	}
	if HideReads(t.Context(), "claude", Config{Sandbox: true}, "", nil) != nil || HideReads(t.Context(), "claude", Config{}, "", nil) == nil {
		t.Error("読ませない仕組みの有無")
	}
}
