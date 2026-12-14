package flow

// 複製の口（flywheel flow copy）の試験。元の定義と指示文はシステムの資材か手で置いたものを使い、できたフォルダーは
// ファイルの中身と、公開の口（flow check・flow list・flow show・実行の記録）で確かめる。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// builtinTicketFlows はシステムの ticket 系の 6 つ。
var builtinTicketFlows = []string{"ticket", "ticket-light", "ticket-codex", "ticket-codex-claude-review", "ticket-light-codex", "ticket-light-codex-claude-review"}

func (f *fixture) copyWith(o CopyOptions, set ...func(*Env)) (stdout, stderr string, code int) {
	f.t.Helper()
	env, out, errb := f.env()
	for _, s := range set {
		s(&env)
	}
	code = Copy(env, o)
	return out.String(), errb.String(), code
}

// copyFlow は source を複製して（name が空なら名前は任せる）、できたフォルダーを返す。
func (f *fixture) copyFlow(source, name string) string {
	f.t.Helper()
	o := CopyOptions{Source: source}
	if name != "" {
		o.Name = &name
	}
	out, errOut, code := f.copyWith(o)
	if code != ExitOK {
		f.t.Fatalf("flow copy %s: exit %d\n%s", source, code, errOut)
	}
	return strings.TrimSuffix(out, "\n")
}

// assertNothingCopied は、置き場の中身が before のままで、作りかけのフォルダーがどこにも残っていないことを確かめる。
func (f *fixture) assertNothingCopied(before map[string]string) {
	f.t.Helper()
	if after := f.flowsSnapshot(); !reflect.DeepEqual(before, after) {
		f.t.Errorf("%s changed:\nbefore %v\nafter  %v", FlowsDir(f.ws), keysOfStrings(before), keysOfStrings(after))
	}
	if m, _ := filepath.Glob(filepath.Join(f.ws, ".flywheel", "flow", ".copy-*")); len(m) != 0 {
		f.t.Errorf("staging left behind: %v", m)
	}
}

// flowsSnapshot は置き場の下のすべての状態（置き場が無ければ空）。
func (f *fixture) flowsSnapshot() map[string]string {
	f.t.Helper()
	if _, err := os.Lstat(FlowsDir(f.ws)); errors.Is(err, os.ErrNotExist) {
		return map[string]string{}
	}
	return snapshot(f.t, FlowsDir(f.ws))
}

func keysOfStrings(m map[string]string) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// filesUnder は dir の下の通常のファイルの、dir からの相対パス → 中身。dir が無ければ空。
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}

// builtinPrompts はシステムの定義 name の llm のステップが指す指示文（相対パス → 埋め込んだ中身）。
func builtinPrompts(t *testing.T, name string) map[string]string {
	t.Helper()
	wf, err := workflow.Parse(name+".yaml", []byte(embeddedText(t, name+".yaml")))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range wf.Steps {
		if s.Prompt != "" {
			out[s.Prompt] = embeddedText(t, s.Prompt)
		}
	}
	return out
}

// copiedPrompts は複製したフォルダーの prompts/ の中身（キーは定義からの相対パス）。
func copiedPrompts(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for rel, data := range filesUnder(t, filepath.Join(dir, "prompts")) {
		out["prompts/"+rel] = data
	}
	return out
}

func readFlowJSON(t *testing.T, dir string) (displayName string, from map[string]any) {
	t.Helper()
	var doc struct {
		DisplayName string         `json:"display_name"`
		DerivedFrom map[string]any `json:"derived_from"`
	}
	if err := json.Unmarshal([]byte(readText(t, filepath.Join(dir, "flow.json"))), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.DisplayName, doc.DerivedFrom
}

func assertDir(t *testing.T, p string) {
	t.Helper()
	if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
		t.Errorf("%s is not a directory: %v", p, err)
	}
}

func assertFile(t *testing.T, p string) {
	t.Helper()
	if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("%s is not a file: %v", p, err)
	}
}

// AC-2409cbad・AC-2f283ce2・AC-32dc6d68・AC-ff5c49db・AC-97fca8af・AC-08c37eba
func TestFlowCopyCreatesTheFolderAndPrintsItsPath(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	out, errOut, code := f.copyWith(CopyOptions{Source: "ticket"})
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
	dir := filepath.Join(FlowsDir(f.ws), "ticket-copy")
	if out != dir+"\n" || !filepath.IsAbs(dir) {
		t.Errorf("stdout = %q, want the one line %q", out, dir)
	}
	assertFile(t, filepath.Join(dir, "flow.yaml"))
	assertDir(t, filepath.Join(dir, "prompts"))
	assertDir(t, filepath.Join(dir, "agents")) // ticket の implement は agent を持つ
	assertFile(t, filepath.Join(dir, "flow.json"))
	assertDir(t, filepath.Join(dir, "origin"))
	if m, _ := filepath.Glob(filepath.Join(f.ws, ".flywheel", "flow", ".copy-*")); len(m) != 0 {
		t.Errorf("staging left behind: %v", m)
	}
	// 直せるように、写したファイルは所有者が書ける。
	for _, rel := range []string{"flow.yaml", "flow.json", "prompts/ticket-implement.md"} {
		if fi, err := os.Stat(filepath.Join(dir, rel)); err != nil || fi.Mode().Perm()&0o200 == 0 {
			t.Errorf("%s is not writable: %v", rel, err)
		}
	}

	// agent を持つステップが無いフローには agents/ を作らない。
	light := f.copyFlow("ticket-light", "")
	if _, err := os.Lstat(filepath.Join(light, "agents")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("agents/ was made for a flow without agent: %v", err)
	}
}

// AC-e02f874e
func TestFlowCopyRewritesOnlyTheTopLevelID(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copyFlow("ticket", "my-ticket")
	want := strings.Replace(embeddedText(t, "ticket.yaml"), "\nid: ticket\n", "\nid: my-ticket\n", 1)
	if got := readText(t, filepath.Join(dir, "flow.yaml")); got != want {
		t.Errorf("flow.yaml differs from the source other than the id")
	}
	wf, err := workflow.Parse("flow.yaml", []byte(readText(t, filepath.Join(dir, "flow.yaml"))))
	if err != nil || wf.ID != "my-ticket" {
		t.Errorf("id = %v (%v)", wf, err)
	}
}

// AC-e7613128・AC-258903b5・AC-10ad953b・AC-69d91fb8: どのシステムも、指すすべての指示文が同じ相対パス・同じ中身で写り、
// 複製は flow check を通り、flow show の steps は指示文の絶対パス・出どころとサブエージェントの控えの場所を除いて元と同じ。
func TestFlowCopyOfEveryBuiltinBehavesLikeTheSource(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.4.0")
	for _, name := range embeddedNames() {
		t.Run(name, func(t *testing.T) {
			dir := f.copyFlow(name, "")
			if want, got := builtinPrompts(t, name), copiedPrompts(t, dir); !reflect.DeepEqual(want, got) {
				t.Errorf("prompts = %v, want %v with the same bytes", keysOfStrings(got), keysOfStrings(want))
			}
			if d := f.checkName(name + "-copy"); !d.OK {
				t.Errorf("flow check: %+v", d.Problems)
			}
			assertSameSteps(t, f.showFlow(name), f.showFlow(name+"-copy"))
		})
	}
}

// assertSameSteps は 2 つの flow show の steps が、prompt の読んだファイルの絶対パスと出どころを除いて同じことを確かめる。
func assertSameSteps(t *testing.T, source, copied obj) {
	t.Helper()
	strip := func(doc obj) []obj {
		steps := objects(t, doc["steps"])
		if len(steps) == 0 {
			t.Fatalf("no steps in %v", doc["name"])
		}
		for _, s := range steps {
			if p, ok := s["prompt"].(obj); ok {
				delete(p, "file")
				delete(p, "origin")
			}
			// 複製だけが持つ、サブエージェントの控えの場所。
			for _, sub := range objects(t, s["subagents"]) {
				delete(sub, "copy_file")
			}
		}
		return steps
	}
	if a, b := compact(t, strip(source)), compact(t, strip(copied)); a != b {
		t.Errorf("steps differ:\nsource %s\ncopy   %s", a, b)
	}
}

// AC-5e02ba2e・AC-258903b5: ファイルの形の定義の指示文は、共有の置き場から読んでいたものも、システムから読んでいたものも
// 写る。フォルダーの形の定義の指示文は、そのフォルダーから写る。どちらの複製も flow check を通り、steps は元と同じ。
func TestFlowCopyOfAWorkspaceFlowCopiesThePromptsItReads(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello") // greet はシステムの sync-resolve.md、again は共有の置き場の hello.md を読む
	shared := readText(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"))
	dir := f.copyFlow("hello", "")
	want := map[string]string{"prompts/hello.md": shared, "prompts/sync-resolve.md": embeddedText(t, "prompts/sync-resolve.md")}
	if got := copiedPrompts(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("prompts = %v", got)
	}
	if d := f.checkName("hello-copy"); !d.OK {
		t.Errorf("flow check: %+v", d.Problems)
	}
	assertSameSteps(t, f.showFlow("hello"), f.showFlow("hello-copy"))

	folder := f.folderFlow("tom-standard")
	dir = f.copyFlow("tom-standard", "")
	if got, want := copiedPrompts(t, dir), copiedPrompts(t, folder); !reflect.DeepEqual(got, want) {
		t.Errorf("prompts = %v, want %v", got, want)
	}
	if d := f.checkName("tom-standard-copy"); !d.OK {
		t.Errorf("flow check: %+v", d.Problems)
	}
	assertSameSteps(t, f.showFlow("tom-standard"), f.showFlow("tom-standard-copy"))
}

// システムを置き換えるワークスペースの定義がある名前は、その定義を複製する（委譲と同じ探し方）。
func TestFlowCopyTakesTheWorkspaceReplacementOfABuiltin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "ticket")
	dir := f.copyFlow("ticket", "")
	if got := readText(t, filepath.Join(dir, "origin", "flow.yaml")); got != readText(t, filepath.Join(FlowsDir(f.ws), "ticket.yaml")) {
		t.Errorf("the copy is not made from the workspace definition:\n%s", got)
	}
	_, from := readFlowJSON(t, dir)
	if from["source"] != "workspace" || from["layout"] != "file" || from["lineage"] != "ticket" {
		t.Errorf("derived_from = %v", from)
	}
}

// Codex を主にしたワークスペースでは、委譲と同じくシステムの impl-heavy を impl-heavy-codex と読んで複製する。
func TestFlowCopyInACodexWorkspaceResolvesTheNameLikeDelegation(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.4.0")
	codex := func(e *Env) { e.PrimaryEngine = "codex" }
	out, errOut, code := f.copyWith(CopyOptions{Source: "impl-heavy"}, codex)
	if code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
	dir := filepath.Join(FlowsDir(f.ws), "impl-heavy-copy")
	if out != dir+"\n" {
		t.Errorf("stdout = %q", out)
	}
	if _, from := readFlowJSON(t, dir); from["name"] != "impl-heavy-codex" || from["lineage"] != "impl-heavy-codex" {
		t.Errorf("derived_from = %v", from)
	}
	env, _, errb := f.env()
	codex(&env)
	if code := Check(env, CheckOptions{Names: []string{"impl-heavy-copy"}}); code != ExitOK {
		t.Errorf("flow check: exit %d\n%s", code, errb)
	}
}

// AC-6fd78b51
func TestFlowCopyCopiesTheAgentDefinitionOfThePlugin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	want := "---\nname: feature-implementer\ndescription: プラグインの定義\n---\r\n末尾の改行なし"
	writeFile(t, filepath.Join(f.plugin, "agents", "feature-implementer.md"), want, 0o644)
	dir := f.copyFlow("ticket", "")
	if got := filesUnder(t, filepath.Join(dir, "agents")); !reflect.DeepEqual(got, map[string]string{"feature-implementer.md": want}) {
		t.Errorf("agents/ = %v", got)
	}
}

// agentFlow は testdata の hello の greet に agent を持たせたファイルの形の定義を agentic の名前で置く。
func (f *fixture) agentFlow() {
	f.t.Helper()
	path := f.placeFlow("hello", "agentic")
	writeFile(f.t, path, strings.Replace(readText(f.t, path), "  greet:\n    kind: llm\n", "  greet:\n    kind: llm\n    agent: claude-harness:feature-implementer\n", 1), 0o644)
}

var reRunSpecific = regexp.MustCompile(`[0-9]{8}-[0-9]{6}-[0-9a-f]{6}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// startedArgv は name を始めて最初の claude の起動の引数を返す（実行の識別とセッションの識別は伏せる）。
func (f *fixture) startedArgv(name string) []string {
	f.t.Helper()
	n := f.claudeCalls() + 1
	f.respond(n, syncResolved(0.2))
	d, errOut, code := f.startFlow(name)
	if code != ExitOK || d.RunID == nil {
		f.t.Fatalf("start %s: exit %d (%+v)\n%s", name, code, d, errOut)
	}
	f.waitState(*d.RunID, "waiting")
	f.waitRunnerExit(*d.RunID)
	argv := f.claudeArgv(n)
	for i := range argv {
		argv[i] = reRunSpecific.ReplaceAllString(argv[i], "<id>")
	}
	return argv
}

// AC-2ead417d・AC-fb75f1a0: 複製のステップは agents/ に定義があってもプラグインのサブエージェントで起動し、
// agents/ を書き換えても、検査の結果と起動の引数は変わらない。
func TestFlowCopyRunsThePluginAgentWhateverTheCopiedDefinitionSays(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.agentFlow()
	dir := f.copyFlow("agentic", "")
	agent := filepath.Join(dir, "agents", "feature-implementer.md")
	assertFile(t, agent)

	check := f.checkName("agentic-copy")
	before := f.startedArgv("agentic-copy")
	i := slices.Index(before, "--agent")
	if i < 0 || i+1 >= len(before) || before[i+1] != "claude-harness:feature-implementer" {
		t.Fatalf("the step does not start the plugin agent: %v", before)
	}
	if strings.Contains(strings.Join(before, "\n"), dir) {
		t.Errorf("the launch refers to the copied folder: %v", before)
	}

	writeFile(t, agent, "---\nname: feature-implementer\ndescription: 書き換えた\ntools: Read\nmodel: haiku\n---\n別の指示\n", 0o644)
	if got := f.checkName("agentic-copy"); !reflect.DeepEqual(got, check) {
		t.Errorf("check changed: %+v → %+v", check, got)
	}
	if after := f.startedArgv("agentic-copy"); !reflect.DeepEqual(before, after) {
		t.Errorf("launch arguments changed:\nbefore %q\nafter  %q", before, after)
	}
}

// AC-6edae85b
func TestFlowCopyPicksTheFirstFreeName(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	next := func(want string) {
		t.Helper()
		if got := filepath.Base(f.copyFlow("ticket-light", "")); got != want {
			t.Errorf("name = %s, want %s", got, want)
		}
	}
	next("ticket-light-copy")
	next("ticket-light-copy-2")
	f.placeFlow("hello", "ticket-light-copy-3") // ファイルの形
	f.folderFlow("ticket-light-copy-4")         // フォルダーの形
	next("ticket-light-copy-5")
	// flow.yaml の無いフォルダーも上書きしない。
	if err := os.MkdirAll(filepath.Join(FlowsDir(f.ws), "ticket-light-copy-6"), 0o755); err != nil {
		t.Fatal(err)
	}
	next("ticket-light-copy-7")
}

// AC-c6bc37a8
func TestFlowCopyPicksTheFirstFreeDisplayName(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	next := func(source, want string) {
		t.Helper()
		dir := f.copyFlow(source, "")
		if got, _ := readFlowJSON(t, dir); got != want {
			t.Errorf("display_name = %q, want %q", got, want)
		}
		if got := listed(t, f.listFlows(), filepath.Base(dir))["display_name"]; got != want {
			t.Errorf("flow list display_name = %q, want %q", got, want)
		}
	}
	next("impl", "標準 のコピー")
	next("impl", "標準 のコピー 2")
	other := f.folderFlow("other")
	writeFile(t, filepath.Join(other, "flow.json"), `{"display_name": "標準 のコピー 3"}`, 0o644)
	next("impl", "標準 のコピー 4")
	// ファイルの形の表示名（内部の名前）の元。
	f.placeFlow("hello", "hello")
	next("hello", "hello のコピー")
}

// AC-b0a6e22d
func TestFlowCopyRefusesAnUnusableName(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "filed")
	f.folderFlow("foldered")
	if err := os.MkdirAll(filepath.Join(FlowsDir(f.ws), "empty-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := f.flowsSnapshot()
	for _, name := range []string{"ticket", "merge-to-default", "filed", "foldered", "empty-dir", "prompts", "schemas", "scripts",
		"", "Upper", "under_score", "1st", "-x", "a/b", "../escape", "a b"} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			out, errOut, code := f.copyWith(CopyOptions{Source: "ticket-light", Name: &name})
			if code == ExitOK || out != "" || errOut == "" {
				t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
			}
			f.assertNothingCopied(before)
		})
	}
}

// AC-3ca13c47
func TestFlowCopyRefusesAnUnusableDisplayName(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	other := f.folderFlow("other")
	writeFile(t, filepath.Join(other, "flow.json"), `{"display_name": "使っている名前"}`, 0o644)
	f.placeFlow("hello", "filed")
	before := f.flowsSnapshot()
	for _, display := range []string{"", "  　 ", "a\nb", "a\tb", "a b", strings.Repeat("あ", 101), "a\xffb",
		"使っている名前", "標準", "重い", "merge-to-default", "filed"} {
		t.Run(fmt.Sprintf("%q", display), func(t *testing.T) {
			out, errOut, code := f.copyWith(CopyOptions{Source: "ticket-light", DisplayName: &display})
			if code == ExitOK || out != "" || errOut == "" {
				t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
			}
			f.assertNothingCopied(before)
		})
	}
}

// 渡した名前と表示名はそのまま使う（表示名は上限の 100 文字まで）。
func TestFlowCopyUsesTheGivenNames(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	name, display := "mine", strings.Repeat("あ", 100)
	out, errOut, code := f.copyWith(CopyOptions{Source: "ticket-light", Name: &name, DisplayName: &display})
	if code != ExitOK || out != filepath.Join(FlowsDir(f.ws), "mine")+"\n" {
		t.Fatalf("exit %d stdout %q\n%s", code, out, errOut)
	}
	if got, _ := readFlowJSON(t, filepath.Join(FlowsDir(f.ws), "mine")); got != display {
		t.Errorf("display_name = %q", got)
	}
	// 自動で付ける表示名が上限を超えるときは、作らずに --display-name を求める。
	before := f.flowsSnapshot()
	_, errOut, code = f.copyWith(CopyOptions{Source: "mine"})
	if code == ExitOK || !strings.Contains(errOut, "--display-name") {
		t.Errorf("exit %d\n%s", code, errOut)
	}
	f.assertNothingCopied(before)
}

// AC-c5f63d25
func TestFlowCopyRefusesASourceThatFailsTheCheck(t *testing.T) {
	t.Parallel()
	hello := func(f *fixture, old, replacement string) {
		path := f.placeFlow("hello", "hello")
		writeFile(f.t, path, strings.Replace(readText(f.t, path), old, replacement, 1), 0o644)
	}
	for _, tc := range []struct {
		name, source, want string
		place              func(f *fixture)
	}{
		{"broken YAML", "hello", "hello.yaml", func(f *fixture) { hello(f, "steps:", "steps: [") }},
		{"unknown destination", "hello", "nowhere", func(f *fixture) { hello(f, "go: { goto: again }", "go: { goto: nowhere }") }},
		{"missing prompt", "hello", "prompts/none.md", func(f *fixture) { hello(f, "prompt: prompts/hello.md", "prompt: prompts/none.md") }},
		{"allow_pr_merge", "hello", "allow_pr_merge", func(f *fixture) { hello(f, "  greet:\n", "  greet:\n    allow_pr_merge: false\n") }},
		{"missing plugin agent", "agentic", "does not exist", func(f *fixture) {
			f.agentFlow()
			if err := os.Remove(filepath.Join(f.plugin, "agents", "feature-implementer.md")); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"broken builtin replacement", "ticket", "ticket.yaml", func(f *fixture) {
			writeFile(f.t, filepath.Join(FlowsDir(f.ws), "ticket.yaml"), "id: ticket\n", 0o644)
		}},
		{"schemas in the workspace", "ticket-light", "schemas", func(f *fixture) {
			writeFile(f.t, filepath.Join(FlowsDir(f.ws), "schemas", "x.json"), "{}", 0o644)
		}},
		{"no such flow", "nope", "nope", func(*fixture) {}},
		{"a path as the name", "../ticket", "../ticket", func(*fixture) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			tc.place(f)
			before := f.flowsSnapshot()
			out, errOut, code := f.copyWith(CopyOptions{Source: tc.source})
			if code == ExitOK || out != "" || !strings.Contains(errOut, tc.want) {
				t.Errorf("exit %d stdout %q stderr %q, want it to mention %q", code, out, errOut, tc.want)
			}
			f.assertNothingCopied(before)
		})
	}
	t.Run("no plugin", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		out, errOut, code := f.copyWith(CopyOptions{Source: "ticket-light"}, noPlugin)
		if code == ExitOK || out != "" || errOut == "" {
			t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
		}
		f.assertNothingCopied(map[string]string{})
	})
}

// AC-b8584393
func TestFlowCopyRecordsWhereItCameFrom(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	sourceHash := f.showFlow("impl")["content_sha256"]
	start := time.Now().UTC().Truncate(time.Second)
	dir := f.copyFlow("impl", "")
	end := time.Now().UTC()

	assertDerivedFrom := func(dir string, want map[string]any) {
		t.Helper()
		_, from := readFlowJSON(t, dir)
		at, _ := from["copied_at"].(string)
		copied, err := time.Parse(time.RFC3339, at)
		if err != nil || !strings.HasSuffix(at, "Z") || copied.Before(start) || copied.After(end.Add(time.Minute)) {
			t.Errorf("copied_at = %q (%v)", at, err)
		}
		delete(from, "copied_at")
		if !reflect.DeepEqual(from, want) {
			t.Errorf("derived_from = %v, want %v", from, want)
		}
	}
	if sourceHash == "" {
		t.Fatal("the source has no content hash")
	}
	assertDerivedFrom(dir, map[string]any{"name": "impl", "display_name": "標準", "source": "builtin", "layout": "builtin",
		"content_sha256": sourceHash, "lineage": "impl", "flywheel_version": "test-version"})

	// 複製の複製は、直前の元を指し、系統の名前は引き継ぐ。
	copyHash := f.showFlow("impl-copy")["content_sha256"]
	assertDerivedFrom(f.copyFlow("impl-copy", "second"), map[string]any{"name": "impl-copy", "display_name": "標準 のコピー",
		"source": "workspace", "layout": "folder", "content_sha256": copyHash, "lineage": "impl", "flywheel_version": "test-version"})

	f.placeFlow("hello", "hello")
	helloHash := f.showFlow("hello")["content_sha256"]
	assertDerivedFrom(f.copyFlow("hello", ""), map[string]any{"name": "hello", "display_name": "hello", "source": "workspace",
		"layout": "file", "content_sha256": helloHash, "lineage": "hello", "flywheel_version": "test-version"})
}

// AC-67b60dbb
func TestFlowCopyKeepsTheOrigin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copyFlow("ticket", "")
	want := map[string]string{"flow.yaml": embeddedText(t, "ticket.yaml"),
		"agents/feature-implementer.md": readText(t, filepath.Join(f.plugin, "agents", "feature-implementer.md"))}
	for rel, data := range builtinPrompts(t, "ticket") {
		want[rel] = data
	}
	if got := filesUnder(t, filepath.Join(dir, "origin")); !reflect.DeepEqual(got, want) {
		t.Errorf("origin/ = %v, want %v with the same bytes", keysOfStrings(got), keysOfStrings(want))
	}

	f.placeFlow("hello", "hello")
	yaml := readText(t, filepath.Join(FlowsDir(f.ws), "hello.yaml"))
	shared := readText(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"))
	dir = f.copyFlow("hello", "")
	want = map[string]string{"flow.yaml": yaml, "prompts/hello.md": shared, "prompts/sync-resolve.md": embeddedText(t, "prompts/sync-resolve.md")}
	if got := filesUnder(t, filepath.Join(dir, "origin")); !reflect.DeepEqual(got, want) {
		t.Errorf("origin/ = %v", got)
	}
}

// AC-8b4ce426
func TestFlowCopyOriginIsNotCheckedNorHashed(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copyFlow("ticket", "")
	check := f.checkName("ticket-copy")
	show := f.showFlow("ticket-copy")
	if !check.OK || show["content_sha256"] == "" {
		t.Fatalf("check %+v show %v", check, show["content_sha256"])
	}
	same := func(what string) {
		t.Helper()
		if got := f.checkName("ticket-copy"); !reflect.DeepEqual(got, check) {
			t.Errorf("%s: check changed: %+v", what, got)
		}
		if got := f.showFlow("ticket-copy"); got["content_sha256"] != show["content_sha256"] || got["sha256"] != show["sha256"] {
			t.Errorf("%s: hash changed", what)
		}
	}
	origin := filepath.Join(dir, "origin")
	writeFile(t, filepath.Join(origin, "flow.yaml"), "broken: [\n", 0o644)
	writeFile(t, filepath.Join(origin, "prompts", "ticket-implement.md"), "書き換えた\n", 0o644)
	writeFile(t, filepath.Join(origin, "schemas", "x.json"), "{}", 0o644)
	same("rewritten")
	if err := os.RemoveAll(origin); err != nil {
		t.Fatal(err)
	}
	same("removed")
}

// AC-11731dac・AC-6e170eb7
func TestEditingACopiedPromptChangesOnlyTheCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	f.folderFlow("tom-standard")
	for _, source := range []string{"hello", "tom-standard", "ticket-light"} {
		f.copyFlow(source, "")
	}
	f.copyFlow("hello", "hello-other")

	// read はすべてのフローの、版のハッシュと flow show が指す指示文の中身。
	read := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, fl := range f.listFlows() {
			name := fl["name"].(string)
			doc := f.showFlow(name)
			if fl["ok"] == true && (fl["content_sha256"] == "" || fl["content_sha256"] != doc["content_sha256"]) {
				t.Fatalf("%s: content hash list %v show %v", name, fl["content_sha256"], doc["content_sha256"])
			}
			out[name+" hash"] = fmt.Sprint(doc["content_sha256"])
			for _, s := range objects(t, doc["steps"]) {
				if p, ok := s["prompt"].(obj); ok && p["file"] != "" {
					out[name+" prompt "+p["path"].(string)] = readText(t, p["file"].(string))
				}
			}
		}
		return out
	}
	for _, tc := range []struct{ copied, prompt string }{
		{"hello-copy", "prompts/sync-resolve.md"}, // 元はシステムから読む
		{"hello-copy", "prompts/hello.md"},        // 元は共有の置き場から読む
		{"tom-standard-copy", "prompts/hello.md"},
		{"ticket-light-copy", "prompts/ticket-light-implement.md"},
	} {
		t.Run(tc.copied+" "+tc.prompt, func(t *testing.T) {
			before := read()
			writeFile(t, filepath.Join(FlowsDir(f.ws), tc.copied, tc.prompt), "直した指示 "+tc.copied+" "+tc.prompt+"\n", 0o644)
			after := read()
			if before[tc.copied+" hash"] == after[tc.copied+" hash"] {
				t.Errorf("the hash of %s did not change", tc.copied)
			}
			for k, v := range before {
				if !strings.HasPrefix(k, tc.copied+" ") && after[k] != v {
					t.Errorf("%s changed", k)
				}
			}
		})
	}
}

// AC-d23664e5: 書いている途中のどこで失敗しても、置き場に新しいフォルダーも作りかけのフォルダーも残らない。
func TestFlowCopyLeavesNothingWhenItFailsMidway(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: パッケージの変数（writeCopiedFile）を差し替える。
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	before := f.flowsSnapshot()
	write := writeCopiedFile
	t.Cleanup(func() { writeCopiedFile = write })
	for _, failAt := range []string{"flow.yaml", "prompts/ticket-commit.md", "agents/feature-implementer.md", "flow.json", "origin/flow.yaml", "origin/agents/feature-implementer.md"} {
		t.Run(failAt, func(t *testing.T) {
			written, failed := 0, false
			writeCopiedFile = func(p string, data []byte, mode os.FileMode) error {
				if strings.HasSuffix(filepath.ToSlash(p), "/ticket-copy/"+failAt) {
					failed = true
					// 失敗する前の書きかけも、置き場の下には無い。
					if after := f.flowsSnapshot(); !reflect.DeepEqual(before, after) {
						t.Errorf("something is under flows/ while copying: %v", keysOfStrings(after))
					}
					return errors.New("disk full")
				}
				written++
				return write(p, data, mode)
			}
			out, errOut, code := f.copyWith(CopyOptions{Source: "ticket"})
			if !failed {
				t.Fatalf("%s was never written (%d files)", failAt, written)
			}
			if code == ExitOK || out != "" || !strings.Contains(errOut, "disk full") {
				t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
			}
			f.assertNothingCopied(before)
		})
	}
	writeCopiedFile = write

	t.Run("the move into place fails", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root は書けないディレクトリにも書ける")
		}
		if err := os.Chmod(FlowsDir(f.ws), 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(FlowsDir(f.ws), 0o755) })
		before := f.flowsSnapshot()
		out, errOut, code := f.copyWith(CopyOptions{Source: "ticket"})
		if code == ExitOK || out != "" || errOut == "" {
			t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
		}
		f.assertNothingCopied(before)
	})
}

// システムの定義の資材は、複製の後も変わらない（複製はシステムを読むだけ）。
func TestFlowCopyDoesNotTouchTheEmbeddedAssets(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	before, err := assets.Digest(assets.FS)
	if err != nil {
		t.Fatal(err)
	}
	f.copyFlow("ticket", "")
	if after, err := assets.Digest(assets.FS); err != nil || after != before {
		t.Errorf("digest %s → %s (%v)", before, after, err)
	}
	if _, err := fs.Stat(assets.FS, "workflows/ticket-copy.yaml"); err == nil {
		t.Error("the copy appeared in the embedded assets")
	}
}

// 名前が使われているかを調べられないとき（置き場の中を引けない）は、次の名前を探し続けずに失敗する。
func TestFlowCopyFailsWhenANameCannotBeLookedUp(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root は権限の無いディレクトリも引ける")
	}
	f := newFixture(t, "5.3.0")
	if err := os.MkdirAll(FlowsDir(f.ws), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(FlowsDir(f.ws), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(FlowsDir(f.ws), 0o755) })
	out, errOut, code := f.copyWith(CopyOptions{Source: "ticket-light"})
	if code == ExitOK || out != "" || errOut == "" {
		t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
	}
}

// 名前の規則に合う名前は、YAML が文字列以外と読む語でも使え、複製は flow check を通る。
func TestFlowCopyAcceptsANameThatYAMLReadsAsANonString(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	for _, name := range []string{"null", "true"} {
		f.copyFlow("ticket-light", name)
		if d := f.checkName(name); !d.OK {
			t.Errorf("%s: %+v", name, d.Problems)
		}
	}
}
