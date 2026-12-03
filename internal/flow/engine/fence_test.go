package engine

import (
	"encoding/json"
	"testing"
)

func TestFenceHookBlocksMergeAndDefaultBranchPush(t *testing.T) {
	blocked := []string{
		`gh pr merge 12`,
		`gh pr merge 12 --squash`,
		`gh -R o/r pr merge 12`,
		`gh --repo o/r pr merge`,
		`/usr/bin/gh pr merge`,
		`git push origin main`,
		`git push -u origin main`,
		`git push origin HEAD:main`,
		`git push origin +main`,
		`git push origin refs/heads/main`,
		`git push origin "main"`,
		`git push origin "ma"in`,
		`git push origin 'main' --force`,
		`git -C /work push origin main`,
		`git -c user.name=x push origin main`,
		`git --git-dir=/x/.git push origin main`,
		`git push --all`,
		`git push --mirror origin`,
		`git push origin feature:main`,
		`cd /w && git push origin main`,
		`echo ok; git push origin main`,
		"echo ok\ngit push origin main",
		`true || git push origin main`,
		`git fetch | git push origin main`,
		`command git push origin main`,
		`env GIT_TERMINAL_PROMPT=0 git push origin main`,
		`FOO=1 git push origin main`,
		`sudo -u me git push origin main`,
		`bash -c 'git push origin main'`,
		`bash -lc "cd x && git push origin main"`,
		`/bin/zsh -lc 'gh pr merge 3'`,
		`eval "git push origin main"`,
		`echo $(git push origin main)`,
		`( git push origin main )`,
		`{ git push origin main; }`,
		`if true; then git push origin main; fi`,
		`git push \
  origin main`,
	}
	for _, c := range blocked {
		if got, _ := FenceHook([]byte(`{"tool_input":{"command":`+quoteJSON(c)+`}}`), false, ""); !got {
			t.Errorf("not blocked: %q", c)
		}
	}
	allowed := []string{
		``,
		`ls -la`,
		`git status`,
		`git push origin feature/task-12`,
		`git push -u origin feature/main-menu`,
		`git push origin HEAD:feature/x`,
		`git push origin main-fix`,
		`git commit -m "git push origin main"`,
		`echo "gh pr merge"`,
		`gh pr view 12`,
		`gh pr create --base main`,
		`gh pr checks 12`,
		`git log main..HEAD`,
		`git merge origin/main`,
		`bash -c 'echo hi'`,
		`git -C /work status`,
		`git fetch origin main`,
		`git pull origin main`,
	}
	for _, c := range allowed {
		if got, why := FenceHook([]byte(`{"tool_input":{"command":`+quoteJSON(c)+`}}`), false, ""); got {
			t.Errorf("blocked: %q (%s)", c, why)
		}
	}
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// allow_pr_merge のステップは gh pr merge の判定だけを外す。既定ブランチへの push は拒否のまま。
func TestFenceHookAllowMergeKeepsPushDenied(t *testing.T) {
	in := func(c string) []byte { return []byte(`{"tool_input":{"command":` + quoteJSON(c) + `}}`) }
	if got, _ := FenceHook(in("gh pr merge 12"), true, ""); got {
		t.Error("gh pr merge must be allowed")
	}
	if got, _ := FenceHook(in("git push origin main"), true, ""); !got {
		t.Error("push to main must stay denied")
	}
}

func TestFenceHookDefaultBranch(t *testing.T) {
	in := func(c string) []byte { return []byte(`{"tool_input":{"command":` + quoteJSON(c) + `}}`) }
	if got, _ := FenceHook(in("git push origin trunk"), false, "trunk"); !got {
		t.Error("declared default branch must be denied")
	}
	if got, _ := FenceHook(in("git push origin trunk"), false, "main"); got {
		t.Error("only the declared default branch (and main) are denied")
	}
	// 既定ブランチが分からないときは main と master を拒否する。
	if got, _ := FenceHook(in("git push origin master"), false, ""); !got {
		t.Error("unknown default branch must deny master")
	}
}

// コマンド以外の道具（tool_input に command も cmd も無い）は通し、配列の command（["bash","-lc","…"]）は 1 行にして調べる。
// 入力が読めない・command が文字列でも配列でもないときは止める（fail-closed）。
func TestFenceHookInputShapes(t *testing.T) {
	for in, want := range map[string]bool{
		`{"tool_input":{"path":"a.go"}}`:                                   false,
		`{"tool_input":{"cmd":"git push origin main"}}`:                    true,
		`{"tool_input":{"command":["bash","-lc","git push origin main"]}}`: true,
		`{"tool_input":{"command":["ls","-la"]}}`:                          false,
		`{"tool_input":{"command":["git","push","origin","main"]}}`:        true,
		`{"tool_input":{"command":12}}`:                                    true,
		`{"tool_input":{"command":"ls"}}`:                                  false,
		`not json`:                                                         true,
		``:                                                                 true,
	} {
		if got, why := FenceHook([]byte(in), false, ""); got != want {
			t.Errorf("%s: blocked=%v (%s), want %v", in, got, why, want)
		}
	}
}

func TestFenceHookCommandIsFailClosedAndQuoted(t *testing.T) {
	got := FenceHookCommand("/Users/me/App Support/it's/flywheel", true, "tr'unk")
	want := `'/Users/me/App Support/it'\''s/flywheel' __codex-fence --allow-merge --default-branch 'tr'\''unk'; [ $? -eq 0 ] || exit 2`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := FenceHookCommand("/x/flywheel", false, ""); got != `'/x/flywheel' __codex-fence; [ $? -eq 0 ] || exit 2` {
		t.Errorf("got %s", got)
	}
}

func TestWildcardMatch(t *testing.T) {
	for _, c := range []struct {
		p, s string
		want bool
	}{
		{"git push * main", "git push origin main", true},
		{"git push * main *", "git push origin main -f", true},
		{"git push *--all*", "git push --all", true},
		{"git push *:main", "git push origin HEAD:main", true},
		{"a*b*c", "abc", true},
		{"a*b*c", "ac", false},
		{"abc", "abc", true},
		{"abc", "abcd", false},
		{"a*a", "a", false},
	} {
		if got := wildcardMatch(c.p, c.s); got != c.want {
			t.Errorf("wildcardMatch(%q, %q) = %v", c.p, c.s, got)
		}
	}
}
