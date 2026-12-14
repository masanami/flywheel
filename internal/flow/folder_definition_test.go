package flow

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// folderFlow は testdata の hello の定義を、フォルダーの形（.flywheel/flows/<name>/flow.yaml と <name>/prompts/）で置き、
// フォルダーを返す。hello の定義が指す指示文は 2 つ（システムと同じ名前の sync-resolve.md と hello.md）で、どちらもフォルダーに置く。
func (f *fixture) folderFlow(name string) string {
	f.t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "workspace-flows", "hello.yaml"))
	if err != nil {
		f.t.Fatal(err)
	}
	dir := filepath.Join(FlowsDir(f.ws), name)
	writeFile(f.t, filepath.Join(dir, "flow.yaml"), strings.Replace(string(src), "id: hello\n", "id: "+name+"\n", 1), 0o644)
	writeFile(f.t, filepath.Join(dir, "prompts", "sync-resolve.md"), "FOLDER-SYNC-PROMPT\n", 0o644)
	writeFile(f.t, filepath.Join(dir, "prompts", "hello.md"), "FOLDER-HELLO-PROMPT\n", 0o644)
	return dir
}

// checkName は名前 1 つの flow check の結果を返し、終了コードが結果と合うことを確かめる。
func (f *fixture) checkName(name string) checkDefinition {
	f.t.Helper()
	code, doc := f.checkJSON(name)
	if len(doc.Definitions) != 1 {
		f.t.Fatalf("definitions = %+v", doc.Definitions)
	}
	d := doc.Definitions[0]
	if (code == ExitOK) != d.OK {
		f.t.Errorf("exit %d, ok %v", code, d.OK)
	}
	return d
}

// hasProblem は、検査の誤りに file のもので msg を含むものがあるか。
func hasProblem(d checkDefinition, file, msg string) bool {
	for _, p := range d.Problems {
		if p.File == file && strings.Contains(p.Message, msg) {
			return true
		}
	}
	return false
}

// assertNotStarted は、name の開始が実行を作らずに失敗し、理由に wants がすべて含まれることを確かめる。
func (f *fixture) assertNotStarted(name string, wants ...string) {
	f.t.Helper()
	d, _, _ := f.startFlow(name)
	if d.State != "failed" || d.RunID != nil {
		f.t.Errorf("start %s: contract = %+v; want failed without a run", name, d)
	}
	for _, w := range wants {
		if !strings.Contains(d.Summary, w) {
			f.t.Errorf("start %s: summary = %q, want it to contain %q", name, d.Summary, w)
		}
	}
	if ids, _ := runstate.List(runsDir(f.ws)); len(ids) != 0 {
		f.t.Errorf("a run was created: %v", ids)
	}
	if m, _ := filepath.Glob(filepath.Join(f.ws, ".flywheel", "flow", ".definition-*")); len(m) != 0 {
		f.t.Errorf("staging left behind: %v", m)
	}
}

// .flywheel/flows/<名前>/flow.yaml に置いた定義は flow check で検査され、通れば ok になる。ハッシュはフォルダーの指示文から作る。
// 名前を渡さない flow check にも出る。
func TestFolderDefinitionPassesTheCheck(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	src := filepath.Join(dir, "flow.yaml")

	d := f.checkName("tom-standard")
	yaml, _ := os.ReadFile(src)
	want := definitionHash(yaml, map[string][]byte{
		"prompts/sync-resolve.md": []byte("FOLDER-SYNC-PROMPT\n"),
		"prompts/hello.md":        []byte("FOLDER-HELLO-PROMPT\n"),
	})
	if !d.OK || d.Source != "workspace" || d.Path != src || d.SHA256 != want || len(d.Problems) != 0 {
		t.Errorf("check = %+v, want ok at %s with sha256 %s", d, src, want)
	}
	code, doc := f.checkJSON()
	if code != ExitOK || len(doc.Definitions) != 1 || doc.Definitions[0].Name != "tom-standard" || !doc.Definitions[0].OK {
		t.Errorf("check of all: exit %d %+v", code, doc)
	}
}

// システムと同じ名前のフォルダーは replace、システムに無い名前は new。
func TestFolderDefinitionKind(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.folderFlow("ticket")
	f.folderFlow("tom-standard")
	for name, kind := range map[string]string{"ticket": "replace", "tom-standard": "new"} {
		if d := f.checkName(name); !d.OK || d.Kind != kind || d.Source != "workspace" {
			t.Errorf("%s = %+v, want ok %s", name, d, kind)
		}
	}
}

// Codex のワークスペースでも、システムと同じ名前のフォルダーの定義があれば、システムの Codex の版ではなくそれを使う。
func TestFolderDefinitionIsNotReplacedByTheCodexBuiltin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("ticket")
	env, out, _ := f.env()
	env.PrimaryEngine = "codex"
	Check(env, CheckOptions{Names: []string{"ticket"}, JSON: true})
	var doc checkDoc
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(doc.Definitions) != 1 || doc.Definitions[0].Path != filepath.Join(dir, "flow.yaml") {
		t.Errorf("check = %+v, want the folder definition", doc.Definitions)
	}
}

// 委譲の開始は、フォルダーの形の定義で始まり、実行の記録の definition.source が workspace になる（システムの置き換えと新しい名前）。
func TestDelegationStartsTheFolderDefinition(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ticket", "tom-standard"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.folderFlow(name)
			f.respond(1, syncResolved(0.2))
			d, errOut, code := f.startFlow(name)
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
			}
			f.waitState(*d.RunID, "waiting")
			f.waitRunnerExit(*d.RunID)
			st := f.load(*d.RunID)
			if st.Definition == nil || st.Definition.Source != runstate.DefinitionWorkspace || st.Definition.Path != filepath.Join(dir, "flow.yaml") {
				t.Errorf("run definition = %+v", st.Definition)
			}
			if d.Definition == nil || d.Definition.Source != "workspace" {
				t.Errorf("contract definition = %+v", d.Definition)
			}
			if got := f.callStdin(1); !strings.Contains(got, "FOLDER-SYNC-PROMPT") {
				t.Errorf("the run did not use the prompt of the folder:\n%s", got)
			}
		})
	}
}

// フォルダーの形の指示文が <フォルダー>/prompts/ に無ければ、共有の置き場やシステムに同じ名前があっても、検査を通らずそのパスを示す。
func TestFolderDefinitionPromptsDoNotFallBack(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, prompt string }{
		{"shared", "hello.md"},         // 共有の置き場に同じ名前がある
		{"builtin", "sync-resolve.md"}, // システムに同じ名前がある
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.folderFlow("tom-standard")
			writeFile(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"), "SHARED\n", 0o644)
			missing := filepath.Join(dir, "prompts", c.prompt)
			if err := os.Remove(missing); err != nil {
				t.Fatal(err)
			}
			if d := f.checkName("tom-standard"); d.OK || d.SHA256 != "" || !hasProblem(d, missing, "指示文が無い") {
				t.Errorf("check = %+v, want a problem at %s", d, missing)
			}
			f.assertNotStarted("tom-standard", missing)
		})
	}
}

// フォルダーの形の prompt は prompts/ の下だけを指せる（写しに並ぶシステムの schemas/ などを指示文として読ませない）。
func TestFolderDefinitionPromptMustBeUnderPrompts(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	src := filepath.Join(dir, "flow.yaml")
	data, _ := os.ReadFile(src)
	writeFile(t, src, strings.Replace(string(data), "prompt: prompts/hello.md", "prompt: schemas/sync-resolve-result.json", 1), 0o644)
	if d := f.checkName("tom-standard"); d.OK || !hasProblem(d, src, "prompts/ の下") {
		t.Errorf("check = %+v", d)
	}
}

// 最上位の id がフォルダーの名前と違うと検査を通らない。誤りは flow.yaml を指す。
func TestFolderDefinitionIDMustEqualTheFolderName(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	src := filepath.Join(dir, "flow.yaml")
	data, _ := os.ReadFile(src)
	writeFile(t, src, strings.Replace(string(data), "id: tom-standard\n", "id: other\n", 1), 0o644)
	if d := f.checkName("tom-standard"); d.OK || !hasProblem(d, src, `id "other"`) {
		t.Errorf("check = %+v", d)
	}
	f.assertNotStarted("tom-standard", src, `id "other"`)
}

// フォルダーの名前が内部の名前の規則に合わなければ、名前を渡さない flow check に出て、通らない。
func TestFolderNameMustFollowTheFlowNameRule(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("Bad_Name")
	code, doc := f.checkJSON()
	if code != ExitFailed || len(doc.Definitions) != 1 {
		t.Fatalf("exit %d %+v", code, doc)
	}
	src := filepath.Join(dir, "flow.yaml")
	if d := doc.Definitions[0]; d.OK || d.Path != src || !hasProblem(d, src, "は使えない") {
		t.Errorf("check = %+v", d)
	}
}

// 同じ名前のファイルの形とフォルダーの形が両方あると、その名前は検査を通らず、両方のパスを示す。どちらも選ばない。
func TestFileAndFolderDefinitionOfTheSameNameFail(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"tom-standard", "ticket"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			folder := filepath.Join(f.folderFlow(name), "flow.yaml")
			file := f.placeFlow("hello", name)
			d := f.checkName(name)
			if d.OK || d.SHA256 != "" || !hasProblem(d, file, file) || !hasProblem(d, file, folder) {
				t.Errorf("check = %+v, want a problem naming %s and %s", d, file, folder)
			}
			// 名前を渡さない flow check では 1 件だけ出る。
			if code, doc := f.checkJSON(); code != ExitFailed || len(doc.Definitions) != 1 || doc.Definitions[0].OK {
				t.Errorf("check of all: exit %d %+v", code, doc)
			}
			f.assertNotStarted(name, file, folder)
		})
	}
}

// .flywheel/flows/prompts/ は、中に flow.yaml があってもフローとして扱わない。
func TestSharedPromptsDirIsNotAFlow(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.folderFlow("prompts") // prompts/flow.yaml（id: prompts）と prompts/prompts/

	if names, err := workspaceNames(f.ws); err != nil || len(names) != 0 {
		t.Errorf("workspace names = %v, %v; want none", names, err)
	}
	if code, doc := f.checkJSON(); code != ExitOK || len(doc.Definitions) != 0 {
		t.Errorf("check of all: exit %d %+v", code, doc)
	}
	if d := f.checkName("prompts"); d.OK || d.Source == "workspace" {
		t.Errorf("check prompts = %+v, want no such flow", d)
	}
	f.assertNotStarted("prompts", "neither in the workspace")

	f.folderFlow("tom-standard")
	if names, err := workspaceNames(f.ws); err != nil || !reflect.DeepEqual(names, []string{"tom-standard"}) {
		t.Errorf("workspace names = %v, %v", names, err)
	}
}

// flow.yaml の無いディレクトリはフローとして扱わない。
func TestDirectoryWithoutFlowYAMLIsNotAFlow(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "notes", "memo.md"), "x\n", 0o644)
	writeFile(t, filepath.Join(FlowsDir(f.ws), "README.md"), "x\n", 0o644)
	if names, err := workspaceNames(f.ws); err != nil || len(names) != 0 {
		t.Errorf("workspace names = %v, %v; want none", names, err)
	}
}

// フォルダーの中に schemas/ があると検査を通らない（出力の型はワークスペースに置けない。scripts/ は利用者のスクリプトの置き場として置ける）。
func TestFolderDefinitionRejectsSchemas(t *testing.T) { // AC-ea54f81f・AC-bc055c4d
	t.Parallel()
	for _, sub := range []string{"schemas"} {
		t.Run(sub, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.folderFlow("tom-standard")
			writeFile(t, filepath.Join(dir, sub, "x.json"), "{}", 0o644)
			bad := filepath.Join(dir, sub)
			if d := f.checkName("tom-standard"); d.OK || !hasProblem(d, bad, sub+"/") {
				t.Errorf("check = %+v, want a problem at %s", d, bad)
			}
			f.assertNotStarted("tom-standard", bad)
		})
	}
}

// 置き場の上の schemas/ の禁止は、フォルダーの形の定義にも効く。
func TestSharedSchemasDirRejectsFolderDefinitions(t *testing.T) { // AC-075c589a・AC-cac6395a
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.folderFlow("tom-standard")
	bad := filepath.Join(FlowsDir(f.ws), "schemas")
	writeFile(t, filepath.Join(bad, "x.json"), "{}", 0o644)
	if d := f.checkName("tom-standard"); d.OK || !hasProblem(d, bad, "schemas/") {
		t.Errorf("check = %+v", d)
	}
}

// フォルダーの形のフォルダー・定義・flow.json・prompts/・指示文がシンボリックリンクなら、置き場の外を読まずに誤り。
func TestFolderDefinitionSymlinksAreRejected(t *testing.T) {
	t.Parallel()
	// moveOut は p を置き場の外へ移し、p をそこへのシンボリックリンクにする。
	moveOut := func(t *testing.T, p string) {
		t.Helper()
		out := filepath.Join(t.TempDir(), filepath.Base(p))
		if err := os.Rename(p, out); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(out, p); err != nil {
			t.Fatal(err)
		}
	}
	for name, rel := range map[string]string{
		"folder": "", "definition": "flow.yaml", "meta": "flow.json", "prompts-dir": "prompts", "prompt": "prompts/hello.md",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.folderFlow("tom-standard")
			writeFile(t, filepath.Join(dir, "flow.json"), `{"display_name": "x"}`, 0o644)
			bad := filepath.Join(dir, filepath.FromSlash(rel))
			moveOut(t, bad)
			if d := f.checkName("tom-standard"); d.OK || !hasProblem(d, bad, "シンボリックリンク") {
				t.Errorf("check = %+v, want a symlink problem at %s", d, bad)
			}
			f.assertNotStarted("tom-standard", bad, "シンボリックリンク")
		})
	}
}

// agents/ と origin/ は検査にもハッシュにも使わない（中身が何でも、置いても置かなくても結果は同じ）。
func TestFolderDefinitionIgnoresAgentsAndOrigin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	before := f.checkName("tom-standard")
	writeFile(t, filepath.Join(dir, "agents", "code-reviewer.md"), "x\n", 0o644)
	writeFile(t, filepath.Join(dir, "origin", "flow.yaml"), "not: [valid\n", 0o644)
	writeFile(t, filepath.Join(dir, "origin", "schemas", "x.json"), "{}", 0o644)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "origin", "link")); err != nil {
		t.Fatal(err)
	}
	if after := f.checkName("tom-standard"); !before.OK || !reflect.DeepEqual(before, after) {
		t.Errorf("before %+v\nafter  %+v", before, after)
	}
}

// フォルダーの形で始めた実行は、始めた後に flow.yaml や prompts/ を書き換えても、始めたときの写しで最後まで動く。
// 写しの中の定義は <内部の名前>.yaml で、agents/・origin/・flow.json は入らない。
func TestFolderDefinitionRunUsesTheCopyMadeAtStart(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	writeFile(t, filepath.Join(dir, "flow.json"), `{"display_name": "Tom 用の標準"}`, 0o644)
	writeFile(t, filepath.Join(dir, "agents", "code-reviewer.md"), "x\n", 0o644)
	writeFile(t, filepath.Join(dir, "origin", "flow.yaml"), "x\n", 0o644)
	f.respond(1, syncResolved(0.2))
	f.respond(2, syncResolved(0.3))

	d, errOut, code := f.startFlow("tom-standard")
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
	}
	id := *d.RunID
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	copyDir := filepath.Join(runsDir(f.ws), id, runstate.DefinitionDir)
	if st := f.load(id); st.Workflow.Path != filepath.Join(copyDir, "tom-standard.yaml") || st.WorkflowDir != copyDir {
		t.Errorf("run_started: path %s dir %s, want the copy under %s", st.Workflow.Path, st.WorkflowDir, copyDir)
	}
	for _, p := range []string{"agents", "origin", "flow.json", "flow.yaml"} {
		if _, err := os.Lstat(filepath.Join(copyDir, p)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the copy has %s (%v)", p, err)
		}
	}

	writeFile(t, filepath.Join(dir, "flow.yaml"), "not: [valid\n", 0o644)
	writeFile(t, filepath.Join(dir, "prompts", "hello.md"), "CHANGED-PROMPT\n", 0o644)
	r := f.resumeGo(id)
	if r.Definition == nil || r.Definition.SHA256 != d.Definition.SHA256 {
		t.Errorf("resume: definition = %+v", r.Definition)
	}
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)
	if got := f.callStdin(2); !strings.Contains(got, "FOLDER-HELLO-PROMPT") || strings.Contains(got, "CHANGED-PROMPT") {
		t.Errorf("step again did not use the copy of the prompt:\n%s", got)
	}
}

// flow.json の display_name が空（空白だけ）・改行か制御文字を含む・100 文字を超えると、定義は検査を通らない。100 文字は通る。
func TestFlowJSONDisplayNameRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	meta := filepath.Join(dir, "flow.json")
	write := func(name string) {
		t.Helper()
		b, err := json.Marshal(map[string]string{"display_name": name})
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, meta, string(b), 0o644)
	}
	for label, name := range map[string]string{
		"empty": "", "spaces": "   ", "ideographic space": "　", "newline": "a\nb", "trailing newline": "a\n",
		"carriage return": "a\rb", "line separator": "a b", "paragraph separator": "a b",
		"tab": "a\tb", "nul": "a\x00b", "delete": "a\x7fb", "c1": "a\u0085b", "101 characters": strings.Repeat("あ", 101),
	} {
		write(name)
		if d := f.checkName("tom-standard"); d.OK || d.SHA256 != "" || !hasProblem(d, meta, "display_name") {
			t.Errorf("%s: check = %+v, want a display_name problem", label, d)
		}
	}
	for label, name := range map[string]string{"100 characters": strings.Repeat("あ", 100), "inner spaces": "Tom 用の標準 のコピー", "one": "a"} {
		write(name)
		if d := f.checkName("tom-standard"); !d.OK {
			t.Errorf("%s: check = %+v, want ok", label, d)
		}
	}
	write("")
	f.assertNotStarted("tom-standard", meta, "display_name")
}

// flow.json に知らないキーがあるか、JSON として読めない（形が違う）と、定義は検査を通らない。
func TestFlowJSONUnknownKeyOrUnreadableFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	meta := filepath.Join(dir, "flow.json")
	for label, c := range map[string]struct{ body, want string }{
		"unknown key":                {`{"display_name": "a", "version": 1}`, `"version"`},
		"key of another case":        {`{"Display_Name": "a"}`, `"Display_Name"`},
		"unknown key in derived":     {`{"derived_from": {"name": "ticket", "commit": "x"}}`, `"commit"`},
		"not JSON":                   {`{"display_name": `, "JSON"},
		"empty file":                 {``, "JSON"},
		"trailing data":              {`{} {}`, "JSON"},
		"array":                      {`[]`, "JSON"},
		"null":                       {`null`, "JSON"},
		"display_name not a string":  {`{"display_name": 1}`, "display_name"},
		"display_name null":          {`{"display_name": null}`, "display_name"},
		"derived_from not an object": {`{"derived_from": "ticket"}`, "derived_from"},
		"derived value not a string": {`{"derived_from": {"name": 1}}`, "derived_from.name"},
		"bad source":                 {`{"derived_from": {"source": "github"}}`, "derived_from.source"},
		"bad layout":                 {`{"derived_from": {"layout": "zip"}}`, "derived_from.layout"},
	} {
		writeFile(t, meta, c.body, 0o644)
		if d := f.checkName("tom-standard"); d.OK || d.SHA256 != "" || !hasProblem(d, meta, c.want) {
			t.Errorf("%s: check = %+v, want a problem containing %s", label, d, c.want)
		}
	}
	for label, body := range map[string]string{
		"empty object": `{}`, "derived_from null": `{"derived_from": null}`,
		"all keys": `{"display_name": "a", "derived_from": {"name": "ticket", "display_name": "標準", "source": "builtin", "layout": "builtin",
			"content_sha256": "abc", "lineage": "ticket", "flywheel_version": "v1", "copied_at": "2026-12-10T01:02:03Z"}}`,
	} {
		writeFile(t, meta, body, 0o644)
		if d := f.checkName("tom-standard"); !d.OK {
			t.Errorf("%s: check = %+v, want ok", label, d)
		}
	}
	writeFile(t, meta, `{"version": 1}`, 0o644)
	f.assertNotStarted("tom-standard", meta, `"version"`)
}

// 定義を読む口の戻りは、表示名・派生元・系統の名前を持つ。flow.json が無いか欄が無ければ、表示名と系統の名前は内部の名前。
func TestResolveDefinitionReturnsDisplayNameDerivedFromAndLineage(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	env, _, _ := f.env()
	env = env.withDefaults()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(name string) *definition {
		t.Helper()
		d, err := resolveDefinition(f.ws, name, layout.WorkflowDir, plugin.ScriptsDir, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.cleanup)
		return d
	}
	assert := func(d *definition, ok bool, layoutName, display, lineage string, from *derivedFrom) {
		t.Helper()
		if d.ok() != ok || d.Layout != layoutName || d.DisplayName != display || d.Lineage != lineage || !reflect.DeepEqual(d.DerivedFrom, from) {
			t.Errorf("%s: ok %v layout %q display %q lineage %q derived %+v (%v); want %v %q %q %q %+v",
				d.Name, d.ok(), d.Layout, d.DisplayName, d.Lineage, d.DerivedFrom, d.Problems, ok, layoutName, display, lineage, from)
		}
	}

	dir := f.folderFlow("tom-standard")
	assert(resolve("tom-standard"), true, "folder", "tom-standard", "tom-standard", nil)

	writeFile(t, filepath.Join(dir, "flow.json"), `{"display_name": "Tom 用の標準", "derived_from": {"name": "ticket", "display_name": "標準",
		"source": "builtin", "layout": "builtin", "content_sha256": "abc", "lineage": "ticket", "flywheel_version": "v1", "copied_at": "2026-12-10T01:02:03Z"}}`, 0o644)
	from := &derivedFrom{Name: "ticket", DisplayName: "標準", Source: "builtin", Layout: "builtin", ContentSHA256: "abc",
		Lineage: "ticket", FlywheelVersion: "v1", CopiedAt: "2026-12-10T01:02:03Z"}
	assert(resolve("tom-standard"), true, "folder", "Tom 用の標準", "ticket", from)

	writeFile(t, filepath.Join(dir, "flow.json"), `{"derived_from": {"name": "ticket"}}`, 0o644)
	assert(resolve("tom-standard"), true, "folder", "tom-standard", "tom-standard", &derivedFrom{Name: "ticket"})

	// 定義が壊れていても、flow.json の表示名と派生元は読める。
	writeFile(t, filepath.Join(dir, "flow.json"), `{"display_name": "壊れた", "derived_from": {"lineage": "ticket"}}`, 0o644)
	writeFile(t, filepath.Join(dir, "flow.yaml"), "not: [valid\n", 0o644)
	assert(resolve("tom-standard"), false, "folder", "壊れた", "ticket", &derivedFrom{Lineage: "ticket"})

	f.placeFlow("hello", "hello")
	assert(resolve("hello"), true, "file", "hello", "hello", nil)
	assert(resolve("merge-to-default"), true, "builtin", "merge-to-default", "merge-to-default", nil)
}

// ワークスペースの reflect がフォルダーの形でも、入力 challenge_issue の宣言を読む。
func TestReflectDeclaresChallengeIssueReadsTheFolderDefinition(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	if !reflectDeclaresChallengeIssue(ws) {
		t.Error("without a workspace definition the built-in declares the input")
	}
	src := filepath.Join(FlowsDir(ws), "merge-to-default", "flow.yaml")
	const head = "schema: harness.workflow/v1\nid: reflect\ninputs:\n  artifact_ref: { type: string, required: true }\n"
	const steps = "steps:\n  a: { kind: select, value: $inputs.artifact_ref, on: { x: { done: ok } } }\n"
	writeFile(t, src, head+steps, 0o644)
	if reflectDeclaresChallengeIssue(ws) {
		t.Error("the folder definition does not declare the input")
	}
	writeFile(t, src, head+"  challenge_issue: { type: integer }\n"+steps, 0o644)
	if !reflectDeclaresChallengeIssue(ws) {
		t.Error("the folder definition declares the input")
	}
}

// 同じ名前のフォルダーの形の定義があれば、export は書き出さずに誤りで終わる（両方の形がある状態を作らない）。
func TestExportRefusesWhenAFolderDefinitionExists(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	folder := filepath.Join(f.folderFlow("ticket"), "flow.yaml")
	env, out, errb := f.env()
	if code := Export(env, "ticket"); code == ExitOK || out.Len() != 0 ||
		!strings.Contains(errb.String(), folder) || !strings.Contains(errb.String(), "上書きしない") {
		t.Errorf("export exit %d out %q err %q; want a refusal naming %s", code, out, errb, folder)
	}
	if _, err := os.Lstat(filepath.Join(FlowsDir(f.ws), "ticket.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("export wrote the file layout next to the folder (%v)", err)
	}
	if d := f.checkName("ticket"); !d.OK || d.Path != folder {
		t.Errorf("check = %+v, want the folder definition still ok", d)
	}
}
