package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// agentFixture は、@名前 を持つ指示文と定義の写し（agents/）を持つ試験用の定義のディレクトリ。
type agentFixture struct {
	dir string
}

func newAgentFixture(t *testing.T, yaml string, prompts, agents map[string]string) *agentFixture {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	impl, err := os.ReadFile(testdata(t, "workflows", "schemas", "impl.json"))
	if err != nil {
		t.Fatal(err)
	}
	write("schemas/impl.json", string(impl))
	write("agents.yaml", yaml)
	for name, body := range prompts {
		write("prompts/"+name, body)
	}
	for name, body := range agents {
		write("agents/"+name, body)
	}
	return &agentFixture{dir: dir}
}

// run は定義を始めて、最初のゲートか終端まで進める。
func (x *agentFixture) run(t *testing.T) (*runstate.State, *Engine, *strings.Builder) {
	t.Helper()
	scripts := testdata(t, "scripts")
	wf, err := workflow.LoadAndValidate(filepath.Join(x.dir, "agents.yaml"), workflow.Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	e, err := Start(StartParams{RunsDir: t.TempDir(), WF: wf, Inputs: map[string]json.RawMessage{}, ScriptsDir: scripts, WorkflowDir: x.dir, Cwd: t.TempDir(), Origin: "test"})
	if err != nil {
		t.Fatal(err)
	}
	warn := &strings.Builder{}
	e.ClaudeBin = testdata(t, "scripts", "fake-claude.sh")
	e.KillGrace, e.PollInterval = time.Second, 20*time.Millisecond
	e.Warn = warn
	t.Setenv("FAKE_CLAUDE_EVENTS", filepath.Join(e.Run.Dir, runstate.EventsFile))
	st, err := e.Loop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st, e, warn
}

const reviewerDef = `---
name: code-reviewer
description: reviews code
tools: Read, Grep
disallowedTools: Edit,Write
model: opus
effort: high
skills: [foo]
---
本文の 1 行目
`

const twoStepYAML = `schema: harness.workflow/v1
id: agents
limits:
  budget_usd: 10
steps:
  implement:
    kind: llm
    agent: claude-harness:feature-implementer
    prompt: prompts/implement.md
    session: new
    output: schemas/impl.json
    budget_usd: 2
    on:
      pass: fix
      failure: { fail: implement_failed }
  fix:
    kind: llm
    prompt: prompts/fix.md
    session: continue:implement
    output: schemas/impl.json
    budget_usd: 2
    on:
      pass: { done: ok }
      failure: { fail: fix_failed }
`

func indexOf(argv []string, a string) int {
	for i, x := range argv {
		if x == a {
			return i
		}
	}
	return -1
}

// 定義のある @名前 から --agents が付き、鍵は拾った名前（同じ名前を 2 回書いても 1 つ・フェンスの中は拾わない）、値の欄は定義から作る。
// 定義の無い @名前 は鍵に入れず、起動して標準エラーに知らせを 1 行出す。agent: と同じステップに両方付く。
func TestAgentsArgIsBuiltFromTheDefinitionCopy(t *testing.T) {
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	x := newAgentFixture(t, twoStepYAML, map[string]string{
		"implement.md": "実装する。@code-reviewer を呼ぶ。もう一度 @code-reviewer と @ghost を呼ぶ。\n\n```\n@fenced\n```\n",
		"fix.md":       "直す。呼ぶ役は無い。\n",
	}, map[string]string{"code-reviewer.md": reviewerDef, "fenced.md": "---\nname: fenced\ndescription: d\n---\nb\n"})
	st, _, warn := x.run(t)
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	argv := f.argv(1)
	v, ok := flag(argv, "--agents")
	if !ok {
		t.Fatalf("no --agents in %v", argv)
	}
	var m map[string]map[string]any
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		t.Fatalf("--agents is not a JSON object: %v\n%s", err, v)
	}
	if len(m) != 1 || m["code-reviewer"] == nil {
		t.Fatalf("--agents keys = %v, want only code-reviewer", m)
	}
	got := m["code-reviewer"]
	if got["description"] != "reviews code" || got["prompt"] != "本文の 1 行目\n" || got["model"] != "opus" || got["effort"] != "high" {
		t.Fatalf("entry = %v", got)
	}
	if tools, _ := json.Marshal(got["tools"]); string(tools) != `["Read","Grep"]` {
		t.Fatalf("tools = %s", tools)
	}
	if dt, _ := json.Marshal(got["disallowedTools"]); string(dt) != `["Edit","Write"]` {
		t.Fatalf("disallowedTools = %s", dt)
	}
	if _, ok := got["skills"]; ok {
		t.Fatal("skills must not be passed")
	}
	if a, ok := flag(argv, "--agent"); !ok || a != "claude-harness:feature-implementer" {
		t.Fatalf("--agent = %q; it must stay next to --agents", a)
	}
	if indexOf(argv, "--agents") < indexOf(argv, "--session-id") {
		t.Fatalf("--agents must come after --session-id: %v", argv)
	}
	if !strings.Contains(warn.String(), "harness: warning: step implement: @ghost has no agent definition") || strings.Count(warn.String(), "\n") != 1 {
		t.Fatalf("warning = %q, want exactly one line naming the step and @ghost", warn.String())
	}
	// 指示文は @名前 のまま claude へ渡る。
	if !strings.Contains(f.file(1, "stdin"), "@code-reviewer を呼ぶ") {
		t.Fatalf("the prompt lost the @name:\n%s", f.file(1, "stdin"))
	}
	// @名前 の無いステップ（--resume の続き）には --agents を付けない。
	if _, ok := flag(f.argv(2), "--agents"); ok {
		t.Fatalf("a step without @name got --agents: %v", f.argv(2))
	}
	if _, ok := flag(f.argv(2), "--resume"); !ok {
		t.Fatalf("the second step must continue the session: %v", f.argv(2))
	}
}

const continueYAML = `schema: harness.workflow/v1
id: agents
limits:
  budget_usd: 10
steps:
  implement:
    kind: llm
    prompt: prompts/implement.md
    output: schemas/impl.json
    budget_usd: 2
    on:
      pass: fix
      failure: { fail: implement_failed }
  fix:
    kind: llm
    prompt: prompts/implement.md
    session: continue:implement
    output: schemas/impl.json
    budget_usd: 2
    on:
      pass: { done: ok }
      failure: { fail: fix_failed }
`

// session: continue:<段> の --resume にも、新しい会話と同じ作り方の --agents が付く。
func TestAgentsArgIsPassedOnContinue(t *testing.T) {
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	x := newAgentFixture(t, continueYAML, map[string]string{"implement.md": "@code-reviewer を呼ぶ。\n"}, map[string]string{"code-reviewer.md": reviewerDef})
	st, _, _ := x.run(t)
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	if _, ok := flag(f.argv(2), "--resume"); !ok {
		t.Fatalf("the second launch did not resume: %v", f.argv(2))
	}
	a1, _ := flag(f.argv(1), "--agents")
	a2, ok := flag(f.argv(2), "--agents")
	if !ok || a1 != a2 || a1 == "" {
		t.Fatalf("--agents differs between the new session and the continued one:\n%s\n%s", a1, a2)
	}
}

const budgetYAML = `schema: harness.workflow/v1
id: agents
limits:
  budget_usd: 5
steps:
  implement:
    kind: llm
    prompt: prompts/implement.md
    output: schemas/impl.json
    budget_usd: 2
    on:
      pass: { done: ok }
      failure: { fail: implement_failed }
`

// 上限を上げて続ける実行（--resume）にも --agents が付き、値は最初の起動と同じ。
func TestAgentsArgIsPassedWhenRaisingTheBudget(t *testing.T) {
	f := newFake(t)
	f.respond(1, 1, overBudget(2.56))
	f.respond(2, 0, claudeResult("pass", 3.5))
	x := newAgentFixture(t, budgetYAML, map[string]string{"implement.md": "@code-reviewer を呼ぶ。\n"}, map[string]string{"code-reviewer.md": reviewerDef})
	st, e, _ := x.run(t)
	budgetGate(t, st)
	st = mustResolve(t, e, raise("2.2"))
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	if _, ok := flag(f.argv(2), "--resume"); !ok {
		t.Fatalf("not a resume: %v", f.argv(2))
	}
	a1, _ := flag(f.argv(1), "--agents")
	if a1 == "" {
		t.Fatal("the first launch had no --agents")
	}
	if a2, _ := flag(f.argv(2), "--agents"); a2 != a1 {
		t.Fatalf("--agents differs:\n%s\n%s", a1, a2)
	}
}

const timeoutYAML = `schema: harness.workflow/v1
id: agents
limits:
  budget_usd: 10
  step_continue: 1
steps:
  implement:
    kind: llm
    prompt: prompts/implement.md
    output: schemas/impl.json
    budget_usd: 2
    timeout: 5s
    on:
      pass: { done: ok }
      failure: { fail: implement_failed }
      step_timeout: { gate: implement-stalled }
  implement-stalled:
    kind: gate
    type: input
    decider: any
    requested_action: continue か abort
    inputs: [continue, abort]
    on:
      continue: { goto: implement, limit: step_continue, exhausted: { fail: implement_timeout } }
      abort: { fail: implement_timeout }
`

// 時間切れの後の待ちから同じステップへ戻った続き（--resume）にも --agents が付く。
func TestAgentsArgIsPassedAfterATimeout(t *testing.T) {
	f := newFake(t)
	if err := os.WriteFile(filepath.Join(f.dir, "responses", "1.sleep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.respond(2, 0, claudeResult("pass", 0.5))
	x := newAgentFixture(t, timeoutYAML, map[string]string{"implement.md": "@code-reviewer を呼ぶ。\n"}, map[string]string{"code-reviewer.md": reviewerDef})
	st, e, _ := x.run(t)
	if u := st.Unit(MainUnit); u.Gate == nil {
		t.Fatalf("status = %s (%s); want a wait", st.Status, st.Reason)
	}
	st = mustResolve(t, e, Resolution{Input: "continue", HasInput: true})
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	if _, ok := flag(f.argv(2), "--resume"); !ok {
		t.Fatalf("not a resume: %v", f.argv(2))
	}
	a1, _ := flag(f.argv(1), "--agents")
	if a1 == "" {
		t.Fatal("the first launch had no --agents")
	}
	if a2, _ := flag(f.argv(2), "--agents"); a2 != a1 {
		t.Fatalf("--agents differs:\n%s\n%s", a1, a2)
	}
}

const codexYAML = `schema: harness.workflow/v1
id: agents
limits:
  budget_usd: 10
steps:
  implement:
    kind: llm
    engine: codex
    prompt: prompts/implement.md
    output: schemas/impl.json
    budget_usd: 2
    on:
      pass: { done: ok }
      failure: { fail: implement_failed }
`

// Codex を主体にするステップの指示文の @名前 は拾わない（Step.Mentions が空）。
func TestCodexStepDoesNotPickMentions(t *testing.T) {
	x := newAgentFixture(t, codexYAML, map[string]string{"implement.md": "@code-reviewer を呼ぶ。\n"}, map[string]string{"code-reviewer.md": reviewerDef})
	wf, err := workflow.LoadAndValidate(filepath.Join(x.dir, "agents.yaml"), workflow.Options{ScriptsDir: testdata(t, "scripts")})
	if err != nil {
		t.Fatal(err)
	}
	if got := wf.Step("implement").Mentions; len(got) != 0 {
		t.Fatalf("Mentions = %v, want none for a Codex step", got)
	}
}

// 渡す定義が壊れている・写しを読めない・長すぎるときは、起動せずに step_error にし、理由に名前と条件を書く。
// その定義を指さないステップは、同じ実行の中でいつもどおり起動する。
func TestBrokenDefinitionStopsOnlyTheStepThatPointsAtIt(t *testing.T) {
	long := "---\nname: code-reviewer\ndescription: long\n---\n" + strings.Repeat("あ", workflow.AgentsArgMaxLen/3+1)
	cases := []struct {
		name   string
		setup  func(t *testing.T, dir string)
		agents map[string]string
		want   []string
	}{
		{"yaml", nil, map[string]string{"code-reviewer.md": "---\nname: [broken\n---\nbody\n"}, []string{"code-reviewer", "YAML"}},
		{"unclosed", nil, map[string]string{"code-reviewer.md": "---\nname: code-reviewer\n"}, []string{"code-reviewer", "frontmatter"}},
		{"name", nil, map[string]string{"code-reviewer.md": "---\nname: other\ndescription: d\n---\nbody\n"}, []string{"code-reviewer", "must equal the file name"}},
		{"description missing", nil, map[string]string{"code-reviewer.md": "---\nname: code-reviewer\n---\nbody\n"}, []string{"code-reviewer", "description"}},
		{"description empty", nil, map[string]string{"code-reviewer.md": "---\nname: code-reviewer\ndescription: \"  \"\n---\nbody\n"}, []string{"code-reviewer", "description"}},
		{"irregular", nil, map[string]string{"code-reviewer.md.irregular": "agent definition \"code-reviewer\": cannot be used (/ws/agents/code-reviewer.md: シンボリックリンクは置けない)\n"}, []string{"code-reviewer", "cannot be used"}},
		{"unreadable copy", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, "agents", "code-reviewer.md"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, nil, []string{"code-reviewer", "cannot read the copy"}},
		{"too long", nil, map[string]string{"code-reviewer.md": long}, []string{"code-reviewer", "131072", "bytes"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			f.respond(0, 0, claudeResult("pass", 0.1))
			x := newAgentFixture(t, twoStepYAML, map[string]string{
				"implement.md": "@code-reviewer を呼ぶ。\n",
				"fix.md":       "呼ぶ役は無い。\n",
			}, c.agents)
			if c.setup != nil {
				c.setup(t, x.dir)
			}
			st, _, _ := x.run(t)
			first := st.Unit(MainUnit).Rounds[0].Steps[0]
			if first.Outcome != "step_error" {
				t.Fatalf("outcome = %q (error %q), want step_error", first.Outcome, first.Error)
			}
			for _, w := range c.want {
				if !strings.Contains(first.Error, w) {
					t.Fatalf("error %q lacks %q", first.Error, w)
				}
			}
			if n := f.calls(); n != 0 {
				t.Fatalf("claude was launched %d times for a step with an unusable definition", n)
			}
			if first.SessionID != "" || first.Resume {
				t.Fatalf("a step that did not launch must not record a session: %+v", first)
			}
		})
	}

	t.Run("steps that do not point at it still launch", func(t *testing.T) {
		f := newFake(t)
		f.respond(0, 0, claudeResult("pass", 0.1))
		x := newAgentFixture(t, continueYAML, map[string]string{"implement.md": "呼ぶ役は無い。\n"}, map[string]string{"code-reviewer.md": "---\nname: [broken\n---\n"})
		st, _, _ := x.run(t)
		if st.Status != runstate.StatusSucceeded {
			t.Fatalf("status = %s (%s)", st.Status, st.Reason)
		}
		if _, ok := flag(f.argv(1), "--agents"); ok {
			t.Fatal("a step with no @name got --agents")
		}
	})
}

// 組み込みのフロー（システムの定義）の実行は、cwd 側のワークスペースに同じ名前の定義があっても、定義のディレクトリ（システムの資材）の
// agents/ の定義を渡す。
func TestBuiltinRunPassesTheSystemDefinitionNotTheWorkspaceOne(t *testing.T) {
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	x := newAgentFixture(t, budgetYAML, map[string]string{"implement.md": "@code-reviewer を呼ぶ。\n"},
		map[string]string{"code-reviewer.md": strings.Replace(reviewerDef, "reviews code", "SYSTEM", 1)})
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".flywheel", "flows", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "flows", "agents", "code-reviewer.md"),
		[]byte(strings.Replace(reviewerDef, "reviews code", "WORKSPACE", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	scripts := testdata(t, "scripts")
	wf, err := workflow.LoadAndValidate(filepath.Join(x.dir, "agents.yaml"), workflow.Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	e, err := Start(StartParams{RunsDir: t.TempDir(), WF: wf, Inputs: map[string]json.RawMessage{}, ScriptsDir: scripts, WorkflowDir: x.dir, Cwd: ws, Origin: "test", Embedded: true})
	if err != nil {
		t.Fatal(err)
	}
	e.ClaudeBin = testdata(t, "scripts", "fake-claude.sh")
	e.Workspace = ws
	e.Warn = &strings.Builder{}
	if st, err := e.Loop(context.Background()); err != nil || st.Status != runstate.StatusSucceeded {
		t.Fatalf("loop: %v %+v", err, st)
	}
	v, _ := flag(f.argv(1), "--agents")
	if !strings.Contains(v, `"description":"SYSTEM"`) || strings.Contains(v, "WORKSPACE") {
		t.Fatalf("--agents = %s, want the system definition", v)
	}
}

const twoMentionYAML = `schema: harness.workflow/v1
id: agents
limits:
  budget_usd: 10
steps:
  implement:
    kind: llm
    prompt: prompts/implement.md
    output: schemas/impl.json
    budget_usd: 2
    on:
      pass: fix
      failure: { fail: implement_failed }
  fix:
    kind: llm
    prompt: prompts/fix.md
    output: schemas/impl.json
    budget_usd: 2
    on:
      pass: { done: ok }
      failure: { fail: fix_failed }
`

// 壊れた定義が agents/ に並んでいても、有効な定義だけを指すステップは起動して --agents が付く（壊れたほうを指すステップだけが止まる）。
func TestStepPointingOnlyAtValidDefinitionLaunchesBesideABrokenOne(t *testing.T) {
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	x := newAgentFixture(t, twoMentionYAML, map[string]string{
		"implement.md": "@code-reviewer を呼ぶ。\n",
		"fix.md":       "@broken を呼ぶ。\n",
	}, map[string]string{"code-reviewer.md": reviewerDef, "broken.md": "---\nname: [broken\n---\n"})
	st, _, _ := x.run(t)
	steps := st.Unit(MainUnit).Rounds[0].Steps
	if steps[0].Outcome != "pass" {
		t.Fatalf("implement = %+v, want it to launch", steps[0])
	}
	if v, ok := flag(f.argv(1), "--agents"); !ok || !strings.Contains(v, `"code-reviewer"`) || strings.Contains(v, "broken") {
		t.Fatalf("--agents = %q", v)
	}
	if len(steps) < 2 || steps[1].Outcome != "step_error" || !strings.Contains(steps[1].Error, "broken") {
		t.Fatalf("fix = %+v, want step_error naming broken", steps)
	}
	if f.calls() != 1 {
		t.Fatalf("claude calls = %d, want 1", f.calls())
	}
}
