package isolate

import (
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
