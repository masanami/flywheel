package flow

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// システムのフローの名前の変更（flywheel#1867）。古い名前で頼んでも、いまの名前のシステムの定義で動く・読める。

// renamedCases は、本物の読み替えの表に入っているべき古い名前 → いまの名前。
var renamedCases = map[string]string{
	"ticket":          "impl-heavy",
	"ticket-light":    "impl",
	"ticket-light-v2": "impl",
	"ticket-v2":       "impl-heavy",
	"ticket-minimal":  "impl-minimal",
	"reflect":         "merge-to-default",
	"reflect-codex":   "merge-to-default-codex",
	// Codex 主体の 4 本（引退。Codex 主体の形へ読み替える）
	"ticket-codex":                     "impl-heavy-codex",
	"ticket-codex-claude-review":       "impl-heavy-codex",
	"ticket-light-codex":               "impl-codex",
	"ticket-light-codex-claude-review": "impl-codex",
}

// 本物の資材には古い名前の定義が無く、読み替え先のいまの名前の定義がある。主の AI が codex なら、読み替えた先をさらに Codex 主体の版へ選ぶ。
func TestRenamedBuiltinsPointAtCurrentDefinitionsOnly(t *testing.T) {
	t.Parallel()
	if !maps2Equal(realRenamedBuiltins, renamedCases) {
		t.Fatalf("renamed builtins = %v, want %v", realRenamedBuiltins, renamedCases)
	}
	for old, current := range realRenamedBuiltins {
		if _, err := fs.Stat(realAssetsFS, "workflows/"+old+".yaml"); err == nil {
			t.Errorf("the retired name %s is still a builtin", old)
		}
		if _, err := fs.Stat(realAssetsFS, "workflows/"+current+".yaml"); err != nil {
			t.Errorf("%s reads as %s, which is not a builtin: %v", old, current, err)
		}
	}
	for old, want := range map[string]string{"ticket": "impl-heavy-codex", "ticket-v2": "impl-heavy-codex", "ticket-light": "impl-codex", "ticket-codex": "impl-heavy-codex", "ticket-light-codex-claude-review": "impl-codex",
		"ticket-light-v2": "impl-codex", "reflect": "merge-to-default-codex", "reflect-codex": "merge-to-default-codex", "ticket-minimal": "impl-minimal"} {
		got, err := builtinForEngine(realRenamedBuiltins[old], "codex")
		if err != nil || got != want {
			t.Errorf("codex: %s runs as %q (%v), want %s", old, got, err, want)
		}
	}
	// 試験の間だけ外している引退したフロー（retired_fixture_test.go）のほかは、試験の中でも同じ表で読み替える。
	for old, current := range renamedCases {
		if slices.Contains(retiredFixtureNames, old) {
			continue
		}
		if got := currentBuiltinName(old); got != current {
			t.Errorf("currentBuiltinName(%s) = %s, want %s", old, got, current)
		}
	}
}

func maps2Equal(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// flow list は古い名前を出さない（本物の資材の一覧と、試験の資材での一覧）。
func TestFlowListDoesNotShowRenamedNames(t *testing.T) {
	t.Parallel()
	entries, err := fs.ReadDir(realAssetsFS, "workflows")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".yaml"); ok {
			if _, old := realRenamedBuiltins[name]; old {
				t.Errorf("the builtin list has the old name %s", name)
			}
		}
	}
	f := newFixture(t, "5.3.0")
	for _, d := range f.listFlows() {
		name, _ := d["name"].(string)
		if _, old := renamedBuiltins[name]; old {
			t.Errorf("flow list shows the old name %s", name)
		}
	}
	for _, current := range []string{"impl", "impl-heavy", "impl-minimal", "merge-to-default", "merge-to-default-codex"} {
		listed(t, f.listFlows(), current)
	}
}

// flow check に古い名前を渡すと、いまの名前のシステムの定義を検査して通り、古い名前だという知らせを出す。
// flow show も、いまの名前の定義を読む。主の AI が codex なら、読み替えた先の Codex 主体の版を検査する。
func TestOldNamesCheckAndShowTheCurrentBuiltin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	for old, current := range renamedCases {
		if slices.Contains(retiredFixtureNames, old) {
			continue
		}
		d := f.checkName(old)
		if !d.OK || d.Source != runstate.DefinitionBuiltin {
			t.Errorf("check %s: ok %v source %s problems %+v", old, d.OK, d.Source, d.Problems)
		}
		notice := false
		for _, n := range d.Notices {
			notice = notice || (strings.Contains(n.Message, "古い名前") && strings.Contains(n.Message, current))
		}
		if !notice {
			t.Errorf("check %s: no notice of the current name %s: %+v", old, current, d.Notices)
		}
		if got := f.showFlow(old)["name"]; got != current {
			t.Errorf("show %s: name %v, want %s", old, got, current)
		}
	}
	env, out, errb := f.env()
	env.PrimaryEngine = "codex"
	if code := Check(env, CheckOptions{Names: []string{"reflect"}}); code != ExitOK {
		t.Errorf("codex: check reflect exit %d\n%s\n%s", code, out, errb)
	}
}

// ワークスペースに古い名前の定義があれば、それが先（読み替えない）。
func TestWorkspaceDefinitionWithAnOldNameIsNotRenamed(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "ticket-v2")
	d := f.checkName("ticket-v2")
	if !d.OK || d.Source != runstate.DefinitionWorkspace || d.Kind != kindNew || len(d.Notices) != 0 {
		t.Fatalf("check ticket-v2 = %+v", d)
	}
	if got := listed(t, f.listFlows(), "ticket-v2")["runs_as"]; got != "ticket-v2" {
		t.Errorf("runs_as = %v, want ticket-v2", got)
	}
	if got := f.showFlow("ticket-v2")["source"]; got != runstate.DefinitionWorkspace {
		t.Errorf("show source = %v", got)
	}
}

// 古い名前で始めた実行は、いまの名前のシステムの定義で動き、記録の定義の名前と系統の名前もいまの名前になる。
func TestStartWithAnOldNameRunsTheCurrentBuiltin(t *testing.T) {
	t.Parallel()
	for old, current := range map[string]string{"ticket-v2": "impl-heavy", "ticket-light-v2": "impl"} {
		t.Run(old, func(t *testing.T) {
			t.Parallel()
			var f *fixture
			var extra []string
			if current == "impl" {
				f, extra = newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
				f.addDispatchableCI()
			} else {
				f = newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
			}
			id := f.startV2Named(old, extra...)
			w := waitEnd(f, id)
			if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "review" {
				f.dumpRun(id)
				t.Fatalf("state %s (%s), want waiting at review", w.State, w.Summary)
			}
			st := f.load(id)
			if st.Workflow.ID != current || filepath.Base(st.Workflow.Path) != current+".yaml" {
				t.Errorf("workflow = %+v, want %s", st.Workflow, current)
			}
			if st.Definition == nil || st.Definition.Source != runstate.DefinitionBuiltin || st.Definition.Lineage != current {
				t.Errorf("definition = %+v", st.Definition)
			}
		})
	}
}

// 名前を変える前に始めた実行（記録の定義の名前とパスが古い名前で、古い版の資材の写しに古い名前の定義が残っている）は、
// いまのバイナリでも記録した定義で再開して終えられる。
func TestRunStartedWithAnOldNameResumesWithItsOwnDefinition(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	id := f.startV2("uses_integration=true", "challenge_id=C-1")
	f.reviewWait(id)
	f.recordAsOldName(id, "ticket-v2")
	if st := f.load(id); st.Workflow.ID != "ticket-v2" {
		t.Fatalf("recorded workflow = %+v", st.Workflow)
	}

	head := f.originHead()
	git(t, f.origin, "update-ref", "refs/pull/7/head", head)
	f.ghFile("pr-view.json", prViewJSON("OPEN", head, integrationBase, false))
	f.respond(5, claudeStructured(map[string]any{"outcome": "approve", "summary": "確かめた", "reviewed_head": head}, 0.5))
	f.ghFile("merge.then", prViewJSON("MERGED", head, integrationBase, false))
	f.ready(id)
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)
	f.assertPath(id, "merge-review:approve→merge", "merge:landed→cleanup")
	if st := f.load(id); st.Workflow.ID != "ticket-v2" {
		t.Errorf("the resumed run records %s", st.Workflow.ID)
	}
}

// recordAsOldName は、実行 id の記録を「名前を変える前の版で、old の名前で始めた」形に書き換える。いまの資材の写しを別の場所
// （古い版の写し）へ写し、記録した定義を old の名前のファイル（id も old）に置き換えて、いまの名前のファイルを消す。
func (f *fixture) recordAsOldName(id, old string) {
	f.t.Helper()
	st := f.load(id)
	current := st.Workflow.ID
	dir := filepath.Join(f.ws, ".flywheel", "flow", "runtime", "before-rename", "workflows")
	if err := os.CopyFS(dir, os.DirFS(filepath.Dir(st.Workflow.Path))); err != nil {
		f.t.Fatal(err)
	}
	data, err := os.ReadFile(st.Workflow.Path)
	if err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(dir, old+".yaml")
	writeFile(f.t, path, strings.Replace(string(data), "\nid: "+current+"\n", "\nid: "+old+"\n", 1), 0o444)
	if err := os.Remove(filepath.Join(dir, current+".yaml")); err != nil {
		f.t.Fatal(err)
	}
	wf, err := workflow.LoadAndValidate(path, workflow.Options{ScriptsDir: st.ScriptsDir})
	if err != nil {
		f.t.Fatal(err)
	}
	events := filepath.Join(runsDir(f.ws), id, runstate.EventsFile)
	b, err := os.ReadFile(events)
	if err != nil {
		f.t.Fatal(err)
	}
	out := strings.ReplaceAll(string(b), `"`+st.Workflow.Path+`"`, `"`+path+`"`)
	out = strings.ReplaceAll(out, st.Workflow.Hash, wf.Hash)
	out = strings.ReplaceAll(out, `"id":"`+current+`"`, `"id":"`+old+`"`)
	out = strings.ReplaceAll(out, `"lineage":"`+current+`"`, `"lineage":"`+old+`"`)
	writeFile(f.t, events, out, 0o644)
}

// 名前を変える前に複製した定義（派生元・系統の名前が古い名前）も、用途をいまの名前で引く。
func TestPurposeOfAnOldLineage(t *testing.T) {
	t.Parallel()
	for old, want := range map[string]string{"ticket-light-v2": PurposeImplement, "ticket-v2": PurposeImplement, "ticket-minimal": PurposeImplement,
		"reflect": PurposePromote, "reflect-codex": PurposePromote, "impl": PurposeImplement} {
		if got := purposeOf(old); got == nil || *got != want {
			t.Errorf("purposeOf(%s) = %v, want %s", old, got, want)
		}
	}
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("old-copy")
	writeFile(t, filepath.Join(dir, "flow.json"), `{"derived_from": {"name": "ticket-light-v2", "source": "builtin", "lineage": "ticket-light-v2"}}`, 0o644)
	got := listed(t, f.listFlows(), "old-copy")
	if got["purpose"] != PurposeImplement || got["lineage"] != "ticket-light-v2" || got["derived_state"] != derivedFound {
		t.Errorf("old-copy = purpose %v lineage %v derived_state %v", got["purpose"], got["lineage"], got["derived_state"])
	}
}

// flow list の renamed_from は、その行のフローへ読み替わる古い名前を表（names.go）から返す。ワークスペースに同じ名前の定義がある
// 古い名前は含まず（その名前は自分の行を持つ）、古い名前の無い行は []。
func TestListRenamedFrom(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	// このフィクスチャのワークスペースには、引退した名前の定義（ticket・ticket-light など）が置いてあり、古い名前と同じ名前の自作の
	// 定義として、読み替えの対象から外れる。
	flows := f.listFlows()
	names := func(name string) []string {
		var out []string
		for _, v := range listed(t, flows, name)["renamed_from"].([]any) {
			out = append(out, v.(string))
		}
		return out
	}
	if got := names("impl"); strings.Join(got, ",") != "ticket-light-v2" {
		t.Errorf("impl renamed_from = %v, want [ticket-light-v2] (ticket-light has its own definition)", got)
	}
	if got := names("impl-heavy"); strings.Join(got, ",") != "ticket-v2" {
		t.Errorf("impl-heavy renamed_from = %v", got)
	}
	if got := names("merge-to-default"); strings.Join(got, ",") != "reflect" {
		t.Errorf("merge-to-default renamed_from = %v", got)
	}
	if got := names("ticket-light"); len(got) != 0 {
		t.Errorf("ticket-light renamed_from = %v, want []", got)
	}
}
