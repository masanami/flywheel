package flow

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

const mentionPrompt = "確かめる。@code-reviewer と @design-reviewer と @ws-only を呼ぶ。もう一度 @code-reviewer。\n\n```\n@fenced\n```\n"

func agentDef(name, description, body string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n" + body
}

// agentsOf は、ステップの起動の引数の --agents の値を読む（無ければ nil）。
func agentsOf(t *testing.T, argv []string) map[string]struct{ Description, Prompt string } {
	t.Helper()
	i := slices.Index(argv, "--agents")
	if i < 0 || i+1 >= len(argv) {
		return nil
	}
	var m map[string]struct{ Description, Prompt string }
	if err := json.Unmarshal([]byte(argv[i+1]), &m); err != nil {
		t.Fatalf("--agents is not a JSON object: %v\n%s", err, argv[i+1])
	}
	return m
}

// systemAgentBody はシステムの定義の本文（frontmatter を除いたもの）。
func systemAgentBody(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(assets.FS, "workflows/agents/"+name+".md")
	if err != nil {
		t.Fatal(err)
	}
	def, problems := workflow.ParseAgentDef(name, b)
	if len(problems) > 0 {
		t.Fatalf("system agent %s: %v", name, problems)
	}
	return def.Prompt
}

// runAgentFlow は name のフローを始め、2 つ目のステップ（again）まで進めて、その起動の引数を返す。
func (f *fixture) runAgentFlow(name string, between func()) (id string, again []string) {
	f.t.Helper()
	f.respond(1, syncResolved(0.2))
	f.respond(2, syncResolved(0.3))
	d, errOut, code := f.startFlow(name)
	if code != ExitOK || d.RunID == nil {
		f.t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
	}
	id = *d.RunID
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	if between != nil {
		between()
	}
	f.resumeGo(id)
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)
	return id, f.claudeArgvForStep(id, "again")
}

// ファイルの形: 共有の agents/ の定義が、システムの同じ名前の定義に優先する（差し替え）／共有に無い名前はシステムの定義が渡る／
// システムに無い名前も共有に置けば渡る。--agents の鍵は指示文の @名前 のうち定義のあるもの（同じ名前を 2 回書いても 1 つ。フェンスの中は拾わない）。
// 定義は実行のフォルダの写しに入り、実行を始めた後にワークスペースの定義を書き換えても、続きに渡るのは始めたときの中身。
func TestFileLayoutAgentsResolution(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"), mentionPrompt, 0o644)
	shared := filepath.Join(FlowsDir(f.ws), "agents")
	writeFile(t, filepath.Join(shared, "code-reviewer.md"), agentDef("code-reviewer", "ws reviewer", "WS-REVIEWER-BODY\n"), 0o644)
	writeFile(t, filepath.Join(shared, "ws-only.md"), agentDef("ws-only", "ws only", "WS-ONLY-BODY\n"), 0o644)
	writeFile(t, filepath.Join(shared, "fenced.md"), agentDef("fenced", "never called", "x\n"), 0o644)

	id, again := f.runAgentFlow("hello", func() {
		// 実行を始めた後の書き換えは、その実行に効かない。
		writeFile(t, filepath.Join(shared, "code-reviewer.md"), agentDef("code-reviewer", "CHANGED", "CHANGED-BODY\n"), 0o644)
		if err := os.Remove(filepath.Join(shared, "ws-only.md")); err != nil {
			t.Fatal(err)
		}
	})
	got := agentsOf(t, again)
	if len(got) != 3 {
		t.Fatalf("--agents keys = %v, want code-reviewer, design-reviewer, ws-only", got)
	}
	if g := got["code-reviewer"]; g.Description != "ws reviewer" || g.Prompt != "WS-REVIEWER-BODY\n" {
		t.Errorf("code-reviewer = %+v, want the workspace definition from the start of the run", g)
	}
	if g := got["design-reviewer"]; g.Prompt != systemAgentBody(t, "design-reviewer") {
		t.Errorf("design-reviewer must be the system definition: %+v", g)
	}
	if g := got["ws-only"]; g.Prompt != "WS-ONLY-BODY\n" {
		t.Errorf("ws-only = %+v", g)
	}
	// greet（@名前 を持たない）には --agents が無い。
	if a := f.claudeArgvForStep(id, "greet"); slices.Contains(a, "--agents") {
		t.Errorf("greet got --agents: %v", a)
	}
	copyDir := filepath.Join(runsDir(f.ws), id, runstate.DefinitionDir, "agents")
	for _, n := range []string{"code-reviewer.md", "design-reviewer.md", "ws-only.md"} {
		if _, err := os.Stat(filepath.Join(copyDir, n)); err != nil {
			t.Errorf("the copy lacks %s: %v", n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(copyDir, "fenced.md")); err == nil {
		t.Error("a definition no step points at was copied")
	}
}

// フォルダーの形: <フロー>/agents/ の定義だけを使い、無い名前は、システムに同じ名前があっても渡らない。共有の agents/ も見ない。
func TestFolderLayoutAgentsResolution(t *testing.T) {
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	writeFile(t, filepath.Join(dir, "prompts", "hello.md"), mentionPrompt, 0o644)
	writeFile(t, filepath.Join(dir, "agents", "code-reviewer.md"), agentDef("code-reviewer", "folder reviewer", "FOLDER-BODY\n"), 0o644)
	writeFile(t, filepath.Join(FlowsDir(f.ws), "agents", "ws-only.md"), agentDef("ws-only", "shared", "SHARED\n"), 0o644)

	_, again := f.runAgentFlow("tom-standard", nil)
	got := agentsOf(t, again)
	if len(got) != 1 || got["code-reviewer"].Prompt != "FOLDER-BODY\n" {
		t.Fatalf("--agents = %v, want only the folder's code-reviewer (no fall back to the system or the shared agents/)", got)
	}
}

// 定義の探し方: ファイルの形は共有を先に（無ければシステム）、フォルダーの形はフォルダーだけ。
func TestLocateAgentOrder(t *testing.T) {
	root := t.TempDir()
	builtin, shared, folder := filepath.Join(root, "builtin"), filepath.Join(root, "shared"), filepath.Join(root, "folder")
	for dir, bodies := range map[string]map[string]string{
		builtin: {"a": "builtin-a", "b": "builtin-b"},
		shared:  {"a": "shared-a", "c": "shared-c"},
		folder:  {"a": "folder-a"},
	} {
		for n, b := range bodies {
			writeFile(t, filepath.Join(dir, "agents", n+".md"), b, 0o644)
		}
	}
	read := func(layout, base, name string) string {
		l := locateAgent(layout, base, builtin, name)
		if l.problem != nil {
			t.Fatalf("%s %s: %v", layout, name, l.problem)
		}
		return string(l.data)
	}
	for _, c := range []struct{ layout, base, name, want string }{
		{layoutFile, shared, "a", "shared-a"},
		{layoutFile, shared, "b", "builtin-b"},
		{layoutFile, shared, "c", "shared-c"},
		{layoutFile, shared, "none", ""},
		{layoutFolder, folder, "a", "folder-a"},
		{layoutFolder, folder, "b", ""},
		{layoutFolder, folder, "c", ""},
	} {
		if got := read(c.layout, c.base, c.name); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.layout, c.name, got, c.want)
		}
	}
	// 置けないもの（シンボリックリンク）があれば、システムへ落ちず、問題として返す。
	if err := os.Symlink(filepath.Join(builtin, "agents", "b.md"), filepath.Join(shared, "agents", "b.md")); err != nil {
		t.Fatal(err)
	}
	if l := locateAgent(layoutFile, shared, builtin, "b"); l.problem == nil || l.file != "" {
		t.Errorf("a symlink definition = %+v, want a problem and no fall back", l)
	}
}

// いまの組み込みのフロー（ticket・ticket-light・派生・reflect・spec-draft と派生）の指示文には、拾う @名前 が無い
// （起動の引数に --agents が付かない）。
func TestCurrentBuiltinFlowsPickNoMentions(t *testing.T) {
	f := newFixture(t, "5.3.0")
	env, _, _ := f.env()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"ticket", "ticket-codex", "ticket-codex-claude-review", "ticket-light", "ticket-light-codex", "ticket-light-codex-claude-review",
		"merge-to-default", "merge-to-default-codex", "spec-draft", "spec-draft-codex",
	} {
		d, err := resolveDefinition(f.ws, name, layout.WorkflowDir, filepath.Join(f.plugin, "scripts"), t.TempDir())
		if err != nil || !d.ok() {
			t.Fatalf("%s: %v %+v", name, err, d)
		}
		for _, s := range d.WF.Steps {
			if len(s.Mentions) != 0 {
				t.Errorf("%s step %s picks %v", name, s.ID, s.Mentions)
			}
		}
	}
}

// 共有の agents/ がシンボリックリンクだと、ファイルの形の定義の検査は誤り（置き場のパスとシンボリックリンクである旨）で通らず、
// 実行の開始は失敗して実行を作らない。
func TestSharedAgentsDirSymlinkIsRejected(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	outside := filepath.Join(t.TempDir(), "agents")
	writeFile(t, filepath.Join(outside, "code-reviewer.md"), agentDef("code-reviewer", "d", "b\n"), 0o644)
	link := filepath.Join(FlowsDir(f.ws), "agents")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	code, doc := f.checkJSON("hello")
	if code == ExitOK || len(doc.Definitions) != 1 || doc.Definitions[0].OK {
		t.Fatalf("check exit %d doc %+v, want a failure", code, doc)
	}
	if !hasProblem(doc.Definitions[0], link, "シンボリックリンク") {
		t.Errorf("problems = %+v, want the shared agents/ path and the symlink", doc.Definitions[0].Problems)
	}
	f.assertNotStarted("hello", link, "シンボリックリンク")
}

// 共有の agents/ がディレクトリでないときも誤り。
func TestSharedAgentsMustBeADirectory(t *testing.T) {
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	p := filepath.Join(FlowsDir(f.ws), "agents")
	writeFile(t, p, "x", 0o644)
	if d := f.checkName("hello"); d.OK || !hasProblem(d, p, "ディレクトリでない") {
		t.Errorf("check = %+v", d)
	}
}

// 壊れた定義（普通のファイルでない・name の食い違い）を理由に実行の開始は止まらない。その定義を指さないステップは起動し、
// 指すステップは起動せずに step_error になり、理由に定義の名前と当たった条件が載る。
func TestBrokenAgentDefinitionStopsOnlyTheStepAtStepTime(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, shared string)
		want  []string
	}{
		{"symlink", func(t *testing.T, shared string) {
			target := filepath.Join(t.TempDir(), "code-reviewer.md")
			writeFile(t, target, agentDef("code-reviewer", "d", "b\n"), 0o644)
			if err := os.Symlink(target, filepath.Join(shared, "code-reviewer.md")); err != nil {
				t.Fatal(err)
			}
		}, []string{"code-reviewer", "シンボリックリンク"}},
		{"directory", func(t *testing.T, shared string) {
			if err := os.MkdirAll(filepath.Join(shared, "code-reviewer.md"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, []string{"code-reviewer", "通常のファイルでない"}},
		{"name mismatch", func(t *testing.T, shared string) {
			writeFile(t, filepath.Join(shared, "code-reviewer.md"), agentDef("other", "d", "b\n"), 0o644)
		}, []string{"code-reviewer", "must equal the file name"}},
		{"no description", func(t *testing.T, shared string) {
			writeFile(t, filepath.Join(shared, "code-reviewer.md"), "---\nname: code-reviewer\n---\nb\n", 0o644)
		}, []string{"code-reviewer", "description"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			f.placeFlow("hello", "hello")
			writeFile(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"), "@code-reviewer を呼ぶ。\n", 0o644)
			shared := filepath.Join(FlowsDir(f.ws), "agents")
			if err := os.MkdirAll(shared, 0o755); err != nil {
				t.Fatal(err)
			}
			c.setup(t, shared)
			f.respond(1, syncResolved(0.2))
			f.respond(2, syncResolved(0.3))
			d, errOut, code := f.startFlow("hello")
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start exit %d (%+v)\n%s; a broken definition must not stop the start", code, d, errOut)
			}
			id := *d.RunID
			f.waitState(id, "waiting")
			f.waitRunnerExit(id)
			f.resumeGo(id)
			f.waitState(id, "failed")
			f.waitRunnerExit(id)
			x := f.load(id).Unit("main").Rounds
			var again *runstate.StepExecution
			for _, r := range x {
				for i := range r.Steps {
					if r.Steps[i].Step == "again" {
						again = r.Steps[i]
					}
				}
			}
			if again == nil || again.Outcome != "step_error" {
				t.Fatalf("again = %+v, want step_error", again)
			}
			for _, w := range c.want {
				if !strings.Contains(again.Error, w) {
					t.Errorf("error %q lacks %q", again.Error, w)
				}
			}
			if n := f.claudeCalls(); n != 1 {
				t.Errorf("claude was called %d times, want 1 (only greet)", n)
			}
		})
	}
}
