package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
)

// Codex のステップの子に掛ける、gh pr merge と既定ブランチへの git push の柵。
//
// Claude の子には `--disallowedTools` の規則（deny.go）で渡すが、Codex には起動ごとに規則を渡す口が無い。代わりに、道具を使う前の
// フック（codex.HookFence）を載せ、フックが `flywheel __codex-fence`（FenceHook）を呼ぶ。フックはコマンドの文字列を受け、
// deny.go と同じ規則（disallowedTools の値）に当てて、当たれば終了コード 2 で止める。
// 規則は Claude の子と同じ 1 つの定義（denyPRMerge・PushDenyRules）から作り、Codex 側だけ別の規則を持たない。
//
// コマンドの形で当てる柵で、壁ではない。Claude の子との違いは、規則に当てる前にコマンドを字句に分けて、引用符・
// `git -C … push`・`git -c … push`・`gh -R … pr merge`・`command git`・`env git`・`bash -c '…'` などを畳むこと。
// それでも `gh api`・引数の無い `git push`（追跡先が既定ブランチのとき）・別のスクリプトの中での実行・変数や別名を介した組み立てなどは抜けられる。

// FenceHookCmd は、フックが呼ぶ flywheel の内部コマンドの名前（flywheel help に出さない）。
const FenceHookCmd = "__codex-fence"

// FenceExitBlocked は、フックが「このコマンドを実行させない」を伝える終了コード（Codex の仕様）。
const FenceExitBlocked = 2

// shellQuote は POSIX シェルの単一引用符で 1 語にする。
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// FenceHookCommand は Codex のフックの command を組み立てる。exe は flywheel の実行ファイル、allowMerge は gh pr merge を許すか、
// defaultBranch は守る既定ブランチ（分からなければ空）。
//
// 呼び出しが終了コード 0 以外で終わったとき（実行ファイルが無い・起動に失敗した・内部の誤り）はすべて 2 にして止める。
// Codex は 2 以外の失敗ではコマンドを止めない（fail-open）ので、そのままにすると柵が黙って外れる。
func FenceHookCommand(exe string, allowMerge bool, defaultBranch string) string {
	parts := []string{shellQuote(exe), FenceHookCmd}
	if allowMerge {
		parts = append(parts, "--allow-merge")
	}
	if defaultBranch != "" {
		parts = append(parts, "--default-branch", shellQuote(defaultBranch))
	}
	return strings.Join(parts, " ") + "; [ $? -eq 0 ] || exit 2"
}

// fenceNotice は Codex のステップの指示文の末尾に足す禁止の文。フックの補助で、強制力は無い。
func fenceNotice(allowMerge bool) string {
	s := "\n## 禁止する操作\n\n- 既定ブランチへ `git push` しない（`--all`・`--mirror` などのまとめての push を含む）。\n"
	if !allowMerge {
		s += "- `gh pr merge` を実行しない。\n"
	}
	return s + "- 拒否されたら、別の形のコマンドで回避しない。\n"
}

// fenceRules は、フックが当てる規則（Claude の子の `--disallowedTools` の値と同じ）。
func fenceRules(allowMerge bool, defaultBranch string) []string {
	var rules []string
	if !allowMerge {
		rules = append(rules, denyPRMerge)
	}
	return append(rules, PushDenyRules(defaultBranch)...)
}

// FenceHook はフックの本体。stdin はフックの入力（Codex が渡す JSON。tool_input にコマンドがある）。
// 返す blocked が真ならコマンドを止める（reason は止める理由）。入力を読めなければ止める（fail-closed）。
func FenceHook(input []byte, allowMerge bool, defaultBranch string) (blocked bool, reason string) {
	var in struct {
		ToolInput map[string]json.RawMessage `json:"tool_input"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return true, "フックの入力を読めない: " + err.Error()
	}
	rules := fenceRules(allowMerge, defaultBranch)
	for _, key := range []string{"command", "cmd"} {
		raw, ok := in.ToolInput[key]
		if !ok {
			continue
		}
		command, err := commandText(raw)
		if err != nil {
			return true, fmt.Sprintf("tool_input.%s を読めない: %v", key, err)
		}
		if rule, hit := FenceBlocked(command, rules); hit {
			return true, "flywheel の柵: 委譲の子には許さないコマンド（" + rule + "）"
		}
	}
	return false, ""
}

// commandText は tool_input の command（文字列か、引数の配列）をシェルの 1 行にする。配列は各要素を引用符で 1 語にする。
func commandText(raw json.RawMessage) (string, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	var a []string
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", errors.New("文字列でも文字列の配列でもない")
	}
	q := make([]string, len(a))
	for i, v := range a {
		q[i] = shellQuote(v)
	}
	return strings.Join(q, " "), nil
}

// FenceBlocked は、コマンド（シェルの 1 行）の中に rules（`Bash(<前方一致>:*)` か `Bash(<ワイルドカード>)` の形）に当たる
// コマンドがあるか。当たった規則を返す。
func FenceBlocked(command string, rules []string) (string, bool) {
	return fenceBlocked(command, rules, 0)
}

const fenceMaxDepth = 4

func fenceBlocked(command string, rules []string, depth int) (string, bool) {
	for _, words := range splitCommands(command) {
		words = stripLauncher(words)
		if len(words) == 0 {
			continue
		}
		// bash -c '…'・eval '…' の中身も調べる。
		if depth < fenceMaxDepth {
			if script, ok := nestedScript(words); ok {
				if rule, hit := fenceBlocked(script, rules, depth+1); hit {
					return rule, true
				}
			}
		}
		line := strings.Join(foldGlobalOptions(words), " ")
		for _, rule := range rules {
			if ruleMatches(rule, line) {
				return rule, true
			}
		}
	}
	return "", false
}

// ruleMatches は規則 1 つが、畳んだコマンド 1 つに当たるか。
func ruleMatches(rule, line string) bool {
	inner, ok := strings.CutSuffix(strings.TrimPrefix(rule, "Bash("), ")")
	if !ok || !strings.HasPrefix(rule, "Bash(") {
		return false
	}
	if prefix, ok := strings.CutSuffix(inner, ":*"); ok {
		return line == prefix || strings.HasPrefix(line, prefix+" ")
	}
	return wildcardMatch(inner, line)
}

// wildcardMatch は `*`（0 文字以上）だけを持つパターンの全体一致。
func wildcardMatch(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, last) && len(s) >= len(last)
}

// splitCommands はシェルの 1 行を、`;`・`&&`・`||`・`|`・`&`・改行・`(`・`)`・バッククォートで区切った
// 単純なコマンドごとの語の列にする。引用符（`'…'`・`"…"`）とバックスラッシュは外して 1 語にする
// （`"ma"in` も `main` になる）。シェルの完全な解釈ではない。
func splitCommands(s string) [][]string {
	var out [][]string
	var words []string
	var cur strings.Builder
	inWord := false
	endWord := func() {
		if inWord {
			words = append(words, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	endCommand := func() {
		endWord()
		if len(words) > 0 {
			out = append(out, words)
			words = nil
		}
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch r {
		case '\'':
			inWord = true
			for i++; i < len(rs) && rs[i] != '\''; i++ {
				cur.WriteRune(rs[i])
			}
		case '"':
			inWord = true
			for i++; i < len(rs) && rs[i] != '"'; i++ {
				if rs[i] == '\\' && i+1 < len(rs) && strings.ContainsRune("\"\\$`", rs[i+1]) {
					i++
				}
				cur.WriteRune(rs[i])
			}
		case '\\':
			if i+1 < len(rs) {
				i++
				if rs[i] != '\n' {
					inWord = true
					cur.WriteRune(rs[i])
				}
			}
		case ' ', '\t':
			endWord()
		case '\n', ';', '&', '|', '(', ')', '`':
			endCommand()
		default:
			inWord = true
			cur.WriteRune(r)
		}
	}
	endCommand()
	return out
}

// launchers は、あとに続くコマンドをそのまま実行する語（先頭から外す）。
var launchers = map[string]bool{
	"{": true, "}": true, "!": true, "if": true, "then": true, "else": true, "elif": true, "do": true, "while": true, "until": true,
	"time": true, "command": true, "builtin": true, "exec": true, "nohup": true, "env": true, "sudo": true, "nice": true,
}

// launcherValued は、launchers のオプションのうち、値を別の語で取るもの（`env -u NAME`・`sudo -u user`・`nice -n 5`）。
var launcherValued = map[string]bool{"-u": true, "-g": true, "-C": true, "-n": true}

// stripLauncher はコマンドの先頭の、環境変数の代入（`NAME=値`）・launchers・launchers のオプションを外す。
func stripLauncher(words []string) []string {
	afterLauncher := false
	for len(words) > 0 {
		w := words[0]
		switch {
		case isAssignment(w):
			words = words[1:]
		case launchers[w]:
			words, afterLauncher = words[1:], true
		case afterLauncher && strings.HasPrefix(w, "-") && len(w) > 1:
			if launcherValued[w] && len(words) > 1 {
				words = words[1:]
			}
			words = words[1:]
		default:
			return words
		}
	}
	return words
}

func isAssignment(w string) bool {
	i := strings.Index(w, "=")
	if i <= 0 {
		return false
	}
	for j, r := range w[:i] {
		letter := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !letter && (j == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// nestedScript は `sh -c '…'`・`bash -lc '…'`・`eval …` のスクリプトの文字列。
func nestedScript(words []string) (string, bool) {
	switch path.Base(words[0]) {
	case "eval":
		return strings.Join(words[1:], " "), len(words) > 1
	case "sh", "bash", "zsh", "dash", "ksh":
		for i := 1; i < len(words); i++ {
			w := words[i]
			if !strings.HasPrefix(w, "-") || strings.HasPrefix(w, "--") {
				break
			}
			if strings.Contains(w, "c") && i+1 < len(words) {
				return words[i+1], true
			}
		}
	}
	return "", false
}

// foldGlobalOptions は git・gh の、サブコマンドの前にある全体のオプションを外す。
// `git -C dir -c k=v push …` → `git push …`、`gh -R o/r pr merge` → `gh pr merge`。実行ファイルのパスは名前だけにする。
func foldGlobalOptions(words []string) []string {
	name := path.Base(words[0])
	var valued map[string]bool
	switch name {
	case "git":
		valued = map[string]bool{"-C": true, "-c": true, "--git-dir": true, "--work-tree": true, "--namespace": true, "--config-env": true, "--exec-path": true, "--super-prefix": true, "--attr-source": true}
	case "gh":
		valued = map[string]bool{"-R": true, "--repo": true, "--hostname": true}
	default:
		return words
	}
	out := []string{name}
	i := 1
	for i < len(words) && strings.HasPrefix(words[i], "-") {
		if valued[words[i]] {
			i++
		}
		i++
	}
	if i > len(words) {
		i = len(words)
	}
	return append(out, words[i:]...)
}
