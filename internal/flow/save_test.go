package flow

// 保存の口（flywheel flow save）の試験。フォルダーの形の定義を置き、公開の口（Save・Show・Check）とファイルの中身で確かめる。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// editableYAML は保存の試験に使う定義。コメントと揃えた空白を持ち（バイトが保たれることを確かめる）、greet と again が同じ指示文のファイルを指し、
// wait の遷移が rework を数える。
const editableYAML = `# 保存の試験に使うフロー
schema: harness.workflow/v1
id: editable
description: 保存の試験
limits:
  budget_usd: 5      # 全体の予算
  rework:     3      # 戻る回数
steps:
  # 最初のステップ
  greet:
    kind: llm
    prompt: prompts/sync-resolve.md
    session: new
    output: schemas/sync-resolve-result.json
    budget_usd: 1.5   # 末尾のコメント
    timeout: "5m"
    on: { resolved: wait, failure: { fail: greet_failed } }
  wait:
    kind: gate
    type: input
    decider: any
    requested_action: go on
    inputs: [go]
    on:
      go: { goto: again, limit: rework, exhausted: { fail: reworked } }
  again:
    kind: llm
    prompt: prompts/sync-resolve.md
    session: new
    output: schemas/sync-resolve-result.json
    budget_usd: 1
    timeout: 5m
    on: { resolved: { done: greeted }, failure: { fail: again_failed } }
`

const (
	editablePrompt = "SYNC-PROMPT\n"
	otherPrompt    = "OTHER-PROMPT\n"
)

// editableFlow は editable をフォルダーの形で置き、ほかのフロー（other）・共有の置き場・origin/・agents/・flow.json も置く。フォルダーを返す。
func (f *fixture) editableFlow() string {
	f.t.Helper()
	dir := filepath.Join(FlowsDir(f.ws), "editable")
	writeFile(f.t, filepath.Join(dir, "flow.yaml"), editableYAML, 0o644)
	writeFile(f.t, filepath.Join(dir, "prompts", "sync-resolve.md"), editablePrompt, 0o644)
	writeFile(f.t, filepath.Join(dir, "origin", "flow.yaml"), editableYAML, 0o644)
	writeFile(f.t, filepath.Join(dir, "origin", "prompts", "sync-resolve.md"), editablePrompt, 0o644)
	writeFile(f.t, filepath.Join(dir, "agents", "reviewer.md"), agentSrc("reviewer"), 0o644)
	writeFile(f.t, filepath.Join(dir, "flow.json"), `{"display_name": "editable"}`+"\n", 0o644)
	f.folderFlow("other")
	writeFile(f.t, filepath.Join(FlowsDir(f.ws), "prompts", "shared.md"), "SHARED\n", 0o644)
	return dir
}

// bigAgent は、指示文が @big で指すと、そのステップの --agents の値が上限を超えて検査の誤りになる定義（指示文の誤りとして返る）を置く。
func (f *fixture) bigAgent(dir string) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(dir, "agents", "big.md"), "---\nname: big\ndescription: d\n---\n"+strings.Repeat("a", workflow.AgentsArgMaxLen), 0o644)
}

type saveResult struct {
	Unchanged bool         `json:"unchanged"`
	Version   string       `json:"version"`
	Changes   []saveChange `json:"changes"`
	Files     []string     `json:"files"`
	Problems  []readProblem
}

// save は flow save を呼ぶ。in は入力の JSON（string か、JSON にするもの）。
func (f *fixture) save(name string, in any) (res saveResult, code int, stderr string) {
	f.t.Helper()
	body, ok := in.(string)
	if !ok {
		b, err := json.Marshal(in)
		if err != nil {
			f.t.Fatal(err)
		}
		body = string(b)
	}
	env, out, errb := f.env()
	code = Save(env, SaveOptions{Name: name, Input: strings.NewReader(body)})
	if out.Len() > 0 {
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			f.t.Fatalf("save: not JSON: %v\n%s", err, out)
		}
		if code == ExitSaveProblems {
			var p struct {
				Problems []readProblem `json:"problems"`
			}
			_ = json.Unmarshal(out.Bytes(), &p)
			res.Problems = p.Problems
		}
	}
	return res, code, errb.String()
}

// version は flow show の definition_version（無ければ空）。
func (f *fixture) version(name string) string {
	f.t.Helper()
	if v, ok := f.show(name)["definition_version"].(string); ok {
		return v
	}
	return ""
}

func (f *fixture) show(name string) obj {
	f.t.Helper()
	env, out, errb := f.env()
	if code := Show(env, name); code != ExitOK {
		f.t.Fatalf("flow show %s: exit %d\n%s", name, code, errb)
	}
	var doc obj
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		f.t.Fatal(err)
	}
	return doc
}

func (f *fixture) mustSave(name string, in map[string]any) saveResult {
	f.t.Helper()
	res, code, errOut := f.save(name, in)
	if code != ExitOK {
		f.t.Fatalf("save %s: exit %d\n%s\n%+v", name, code, errOut, res)
	}
	return res
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// changedPaths は before と after（filesUnder の結果）で、中身が違うか増減したファイルのパス。
func changedPaths(before, after map[string]string) []string {
	var out []string
	for p, v := range after {
		if before[p] != v {
			out = append(out, p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			out = append(out, p)
		}
	}
	return out
}

// プロンプトを直して保存すると、そのステップが指す prompts/ のファイルだけが変わる（prompt: の値・origin/・agents/・flow.json・ほかのフロー・
// 共有の置き場・ほかのフローの sha256 は変わらない）。同じファイルを指すステップは 1 つの変更として書く。
func TestSavePromptWritesOnlyTheStepsPromptFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.editableFlow()
	otherSHA := f.checkName("other").SHA256
	before := filesUnder(t, FlowsDir(f.ws))

	res := f.mustSave("editable", map[string]any{
		"version": f.version("editable"),
		"steps":   map[string]any{"greet": map[string]any{"prompt": "直した文\n二行目\n"}},
	})

	prompt := filepath.Join(dir, "prompts", "sync-resolve.md")
	if got := read(t, prompt); got != "直した文\n二行目\n" {
		t.Errorf("prompt = %q", got)
	}
	if got := changedPaths(before, filesUnder(t, FlowsDir(f.ws))); !reflect.DeepEqual(got, []string{"editable/prompts/sync-resolve.md"}) {
		t.Errorf("changed paths = %v, want only %s", got, prompt)
	}
	if read(t, filepath.Join(dir, "flow.yaml")) != editableYAML {
		t.Error("flow.yaml (including the prompt: value) changed")
	}
	if got := f.checkName("other").SHA256; got != otherSHA {
		t.Errorf("other's sha256 %s -> %s", otherSHA, got)
	}
	if !d(res.Files, prompt) || len(res.Files) != 1 || res.Unchanged || len(res.Changes) != 1 || res.Changes[0].Item != "greet.prompt" {
		t.Errorf("result = %+v", res)
	}
	c := res.Changes[0]
	if c.Path == nil || *c.Path != ".flywheel/flows/editable/prompts/sync-resolve.md" || c.Before == nil || c.After == nil || *c.Before == *c.After || strings.Contains(*c.After, "直した") {
		t.Errorf("change = %+v (want the path and two hashes, not the text)", c)
	}
	if res.Version != f.version("editable") || res.Version == "" {
		t.Errorf("version = %q, show says %q", res.Version, f.version("editable"))
	}
	if m, _ := filepath.Glob(filepath.Join(f.ws, ".flywheel", "flow", ".save-*")); len(m) != 0 {
		t.Errorf("staging left behind: %v", m)
	}
}

func d(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// 上限を直すと、flow.yaml のその値の部分だけが変わる（コメント・引用符・空白・キーの並び・ほかのステップは同じバイト）。
func TestSaveLimitsChangeOnlyTheValue(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		in   map[string]any
		from string
		to   string
		item string
	}{
		"budget_usd": {map[string]any{"steps": map[string]any{"greet": map[string]any{"budget_usd": 2.25}}},
			"budget_usd: 1.5   # 末尾のコメント", "budget_usd: 2.25   # 末尾のコメント", "greet.budget_usd"},
		"timeout": {map[string]any{"steps": map[string]any{"greet": map[string]any{"timeout": "12m"}}},
			`timeout: "5m"`, `timeout: "12m"`, "greet.timeout"},
		"limits": {map[string]any{"limits": map[string]any{"rework": 4}},
			"rework:     3      # 戻る回数", "rework:     4      # 戻る回数", "limits.rework"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.editableFlow()
			tc.in["version"] = f.version("editable")
			res := f.mustSave("editable", tc.in)
			want := strings.Replace(editableYAML, tc.from, tc.to, 1)
			if got := read(t, filepath.Join(dir, "flow.yaml")); got != want {
				t.Errorf("flow.yaml:\n%s\nwant:\n%s", got, want)
			}
			if len(res.Changes) != 1 || res.Changes[0].Item != tc.item || res.Changes[0].Before == nil || res.Changes[0].After == nil {
				t.Errorf("changes = %+v", res.Changes)
			}
			if read(t, filepath.Join(dir, "prompts", "sync-resolve.md")) != editablePrompt {
				t.Error("the prompt changed")
			}
			if d := f.checkName("editable"); !d.OK {
				t.Errorf("saved definition does not pass the check: %+v", d.Problems)
			}
		})
	}
}

// 1 回の保存で、複数のステップのプロンプトと上限をまとめて直せる。変更は定義のステップの順→limits の順で並ぶ。
func TestSaveSeveralItemsAtOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.editableFlow()
	res := f.mustSave("editable", map[string]any{
		"version": f.version("editable"),
		"steps": map[string]any{
			"again": map[string]any{"prompt": "共有の文\n", "budget_usd": 7, "timeout": "1h"},
			"greet": map[string]any{"prompt": "共有の文\n", "timeout": "10m"},
		},
		"limits": map[string]any{"rework": 9},
	})
	var items []string
	for _, c := range res.Changes {
		items = append(items, c.Item)
	}
	want := []string{"greet.prompt", "greet.timeout", "again.prompt", "again.budget_usd", "again.timeout", "limits.rework"}
	if !reflect.DeepEqual(items, want) {
		t.Errorf("changes = %v, want %v", items, want)
	}
	if read(t, filepath.Join(dir, "prompts", "sync-resolve.md")) != "共有の文\n" {
		t.Error("prompt not written")
	}
	y := read(t, filepath.Join(dir, "flow.yaml"))
	for _, s := range []string{`timeout: "10m"`, "budget_usd: 7\n", "timeout: 1h\n", "rework:     9      # 戻る回数"} {
		if !strings.Contains(y, s) {
			t.Errorf("flow.yaml lacks %q:\n%s", s, y)
		}
	}
}

// limits の値が null（外す指定）のときは、0 にせず断る。
func TestSaveRefusesANullLimit(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.editableFlow()
	_, code, _ := f.save("editable", `{"version":"`+f.version("editable")+`","limits":{"rework":null}}`)
	if code != ExitSaveRefused || read(t, filepath.Join(dir, "flow.yaml")) != editableYAML {
		t.Errorf("exit %d (want %d) or flow.yaml changed", code, ExitSaveRefused)
	}
}

// 保存の結果は、書き換え前の中身を返す（core が、作業ログの失敗でファイルを戻す材料）。
func TestSaveReturnsThePreviousContents(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.editableFlow()
	env, out, _ := f.env()
	body := `{"version":"` + f.version("editable") + `","steps":{"greet":{"prompt":"新\n","timeout":"9m"}}}`
	if code := Save(env, SaveOptions{Name: "editable", Input: strings.NewReader(body)}); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	var res struct {
		Previous []struct {
			Path    string `json:"path"`
			Content []byte `json:"content"`
		} `json:"previous"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range res.Previous {
		got[p.Path] = string(p.Content)
	}
	want := map[string]string{filepath.Join(dir, "flow.yaml"): editableYAML, filepath.Join(dir, "prompts", "sync-resolve.md"): editablePrompt}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("previous = %v", got)
	}
}

// 同じ指示文のファイルを指すステップへ違う文を送ると断る。
func TestSaveRefusesDifferentTextsForASharedPromptFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.editableFlow()
	before := filesUnder(t, FlowsDir(f.ws))
	_, code, _ := f.save("editable", map[string]any{"version": f.version("editable"), "steps": map[string]any{
		"greet": map[string]any{"prompt": "A\n"}, "again": map[string]any{"prompt": "B\n"}}})
	if code != ExitSaveRefused || !reflect.DeepEqual(before, filesUnder(t, FlowsDir(f.ws))) {
		t.Errorf("exit %d (want %d) or the workspace changed", code, ExitSaveRefused)
	}
}

// 中身の変わらない保存は、ファイルを書かず（更新時刻も同じ）unchanged を返す。
func TestSaveWithNothingChangedWritesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.editableFlow()
	v := f.version("editable")
	// 更新時刻を過去へ固定してから状態（パス・更新時刻・中身）を取る。同じバイトでも一時ファイルから置き換えると、更新時刻が変わる。
	past := time.Now().Add(-48 * time.Hour)
	if err := filepath.WalkDir(FlowsDir(f.ws), func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, past, past)
	}); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, FlowsDir(f.ws))
	res := f.mustSave("editable", map[string]any{"version": v,
		"steps":  map[string]any{"greet": map[string]any{"prompt": editablePrompt, "budget_usd": 1.5, "timeout": "300s"}},
		"limits": map[string]any{"rework": 3}})
	if !res.Unchanged || res.Version != v || len(res.Changes) != 0 || len(res.Files) != 0 {
		t.Errorf("result = %+v", res)
	}
	if after := snapshot(t, FlowsDir(f.ws)); !reflect.DeepEqual(before, after) {
		t.Errorf("the flows folder changed (a file or its modification time):\n%v\n%v", before, after)
	}
}

// 保存後の定義が検査を通らないとき、何も書かず、誤りの一覧のファイルは一時の場所でなく元の prompts/ のファイルのパスになる。
func TestSaveRefusedByTheCheckReportsTheRealPaths(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.editableFlow()
	f.bigAgent(dir)
	before := filesUnder(t, FlowsDir(f.ws))
	res, code, _ := f.save("editable", map[string]any{"version": f.version("editable"),
		"steps": map[string]any{"greet": map[string]any{"prompt": "@big を呼ぶ\n"}}})
	if code != ExitSaveProblems || len(res.Problems) == 0 {
		t.Fatalf("exit %d, problems %+v", code, res.Problems)
	}
	prompt := filepath.Join(dir, "prompts", "sync-resolve.md")
	for _, p := range res.Problems {
		if p.File != prompt {
			t.Errorf("problem file = %q, want %q", p.File, prompt)
		}
		if strings.Contains(p.File+p.Message, ".save-") {
			t.Errorf("problem leaks the staging path: %+v", p)
		}
	}
	if got := changedPaths(before, filesUnder(t, FlowsDir(f.ws))); len(got) != 0 {
		t.Errorf("changed: %v", got)
	}
}

// 検査の誤りの場所は、一時の場所のパスから元の flow.yaml・prompts/ のパスへ置き換わり、システムの資材のパスは相対になる。
func TestRemapSaveProblems(t *testing.T) {
	t.Parallel()
	ws, staging, builtin := "/w", "/w/.flywheel/flow/.save-x-1", "/tmp/rt/workflows"
	in := workflow.Problems{
		{File: staging + "/.flywheel/flows/x/flow.yaml", Line: 7, Msg: "steps.a: bad (" + staging + "/.flywheel/flows/x/flow.yaml)"},
		{File: staging + "/.flywheel/flows/x/prompts/a.md", Msg: "too long"},
		{File: builtin + "/schemas/a.json", Msg: "see " + builtin + "/schemas/a.json"},
	}
	got := remapSaveProblems(in, staging, ws, builtin)
	want := workflow.Problems{
		{File: "/w/.flywheel/flows/x/flow.yaml", Line: 7, Msg: "steps.a: bad (/w/.flywheel/flows/x/flow.yaml)"},
		{File: "/w/.flywheel/flows/x/prompts/a.md", Msg: "too long"},
		{File: "schemas/a.json", Msg: "see schemas/a.json"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

// いまの定義が検査を通らなくても、バージョンは返り、手で変えると変わる。保存後の定義が通る直しは保存できる。
func TestSaveFixesADefinitionThatDoesNotPassTheCheck(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.editableFlow()
	f.bigAgent(dir)
	prompt := filepath.Join(dir, "prompts", "sync-resolve.md")
	writeFile(t, prompt, "@big\n", 0o644)
	if d := f.checkName("editable"); d.OK {
		t.Fatal("the broken definition passes the check")
	}
	v1 := f.version("editable")
	if v1 == "" {
		t.Fatal("no version for a definition that does not pass the check")
	}
	// prompts/ のファイルを手で変えるとバージョンが変わる。
	writeFile(t, prompt, "@big again\n", 0o644)
	v2 := f.version("editable")
	if v2 == "" || v2 == v1 {
		t.Errorf("version after a prompt edit: %q -> %q", v1, v2)
	}
	// flow.yaml を手で変えるとバージョンが変わる。
	writeFile(t, filepath.Join(dir, "flow.yaml"), editableYAML+"# 手で足した\n", 0o644)
	v3 := f.version("editable")
	if v3 == "" || v3 == v2 {
		t.Errorf("version after a flow.yaml edit: %q -> %q", v2, v3)
	}
	// 通らない直しは断る。通る直しは保存できる。
	if _, code, _ := f.save("editable", map[string]any{"version": v3,
		"steps": map[string]any{"greet": map[string]any{"prompt": "@big still\n"}}}); code != ExitSaveProblems {
		t.Errorf("a fix that still fails: exit %d", code)
	}
	f.mustSave("editable", map[string]any{"version": v3,
		"steps": map[string]any{"greet": map[string]any{"prompt": "直った\n"}}})
	if d := f.checkName("editable"); !d.OK {
		t.Errorf("after the fix: %+v", d.Problems)
	}
	if read(t, filepath.Join(dir, "flow.yaml")) != editableYAML+"# 手で足した\n" {
		t.Error("flow.yaml changed by a prompt-only save")
	}
}

// 送られたバージョンがいまと違えば、何も書かずに競合（終了コード 6）で終わる。
func TestSaveConflictWritesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.editableFlow()
	old := f.version("editable")
	writeFile(t, filepath.Join(dir, "prompts", "sync-resolve.md"), "手で直した\n", 0o644)
	before := filesUnder(t, FlowsDir(f.ws))
	for _, v := range []string{old, "", "bad"} {
		if _, code, errOut := f.save("editable", map[string]any{"version": v,
			"steps": map[string]any{"greet": map[string]any{"prompt": "上書き\n"}}}); code != ExitSaveConflict {
			t.Errorf("version %q: exit %d (%s)", v, code, errOut)
		}
	}
	if got := changedPaths(before, filesUnder(t, FlowsDir(f.ws))); len(got) != 0 {
		t.Errorf("changed: %v", got)
	}
}

// 並びの変更・受け付ける欄の外・種類が持たない上限・定義に無いもの・フォルダーの形でない定義・シンボリックリンクは、何も書かずに断る。
func TestSaveRefusesWithoutWriting(t *testing.T) {
	t.Parallel()
	step := func(id string, v any) map[string]any { return map[string]any{"steps": map[string]any{id: v}} }
	for name, tc := range map[string]struct {
		flow string
		in   any // map なら version を足す
		set  func(t *testing.T, f *fixture, dir string)
	}{
		"a new step":               {"editable", step("brand-new", map[string]any{"prompt": "x"}), nil},
		"a removed step (null)":    {"editable", `{"version":"%V","steps":{"again":null}}`, nil},
		"on":                       {"editable", step("greet", map[string]any{"on": map[string]any{"resolved": "again"}}), nil},
		"when":                     {"editable", step("greet", map[string]any{"when": "x"}), nil},
		"kind":                     {"editable", step("greet", map[string]any{"kind": "command"}), nil},
		"an unknown top-level key": {"editable", map[string]any{"description": "x"}, nil},
		"budget on a gate":         {"editable", step("wait", map[string]any{"budget_usd": 1}), nil},
		"timeout on a gate":        {"editable", step("wait", map[string]any{"timeout": "1m"}), nil},
		"prompt on a gate":         {"editable", step("wait", map[string]any{"prompt": "x"}), nil},
		"a bad timeout":            {"editable", step("greet", map[string]any{"timeout": "soon"}), nil},
		"a zero timeout":           {"editable", step("greet", map[string]any{"timeout": "0s"}), nil},
		"a zero budget":            {"editable", step("greet", map[string]any{"budget_usd": 0}), nil},
		"an unknown limit":         {"editable", map[string]any{"limits": map[string]any{"nope": 1}}, nil},
		"the flow's whole budget":  {"editable", map[string]any{"limits": map[string]any{"budget_usd": 1}}, nil},
		"a negative limit":         {"editable", map[string]any{"limits": map[string]any{"rework": -1}}, nil},
		"a fractional count":       {"editable", map[string]any{"limits": map[string]any{"rework": 1.5}}, nil},
		"a system flow":            {"ticket", step("implement", map[string]any{"prompt": "x"}), nil},
		"a bad flow name":          {"Bad_Name", step("greet", map[string]any{"prompt": "x"}), nil},
		"a one-file definition": {"single", step("greet", map[string]any{"prompt": "x"}), func(t *testing.T, f *fixture, _ string) {
			src, _ := os.ReadFile(filepath.Join("testdata", "workspace-flows", "hello.yaml"))
			writeFile(t, filepath.Join(FlowsDir(f.ws), "single.yaml"), strings.Replace(string(src), "id: hello\n", "id: single\n", 1), 0o644)
		}},
		"a missing prompt file": {"editable", step("greet", map[string]any{"prompt": "x"}), func(t *testing.T, _ *fixture, dir string) {
			if err := os.Remove(filepath.Join(dir, "prompts", "sync-resolve.md")); err != nil {
				t.Fatal(err)
			}
		}},
		"a prompt outside the folder": {"editable", step("greet", map[string]any{"prompt": "x"}), func(t *testing.T, _ *fixture, dir string) {
			writeFile(t, filepath.Join(dir, "flow.yaml"), strings.Replace(editableYAML, "prompt: prompts/sync-resolve.md", "prompt: ../prompts/shared.md", 1), 0o644)
		}},
		"a prompt outside prompts/": {"editable", step("greet", map[string]any{"prompt": "x"}), func(t *testing.T, _ *fixture, dir string) {
			writeFile(t, filepath.Join(dir, "flow.yaml"), strings.Replace(editableYAML, "prompt: prompts/sync-resolve.md", "prompt: origin/prompts/sync-resolve.md", 1), 0o644)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.editableFlow()
			if tc.set != nil {
				tc.set(t, f, dir)
			}
			version := f.version("editable")
			in := tc.in
			switch v := tc.in.(type) {
			case map[string]any:
				v["version"] = version
			case string:
				in = strings.ReplaceAll(v, "%V", version)
			}
			before := filesUnder(t, f.ws)
			res, code, _ := f.save(tc.flow, in)
			if code != ExitSaveRefused {
				t.Errorf("exit %d (%+v), want %d", code, res, ExitSaveRefused)
			}
			if got := changedPaths(before, filesUnder(t, f.ws)); len(got) != 0 {
				t.Errorf("changed: %v", got)
			}
		})
	}
}

// 置き場の道筋にシンボリックリンクがあるときは、何も書かずに断り、リンクの先も変えない。
func TestSaveRefusesSymlinksInThePath(t *testing.T) {
	t.Parallel()
	for name, link := range map[string]func(t *testing.T, f *fixture, dir, outside string){
		"the prompt file": func(t *testing.T, _ *fixture, dir, outside string) {
			p := filepath.Join(dir, "prompts", "sync-resolve.md")
			_ = os.Remove(p)
			writeFile(t, filepath.Join(outside, "target.md"), "OUTSIDE\n", 0o644)
			if err := os.Symlink(filepath.Join(outside, "target.md"), p); err != nil {
				t.Fatal(err)
			}
		},
		"prompts/": func(t *testing.T, _ *fixture, dir, outside string) {
			writeFile(t, filepath.Join(outside, "sync-resolve.md"), "OUTSIDE\n", 0o644)
			_ = os.RemoveAll(filepath.Join(dir, "prompts"))
			if err := os.Symlink(outside, filepath.Join(dir, "prompts")); err != nil {
				t.Fatal(err)
			}
		},
		"the flow folder": func(t *testing.T, _ *fixture, dir, outside string) {
			writeFile(t, filepath.Join(outside, "sync-resolve.md"), "OUTSIDE\n", 0o644)
			if err := os.Rename(dir, filepath.Join(outside, "moved")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, "moved"), dir); err != nil {
				t.Fatal(err)
			}
		},
		"flows/": func(t *testing.T, f *fixture, _, outside string) {
			moved := filepath.Join(outside, "flows")
			if err := os.MkdirAll(outside, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(FlowsDir(f.ws), moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, FlowsDir(f.ws)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			dir := f.editableFlow()
			outside := filepath.Join(f.root, "outside")
			if err := os.MkdirAll(outside, 0o755); err != nil {
				t.Fatal(err)
			}
			link(t, f, dir, outside)
			before := filesUnder(t, outside)
			v := f.version("editable")
			_, code, errOut := f.save("editable", map[string]any{"version": v, "steps": map[string]any{"greet": map[string]any{"prompt": "上書き\n"}}})
			if code == ExitOK {
				t.Fatalf("saved through a symlink\n%s", errOut)
			}
			if code != ExitSaveRefused { // HTTP 400 へ写る終了コード。競合（6）や検査の誤り（5）ではない
				t.Errorf("exit %d (%s), want %d", code, errOut, ExitSaveRefused)
			}
			if got := changedPaths(before, filesUnder(t, outside)); len(got) != 0 {
				t.Errorf("a file outside the flow folder changed: %v", got)
			}
		})
	}
}

// @名前 を含む文は、そのまま保存する。
func TestSaveKeepsAgentMentionsAsWritten(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.editableFlow()
	if _, code, errOut := f.save("editable", map[string]any{"version": f.version("editable"),
		"steps": map[string]any{"greet": map[string]any{"prompt": "まず @reviewer に見せる。\n"}}}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, errOut)
	}
	if got := read(t, filepath.Join(dir, "prompts", "sync-resolve.md")); got != "まず @reviewer に見せる。\n" {
		t.Errorf("prompt = %q", got)
	}
	if read(t, filepath.Join(dir, "agents", "reviewer.md")) != agentSrc("reviewer") {
		t.Error("agents/ changed")
	}
}

// flow show の欄: フォルダーの形だけがバージョンを持つ。同じ指示文を指すステップと、同じ上限を数えるステップの名前が並ぶ。
func TestShowReportsTheDefinitionVersionAndSharedUsers(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.editableFlow()
	doc := f.show("editable")
	if v, _ := doc["definition_version"].(string); len(v) != 64 || doc["layout"] != "folder" {
		t.Errorf("definition_version = %v, layout = %v", doc["definition_version"], doc["layout"])
	}
	steps := doc["steps"].([]any)
	for _, s := range steps {
		st := s.(map[string]any)
		if st["id"] != "greet" && st["id"] != "again" {
			continue
		}
		p := st["prompt"].(map[string]any)
		if got := p["used_by"]; !reflect.DeepEqual(got, []any{"greet", "again"}) {
			t.Errorf("%v: prompt.used_by = %v", st["id"], got)
		}
	}
	limits := doc["limits"].([]any)
	if len(limits) != 1 || limits[0].(map[string]any)["name"] != "rework" || !reflect.DeepEqual(limits[0].(map[string]any)["used_by"], []any{"wait"}) {
		t.Errorf("limits = %v", limits)
	}
	// 1 ファイルの定義・システムは、バージョンを持たない。
	src, _ := os.ReadFile(filepath.Join("testdata", "workspace-flows", "hello.yaml"))
	writeFile(t, filepath.Join(FlowsDir(f.ws), "single.yaml"), strings.Replace(string(src), "id: hello\n", "id: single\n", 1), 0o644)
	for _, name := range []string{"single", "ticket"} {
		if v, ok := f.show(name)["definition_version"]; !ok || v != nil {
			t.Errorf("%s: definition_version = %v, want null", name, v)
		}
	}
	// 構文が読めない定義でも、バージョンは返る。
	writeFile(t, filepath.Join(FlowsDir(f.ws), "editable", "flow.yaml"), "id: [\n", 0o644)
	if f.version("editable") == "" {
		t.Error("no version for a definition whose YAML cannot be read")
	}
}
