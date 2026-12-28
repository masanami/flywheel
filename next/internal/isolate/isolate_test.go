package isolate

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func has(env []string, key string) bool {
	return slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, key+"=") })
}

func TestCredentialsAreNotPassed(t *testing.T) {
	for _, k := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "CLAUDECODE", "GITHUB_TOKEN", "SSH_AUTH_SOCK", "AWS_SECRET_ACCESS_KEY", "OPENAI_API_KEY", "GH_TOKEN"} {
		t.Setenv(k, "secret-value")
	}
	extra := map[string]string{"SSH_AUTH_SOCK": "secret-value", "GIT_SSH_COMMAND": "ssh", "GIT_CONFIG_COUNT": "0", "APP_MODE": "test"}
	cmd := Env(extra, t.TempDir(), true)
	if s := strings.Join(cmd, "\n"); strings.Contains(s, "secret-value") || !strings.Contains(s, "APP_MODE=test") || !strings.Contains(s, "GIT_SSH_COMMAND=/usr/bin/false") {
		t.Fatal(s)
	}
	claude := AIEnv("claude", extra, t.TempDir(), true)
	if !has(claude, "CLAUDE_CODE_OAUTH_TOKEN") || has(claude, "CLAUDECODE") || has(claude, "OPENAI_API_KEY") || has(claude, "SSH_AUTH_SOCK") {
		t.Fatal(claude)
	}
}

// 書き込み先を限れないときは全部の push を、限れるときも外部への push を止める。
func TestPushIsBlockedAndCommitWorks(t *testing.T) {
	remote := []string{"https://github.com/example/x.git", "http://127.0.0.1:1/x.git", "git@github.com:example/x.git", "ssh://git@github.com/example/x.git", "git://127.0.0.1:1/x.git"}
	for _, confined := range []bool{false, true} {
		dir := t.TempDir()
		bare, work := filepath.Join(dir, "bare.git"), filepath.Join(dir, "作業 1")
		env := Env(nil, filepath.Join(dir, "cache"), confined)
		git := func(in string, args ...string) (string, error) {
			c := exec.Command("git", args...)
			c.Dir, c.Env = in, env
			b, err := c.CombinedOutput()
			return string(b), err
		}
		for _, a := range [][]string{{"init", "-q", "--bare", bare}, {"init", "-q", "-b", "main", work}, {"-C", work, "commit", "-q", "--allow-empty", "-m", "x"},
			{"-C", work, "remote", "add", "origin", bare}, {"clone", "-q", work, filepath.Join(dir, "copy")}} {
			if out, err := git(dir, a...); err != nil {
				t.Fatalf("git %v: %s", a, out)
			}
		}
		if out, _ := git(work, "log", "-1", "--format=%an"); strings.TrimSpace(out) != "Flywheel" {
			t.Fatal(out)
		}
		local := []string{"origin", bare, "file://" + bare, "../bare.git"}
		blocked := slices.Clone(remote)
		if !confined {
			blocked = append(append(blocked, local...), "somehost:x.git")
		}
		for _, to := range blocked {
			if out, err := git(work, "push", to, "HEAD:refs/heads/main"); err == nil || !strings.Contains(out, "flywheel-blocked") {
				t.Errorf("confined=%v: push to %s was not blocked: %v %s", confined, to, err, out)
			}
		}
		if out, _ := git(bare, "for-each-ref"); out != "" {
			t.Fatalf("refs were written: %s", out)
		}
		if confined {
			for _, to := range local {
				if out, err := git(work, "push", to, "HEAD:refs/heads/main"); err != nil {
					t.Errorf("手元への push ができない %s: %s", to, out)
				}
			}
		}
	}
}

// 置き場を設定で変えていても、会話の記録と認証ファイルのどちらも、設定した場所と変える前の既定の場所の両方を外さない。
func TestBothPlacesAreCovered(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ws[1]") // パターンとして読むと、別の名前に当たる
	home, claude, codex := filepath.Join(root, "home"), filepath.Join(root, "claude"), filepath.Join(root, "codex")
	for _, d := range []string{filepath.Join(home, ".codex"), codex} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "state_1.sqlite-wal"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	for _, moved := range []bool{false, true} {
		want := []string{filepath.Join(home, ".claude"), filepath.Join(home, ".codex")}
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Setenv("CODEX_HOME", want[1]) // 既定と同じ場所の指定
		if moved {
			t.Setenv("CLAUDE_CONFIG_DIR", claude)
			t.Setenv("CODEX_HOME", codex)
			want = append(want, claude, codex)
		}
		got, secrets := PastTalks(), SecretPaths("")
		for _, d := range want {
			names, login := []string{"projects", "file-history", "history.jsonl", "plans", "paste-cache"}, ".credentials.json"
			if strings.HasSuffix(d, "codex") {
				names, login = []string{"sessions", "archived_sessions", "history.jsonl", "state_1.sqlite-wal"}, "auth.json"
			}
			if !slices.Contains(secrets, filepath.Join(d, login)) {
				t.Errorf("%s が無い: %v", filepath.Join(d, login), secrets)
			}
			for _, n := range names {
				if !slices.Contains(got, filepath.Join(d, n)) {
					t.Errorf("%s が無い: %v", filepath.Join(d, n), got)
				}
			}
		}
		if n := len(secrets); n != 5+len(want) {
			t.Errorf("%d 件: %v", n, secrets)
		}
		if n := len(got); n != 9*len(want)/2 {
			t.Errorf("%d 件: %v", n, got)
		}
	}
}
