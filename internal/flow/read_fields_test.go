package flow

// flow list・flow show・flow copy の機械で読める出力に足した欄（予算と時間・外せない線の材料・サブエージェント・
// 用途と対象の AI・複製の結果）の試験。出力は JSON の形そのものを確かめるので、map へ読み込む。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ステップの予算（budget_usd）と時間（timeout）は、定義に書いた値を出し、書いていなければ null（0 や空文字ではない）。
// AC-07553b35・AC-d6b50b4a
func TestFlowShowEmitsTheStepBudgetAndTimeoutOfTheDefinition(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	d := f.showFlow("hello")

	greet := stepOf(t, d, "greet")
	if greet["budget_usd"] != float64(1) || greet["timeout"] != "5m0s" || greet["timeout_seconds"] != float64(300) {
		t.Errorf("greet budget/timeout = %v / %v / %v", greet["budget_usd"], greet["timeout"], greet["timeout_seconds"])
	}
	wait := stepOf(t, d, "wait") // 予算も時間も書いていない gate
	for _, k := range []string{"budget_usd", "timeout", "timeout_seconds"} {
		if v, present := wait[k]; !present || v != nil {
			t.Errorf("wait.%s = %#v (present %v), want null", k, v, present)
		}
	}

	// 組み込み: 値は定義（ticket.yaml）のとおり。
	ticket := f.showFlow("ticket")
	implement := stepOf(t, ticket, "implement")
	if implement["budget_usd"] != float64(15) || implement["timeout"] != "2h30m0s" || implement["timeout_seconds"] != float64(9000) {
		t.Errorf("implement budget/timeout = %v / %v / %v", implement["budget_usd"], implement["timeout"], implement["timeout_seconds"])
	}
	if resolve := stepOf(t, ticket, "resolve"); resolve["budget_usd"] != nil || resolve["timeout"] != "2m0s" {
		t.Errorf("resolve (command) budget/timeout = %v / %v", resolve["budget_usd"], resolve["timeout"])
	}
}

// 外せない線を見分ける材料: pull-request のステップの種類、gate の contract_kind: review・observe: pr-state、
// command の run: quality-gate、llm の allow_pr_merge。書いていないステップは null。
func TestFlowShowEmitsTheMaterialsToTellTheLocks(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	d := f.showFlow("ticket")

	if s := stepOf(t, d, "publish"); s["kind"] != "pull-request" {
		t.Errorf("publish kind = %v", s["kind"])
	}
	if s := stepOf(t, d, "review"); s["kind"] != "gate" || s["contract_kind"] != "review" || s["observe"] != nil {
		t.Errorf("review = kind %v contract_kind %v observe %v", s["kind"], s["contract_kind"], s["observe"])
	}
	if s := stepOf(t, d, "human-merge"); s["kind"] != "gate" || s["observe"] != "pr-state" || s["contract_kind"] != nil {
		t.Errorf("human-merge = kind %v observe %v contract_kind %v", s["kind"], s["observe"], s["contract_kind"])
	}
	if s := stepOf(t, d, "quality"); s["kind"] != "command" || s["run"] != "quality-gate" {
		t.Errorf("quality = kind %v run %v", s["kind"], s["run"])
	}
	if s := stepOf(t, d, "implement"); s["allow_pr_merge"] != nil || s["run"] != nil {
		t.Errorf("implement allow_pr_merge %v run %v, want null", s["allow_pr_merge"], s["run"])
	}

	// allow_pr_merge は、llm のステップに書いた値（true も false も）をそのまま出す。ワークスペースの定義に書くと検査は
	// 通らないが、構文は読めるのでステップは返る。
	path := f.placeFlow("hello", "hello")
	addAllowPRMerge(t, path, "again", "true")
	addAllowPRMerge(t, path, "greet", "false")
	shown := f.showFlow("hello")
	if s := stepOf(t, shown, "again"); s["allow_pr_merge"] != true {
		t.Errorf("again allow_pr_merge = %#v, want true", s["allow_pr_merge"])
	}
	if s := stepOf(t, shown, "greet"); s["allow_pr_merge"] != false {
		t.Errorf("greet allow_pr_merge = %#v, want false", s["allow_pr_merge"])
	}
}

// サブエージェント: agent: と、入力（with）の文字列に書いた claude-harness:<名前>（カンマ区切りは分ける）。
func TestFlowShowEmitsTheSubagentsOfAStep(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	for _, n := range []string{"code-reviewer", "design-reviewer", "finding-verifier"} {
		writeFile(t, filepath.Join(f.plugin, "agents", n+".md"), "---\nname: "+n+"\n---\n", 0o644)
	}
	d := f.showFlow("ticket")
	byName := func(t *testing.T, subs []obj) map[string]obj {
		out := map[string]obj{}
		for _, s := range subs {
			assertKeys(t, "subagent", s, "name", "via", "with_key", "file", "copy_file")
			out[s["name"].(string)] = s
		}
		return out
	}

	impl := byName(t, objects(t, stepOf(t, d, "implement")["subagents"]))
	if len(impl) != 1 || impl["claude-harness:feature-implementer"]["via"] != "agent" || impl["claude-harness:feature-implementer"]["with_key"] != nil {
		t.Errorf("implement subagents = %v", impl)
	}
	if file, _ := impl["claude-harness:feature-implementer"]["file"].(string); file != filepath.Join(f.plugin, "agents", "feature-implementer.md") {
		t.Errorf("implement subagent file = %q", file)
	}

	review := byName(t, objects(t, stepOf(t, d, "self-review")["subagents"]))
	if len(review) != 3 {
		t.Fatalf("self-review subagents = %v", review)
	}
	for name, key := range map[string]string{"claude-harness:code-reviewer": "reviewers", "claude-harness:design-reviewer": "reviewers", "claude-harness:finding-verifier": "verifier"} {
		s := review[name]
		if s == nil || s["via"] != "with" || s["with_key"] != key || s["copy_file"] != nil {
			t.Errorf("self-review subagent %s = %v", name, s)
		}
	}
	// プラグインに定義の無いものは file が null。
	if file := review["claude-harness:finding-verifier"]["file"]; file == nil {
		t.Errorf("finding-verifier file is null though the plugin has it")
	}
	if err := os.Remove(filepath.Join(f.plugin, "agents", "finding-verifier.md")); err != nil {
		t.Fatal(err)
	}
	review = byName(t, objects(t, stepOf(t, f.showFlow("ticket"), "self-review")["subagents"]))
	if review["claude-harness:finding-verifier"]["file"] != nil {
		t.Errorf("finding-verifier file = %v, want null", review["claude-harness:finding-verifier"]["file"])
	}

	// サブエージェントを使わないステップは空の並び。
	if subs := objects(t, stepOf(t, d, "resolve")["subagents"]); len(subs) != 0 {
		t.Errorf("resolve subagents = %v", subs)
	}
}

// 複製した控え（agents/）は、複製のフォルダーの定義の show の copy_file に出る（元のフローは null）。
func TestFlowShowEmitsTheCopiedAgentFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	dir := f.copyFlow("ticket", "mine")
	got := stepOf(t, f.showFlow("mine"), "implement")["subagents"]
	subs := objects(t, got)
	want := filepath.Join(dir, "agents", "feature-implementer.md")
	if len(subs) != 1 || subs[0]["copy_file"] != want {
		t.Errorf("copy subagents = %v, want copy_file %s", subs, want)
	}
	if src := objects(t, stepOf(t, f.showFlow("ticket"), "implement")["subagents"]); src[0]["copy_file"] != nil {
		t.Errorf("source copy_file = %v, want null", src[0]["copy_file"])
	}
	// 控えを消すと null に戻る。
	if err := os.Remove(want); err != nil {
		t.Fatal(err)
	}
	if subs := objects(t, stepOf(t, f.showFlow("mine"), "implement")["subagents"]); subs[0]["copy_file"] != nil {
		t.Errorf("copy_file after removing = %v", subs[0]["copy_file"])
	}
}

// 指示文の全文と、遷移の上限の値（宣言の無い上限は null）、行の無い検査の誤りの line（null）。
func TestFlowShowEmitsThePromptTextAndNullsForMissingValues(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	path := f.placeFlow("hello", "hello")
	d := f.showFlow("hello")
	again := stepOf(t, d, "again")["prompt"].(obj)
	if want := readText(t, filepath.Join(FlowsDir(f.ws), "prompts", "hello.md")); again["text"] != want || want == "" {
		t.Errorf("again prompt text = %#v, want %q", again["text"], want)
	}
	greet := stepOf(t, d, "greet")["prompt"].(obj)
	if want := embeddedText(t, "prompts/sync-resolve.md"); greet["text"] != want {
		t.Errorf("greet prompt text differs from the built-in prompt")
	}

	// 指示文が見つからなければ text は null。
	if err := os.Remove(filepath.Join(FlowsDir(f.ws), "prompts", "hello.md")); err != nil {
		t.Fatal(err)
	}
	if p := stepOf(t, f.showFlow("hello"), "again")["prompt"].(obj); p["file"] != "" || p["text"] != nil {
		t.Errorf("missing prompt = %v", p)
	}

	// 宣言の無い上限を指す goto は、検査の誤りで、上限の値は null。
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.Replace(string(b), "go: { goto: again }", "go: { goto: again, limit: nowhere, exhausted: { fail: stop } }", 1), 0o644)
	trs := objects(t, stepOf(t, f.showFlow("hello"), "wait")["transitions"])
	lim, _ := trs[0]["limit"].(obj)
	if lim["name"] != "nowhere" {
		t.Fatalf("limit = %v", trs[0]["limit"])
	}
	if v, present := lim["value"]; !present || v != nil {
		t.Errorf("undeclared limit value = %#v (present %v), want null", v, present)
	}

	// 検査の誤りの line は、行のある誤りは行番号、行の無い誤り（検査を行えない理由）は null（キーは残る）。
	var withLine int
	for _, p := range objects(t, f.showFlow("hello")["check"].(obj)["problems"]) {
		if line, present := p["line"]; !present {
			t.Errorf("problem has no line key: %v", p)
		} else if line != nil {
			withLine++
		}
	}
	if withLine == 0 {
		t.Errorf("no problem with a line")
	}
	noLine := objects(t, f.showFlowWith("hello", noPlugin)["check"].(obj)["problems"])
	if len(noLine) == 0 {
		t.Fatal("no problems without the plugin")
	}
	for _, p := range noLine {
		if line, present := p["line"]; !present || line != nil {
			t.Errorf("problem without a line = %v, want line null", p)
		}
	}
}

// 用途と対象の AI: 組み込みは表のとおり、複製は系統（複製の元をたどった組み込み）の用途を引き継ぐ。
func TestFlowListAndShowEmitThePurposeAndTheEngine(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.copyFlow("ticket-codex-claude-review", "mine")
	f.copyFlow("merge-to-default", "my-reflect")
	f.placeFlow("hello", "hello") // 組み込みを元にしない定義
	flows := f.listFlows()

	for name, want := range map[string][2]any{
		"impl":                             {"implement", "claude"},
		"impl-heavy":                       {"implement", "claude"},
		"impl-minimal":                     {"implement", "claude"},
		"ticket-codex":                     {"implement", "codex"},
		"ticket-codex-claude-review":       {"implement", "codex"}, // codex のステップのほうが多い
		"ticket-light-codex-claude-review": {"implement", "codex"},
		"merge-to-default":                 {"promote", "claude"},
		"merge-to-default-codex":           {"promote", "codex"},
		"spec-draft":                       {"spec_draft", "claude"},
		"spec-draft-codex":                 {"spec_draft", "codex"},
		"mine":                             {"implement", "codex"},
		"my-reflect":                       {"promote", "claude"},
		"hello":                            {nil, "claude"},
	} {
		e := listed(t, flows, name)
		if e["purpose"] != want[0] || e["engine"] != want[1] {
			t.Errorf("list %s: purpose %v engine %v, want %v", name, e["purpose"], e["engine"], want)
		}
		if shown := f.showFlow(name); shown["purpose"] != want[0] || shown["engine"] != want[1] {
			t.Errorf("show %s: purpose %v engine %v, want %v", name, shown["purpose"], shown["engine"], want)
		}
	}
}

// 用途の表は、どの組み込みのフローも持つ（表に足し忘れた組み込みが、用途なしで画面に出ない）。
func TestEveryBuiltinFlowHasAPurpose(t *testing.T) {
	t.Parallel()
	for _, name := range embeddedNames() {
		if slices.Contains(retiredFixtureNames, name) {
			continue // 試験の間だけ重ねた引退したフロー（retired_fixture_test.go）
		}
		if purposeOf(name) == nil {
			t.Errorf("builtin flow %q has no purpose in builtinPurposes", name)
		}
	}
}

// 検査の結果: 誤りの件数、検査を行えない理由、読めない定義。
func TestFlowListEmitsTheCheckResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.placeFlow("hello", "hello")
	broken := filepath.Join(FlowsDir(f.ws), "broken.yaml")
	writeFile(t, broken, "schema: harness.workflow/v1\nid: broken\nsteps: [unclosed\n", 0o644)
	flows := f.listFlows()

	if e := listed(t, flows, "hello"); e["ok"] != true || e["problem_count"] != float64(0) || e["unchecked_reason"] != nil || e["readable"] != true {
		t.Errorf("hello = %v", e)
	}
	e := listed(t, flows, "broken")
	if e["ok"] != false || e["readable"] != false || e["unchecked_reason"] != nil || e["purpose"] != nil || e["engine"] != nil {
		t.Errorf("broken = %v", e)
	}
	if n := len(objects(t, e["problems"])); n == 0 || e["problem_count"] != float64(n) {
		t.Errorf("broken problem_count = %v with %d problems", e["problem_count"], n)
	}

	// 誤りが複数あれば全部を並べ、件数と合う。
	dup := filepath.Join(FlowsDir(f.ws), "hello.yaml")
	b, err := os.ReadFile(dup)
	if err != nil {
		t.Fatal(err)
	}
	broken2 := strings.Replace(strings.Replace(string(b), "go: { goto: again }", "go: { goto: nowhere-a }", 1), "resolved: wait", "resolved: nowhere-b", 1)
	writeFile(t, dup, broken2, 0o644)
	e = listed(t, f.listFlows(), "hello")
	if n := len(objects(t, e["problems"])); n < 2 || e["problem_count"] != float64(n) || e["ok"] != false || e["readable"] != true {
		t.Errorf("hello (broken) = %v", e)
	}

	// プラグインを解決できず検査を行えないときは、その理由が出る（読めるかは別）。理由は誤りの件数に数えず、件数は null。
	for _, name := range []string{"ticket", "hello"} {
		e := listed(t, f.listFlowsWith(noPlugin), name)
		if reason, _ := e["unchecked_reason"].(string); reason == "" || e["ok"] != false || e["problem_count"] != nil {
			t.Errorf("%s without plugin = %v", name, e)
		}
		if e["readable"] != true {
			t.Errorf("%s readable = %v, want true (the syntax is readable without the plugin)", name, e["readable"])
		}
	}
}

// 複製の結果: --json は新しい内部の名前・表示名・絶対パス・写した指示文の本数。サブエージェントの控えと origin/ は数えない。
// 人向けの出力（絶対パスの 1 行）は --json が無ければ変わらない。
func TestFlowCopyEmitsTheResultAsJSON(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	out, errOut, code := f.copyWith(CopyOptions{Source: "impl", JSON: true})
	if code != ExitOK {
		t.Fatalf("copy --json: exit %d\n%s", code, errOut)
	}
	var doc obj
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("copy --json: %v\n%s", err, out)
	}
	assertKeys(t, "copy", doc, "name", "display_name", "path", "prompts_copied", "source_name")
	dir := filepath.Join(FlowsDir(f.ws), "impl-copy")
	if doc["name"] != "impl-copy" || doc["display_name"] != "標準 のコピー" || doc["path"] != dir {
		t.Errorf("copy = %v", doc)
	}
	prompts, err := os.ReadDir(filepath.Join(dir, "prompts"))
	if err != nil || len(prompts) == 0 || doc["prompts_copied"] != float64(len(prompts)) {
		t.Errorf("prompts_copied = %v, prompts/ has %d (%v)", doc["prompts_copied"], len(prompts), err)
	}
	if agents, err := os.ReadDir(filepath.Join(dir, "agents")); err != nil || len(agents) == 0 {
		t.Fatalf("agents/ = %v (%v)", agents, err) // 数えないことを確かめる前提: 控えがある
	}

	// 名前の指定・フロー側（同じ指示文を複数のステップが読んでも 1 本）。
	name, display := "mine", "わたしの標準"
	out, _, code = f.copyWith(CopyOptions{Source: "ticket-light", Name: &name, DisplayName: &display, JSON: true})
	doc = obj{}
	if err := json.Unmarshal([]byte(out), &doc); code != ExitOK || err != nil || doc["name"] != "mine" || doc["display_name"] != "わたしの標準" {
		t.Fatalf("copy --json --name: exit %d %v\n%s", code, err, out)
	}
	files := filesUnder(t, filepath.Join(FlowsDir(f.ws), "mine", "prompts"))
	if doc["prompts_copied"] != float64(len(files)) {
		t.Errorf("prompts_copied = %v, prompts/ has %d distinct files", doc["prompts_copied"], len(files))
	}

	// 失敗したときは JSON を出さない。
	out, errOut, code = f.copyWith(CopyOptions{Source: "no-such-flow", JSON: true})
	if code == ExitOK || out != "" || errOut == "" {
		t.Errorf("copy --json of a missing flow: exit %d stdout %q stderr %q", code, out, errOut)
	}

	// --json が無ければ、いままでどおり絶対パスの 1 行。
	out, _, code = f.copyWith(CopyOptions{Source: "impl"})
	if code != ExitOK || out != filepath.Join(FlowsDir(f.ws), "impl-copy-2")+"\n" {
		t.Errorf("copy without --json: exit %d out %q", code, out)
	}
}

// システムのフローの version は動いている flywheel の版。カスタムのフローは null。
func TestFlowListAndShowEmitTheVersionOfTheSystemFlows(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.copyFlow("ticket", "mine")
	flows := f.listFlows()
	for name, want := range map[string]any{"ticket": "test-version", "merge-to-default": "test-version", "mine": nil} {
		if got := listed(t, flows, name)["version"]; got != want {
			t.Errorf("list %s: version = %v, want %v", name, got, want)
		}
		if got := f.showFlow(name)["version"]; got != want {
			t.Errorf("show %s: version = %v, want %v", name, got, want)
		}
	}
}

// 入力（with）の文字列から取ったサブエージェントの名前が、名前の規則に合わないとき（agents/ の外へ出るパスなど）は、
// 定義のファイルを探さず null にする。
func TestAgentFileRefusesNamesOutsideTheAgentsDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	agents := filepath.Join(dir, "agents")
	writeFile(t, filepath.Join(agents, "reviewer.md"), "x", 0o644)
	writeFile(t, filepath.Join(dir, "outside.md"), "x", 0o644)
	r := &flowReader{plugin: Plugin{AgentsDir: agents}}
	if got := r.agentFile("claude-harness:reviewer"); got != filepath.Join(agents, "reviewer.md") {
		t.Errorf("agentFile(reviewer) = %q", got)
	}
	for _, name := range []string{"claude-harness:../outside", "claude-harness:../../x", "claude-harness:a/b", "claude-harness:Reviewer", "claude-harness:-x"} {
		if got := r.agentFile(name); got != "" {
			t.Errorf("agentFile(%q) = %q, want empty", name, got)
		}
	}
}
