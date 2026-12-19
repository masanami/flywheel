package flow

// 読み取りの口（flywheel flow list・flow show）の試験。出力は JSON の形そのもの（キーの名前）を確かめるので、
// 出力の型ではなく map へ読み込む。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/assets"
)

type obj = map[string]any

// listFlows は flow list を呼び、終了コード 0 を確かめて、flows の並びを返す。
func (f *fixture) listFlows() []obj {
	f.t.Helper()
	return f.listFlowsWith(func(*Env) {})
}

func (f *fixture) listFlowsWith(set func(*Env)) []obj {
	f.t.Helper()
	env, out, errb := f.env()
	set(&env)
	if code := List(env); code != ExitOK {
		f.t.Fatalf("flow list: exit %d\n%s", code, errb.String())
	}
	var doc struct {
		Flows []obj `json:"flows"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		f.t.Fatalf("flow list: %v\n%s", err, out.String())
	}
	return doc.Flows
}

// listed は flow list の name の 1 件を返す（ちょうど 1 件でなければ失敗）。
func listed(t *testing.T, flows []obj, name string) obj {
	t.Helper()
	var found []obj
	for _, fl := range flows {
		if fl["name"] == name {
			found = append(found, fl)
		}
	}
	if len(found) != 1 {
		t.Fatalf("flow list has %d entries of %q", len(found), name)
	}
	return found[0]
}

// showFlow は flow show を呼び、終了コード 0 を確かめて、出力を返す。
func (f *fixture) showFlow(name string) obj {
	f.t.Helper()
	return f.showFlowWith(name, func(*Env) {})
}

func (f *fixture) showFlowWith(name string, set func(*Env)) obj {
	f.t.Helper()
	env, out, errb := f.env()
	set(&env)
	if code := Show(env, name); code != ExitOK {
		f.t.Fatalf("flow show %s: exit %d\n%s", name, code, errb.String())
	}
	var doc obj
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		f.t.Fatalf("flow show %s: %v\n%s", name, err, out.String())
	}
	return doc
}

func objects(t *testing.T, v any) []obj {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("not a list: %#v", v)
	}
	out := make([]obj, len(list))
	for i, e := range list {
		m, ok := e.(obj)
		if !ok {
			t.Fatalf("not an object: %#v", e)
		}
		out[i] = m
	}
	return out
}

func stepOf(t *testing.T, doc obj, id string) obj {
	t.Helper()
	for _, s := range objects(t, doc["steps"]) {
		if s["id"] == id {
			return s
		}
	}
	t.Fatalf("no step %q in %v", id, doc["steps"])
	return nil
}

func keysOf(m obj) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func assertKeys(t *testing.T, what string, m obj, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := keysOf(m); !slices.Equal(got, want) {
		t.Errorf("%s keys = %v, want %v", what, got, want)
	}
}

// compact は v を 1 行の JSON にする（キーは辞書順）。
func compact(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ---- 表示名 ----

// フォルダーの形の定義の flow.json の display_name は、flow list と flow show の display_name に出る。
func TestFlowListAndShowUseTheDisplayNameOfFlowJSON(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	writeFile(t, filepath.Join(dir, "flow.json"), `{"display_name": "Tom 用の標準", "derived_from": {"name": "ticket", "display_name": "標準",
		"source": "builtin", "layout": "builtin", "content_sha256": "abc", "lineage": "ticket", "flywheel_version": "v1", "copied_at": "2026-12-10T01:02:03Z"}}`, 0o644)

	wantFrom := `{"content_sha256":"abc","copied_at":"2026-12-10T01:02:03Z","display_name":"標準","flywheel_version":"v1","layout":"builtin","lineage":"ticket","name":"ticket","source":"builtin"}`
	for what, d := range map[string]obj{"list": listed(t, f.listFlows(), "tom-standard"), "show": f.showFlow("tom-standard")} {
		if d["display_name"] != "Tom 用の標準" || d["lineage"] != "ticket" {
			t.Errorf("%s: display_name %v lineage %v", what, d["display_name"], d["lineage"])
		}
		if got := compact(t, d["derived_from"]); got != wantFrom {
			t.Errorf("%s: derived_from = %s", what, got)
		}
	}
}

// ファイルの形の定義と、flow.json の無いフォルダーの形の定義の表示名は、内部の名前。派生元は null。
func TestFlowDisplayNameDefaultsToTheInternalName(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	f.folderFlow("tom-standard")
	f.folderFlow("ticket") // システムの置き換えは、システムの表示名を引き継がない
	flows := f.listFlows()
	for _, name := range []string{"hello", "tom-standard", "ticket"} {
		for what, d := range map[string]obj{"list": listed(t, flows, name), "show": f.showFlow(name)} {
			if v, has := d["derived_from"]; d["display_name"] != name || d["lineage"] != name || !has || v != nil {
				t.Errorf("%s %s: display_name %v lineage %v derived_from %v", what, name, d["display_name"], d["lineage"], v)
			}
		}
	}
}

// システムの表示名は、impl が「標準」、impl-heavy が「重い」、ほかは内部の名前。
func TestFlowBuiltinDisplayNames(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	flows := f.listFlows()
	for _, name := range embeddedNames() {
		want := map[string]string{"impl": "標準", "impl-heavy": "重い"}[name]
		if want == "" {
			want = name
		}
		if got := listed(t, flows, name)["display_name"]; got != want {
			t.Errorf("list %s: display_name = %v, want %s", name, got, want)
		}
		if got := f.showFlow(name)["display_name"]; got != want {
			t.Errorf("show %s: display_name = %v, want %s", name, got, want)
		}
	}
}

// ---- #1254 のハッシュ ----

// フォルダーの形の定義で、<フォルダー>/prompts/ の指示文の中身だけを変えると、ハッシュが変わる。
func TestFlowContentHashFollowsTheFolderPrompts(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	before := f.showFlow("tom-standard")["content_sha256"]
	writeFile(t, filepath.Join(dir, "prompts", "hello.md"), "FOLDER-HELLO-PROMPT changed\n", 0o644)
	after := f.showFlow("tom-standard")["content_sha256"]
	if before == "" || after == "" || before == after {
		t.Errorf("content_sha256 before %v after %v, want two different hashes", before, after)
	}
	if got := listed(t, f.listFlows(), "tom-standard")["content_sha256"]; got != after {
		t.Errorf("list content_sha256 = %v, want %v", got, after)
	}
}

// フォルダーの形の定義のハッシュは、共有の置き場やシステムの同じ名前の指示文の中身を変えても変わらない。
// agents/ と origin/ の中身も入らない。
func TestFlowContentHashIgnoresSharedAndBuiltinPrompts(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	// sync-resolve.md はシステムと同じ名前。hello.md は共有の置き場にも置く。
	shared := filepath.Join(FlowsDir(f.ws), "prompts")
	writeFile(t, filepath.Join(shared, "hello.md"), "SHARED-1\n", 0o644)
	writeFile(t, filepath.Join(shared, "sync-resolve.md"), "SHARED-1\n", 0o644)
	before := f.showFlow("tom-standard")["content_sha256"]
	writeFile(t, filepath.Join(shared, "hello.md"), "SHARED-2\n", 0o644)
	writeFile(t, filepath.Join(shared, "sync-resolve.md"), "SHARED-2\n", 0o644)
	writeFile(t, filepath.Join(dir, "origin", "prompts", "hello.md"), "ORIGIN\n", 0o644)
	writeFile(t, filepath.Join(dir, "agents", "x.md"), "AGENT\n", 0o644)
	if after := f.showFlow("tom-standard")["content_sha256"]; before == "" || after != before {
		t.Errorf("content_sha256 changed from %v to %v by the shared prompts", before, after)
	}

	// システムの指示文の中身だけが違う資材で解決しても、同じ値になる。
	env, _, _ := f.env()
	env = env.withDefaults()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	changed := filepath.Join(t.TempDir(), "workflows")
	if err := copyTree(layout.WorkflowDir, changed); err != nil {
		t.Fatal(err)
	}
	builtinPrompt := filepath.Join(changed, "prompts", "sync-resolve.md")
	if err := os.Remove(builtinPrompt); err != nil {
		t.Fatal(err)
	}
	writeFile(t, builtinPrompt, "BUILTIN changed\n", 0o644)
	plugin, err := ResolvePlugin(env.Getenv, env.LookPath)
	if err != nil {
		t.Fatal(err)
	}
	d, err := resolveDefinition(f.ws, "tom-standard", changed, plugin.ScriptsDir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.cleanup()
	if d.ContentSHA256 != before {
		t.Errorf("content hash with a changed builtin prompt = %s, want %v", d.ContentSHA256, before)
	}
}

// flow list と flow show の content_sha256 は、同じ定義で始めた実行が記録する #1254 のハッシュと同じ。
func TestFlowContentHashEqualsTheOneTheRunRecords(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"tom-standard", "hello"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			if name == "hello" {
				f.placeFlow("hello", "hello")
			} else {
				f.folderFlow(name)
			}
			list := listed(t, f.listFlows(), name)["content_sha256"]
			show := f.showFlow(name)["content_sha256"]
			f.respond(1, syncResolved(0.2))
			d, errOut, code := f.startFlow(name)
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start exit %d (%+v)\n%s", code, d, errOut)
			}
			f.waitState(*d.RunID, "waiting")
			f.waitRunnerExit(*d.RunID)
			recorded := f.load(*d.RunID).Definition.ContentSHA256
			if recorded == "" || list != recorded || show != recorded {
				t.Errorf("list %v show %v run %q, want the same hash", list, show, recorded)
			}
		})
	}
	t.Run("builtin", func(t *testing.T) {
		f := newFixture(t, "5.3.0")
		list := listed(t, f.listFlows(), "ticket")["content_sha256"]
		show := f.showFlow("ticket")["content_sha256"]
		recorded := f.load(f.runToReview()).Definition.ContentSHA256
		if recorded == "" || list != recorded || show != recorded {
			t.Errorf("list %v show %v run %q, want the same hash", list, show, recorded)
		}
	})
}

// ---- flow list ----

// flow list はシステムとワークスペースのフローを内部の名前の昇順に、1 つの名前に 1 件返す。
func TestFlowListReturnsEveryNameOnceInOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	f.placeFlow("hello", "zzz-last")
	f.folderFlow("aaa-first")
	f.folderFlow("ticket")                                                            // システムと同じ名前
	f.placeFlow("hello", "both")                                                      // ファイルの形と
	f.folderFlow("both")                                                              // フォルダーの形の両方
	writeFile(t, filepath.Join(FlowsDir(f.ws), "prompts", "flow.yaml"), "x\n", 0o644) // 共有の置き場はフローでない

	var names []string
	for _, fl := range f.listFlows() {
		names = append(names, fl["name"].(string))
	}
	want := append(embeddedNames(), "hello", "zzz-last", "aaa-first", "both")
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("names = %v\nwant %v", names, want)
	}
}

// 各件は決まったキーを持ち、出どころ・種類・置き場の形・パスを返す。
func TestFlowListEntryHasEveryField(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	file := f.placeFlow("hello", "hello")
	folder := filepath.Join(f.folderFlow("tom-standard"), "flow.yaml")
	flows := f.listFlows()
	for _, fl := range flows {
		assertKeys(t, fl["name"].(string), fl, "name", "display_name", "source", "kind", "layout", "path", "description",
			"derived_from", "lineage", "upstream_newer", "purpose", "engine", "ok", "problems", "problem_count", "unchecked_reason", "readable", "content_sha256", "sha256", "version",
			"system_display_name", "derived_state", "derived_changed", "diff", "runs_as", "renamed_from")
	}
	for name, want := range map[string][4]string{
		"ticket":       {"builtin", "builtin", "builtin", ""},
		"hello":        {"workspace", "new", "file", file},
		"tom-standard": {"workspace", "new", "folder", folder},
	} {
		d := listed(t, flows, name)
		got := [4]string{d["source"].(string), d["kind"].(string), d["layout"].(string), d["path"].(string)}
		if got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
		if d["ok"] != true || compact(t, d["problems"]) != "[]" || d["description"] == "" || d["sha256"] == "" || d["content_sha256"] == "" {
			t.Errorf("%s = %v", name, d)
		}
	}
	// いまのハッシュ（sha256）は flow check の値のまま。
	if got, want := listed(t, flows, "hello")["sha256"], f.checkName("hello").SHA256; got != want {
		t.Errorf("sha256 = %v, want %s", got, want)
	}
}

// ワークスペースの定義がシステムと同じ名前なら、ワークスペースの 1 件だけが replace で出る。
func TestFlowListShowsOnlyTheWorkspaceReplacement(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("ticket")
	d := listed(t, f.listFlows(), "ticket")
	if d["kind"] != "replace" || d["source"] != "workspace" || d["path"] != filepath.Join(dir, "flow.yaml") {
		t.Errorf("ticket = %v", d)
	}
}

// 検査を通らない定義も出て、ok は false、ハッシュと説明は空。終了コードは 0。
func TestFlowListIncludesInvalidDefinitionsAndExitsZero(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("broken")
	if err := os.Remove(filepath.Join(dir, "prompts", "hello.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(FlowsDir(f.ws), "syntax.yaml"), "not: [valid\n", 0o644)
	writeFile(t, filepath.Join(FlowsDir(f.ws), "Bad_Name.yaml"), "x\n", 0o644)
	flows := f.listFlows() // 終了コード 0 を確かめる
	for _, name := range []string{"broken", "syntax", "Bad_Name"} {
		d := listed(t, flows, name)
		if d["ok"] != false || d["content_sha256"] != "" || d["sha256"] != "" || d["description"] != "" {
			t.Errorf("%s = %v", name, d)
		}
		ps := objects(t, d["problems"])
		if len(ps) == 0 {
			t.Fatalf("%s has no problems", name)
		}
		assertKeys(t, "problem", ps[0], "file", "line", "message")
	}
	if listed(t, flows, "ticket")["ok"] != true {
		t.Error("a broken workspace definition must not fail the builtin")
	}
}

// ---- flow show ----

// flow show はステップを定義の宣言順に、決まったキーで返す。
func TestFlowShowReturnsTheStepsInDeclarationOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	path := f.placeFlow("hello", "hello")
	d := f.showFlow("hello")
	assertKeys(t, "show", d, "name", "display_name", "source", "kind", "layout", "path", "description", "derived_from", "lineage", "upstream_newer",
		"purpose", "engine", "content_sha256", "sha256", "check", "limits", "steps", "version", "definition_version", "skills")
	if d["name"] != "hello" || d["path"] != path || d["description"] != "ワークスペースの定義の試験" {
		t.Errorf("show = %v", d)
	}
	// 予算の上限（limits.budget_usd）は出さない。
	if got := compact(t, d["limits"]); got != `[]` {
		t.Errorf("limits = %s", got)
	}
	var ids []string
	for _, s := range objects(t, d["steps"]) {
		ids = append(ids, s["id"].(string))
		assertKeys(t, "step", s, "id", "kind", "description", "engine", "prompt", "agent", "select_value", "transitions",
			"budget_usd", "timeout", "timeout_seconds", "contract_kind", "observe", "run", "allow_pr_merge", "subagents", "skills")
	}
	if want := []string{"greet", "wait", "again"}; !slices.Equal(ids, want) {
		t.Errorf("step ids = %v, want %v", ids, want)
	}
	greet, wait := stepOf(t, d, "greet"), stepOf(t, d, "wait")
	if greet["kind"] != "llm" || greet["engine"] != "claude" || greet["agent"] != nil || greet["select_value"] != "" {
		t.Errorf("greet = %v", greet)
	}
	if wait["kind"] != "gate" || wait["engine"] != "" || wait["prompt"] != nil || wait["agent"] != nil {
		t.Errorf("wait = %v", wait)
	}
}

const everyTransitionYAML = `schema: harness.workflow/v1
id: shapes
limits:
  budget_usd: 5
  loops: 3
steps:
  pick:
    kind: select
    description: 振り分け
    value: $inputs.mode
    on:
      zebra: work
      apple: { goto: work, limit: loops, exhausted: { fail: gave_up } }
      mango: { gate: ask }
      kiwi: { retry: 2, exhausted: work }
      fig: { done: finished }
      date: { fail: broken }
      grape: { goto: work, limit: budget_usd, exhausted: { fail: gave_up } }
  work:
    kind: llm
    engine: codex
    prompt: prompts/none.md
    on: { ok: { done: finished } }
  ask:
    kind: gate
    type: input
    decider: any
    requested_action: go on
    inputs: [go]
    on: { go: work }
`

// transitions は on の宣言順に、行き先の形・行き先・理由・上限・やり直し・尽きたときの行き先を持つ。select は振り分けの参照を持つ。
// この定義は検査を通らない（入力の宣言が無い等）が、構文が読めるのでステップを返して 0 で終わる。
func TestFlowShowTransitions(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "shapes.yaml"), everyTransitionYAML, 0o644)
	d := f.showFlow("shapes")
	if got := compact(t, d["limits"]); got != `[{"name":"loops","used_by":["pick"],"value":3}]` {
		t.Errorf("limits = %s, want the loop limits without the budget", got)
	}
	pick := stepOf(t, d, "pick")
	if pick["select_value"] != "$inputs.mode" || pick["description"] != "振り分け" || pick["engine"] != "" {
		t.Errorf("pick = %v", pick)
	}
	var got []string
	for _, tr := range objects(t, pick["transitions"]) {
		assertKeys(t, "transition", tr, "outcome", "to_kind", "to", "reason", "limit", "retry", "exhausted")
		got = append(got, compact(t, tr))
	}
	want := []string{
		`{"exhausted":null,"limit":null,"outcome":"zebra","reason":"","retry":0,"to":"work","to_kind":"step"}`,
		`{"exhausted":{"exhausted":null,"limit":null,"reason":"gave_up","retry":0,"to":"","to_kind":"fail"},"limit":{"name":"loops","value":3},"outcome":"apple","reason":"","retry":0,"to":"work","to_kind":"goto"}`,
		`{"exhausted":null,"limit":null,"outcome":"mango","reason":"","retry":0,"to":"ask","to_kind":"gate"}`,
		`{"exhausted":{"exhausted":null,"limit":null,"reason":"","retry":0,"to":"work","to_kind":"step"},"limit":null,"outcome":"kiwi","reason":"","retry":2,"to":"","to_kind":"retry"}`,
		`{"exhausted":null,"limit":null,"outcome":"fig","reason":"finished","retry":0,"to":"","to_kind":"done"}`,
		`{"exhausted":null,"limit":null,"outcome":"date","reason":"broken","retry":0,"to":"","to_kind":"fail"}`,
		// 予算の上限を遷移の上限に使っていても、金額は出さない。
		`{"exhausted":{"exhausted":null,"limit":null,"reason":"gave_up","retry":0,"to":"","to_kind":"fail"},"limit":null,"outcome":"grape","reason":"","retry":0,"to":"work","to_kind":"goto"}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("transitions =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if stepOf(t, d, "work")["engine"] != "codex" {
		t.Errorf("work = %v", stepOf(t, d, "work"))
	}
}

// llm のステップの prompt は、定義からの相対パス・読んだファイルの絶対パス・出どころを持つ。
func TestFlowShowPromptLocationAndOrigin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello") // greet はシステム、again は共有の置き場
	dir := f.folderFlow("tom-standard")

	assert := func(flowName, step, path, origin, file, content string) {
		t.Helper()
		p, ok := stepOf(t, f.showFlow(flowName), step)["prompt"].(obj)
		if !ok {
			t.Fatalf("%s.%s has no prompt", flowName, step)
		}
		assertKeys(t, "prompt", p, "path", "file", "origin", "text", "used_by")
		got, _ := p["file"].(string)
		if p["path"] != path || p["origin"] != origin || !filepath.IsAbs(got) || (file != "" && got != file) {
			t.Errorf("%s.%s prompt = %v, want %s %s %s", flowName, step, p, path, origin, file)
		}
		// 返したファイルは、コマンドが終わった後も読める。
		b, err := os.ReadFile(got)
		if err != nil || string(b) != content {
			t.Errorf("%s.%s prompt file %s: %q, %v", flowName, step, got, b, err)
		}
		if strings.HasPrefix(got, filepath.Join(f.ws, ".flywheel", "flow")+string(filepath.Separator)) {
			t.Errorf("%s.%s prompt file %s is under .flywheel/flow", flowName, step, got)
		}
	}
	read := func(p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	builtin, err := fs.ReadFile(assets.FS, "workflows/prompts/sync-resolve.md")
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(FlowsDir(f.ws), "prompts", "hello.md")
	assert("hello", "greet", "prompts/sync-resolve.md", "builtin", "", string(builtin))
	assert("hello", "again", "prompts/hello.md", "workspace_shared", shared, read(shared))
	assert("tom-standard", "greet", "prompts/sync-resolve.md", "folder", filepath.Join(dir, "prompts", "sync-resolve.md"), "FOLDER-SYNC-PROMPT\n")

	// 見つからない指示文の file は空（フォルダーの形は、共有の置き場やシステムへ落ちない）。
	if err := os.Remove(filepath.Join(dir, "prompts", "sync-resolve.md")); err != nil {
		t.Fatal(err)
	}
	p := stepOf(t, f.showFlow("tom-standard"), "greet")["prompt"].(obj)
	if p["file"] != "" || p["origin"] != "folder" {
		t.Errorf("missing prompt = %v", p)
	}
}

// agent の file は、フォルダーの形の定義でも（フォルダーの agents/ に同じ名前があっても）プラグインの定義の絶対パス。
func TestFlowShowAgentFileIsThePluginDefinition(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	src := filepath.Join(dir, "flow.yaml")
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, src, strings.Replace(string(b), "    kind: llm\n", "    kind: llm\n    agent: claude-harness:feature-implementer\n", 1), 0o644)
	writeFile(t, filepath.Join(dir, "agents", "feature-implementer.md"), "local copy\n", 0o644)
	d := f.showFlow("tom-standard")
	want := compact(t, obj{"name": "claude-harness:feature-implementer", "file": filepath.Join(f.plugin, "agents", "feature-implementer.md")})
	if got := compact(t, stepOf(t, d, "greet")["agent"]); got != want {
		t.Errorf("agent = %s, want %s (%v)", got, want, d["check"])
	}
}

// check は ok と、ファイル・行・理由の problems を持つ。検査を通らなくても構文が読めればステップを返して 0 で終わる。
func TestFlowShowCheckAndInvalidDefinition(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	path := f.placeFlow("hello", "hello")
	if got := compact(t, f.showFlow("hello")["check"]); got != `{"ok":true,"problems":[]}` {
		t.Errorf("check = %s", got)
	}

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.Replace(string(b), "go: { goto: again }", "go: { goto: nowhere }", 1), 0o644)
	d := f.showFlow("hello") // 終了コード 0 を確かめる
	check := d["check"].(obj)
	ps := objects(t, check["problems"])
	if check["ok"] != false || len(ps) == 0 {
		t.Fatalf("check = %v", check)
	}
	assertKeys(t, "problem", ps[0], "file", "line", "message")
	if ps[0]["file"] != path || ps[0]["line"].(float64) <= 0 || !strings.Contains(ps[0]["message"].(string), "nowhere") {
		t.Errorf("problem = %v", ps[0])
	}
	if len(objects(t, d["steps"])) != 3 || d["content_sha256"] != "" || d["sha256"] != "" {
		t.Errorf("show = %v", d)
	}

	// 構文が読めない定義は、ステップと上限が空の並び。
	writeFile(t, path, "not: [valid\n", 0o644)
	d = f.showFlow("hello")
	if compact(t, d["steps"]) != "[]" || compact(t, d["limits"]) != "[]" || d["check"].(obj)["ok"] != false ||
		len(objects(t, d["check"].(obj)["problems"])) == 0 {
		t.Errorf("show of unreadable = %v", d)
	}
}

// シンボリックリンクの定義は、指す先の中身を読んで出さない。
func TestFlowShowDoesNotReadThroughSymlinks(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	outside := filepath.Join(f.root, "outside.yaml")
	writeFile(t, outside, strings.Replace(everyTransitionYAML, "id: shapes", "id: linked", 1), 0o644)
	writeFile(t, filepath.Join(FlowsDir(f.ws), ".keep"), "", 0o644)
	if err := os.Symlink(outside, filepath.Join(FlowsDir(f.ws), "linked.yaml")); err != nil {
		t.Fatal(err)
	}
	d := f.showFlow("linked")
	if compact(t, d["steps"]) != "[]" || d["check"].(obj)["ok"] != false {
		t.Errorf("show of a symlink = %v", d)
	}
}

// ワークスペースにもシステムにも無い名前・規則に合わない名前は、0 以外で、標準出力に何も出さない。
func TestFlowShowUnknownNamePrintsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "Bad_Name.yaml"), "x\n", 0o644)
	for _, name := range []string{"no-such-flow", "Bad_Name", "../ticket", ""} {
		env, out, errb := f.env()
		if code := Show(env, name); code == ExitOK || out.Len() != 0 || errb.Len() == 0 {
			t.Errorf("show %q: exit %d stdout %q stderr %q", name, code, out.String(), errb.String())
		}
	}
}

// Codex を主にしたワークスペースでも、名前を読み替えない。
func TestFlowListAndShowKeepTheNameInACodexWorkspace(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	codex := func(e *Env) { e.PrimaryEngine = "codex" }
	flows := f.listFlowsWith(codex)
	for _, name := range []string{"impl-heavy", "ticket-codex"} {
		want := loadBuiltinSHA(t, name)
		if d := listed(t, flows, name); d["sha256"] != want || d["ok"] != true {
			t.Errorf("list %s = %v, want sha256 %s", name, d, want)
		}
		if d := f.showFlowWith(name, codex); d["name"] != name || d["sha256"] != want {
			t.Errorf("show %s: name %v sha256 %v, want %s (%v)", name, d["name"], d["sha256"], want, d["check"])
		}
	}
	// 検査は flow check と同じ: engine を書かないワークスペースの定義は通らない。
	file := f.placeFlow("hello", "hello")
	folder := filepath.Join(f.folderFlow("tom-standard"), "flow.yaml")
	flows = f.listFlowsWith(codex)
	for name, src := range map[string]string{"hello": file, "tom-standard": folder} {
		d := listed(t, flows, name)
		if d["ok"] != false || d["sha256"] != "" || d["content_sha256"] != "" {
			t.Errorf("%s in a codex workspace = %v", name, d)
		}
		// 誤りは、終わった後も開ける元の定義のファイルを指す。
		check := f.showFlowWith(name, codex)["check"].(obj)
		for what, ps := range map[string]any{"list": d["problems"], "show": check["problems"]} {
			for _, p := range objects(t, ps) {
				if p["file"] != src || p["line"].(float64) <= 0 {
					t.Errorf("%s %s problem = %v, want file %s", what, name, p, src)
				}
			}
		}
	}
}

// ---- 読むだけ ----

// snapshot は dir の下のすべての項目の、相対パス → 種類・権限・更新の時刻・中身。
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := e.Info()
		if err != nil {
			return err
		}
		v := fi.Mode().String() + " " + fi.ModTime().String()
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			v += " " + string(b)
		}
		out[p] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// flow list と flow show は、ワークスペース（.flywheel/flow/ を含む）の下に何も作らず、何も変えない。
// 検査のための一時の場所も残さない。
func TestFlowListAndShowDoNotWrite(t *testing.T) {
	// 順番のまま（t.Parallel() を付けない）: TMPDIR をこのプロセスの環境から読む製品のコード（os.TempDir）に、一時の場所を残さないことを確かめる試験なので、このプロセスの環境に t.Setenv で置くしかない。
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	f.folderFlow("tom-standard")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "syntax.yaml"), "not: [valid\n", 0o644)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	before := snapshot(t, f.ws)

	f.listFlows()
	for _, name := range []string{"hello", "tom-standard", "syntax", "ticket"} {
		f.showFlow(name)
	}
	env, _, _ := f.env()
	Show(env, "no-such-flow")

	after := snapshot(t, f.ws)
	for p, v := range after {
		if before[p] != v {
			t.Errorf("created or changed: %s", p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			t.Errorf("removed: %s", p)
		}
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

// ---- プラグインを解決できないとき ----

func noPlugin(e *Env) {
	e.LookPath = func(string) (string, error) { return "", ErrLauncherNotFound }
}

// プラグインを解決できなくても、flow list は JSON を出して 0 で終わり、各定義の ok を false にして理由を入れる。
func TestFlowListWithoutThePlugin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.folderFlow("tom-standard")
	writeFile(t, filepath.Join(dir, "flow.json"), `{"display_name": "Tom 用の標準"}`, 0o644)
	flows := f.listFlowsWith(noPlugin)
	if len(flows) != len(embeddedNames())+1 {
		t.Fatalf("flows = %d", len(flows))
	}
	for _, d := range flows {
		if d["ok"] != false || d["content_sha256"] != "" || d["sha256"] != "" || !strings.Contains(compact(t, d["problems"]), LauncherName) {
			t.Errorf("%v = %v", d["name"], d)
		}
	}
	if d := listed(t, flows, "tom-standard"); d["display_name"] != "Tom 用の標準" || d["kind"] != "new" || d["layout"] != "folder" {
		t.Errorf("tom-standard = %v", d)
	}
	if listed(t, flows, "impl")["display_name"] != "標準" {
		t.Error("the builtin display name must not depend on the plugin")
	}
}

// プラグインを解決できなくても、flow show は JSON を出して 0 で終わり、check.ok を false にして理由を入れる。
func TestFlowShowWithoutThePlugin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	for _, name := range []string{"ticket"} {
		d := f.showFlowWith(name, noPlugin)
		check := d["check"].(obj)
		if check["ok"] != false || !strings.Contains(compact(t, check["problems"]), LauncherName) {
			t.Errorf("check = %v", check)
		}
		if len(objects(t, d["steps"])) == 0 {
			t.Error("the steps must be returned when the syntax is readable")
		}
		if a := stepOf(t, d, "implement")["agent"].(obj); a["name"] != "claude-harness:feature-implementer" || a["file"] != "" {
			t.Errorf("agent = %v", a)
		}
	}
	env, out, _ := f.env()
	noPlugin(&env)
	if code := Show(env, "no-such-flow"); code == ExitOK || out.Len() != 0 {
		t.Errorf("unknown name without the plugin: exit %d stdout %q", code, out.String())
	}
}

func loadBuiltinSHA(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(assets.FS, "workflows/"+name+".yaml")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// 指示文の指す先がファイルでない定義や、システムの指示文を書き出せない環境でも、JSON を出して 0 で終わる（file は空）。
func TestFlowShowLeavesTheFileEmptyWhenAPromptCannotBeProvided(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	writeFile(t, filepath.Join(FlowsDir(f.ws), "shapes.yaml"), strings.Replace(everyTransitionYAML, "prompts/none.md", "prompts", 1), 0o644)
	if p := stepOf(t, f.showFlow("shapes"), "work")["prompt"].(obj); p["file"] != "" {
		t.Errorf("prompt of a directory = %v", p)
	}

	// キャッシュの置き場にディレクトリを作れない（HOME が通常のファイル）。
	blocked := filepath.Join(f.root, "not-a-dir")
	writeFile(t, blocked, "", 0o644)
	f.setEnv("HOME", blocked)
	f.setEnv("XDG_CACHE_HOME", "")
	p := stepOf(t, f.showFlow("ticket"), "analyze")["prompt"].(obj)
	if p["file"] != "" || p["origin"] != "builtin" {
		t.Errorf("prompt without a cache = %v", p)
	}
}

// ---- システムの指示文の書き出し ----

// homeAt は、利用者のキャッシュの置き場が home の下になる環境にする。
func homeAt(home string) func(*Env) {
	return func(e *Env) {
		base := e.Getenv
		if base == nil {
			base = os.Getenv
		}
		e.Getenv = func(key string) string {
			switch key {
			case "HOME":
				return home
			case "XDG_CACHE_HOME":
				return filepath.Join(home, "cache")
			}
			return base(key)
		}
	}
}

func builtinPromptFile(t *testing.T, doc obj) string {
	t.Helper()
	file, _ := stepOf(t, doc, "analyze")["prompt"].(obj)["file"].(string)
	return file
}

// キャッシュの置き場は Env の環境から決める。flow list は何も書き出さない（システムのファイルを指す誤りがあっても）。
func TestFlowBuiltinPromptCacheFollowsEnvAndListWritesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	home := filepath.Join(f.root, "other-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if file := builtinPromptFile(t, f.showFlowWith("ticket", homeAt(home))); !strings.HasPrefix(file, home+string(filepath.Separator)) {
		t.Errorf("builtin prompt file = %q, want it under %s", file, home)
	}

	if err := os.RemoveAll(home); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(f.plugin, "agents", "feature-implementer.md")); err != nil {
		t.Fatal(err)
	}
	d := listed(t, f.listFlowsWith(homeAt(home)), "ticket")
	if ps := objects(t, d["problems"]); d["ok"] != false || len(ps) == 0 || ps[0]["file"] != "ticket.yaml" {
		t.Errorf("ticket = %v, want a problem in the builtin ticket.yaml", d)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("flow list wrote under the home (stat err: %v)", err)
	}
}

// キャッシュの置き場がワークスペースの内側になるときは、書き出さずに file を空にする（シンボリックリンク越しも同じ）。
func TestFlowShowDoesNotCacheBuiltinPromptsInsideTheWorkspace(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	inside := filepath.Join(f.ws, "home")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.root, "linked-home")
	if err := os.Symlink(inside, link); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, f.ws)
	for _, home := range []string{inside, filepath.Join(f.ws, "not-yet"), link, f.ws} {
		if file := builtinPromptFile(t, f.showFlowWith("ticket", homeAt(home))); file != "" {
			t.Errorf("home %s: builtin prompt file = %q, want empty", home, file)
		}
	}
	if after := snapshot(t, f.ws); !maps.Equal(before, after) {
		t.Errorf("the workspace changed: %v", slices.Sorted(maps.Keys(after)))
	}
}

// 資材の版ごとの書き出し先は、いまの版と新しいほうの 2 つだけ残す。ほかの名前のものは消さない。
func TestFlowShowKeepsOnlyAFewBuiltinPromptCaches(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	home := filepath.Join(f.root, "cache-home")
	file := builtinPromptFile(t, f.showFlowWith("ticket", homeAt(home)))
	current := filepath.Dir(filepath.Dir(file)) // <root>/<版>/prompts/<名前>
	root := filepath.Dir(current)
	if err := os.RemoveAll(current); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"0000000000000001", "0000000000000002", "0000000000000003", "0000000000000004", "not-a-version"} {
		dir := filepath.Join(root, name)
		writeFile(t, filepath.Join(dir, "prompts", "x.md"), "old\n", 0o444)
		at := time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(dir, at, at); err != nil {
			t.Fatal(err)
		}
	}
	f.showFlowWith("ticket", homeAt(home))
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	want := []string{"0000000000000003", "0000000000000004", filepath.Base(current), "not-a-version"}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("caches = %v, want %v", names, want)
	}
}
