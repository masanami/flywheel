package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// 端末に AI のログインの情報があっても、模擬AIには渡らない。ほかの秘密は隠さず、製品が渡したら既存の検査で見つかるようにする。
func TestKitHidesLogins(t *testing.T) {
	logins := []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "CLAUDE_CONFIG_DIR", "OPENAI_API_KEY"}
	for _, n := range logins {
		t.Setenv(n, filepath.Join(t.TempDir(), "dummy"))
	}
	if got := withoutLogins([]string{"A=1", "OPENAI_API_KEY=x", "MY_TOKEN=y", "GITHUB_TOKEN=z"}); !slices.Equal(got, []string{"A=1", "MY_TOKEN=y", "GITHUB_TOKEN=z"}) {
		t.Errorf("残した環境変数 = %q", got)
	}
	ai := NewStubAI(t)
	a := ai.Start()
	a.done(a.do(fix(nil)).IssueID)
	if a.latest { // Codexによる独立レビューは課題の完了後に動く。
		a.until("完了した版の独立レビュー", func(s state) bool {
			return s.Latest.Head != nil && s.Latest.Review.Version == s.Latest.Head.N
		})
	}
	seen := map[string][]string{}
	for _, c := range ai.Calls("") {
		seen[c.CLI] = append(seen[c.CLI], c.Env...)
	}
	for _, cli := range []string{"claude", "codex"} {
		a.advisor(cli)
		a.talk(h{"new": true, "text": "状況は？"})
		if len(seen[cli]) == 0 {
			t.Errorf("%s が仕事で呼ばれていない", cli)
		}
	}
	launches := talks(t, ai.dir, "launch")
	if len(launches) != 2 {
		t.Fatalf("会話の起動 = %d 回", len(launches))
	}
	for _, c := range launches {
		seen[c.CLI] = append(seen[c.CLI], c.Env...)
	}
	for cli, env := range seen {
		for _, n := range logins {
			if slices.Contains(env, n) {
				t.Errorf("%s に %s が渡った", cli, n)
			}
		}
	}
}

// 起動の引数を足しても代役のまま動き、PATH にある CLI を起動しない。
func TestStartKeepsStandIn(t *testing.T) {
	bin := t.TempDir()
	called := filepath.Join(bin, "called")
	for _, n := range []string{"claude", "codex"} {
		must(t, os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\necho x >> '"+called+"'\nexit 1\n"), 0o755))
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a := Start(t, "--chat-idle", "300ms")
	a.talk(h{"text": "状況は？"})
	if _, err := os.Stat(called); !os.IsNotExist(err) {
		t.Errorf("PATH の CLI を起動した: %v", err)
	}
}

// 引数の書き誤りで、代役や専用の実行枠から外れない。外れうる指定は起動前に断る。
func TestStartRefusesUnsafeOptions(t *testing.T) {
	t.Parallel()
	stub := []string{"--claude", "/x/claude", "--codex", "/x/codex"}
	for _, c := range []struct {
		args, want []string // want が nil なら断る
	}{
		{nil, []string{"--demo"}},
		{[]string{"--demo", "--chat-idle", "300ms"}, []string{"--demo", "--chat-idle", "300ms"}},
		{[]string{"-codex=/x/codex", "--claude", "/x/claude"}, stub},
		{append(slices.Clone(stub), "--fleet", "/x/fleet"), append(slices.Clone(stub), "--fleet", "/x/fleet")},
		{[]string{"--demo=false"}, nil},
		{append([]string{"--demo=false"}, stub...), nil},
		{stub[:2], nil},
		{[]string{"-codex=/x/codex"}, nil},
		{[]string{"--claude", "claude", "--codex", "codex"}, nil},
		{[]string{"--claude=", "--codex", "/x/codex"}, nil},
		// 値の付け忘れと、次の引数を値として読む形
		{[]string{"--fleet"}, nil},
		{append(slices.Clone(stub), "--fleet"), nil},
		{[]string{"--chat-idle"}, nil},
		{[]string{"--fleet", "--demo"}, nil},
		{append([]string{"--fleet"}, stub...), nil},
		{[]string{"--fleet", "--claude=/x/claude", "--codex=/x/codex"}, nil},
		// 空の指定は、製品では利用者の実行枠に戻る
		{[]string{"--fleet", ""}, nil},
		{append(slices.Clone(stub), "--fleet="), nil},
		{append(slices.Clone(stub), "--fleet", "fleet"), nil},
		// 専用の保存先とリポジトリは置き換えられない
		{[]string{"--dir", "/x"}, nil},
		{[]string{"--repo", "/x"}, nil},
		{[]string{"余分"}, nil},
		{[]string{"--", "--demo"}, nil},
	} {
		if got, err := options(c.args); !slices.Equal(got, c.want) || (err != nil) != (c.want == nil) {
			t.Errorf("%q → %q %v（期待 %q）", c.args, got, err, c.want)
		}
	}
}
