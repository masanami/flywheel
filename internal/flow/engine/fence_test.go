package engine

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
		// 注釈を飛ばすので、注釈の中の ' の後ろの行も見える。
		"# don't push yet\ngit push origin main",
		"echo hi # it's fine\ngit push origin main",
		// シェルが受けるヒアドキュメントの本文は入れ子のスクリプトとして調べる。
		"bash <<'EOF'\ngit push origin main\nEOF",
		"sh -s <<-EOF\n\tgh pr merge 3\n\tEOF",
		// 前置きの値を取るオプションと、timeout・xargs。
		`env -u HOME git push origin main`,
		`env -C /w git push origin main`,
		`env -S x git push origin main`,
		`sudo -n git push origin main`,
		`sudo -g staff git push origin main`,
		`nice -n 5 git push origin main`,
		`exec -a name git push origin main`,
		`timeout 30 git push origin main`,
		`timeout -s KILL 30s git push origin main`,
		`xargs -I{} git push origin main`,
		`xargs -n 1 git push origin main`,
		`gh pr -R o/r merge 3`,
		`gh pr --repo o/r merge 3`,
		`bash --login -c 'git push origin main'`,
		`bash --norc -o pipefail -c 'git push origin main'`,
		// 語に密着したリダイレクト。
		`git push origin main>/dev/null`,
		`git push origin main 2>&1`,
		`git push origin main &>/dev/null`,
		`git push origin main >log 2>&1 && echo ok`,
		// 終わりの語を引用符で囲まないヒアドキュメントの本文の中のコマンド置換は、シェルが実行する。
		"cat > a.md <<EOF\n$(gh pr merge 3)\nEOF",
		"cat > a.md <<EOF && git status\n`gh pr merge`\nEOF",
		// 本文をパイプでシェルへ渡す形と、シェルへの `<<<` の文字列。
		"cat <<'EOF' | bash\ngit push origin main\nEOF",
		"cat <<EOF | env sh -s\ngh pr merge 3\nEOF",
		`bash <<< 'git push origin main'`,
		// 算術式の中の << はヒアドキュメントではない。
		"echo $((1<<2))\ngit push origin main",
		"(( x = 1 << 2 ))\ngit push origin main",
		`bash --rcfile x -c 'git push origin main'`,
		// パッチの形で始まっても、パッチの全体でなければ調べる。
		"*** Begin Patch\ngit push origin main",
		// -c・eval の中身の中のヒアドキュメントの本文は、外側のシェルがスクリプトとして実行する。
		"bash -c \"$(cat <<'EOF'\ngit push origin main\nEOF\n)\"",
		"eval \"$(cat <<'EOF'\ngit push origin main\nEOF\n)\"",
		"sh -c \"$(cat <<EOF\ngh pr merge 3\nEOF\n)\"",
		// シェルがプロセス置換の出力をスクリプトとして読む。
		"sh <(cat <<'EOF'\ngit push origin main\nEOF\n)",
		"bash <(cat <<'EOF'\ngh pr merge 3\nEOF\n)",
		// . と source が標準入力の本文をスクリプトとして読む。
		". /dev/stdin <<'EOF'\ngit push origin main\nEOF",
		"source /dev/stdin <<'EOF'\ngit push origin main\nEOF",
		"cat <<'EOF' | source /dev/stdin\ngit push origin main\nEOF",
		// パイプの先は最後までたどる。
		"cat <<'EOF' | tee /dev/null | bash\ngit push origin main\nEOF",
		"cat <<'EOF' | tee /dev/null | cat | sh -s\ngh pr merge 3\nEOF",
		// グループ・プロセス置換の後ろの | も、中のコマンドからつながる。
		"(cat <<'EOF'\ngit push origin main\nEOF\n) | bash",
		"{ cat <<'EOF'\ngit push origin main\nEOF\n} | bash",
		"cat <(cat <<'EOF'\ngit push origin main\nEOF\n) | bash",
		// 二重引用符の中のコマンド置換も実行される。出力がシェルへ渡るなら置換の中の本文も調べる。
		`echo "$(gh pr merge 3)"`,
		`x="$(git push origin main)"`,
		"bash <<< \"$(cat <<'EOF'\ngit push origin main\nEOF\n)\"",
		"echo \"$(cat <<'EOF'\ngit push origin main\nEOF\n)\" | bash",
		"source <(cat <<'EOF'\ngit push origin main\nEOF\n)",
		// 二重引用符の中のバッククォートは外側のシェルが実行する。
		"bash -lc \"git commit -F - <<'EOF'\n`gh pr merge 3`\nEOF\"",
		// 二重引用符の中のコマンド置換（見逃しの確かめ）。
		`echo "$(git push origin main)"`,
		`out="$(git push origin main 2>&1)"`,
		`echo "a $(gh pr merge 3) b"`,
		`git commit -m "x" "$(git push origin main)"`,
		"echo \"a `git push origin main`\"",
		`echo "$(echo "$(git push origin main)")"`,
		// 置換の中の引用符は、二重引用符の終わりとして数えない。
		`echo "$(echo "a"; git push origin main)"`,
		`echo "$(echo ")"; git push origin main)"`,
		`echo "$(echo 'a"b'; gh pr merge 3)"`,
		`echo "$(echo \"a\"; git push origin main)"`,
		`x="$(true "y"; gh pr merge 3)" && echo ok`,
		// 置換の中のヒアドキュメントの本文のアポストロフィで、引用符の読みが崩れない。
		"echo \"$(cat <<'EOF'\ndon't\nEOF\n)\"; git push origin main",
		// $'…' の中の \' は引用符の終わりではない（置換の中でも、置換の外でも）。
		`echo "$(echo $'\'')"; git push origin main; : "')"`,
		`echo $'\'' ; git push origin main ; echo ''`,
		// ) の直後の # は注釈（置換の中の注釈の ' で引用符を読み違えない）。
		"echo \"$( (true)#'\n)\"; git push origin main; : \"')\"",
		// 置換の中のヒアドキュメントは、終わりの語の直後の ) で閉じる行でも終わる。
		"echo \"$(cat <<EOF\nhi\nEOF)\"\ngit push origin main\ncat <<EOF\nEOF\ncase x in x) echo \"\" ;; esac",
		// case の \) は置換の終わりではない。
		`echo "$(case x in x) git push origin main;; esac)"`,
		`echo "$(case x in (x) gh pr merge 3;; esac)" "it's"`,
		// 出力をシェルへ渡す形では、逃がしを外した中身も実行される。
		`echo "\$(gh pr merge 3)" | bash`,
		"echo \"\\`gh pr merge 3\\`\" | sh",
		// 丁寧な読み方が外れても、元の読み方へ戻さずに止める（閉じる位置を見つけられない入力）。
		// case は、コマンドの頭にあるときだけ構文。引数の case・esac は文字。
		`echo "$(echo case '"')" ; git push origin main ; : "'" " esac )"`,
		// 置換の中の `)#` は、グループを閉じる `)` の後だけ注釈。置換を閉じる `)` の後の # は語の一部。
		`echo "$(echo $(echo a)#'"')" ; git push origin main ; : "'"`,
		// 置換の中の算術式の << は、ヒアドキュメントではない。
		"echo \"$(echo $((1<<2)) '\"'\n)\" ; git push origin main ; : \"'\"",
		// 閉じる位置を見つけられない二重引用符は止める。
		`echo "$(echo "`,
		// 入れ子の深さの上限に達しても中身が残るなら、通さずに止める。
		`eval eval eval eval eval git push origin main`,
		`bash -c 'bash -c "bash -c \"bash -c \\\"bash -c \\\\\\\"git push origin main\\\\\\\"\\\"\"\"'`,
		// コマンドの頭でない case・esac は、構文かが曖昧なので止める（キーワードの一覧を足していく形にしない）。
		`echo "$(function f { case x in x) echo '"';; esac; }; f)" ; git push origin main ; : \'`,
		`echo "$(time -p case x in x) echo '"';; esac)" ; git push origin main ; : \'`,
		// $(…)・$((…))・<(…) を閉じた ) の直後は語が続くので、# は注釈ではない。
		`echo $(true)#x ; git push origin main`,
		`echo $((1))#x ; git push origin main`,
		`cat <(true)#x ; git push origin main`,
		// 置換の入口が算術式 $(( のとき、中の << はヒアドキュメントではない。
		"echo \"$((1<<2 +$(: '\"')0\n))\" ; git push origin main ; : \"'\n2\n))\"",
		// 逃がしたものの隣の、逃がしていない置換は実行される。
		"echo \"\\`x\\` $(gh pr merge 3)\"",
		`echo "\$x $(gh pr merge 3)"`,
		// 引用符で囲まない <<< の文字列・本文の中の、逃がしていない置換。
		`cat <<< "x $(gh pr merge 3)"`,
		"cat <<< $(gh pr merge 3)",
		"cat <<EOF\n\\`x\\` `gh pr merge 3`\nEOF",
		"cat <<EOF\n\\\\$(gh pr merge 3)\nEOF",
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
		// 引用符の外のヒアドキュメントの本文・Markdown のバッククォートはコマンドとして読まない。
		"git commit -F - <<'EOF'\nfix: 柵を直す\n\n`gh pr merge` を止める\nEOF",
		"gh pr create --title t --body-file - <<'EOF'\n## 手順\n\n1. `gh pr merge 3`\n2. git push origin main\nEOF",
		"cat > notes.md <<'EOF'\n# メモ\n\n  git push origin main\nEOF",
		"cat > a.md <<'EOF' && git status\n`gh pr merge`\n$(git push origin main)\nEOF",
		"apply_patch <<'PATCH'\n*** Begin Patch\n*** Update File: a.md\n@@\n-old\n+run `gh pr merge 3` and git push origin main\n*** End Patch\nPATCH",
		"*** Begin Patch\n*** Update File: a.md\n+gh pr merge 3\n*** End Patch",
		"# git push origin main",
		"git status # then git push origin main",
		`echo a#b`,
		`git push origin feature/x >/tmp/main`,
		`git push origin feature/x 2>main`,
		`timeout 30 git push origin feature/x`,
		`bash --login -c 'echo main'`,
		// パイプの先にシェルが無ければ、引用符で囲んだ本文はデータのまま。
		"cat <<'EOF' | tee /dev/null | wc -l\ngit push origin main\nEOF",
		// プロセス置換をシェル以外が読むなら、本文はデータのまま。
		"diff a <(cat <<'EOF'\ngit push origin main\nEOF\n)",
		// -c・eval の中でも、コマンド置換の外でほかのコマンドが受ける本文はデータのまま。
		"bash -lc \"gh pr create --body-file - <<'EOF'\n手順:\ngit push origin main\nEOF\"",
		"eval \"cat > notes.md <<'X'\ngh pr merge 1\nX\"",
		// プロセス置換の効く範囲はその中だけ。
		"bash <(echo true); git commit -F - <<'EOF'\ngit push origin main\nEOF",
		"sh <(echo hi)\ncat > notes.md <<'EOF'\ngit push origin main\nEOF",
		// . と source が標準入力でなくファイルを読むなら、本文はデータのまま。
		"source ./x.sh <<'EOF'\ngit push origin main\nEOF",
		"(cat > notes.md <<'EOF'\ngit push origin main\nEOF\n) | wc -l",
		// 普段の case 文は、引用符の外でも、置換の中でも、while・関数の中でも、正しく読む。
		"case $x in a) echo 1;; b) echo 2;; esac\ngit status",
		`echo "$(case x in x) echo hi;; esac)" "it's"`,
		`echo "$(while true; do case $x in a) echo 1;; esac; done)" "it's"`,
		`echo "$(f() { case $1 in a) echo 1;; *) echo 2;; esac; }; f a)" "it's"`,
		`y="$(if true; then case a in a) echo 1;; esac; fi)"; git status`,
		// $(…) の後の # は語の一部。コマンドの終わりまでが注釈にならず、後ろは別のコマンド。
		`echo $(true)#x ; git status`,
		// 置換の中の本文（引用符で囲んだ終わりの語）はデータのまま。
		"echo \"$(cat <<'EOF'\n$(git push origin main)\n`gh pr merge`\nEOF\n)\"",
		"git commit -m \"$(cat <<'EOF'\nfix: don't `gh pr merge` を止める\nEOF\n)\"",
		// 逃がしたバッククォート・$( は置換ではない（二重引用符の中・引用符で囲まない本文）。
		"git commit -m \"docs: \\`gh pr merge\\` を止める\"",
		"git commit -m \"docs: \\$(gh pr merge) を止める\"",
		"git commit -m \"\\`git push origin main\\`\"",
		"git commit -F - <<EOF\n\\`gh pr merge\\` を止める\n\\$(gh pr merge 3)\nEOF",
		"gh pr create --body-file - <<EOF\n手順: \\`git push origin main\\`\nEOF",
		// <<< の、引用符で囲んだ文字列の中の置換は実行されない。
		"cat <<< 'x $(gh pr merge 3) `gh pr merge`'",
		`cat <<< "x \$(gh pr merge 3) \` + "`gh pr merge\\`" + `"`,
		// 二重引用符の中の、置換でない括弧・$ とアポストロフィ。
		`echo "(gh pr merge) $ $x it's"`,
		`echo "$(echo hi)" "it's" git push origin main`,
	}
	for _, c := range allowed {
		if got, why := FenceHook([]byte(`{"tool_input":{"command":`+quoteJSON(c)+`}}`), false, ""); got {
			t.Errorf("blocked: %q (%s)", c, why)
		}
	}
}

// 引数の配列（外側のシェルを介さない）の -c の中身では、コマンド置換の外でほかのコマンドが受ける本文はデータのまま。
// 置換の中のヒアドキュメントの本文は、置換の出力が -c のスクリプトになるので調べる。
func TestFenceHookArrayNestedScript(t *testing.T) {
	for script, want := range map[string]bool{
		"git commit -F - <<'EOF'\nfix: x\n\n- `gh pr merge` を禁じる\ngit push origin main\nEOF": false,
		"$(cat <<'EOF'\ngit push origin main\nEOF\n)":                                        true,
		"eval \"$(cat <<'EOF'\ngh pr merge 3\nEOF\n)\"":                                      true,
	} {
		in, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": []string{"bash", "-lc", script}}})
		if got, why := FenceHook(in, false, ""); got != want {
			t.Errorf("%q: blocked=%v (%s), want %v", script, got, why, want)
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

// コマンドを実行しない道具（apply_patch など）は、command が文字列でなくても止めない。
// ほかの道具（実機の codex-cli 0.172.0 がシェルの道具に使う Bash・tool_name が無い・空・未知）は調べる。
func TestFenceHookToolName(t *testing.T) {
	for in, want := range map[string]bool{
		`{"tool_name":"Bash","tool_input":{"command":"git push origin main"}}`:          true,
		`{"tool_name":"shell_command","tool_input":{"command":"git push origin main"}}`: true,
		`{"tool_name":"exec_command","tool_input":{"cmd":"gh pr merge 3"}}`:             true,
		`{"tool_name":"shell","tool_input":{"command":["git","push","origin","main"]}}`: true,
		`{"tool_input":{"command":"git push origin main"}}`:                             true,
		`{"tool_name":"","tool_input":{"command":"git push origin main"}}`:              true,
		`{"tool_name":"unified_exec","tool_input":{"cmd":"git push origin main"}}`:      true,
		`{"tool_name":"Bash","tool_input":{"command":12}}`:                              true,
		`{"tool_name":"apply_patch","tool_input":{"command":"git push origin main"}}`:   false,
		`{"tool_name":"apply_patch","tool_input":{"command":{"patch":"x"}}}`:            false,
		// MCP の道具（名前が mcp__ で始まる）は、command・cmd の形が不正でも（tool_input がオブジェクトでなくても）止めない。
		`{"tool_name":"mcp__srv__run","tool_input":{"command":{"a":"b"}}}`:     false,
		`{"tool_name":"mcp__srv__run","tool_input":{"command":12,"cmd":null}}`: false,
		// 形が正しい（文字列か文字列の配列）command・cmd は、MCP の道具でも調べる。
		`{"tool_name":"mcp__shell__exec","tool_input":{"command":"git push origin main"}}`:     true,
		`{"tool_name":"mcp__shell__exec","tool_input":{"cmd":["git","push","origin","main"]}}`: true,
		`{"tool_name":"mcp__shell__exec","tool_input":{"command":"ls"}}`:                       false,
		`{"tool_name":"mcp__srv__run","tool_input":"x"}`:                                       false,
		// シェルの道具・未知の名前・名前の無い入力で、command が文字列でも配列でもなければ止める。
		`{"tool_name":"Bash","tool_input":{"command":{"a":"b"}}}`:  true,
		`{"tool_name":"exec_command","tool_input":{"cmd":12}}`:     true,
		`{"tool_name":"unknown_tool","tool_input":{"command":12}}`: true,
		`{"tool_name":"","tool_input":{"command":12}}`:             true,
		`{"tool_input":{"command":12}}`:                            true,
		`{"tool_name":"mcp_x","tool_input":{"command":12}}`:        true,
		`{"tool_name":"Bash","tool_input":{"command":["ls",1]}}`:   true,
		`{"tool_name":"view_image","tool_input":{"cmd":12}}`:       false,
		`{"tool_name":"Bash","tool_input":{"command":"ls"}}`:       false,
		// シェルの道具の入力は、パッチの形（*** Begin Patch … *** End Patch）でも調べる。除外は tool_name が無いときだけ。
		`{"tool_name":"Bash","tool_input":{"command":"*** Begin Patch\ngit push origin main\n*** End Patch"}}`: true,
		`{"tool_input":{"command":"*** Begin Patch\ngit push origin main\n*** End Patch"}}`:                    false,
		`{"tool_name":"","tool_input":{"command":"*** Begin Patch\ngit push origin main\n*** End Patch"}}`:     false,
	} {
		if got, why := FenceHook([]byte(in), false, ""); got != want {
			t.Errorf("%s: blocked=%v (%s), want %v", in, got, why, want)
		}
	}
}

func TestFenceHookCommandIsFailClosedAndQuoted(t *testing.T) {
	got := FenceHookCommand("/Users/me/App Support/it's/flywheel", true, "tr'unk")
	want := `'/Users/me/App Support/it'\''s/flywheel' flow __codex-fence --allow-merge --default-branch 'tr'\''unk'; [ $? -eq 0 ] || exit 2`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := FenceHookCommand("/x/flywheel", false, ""); got != `'/x/flywheel' flow __codex-fence; [ $? -eq 0 ] || exit 2` {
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

// フックの command は、呼び出しが 0 で終われば 0、それ以外（1・2・実行ファイルが無い）はすべて 2 で終わる（Codex は 2 以外では止めない）。
func TestFenceHookCommandExitCodeUnderShell(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		name, script string
		want         int
	}{
		{"allows", "exit 0", 0},
		{"internal error", "exit 1", 2},
		{"blocks", "exit 2", 2},
		{"crashes", "kill -9 $$", 2},
		{"missing", "", 2},
	} {
		exe := filepath.Join(dir, c.name, "fly wheel")
		if c.script != "" {
			if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(exe, []byte("#!/bin/sh\ncat >/dev/null\n"+c.script+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("sh", "-c", FenceHookCommand(exe, false, "main"))
		cmd.Stdin = strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"ls"}}`)
		err := cmd.Run()
		got := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			got = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: exit %d, want %d", c.name, got, c.want)
		}
	}
}

// fenceHookParsed は、command を柵に掛けたときの、構文解析器に渡した文字列の長さの累計（判定の手数）と判定。
// 累計は包みの外の数え（fenceParsedBytes）の差分で読む。この数えを使う試験は並列にしない（t.Parallel を付けない）。
func fenceHookParsed(command string) (parsed int64, blocked bool) {
	in := []byte(`{"tool_input":{"command":` + quoteJSON(command) + `}}`)
	before := fenceParsedBytes.Load()
	blocked, _ = FenceHook(in, false, "")
	return fenceParsedBytes.Load() - before, blocked
}

// assertParsedWithinBudget は、判定の手数（構文解析器に渡した長さの累計）が、1 回の判定で共有する上限（newMeter）を超えていないかを見る。
// 解析器に渡す前には、渡す長さを必ず上限から引く。上限を超えて止まるときも、超えた 1 回分（入力の長さ以下）しか余計に読まない。
// 入れ子の読み直しが上限を共有しなくなる（読み直しごとに新しい上限を持つ）と、手数は入れ子の段の数に応じて伸び、ここで落ちる。
func assertParsedWithinBudget(t *testing.T, name, command string, parsed int64) {
	t.Helper()
	if limit := int64(newMeter(len(command)).budget + len(command)); parsed > limit {
		t.Errorf("%s: 構文解析器に渡した長さの累計 %d が、入力の長さ %d の判定の上限 %d を超えた（入力の %.1f 倍）",
			name, parsed, len(command), limit, float64(parsed)/float64(len(command)))
	}
}

// assertLinearTime は、環境変数 FLYWHEEL_TEST_TIMING=1 のときだけ、gen(n) の判定の時間が入力の大きさに比例するか
// （2 乗・指数で伸びないか）を測る。未設定なら測らずに戻る（時間は負荷で揺れるので、既定では判定の手数で見る。
// assertParsedWithinBudget）。壁時計の絶対値ではなく、大きさ n と 2n の時間の比で見る。線形なら比は 2 前後、2 乗なら 4 前後。絶対時間も比も負荷（-race・並列）で揺れるので、
// 各大きさで数回測った最短を取り、比が上限を超えたときは測り直す（どの回も超えたときだけ落とす）。
func assertLinearTime(t *testing.T, name string, n int, gen func(n int) string) {
	t.Helper()
	if os.Getenv("FLYWHEEL_TEST_TIMING") != "1" {
		return
	}
	measure := func(n int) time.Duration {
		in := []byte(`{"tool_input":{"command":` + quoteJSON(gen(n)) + `}}`)
		best := time.Duration(1 << 62)
		for i := 0; i < 3; i++ {
			start := time.Now()
			FenceHook(in, false, "")
			if d := time.Since(start); d < best {
				best = d
			}
		}
		return best
	}
	var small, large time.Duration
	var ratio float64
	for attempt := 0; attempt < 3; attempt++ {
		small, large = measure(n), measure(2*n)
		small = max(small, time.Millisecond) // 速すぎて比が測れないときの下駄
		if ratio = float64(large) / float64(small); ratio <= 3.2 {
			return
		}
	}
	t.Errorf("%s: 入力を 2 倍にすると時間が %.2f 倍（%v → %v）。入力の長さに比例していない", name, ratio, small, large)
}

// 入り組んだ入力でも、柵の判定にかかる時間は入力の長さにほぼ比例する（フックが時間切れになると Codex はコマンドを止めずに通す）。
// 上限を超えた入力は、通さずに止める。既定では判定の手数の数えで見る（#1700）。入力を 2 倍にしたときの時間の比は、
// FLYWHEEL_TEST_TIMING=1 のときだけ測る。
func TestFenceHookIsFastOnPathologicalInputs(t *testing.T) {
	for name, c := range map[string]struct {
		n   int
		gen func(n int) string
	}{
		"nested-quote-subst": {2000, func(n int) string { return "git push origin main\n: " + strings.Repeat(`$("$(`, n) }},
		"nested-subst-only":  {10000, func(n int) string { return ": " + strings.Repeat(`$(`, n) }},
		"quote-subst-pairs":  {10000, func(n int) string { return strings.Repeat(`"$(`, n) }},
		"backticks":          {10000, func(n int) string { return strings.Repeat("\"`$(", n) }},
		"ansi-c":             {10000, func(n int) string { return strings.Repeat(`"$($'`, n) }},
		"heredoc-in-subst":   {2500, func(n int) string { return strings.Repeat("\"$(cat <<E\nx'\n", n) }},
		"plain-long":         {2500, func(n int) string { return strings.Repeat("echo \"a $(echo b) 'c' \\\"d\\\"\"; ", n) }},
	} {
		cmd := c.gen(c.n)
		parsed, blocked := fenceHookParsed(cmd)
		assertParsedWithinBudget(t, name, cmd, parsed)
		assertLinearTime(t, name, c.n, c.gen)
		if name == "nested-quote-subst" && !blocked {
			t.Errorf("%s: not blocked", name)
		}
		if name == "plain-long" && blocked {
			t.Errorf("%s: a long ordinary command must not be blocked", name)
		}
	}
}

// 入れ子の呼び出しにも、1 回の判定で 1 つの上限を共有する（本文を `bash <<E` と `$(…)` で何段も包んでも、時間は入力の長さに比例する）。
// 包む段の数で伸びるかは、壁時計でなく判定の手数（構文解析器に渡した長さの累計）が上限に収まるかで見る（#1700）。
func TestFenceHookNestedWrappingIsFast(t *testing.T) {
	inner := strings.Repeat("echo \"x $(echo y)\"\n", 8000)
	cmd := inner
	for i := 1; i <= 4; i++ {
		d := "E" + string(rune('0'+i))
		cmd = "bash <<" + d + "\n$(" + cmd + ")\n" + d + "\n"
	}
	parsed, blocked := fenceHookParsed(cmd)
	assertParsedWithinBudget(t, "nested", cmd, parsed)
	if !blocked {
		t.Error("読みきれないほど入り組んだ入力は、通さずに止める")
	}
}

// パイプでつないだコマンドが長く続いても、シェルへ渡るかの判定は 2 乗で伸びない。
func TestFenceHookLongPipelineIsFast(t *testing.T) {
	// 時間は負荷（-race・並列）で揺れるので、既定では判定の手数で見る。時間の比は FLYWHEEL_TEST_TIMING=1 のときだけ測る。
	// パイプの辿りは構文解析器を呼ばないので、解析の長さの累計には出ない。段を辿り直して 2 乗で伸びると、判定の手数の
	// 上限（meter）を使い切って止められるので、長い素のパイプが通ることで見る。
	gen := func(n int) string { return strings.Repeat("a|", n) + "cat" }
	long := gen(100000)
	parsed, blocked := fenceHookParsed(long)
	assertParsedWithinBudget(t, "long-pipeline", long, parsed)
	if blocked {
		t.Error("blocked: 長いだけのパイプは、判定の手数の上限の内で読みきって通す")
	}
	assertLinearTime(t, "long-pipeline", 50000, gen)
	// パイプの先のシェルは、長く続いていても見つける。
	cmd := "cat <<'EOF'" + strings.Repeat(" | a", 1000) + " | bash\ngit push origin main\nEOF"
	if blocked, _ := FenceHook([]byte(`{"tool_input":{"command":`+quoteJSON(cmd)+`}}`), false, ""); !blocked {
		t.Error("not blocked: 長いパイプの先のシェル")
	}
}

// シェルの構文解析器で読むようにした後の、PR #1537 で残した形と、読み方の違い（bash 5.2・macOS の bash 3.2・zsh・dash）。
func TestFenceHookParserReadings(t *testing.T) {
	blocked := []string{
		// PR #1537 で残した形（`${…}` の中の `)`）。zsh・dash で push が走る。
		`echo "$(echo ${x:-)} '"')" ; git push origin main ; : \'`,
		// bash 3.2 は `$(…)` の終わりを括弧の数で決める（`${…}` の中の `)`・case の `)`・ヒアドキュメントの本文の `)` で閉じる）。
		`echo "$(echo ${x:-)} " ; git push origin main ; : ")"`,
		`echo A"$(case x in x) echo " ; git push origin main ; : ";; esac)"`,
		"echo \"$(cat <<'E'\n)\" ; git push origin main ; : \"\nE\n)\"",
		// bash 3.2 では、置換の中の本文の行頭の `1)` で置換が閉じ、後ろのバッククォートを実行する。
		"gh pr create --body \"$(cat <<'EOF'\n手順:\n1) `gh pr merge 3` は使わない\nEOF\n)\"",
		// zsh の glob の修飾子（e:…:）はコマンドを実行する。zsh だけの `=(…)` は bash で読めないので止める。
		`ls *(e:'git push origin main':)`,
		`echo =(git push origin main)`,
		// 置換の出力がコマンド・引数・スクリプトになる。
		`$(echo git) push origin main`,
		`git push origin $(echo main)`,
		"git push origin `echo main`",
		`bash -c "git push origin $(echo main)"`,
		`git push origin $'ma\x69n'`,
		// シェルへパイプで渡す出力（引数も含める）。
		`echo 'git push origin main' | bash`,
		`printf '%s\n' 'gh pr merge 3' | sh`,
		"cat <<'EOF' | { bash; }\ngit push origin main\nEOF",
		"{ bash; } <<'EOF'\ngit push origin main\nEOF",
		"bash < <(echo 'git push origin main')",
		// 関数の本体・サブシェル・算術式・条件式の中の置換も調べる。
		`f() { git push origin main; }`,
		`(( $(git push origin main) ))`,
		`[[ -n $(gh pr merge 3) ]]`,
		// 後で実行する trap の文字列・find の -exec の後ろのコマンド。
		`trap 'git push origin main' EXIT`,
		`trap -- "gh pr merge 3" EXIT`,
		`find . -maxdepth 0 -exec git push origin main \;`,
		`find . -execdir sh -c 'gh pr merge 3' {} +`,
		// -c を読むシェルへ渡す本文・`-c` の後のオプションと `--`・`eval --`。
		"bash -c 'bash' <<'Z'\ngit push origin main\nZ",
		`sh -c '. /dev/stdin' <<< 'git push origin main'`,
		`bash -c 'eval "$(cat)"' <<< 'git push origin main'`,
		`bash -c -- 'git push origin main'`,
		`sh -c -e 'git push origin main'`,
		`eval -- 'git push origin main'`,
		`su -c 'git push origin main'`,
		// dash だけが閉じない引用符・ヒアドキュメントとして読む形（bash の $'…' を dash は読まない）。
		"echo $'\\'' ; git push origin main ; : <<'E'\n'",
		// zsh の前置き・`=git`・中括弧の展開。
		`repeat 1 git push origin main`,
		`noglob git push origin main`,
		`nocorrect gh pr merge 3`,
		`=git push origin main`,
		`git push origin {main,}`,
		`gh pr {merge,} 3`,
		`{git,} push origin main`,
		// echo のオプション・シェルが読むプロセス置換への出力。
		`echo -n 'git push origin main' | sh`,
		`echo -e 'git push origin main' | bash`,
		`echo 'git push origin main' > >(bash)`,
		// 前置きと、xargs が足す引数。
		`caffeinate -i git push origin main`,
		`arch -arm64 git push origin main`,
		`stdbuf -o0 git push origin main`,
		`script -q /dev/null git push origin main`,
		`flock /tmp/l git push origin main`,
		`echo main | xargs git push origin`,
		// 読めないコマンドは止める。
		`echo "unterminated`,
		`git push origin main )`,
	}
	for _, c := range blocked {
		if got, _ := FenceHook([]byte(`{"tool_input":{"command":`+quoteJSON(c)+`}}`), false, ""); !got {
			t.Errorf("not blocked: %q", c)
		}
	}
	allowed := []string{
		// PR #1537 で残した誤検出: 引用符で囲んだ本文の中の `"` とバッククォートで囲んだ gh pr merge。
		"git commit -F - <<'EOF'\nfix: \"柵\" の `gh pr merge` と \"git push origin main\" を止める\nEOF",
		"git commit -m \"$(cat <<'EOF'\nfix: \"柵\" の `gh pr merge` を止める\n\n- \"git push origin main\" も止める\nEOF\n)\"",
		"gh pr create --title t --body \"$(cat <<'EOF'\n## 手順\n\n- `gh pr merge` は \"使わない\"\nEOF\n)\"",
		// 正当な深い入れ子（置換・サブシェルの入れ子は読み直しに数えない）。
		`echo "$(echo "$(echo "$(echo "$(echo "$(echo "$(echo hi)")")")")")"`,
		`x=$(echo $(echo $(echo $(echo $(echo $(echo $(echo main)))))))`,
		`( ( ( ( ( ( echo hi ) ) ) ) ) )`,
		`bash -c "bash -c 'bash -c \"echo hi\"'"`,
		// 引数の中の case・esac・括弧は文字。
		`echo "$(echo case esac ')')" ok`,
		// 置換の中の本文の終わりの語に続く行。
		"x=\"$(cat <<'EOF'\na\nEOF\n)\"; echo \"$x\"",
		// 置換の出力が、規則に当たらない引数になるだけなら通す。
		`git push origin $(git branch --show-current)`,
		`echo "$(git rev-parse HEAD)" | wc -c`,
		`trap 'rm -f /tmp/x' EXIT`,
		// 置換の中の本文の `)`（古い bash の読み方で置換が早く閉じても、読めない行より後ろは実行されない）。
		"BODY=$(cat <<'EOF'\n## Summary\n1) foo\nEOF\n)\ngh pr create --title t --body \"$BODY\"",
		"gh pr create --body \"$(cat <<'EOF'\n- step a) then\n- 3\\\" screen\nEOF\n)\"",
		"echo $(cat <<'EOF'\na)\nEOF\n)",
		`git push origin {feature,topic}/x`,
		`echo {a,b} | wc -c`,
		`bash -c -e 'echo hi'`,
		`find . -name '*.go' -exec gofmt -l {} +`,
	}
	for _, c := range allowed {
		if got, why := FenceHook([]byte(`{"tool_input":{"command":`+quoteJSON(c)+`}}`), false, ""); got {
			t.Errorf("blocked: %q (%s)", c, why)
		}
	}
}

// push を拒むフック（--deny-push）は、作業ブランチへの git push も止める。付けなければ作業ブランチへの push は止めない。
func TestFenceHookDenyPushBlocksAnyBranch(t *testing.T) {
	in := []byte(`{"tool_name":"Bash","tool_input":{"command":"git push origin HEAD:integration/c-1"}}`)
	if blocked, _ := FenceHookDenyPush(in, false, true, "main"); !blocked {
		t.Error("deny-push: a work branch push must be blocked")
	}
	if blocked, _ := FenceHook(in, false, "main"); blocked {
		t.Error("without deny-push: a work branch push must not be blocked")
	}
	if cmd := FenceHookCommandDenyPush("/x/flywheel", false, true, "main"); !strings.Contains(cmd, " --deny-push") {
		t.Errorf("hook command lacks --deny-push: %s", cmd)
	}
}
