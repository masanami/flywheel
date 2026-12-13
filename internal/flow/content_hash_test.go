package flow

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
)

// 固定の例の期待値。次の 40 バイトの sha256 を、ハッシュを作る関数を使わずに計算した値:
// printf 'prompts/a.md\0003\000hi\nticket.yaml\0008\000name: x\n' | shasum -a 256
const fixedExampleContentHash = "14547383dc7c99c1d685ad997b2047e1e2166003e94d822ea77528136278188e"

func TestContentHashOfTheFixedExample(t *testing.T) { // AC-1729423e
	t.Parallel()
	got := contentHash([]contentFile{
		{Path: "ticket.yaml", Data: []byte("name: x\n")},
		{Path: "prompts/a.md", Data: []byte("hi\n")},
	})
	if got != fixedExampleContentHash {
		t.Errorf("contentHash = %s, want %s", got, fixedExampleContentHash)
	}
}

func TestContentHashDoesNotDependOnTheOrderOfTheFiles(t *testing.T) { // AC-921ba0ef
	t.Parallel()
	files := []contentFile{
		{Path: "schemas/s.json", Data: []byte("{}")},
		{Path: "ticket.yaml", Data: []byte("name: x\n")},
		{Path: "prompts/a.md", Data: []byte("hi\n")},
	}
	reversed := []contentFile{files[2], files[1], files[0]}
	rotated := []contentFile{files[1], files[2], files[0]}
	want := contentHash(files)
	if got := contentHash(reversed); got != want {
		t.Errorf("reversed: %s, want %s", got, want)
	}
	if got := contentHash(rotated); got != want {
		t.Errorf("rotated: %s, want %s", got, want)
	}
	if files[0].Path != "schemas/s.json" {
		t.Errorf("contentHash reordered the caller's slice: %+v", files)
	}
}

var reDefinitionRef = regexp.MustCompile(`(?m)^\s+(prompt|output|run):\s*([^\s#]+)`)

// embeddedFiles は、埋め込んだ定義 name の YAML の行から、指す指示文・出力の型・スクリプトを拾い、helpers（スクリプトが
// 呼ぶスクリプト）を足した、定義のルートからの相対パスと中身の組。実装の集め方を使わずに作る。
func embeddedFiles(t *testing.T, name string, helpers ...string) []contentFile {
	t.Helper()
	read := func(p string) []byte {
		b, err := fs.ReadFile(assets.FS, "workflows/"+p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	yaml := read(name + ".yaml")
	paths := map[string]bool{name + ".yaml": true}
	for _, m := range reDefinitionRef.FindAllStringSubmatch(string(yaml), -1) {
		if m[1] == "run" {
			paths["scripts/"+m[2]+".sh"] = true
		} else {
			paths[m[2]] = true
		}
	}
	for _, h := range helpers {
		paths[h] = true
	}
	var out []contentFile
	for p := range paths {
		out = append(out, contentFile{Path: p, Data: read(p)})
	}
	return out
}

// ticketScriptHelpers は、システムの ticket のスクリプトが呼ぶ・読み込むスクリプト（YAML は直には指さない）。
var ticketScriptHelpers = []string{"scripts/workspace-quality-gate.sh", "scripts/lib/declarations.sh"}

func contentSHAOf(t *testing.T, d contractDoc) string {
	t.Helper()
	if d.Definition == nil || len(d.Definition.ContentSHA256) != 64 || strings.ToLower(d.Definition.ContentSHA256) != d.Definition.ContentSHA256 {
		t.Fatalf("definition = %+v, want a 64 character content_sha256", d.Definition)
	}
	return d.Definition.ContentSHA256
}

// rewriteBuiltin は、ワークスペースに展開したシステムの資材のファイル rel を data に置き換える（無ければ作る）。
// システムの定義の中身だけを変えた版を作る（展開先の照合はハッシュのファイルだけを見る）。
func (f *fixture) rewriteBuiltin(rel, data string) {
	f.t.Helper()
	env, _, _ := f.env()
	layout, err := ensureAssets(env.withDefaults())
	if err != nil {
		f.t.Fatal(err)
	}
	p := filepath.Join(layout.WorkflowDir, filepath.FromSlash(rel))
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	writeFile(f.t, p, data, 0o444)
}

func embeddedText(t *testing.T, rel string) string {
	t.Helper()
	b, err := fs.ReadFile(assets.FS, "workflows/"+rel)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// startAndWait は name を始めて、最初の待ちまで進め、start の出力を返す。
func (f *fixture) startAndWait(name string) contractDoc {
	f.t.Helper()
	f.respond(1, syncResolved(0.2))
	f.respond(2, syncResolved(0.3))
	d, errOut, code := f.startFlow(name)
	if code != ExitOK || d.RunID == nil {
		f.t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
	}
	f.waitState(*d.RunID, "waiting")
	f.waitRunnerExit(*d.RunID)
	return d
}

func TestBuiltinRunContentHashCoversEveryFileOfTheDefinition(t *testing.T) { // AC-52401a92
	t.Parallel()
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	want := contentHash(embeddedFiles(t, "ticket", ticketScriptHelpers...))
	if got := contentSHAOf(t, f.status(id)); got != want {
		t.Errorf("content_sha256 = %s, want %s", got, want)
	}
	if st := f.load(id); st.Definition == nil || st.Definition.ContentSHA256 != want {
		t.Errorf("run_started definition = %+v, want content_sha256 %s", st.Definition, want)
	}
}

func TestBuiltinRunsOfTheSameContentsHaveTheSameContentHash(t *testing.T) { // AC-79a36c90
	t.Parallel()
	var got []string
	for range 2 {
		f := newFixture(t, "5.3.0")
		got = append(got, contentSHAOf(t, f.status(f.runToReview())))
	}
	if got[0] != got[1] {
		t.Errorf("content_sha256 differs between two runs of the same definition: %v", got)
	}
}

func TestChangingOnlyABuiltinPromptChangesTheContentHashButNotTheDefinitionHash(t *testing.T) { // AC-be588b5b・AC-4c33994d
	t.Parallel()
	f := newFixture(t, "5.3.0")
	before := f.status(f.runToReview())

	f2 := newFixture(t, "5.3.0")
	f2.rewriteBuiltin("prompts/ticket-analyze.md", embeddedText(t, "prompts/ticket-analyze.md")+"\nchanged\n")
	after := f2.status(f2.runToReview())

	if contentSHAOf(t, before) == contentSHAOf(t, after) {
		t.Errorf("content_sha256 did not change with the prompt: %s", before.Definition.ContentSHA256)
	}
	if before.Definition.SHA256 != after.Definition.SHA256 {
		t.Errorf("sha256 changed with the prompt: %s → %s", before.Definition.SHA256, after.Definition.SHA256)
	}
}

// helloFiles は testdata の hello の定義が使うファイル。greet の指示文はシステムから落ちる。
func helloFiles(t *testing.T, yaml, ownPrompt, fallbackPrompt string) []contentFile {
	t.Helper()
	return []contentFile{
		{Path: "hello.yaml", Data: []byte(yaml)},
		{Path: "prompts/hello.md", Data: []byte(ownPrompt)},
		{Path: "prompts/sync-resolve.md", Data: []byte(fallbackPrompt)},
		{Path: "schemas/sync-resolve-result.json", Data: []byte(embeddedText(t, "schemas/sync-resolve-result.json"))},
	}
}

func readText(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWorkspaceRunContentHashIncludesTheBuiltinPromptItFellBackTo(t *testing.T) { // AC-7654184a
	t.Parallel()
	f := newFixture(t, "5.3.0")
	src := f.placeFlow("hello", "hello")
	own := readText(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"))
	want := contentHash(helloFiles(t, readText(t, src), own, embeddedText(t, "prompts/sync-resolve.md")))
	if got := contentSHAOf(t, f.startAndWait("hello")); got != want {
		t.Errorf("content_sha256 = %s, want %s", got, want)
	}
}

func TestFallbackPromptEntersTheContentHashUnderTheSameRelativePath(t *testing.T) { // AC-ef9ab139
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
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
	def, err := loadWorkspaceDefinition(f.ws, "hello", layout.WorkflowDir, plugin.ScriptsDir, filepath.Join(f.ws, ".flywheel", "flow"))
	if err != nil || !def.ok() {
		t.Fatalf("load: %v %v", err, def)
	}
	defer def.cleanup()
	files, err := definitionFiles(def.WF, plugin.ScriptsDir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, file := range files {
		got[file.Path] = string(file.Data)
	}
	if got["prompts/sync-resolve.md"] != embeddedText(t, "prompts/sync-resolve.md") {
		t.Errorf("the fallback prompt is not listed as prompts/sync-resolve.md: %v", sortedPaths(files))
	}
	if want := "hello.yaml,prompts/hello.md,prompts/sync-resolve.md,schemas/sync-resolve-result.json"; strings.Join(sortedPaths(files), ",") != want {
		t.Errorf("paths = %v, want %s", sortedPaths(files), want)
	}
}

func TestSameContentsFromTheWorkspaceAndTheBuiltinHaveTheSameContentHash(t *testing.T) { // AC-29b27dad
	t.Parallel()
	ws := newFixture(t, "5.3.0")
	src := ws.placeFlow("hello", "hello")
	yaml := readText(t, src)
	own := readText(t, filepath.Join(FlowsDir(ws.ws), "prompts", "hello.md"))
	fromWorkspace := ws.startAndWait("hello")

	builtin := newFixture(t, "5.3.0")
	builtin.rewriteBuiltin("hello.yaml", yaml)
	builtin.rewriteBuiltin("prompts/hello.md", own)
	fromBuiltin := builtin.startAndWait("hello")

	if fromWorkspace.Definition.Source != runstate.DefinitionWorkspace || fromBuiltin.Definition.Source != runstate.DefinitionBuiltin {
		t.Fatalf("sources = %s, %s", fromWorkspace.Definition.Source, fromBuiltin.Definition.Source)
	}
	if a, b := contentSHAOf(t, fromWorkspace), contentSHAOf(t, fromBuiltin); a != b {
		t.Errorf("content_sha256 differs by source: workspace %s, builtin %s", a, b)
	}
}

func TestChangingOnlyTheFallbackPromptChangesTheWorkspaceContentHash(t *testing.T) { // AC-caacf23c
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	before := f.startAndWait("hello")

	f2 := newFixture(t, "5.3.0")
	f2.placeFlow("hello", "hello")
	f2.rewriteBuiltin("prompts/sync-resolve.md", embeddedText(t, "prompts/sync-resolve.md")+"\nchanged\n")
	after := f2.startAndWait("hello")

	if contentSHAOf(t, before) == contentSHAOf(t, after) {
		t.Errorf("content_sha256 did not change with the fallback prompt: %s", before.Definition.ContentSHA256)
	}
}

// rawContentSHA は契約の JSON の definition.content_sha256 を、型を通さずに読む。
func rawContentSHA(t *testing.T, out string) (string, bool) {
	t.Helper()
	var d struct {
		Definition map[string]any `json:"definition"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("stdout is not a contract JSON: %v\n%s", err, out)
	}
	v, ok := d.Definition["content_sha256"].(string)
	return v, ok
}

// helloRun は hello を始めて最初の待ちまで進め、start の標準出力と実行の識別、期待するハッシュを返す。
func helloRun(t *testing.T, f *fixture) (startOut, id, want string) {
	t.Helper()
	src := f.placeFlow("hello", "hello")
	own := readText(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md"))
	want = contentHash(helloFiles(t, readText(t, src), own, embeddedText(t, "prompts/sync-resolve.md")))
	f.respond(1, syncResolved(0.2))
	f.respond(2, syncResolved(0.3))
	env, out, errb := f.env()
	if code := Start(env, StartOptions{Name: "hello", PermissionMode: "auto", DelegatedRun: "R-ws"}); code != ExitOK {
		t.Fatalf("start exit %d\n%s", code, errb.String())
	}
	startOut = out.String()
	d := decodeDoc(t, startOut)
	if d.RunID == nil {
		t.Fatalf("start: %+v", d)
	}
	f.waitState(*d.RunID, "waiting")
	f.waitRunnerExit(*d.RunID)
	return startOut, *d.RunID, want
}

func TestStartStatusAndResumeOutputTheContentHash(t *testing.T) { // AC-413186fc・AC-9bbd11af・AC-13ff5e8f・AC-83a02b1d
	t.Parallel()
	f := newFixture(t, "5.3.0")
	startOut, id, want := helloRun(t, f)
	if got, ok := rawContentSHA(t, startOut); !ok || got != want {
		t.Errorf("start: content_sha256 = %q (present %v), want %s", got, ok, want) // AC-413186fc
	}
	env, out, _ := f.env()
	if code := Status(env, id); code != ExitOK {
		t.Fatalf("status exit %d", code)
	}
	if got, ok := rawContentSHA(t, out.String()); !ok || got != want {
		t.Errorf("status: content_sha256 = %q (present %v), want %s", got, ok, want) // AC-9bbd11af
	}
	// 始めた後に、実行が読む定義の写し（実行のフォルダの definition/）のうち、開き直しの照合が見ない、システムから写した
	// 指示文を変える。resume がハッシュを写しから作り直すなら値が変わるが、始めたときの値のままであることを確かめる。
	st := f.load(id)
	if st.Workflow.Path == "" || !strings.Contains(filepath.ToSlash(st.Workflow.Path), "/"+runstate.DefinitionDir+"/") {
		t.Fatalf("the run does not read its copy of the definition: %q", st.Workflow.Path)
	}
	copied := filepath.Join(filepath.Dir(st.Workflow.Path), "prompts", "sync-resolve.md")
	changed := readText(t, copied) + "\nCHANGED-AFTER-START\n"
	if err := os.Remove(copied); err != nil {
		t.Fatal(err)
	}
	writeFile(t, copied, changed, 0o644)
	yaml := readText(t, st.Workflow.Path)
	own := readText(t, filepath.Join(filepath.Dir(st.Workflow.Path), "prompts", "hello.md"))
	if recomputed := contentHash(helloFiles(t, yaml, own, changed)); recomputed == want {
		t.Fatalf("changing the copied prompt does not change the content hash: %s", recomputed)
	}
	env, out, errb := f.env()
	if code := Resume(env, ResumeOptions{ID: id, Input: "go", HasInput: true, PermissionMode: "auto", DelegatedRun: "R-ws"}); code != ExitOK {
		t.Fatalf("resume exit %d\n%s", code, errb.String())
	}
	if got, ok := rawContentSHA(t, out.String()); !ok || got != want {
		t.Errorf("resume: content_sha256 = %q (present %v), want %s", got, ok, want) // AC-13ff5e8f・AC-83a02b1d
	}
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)
	if got := contentSHAOf(t, f.status(id)); got != want {
		t.Errorf("status after resume: content_sha256 = %s, want %s", got, want) // AC-83a02b1d
	}
}

func TestCancelOutputsTheContentHash(t *testing.T) { // AC-85b305d6
	t.Parallel()
	f := newFixture(t, "5.3.0")
	_, id, want := helloRun(t, f)
	env, out, errb := f.env()
	if code := Cancel(env, id); code != ExitOK {
		t.Fatalf("cancel exit %d\n%s", code, errb.String())
	}
	if got, ok := rawContentSHA(t, out.String()); !ok || got != want {
		t.Errorf("cancel: content_sha256 = %q (present %v), want %s", got, ok, want)
	}
}

// 始まりの記録にハッシュが無い実行（この欄より前に始めた実行）は、欄を出さない（後から作り直さない）。
func TestContractOmitsTheContentHashWhenTheRunDidNotRecordIt(t *testing.T) {
	t.Parallel()
	for name, st := range map[string]*runstate.State{
		"record without the hash": {Definition: &runstate.DefinitionRecord{Source: runstate.DefinitionBuiltin, SHA256: strings.Repeat("a", 64)}},
		"no record":               {},
	} {
		b, err := json.Marshal(definitionOf(st))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "content_sha256") {
			t.Errorf("%s: definition = %s, want no content_sha256", name, b)
		}
	}
}

// YAML が直に指さない、スクリプトが呼ぶ・読み込むスクリプトも、集めた一覧に入る。
func TestScriptsCalledByAScriptAreCollected(t *testing.T) {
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
	def := loadBuiltinDefinition("ticket", layout.WorkflowDir, plugin.ScriptsDir)
	if !def.ok() {
		t.Fatalf("problems = %v", def.Problems)
	}
	files, err := definitionFiles(def.WF, plugin.ScriptsDir)
	if err != nil {
		t.Fatal(err)
	}
	paths := "," + strings.Join(sortedPaths(files), ",") + ","
	for _, want := range append([]string{"ticket.yaml", "scripts/quality-gate.sh"}, ticketScriptHelpers...) {
		if !strings.Contains(paths, ","+want+",") {
			t.Errorf("paths lack %s: %s", want, paths)
		}
	}
}

func sortedPaths(files []contentFile) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	slices.Sort(out)
	return out
}
