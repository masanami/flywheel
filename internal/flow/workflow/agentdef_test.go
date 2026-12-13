package workflow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// サブエージェントの定義（frontmatter つき Markdown）の読み取りと確かめ・--agents の値づくりの試験。

const okDef = "---\nname: code-reviewer\ndescription: コードをレビューする\ntools: Read, Glob, Grep\nmodel: opus\neffort: high\n---\n\n# 本文\n\nあなたはレビュアーです。\n"

func problemKinds(ps []AgentDefProblem) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.Kind)
	}
	return out
}

func TestParseAgentDef_Fields(t *testing.T) {
	d, ps := ParseAgentDef("code-reviewer", []byte(okDef))
	if len(ps) != 0 {
		t.Fatalf("problems = %v", ps)
	}
	want := AgentDef{
		Name:        "code-reviewer",
		Description: "コードをレビューする",
		Prompt:      "\n# 本文\n\nあなたはレビュアーです。\n",
		Tools:       []string{"Read", "Glob", "Grep"},
		Model:       "opus",
		Effort:      "high",
	}
	if !reflect.DeepEqual(d, want) {
		t.Fatalf("got %#v\nwant %#v", d, want)
	}
}

func TestParseAgentDef_ToolsForms(t *testing.T) {
	cases := []struct {
		name     string
		tools    string
		wantTool []string
	}{
		{"カンマ区切りの文字列", "tools: Read, Glob ,Grep", []string{"Read", "Glob", "Grep"}},
		{"YAML の列", "tools: [Read, Grep]", []string{"Read", "Grep"}},
		{"空の文字列は明示の空", `tools: ""`, []string{}},
		{"空の列は明示の空", "tools: []", []string{}},
		{"null は欄なし", "tools:", nil},
		{"空の要素は捨てる", "tools: Read,, Grep,", []string{"Read", "Grep"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := "---\nname: a\ndescription: d\n" + c.tools + "\n---\nbody"
			d, ps := ParseAgentDef("a", []byte(src))
			if len(ps) != 0 {
				t.Fatalf("problems = %v", ps)
			}
			if !reflect.DeepEqual(d.Tools, c.wantTool) {
				t.Fatalf("Tools = %#v, want %#v", d.Tools, c.wantTool)
			}
		})
	}
	d, ps := ParseAgentDef("a", []byte("---\nname: a\ndescription: d\ndisallowedTools: Edit, Write\n---\nbody"))
	if len(ps) != 0 || !reflect.DeepEqual(d.DisallowedTools, []string{"Edit", "Write"}) {
		t.Fatalf("DisallowedTools = %#v, problems = %v", d.DisallowedTools, ps)
	}
}

func TestParseAgentDef_Problems(t *testing.T) {
	cases := []struct {
		name string
		file string
		src  string
		want []string
	}{
		{"YAML として読めない", "a", "---\nname: a\ndescription: [unclosed\n---\nbody", []string{AgentDefYAML}},
		{"frontmatter が閉じない", "a", "---\nname: a\ndescription: d\nbody", []string{AgentDefYAML}},
		{"frontmatter がマッピングでない", "a", "---\n- a\n- b\n---\nbody", []string{AgentDefYAML}},
		{"name がファイルの名前と違う", "a", "---\nname: b\ndescription: d\n---\nbody", []string{AgentDefName}},
		{"name が無い", "a", "---\ndescription: d\n---\nbody", []string{AgentDefName}},
		{"description が無い", "a", "---\nname: a\n---\nbody", []string{AgentDefDescription}},
		{"description が空", "a", "---\nname: a\ndescription: \"\"\n---\nbody", []string{AgentDefDescription}},
		{"description が空白だけ", "a", "---\nname: a\ndescription: \"  \"\n---\nbody", []string{AgentDefDescription}},
		{"frontmatter が無い", "a", "# ただの文書\n", []string{AgentDefName, AgentDefDescription}},
		{"name の食い違いと description なしは両方", "a", "---\nname: b\n---\nbody", []string{AgentDefName, AgentDefDescription}},
		{"tools が文字列でも列でもない", "a", "---\nname: a\ndescription: d\ntools: {a: b}\n---\nbody", []string{AgentDefYAML}},
		{"tools の列に文字列でない要素", "a", "---\nname: a\ndescription: d\ntools: [[a]]\n---\nbody", []string{AgentDefYAML}},
		{"model が入れ子", "a", "---\nname: a\ndescription: d\nmodel: [x]\n---\nbody", []string{AgentDefYAML}},
		{"文書の終わりの後ろに読めない YAML", "a", "---\nname: a\ndescription: d\n...\n: [broken\n---\nbody", []string{AgentDefYAML}},
		{"文書の終わりの後ろに別の文書", "a", "---\nname: a\ndescription: d\n...\nx: 1\n---\nbody", []string{AgentDefYAML}},
		{"同じ鍵が 2 回", "a", "---\nname: a\ndescription: d\ndescription: e\n---\nbody", []string{AgentDefYAML}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, ps := ParseAgentDef(c.file, []byte(c.src))
			if got := problemKinds(ps); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("kinds = %v, want %v (%v)", got, c.want, ps)
			}
			for _, p := range ps {
				if !strings.Contains(p.Msg, c.file) {
					t.Errorf("message %q does not name the definition %q", p.Msg, c.file)
				}
			}
		})
	}
}

func TestParseAgentDef_MessageNamesCondition(t *testing.T) {
	_, ps := ParseAgentDef("a", []byte("---\nname: b\ndescription: d\n---\nbody"))
	if len(ps) != 1 || !strings.Contains(ps[0].Msg, "name") || !strings.Contains(ps[0].Msg, `"b"`) {
		t.Fatalf("got %v", ps)
	}
	_, ps = ParseAgentDef("a", []byte("---\nname: a\n---\nbody"))
	if len(ps) != 1 || !strings.Contains(ps[0].Msg, "description") {
		t.Fatalf("got %v", ps)
	}
}

func TestParseAgentDef_UnusedKeys(t *testing.T) {
	src := "---\nname: a\ndescription: d\nskills:\n  - x\ntools: Read\nprompt: p\nbackground: true\nmodel: m\neffort: low\ndisallowedTools: Edit\nskills: z\n---\nbody"
	_, ps := ParseAgentDef("a", []byte(src))
	// 同じ鍵が 2 回あるので YAML の誤り。鍵の一覧は、重ならない定義で確かめる。
	if len(ps) == 0 {
		t.Fatal("duplicate key must be a problem")
	}
	src = strings.Replace(src, "skills: z\n", "", 1)
	d, ps := ParseAgentDef("a", []byte(src))
	if len(ps) != 0 {
		t.Fatalf("problems = %v", ps)
	}
	if want := []string{"background", "prompt", "skills"}; !reflect.DeepEqual(d.UnusedKeys, want) {
		t.Fatalf("UnusedKeys = %v, want %v", d.UnusedKeys, want)
	}
	d, _ = ParseAgentDef("code-reviewer", []byte(okDef))
	if len(d.UnusedKeys) != 0 {
		t.Fatalf("UnusedKeys = %v, want none", d.UnusedKeys)
	}
}

func TestParseAgentDef_BodyAfterClosingLine(t *testing.T) {
	// 閉じる --- の行までが frontmatter。本文の中の --- は本文。CRLF の改行も読む。
	src := "---\r\nname: a\r\ndescription: d\r\n---\r\ntext\n---\nmore\n"
	d, ps := ParseAgentDef("a", []byte(src))
	if len(ps) != 0 {
		t.Fatalf("problems = %v", ps)
	}
	if d.Prompt != "text\n---\nmore\n" {
		t.Fatalf("Prompt = %q", d.Prompt)
	}
	// 空の frontmatter（description なし）。
	_, ps = ParseAgentDef("a", []byte("---\n---\nbody"))
	if got := problemKinds(ps); !reflect.DeepEqual(got, []string{AgentDefName, AgentDefDescription}) {
		t.Fatalf("kinds = %v", got)
	}
}

func TestBuildAgentsJSON_FieldsAndOrder(t *testing.T) {
	defs := []AgentDef{
		{Name: "z-last", Description: "最後", Prompt: "p-z"},
		{Name: "a-first", Description: "最初", Prompt: "p-a", Tools: []string{"Read", "Grep"}, DisallowedTools: []string{"Edit"}, Model: "sonnet", Effort: "medium", UnusedKeys: []string{"skills"}},
	}
	b, err := BuildAgentsJSON(defs)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a-first":{"description":"最初","prompt":"p-a","tools":["Read","Grep"],"disallowedTools":["Edit"],"model":"sonnet","effort":"medium"},"z-last":{"description":"最後","prompt":"p-z"}}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
	// 入れる順が違っても同じバイト列。
	b2, err := BuildAgentsJSON([]AgentDef{defs[1], defs[0]})
	if err != nil || string(b2) != string(b) {
		t.Fatalf("order changed the bytes: %s (%v)", b2, err)
	}
}

// 明示の空の tools・disallowedTools は、欄ごと消さずに空の配列で渡す（欄が無いと claude は親の道具を受け継ぐ）。
func TestBuildAgentsJSON_ExplicitEmptyToolsStayInTheValue(t *testing.T) {
	d, ps := ParseAgentDef("a", []byte("---\nname: a\ndescription: d\ntools: []\ndisallowedTools: \"\"\n---\nbody"))
	if len(ps) != 0 {
		t.Fatal(ps)
	}
	b, err := BuildAgentsJSON([]AgentDef{d})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"a":{"description":"d","prompt":"body","tools":[],"disallowedTools":[]}}`; string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
	// 欄が無い定義は、欄ごと無い。
	d, _ = ParseAgentDef("a", []byte("---\nname: a\ndescription: d\n---\nbody"))
	b, _ = BuildAgentsJSON([]AgentDef{d})
	if want := `{"a":{"description":"d","prompt":"body"}}`; string(b) != want {
		t.Fatalf("got %s", b)
	}
}

func TestBuildAgentsJSON_OnlyPassedKeys(t *testing.T) {
	d, ps := ParseAgentDef("a", []byte("---\nname: a\ndescription: d\nskills: [x]\ncolor: red\n---\nbody"))
	if len(ps) != 0 {
		t.Fatal(ps)
	}
	b, err := BuildAgentsJSON([]AgentDef{d})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for k := range got["a"] {
		keys = append(keys, k)
	}
	if len(keys) != 2 || got["a"]["description"] != "d" || got["a"]["prompt"] != "body" {
		t.Fatalf("got %v", got)
	}
}

func TestBuildAgentsJSON_NoHTMLEscapeAndNonASCII(t *testing.T) {
	b, err := BuildAgentsJSON([]AgentDef{{Name: "a", Description: "a<b>&c", Prompt: "日本語 <x>"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"a":{"description":"a<b>&c","prompt":"日本語 <x>"}}`; string(b) != want {
		t.Fatalf("got %s", b)
	}
}

func TestBuildAgentsJSON_RejectsDuplicateAndBadNames(t *testing.T) {
	if _, err := BuildAgentsJSON([]AgentDef{{Name: "a", Description: "d"}, {Name: "a", Description: "e"}}); err == nil {
		t.Fatal("duplicate name must be an error")
	}
	if _, err := BuildAgentsJSON([]AgentDef{{Name: "A_b", Description: "d"}}); err == nil {
		t.Fatal("name outside the rule must be an error")
	}
}

func TestBuildAgentsJSON_Empty(t *testing.T) {
	b, err := BuildAgentsJSON(nil)
	if err != nil || string(b) != "{}" {
		t.Fatalf("got %s (%v)", b, err)
	}
}

func TestAgentsArgTooLong(t *testing.T) {
	if AgentsArgMaxLen != 131072 {
		t.Fatalf("AgentsArgMaxLen = %d", AgentsArgMaxLen)
	}
	for _, c := range []struct {
		n    int
		want bool
	}{{0, false}, {131071, false}, {131072, true}, {131073, true}} {
		if got := AgentsArgTooLong(make([]byte, c.n)); got != c.want {
			t.Errorf("AgentsArgTooLong(%d bytes) = %v, want %v", c.n, got, c.want)
		}
	}
}

func TestValidAgentName(t *testing.T) {
	for name, want := range map[string]bool{
		"code-reviewer": true, "a": true, "2nd": true, "a-b-c": true,
		"": false, "-a": false, "A": false, "a_b": false, "a b": false, "a:b": false, "a.b": false,
	} {
		if got := ValidAgentName(name); got != want {
			t.Errorf("ValidAgentName(%q) = %v, want %v", name, got, want)
		}
	}
}
