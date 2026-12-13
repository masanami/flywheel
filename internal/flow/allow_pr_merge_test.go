package flow

// 安全の線: ワークスペースの定義には allow_pr_merge を書けない。走っている実行の写しの読み込みには掛けない。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// addAllowPRMerge は path の定義の llm のステップ step に allow_pr_merge: value を足し、足した行の番号を返す。
func addAllowPRMerge(t *testing.T, path, step, value string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	head := "\n  " + step + ":\n    kind: llm\n"
	before, after, found := strings.Cut(string(b), head)
	if !found {
		t.Fatalf("%s has no llm step %s", path, step)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, before+head+"    allow_pr_merge: "+value+"\n"+after, 0o644)
	return strings.Count(before+head, "\n") + 1
}

// resolvedIntegration は hello-route の greet が返す応答（宛先の種類が integration）。
func resolvedIntegration(cost float64) string {
	return claudeStructured(map[string]any{"outcome": "ok", "issue": 0, "key": "task-1", "task_file": "", "task_dir": "", "scope": "issue",
		"title": "t", "state": "open", "base": "integration/x", "base_kind": "integration", "base_source": "input", "default_branch": "main",
		"closes": 0, "refs": []int{}, "integration": "none", "message": ""}, cost)
}

// ワークスペースの定義（ファイルの形・フォルダーの形）の llm のステップに allow_pr_merge を書くと、値が true でも false でも
// 検査を通らず、書いた行のファイルと行番号を示す。その定義では実行を始めない。
func TestWorkspaceDefinitionRejectsAllowPRMerge(t *testing.T) {
	t.Parallel()
	layouts := map[string]func(f *fixture) string{
		"file":   func(f *fixture) string { return f.placeFlow("hello", "hello") },
		"folder": func(f *fixture) string { return filepath.Join(f.folderFlow("hello"), "flow.yaml") },
	}
	for layout, place := range layouts {
		for _, value := range []string{"true", "false"} {
			t.Run(layout+"/"+value, func(t *testing.T) {
				f := newFixture(t, "5.3.0")
				src := place(f)
				if d := f.checkName("hello"); !d.OK {
					t.Fatalf("the definition without the key must pass: %+v", d.Problems)
				}
				line := addAllowPRMerge(t, src, "again", value)

				d := f.checkName("hello")
				if d.OK || d.SHA256 != "" || len(d.Problems) != 1 {
					t.Fatalf("check = %+v, want one problem", d)
				}
				p := d.Problems[0]
				if p.File != src || p.Line != line || !strings.Contains(p.Message, "steps.again") || !strings.Contains(p.Message, "allow_pr_merge") {
					t.Errorf("problem = %+v, want %s:%d naming steps.again and allow_pr_merge", p, src, line)
				}
				at := src + ":" + itoa(line)
				env, out, _ := f.env()
				if code := Check(env, CheckOptions{Names: []string{"hello"}}); code != ExitFailed || !strings.Contains(out.String(), at+":") {
					t.Errorf("text check exit %d, want 1 naming %s\n%s", code, at, out)
				}
				f.assertNotStarted("hello", at, "allow_pr_merge")
			})
		}
	}
}

// 書いたステップが複数あれば、すべての行を示す。
func TestWorkspaceDefinitionReportsEveryAllowPRMergeLine(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	src := f.placeFlow("hello", "hello")
	// 後ろのステップから足す（前に足すと、後ろの行番号がずれる）。
	again := addAllowPRMerge(t, src, "again", "false")
	greet := addAllowPRMerge(t, src, "greet", "true")
	d := f.checkName("hello")
	if d.OK || len(d.Problems) != 2 || d.Problems[0].Line != greet || d.Problems[1].Line != again+1 {
		t.Errorf("problems = %+v, want lines %d and %d", d.Problems, greet, again+1)
	}
}

// 走っている実行の写し（allow_pr_merge を書いた定義で始めた実行）の読み込みには、この検査を掛けない。再開すると写しのまま
// 最後まで進み、宣言したステップには gh pr merge の拒否を渡さない。
func TestRunCopyWithAllowPRMergeStillResumes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	// again（allow_pr_merge: true を足す段）へは、宛先の種類を値にする select の integration の分岐からだけ入る定義（規則: workflow/mergeentry.go）。
	f.placeFlow("hello-route", "hello")
	f.respond(1, resolvedIntegration(0.2))
	f.respond(2, syncResolved(0.3))
	d, errOut, code := f.startFlow("hello")
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
	}
	id := *d.RunID
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)

	// 前に始めた実行にする: 写しに allow_pr_merge を足し、記録のハッシュを合わせる。
	st := f.load(id)
	addAllowPRMerge(t, st.Workflow.Path, "again", "true")
	yaml, err := os.ReadFile(st.Workflow.Path)
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile(filepath.Join(filepath.Dir(st.Workflow.Path), "prompts", "hello.md"))
	if err != nil {
		t.Fatal(err)
	}
	wf, err := workflow.Load(st.Workflow.Path)
	if err != nil {
		t.Fatal(err)
	}
	events := filepath.Join(runsDir(f.ws), id, runstate.EventsFile)
	b, err := os.ReadFile(events)
	if err != nil {
		t.Fatal(err)
	}
	rewritten := strings.NewReplacer(
		st.Workflow.Hash, wf.Hash,
		st.Definition.SHA256, definitionHash(yaml, map[string][]byte{"prompts/hello.md": prompt}),
	).Replace(string(b))
	writeFile(t, events, rewritten, 0o644)

	f.resumeGo(id)
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)
	assertDenied(t, "greet", f.claudeArgvForStep(id, "greet"), true)
	assertDenied(t, "again", f.claudeArgvForStep(id, "again"), false)
}

// 検査した写しを実行のフォルダへ移して読み直すとき（relocate）にも、この検査を掛けない。
func TestRelocateDoesNotRejectAllowPRMerge(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	// again へは select の integration の分岐からだけ入る定義（規則: workflow/mergeentry.go）。
	f.placeFlow("hello-route", "hello")
	env, _, _ := f.env()
	layout, err := ensureAssets(env.withDefaults())
	if err != nil {
		t.Fatal(err)
	}
	scripts := filepath.Join(f.plugin, "scripts")
	d, err := loadWorkspaceDefinition(f.ws, "hello", layout.WorkflowDir, scripts, t.TempDir())
	if err != nil || !d.ok() {
		t.Fatalf("load: %v %+v", err, d)
	}
	defer d.cleanup()
	addAllowPRMerge(t, filepath.Join(d.stage, "hello.yaml"), "again", "true")
	wf, err := d.relocate(scripts)(t.TempDir())
	if err != nil {
		t.Fatalf("relocate: %v", err)
	}
	if !wf.Step("again").AllowPRMerge {
		t.Errorf("again = %+v", wf.Step("again"))
	}
}

// ワークスペースの定義で始めた実行の llm のステップには、gh pr merge の拒否を渡す。システムの ticket-light を置き換える名前と、
// ステップの名前 merge（宣言の無い前の実行を許す移行の扱いが見る名前）でも同じ。
func TestWorkspaceFlowLLMStepsMayNotMergePR(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	src := f.placeFlow("hello", "ticket-light")
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, src, strings.NewReplacer("  again:\n", "  merge:\n", "{ goto: again }", "{ goto: merge }").Replace(string(data)), 0o644)
	f.respond(1, syncResolved(0.2))
	f.respond(2, syncResolved(0.3))
	d, errOut, code := f.startFlow("ticket-light")
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
	}
	id := *d.RunID
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	f.resumeGo(id)
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)
	for _, step := range []string{"greet", "merge"} {
		assertDenied(t, step, f.claudeArgvForStep(id, step), true)
	}
}

// システムのすべての定義は、flow export で書き出すと allow_pr_merge のキーを含まず、書き出した直後のまま flow check を通る。
func TestEveryExportedBuiltinHasNoAllowPRMergeAndPassesTheCheck(t *testing.T) {
	t.Parallel()
	names := embeddedNames()
	if len(names) == 0 {
		t.Fatal("no embedded flow")
	}
	f := newFixture(t, "5.3.0")
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			env, out, errb := f.env()
			if code := Export(env, name); code != ExitOK {
				t.Fatalf("export exit %d\n%s", code, errb)
			}
			dst := strings.TrimSpace(out.String())
			defer func() { _ = os.Remove(dst) }()
			data, err := os.ReadFile(dst)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "allow_pr_merge") {
				t.Errorf("%s mentions allow_pr_merge", dst)
			}
			env, out, errb = f.env()
			if code := Check(env, CheckOptions{Names: []string{name}, JSON: true}); code != ExitOK {
				t.Fatalf("check exit %d\n%s\n%s", code, out, errb)
			}
			// システムではなく、書き出したファイルを検査している。
			if !strings.Contains(out.String(), `"source": "workspace"`) {
				t.Errorf("check did not read the exported file:\n%s", out)
			}
		})
	}
}
