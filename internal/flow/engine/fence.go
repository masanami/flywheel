package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"sync/atomic"

	"mvdan.cc/sh/v3/syntax"
)

// Codex のステップの子に掛ける、gh pr merge と既定ブランチへの git push の柵。
//
// Claude の子には `--disallowedTools` の規則（deny.go）で渡すが、Codex には起動ごとに規則を渡す口が無い。代わりに、道具を使う前の
// フック（codex.HookFence）を載せ、フックが `flywheel flow __codex-fence`（FenceHook）を呼ぶ。フックはコマンドの文字列を受け、
// deny.go と同じ規則（disallowedTools の値）に当てて、当たれば終了コード 2 で止める。
// 規則は Claude の子と同じ 1 つの定義（denyPRMerge・PushDenyRules）から作り、Codex 側だけ別の規則を持たない。
//
// コマンドの形で当てる柵で、壁ではない。Claude の子との違いは、規則に当てる前にコマンドをシェルの構文解析器で木として読み、引用符・
// `git -C … push`・`git -c … push`・`gh -R … pr merge`・`command git`・`env git`・`bash -c '…'` などを畳むこと（FenceBlocked）。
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
	return FenceHookCommandDenyPush(exe, allowMerge, false, defaultBranch)
}

// FenceHookCommandDenyPush は FenceHookCommand に加え、denyPush が真ならどのブランチへの git push も止める（`--deny-push`）。
func FenceHookCommandDenyPush(exe string, allowMerge, denyPush bool, defaultBranch string) string {
	parts := []string{shellQuote(exe), FenceHookGroup, FenceHookCmd}
	if allowMerge {
		parts = append(parts, "--allow-merge")
	}
	if denyPush {
		parts = append(parts, "--deny-push")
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
func fenceRules(allowMerge, denyPush bool, defaultBranch string) []string {
	var rules []string
	if !allowMerge {
		rules = append(rules, denyPRMerge)
	}
	if denyPush {
		rules = append(rules, denyAnyPush...)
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
	return FenceHookDenyPush(input, allowMerge, false, defaultBranch)
}

// FenceHookDenyPush は FenceHook に加え、denyPush が真ならどのブランチへの git push も止める。
func FenceHookDenyPush(input []byte, allowMerge, denyPush bool, defaultBranch string) (blocked bool, reason string) {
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
	rules := fenceRules(allowMerge, denyPush, defaultBranch)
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
//
// コマンドはシェルの構文解析器（mvdan.cc/sh/v3/syntax）で木として読み、各コマンドの呼び出しを、置換・サブシェル・関数の本体・
// `eval`・`sh -c` の文字列・シェルが読む標準入力（ヒアドキュメント・`<<<`・パイプ・プロセス置換）の中まで調べる。
// 読み方は次の 4 つで、どれかで当たれば止める。
//   - bash（5.2）の読み方。読めなければ止める（`zsh` だけの書き方〔`=(…)` など〕も、ここで止まる）。
//   - 古い bash（macOS の /bin/bash の 3.2）の読み方。`$(…)` の終わりを、括弧の数と引用符・注釈だけで決める（case の `)`・`${…}` の中の `)`・
//     ヒアドキュメントの本文の `)` で閉じる）。終わりが bash（5.2）と違う置換があれば、古い読み方で読み直したコマンドも調べる。
//   - zsh・POSIX（dash）の読み方。読めなければ、読めない行より前だけを調べる（bash だけの書き方〔`[[`・配列など〕で止めないため）。
//     ただし、引用符・ヒアドキュメントが終わりまで閉じない（bash の `$'…'` を dash が読まないなど、読み方が分かれる）なら止める。
//
// 中括弧の展開（`{main,}`）は展開した形のそれぞれを規則に当て、xargs が引数を足す `git push`・`gh pr` は止める。
//
// zsh が glob の修飾子（`*(e:…:)`）としてコマンドを実行しうる、括弧つきの glob（bash の extglob の形）も止める。
func FenceBlocked(command string, rules []string) (string, bool) {
	fc := &fenceCheck{rules: rules, m: newMeter(len(command)), seen: map[string]int{}}
	return fc.script(command, 0, true)
}

// fenceMaxDepth は、文字列をスクリプトとして読み直す（`eval`・`sh -c`・シェルが読む本文）入れ子の深さの上限。
// 置換・サブシェルの入れ子は読み直さないので、この深さに数えない。
const fenceMaxDepth = 6

// 規則の代わりに表示する、止めた理由。
const (
	// ruleTooComplex は、読む量の上限を超えた・読み直しの入れ子が深すぎるコマンド。
	ruleTooComplex = "読みきれないほど入り組んだコマンド"
	// ruleUnparsable は、bash の構文として読めないコマンド。
	ruleUnparsable = "シェルの構文として読めないコマンド"
	// ruleDivergent は、bash では読みきれるのに、zsh・POSIX（dash）では引用符・ヒアドキュメントが閉じないコマンド（読み方が分かれる）。
	ruleDivergent = "シェルによって読み方が分かれるコマンド"
	// ruleXargsPush は、xargs が標準入力の語を足して実行する git push・gh pr。
	ruleXargsPush = "xargs が引数を足して実行する git push・gh pr"
	// ruleGlobQualifier は、zsh が glob の修飾子としてコマンドを実行しうる、括弧つきの glob。
	ruleGlobQualifier = "括弧つきの glob（zsh がコマンドとして実行しうる）"
)

// shells は、`-c` の文字列やヒアドキュメントの本文をスクリプトとして実行するシェル。
var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true}

// readsScript は、標準入力（ヒアドキュメントの本文・パイプ・プロセス置換）をスクリプトとして実行しうるコマンドか。
// シェル（shells）と、`. /dev/stdin`・`source /dev/stdin` の `.`・`source`。
func readsScript(words []string) bool {
	if words[0] == "." || words[0] == "source" {
		return len(words) == 1 || stdinPaths[words[1]]
	}
	return shells[path.Base(words[0])]
}

// stdinPaths は、標準入力を指すパス。
var stdinPaths = map[string]bool{"/dev/stdin": true, "/dev/fd/0": true, "/proc/self/fd/0": true}

// pipesToShell は、標準入力をスクリプトとして読みうるコマンド（`bash`・`sh -s`・`. /dev/stdin` など）か。`sh -c '…'` も含める
// （`-c` の文字列が標準入力を読んで実行しうる〔`bash -c bash`・`sh -c '. /dev/stdin'`〕）。
func pipesToShell(words []string) bool {
	words = commandWords(stripLauncher(words))
	return len(words) > 0 && readsScript(words)
}

// commandWords は、コマンドの名前の頭の `=`（zsh の `=git` はパスに展開される）を外した語の列（words は変えない）。
func commandWords(words []string) []string {
	if len(words) == 0 || len(words[0]) < 2 || words[0][0] != '=' {
		return words
	}
	out := append([]string{words[0][1:]}, words[1:]...)
	return out
}

// meter は、1 回の判定（FenceBlocked）で読む量の上限。入れ子の読み直しも同じ meter を使う。超えた（over）ら、判定は止める。
// 入り組んだ入力で時間がかかると、フックが時間切れになり、Codex はコマンドを止めずに通す。
type meter struct {
	budget int
	over   bool
}

// newMeter は、長さ n のコマンドの判定の上限。
func newMeter(n int) *meter { return &meter{budget: 20*n + 10000} }

// spend は読む量を n 使う。上限を超えたら偽（over を立てる）。
func (m *meter) spend(n int) bool {
	if m.budget -= n; m.budget < 0 {
		m.over = true
	}
	return !m.over
}

// fenceCheck は 1 回の判定の状態。
type fenceCheck struct {
	rules []string
	m     *meter
	seen  map[string]int // 読み直したスクリプトと、その深さ（同じ文字列を、同じか浅い深さで読み直さない）
}

// fenceParsedBytes は、柵の判定が構文解析器に渡した文字列の長さの累計（試験が、判定の手数が入力の長さに比例するかを見る口）。
// 判定の時間の大半は構文解析と、その木を歩くこと（木の大きさは読んだ文字列の長さに比例する）なので、壁時計の代わりに数える。
var fenceParsedBytes atomic.Int64

func parseShell(src string, lang syntax.LangVariant) (*syntax.File, error) {
	fenceParsedBytes.Add(int64(len(src)))
	return syntax.NewParser(syntax.Variant(lang)).Parse(strings.NewReader(src), "")
}

// script は、src をスクリプトとして調べる。others が偽なら、bash の 2 つの読み方（5.2 と 3.2）だけで調べる
// （古い bash の読み方で読み直したコマンドは、zsh・POSIX では読まない）。
func (fc *fenceCheck) script(src string, depth int, others bool) (string, bool) {
	if depth > fenceMaxDepth || !fc.m.spend(len(src)) {
		return ruleTooComplex, true
	}
	f, err := parseShell(src, syntax.LangBash)
	if err != nil {
		if others {
			return ruleUnparsable, true
		}
		// 古い bash の読み方で読み直したコマンドは、読めない行より前だけを調べる（古い bash も、読めない行の前までを実行する）。
		var ok bool
		if src, f, ok = fc.prefixOf(src, syntax.LangBash, err); !ok {
			return "", false
		}
	}
	if rule, hit := fc.file(f, src, depth, true); hit {
		return rule, true
	}
	if alt, body, ok := legacyReading(fc.m, f, src); ok {
		if rule, hit := fc.prefix(body, syntax.LangBash, depth, false); hit {
			return rule, true
		}
		if rule, hit := fc.script(alt, depth, false); hit {
			return rule, true
		}
	}
	if others {
		for _, lang := range []syntax.LangVariant{syntax.LangZsh, syntax.LangPOSIX} {
			if rule, hit := fc.prefix(src, lang, depth, true); hit {
				return rule, true
			}
		}
	}
	if fc.m.over {
		return ruleTooComplex, true
	}
	return "", false
}

// prefix は src を lang で読んで調べる。読めなければ、読めない行より前だけを調べる（シェルは読めない行の前までを実行する）。
// その前の部分も読めなければ調べない。strictIncomplete が真なら、bash では読みきれた入力が、終わりまで来ても閉じない
// （引用符・ヒアドキュメントが閉じない）ときは止める（読み方がシェルで分かれている）。
func (fc *fenceCheck) prefix(src string, lang syntax.LangVariant, depth int, strictIncomplete bool) (string, bool) {
	if !fc.m.spend(len(src)) {
		return ruleTooComplex, true
	}
	f, err := parseShell(src, lang)
	if err != nil {
		var pe syntax.ParseError
		if strictIncomplete && errors.As(err, &pe) && pe.Incomplete {
			return ruleDivergent, true
		}
		var ok bool
		if src, f, ok = fc.prefixOf(src, lang, err); !ok {
			return "", false
		}
	}
	return fc.file(f, src, depth, lang == syntax.LangBash)
}

// prefixOf は、読めなかった src（err）の、読めない行より前の部分と、その木。読めない行が 1 行目か、前の部分も読めなければ偽。
func (fc *fenceCheck) prefixOf(src string, lang syntax.LangVariant, err error) (string, *syntax.File, bool) {
	var pe syntax.ParseError
	if !errors.As(err, &pe) || pe.Pos.Line() <= 1 {
		return "", nil, false
	}
	lines := strings.SplitAfter(src, "\n")
	src = strings.Join(lines[:min(int(pe.Pos.Line())-1, len(lines))], "")
	if !fc.m.spend(len(src)) {
		return "", nil, false
	}
	f, err := parseShell(src, lang)
	if err != nil {
		return "", nil, false
	}
	return src, f, true
}

// fileCheck は、読んだ 1 つの木を調べる状態。
type fileCheck struct {
	*fenceCheck
	src      string
	depth    int
	emits    map[syntax.Node]string
	pipeSeen map[*syntax.BinaryCmd]bool
	rule     string
	found    bool
}

func (c *fileCheck) block(rule string) {
	if !c.found {
		c.rule, c.found = rule, true
	}
}

// file は、読んだ木 f の各コマンドを調べる。bash が真なら、括弧つきの glob も止める（zsh の木では extglob の形にならない）。
func (fc *fenceCheck) file(f *syntax.File, src string, depth int, bash bool) (string, bool) {
	c := &fileCheck{fenceCheck: fc, src: src, depth: depth, emits: map[syntax.Node]string{}, pipeSeen: map[*syntax.BinaryCmd]bool{}}
	syntax.Walk(f, func(n syntax.Node) bool {
		if c.found || fc.m.over {
			return false
		}
		switch x := n.(type) {
		case *syntax.ExtGlob:
			if bash {
				c.block(ruleGlobQualifier)
			}
		case *syntax.Stmt:
			c.stmt(x)
		case *syntax.BinaryCmd:
			if x.Op == syntax.Pipe || x.Op == syntax.PipeAll {
				c.pipeline(x)
			}
		}
		return !c.found
	})
	if !c.found && fc.m.over {
		return ruleTooComplex, true
	}
	return c.rule, c.found
}

// sub は、text をスクリプトとして読み直して調べる。
func (c *fileCheck) sub(text string) {
	if c.found {
		return
	}
	if d, ok := c.seen[text]; ok && d <= c.depth+1 {
		return
	}
	c.seen[text] = c.depth + 1
	if rule, hit := c.script(text, c.depth+1, true); hit {
		c.block(rule)
	}
}

// scriptWord は、シェルがスクリプトとして読む語（`sh -c` の文字列・シェルが読む本文など）を調べる。
// 置換をそのまま残した文字列と、置換を中身の出力の見込み（emit）に置き換えた文字列の両方を読む。
func (c *fileCheck) scriptWord(parts []syntax.WordPart, ctx textContext) {
	static := c.partsText(parts, ctx, false)
	c.sub(static)
	if spliced := c.partsText(parts, ctx, true); spliced != static {
		c.sub(spliced)
	}
}

// stmt は、文 1 つ（コマンドと、その入出力の付け替え）を調べる。中の置換・入れ子の文は Walk が別に渡す。
func (c *fileCheck) stmt(s *syntax.Stmt) {
	readsStdin := false
	if call, ok := s.Cmd.(*syntax.CallExpr); ok {
		if len(call.Args) == 0 {
			return
		}
		static := c.words(call.Args, false)
		c.call(call.Args, static, c.words(call.Args, true))
		readsStdin = pipesToShell(static)
	} else if s.Cmd != nil && hasStdinBody(s) {
		readsStdin = c.containsShellReader(s.Cmd)
	}
	// 出力をシェルが読むプロセス置換へ渡す形（`echo '…' > >(bash)`）では、出力の見込みがスクリプト。
	for _, r := range s.Redirs {
		if r.Op == syntax.RdrIn || r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc || r.Op == syntax.WordHdoc {
			continue
		}
		for _, ps := range procSubsts(r.Word) {
			if c.containsShellReader(ps) {
				c.sub(c.emit(s))
			}
		}
	}
	if !readsStdin || c.found {
		return
	}
	// シェルが標準入力から読む本文（ヒアドキュメント・`<<<`・`< <(…)`）はスクリプト。
	for _, r := range s.Redirs {
		switch r.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			if r.Hdoc != nil {
				c.scriptWord(r.Hdoc.Parts, hdocContext(r))
			}
		case syntax.WordHdoc:
			c.scriptWord(r.Word.Parts, ctxPlain)
		case syntax.RdrIn:
			for _, ps := range procSubsts(r.Word) {
				c.sub(c.emit(ps))
			}
		}
	}
}

func (c *fileCheck) words(args []*syntax.Word, splice bool) []string {
	out := make([]string, len(args))
	for i, w := range args {
		out[i] = c.partsText(w.Parts, ctxPlain, splice)
	}
	return out
}

// call は、コマンドの呼び出し 1 つを規則に当て、入れ子のスクリプトを調べる。static は置換をそのまま残した語、spliced は置換を
// 中身の出力の見込みに置き換えた語（`git push origin $(echo main)`）。
func (c *fileCheck) call(args []*syntax.Word, static, spliced []string) {
	for _, words := range [][]string{static, spliced} {
		if c.matchRules(words) {
			return
		}
	}
	// 中括弧の展開（`git push origin {main,}`）は、展開した形のそれぞれを規則に当てる。
	combos, ok := c.braceCombos(args)
	if !ok {
		c.block(ruleTooComplex)
		return
	}
	for _, words := range combos {
		if c.matchRules(words) {
			return
		}
	}
	stripped := commandWords(stripLauncher(static))
	if len(stripped) == 0 {
		return
	}
	off := len(static) - len(stripped)
	// xargs は標準入力の語を引数に足すので、git push・gh pr の引数は分からない。
	if hasLauncher(static[:off], "xargs") {
		line := strings.Join(foldGlobalOptions(stripped), " ")
		if line == "git push" || strings.HasPrefix(line, "git push ") || (c.denyMerge() && (line == "gh pr" || strings.HasPrefix(line, "gh pr "))) {
			c.block(ruleXargsPush)
			return
		}
	}
	// コマンドの名前が置換なら、置換の出力がコマンドになる（`$(cat <<'EOF' … EOF)`）。
	if hasCmdSubst(args[off]) {
		c.sub(strings.Join(spliced[off:], " "))
	}
	// eval・sh -c の文字列はスクリプト。
	if i, ok := nestedScriptIndex(stripped); ok {
		if path.Base(stripped[0]) == "eval" {
			c.sub(strings.Join(static[off+i:], " "))
			if s := strings.Join(spliced[off+i:], " "); s != strings.Join(static[off+i:], " ") {
				c.sub(s)
			}
		} else {
			c.scriptWord(args[off+i].Parts, ctxPlain)
		}
		return
	}
	switch path.Base(stripped[0]) {
	case "trap": // trap の最初の引数は、後で実行するスクリプト
		for j := off + 1; j < len(static); j++ {
			if static[j] == "--" {
				continue
			}
			if !strings.HasPrefix(static[j], "-") {
				c.scriptWord(args[j].Parts, ctxPlain)
			}
			break
		}
	case "flock", "script": // `flock <ファイル> <コマンド>`・`script -q <ファイル> <コマンド>`（macOS）と、`-c <文字列>`
		valued := map[string]bool{"-w": true, "-E": true, "--timeout": true, "--conflict-exit-code": true, "-F": true, "-t": true, "-T": true}
		positional := 1
		for j := off + 1; j < len(static); j++ {
			w := static[j]
			switch {
			case w == "-c" || w == "--command":
				if j+1 < len(static) {
					c.scriptWord(args[j+1].Parts, ctxPlain)
				}
				return
			case w == "--":
			case strings.HasPrefix(w, "-") && len(w) > 1:
				if valued[w] {
					j++
				}
			case positional > 0:
				positional--
			default:
				c.call(args[j:], static[j:], spliced[j:])
				return
			}
		}
	case "find": // find の -exec・-execdir・-ok・-okdir の後ろ（`;`・`+` まで）は、コマンドの呼び出し
		for j := off + 1; j < len(static); j++ {
			switch static[j] {
			case "-exec", "-execdir", "-ok", "-okdir":
				k := j + 1
				for k < len(static) && static[k] != ";" && static[k] != "+" {
					k++
				}
				if k > j+1 {
					c.call(args[j+1:k], static[j+1:k], spliced[j+1:k])
				}
				j = k
			}
		}
	}
	if c.found {
		return
	}
	// シェル・`.`・`source` が読むプロセス置換（`sh <(…)`・`source <(…)`）の出力はスクリプト。
	if readsScript([]string{stripped[0]}) {
		for _, w := range args[off+1:] {
			for _, ps := range procSubsts(w) {
				c.sub(c.emit(ps))
			}
		}
	}
}

// matchRules は、語の列（前置きを外し、全体のオプションを畳んだ形）が規則に当たれば止める。
func (c *fileCheck) matchRules(words []string) bool {
	stripped := commandWords(stripLauncher(words))
	if len(stripped) == 0 {
		return false
	}
	line := strings.Join(foldGlobalOptions(stripped), " ")
	for _, rule := range c.rules {
		if ruleMatches(rule, line) {
			c.block(rule)
			return true
		}
	}
	return false
}

// denyMerge は、gh pr merge を止める規則があるか。
func (c *fileCheck) denyMerge() bool {
	for _, r := range c.rules {
		if r == denyPRMerge {
			return true
		}
	}
	return false
}

// hasLauncher は、外した前置きの語の中に name があるか。
func hasLauncher(prefix []string, name string) bool {
	for _, w := range prefix {
		if path.Base(w) == name {
			return true
		}
	}
	return false
}

// braceLimit は、中括弧の展開で作る語の列の数の上限。超えたら読みきれないものとして止める。
const braceLimit = 256

// braceCombos は、中括弧の展開（`{a,b}`）を含む語があれば、展開した語の列をすべて返す（無ければ空）。多すぎれば偽。
func (c *fileCheck) braceCombos(args []*syntax.Word) ([][]string, bool) {
	alts := make([][]string, len(args))
	expanded := false
	for i, w := range args {
		cp := &syntax.Word{Parts: append([]syntax.WordPart(nil), w.Parts...)}
		if syntax.SplitBraces(cp) {
			a, ok := c.braceAlts(cp.Parts)
			if !ok {
				return nil, false
			}
			alts[i], expanded = a, expanded || len(a) > 1
		} else {
			alts[i] = []string{c.partsText(w.Parts, ctxPlain, false)}
		}
	}
	if !expanded {
		return nil, true
	}
	combos := [][]string{nil}
	for _, a := range alts {
		if len(combos)*len(a) > braceLimit {
			return nil, false
		}
		var next [][]string
		for _, prev := range combos {
			for _, v := range a {
				next = append(next, append(append([]string(nil), prev...), v))
			}
		}
		combos = next
	}
	return combos, true
}

// braceAlts は、中括弧の展開を分けた語の部分（SplitBraces の後）を展開した文字列の候補。並び（`{1..3}`）は展開せずそのまま。
func (c *fileCheck) braceAlts(parts []syntax.WordPart) ([]string, bool) {
	out := []string{""}
	for _, p := range parts {
		var a []string
		if be, ok := p.(*syntax.BraceExp); ok && !be.Sequence {
			for _, e := range be.Elems {
				sub, ok := c.braceAlts(e.Parts)
				if !ok {
					return nil, false
				}
				a = append(a, sub...)
			}
		} else if ok && be.Sequence {
			var b strings.Builder
			b.WriteByte('{')
			for i, e := range be.Elems {
				if i > 0 {
					b.WriteString("..")
				}
				b.WriteString(c.partsText(e.Parts, ctxPlain, false))
			}
			b.WriteByte('}')
			a = []string{b.String()}
		} else {
			a = []string{c.partsText([]syntax.WordPart{p}, ctxPlain, false)}
		}
		if len(out)*len(a) > braceLimit {
			return nil, false
		}
		var next []string
		for _, prev := range out {
			for _, v := range a {
				next = append(next, prev+v)
			}
		}
		out = next
	}
	return out, true
}

// pipeline は、パイプでつないだコマンドの列で、後ろ（最後までたどる）にシェルとして読むものがあれば、前の段の出力の見込みを
// スクリプトとして調べる。左結合の木を 1 回だけ平らにする（内側の `|` を後で別に数えると 2 乗で伸びる）。
func (c *fileCheck) pipeline(b *syntax.BinaryCmd) {
	if c.pipeSeen[b] {
		return
	}
	var rev []*syntax.Stmt
	for cur := b; ; {
		rev = append(rev, cur.Y)
		x, ok := cur.X.Cmd.(*syntax.BinaryCmd)
		if !ok || (x.Op != syntax.Pipe && x.Op != syntax.PipeAll) || cur.X.Negated || len(cur.X.Redirs) > 0 {
			rev = append(rev, cur.X)
			break
		}
		c.pipeSeen[x] = true
		cur = x
	}
	toShell := false
	for _, st := range rev { // 後ろの段から
		if toShell {
			c.sub(c.emit(st))
			if c.found {
				return
			}
		}
		toShell = toShell || c.containsShellReader(st)
	}
}

// hasStdinBody は、文が標準入力に本文（ヒアドキュメント・`<<<`・`< <(…)`）を受けるか。
func hasStdinBody(s *syntax.Stmt) bool {
	for _, r := range s.Redirs {
		switch r.Op {
		case syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
			return true
		case syntax.RdrIn:
			if len(procSubsts(r.Word)) > 0 {
				return true
			}
		}
	}
	return false
}

// containsShellReader は、n の中に、標準入力をスクリプトとして読むコマンドがあるか（置換の中も、標準入力を受け継ぐので含める）。
func (c *fileCheck) containsShellReader(n syntax.Node) bool {
	found := false
	syntax.Walk(n, func(x syntax.Node) bool {
		if found || !c.m.spend(1) {
			return false
		}
		if call, ok := x.(*syntax.CallExpr); ok && len(call.Args) > 0 && pipesToShell(c.words(call.Args, false)) {
			found = true
		}
		return !found
	})
	return found
}

// emit は、n（置換・パイプの前の段）の出力の見込み: 中の各コマンドの引数（コマンドの名前を除く）と、受けるヒアドキュメント・`<<<`・
// `< <(…)` の本文を、置換を出力の見込みに置き換えてつないだもの。`echo`・`printf`・`cat` の出力を写す見込みで、実際の出力ではない。
func (c *fileCheck) emit(n syntax.Node) string {
	if s, ok := c.emits[n]; ok {
		return s
	}
	var b strings.Builder
	syntax.Walk(n, func(x syntax.Node) bool {
		if !c.m.spend(1) {
			return false
		}
		switch y := x.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst:
			return x == n // 内側の置換は、引数・本文の置き換えで写す
		case *syntax.Stmt:
			if call, ok := y.Cmd.(*syntax.CallExpr); ok && len(call.Args) > 1 {
				args := c.words(call.Args[1:], true)
				switch path.Base(c.partsText(call.Args[0].Parts, ctxPlain, false)) {
				case "printf":
					b.WriteString(printfOutput(args))
				case "echo":
					b.WriteString(echoOutput(args))
				default:
					b.WriteString(strings.Join(args, " "))
				}
				b.WriteByte('\n')
			}
			for _, r := range y.Redirs {
				switch r.Op {
				case syntax.Hdoc, syntax.DashHdoc:
					if r.Hdoc != nil {
						b.WriteString(c.partsText(r.Hdoc.Parts, hdocContext(r), true))
					}
				case syntax.WordHdoc:
					b.WriteString(c.partsText(r.Word.Parts, ctxPlain, true) + "\n")
				case syntax.RdrIn:
					if len(procSubsts(r.Word)) > 0 {
						b.WriteString(c.partsText(r.Word.Parts, ctxPlain, true) + "\n")
					}
				}
			}
		}
		return true
	})
	s := b.String()
	c.m.spend(len(s))
	c.emits[n] = s
	return s
}

// echoOutput は、`echo <引数>…` の出力の見込み。頭の `-n`・`-e`・`-E`（組み合わせを含む）を外し、`-e` なら逃がしを外す。
func echoOutput(args []string) string {
	escapes := false
	for len(args) > 0 && len(args[0]) > 1 && args[0][0] == '-' && strings.Trim(args[0][1:], "neE") == "" {
		escapes = escapes || strings.ContainsRune(args[0], 'e')
		args = args[1:]
	}
	out := strings.Join(args, " ")
	if escapes {
		out = decodeANSIC(out)
	}
	return out
}

// printfOutput は、`printf <書式> <引数>…` の出力の見込み。書式の `%s`・`%b`・`%d` などを引数で順に埋め、
// 引数が余れば書式を繰り返す（bash の printf と同じ）。書式の `\n`・`\t`・`\\` などの逃がしも外す。
func printfOutput(args []string) string {
	format, rest := args[0], args[1:]
	if format == "--" && len(rest) > 0 {
		format, rest = rest[0], rest[1:]
	}
	var b strings.Builder
	for {
		used := 0
		for i := 0; i < len(format); i++ {
			ch := format[i]
			switch {
			case ch == '%' && i+1 < len(format) && format[i+1] == '%':
				b.WriteByte('%')
				i++
			case ch == '%':
				j := i + 1
				for j < len(format) && strings.IndexByte("-+ #0123456789.", format[j]) >= 0 {
					j++
				}
				if j < len(format) {
					if used < len(rest) {
						if format[j] == 'b' {
							b.WriteString(decodeANSIC(rest[used]))
						} else {
							b.WriteString(rest[used])
						}
					}
					used++
				}
				i = j
			case ch == '\\' && i+1 < len(format):
				j := i + 1
				for j < len(format) && j-i <= 3 && format[j] >= '0' && format[j] <= '7' {
					j++
				}
				if j == i+1 {
					j = i + 2
				}
				b.WriteString(decodeANSIC(format[i:j]))
				i = j - 1
			default:
				b.WriteByte(ch)
			}
		}
		if used == 0 || used >= len(rest) {
			break
		}
		rest = rest[used:]
	}
	return b.String()
}

// textContext は、語の中の文字（Lit）が置かれた引用の文脈（バックスラッシュの外し方が違う）。
type textContext int

const (
	ctxPlain  textContext = iota // 引用符の外
	ctxDouble                    // 二重引用符の中
	ctxHdoc                      // 終わりの語を引用符で囲まないヒアドキュメントの本文
	ctxRaw                       // 終わりの語を引用符で囲んだヒアドキュメントの本文（そのまま）
)

// hdocContext は、ヒアドキュメントの本文の文脈。終わりの語に引用符かバックスラッシュがあれば、本文はそのまま。
func hdocContext(r *syntax.Redirect) textContext {
	if r.Word != nil {
		for _, p := range r.Word.Parts {
			if lit, ok := p.(*syntax.Lit); !ok || strings.Contains(lit.Value, `\`) {
				return ctxRaw
			}
		}
	}
	return ctxHdoc
}

// partsText は語の部分をつないだ文字列。引用符を外し、バックスラッシュの逃がしを外す。置換は、splice が偽ならそのままの文字列、
// 真なら中身の出力の見込み（emit）。変数の展開・算術式などは、そのままの文字列。
func (c *fileCheck) partsText(parts []syntax.WordPart, ctx textContext, splice bool) string {
	var b strings.Builder
	for _, p := range parts {
		switch x := p.(type) {
		case *syntax.Lit:
			b.WriteString(unescapeLit(x.Value, ctx))
		case *syntax.SglQuoted:
			if x.Dollar {
				b.WriteString(decodeANSIC(x.Value))
			} else {
				b.WriteString(x.Value)
			}
		case *syntax.DblQuoted:
			b.WriteString(c.partsText(x.Parts, ctxDouble, splice))
		case *syntax.CmdSubst, *syntax.ProcSubst:
			if _, cmd := x.(*syntax.CmdSubst); splice && cmd {
				b.WriteString(strings.TrimRight(c.emit(x), "\n")) // コマンド置換は出力の末尾の改行を落とす
			} else if splice {
				b.WriteString(c.emit(x))
			} else {
				b.WriteString(c.source(x))
			}
		default:
			b.WriteString(c.source(x))
		}
	}
	return b.String()
}

// source は、節 n のもとの文字列。
func (c *fileCheck) source(n syntax.Node) string {
	from, to := int(n.Pos().Offset()), int(n.End().Offset())
	if from < 0 || to > len(c.src) || from > to {
		return ""
	}
	return c.src[from:to]
}

// unescapeLit は、文脈 ctx の文字の、シェルが外すバックスラッシュを外す。
func unescapeLit(v string, ctx textContext) string {
	if ctx == ctxRaw || !strings.Contains(v, `\`) {
		return v
	}
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] != '\\' || i+1 >= len(v) {
			b.WriteByte(v[i])
			continue
		}
		next := v[i+1]
		switch {
		case next == '\n':
			i++
		case ctx == ctxPlain, ctx == ctxDouble && strings.IndexByte("$`\"\\", next) >= 0, ctx == ctxHdoc && strings.IndexByte("$`\\", next) >= 0:
			b.WriteByte(next)
			i++
		default:
			b.WriteByte(v[i])
		}
	}
	return b.String()
}

// decodeANSIC は `$'…'` の中身の逃がしを外す（bash の規則の主なもの）。
func decodeANSIC(v string) string {
	if !strings.Contains(v, `\`) {
		return v
	}
	simple := map[byte]string{'a': "\a", 'b': "\b", 'e': "\x1b", 'E': "\x1b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v", '\\': `\`, '\'': "'", '"': `"`, '?': "?"}
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] != '\\' || i+1 >= len(v) {
			b.WriteByte(v[i])
			continue
		}
		i++
		if s, ok := simple[v[i]]; ok {
			b.WriteString(s)
			continue
		}
		digits := func(from, maxN int, base int, ok func(byte) bool) (int, int) {
			n, j := 0, from
			for ; j < len(v) && j-from < maxN && ok(v[j]); j++ {
				d, _ := strconv.ParseInt(string(v[j]), base, 8)
				n = n*base + int(d)
			}
			return n, j
		}
		isOct := func(ch byte) bool { return ch >= '0' && ch <= '7' }
		isHex := func(ch byte) bool { return strings.IndexByte("0123456789abcdefABCDEF", ch) >= 0 }
		switch {
		case isOct(v[i]):
			n, j := digits(i, 3, 8, isOct)
			b.WriteByte(byte(n))
			i = j - 1
		case v[i] == 'x' && i+1 < len(v) && isHex(v[i+1]):
			n, j := digits(i+1, 2, 16, isHex)
			b.WriteByte(byte(n))
			i = j - 1
		case (v[i] == 'u' || v[i] == 'U') && i+1 < len(v) && isHex(v[i+1]):
			maxN := 4
			if v[i] == 'U' {
				maxN = 8
			}
			n, j := digits(i+1, maxN, 16, isHex)
			b.WriteRune(rune(n))
			i = j - 1
		case v[i] == 'c' && i+1 < len(v):
			i++
			b.WriteByte(v[i] & 0x1f)
		default:
			b.WriteByte('\\')
			b.WriteByte(v[i])
		}
	}
	return b.String()
}

// hasCmdSubst は、語に（二重引用符の中を含めて）コマンド置換があるか。
func hasCmdSubst(w *syntax.Word) bool {
	return partsHaveCmdSubst(w.Parts)
}

func partsHaveCmdSubst(parts []syntax.WordPart) bool {
	for _, p := range parts {
		switch x := p.(type) {
		case *syntax.CmdSubst:
			return true
		case *syntax.DblQuoted:
			if partsHaveCmdSubst(x.Parts) {
				return true
			}
		}
	}
	return false
}

// procSubsts は、語の直下（二重引用符の外）のプロセス置換。
func procSubsts(w *syntax.Word) []*syntax.ProcSubst {
	if w == nil {
		return nil
	}
	var out []*syntax.ProcSubst
	for _, p := range w.Parts {
		if ps, ok := p.(*syntax.ProcSubst); ok {
			out = append(out, ps)
		}
	}
	return out
}

// legacyReading は、古い bash（3.2）の `$(…)`・`<(…)` の読み方で、終わりが bash（5.2）と違う最初の置換を探す。あれば、
// 古い読み方での置換の中身（body）と、その置換を `$(:)` に置き換えて、古い読み方で置換の後ろに続く文字列をつないだコマンド（alt）を返す。
// 古い読み方で閉じる位置が見つからない置換は、古い bash ではコマンド全体が読めずに実行されないので、読み直さない。
// ヒアドキュメントの本文の中の置換は、古い bash も本文の中だけで読むので、ここでは比べない。
func legacyReading(m *meter, f *syntax.File, src string) (alt, body string, ok bool) {
	var hdocs [][2]int
	first, firstEnd := -1, -1
	syntax.Walk(f, func(n syntax.Node) bool {
		var open, closeAt int
		switch x := n.(type) {
		case *syntax.Redirect:
			if x.Hdoc != nil {
				hdocs = append(hdocs, [2]int{int(x.Hdoc.Pos().Offset()), int(x.Hdoc.End().Offset())})
			}
			return true
		case *syntax.CmdSubst:
			if x.Backquotes || x.TempFile || x.ReplyVar {
				return true
			}
			open, closeAt = int(x.Left.Offset()), int(x.Right.Offset())
		case *syntax.ProcSubst:
			open, closeAt = int(x.OpPos.Offset()), int(x.Rparen.Offset())
		default:
			return true
		}
		if first >= 0 && open >= first {
			return true
		}
		for _, h := range hdocs {
			if open >= h[0] && open < h[1] {
				return true
			}
		}
		if open+2 > len(src) || src[open+1] != '(' {
			return true
		}
		end, found := legacyParenEnd(m, src, open+2)
		if found && end != closeAt {
			first, firstEnd = open, end
		}
		return true
	})
	if first < 0 {
		return "", "", false
	}
	return src[:first] + src[first:first+1] + "(:)" + src[firstEnd+1:], src[first+2 : firstEnd], true
}

// legacyParenEnd は、古い bash の読み方で、`$(` の中身（i から）を閉じる `)` の位置。括弧を数え、引用符（`'…'`・`$'…'`・`"…"`）・
// バッククォート・バックスラッシュ・語の頭の `#` からの注釈だけを読む（case の `)`・`${…}`・ヒアドキュメントの本文は読まない）。
func legacyParenEnd(m *meter, src string, i int) (int, bool) {
	start := i
	for depth := 1; i < len(src); i++ {
		if !m.spend(1) {
			return 0, false
		}
		switch ch := src[i]; {
		case ch == '\\':
			i++
		case ch == '$' && i+1 < len(src) && src[i+1] == '\'':
			for i += 2; i < len(src) && src[i] != '\''; i++ {
				if src[i] == '\\' {
					i++
				}
			}
			if i >= len(src) {
				return 0, false
			}
		case ch == '\'':
			j := strings.IndexByte(src[i+1:], '\'')
			if j < 0 {
				return 0, false
			}
			i += j + 1
		case ch == '"':
			j, ok := legacyDoubleEnd(m, src, i+1)
			if !ok {
				return 0, false
			}
			i = j
		case ch == '`':
			j, ok := backtickEnd(src, i+1)
			if !ok {
				return 0, false
			}
			i = j
		case ch == '#' && (i == start || strings.IndexByte(" \t\n;&|(", src[i-1]) >= 0):
			for i+1 < len(src) && src[i+1] != '\n' {
				i++
			}
		case ch == '(':
			depth++
		case ch == ')':
			if depth--; depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}

// legacyDoubleEnd は、古い bash の読み方で、二重引用符の中身（i から）を閉じる `"` の位置。
func legacyDoubleEnd(m *meter, src string, i int) (int, bool) {
	for ; i < len(src); i++ {
		if !m.spend(1) {
			return 0, false
		}
		switch {
		case src[i] == '\\':
			i++
		case src[i] == '"':
			return i, true
		case src[i] == '`':
			j, ok := backtickEnd(src, i+1)
			if !ok {
				return 0, false
			}
			i = j
		case src[i] == '$' && i+1 < len(src) && src[i+1] == '(':
			j, ok := legacyParenEnd(m, src, i+2)
			if !ok {
				return 0, false
			}
			i = j
		}
	}
	return 0, false
}

// backtickEnd は、バッククォートの中身（i から）を閉じるバッククォートの位置。バックスラッシュで逃がしたものは飛ばす。
func backtickEnd(src string, i int) (int, bool) {
	for ; i < len(src); i++ {
		switch src[i] {
		case '\\':
			i++
		case '`':
			return i, true
		}
	}
	return 0, false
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

// launcherValued は、あとに続くコマンドをそのまま実行する語（先頭から外す）と、そのオプションのうち値を別の語で取るもの。
var launcherValued = map[string]map[string]bool{
	"{": nil, "}": nil, "!": nil, "if": nil, "then": nil, "else": nil, "elif": nil, "do": nil, "while": nil, "until": nil,
	"command": nil, "builtin": nil, "nohup": nil, "noglob": nil, "nocorrect": nil, "setsid": nil,
	"repeat":     nil,
	"caffeinate": {"-t": true, "-w": true},
	"arch":       {"-arch": true},
	"stdbuf":     {"-i": true, "-o": true, "-e": true},
	"ionice":     {"-c": true, "-n": true, "-p": true, "-P": true, "-u": true},
	"time":       {"-f": true, "-o": true, "--format": true, "--output": true},
	"exec":       {"-a": true},
	"env":        {"-u": true, "-C": true, "-S": true, "--unset": true, "--chdir": true, "--split-string": true},
	"sudo":       {"-u": true, "-g": true, "-C": true, "-D": true, "-h": true, "-p": true, "-r": true, "-t": true, "-U": true, "--user": true, "--group": true, "--close-from": true, "--chdir": true, "--host": true, "--prompt": true, "--role": true, "--type": true, "--other-user": true},
	"nice":       {"-n": true, "--adjustment": true},
	"timeout":    {"-s": true, "-k": true, "--signal": true, "--kill-after": true},
	"xargs":      {"-I": true, "-L": true, "-n": true, "-P": true, "-s": true, "-d": true, "-E": true, "-a": true, "--max-args": true, "--max-procs": true, "--max-chars": true, "--max-lines": true, "--delimiter": true, "--arg-file": true, "--eof": true, "--replace": true},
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
			name := path.Base(strings.TrimPrefix(w, "="))
			if _, ok := launcherValued[name]; !ok {
				return words
			}
			launcher, optsDone, positional = name, false, 0
			if name == "timeout" || name == "repeat" {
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

// nestedScriptIndex は、スクリプトの文字列の語の添字（eval なら 1。そこから後ろをつないだものがスクリプト）。
func nestedScriptIndex(words []string) (int, bool) {
	name := path.Base(words[0])
	if name == "eval" {
		if len(words) > 1 && words[1] == "--" {
			return 2, len(words) > 2
		}
		return 1, len(words) > 1
	}
	if name == "su" { // `su -c '…'`
		for i := 1; i+1 < len(words); i++ {
			if words[i] == "-c" || words[i] == "--command" {
				return i + 1, true
			}
		}
		return 0, false
	}
	if !shells[name] {
		return 0, false
	}
	// `-c` があれば、スクリプトはオプションの後の最初の語（`sh -c -e '…'`・`bash -c -- '…'`）。
	sawC := false
	for i := 1; i < len(words); i++ {
		w := words[i]
		switch {
		case w == "-o" || w == "+o" || w == "-O" || w == "+O" || w == "--rcfile" || w == "--init-file":
			i++
		case w == "--":
			if sawC && i+1 < len(words) {
				return i + 1, true
			}
			return 0, false
		case strings.HasPrefix(w, "--"):
		case strings.HasPrefix(w, "-") && len(w) > 1:
			sawC = sawC || strings.Contains(w, "c")
		case strings.HasPrefix(w, "+") && len(w) > 1:
		default:
			return i, sawC
		}
	}
	return 0, false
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
