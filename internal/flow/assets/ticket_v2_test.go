package assets_test

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// ticket-v2（新しい並びの標準フロー。開発中）の資材（定義・指示文・出力の型）を検証する。

// ticketV2Materials は ticket-v2 が足した資材。
var ticketV2Materials = []string{
	"workflows/impl-heavy.yaml",
	"workflows/prompts/ticket-v2-analyze.md", "workflows/prompts/ticket-v2-design.md", "workflows/prompts/ticket-v2-implement.md",
	"workflows/prompts/ticket-v2-implement-acceptance-only.md", "workflows/prompts/ticket-v2-e2e.md", "workflows/prompts/ticket-v2-self-review.md",
	"workflows/prompts/ticket-v2-fix.md", "workflows/prompts/ticket-v2-self-review-fix.md",
	"workflows/prompts/ticket-v2-merge-review.md",
	"workflows/prompts/ticket-v2-respond.md",
	"workflows/agents/pr-comment-classifier.md", "workflows/agents/claim-advocate.md",
	"workflows/schemas/ticket-v2-analysis.json", "workflows/schemas/ticket-v2-design-result.json", "workflows/schemas/ticket-v2-implement-result.json",
}

// ticket-v2 の資材は埋め込まれ、ハッシュの一覧に行がある。
func TestTicketV2MaterialsAreEmbeddedAndListed(t *testing.T) {
	sums := string(assets.Sums())
	for _, f := range ticketV2Materials {
		if _, err := fs.Stat(assets.FS, f); err != nil {
			t.Errorf("%s is not embedded: %v", f, err)
		}
		if !strings.Contains(sums, "  "+f+"\n") {
			t.Errorf("SHA256SUMS has no line for %s", f)
		}
	}
}

// 実装・直すステップ（ticket-v2 の implement の 2 つ・fix・self-review-fix）の指示文は、品質ゲート・TDD・セルフレビュー・
// 他リポジトリの確証のスキルを呼ばせない（スキルの名前も書かない）。コミット・push・PR の作成をしないことを求める。
func TestTicketV2ImplementPromptsDoNotCallSkills(t *testing.T) {
	for _, name := range []string{"ticket-v2-implement.md", "ticket-v2-implement-acceptance-only.md", "ticket-v2-fix.md", "ticket-v2-self-review-fix.md"} {
		p := readPrompt(t, name)
		for _, w := range []string{"/quality-check", "/tdd-impl", "/self-review", "/cross-repo-verify", "--agent", "feature-implementer"} {
			if strings.Contains(p, w) {
				t.Errorf("%s contains %q", name, w)
			}
		}
		if !hasSentenceWith(p, "スキルを呼ばない") {
			t.Errorf("%s does not forbid calling skills", name)
		}
		if !hasSentenceWith(p, "コミット", "push", "しない") {
			t.Errorf("%s does not forbid committing and pushing", name)
		}
		if !hasSentenceWith(p, "品質ゲートの全体", "回さない") && !hasSentenceWith(p, "品質ゲートの全体", "直に実行して代えない") {
			t.Errorf("%s does not keep the whole quality gate out of the step", name)
		}
	}
}

// AC-d5a54662・AC-646157e4: implement の 2 つの指示文は、懐疑的な確かめの役を呼べなかったとき、呼べなかった役と確かめられなかった事項を
// unverified に書いて進むよう求める。役は Task の道具でセッションの中から呼ぶ。試験の進め方だけが違う。
func TestTicketV2ImplementPromptsWriteUncalledVerifiersToUnverified(t *testing.T) {
	for _, name := range []string{"ticket-v2-implement.md", "ticket-v2-implement-acceptance-only.md"} {
		p := readPrompt(t, name)
		for _, terms := range [][]string{
			{"@design-deviation-verifier", "@attestation-verifier", "呼べなかった", "`unverified`", "書いて進む"},
			{"呼べなかった役の名前", "確かめられなかった事項", "`unverified`"},
			{"Agent（Task）の道具", "`subagent_type`"},
			{"`outcome: deviation`"},
			{"`manual`", "文書の中身"},
			{"文字列があるかを読むだけの試験は書かない"},
			{"受入基準の試験は必須"},
			{"変更に関係する領域", "試験だけ"},
			{"コミット・push・PR の作成をしない"},
		} {
			if !hasSentenceWith(p, terms...) {
				t.Errorf("no single sentence of %s has all of %q", name, terms)
			}
		}
	}
	def, only := readPrompt(t, "ticket-v2-implement.md"), readPrompt(t, "ticket-v2-implement-acceptance-only.md")
	if !hasSentenceWith(def, "受入基準の結合の試験を先に書き", "TDD") || !hasSentenceWith(def, "Red", "Green", "Refactor") {
		t.Errorf("the default implement prompt does not ask for the acceptance test first and TDD for the details")
	}
	if !hasSentenceWith(only, "受入基準の試験より細かい新しい試験は書かない") {
		t.Errorf("the acceptance-only prompt does not forbid finer new tests")
	}
}

// AC-cbe0af4b: design の指示文は、note が空でなければ、その添え書きを反映して設計をやり直すよう求め、作業ツリーを変えないよう求める。
func TestTicketV2DesignPromptReflectsTheNote(t *testing.T) {
	p := readPrompt(t, "ticket-v2-design.md")
	for _, terms := range [][]string{
		{"`inputs.note`", "空でなければ", "添え書きを反映して", "設計をやり直す"},
		{"作業ツリーを変えない"},
		{"`deviation`"},
	} {
		if !hasSentenceWith(p, terms...) {
			t.Errorf("no single sentence of ticket-v2-design.md has all of %q", terms)
		}
	}
}

// AC-391636bf: self-review の指示文は、対応表について、基準の取りこぼし・試験が基準を本当に確かめているか・manual の理由が妥当かの 3 点を確かめ、
// 食い違いを指摘として返すよう求める。レビュアー・Codex・疑う役の手順は ticket-self-review.md のまま。
func TestTicketV2SelfReviewPromptChecksTheCriteriaTable(t *testing.T) {
	p := readPrompt(t, "ticket-v2-self-review.md")
	for _, terms := range [][]string{
		{"`inputs.criteria_tests`"},
		{"基準の取りこぼし"},
		{"試験が基準を本当に確かめているか"},
		{"`manual` の理由が妥当か"},
		{"食い違い", "直すべき指摘", "`criteria_tests`"},
		{"@code-reviewer", "@design-reviewer", "同時に起動"},
		{"`inputs.codex_review` が `on`", "裏で起動"},
	} {
		if !hasSentenceWith(p, terms...) {
			t.Errorf("no single sentence of ticket-v2-self-review.md has all of %q", terms)
		}
	}
}

// ticket-v2 の e2e の指示文は、追加したテストをコミットしない（後の commit が一緒にコミットする）。実物を動かす確かめに絞る。
func TestTicketV2E2EPromptDoesNotCommit(t *testing.T) {
	p := readPrompt(t, "ticket-v2-e2e.md")
	for _, terms := range [][]string{
		{"追加したテストはコミットしない"},
		{"push", "ブランチの切り替え", "しない"},
		{"実物を動かす確かめに絞る"},
	} {
		if !hasSentenceWith(p, terms...) {
			t.Errorf("no single sentence of ticket-v2-e2e.md has all of %q", terms)
		}
	}
	if strings.Contains(p, "必ずコミットする") {
		t.Errorf("ticket-v2-e2e.md still asks to commit the tests")
	}
}

// AC-854fb0e9: 指示文は、プラグインの名前・スキルの呼び出しを含まない。
func TestTicketV2E2EPromptHasNoPluginReferences(t *testing.T) {
	p := readPrompt(t, "ticket-v2-e2e.md")
	for _, banned := range []string{"claude-harness:", "/create-e2e", "/explain-e2e"} {
		if strings.Contains(p, banned) {
			t.Errorf("ticket-v2-e2e.md contains %q", banned)
		}
	}
}

// AC-e4301e8f・AC-8bc93b9f・AC-e56879da・AC-78cee46a・AC-e30662f0・AC-16814397・AC-052353cd:
// 指示文は、実物を起動して利用者の入口から操作する試験を対象の基準に書かせ、単体・結合を求めず、リポジトリの E2E の仕組みを探させ、
// 対応表を traceability に書かせ、落ちたら実装を直さず fail と failure_summary を返させる。
func TestTicketV2E2EPromptContent(t *testing.T) {
	p := readPrompt(t, "ticket-v2-e2e.md")
	for _, terms := range [][]string{
		{"受入基準", "実際に起動しないと確かめられない"},
		{"作ったものを起動し", "利用者が使う入口", "操作して書く"},
		{"単体・結合の試験は書かない"},
		{"E2E の仕組み", "実行のコマンド", "見つけて"},
		{"受入基準とシナリオの対応", "`traceability`"},
		{"失敗した場合", "実装の修正はしない"},
		{"`fail` を返し", "`failure_summary`"},
		{"どのシナリオが", "どう失敗したか", "関係するファイル"},
	} {
		if !hasSentenceWith(p, terms...) {
			t.Errorf("no single sentence of ticket-v2-e2e.md has all of %q", terms)
		}
	}
}

func compileSchema(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	data, err := fs.ReadFile(assets.FS, "workflows/schemas/"+name)
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("schema.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// analyze の型は、いまの欄に design_needed（yes・no）と design_reason を足す。
func TestTicketV2AnalysisSchema(t *testing.T) {
	s := compileSchema(t, "ticket-v2-analysis.json")
	base := `"outcome":"ok","e2e_target":"no","e2e_reason":"r","branch":"feature/issue-1-x","critical_design":""`
	for doc, ok := range map[string]bool{
		`{` + base + `,"design_needed":"yes","design_reason":"r"}`:   true,
		`{` + base + `,"design_needed":"no","design_reason":"r"}`:    true,
		`{` + base + `,"design_needed":"maybe","design_reason":"r"}`: false,
		`{` + base + `,"design_needed":"no"}`:                        false,
		`{` + base + `}`:                                             false,
	} {
		if err := s.Validate(decode(t, doc)); (err == nil) != ok {
			t.Errorf("%s: valid = %v, want %v (%v)", doc, err == nil, ok, err)
		}
	}
}

// design の型: outcome は ok・deviation。
func TestTicketV2DesignResultSchema(t *testing.T) {
	s := compileSchema(t, "ticket-v2-design-result.json")
	for doc, ok := range map[string]bool{
		`{"outcome":"ok","design":"## d","deviation_report":""}`:      true,
		`{"outcome":"deviation","design":"","deviation_report":"報告"}`: true,
		`{"outcome":"pass","design":"d","deviation_report":""}`:       false,
		`{"outcome":"ok","design":"d"}`:                               false,
	} {
		if err := s.Validate(decode(t, doc)); (err == nil) != ok {
			t.Errorf("%s: valid = %v, want %v (%v)", doc, err == nil, ok, err)
		}
	}
}

// implement の型: outcome に skip が無く、criteria_tests・tests_run がある（AC-cac9af07・AC-c67af855・AC-07800837・AC-6612b40c・AC-d80f566c の型の側）。
func TestTicketV2ImplementResultSchema(t *testing.T) {
	s := compileSchema(t, "ticket-v2-implement-result.json")
	doc := func(outcome, criteria, testsRun string) string {
		return `{"outcome":"` + outcome + `","pr_title":"t","summary":"s","behaviors":[{"kind":"test","name":"n","guarantees":"g"}],"criteria_tests":` + criteria +
			`,"tests_run":` + testsRun + `,"unverified":[],"cross_repo_attestation":"","deviation_report":""}`
	}
	good := `[{"criterion":"c","method":"test","tests":["a_test.go:T"],"reason":""}]`
	run := `[{"command":"go test ./...","result":"pass"}]`
	for name, tc := range map[string]struct {
		doc string
		ok  bool
	}{
		"pass":                    {doc("pass", good, run), true},
		"deviation":               {doc("deviation", good, run), true},
		"skip は無い":                {doc("skip", good, run), false},
		"method が範囲外":             {doc("pass", `[{"criterion":"c","method":"unit","tests":["a"],"reason":""}]`, run), false},
		"test で tests が空":         {doc("pass", `[{"criterion":"c","method":"test","tests":[],"reason":""}]`, run), false},
		"e2e で tests が空":          {doc("pass", `[{"criterion":"c","method":"e2e","tests":[],"reason":""}]`, run), true},
		"e2e で reason がある":        {doc("pass", `[{"criterion":"c","method":"e2e","tests":[],"reason":"x"}]`, run), false},
		"test で reason がある":       {doc("pass", `[{"criterion":"c","method":"test","tests":["a"],"reason":"x"}]`, run), false},
		"manual で reason が空":      {doc("pass", `[{"criterion":"c","method":"manual","tests":[],"reason":""}]`, run), false},
		"manual で reason がある":     {doc("pass", `[{"criterion":"c","method":"manual","tests":[],"reason":"文書の中身"}]`, run), true},
		"manual で tests がある":      {doc("pass", `[{"criterion":"c","method":"manual","tests":["a"],"reason":"文書の中身"}]`, run), false},
		"criteria_tests が空":       {doc("pass", `[]`, run), false},
		"tests_run の result が範囲外": {doc("pass", good, `[{"command":"c","result":"skip"}]`), false},
		"tests_run が空":            {doc("pass", good, `[]`), true},
	} {
		if err := s.Validate(decode(t, tc.doc)); (err == nil) != tc.ok {
			t.Errorf("%s: valid = %v, want %v (%v)", name, err == nil, tc.ok, err)
		}
	}
}

// ticket-v2 の実装は、設計を遷移で受ける（$edge.design）。時間切れの待ち（implement-stalled）から実装へ戻る遷移は、設計を空で渡す
// （待ちからの遷移では、もとの設計を参照できない）。もとの設計は引き継いだ会話の中に残っているので、実装の 2 つの指示文は、
// 続きの実行では前の依頼の設計に引き続き従うよう求める（flywheel#1901）。
func TestTicketV2ImplementContinuesAfterATimeoutWithTheDesignOfTheSameConversation(t *testing.T) {
	c := parseEmbedded(t, "impl-heavy").Step("implement-stalled").OnFor("continue")
	if c == nil || len(c.With) != 1 || c.With[0].Name != "design" || c.With[0].Value.Ref != nil || c.With[0].Value.Literal != "" {
		t.Fatalf("implement-stalled.on.continue = %+v, want it to pass an empty design", c)
	}
	for _, name := range []string{"ticket-v2-implement.md", "ticket-v2-implement-acceptance-only.md"} {
		if !hasSentenceWith(readPrompt(t, name), "【続きの実行】", "`inputs.design` は空で渡る", "前の依頼に設計があったなら", "引き続き従う") {
			t.Errorf("%s does not ask a continued run to keep following the design of the earlier request", name)
		}
	}
}
