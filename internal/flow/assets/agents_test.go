package assets_test

import (
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// システムのサブエージェントの定義（workflows/agents/<名前>.md）の試験。
// 定義は claude-harness のプラグインの定義から写し、プラグインへの参照（名前・スキル）を外したもの。

// systemAgents は、システムの定義が持つ道具・モデル・effort（写した元のまま。Skill だけを tools から外した）。
var systemAgents = map[string]struct {
	tools         []string
	model, effort string
}{
	"code-reviewer":             {[]string{"Read", "Glob", "Grep", "Bash"}, "opus", "high"},
	"design-reviewer":           {[]string{"Read", "Glob", "Grep", "Bash"}, "opus", "high"},
	"finding-verifier":          {[]string{"Read", "Glob", "Grep"}, "sonnet", "medium"},
	"design-deviation-verifier": {[]string{"Read", "Glob", "Grep"}, "sonnet", "medium"},
	"attestation-verifier":      {[]string{"Bash", "Read", "Grep"}, "sonnet", "medium"},
	"pr-comment-classifier":     {[]string{"Read", "Glob", "Grep"}, "sonnet", "low"},
	"claim-advocate":            {[]string{"Read", "Glob", "Grep"}, "sonnet", "medium"},
}

func agentFile(name string) string { return path.Join("workflows", "agents", name+".md") }

func TestSystemAgentsAreEmbeddedAndListed(t *testing.T) {
	sums := string(assets.Sums())
	for name := range systemAgents {
		f := agentFile(name)
		if _, err := fs.Stat(assets.FS, f); err != nil {
			t.Errorf("%s is not embedded: %v", f, err)
		}
		if !strings.Contains(sums, "  "+f+"\n") {
			t.Errorf("SHA256SUMS has no line for %s", f)
		}
	}
}

// agents/ の中のファイルは、どれも名前の規則に合うファイル名の .md で、定義として読める。
func TestSystemAgentsAreAllReadable(t *testing.T) {
	entries, err := fs.ReadDir(assets.FS, "workflows/agents")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".md")
		if !ok || e.IsDir() || !workflow.ValidAgentName(name) {
			t.Errorf("workflows/agents/%s is not a <name>.md definition", e.Name())
			continue
		}
		got = append(got, name)
		data, err := fs.ReadFile(assets.FS, agentFile(name))
		if err != nil {
			t.Fatal(err)
		}
		if _, ps := workflow.ParseAgentDef(name, data); len(ps) != 0 {
			t.Errorf("%s: %v", name, ps)
		}
	}
	for name := range systemAgents {
		if !slices.Contains(got, name) {
			t.Errorf("workflows/agents/%s.md is missing", name)
		}
	}
}

// システムの定義に claude-harness の文字列が無い。
func TestSystemAgentsDoNotMentionClaudeHarness(t *testing.T) {
	for name := range systemAgents {
		data, err := fs.ReadFile(assets.FS, agentFile(name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "claude-harness") {
			t.Errorf("%s mentions claude-harness", agentFile(name))
		}
	}
}

// システムの定義の frontmatter に skills の鍵が無く、tools に Skill が無い。渡さない鍵（UnusedKeys）も無い。
func TestSystemAgentsHaveNoSkills(t *testing.T) {
	for name := range systemAgents {
		data, err := fs.ReadFile(assets.FS, agentFile(name))
		if err != nil {
			t.Fatal(err)
		}
		def, ps := workflow.ParseAgentDef(name, data)
		if len(ps) != 0 {
			t.Fatalf("%s: %v", name, ps)
		}
		if slices.Contains(def.UnusedKeys, "skills") {
			t.Errorf("%s has a skills key in its frontmatter", name)
		}
		if len(def.UnusedKeys) != 0 {
			t.Errorf("%s has frontmatter keys that are not passed: %v", name, def.UnusedKeys)
		}
		if slices.Contains(def.Tools, "Skill") || slices.Contains(def.DisallowedTools, "Skill") {
			t.Errorf("%s lists Skill in its tools: %v", name, def.Tools)
		}
	}
}

// model・effort・tools は写した元のまま（Skill を除く）。
func TestSystemAgentsKeepSourceSettings(t *testing.T) {
	for name, want := range systemAgents {
		data, err := fs.ReadFile(assets.FS, agentFile(name))
		if err != nil {
			t.Fatal(err)
		}
		def, ps := workflow.ParseAgentDef(name, data)
		if len(ps) != 0 {
			t.Fatalf("%s: %v", name, ps)
		}
		if !reflect.DeepEqual(def.Tools, want.tools) || def.Model != want.model || def.Effort != want.effort {
			t.Errorf("%s: tools=%v model=%q effort=%q, want tools=%v model=%q effort=%q", name, def.Tools, def.Model, def.Effort, want.tools, want.model, want.effort)
		}
		if def.Description == "" || strings.TrimSpace(def.Prompt) == "" {
			t.Errorf("%s: description or body is empty", name)
		}
	}
}

// システムの定義の全部から作る --agents の値は、1 つの引数に渡せる長さに収まる。
func TestSystemAgentsFitInOneAgentsArgument(t *testing.T) {
	var defs []workflow.AgentDef
	for name := range systemAgents {
		data, err := fs.ReadFile(assets.FS, agentFile(name))
		if err != nil {
			t.Fatal(err)
		}
		def, _ := workflow.ParseAgentDef(name, data)
		defs = append(defs, def)
	}
	v, err := workflow.BuildAgentsJSON(defs)
	if err != nil {
		t.Fatal(err)
	}
	if workflow.AgentsArgTooLong(v) {
		t.Fatalf("the --agents value of all %d definitions is %d bytes (limit %d)", len(defs), len(v), workflow.AgentsArgMaxLen)
	}
}
