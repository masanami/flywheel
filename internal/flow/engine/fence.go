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
// フック（codex.HookFence）を載せ、フックが `flywheel flow __codex-fence`（FenceHook）を呼ぶ。フックはコマンドの文字列を受け、
// deny.go と同じ規則（disallowedTools の値）に当てて、当たれば終了コード 2 で止める。
// 規則は Claude の子と同じ 1 つの定義（denyPRMerge・PushDenyRules）から作り、Codex 側だけ別の規則を持たない。
//
// コマンドの形で当てる柵で、壁ではない。Claude の子との違いは、規則に当てる前にコマンドを字句に分けて、引用符・
// `git -C … push`・`git -c … push`・`gh -R … pr merge`・`command git`・`env git`・`bash -c '…'` などを畳むこと。
// それでも `gh api`・引数の無い `git push`（追跡先が既定ブランチのとき）・別のスクリプトの中での実行（`cat > p.sh …; bash p.sh` を含む）・変数や別名を介した組み立てなどは抜けられる。

// FenceHookGroup は、フックが呼ぶ内部の入口を置くコマンドの語（`flywheel flow __codex-fence` の `flow`）。
// FenceHookCommand と CLI の振り分け（internal/cli）の両方がこの定数を使う。
const FenceHookGroup = "flow"

// FenceHookCmd は、フックが呼ぶ flywheel の内部の入口（`flywheel flow __codex-fence`）の名前（flywheel help に出さない）。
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
	parts := []string{shellQuote(exe), FenceHookGroup, FenceHookCmd}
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

// nonShellTools は、柵が調べない道具の名前（tool_name）。コマンドを実行しない道具だけを挙げる（除外の一覧）。
// codex-cli 0.172.0 はシェルの道具の呼び出しを `Bash` の名前でフックへ渡す（apply_patch をシェルから呼ぶ形も `Bash`）。
// MCP の道具（名前が mcp__ で始まる。mcp__<サーバ>__<道具>）は、command・cmd が文字列でも文字列の配列でもないとき（tool_input が
// オブジェクトでないときを含む）だけ止めない（入力の形はサーバごとに自由）。形が正しければ、シェルの道具と同じに調べる
// （シェルを実行する MCP の道具がありうる）。
// 一覧に無い名前（シェルの道具の名前が変わったときを含む）は調べる側に倒す。調べる道具・名前の無い入力で、
// command が文字列でも文字列の配列でもないものは止める。
var nonShellTools = map[string]bool{"apply_patch": true, "view_image": true, "request_user_input": true, "update_plan": true, "web_search": true, "get_goal": true, "create_goal": true, "update_goal": true}

// mcpToolPrefix は、MCP の道具の名前の先頭。
const mcpToolPrefix = "mcp__"

// FenceHook はフックの本体。stdin はフックの入力（Codex が渡す JSON。tool_input にコマンドがある）。
// 返す blocked が真ならコマンドを止める（reason は止める理由）。入力を読めなければ止める（fail-closed）。
//
// コマンドを実行しない道具（nonShellTools。apply_patch など）は通す。MCP の道具は、command・cmd の形が不正でも止めない。ほかの道具（tool_name が無い・空・未知を含む）は調べる。
// tool_name が無い（空を含む）ときに限り、パッチの全体（`*** Begin Patch` で始まり `*** End Patch` で終わる文字列）も通す
// （パッチの本文はコマンドではない）。tool_name がある（`Bash` などのシェルの道具を含む）ときは、パッチの形でも調べる。
func FenceHook(input []byte, allowMerge bool, defaultBranch string) (blocked bool, reason string) {
	var in struct {
		ToolName  *string         `json:"tool_name"`
		ToolInput json.RawMessage `json:"tool_input"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return true, "フックの入力を読めない: " + err.Error()
	}
	if in.ToolName != nil && nonShellTools[*in.ToolName] {
		return false, ""
	}
	// MCP の道具は、入力の形がサーバごとに自由なので、command・cmd の形が不正でも止めない。形が正しければ（文字列か文字列の配列）調べる。
	lenient := in.ToolName != nil && strings.HasPrefix(*in.ToolName, mcpToolPrefix)
	var toolInput map[string]json.RawMessage
	if len(in.ToolInput) > 0 && string(in.ToolInput) != "null" {
		if err := json.Unmarshal(in.ToolInput, &toolInput); err != nil {
			if lenient {
				return false, ""
			}
			return true, "tool_input を読めない: " + err.Error()
		}
	}
	noToolName := in.ToolName == nil || *in.ToolName == ""
	rules := fenceRules(allowMerge, defaultBranch)
	for _, key := range []string{"command", "cmd"} {
		raw, ok := toolInput[key]
		if !ok {
			continue
		}
		command, err := commandText(raw)
		if err != nil {
			if lenient {
				continue
			}
			return true, fmt.Sprintf("tool_input.%s を読めない: %v", key, err)
		}
		if t := strings.TrimSpace(command); noToolName && strings.HasPrefix(t, "*** Begin Patch") && strings.HasSuffix(t, "*** End Patch") {
			continue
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
	return fenceBlocked(newMeter(len(command)), command, rules, 0, false, false)
}

const fenceMaxDepth = 4

// shells は、`-c` の文字列やヒアドキュメントの本文をスクリプトとして実行するシェル。
var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true}

// readsScript は、標準入力（ヒアドキュメントの本文・パイプ・プロセス置換）をスクリプトとして実行しうるコマンドか。
// シェル（shells）と、`. /dev/stdin`・`source /dev/stdin`（引数がプロセス置換だけの `source <(…)` も）の `.`・`source`。
func readsScript(words []string) bool {
	if words[0] == "." || words[0] == "source" {
		return len(words) == 1 || stdinPaths[words[1]]
	}
	return shells[path.Base(words[0])]
}

// stdinPaths は、標準入力を指すパス。
var stdinPaths = map[string]bool{"/dev/stdin": true, "/dev/fd/0": true, "/proc/self/fd/0": true}

// fenceBlocked は command の中の各コマンドを rules に当てる。allBodies が真なら、ヒアドキュメントの本文を受けるコマンドに関わらず、
// 本文をすべてスクリプトとして調べる。真で呼ぶのは、出力がスクリプトとして実行されるコマンド置換の中身を調べる段
// （`bash -c "$(cat <<'EOF' … EOF)"`・`eval "$(…)"`・`bash <<< "$(…)"`・`echo "$(…)" | bash` の `$(…)` の中）だけ。
// substBodies が真なら（-c・eval の中身を調べる段）、中身の中のコマンド置換（`$(…)`）の中のコマンドが受ける本文をすべて調べる
// （置換の出力が外側のシェルのスクリプトになる）。置換の外でほかのコマンドが受ける本文はデータのまま。
//
// 字句の読み方は 2 つ（reading）で、どちらかで当たれば止める。丁寧な読み方で読む量の上限を超えた入力も止める。
func fenceBlocked(m *meter, command string, rules []string, depth int, allBodies, substBodies bool) (string, bool) {
	for _, careful := range []bool{true, false} {
		if rule, hit := fenceBlockedWith(&reading{careful: careful, m: m}, command, rules, depth, allBodies, substBodies); hit {
			return rule, true
		}
	}
	return "", false
}

// ruleTooComplex は、読む量の上限を超えた・丁寧な読み方で読みきれない（引用符の閉じる位置を見つけられない）・入れ子が深すぎるコマンドを
// 止めるときの、規則の代わりの表示。
const ruleTooComplex = "読みきれないほど入り組んだコマンド"

func fenceBlockedWith(r *reading, command string, rules []string, depth int, allBodies, substBodies bool) (string, bool) {
	// どちらの読み方も、1 回の呼び出しで文字列の長さだけ読む。入れ子の呼び出しも同じ上限（meter）を使う。
	if !r.spend(len(command)) {
		return ruleTooComplex, true
	}
	cmds := splitCommands(r, command)
	if r.m.over {
		return ruleTooComplex, true
	}
	shellAhead := pipelinesToShell(cmds)
	// 同じ畳んだコマンドが続くときは、規則との文字列照合だけを使い回す。
	// 字句・入れ子・読む量の検査は各コマンドで従来どおり行う。
	var lastLine string
	var checkedLine bool
	for i, c := range cmds {
		words := stripLauncher(c.words)
		if len(words) == 0 {
			// `x="$(git push origin main)"` の代入だけのコマンドでも、置換は実行される。
			for _, sub := range c.quotedSubs {
				if depth >= fenceMaxDepth { // 入れ子の中身が残るのに、深さの上限で調べられない
					return ruleTooComplex, true
				}
				if rule, hit := fenceBlocked(r.m, sub, rules, depth+1, false, false); hit {
					return rule, true
				}
			}
			continue
		}
		// bash -c '…'・eval '…' の中身と、シェルが受けるヒアドキュメントの本文も調べる。ほかのコマンドが受ける本文はデータとして飛ばす。
		{
			type nested struct {
				script                 string
				allBodies, substBodies bool
			}
			var scripts []nested
			// 出力をシェルが読む（本文を受けるのがシェル〔`. /dev/stdin` を含む〕・パイプの先〔グループの後ろの `|` も最後までたどる〕にシェルがある・
			// シェルが読むプロセス置換の中にある）。
			toShell := readsScript(words) || shellAhead[i] || inShellProcSubst(cmds, c)
			script, isNested := nestedScript(words)
			if isNested {
				// -c・eval の中身はスクリプト。中身の中のコマンド置換の出力もスクリプトになる。
				scripts = append(scripts, nested{script, false, true})
			}
			// 二重引用符の中のコマンド置換（`echo "$(…)"`）も実行される。出力がシェルへ渡る（-c・eval の引数を含む）なら、置換の中の本文もすべて調べる。
			for _, sub := range c.quotedSubs {
				scripts = append(scripts, nested{sub, toShell || isNested, false})
			}
			// シェルが受ける本文（allBodies の段では、どのコマンドが受ける本文も）は全体を、
			// そうでなくても終わりの語を引用符で囲まないヒアドキュメントは、本文の中のコマンド置換（`$(…)`・バッククォート）を調べる。
			for _, h := range c.heredocs {
				if allBodies || toShell || (substBodies && c.inCmdSubst) {
					scripts = append(scripts, nested{h.body, false, false})
					if toShell { // `bash <<< "$(cat <<'EOF' …)"` の置換の出力もスクリプトになる
						for _, sub := range r.substitutions(h.body) {
							scripts = append(scripts, nested{sub, true, false})
						}
					}
				} else if !h.quoted {
					for _, sub := range r.substitutions(h.body) {
						scripts = append(scripts, nested{sub, false, false})
					}
				}
			}
			// 出力をシェルへ渡す形（`echo "\$(gh pr merge 3)" | bash`）では、逃がしを外した中身がシェルのスクリプトになる。
			if toShell {
				for _, sub := range c.shellSubs {
					scripts = append(scripts, nested{sub, true, false})
				}
			}
			if r.m.over || (len(scripts) > 0 && depth >= fenceMaxDepth) {
				return ruleTooComplex, true
			}
			for _, n := range scripts {
				if rule, hit := fenceBlocked(r.m, n.script, rules, depth+1, n.allBodies, n.substBodies); hit {
					return rule, true
				}
			}
		}
		line := strings.Join(foldGlobalOptions(words), " ")
		if checkedLine && line == lastLine {
			continue // 直前の照合ではどの規則にも当たらなかった。
		}
		for _, rule := range rules {
			if ruleMatches(rule, line) {
				return rule, true
			}
		}
		lastLine, checkedLine = line, true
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
	first, _, hasWildcard := strings.Cut(pattern, "*")
	if !hasWildcard {
		return pattern == s
	}
	if !strings.HasPrefix(s, first) { // 大半のコマンドはここで外れる（長い入力で、規則ごとに分割し直さない）
		return false
	}
	parts := strings.Split(pattern, "*")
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

// pipelinesToShell は、各コマンド cmds[i] について、`|` でつながる先のコマンド（最後までたどる。`( … ) | bash`・`{ …; } | bash` のように
// グループの後ろの `|` は、グループの中のコマンドからつながる）に、シェルとして読むものがあるかを返す。
// つなぐ先は後ろのコマンドだけなので、後ろから 1 回走査する（先頭から毎回たどると 2 乗で伸びる）。
func pipelinesToShell(cmds []simpleCommand) []bool {
	toShell := make([]bool, len(cmds))
	for j := len(cmds) - 1; j >= 0; j-- {
		next := -1
		switch {
		case cmds[j].pipe && j+1 < len(cmds):
			next = j + 1
		case cmds[j].groupPipeTo > 0 && cmds[j].groupPipeTo-1 < len(cmds):
			next = cmds[j].groupPipeTo - 1
		}
		if next > j {
			toShell[j] = pipesToShell(cmds[next].words) || toShell[next]
		}
	}
	return toShell
}

// inShellProcSubst は、c がシェルの読むプロセス置換（`sh <(…)` の `…`）の中のコマンドか。
func inShellProcSubst(cmds []simpleCommand, c simpleCommand) bool {
	return c.inProcOf > 0 && pipesToShell(cmds[c.inProcOf-1].words)
}

// pipesToShell は、パイプの先のコマンドがシェル（`bash`・`sh -s`・`. /dev/stdin` など。`-c` の無いもの）か。
func pipesToShell(words []string) bool {
	words = stripLauncher(words)
	if len(words) == 0 || !readsScript(words) {
		return false
	}
	_, hasScript := nestedScript(words)
	return !hasScript
}

// reading は、コマンドの文字列の字句の読み方。柵は 2 つの読み方の両方で調べ、どちらかで当たれば止める
// （丁寧な読み方が外れても、柵が弱まらないように）。
//
// careful が偽（元の読み方）: 二重引用符は次の逃がしていない `"` で終わり、`$(…)` は `(` と `)` の数だけで終わる。
// careful が真（丁寧な読み方）: 二重引用符の終わりを、中の `$(…)`・バッククォートの中の引用符を数えて決め、`$(…)` の終わりを、
// 中の引用符・`$'…'`・ヒアドキュメントの本文・注釈・算術式・case の `)` を読んで決める。閉じる位置が見つからないときは、
// 元の読み方へ戻さずに止める（どちらの読み方も同じ所で読み違えて、柵をすり抜けるのを避ける）。
type reading struct {
	careful bool
	m       *meter
}

// meter は、1 回の判定（FenceBlocked）で読む量の上限。入れ子の呼び出しも同じ meter を使う。超えた（over）ら、判定は止める。
// 入り組んだ入力で時間がかかると、フックが時間切れになり、Codex はコマンドを止めずに通す。
type meter struct {
	budget int
	over   bool
}

// newMeter は、長さ n のコマンドの判定の上限。
func newMeter(n int) *meter { return &meter{budget: 200*n + 10000} }

// spend は読む量を n 使う。上限を超えたら偽（over を立てる）。
func (r *reading) spend(n int) bool {
	if r.m.budget -= n; r.m.budget < 0 {
		r.m.over = true
	}
	return !r.m.over
}

// unreadable は、丁寧な読み方で読みきれなかった（引用符の閉じる位置を見つけられない）ことを、判定の全体へ伝える。
func (r *reading) unreadable() { r.m.over = true }

// substitutions は、文字列の中のコマンド置換（`$(…)` と、バッククォートで囲んだ部分）の中身。
// バックスラッシュで逃がした `$`・バッククォート（`\`gh pr merge\“・`\$(…)`）は置換ではない（文字のまま）。
func (r *reading) substitutions(s string) []string {
	var out []string
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		switch {
		case rs[i] == '\\':
			i++ // 次の 1 文字は文字のまま
		case rs[i] == '`':
			j, _ := r.backtickEnd(rs, i+1)
			out = append(out, string(rs[i+1:min(j, len(rs))]))
			i = j
		case rs[i] == '$' && i+1 < len(rs) && rs[i+1] == '(':
			j, _ := r.substEnd(rs, i+2)
			out = append(out, string(rs[i+2:min(j, len(rs))]))
			i = j
		}
	}
	return out
}

// backtickEnd は、バッククォートの中身（i から）の終わり（閉じるバッククォートの位置）。無ければ（len, false）。バックスラッシュで逃がしたものは飛ばす。
func (r *reading) backtickEnd(rs []rune, i int) (int, bool) {
	from := i
	for ; i < len(rs); i++ {
		switch rs[i] {
		case '\\':
			i++
		case '`':
			r.spend(i - from + 1)
			return i, true
		}
	}
	r.spend(len(rs) - from)
	return len(rs), false
}

// quoteEnd は、単一引用符の中身（i から）の終わり（閉じる `'` の位置）。ansiC（`$'…'`）なら、バックスラッシュで逃がした文字を飛ばす。
func quoteEnd(rs []rune, i int, ansiC bool) (int, bool) {
	for ; i < len(rs); i++ {
		if ansiC && rs[i] == '\\' {
			i++
			continue
		}
		if rs[i] == '\'' {
			return i, true
		}
	}
	return len(rs), false
}

// wordAt は rs[i:] が、語 w の直後に語の切れ目（空白・`;`・`)`・`(`・`&`・`|`・終わり）が来る形か。
func wordAt(rs []rune, i int, w string) bool {
	n := len([]rune(w))
	if i+n > len(rs) || string(rs[i:i+n]) != w {
		return false
	}
	return i+n == len(rs) || strings.ContainsRune(" \t\n;&|()", rs[i+n])
}

// substEnd は、`$(` の中身（i から）の終わり（対応する `)` の位置）。無ければ（len, false）。
func (r *reading) substEnd(rs []rune, i int) (int, bool) {
	if !r.careful {
		for depth := 1; i < len(rs); i++ {
			switch rs[i] {
			case '\\':
				i++
			case '(':
				depth++
			case ')':
				if depth--; depth == 0 {
					return i, true
				}
			}
		}
		return len(rs), false
	}
	depth := 1
	var arith []int                                                                // 開いている算術式（`$((`・コマンドの頭の `((`）の、開く前の depth（中の `<<` はヒアドキュメントではない）
	if i < len(rs) && rs[i] == '(' && i >= 2 && rs[i-1] == '(' && rs[i-2] == '$' { // 入口が `$((` の算術式
		arith = append(arith, 0)
		depth = 2
		i++
	}
	var delims []heredocDelim // この行で始まり、次の行から本文を読むヒアドキュメント
	var cases []int           // 読んでいる case の、その時の depth（その深さの `)` はパターンの終わりで、置換の終わりではない）
	var parens []bool         // 開いている入れ子の `(` ごとに、置換（`$(`・`<(`・`>(`）か（`)` の直後の `#` が注釈かの判定に使う）
	atCmd := true             // いま、コマンドの頭（`case` が構文になる位置）か
	groupClosed := -1         // 最後にグループ（置換でない括弧・case のパターン）を閉じた `)` の位置
	for last := i; i < len(rs); i++ {
		if !r.spend(i - last + 1) {
			return len(rs), false
		}
		last = i
		c := rs[i]
		wasCmd := atCmd
		wordStart := i == 0 || strings.ContainsRune(" \t\n;&|(){", rs[i-1])
		switch {
		case c == ' ' || c == '\t':
		case strings.ContainsRune(";&|()\n", c):
			atCmd = true
		default:
			atCmd = false
			if wasCmd && wordStart {
				if (c == '{' || c == '!') && (i+1 >= len(rs) || rs[i+1] == ' ' || rs[i+1] == '\t') {
					atCmd = true
				}
				for _, kw := range cmdKeywords {
					if wordAt(rs, i, kw) {
						atCmd = true
						i += len(kw) - 1
						break
					}
				}
				if atCmd && c != '{' && c != '!' {
					continue
				}
			}
		}
		switch {
		case c == '\\':
			i++
		case c == '$' && i+1 < len(rs) && rs[i+1] == '\'':
			end, ok := quoteEnd(rs, i+2, true)
			if !ok {
				r.spend(len(rs) - i)
				return len(rs), false
			}
			i = end
		case c == '\'':
			end, ok := quoteEnd(rs, i+1, false)
			if !ok {
				r.spend(len(rs) - i)
				return len(rs), false
			}
			i = end
		case c == '"':
			end, ok := r.doubleQuotedEnd(rs, i+1)
			if !ok {
				return len(rs), false
			}
			i = end
		case c == '`':
			end, ok := r.backtickEnd(rs, i+1)
			if !ok {
				return len(rs), false
			}
			i = end
		case c == '#' && (i == 0 || strings.ContainsRune(" \t\n;&|(", rs[i-1]) || (rs[i-1] == ')' && groupClosed == i-1)):
			for i+1 < len(rs) && rs[i+1] != '\n' {
				i++
			}
		case c == '<' && len(arith) == 0 && i+1 < len(rs) && rs[i+1] == '<' && (i+2 >= len(rs) || rs[i+2] != '<') && (i == 0 || rs[i-1] != '<'):
			d, end := heredocDelimAt(rs, i+2)
			delims = append(delims, d)
			i = end
		case c == '\n':
			i = skipHeredocBodies(rs, i, delims)
			delims = nil
		case c == 'c' && wordStart && wordAt(rs, i, "case"):
			if !wasCmd { // コマンドの頭でない `case`（引数・`function f { case …`・`time -p case …` など）は、構文かが曖昧
				return len(rs), false
			}
			cases = append(cases, depth)
			i += 3
		case c == 'e' && wordStart && wordAt(rs, i, "esac") && len(cases) > 0:
			if !wasCmd {
				return len(rs), false
			}
			cases = cases[:len(cases)-1]
			i += 3
		case c == '(':
			if i+1 < len(rs) && rs[i+1] == '(' && ((i > 0 && rs[i-1] == '$') || wasCmd) { // 算術式の `((`
				arith = append(arith, depth)
				depth += 2
				i++
				continue
			}
			parens = append(parens, i > 0 && strings.ContainsRune("$<>", rs[i-1]))
			depth++
		case c == ')':
			if len(arith) > 0 && depth == arith[len(arith)-1]+2 && i+1 < len(rs) && rs[i+1] == ')' {
				depth -= 2
				arith = arith[:len(arith)-1]
				i++
				if depth == 0 {
					return i, true
				}
				continue
			}
			if len(cases) > 0 && cases[len(cases)-1] == depth {
				groupClosed = i
				continue
			}
			if n := len(parens); n > 0 {
				if !parens[n-1] {
					groupClosed = i
				}
				parens = parens[:n-1]
			}
			if depth--; depth == 0 {
				return i, true
			}
		}
	}
	return len(rs), false
}

// cmdKeywords は、直後がコマンドの頭になる語。
var cmdKeywords = []string{"then", "do", "else", "elif", "if", "while", "until", "time"}

// heredocDelim は、`$(…)` の中のヒアドキュメントの終わりの語と、行頭のタブを無視するか（`<<-`）。
type heredocDelim struct {
	word      string
	stripTabs bool
}

// heredocDelimAt は、`<<` の直後（i）から終わりの語を読み、語と最後の位置を返す。
func heredocDelimAt(rs []rune, i int) (heredocDelim, int) {
	var d heredocDelim
	if i < len(rs) && rs[i] == '-' {
		d.stripTabs = true
		i++
	}
	for i < len(rs) && (rs[i] == ' ' || rs[i] == '\t') {
		i++
	}
	var w strings.Builder
	for ; i < len(rs) && !strings.ContainsRune(" \t\n;&|()<>", rs[i]); i++ {
		switch rs[i] {
		case '\'', '"':
			q := rs[i]
			for i++; i < len(rs) && rs[i] != q; i++ {
				w.WriteRune(rs[i])
			}
		case '\\':
			if i+1 < len(rs) {
				i++
				w.WriteRune(rs[i])
			}
		default:
			w.WriteRune(rs[i])
		}
	}
	d.word = w.String()
	return d, i - 1
}

// skipHeredocBodies は、改行（i）の次の行から delims の本文を順に読み飛ばし、読み終えた位置を返す（次の繰り返しで読み始める位置の 1 つ前）。
// 終わりの語だけの行で終わる。終わりの語の直後に `)` が続く行（`EOF)`。置換を閉じる）でも終わり、その `)` の 1 つ前の位置を返す。
func skipHeredocBodies(rs []rune, i int, delims []heredocDelim) int {
	for _, d := range delims {
		for i+1 < len(rs) {
			start := i + 1
			j := start
			for j < len(rs) && rs[j] != '\n' {
				j++
			}
			line := string(rs[start:j])
			i = j
			if d.stripTabs {
				trimmed := strings.TrimLeft(line, "\t")
				start += len(line) - len(trimmed)
				line = trimmed
			}
			if line == d.word {
				break
			}
			if d.word != "" && strings.HasPrefix(line, d.word+")") {
				return start + len([]rune(d.word)) - 1 // `)` の 1 つ前
			}
		}
	}
	return i
}

// doubleQuotedEnd は、二重引用符の中身（i から）の終わり（閉じる `"` の位置）。丁寧な読み方だけが使う。
// 中の `$(…)`・バッククォートの中の引用符は数える（`"$(echo "a"; git push origin main)"`）。読めなければ（len, false）。
func (r *reading) doubleQuotedEnd(rs []rune, i int) (int, bool) {
	for last := i; i < len(rs); i++ {
		if !r.spend(i - last + 1) {
			return len(rs), false
		}
		last = i
		switch {
		case rs[i] == '\\':
			i++
		case rs[i] == '"':
			return i, true
		case rs[i] == '`':
			end, ok := r.backtickEnd(rs, i+1)
			if !ok {
				return len(rs), false
			}
			i = end
		case rs[i] == '$' && i+1 < len(rs) && rs[i+1] == '(':
			end, ok := r.substEnd(rs, i+2)
			if !ok {
				return len(rs), false
			}
			i = end
		}
	}
	return len(rs), false
}

// simpleDoubleQuotedEnd は、次の逃がしていない `"` の位置（無ければ len）。
func simpleDoubleQuotedEnd(rs []rune, i int) int {
	for ; i < len(rs); i++ {
		switch rs[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(rs)
}

// unescapeDouble は二重引用符の中身の、バックスラッシュで逃がした `"`・`\`・`$`・バッククォートの、バックスラッシュを外す。
func unescapeDouble(q []rune) string {
	var b strings.Builder
	for i := 0; i < len(q); i++ {
		if q[i] == '\\' && i+1 < len(q) && strings.ContainsRune("\"\\$`", q[i+1]) {
			i++
		}
		b.WriteRune(q[i])
	}
	return b.String()
}

// heredoc はヒアドキュメント（`<<<` の文字列を含む）の本文。quoted は終わりの語を引用符で囲んだか（囲むと本文の中の置換は起きない）。
type heredoc struct {
	body   string
	quoted bool
}

// simpleCommand は単純なコマンド 1 つ: 語の列と、そのコマンドが受けるヒアドキュメントの本文。pipe は `|` で次のコマンドへつなぐか。
// procSubst はプロセス置換（`<(…)`・`>(…)`）を受けて閉じたか（中身は後に続くコマンドとして読む）。
// groupPipeTo は、c を含むグループ（`( … )`・`{ …; }`）の出力を `|` で受けるコマンドの添字 + 1（無ければ 0）。
// inProcOf は、c を中に含むプロセス置換を受けたコマンドの添字 + 1（無ければ 0）。quotedSubs は二重引用符の中のコマンド置換の中身。
// inCmdSubst は、c が引用符の外のコマンド置換（`$(…)`）の中にあるか。
type simpleCommand struct {
	words       []string
	heredocs    []heredoc
	quotedSubs  []string
	shellSubs   []string // 二重引用符の中の、バックスラッシュで逃がした `$`・バッククォートを外した後の置換の中身（出力をシェルへ渡すときに調べる）
	pipe        bool
	procSubst   bool
	groupPipeTo int
	inProcOf    int
	inCmdSubst  bool
}

type pendingHeredoc struct {
	owner     int // 本文を受けるコマンドの添字（out の中）
	delim     string
	stripTabs bool // `<<-`
	quoted    bool
}

// splitCommands はシェルの 1 行を、`;`・`&&`・`||`・`|`・`&`・改行・`(`・`)`・バッククォートで区切った
// 単純なコマンドごとの語の列にする。引用符（`'…'`・`"…"`）とバックスラッシュは外して 1 語にする
// （`"ma"in` も `main` になる）。語の頭の `#` から行末は注釈として飛ばす。リダイレクト（`>`・`2>&1`・`main>/dev/null` の `>` から先）は
// 語から外し、ヒアドキュメント（`<<WORD`・`<<-'WORD'`）の本文は語にせず、そのコマンドの heredocs に入れる。シェルの完全な解釈ではない。
func splitCommands(rd *reading, s string) []simpleCommand {
	var out []simpleCommand
	var words []string
	var heredocs []heredoc
	var pending []pendingHeredoc // このコマンドの行で始まり、まだ本文を読んでいないヒアドキュメント
	var cur strings.Builder
	var quotedSubs, shellSubs []string
	inWord, skipNext, hereString, procSubst := false, false, false, false
	wordQuoted := false        // いま読んでいる語に、引用符かバックスラッシュがあったか（`<<<` の文字列の中の置換を調べるかに使う）
	var groups []int           // 開いているグループの、最初のコマンドの添字（out の中）
	var groupSubst []bool      // groups の各グループが `$(…)` か
	var groupWord []bool       // groups の各グループが、語の一部になる置換（`$(…)`・`<(…)`・`>(…)`）か
	var arithWord []bool       // 開いている算術式が `$((` か
	substClosedAt := -1        // 最後に、語の一部になる置換（`$(…)`・`$((…))`・`<(…)`・`>(…)`）を閉じた `)` の位置
	lastGroup := [2]int{-1, 0} // 閉じた直後の `( … )` の [最初, 終わり)。後ろの `|` をグループの中のコマンドへつなぐ
	arith := 0                 // 開いている算術式 `((`…`))` の数（中の `<<`・`>` はリダイレクトではない）
	endWord := func() {
		if inWord {
			if hereString {
				// 引用符を含む `<<<` の文字列で実行される置換は、二重引用符の中のもの（quotedSubs）だけ。単一引用符の中・逃がした `$` は文字のまま。
				heredocs = append(heredocs, heredoc{body: cur.String(), quoted: wordQuoted})
				hereString = false
			} else if skipNext {
				skipNext = false
			} else {
				words = append(words, cur.String())
			}
			cur.Reset()
			inWord = false
		}
		wordQuoted = false
	}
	var lineHeredocs []pendingHeredoc // pending のうち、コマンドを閉じたもの（owner が決まったもの）
	endCommand := func(pipe bool) {
		endWord()
		skipNext, hereString = false, false
		markGroup := func(start, end, to int) {
			for k := max(start, 0); k < end && k < len(out); k++ {
				if out[k].groupPipeTo == 0 {
					out[k].groupPipeTo = to + 1
				}
			}
		}
		if len(words) > 0 || len(pending) > 0 || len(heredocs) > 0 || len(quotedSubs) > 0 || len(shellSubs) > 0 {
			for _, h := range pending {
				h.owner = len(out)
				lineHeredocs = append(lineHeredocs, h)
			}
			pending = nil
			idx := len(out)
			if len(words) > 0 && words[0] == "{" {
				groups = append(groups, idx)
				groupSubst = append(groupSubst, false)
				groupWord = append(groupWord, false)
			}
			out = append(out, simpleCommand{words: words, heredocs: heredocs, quotedSubs: quotedSubs, shellSubs: shellSubs, pipe: pipe, procSubst: procSubst})
			if len(words) > 0 && words[0] == "}" && len(groups) > 0 {
				start := groups[len(groups)-1]
				groups, groupSubst = groups[:len(groups)-1], groupSubst[:len(groupSubst)-1]
				groupWord = groupWord[:len(groupWord)-1]
				if pipe {
					markGroup(start, idx, idx+1)
				}
			}
			lastGroup = [2]int{-1, 0}
		} else if pipe && lastGroup[0] >= 0 {
			markGroup(lastGroup[0], lastGroup[1], len(out))
			lastGroup = [2]int{-1, 0}
		}
		words, heredocs, quotedSubs, shellSubs, procSubst = nil, nil, nil, nil, false
	}
	rs := []rune(s)
	// readBodies は改行の直後（i は改行の位置）から、行のヒアドキュメントの本文を順に読み、最後に読んだ位置を返す。
	readBodies := func(i int) int {
		for _, h := range lineHeredocs {
			var body strings.Builder
			for i+1 < len(rs) {
				j := i + 1
				for j < len(rs) && rs[j] != '\n' {
					j++
				}
				line := string(rs[i+1 : j])
				i = j
				if h.stripTabs {
					line = strings.TrimLeft(line, "\t")
				}
				if line == h.delim {
					break
				}
				body.WriteString(line + "\n")
			}
			out[h.owner].heredocs = append(out[h.owner].heredocs, heredoc{body: body.String(), quoted: h.quoted})
		}
		lineHeredocs = nil
		return i
	}
	// readWord は i から、引用符を外した 1 語（ヒアドキュメントの終わりの語・リダイレクトの先）を読み、語と最後の位置を返す。
	readWord := func(i int) (string, bool, int) {
		for i < len(rs) && (rs[i] == ' ' || rs[i] == '\t') {
			i++
		}
		var w strings.Builder
		quoted := false
		for ; i < len(rs) && !strings.ContainsRune(" \t\n;&|()<>", rs[i]); i++ {
			switch rs[i] {
			case '\'', '"':
				quoted = true
				q := rs[i]
				for i++; i < len(rs) && rs[i] != q; i++ {
					w.WriteRune(rs[i])
				}
			case '\\':
				quoted = true
				if i+1 < len(rs) {
					i++
					w.WriteRune(rs[i])
				}
			default:
				w.WriteRune(rs[i])
			}
		}
		return w.String(), quoted, i - 1
	}
	isDigits := func(x string) bool {
		return x != "" && strings.Trim(x, "0123456789") == ""
	}
	// redirect は i（`<`・`>`・`&>` の先頭）からリダイレクトを読み飛ばす。fd の番号（`2>` の `2`）は語にしない。
	redirect := func(i int) int {
		if inWord && isDigits(cur.String()) {
			cur.Reset()
			inWord = false
		}
		endWord()
		if rs[i] == '<' && i+1 < len(rs) && rs[i+1] == '<' && (i+2 >= len(rs) || rs[i+2] != '<') {
			i += 2
			strip := false
			if i < len(rs) && rs[i] == '-' {
				strip = true
				i++
			}
			delim, quoted, end := readWord(i)
			pending = append(pending, pendingHeredoc{delim: delim, stripTabs: strip, quoted: quoted})
			return end
		}
		if rs[i] == '<' && i+2 < len(rs) && rs[i+1] == '<' && rs[i+2] == '<' { // `<<<` の文字列は本文として扱う
			hereString = true
			return i + 2
		}
		for i+1 < len(rs) && strings.ContainsRune("<>&|", rs[i+1]) {
			i++
		}
		if i+1 < len(rs) && rs[i+1] == '(' { // プロセス置換 `<(…)` の中身はコマンドとして読む
			procSubst = true
			return i
		}
		skipNext = true
		return i
	}
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch r {
		case '\'':
			inWord, wordQuoted = true, true
			for i++; i < len(rs) && rs[i] != '\''; i++ {
				cur.WriteRune(rs[i])
			}
		case '$':
			inWord = true
			if i+1 < len(rs) && rs[i+1] == '\'' { // `$'…'`: 中の `\'` は引用符の終わりではない
				wordQuoted = true
				for i += 2; i < len(rs) && rs[i] != '\''; i++ {
					if rs[i] == '\\' && i+1 < len(rs) {
						i++
					}
					cur.WriteRune(rs[i])
				}
				continue
			}
			cur.WriteRune(r)
		case '"':
			inWord, wordQuoted = true, true
			// 二重引用符の終わりは、中の `$(…)`・バッククォートの中の引用符を数えて決める。q はバックスラッシュを残した中身
			// （逃がした `$`・バッククォートを置換の目印にしないため、置換の検査はバックスラッシュを読む）。
			end := simpleDoubleQuotedEnd(rs, i+1)
			if rd.careful {
				var ok bool
				if end, ok = rd.doubleQuotedEnd(rs, i+1); !ok {
					rd.unreadable() // 閉じる位置を見つけられない（元の読み方へ戻すと、どちらも同じ所で読み違える）。判定の全体で止める。
					end = simpleDoubleQuotedEnd(rs, i+1)
				}
			}
			q := rs[i+1 : end]
			unescaped := unescapeDouble(q)
			cur.WriteString(unescaped)
			quotedSubs = append(quotedSubs, rd.substitutions(string(q))...)
			if unescaped != string(q) {
				shellSubs = append(shellSubs, rd.substitutions(unescaped)...)
			}
			i = end
		case '\\':
			if i+1 < len(rs) {
				i++
				if rs[i] != '\n' {
					inWord, wordQuoted = true, true
					cur.WriteRune(rs[i])
				}
			}
		case '#':
			// 語の途中の `#`、と、`$(…)`・`$((…))`・`<(…)` を閉じた `)` の直後の `#`（語が続く）は文字。
			if inWord || (i > 0 && substClosedAt == i-1) {
				inWord = true
				cur.WriteRune(r)
				continue
			}
			for i+1 < len(rs) && rs[i+1] != '\n' {
				i++
			}
		case ' ', '\t':
			endWord()
		case '<', '>':
			if arith > 0 {
				inWord = true
				cur.WriteRune(r)
				continue
			}
			i = redirect(i)
		case '&':
			if i+1 < len(rs) && rs[i+1] == '>' {
				i = redirect(i)
				continue
			}
			endCommand(false)
		case '\n':
			endCommand(false)
			i = readBodies(i)
		case '|':
			if i+1 < len(rs) && rs[i+1] == '|' {
				i++
				endCommand(false)
				continue
			}
			if i+1 < len(rs) && rs[i+1] == '&' {
				i++
			}
			endCommand(true)
		case '(':
			if i+1 < len(rs) && rs[i+1] == '(' {
				arith++
				arithWord = append(arithWord, i > 0 && rs[i-1] == '$')
				i++
				endCommand(false)
				continue
			}
			endCommand(false)
			groups = append(groups, len(out))
			groupSubst = append(groupSubst, i > 0 && rs[i-1] == '$')
			groupWord = append(groupWord, i > 0 && strings.ContainsRune("$<>", rs[i-1]))
		case ')':
			if arith > 0 && i+1 < len(rs) && rs[i+1] == ')' {
				arith--
				i++
				if n := len(arithWord); n > 0 {
					if arithWord[n-1] {
						substClosedAt = i
					}
					arithWord = arithWord[:n-1]
				}
				endCommand(false)
				continue
			}
			endCommand(false)
			if len(groups) > 0 {
				start := groups[len(groups)-1]
				groups = groups[:len(groups)-1]
				if word := groupWord[len(groupWord)-1]; word {
					substClosedAt = i
				}
				groupWord = groupWord[:len(groupWord)-1]
				if subst := groupSubst[len(groupSubst)-1]; subst {
					for k := start; k < len(out); k++ {
						out[k].inCmdSubst = true
					}
				}
				groupSubst = groupSubst[:len(groupSubst)-1]
				// プロセス置換（`sh <(…)`）なら、中のコマンドに受けたコマンドを覚える。
				if start > 0 && out[start-1].procSubst {
					for k := start; k < len(out); k++ {
						if out[k].inProcOf == 0 {
							out[k].inProcOf = start
						}
					}
				}
				lastGroup = [2]int{start, len(out)}
			}
		case ';', '`':
			endCommand(false)
		default:
			inWord = true
			cur.WriteRune(r)
		}
	}
	endCommand(false)
	return out
}

// launcherValued は、あとに続くコマンドをそのまま実行する語（先頭から外す）と、そのオプションのうち値を別の語で取るもの。
var launcherValued = map[string]map[string]bool{
	"{": nil, "}": nil, "!": nil, "if": nil, "then": nil, "else": nil, "elif": nil, "do": nil, "while": nil, "until": nil,
	"command": nil, "builtin": nil, "nohup": nil,
	"time":    {"-f": true, "-o": true, "--format": true, "--output": true},
	"exec":    {"-a": true},
	"env":     {"-u": true, "-C": true, "-S": true, "--unset": true, "--chdir": true, "--split-string": true},
	"sudo":    {"-u": true, "-g": true, "-C": true, "-D": true, "-h": true, "-p": true, "-r": true, "-t": true, "-U": true, "--user": true, "--group": true, "--close-from": true, "--chdir": true, "--host": true, "--prompt": true, "--role": true, "--type": true, "--other-user": true},
	"nice":    {"-n": true, "--adjustment": true},
	"timeout": {"-s": true, "-k": true, "--signal": true, "--kill-after": true},
	"xargs":   {"-I": true, "-L": true, "-n": true, "-P": true, "-s": true, "-d": true, "-E": true, "-a": true, "--max-args": true, "--max-procs": true, "--max-chars": true, "--max-lines": true, "--delimiter": true, "--arg-file": true, "--eof": true, "--replace": true},
}

// stripLauncher はコマンドの先頭の、環境変数の代入（`NAME=値`）・前置き（launcherValued）・前置きのオプションと、
// `timeout` の時間を外す。
func stripLauncher(words []string) []string {
	launcher, optsDone, positional := "", false, 0
	for len(words) > 0 {
		w := words[0]
		switch {
		case launcher != "" && !optsDone && w == "--":
			optsDone = true
			words = words[1:]
		case launcher != "" && !optsDone && strings.HasPrefix(w, "-") && len(w) > 1:
			if launcherValued[launcher][w] && len(words) > 1 {
				words = words[1:]
			}
			words = words[1:]
		case positional > 0:
			positional--
			words = words[1:]
		case isAssignment(w):
			words = words[1:]
		default:
			name := path.Base(w)
			if _, ok := launcherValued[name]; !ok {
				return words
			}
			launcher, optsDone, positional = name, false, 0
			if name == "timeout" {
				positional = 1
			}
			words = words[1:]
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

// nestedScript は `sh -c '…'`・`bash -lc '…'`・`bash --login -o pipefail -c '…'`・`eval …` のスクリプトの文字列。
func nestedScript(words []string) (string, bool) {
	name := path.Base(words[0])
	if name == "eval" {
		return strings.Join(words[1:], " "), len(words) > 1
	}
	if !shells[name] {
		return "", false
	}
	for i := 1; i < len(words); i++ {
		w := words[i]
		switch {
		case w == "-o" || w == "+o" || w == "-O" || w == "+O" || w == "--rcfile" || w == "--init-file":
			i++
		case w == "--":
			return "", false
		case strings.HasPrefix(w, "--"):
		case strings.HasPrefix(w, "-") && len(w) > 1:
			if strings.Contains(w, "c") && i+1 < len(words) {
				return words[i+1], true
			}
		case strings.HasPrefix(w, "+") && len(w) > 1:
		default:
			return "", false
		}
	}
	return "", false
}

// foldGlobalOptions は git・gh の、サブコマンドの前にある全体のオプションを外す。
// `git -C dir -c k=v push …` → `git push …`、`gh -R o/r pr merge`・`gh pr -R o/r merge` → `gh pr merge`。実行ファイルのパスは名前だけにする。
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
	skipOptions := func(rest []string) []string {
		i := 0
		for i < len(rest) && strings.HasPrefix(rest[i], "-") {
			if valued[rest[i]] {
				i++
			}
			i++
		}
		return rest[min(i, len(rest)):]
	}
	rest := skipOptions(words[1:])
	if name == "gh" && len(rest) > 0 && rest[0] == "pr" {
		rest = append([]string{"pr"}, skipOptions(rest[1:])...)
	}
	return append([]string{name}, rest...)
}
