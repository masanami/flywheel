package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// AgentsArgMaxLen は --agents の値の長さの上限（バイト）。Linux で 1 つの引数に渡せる長さ（MAX_ARG_STRLEN）で、
// 値の長さがこれ以上なら渡せない。macOS はこれより緩いが、どちらでも同じ結果になるよう Linux の値に合わせる。
// 判定は定数との比較だけで行い、OS の値は読まない。
const AgentsArgMaxLen = 131072

// AgentsArgTooLong は --agents の値 v が、1 つの引数に渡せる長さ（AgentsArgMaxLen）以上か。
func AgentsArgTooLong(v []byte) bool { return len(v) >= AgentsArgMaxLen }

// サブエージェントの定義の確かめで見つかる誤りの種類（AgentDefProblem.Kind）。
const (
	AgentDefYAML        = "yaml"        // frontmatter が YAML として読めない（閉じていない・マッピングでない・同じ鍵が 2 回・欄の型が合わない）
	AgentDefName        = "name"        // frontmatter の name がファイルの名前と違う（無い場合を含む）
	AgentDefDescription = "description" // description が無いか空
)

// AgentDefProblem は、定義を --agents の値にできない理由の 1 件。検査（flow check）と実行の起動が同じ関数でこれを得る。
type AgentDefProblem struct {
	Kind string // AgentDef* のどれか
	Msg  string // 定義の名前と当たった条件を書いた文
}

// AgentDef は、サブエージェントの定義（frontmatter つき Markdown）を読んだもの。
type AgentDef struct {
	Name            string   // frontmatter の name（ファイルの名前と同じ）
	Description     string   // frontmatter の description
	Prompt          string   // frontmatter を除いた本文
	Tools           []string // frontmatter の tools（カンマ区切りの文字列は要素ごとに分ける）。欄が無ければ nil。`tools: []` や空の文字列は空の配列（道具なしの明示。--agents にも空の配列で渡る）
	DisallowedTools []string // frontmatter の disallowedTools（tools と同じ。欄が無ければ nil、明示の空は空の配列）
	Model           string   // frontmatter の model。無ければ空
	Effort          string   // frontmatter の effort。無ければ空
	UnusedKeys      []string // 渡さない鍵（name・description・tools・disallowedTools・model・effort 以外の frontmatter の鍵）。昇順
}

// agentPassedKeys は frontmatter のうち、読む（渡す）鍵。ほかの鍵は UnusedKeys になる。
var agentPassedKeys = map[string]bool{
	"name": true, "description": true, "tools": true, "disallowedTools": true, "model": true, "effort": true,
}

// ParseAgentDef は、名前が name（ファイルの名前から .md を除いたもの）の定義の中身 src を読み、確かめる。
// 返す problems が空でなければ、その定義は --agents の値にできない（検査では誤り、実行ではそのステップを起動しない）。
// このとき返す AgentDef は読めたところまで。普通のファイルかどうか（シンボリックリンク・ディレクトリ）は、
// 中身を読む側が確かめる。
func ParseAgentDef(name string, src []byte) (AgentDef, []AgentDefProblem) {
	front, body, ok := splitFrontmatter(src)
	if !ok {
		return AgentDef{}, []AgentDefProblem{{Kind: AgentDefYAML, Msg: fmt.Sprintf("agent definition %q: the frontmatter is not closed (no closing --- line)", name)}}
	}
	d := AgentDef{Prompt: body}
	fields, err := frontmatterFields(front)
	if err != nil {
		return d, []AgentDefProblem{{Kind: AgentDefYAML, Msg: fmt.Sprintf("agent definition %q: the frontmatter cannot be read as YAML: %v", name, err)}}
	}
	var problems []AgentDefProblem
	yamlProblem := func(format string, args ...any) {
		problems = append(problems, AgentDefProblem{Kind: AgentDefYAML, Msg: fmt.Sprintf("agent definition %q: %s", name, fmt.Sprintf(format, args...))})
	}
	for _, f := range fields {
		if !agentPassedKeys[f.key] {
			d.UnusedKeys = append(d.UnusedKeys, f.key)
		}
	}
	sort.Strings(d.UnusedKeys)

	scalar := func(key string) string {
		n, found := fields.get(key)
		if !found {
			return ""
		}
		s, err := scalarText(n)
		if err != nil {
			yamlProblem("the frontmatter %s is not a string: %v", key, err)
		}
		return s
	}
	list := func(key string) []string {
		n, found := fields.get(key)
		if !found {
			return nil
		}
		l, err := listText(n)
		if err != nil {
			yamlProblem("the frontmatter %s is neither a string nor a list of strings: %v", key, err)
		}
		return l
	}
	d.Name = scalar("name")
	d.Description = scalar("description")
	d.Tools = list("tools")
	d.DisallowedTools = list("disallowedTools")
	d.Model = scalar("model")
	d.Effort = scalar("effort")
	if len(problems) > 0 { // 型が合わない欄があれば、name・description の確かめはしない（欄が読めていない）
		return d, problems
	}
	if d.Name != name {
		got := fmt.Sprintf("%q", d.Name)
		if _, found := fields.get("name"); !found {
			got = "missing"
		}
		problems = append(problems, AgentDefProblem{Kind: AgentDefName, Msg: fmt.Sprintf("agent definition %q: the frontmatter name is %s, but it must equal the file name %q", name, got, name)})
	}
	if strings.TrimSpace(d.Description) == "" {
		problems = append(problems, AgentDefProblem{Kind: AgentDefDescription, Msg: fmt.Sprintf("agent definition %q: the frontmatter description is missing or empty", name)})
	}
	return d, problems
}

// splitFrontmatter は src を、先頭の --- の行から次の --- の行までの frontmatter と、その後の本文に分ける。
// 先頭が --- の行でなければ frontmatter は無い（front は空、body は src 全体）。閉じる行が無ければ ok が偽。
func splitFrontmatter(src []byte) (front, body string, ok bool) {
	text := strings.TrimPrefix(string(src), "\ufeff")
	first, rest, _ := strings.Cut(text, "\n")
	if strings.TrimRight(first, " \t\r") != "---" {
		return "", text, true
	}
	var fb strings.Builder
	for {
		line, after, more := strings.Cut(rest, "\n")
		if strings.TrimRight(line, " \t\r") == "---" {
			return fb.String(), after, true
		}
		if !more {
			return "", "", false
		}
		fb.WriteString(line)
		fb.WriteString("\n")
		rest = after
	}
}

// fmField は frontmatter のマッピングの 1 つの鍵と値。
type fmField struct {
	key string
	val *yaml.Node
}

type fmFields []fmField

func (fs fmFields) get(key string) (*yaml.Node, bool) {
	for _, f := range fs {
		if f.key == key {
			return f.val, true
		}
	}
	return nil, false
}

// frontmatterFields は frontmatter の YAML を、出てきた順の鍵と値にする。空ならマッピングは空。
// マッピングでない・鍵が文字列でない・同じ鍵が 2 回あるときは誤り。
func frontmatterFields(front string) (fmFields, error) {
	if strings.TrimSpace(front) == "" {
		return nil, nil
	}
	var doc yaml.Node
	dec := yaml.NewDecoder(strings.NewReader(front))
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	// 文書の終わり（...）の後ろに別の文書があれば、frontmatter は 1 つの YAML 文書でないので誤り（後ろが読めなくても見逃さない）。
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, fmt.Errorf("line %d: the frontmatter must contain exactly one YAML document", extra.Line)
		}
		return nil, err
	}
	root := &doc
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil, nil
		}
		root = root.Content[0]
	}
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" { // コメントだけの frontmatter
		return nil, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("line %d: the frontmatter must be a mapping of keys to values", root.Line)
	}
	var out fmFields
	seen := map[string]bool{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("line %d: a key must be a string", k.Line)
		}
		if seen[k.Value] {
			return nil, fmt.Errorf("line %d: key %q appears twice", k.Line, k.Value)
		}
		seen[k.Value] = true
		out = append(out, fmField{key: k.Value, val: v})
	}
	return out, nil
}

// scalarText は文字列（数値・真偽値の書き方も、書かれた文字のまま）の値を返す。null は空。
func scalarText(n *yaml.Node) (string, error) {
	if n.Kind != yaml.ScalarNode {
		return "", fmt.Errorf("line %d: expected a single value", n.Line)
	}
	if n.Tag == "!!null" {
		return "", nil
	}
	return n.Value, nil
}

// listText はカンマ区切りの文字列か、文字列の列を、要素ごとの配列にする。空白は除き、空の要素は捨てる。
// 値が null（鍵だけで値が無い）なら nil（欄なし）。空の文字列・空の列は、要素が 0 個の空の配列（欄はあり、道具なしを明示する）。
func listText(n *yaml.Node) ([]string, error) {
	var items []string
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag == "!!null" {
			return nil, nil
		}
		items = strings.Split(n.Value, ",")
	case yaml.SequenceNode:
		for _, c := range n.Content {
			if c.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("line %d: expected a string", c.Line)
			}
			items = append(items, c.Value)
		}
	default:
		return nil, fmt.Errorf("line %d: expected a string or a list", n.Line)
	}
	out := []string{}
	for _, it := range items {
		if it = strings.TrimSpace(it); it != "" {
			out = append(out, it)
		}
	}
	return out, nil
}

// agentArg は --agents の値の 1 つのサブエージェント。欄の並びは固定で、tools・disallowedTools は定義に欄があるとき（空の配列を含む）、model・effort は値があるときだけ入れる。
type agentArg struct {
	Description     string    `json:"description"`
	Prompt          string    `json:"prompt"`
	Tools           *[]string `json:"tools,omitempty"` // 空の配列は欄ごと消さずに渡す（欄が無いと claude は親の道具を受け継ぐ）
	DisallowedTools *[]string `json:"disallowedTools,omitempty"`
	Model           string    `json:"model,omitempty"`
	Effort          string    `json:"effort,omitempty"`
}

// BuildAgentsJSON は、定義の集まりから claude の --agents に渡す値（1 つの JSON オブジェクト）を作る。
// 鍵は定義の名前の昇順で、同じ定義の集まりからはいつも同じバイト列になる（入れる順に依らない）。
// 値には description・prompt（本文）・tools・disallowedTools・model・effort だけを入れ、ほかの frontmatter の鍵は入れない。
// 名前が規則（AgentNamePattern）に合わないもの・同じ名前が 2 つあるものは誤り。長さの確かめ（AgentsArgTooLong）は呼び出し側が行う。
func BuildAgentsJSON(defs []AgentDef) ([]byte, error) {
	sorted := append([]AgentDef(nil), defs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, d := range sorted {
		if !ValidAgentName(d.Name) {
			return nil, fmt.Errorf("agent name %q does not match %s", d.Name, AgentNamePattern)
		}
		if i > 0 {
			if sorted[i-1].Name == d.Name {
				return nil, fmt.Errorf("agent name %q appears twice", d.Name)
			}
			buf.WriteByte(',')
		}
		key, err := marshalNoEscape(d.Name)
		if err != nil {
			return nil, err
		}
		val, err := marshalNoEscape(agentArg{
			Description: d.Description, Prompt: d.Prompt,
			Tools: listPtr(d.Tools), DisallowedTools: listPtr(d.DisallowedTools), Model: d.Model, Effort: d.Effort,
		})
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(val)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// listPtr は nil（欄なし）なら nil、空の配列を含む値ならそのポインタ（欄あり）。
func listPtr(l []string) *[]string {
	if l == nil {
		return nil
	}
	return &l
}

// marshalNoEscape は v を JSON にする（<・>・& を \u00XX にせず、末尾の改行を付けない。長さの上限に対して無駄を出さない）。
func marshalNoEscape(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// SkillDescription はスキルの SKILL.md の frontmatter の description（前後の空白を除く）。frontmatter が無い・読めない・
// description が無いか文字列でないときは空（スキルの区画で、説明を省くだけ）。
func SkillDescription(src []byte) string {
	front, _, ok := splitFrontmatter(src)
	if !ok || front == "" {
		return ""
	}
	fields, err := frontmatterFields(front)
	if err != nil {
		return ""
	}
	n, found := fields.get("description")
	if !found {
		return ""
	}
	s, err := scalarText(n)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}
