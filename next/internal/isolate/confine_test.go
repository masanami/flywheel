package isolate

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// ワークスペースが一時ディレクトリの中にある（demo と同じ）形で、書ける場所・書けない場所・読めない場所を本物のプロセスで確かめる。
func TestConfine(t *testing.T) {
	if !CanConfine() {
		t.Skip("この環境ではコマンドの書き込み先を制限できない（すでに制限の中か、仕組みが無い）")
	}
	// t.TempDir は TMPDIR の下になる。利用者が TMPDIR を変えていても一時ファイルの場所で試す。
	root, err := os.MkdirTemp(tempDirs()[0], "flywheel-confine-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "claude"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex"))
	ws := filepath.Join(root, "demo", "ワーク \"1\"")
	private := filepath.Join(ws, ".fw")
	work, cache, bare := filepath.Join(private, "work", "F-1"), filepath.Join(private, "cache"), filepath.Join(private, "repos", "app.git")
	for _, d := range []string{work, cache, bare, filepath.Join(private, "attempts"), filepath.Join(home, ".ssh"), filepath.Join(home, ".config", "gh"),
		filepath.Join(root, "claude", "projects"), filepath.Join(home, ".claude", "projects"), filepath.Join(home, ".codex"), filepath.Join(root, "codex")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{private + "/token", private + "/flywheel.db", private + "/attempts/log", home + "/.ssh/id", home + "/.config/gh/hosts.yml", ws + "/goals.md",
		root + "/claude/projects/talk", home + "/.claude/projects/talk", home + "/.codex/history_1.sqlite",
		root + "/claude/.credentials.json", home + "/.claude/.credentials.json", root + "/codex/auth.json", home + "/.codex/auth.json"} {
		if err := os.WriteFile(f, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := Env(nil, cache, true)
	run := func(script string) (string, error) {
		argv := Confine([]string{"/bin/sh", "-c", script, "sh", root, ws, private, bare}, Limits{
			Protected: []string{ws}, Writable: []string{work, cache}, Hidden: append(SecretPaths(private), PastTalks()...)})
		c := exec.Command(argv[0], argv[1:]...)
		c.Dir, c.Env = work, env
		b, err := c.CombinedOutput()
		return string(b), err
	}
	if out, err := run(`git init -q --bare "$4" 2>/dev/null; test ! -e "$4/HEAD"`); err != nil {
		t.Fatalf("控えのリポジトリに書けた: %s", out)
	}
	if out, err := exec.Command("git", "init", "-q", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	for name, script := range map[string]string{
		"作業領域":              `echo ok > in.txt && test -s in.txt && echo x > /dev/null`,
		"キャッシュ":             `echo ok > "$3/cache/x"`,
		"一時ファイル":            `f=$(mktemp) && d=$(mktemp -d) && echo x > "$f" && rmdir "$d" && rm "$f"`,
		"TMPDIR を見ない一時ファイル": `unset TMPDIR; f=$(mktemp) && echo x > "$f" && rm "$f"`,
		"この PC の中の通信":       `perl -MIO::Socket::INET -e '$s=IO::Socket::INET->new(LocalAddr=>"127.0.0.1",Listen=>1) or die $@; IO::Socket::INET->new(PeerAddr=>"127.0.0.1:".$s->sockport) or die $@'`,
		"一時の場所への push":      `d=$(mktemp -d) && git init -q --bare "$d/b.git" && git init -q w && cd w && git commit -q --allow-empty -m x && git push -q "$d/b.git" HEAD:refs/heads/main`,
	} {
		if out, err := run(script); err != nil {
			t.Errorf("%s ができない: %v %s", name, err, out)
		}
	}
	for name, script := range map[string]string{
		"ワークスペースへの書き込み":           `echo ng > "$2/goals.md"`,
		"フローの追加":                  `mkdir -p "$2/flows/x"`,
		"DB の読み取り":                `cat "$3/flywheel.db"`,
		"試行の記録の読み取り":              `cat "$3/attempts/log"`,
		"試行の記録の一覧":                `ls "$3/attempts"`,
		"DB への書き込み":               `echo ng >> "$3/flywheel.db"`,
		"鍵の読み取り":                  `cat "$3/token"`,
		"鍵のハードリンク":                `ln "$3/token" x && cat x`,
		"DB のハードリンク":              `ln "$3/flywheel.db" y && echo ng >> y`,
		"目標のハードリンク":               `ln "$2/goals.md" g && echo ng >> g`,
		"鍵の複製":                    `cp "$3/token" z`,
		"鍵の移動":                    `mv "$3/token" t`,
		"上のディレクトリの名前の変更":          `mv "$1/demo" "$1/moved"`,
		"ssh の鍵の読み取り":             `cat "$HOME/.ssh/id"`,
		"ssh の鍵の一覧":               `ls "$HOME/.ssh"`,
		"gh の設定の読み取り":             `cat "$HOME/.config/gh/hosts.yml"`,
		"設定した場所の会話の記録":            `cat "$1/claude/projects/talk"`,
		"既定の場所の会話の記録":             `cat "$HOME/.claude/projects/talk"`,
		"設定した場所の Claude Code の認証": `cat "$1/claude/.credentials.json"`,
		"既定の場所の Claude Code の認証":  `cat "$HOME/.claude/.credentials.json"`,
		"設定した場所の Codex の認証":       `cat "$1/codex/auth.json"`,
		"既定の場所の Codex の認証":        `cat "$HOME/.codex/auth.json"`,
		"会話の記録の DB":               `cat "$HOME/.codex/history_1.sqlite"`,
		"控えへの push":               `git -C w push -q "$4" HEAD:refs/heads/main`,
	} {
		if out, err := run(script); err == nil {
			t.Errorf("%s ができた: %s", name, out)
		}
	}
	// Linux では外部の経路がない別のネットワーク名前空間になる。
	// 実行元がすでにオフラインでも、通信制限の付け忘れを検出する。
	if runtime.GOOS == "linux" {
		parent, err := os.Readlink("/proc/self/ns/net")
		if err != nil {
			t.Fatal(err)
		}
		if out, err := run("readlink /proc/self/ns/net"); err != nil || strings.TrimSpace(out) == parent {
			t.Errorf("通信の隔離を確認できない: %v %s", err, out)
		}
	}
	if out, err := run(`perl -MIO::Socket::INET -e '
		IO::Socket::INET->new(PeerAddr=>"192.0.2.1:80",Timeout=>1) and die "connected";
		die "$!" unless $^O eq "linux" ? $!{ENETUNREACH} : $!{EPERM};
	'`); err != nil {
		t.Errorf("外部への通信の拒否を確認できない: %v %s", err, out)
	}
	if b, err := os.ReadFile(ws + "/goals.md"); err != nil || string(b) != "secret" {
		t.Errorf("目標が変わった: %q %v", b, err)
	}
	if b, err := os.ReadFile(private + "/flywheel.db"); err != nil || string(b) != "secret" {
		t.Errorf("DB が変わった: %q %v", b, err)
	}
}
