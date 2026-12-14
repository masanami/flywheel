package flow

// flow list の派生元の欄（system_display_name・derived_state・derived_changed・diff）の試験。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copiedHello は hello を hello-copy へ複製して、複製のフォルダーを返す。
func (f *fixture) copiedHello() string {
	f.t.Helper()
	f.placeFlow("hello", "hello")
	return f.copyFlow("hello", "hello-copy")
}

// editFile は path の中身を fn で書き換える（変わらなければ試験の誤り）。
func editFile(t *testing.T, path string, fn func(string) string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := fn(string(b))
	if out == string(b) {
		t.Fatalf("%s: edit changed nothing", path)
	}
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
}

func diffOf(t *testing.T, flows []obj, name string) obj {
	t.Helper()
	d := listed(t, flows, name)["diff"]
	if d == nil {
		return nil
	}
	return d.(obj)
}

func strs(t *testing.T, v any) []string {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("not an array: %#v", v)
	}
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = e.(string)
	}
	return out
}

func assertDiff(t *testing.T, got obj, state string, removed, added, changed []string) {
	t.Helper()
	if got == nil {
		t.Fatalf("diff is null, want %s", state)
	}
	if got["state"] != state {
		t.Errorf("diff.state = %v, want %s (%v)", got["state"], state, got)
	}
	for key, want := range map[string][]string{"removed": removed, "added": added, "changed": changed} {
		if g := strs(t, got[key]); strings.Join(g, ",") != strings.Join(want, ",") {
			t.Errorf("diff.%s = %v, want %v", key, g, want)
		}
	}
}

// 複製した後に定義を変えていなければ「差なし」。派生元は見つかり、ハッシュは変わっていない。
func TestFlowListDiffSameRightAfterCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.copiedHello()
	d := listed(t, f.listFlows(), "hello-copy")
	assertDiff(t, d["diff"].(obj), "same", nil, nil, nil)
	if d["derived_state"] != "found" || d["derived_changed"] != false {
		t.Errorf("derived_state/changed = %v / %v", d["derived_state"], d["derived_changed"])
	}
}

// 派生元からステップを外した・足した・中身を変えたとき、そのステップの id が出る。
func TestFlowListDiffRemovedAddedChanged(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copiedHello()
	yaml := filepath.Join(dir, "flow.yaml")

	editFile(t, yaml, func(s string) string {
		return strings.Replace(s, "    timeout: 5m\n    on: { resolved: { done: greeted }", "    timeout: 9m\n    on: { resolved: { done: greeted }", 1)
	})
	assertDiff(t, diffOf(t, f.listFlows(), "hello-copy"), "changed", nil, nil, []string{"again"})

	editFile(t, yaml, func(s string) string {
		return s + "  extra:\n    kind: gate\n    type: input\n    decider: any\n    requested_action: more\n    inputs: [go]\n    on:\n      go: { done: more }\n"
	})
	assertDiff(t, diffOf(t, f.listFlows(), "hello-copy"), "changed", nil, []string{"extra"}, []string{"again"})

	editFile(t, yaml, func(s string) string {
		i := strings.Index(s, "  wait:\n")
		j := strings.Index(s, "  again:\n")
		return s[:i] + s[j:]
	})
	assertDiff(t, diffOf(t, f.listFlows(), "hello-copy"), "changed", []string{"wait"}, []string{"extra"}, []string{"again"})
}

// ステップが指す指示文の中身だけを変えたら、そのステップが「変えた」に入る（定義の YAML は同じ）。
func TestFlowListDiffPromptOnlyChangeCountsAsChanged(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copiedHello()
	editFile(t, filepath.Join(dir, "prompts", "hello.md"), func(s string) string { return s + "\n足した一行\n" })
	assertDiff(t, diffOf(t, f.listFlows(), "hello-copy"), "changed", nil, nil, []string{"again"})
}

// サブエージェントの控え（agents/）を書き換えても、差には出ない。
func TestFlowListDiffIgnoresAgentCopies(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copiedHello()
	writeFile(t, filepath.Join(dir, "agents", "feature-implementer.md"), "書き換えた控え\n", 0o644)
	assertDiff(t, diffOf(t, f.listFlows(), "hello-copy"), "same", nil, nil, nil)
}

// 派生元が複製の後に変わっても（flywheel を上げたときと同じ）、手を入れていない複製は「差なし」のまま。変わったことは derived_changed に出る。
func TestFlowListDiffStaysSameWhenTheSourceChangesAfterTheCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.copiedHello()
	editFile(t, filepath.Join(FlowsDir(f.ws), "hello.yaml"), func(s string) string { return strings.Replace(s, "timeout: 5m", "timeout: 7m", 1) })
	flows := f.listFlows()
	d := listed(t, flows, "hello-copy")
	assertDiff(t, d["diff"].(obj), "same", nil, nil, nil)
	if d["derived_state"] != "found" || d["derived_changed"] != true {
		t.Errorf("derived_state/changed = %v / %v", d["derived_state"], d["derived_changed"])
	}
}

// 派生元が無い（消された）・構文を読めないとき、差は「派生元を読めない」。見つからない派生元は derived_changed が null。
func TestFlowListDiffUnreadableSource(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.copiedHello()
	src := filepath.Join(FlowsDir(f.ws), "hello.yaml")

	if err := os.WriteFile(src, []byte("steps: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := listed(t, f.listFlows(), "hello-copy")
	assertDiff(t, d["diff"].(obj), "unreadable", nil, nil, nil)
	if d["derived_state"] != "unreadable" || d["derived_changed"] != nil {
		t.Errorf("derived_state/changed = %v / %v", d["derived_state"], d["derived_changed"])
	}

	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	d = listed(t, f.listFlows(), "hello-copy")
	assertDiff(t, d["diff"].(obj), "unreadable", nil, nil, nil)
	if d["derived_state"] != "not_found" || d["derived_changed"] != nil {
		t.Errorf("derived_state/changed = %v / %v", d["derived_state"], d["derived_changed"])
	}
	// 記録の派生元の内部の名前は残る。
	if from := d["derived_from"].(obj); from["name"] != "hello" {
		t.Errorf("derived_from = %v", from)
	}
}

// 派生元の記録が無い定義は、派生元の欄も差も null。記録にハッシュが無ければ derived_changed は null。
func TestFlowListWithoutDerivedRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	f.folderFlow("tom-standard") // flow.json が無い
	for _, name := range []string{"hello", "tom-standard", "ticket"} {
		d := listed(t, f.listFlows(), name)
		if d["derived_state"] != nil || d["derived_changed"] != nil || d["diff"] != nil {
			t.Errorf("%s: derived_state/changed/diff = %v / %v / %v", name, d["derived_state"], d["derived_changed"], d["diff"])
		}
	}

	dir := f.copiedHello()
	editFile(t, filepath.Join(dir, "flow.json"), func(s string) string {
		i := strings.Index(s, `"content_sha256"`)
		j := strings.Index(s[i:], "\n")
		return s[:i] + `"content_sha256": "",` + s[i+j:]
	})
	d := listed(t, f.listFlows(), "hello-copy")
	if d["derived_state"] != "found" || d["derived_changed"] != nil {
		t.Errorf("without a recorded hash: %v / %v", d["derived_state"], d["derived_changed"])
	}
}

// 複製の元がシステムのフローでも比べられ、システムの表示名は system_display_name で引ける
// （同じ名前で置き換える定義の行からも引ける）。システムに無い名前は null。
func TestFlowListSystemDisplayName(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	f.folderFlow("impl") // システムと同じ名前の置き換え
	flows := f.listFlows()
	if got := listed(t, flows, "impl"); got["kind"] != "replace" || got["system_display_name"] != "標準" {
		t.Errorf("impl kind/system_display_name = %v / %v", got["kind"], got["system_display_name"])
	}
	if got := listed(t, flows, "impl-heavy")["system_display_name"]; got != "重い" {
		t.Errorf("impl-heavy system_display_name = %v", got)
	}
	if got := listed(t, flows, "hello")["system_display_name"]; got != nil {
		t.Errorf("hello system_display_name = %v", got)
	}
}

// 誤りの件数（problem_count）は、同じ定義の flow check の誤りの数と一致する。検査を行えないときは null。
func TestFlowListProblemCountEqualsFlowCheck(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("broken")
	if err := os.Remove(filepath.Join(dir, "prompts", "hello.md")); err != nil {
		t.Fatal(err)
	}
	editFile(t, filepath.Join(dir, "flow.yaml"), func(s string) string {
		return strings.Replace(s, "budget_usd: 1\n    timeout: 5m\n    on: { resolved: { done", "budget_usd: -1\n    timeout: 5m\n    on: { resolved: { done", 1)
	})
	editFile(t, filepath.Join(dir, "flow.yaml"), func(s string) string { return strings.Replace(s, "timeout: 5m", "timeout: bogus", 1) })
	check := f.checkName("broken")
	if check.OK || len(check.Problems) < 2 {
		t.Fatalf("want a definition with several problems, got %+v", check.Problems)
	}
	if got := listed(t, f.listFlows(), "broken")["problem_count"]; got != float64(len(check.Problems)) {
		t.Errorf("problem_count = %v, flow check has %d", got, len(check.Problems))
	}
	if got := listed(t, f.listFlows(), "ticket")["problem_count"]; got != float64(0) {
		t.Errorf("ticket problem_count = %v", got)
	}
	// プラグインが無く検査を行えないときは、件数でなく null。
	for _, d := range f.listFlowsWith(noPlugin) {
		if d["problem_count"] != nil || d["unchecked_reason"] == nil {
			t.Errorf("%v: problem_count/unchecked_reason = %v / %v", d["name"], d["problem_count"], d["unchecked_reason"])
		}
	}
}

// origin/ に定義はあるが、ステップが指す指示文の控えが無いとき、控えを読めないものとして、いまの派生元と比べる
// （指示文を空と取り違えて、手を入れていないステップを「変えた」にしない）。
func TestFlowListDiffFallsBackToTheSourceWhenAnOriginPromptIsMissing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copiedHello()
	if err := os.Remove(filepath.Join(dir, "origin", "prompts", "hello.md")); err != nil {
		t.Fatal(err)
	}
	assertDiff(t, diffOf(t, f.listFlows(), "hello-copy"), "same", nil, nil, nil)
}

// 一覧の runs_as は、その名前で始めるときに動く定義の名前。主の AI が codex なら、組み込みは読み替え先の名前、
// ワークスペースに同じ名前の定義があればその名前（読み替えない）。claude ならどれも自分の名前。
func TestFlowListRunsAs(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	f.folderFlow("ticket-light") // 組み込みを置き換える
	codex := func(e *Env) { e.PrimaryEngine = "codex" }
	flows := f.listFlowsWith(codex)
	for name, want := range map[string]string{"impl-heavy": "ticket-codex", "impl": "ticket-light-codex", "ticket-light": "ticket-light", "hello": "hello", "ticket-codex": "ticket-codex", "merge-to-default": "merge-to-default-codex"} {
		if got := listed(t, flows, name)["runs_as"]; got != want {
			t.Errorf("codex: %s runs_as = %v, want %s", name, got, want)
		}
	}
	for _, d := range f.listFlows() {
		if d["runs_as"] != d["name"] {
			t.Errorf("claude: %v runs_as = %v", d["name"], d["runs_as"])
		}
	}
}
