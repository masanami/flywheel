package assets_test

import (
	"crypto/sha256"
	"encoding/hex"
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
	"workflows/ticket-v2.yaml",
	"workflows/prompts/ticket-v2-analyze.md", "workflows/prompts/ticket-v2-design.md", "workflows/prompts/ticket-v2-implement.md",
	"workflows/prompts/ticket-v2-implement-acceptance-only.md", "workflows/prompts/ticket-v2-e2e.md", "workflows/prompts/ticket-v2-self-review.md",
	"workflows/prompts/ticket-v2-fix.md", "workflows/prompts/ticket-v2-self-review-fix.md",
	"workflows/schemas/ticket-v2-analysis.json", "workflows/schemas/ticket-v2-design-result.json", "workflows/schemas/ticket-v2-implement-result.json",
}

// ticketBeforeV2 は、ticket-v2 を足す前の ticket・ticket-light とその派生（Codex 主体・混合を含む）の定義・指示文と、それらが使う出力の型の
// SHA-256（その前の SHA256SUMS の値）。ticket*.yaml が参照する共用の指示文・出力の型・スクリプトも含む。過去のバージョンとして、中身を変えない。
var ticketBeforeV2 = map[string]string{
	"workflows/prompts/codex-ticket-analyze.md":               "b007d1d88390b7f40a42b5219850d9697726aa82acf1dd688fdf464e97c8e246",
	"workflows/prompts/codex-ticket-e2e.md":                   "218ac58cabb25852d4eed1311b4ba9e792e65e18cf59ae24394c4cbde76adda4",
	"workflows/prompts/codex-ticket-fix.md":                   "05b4a118c222b42956b3640ceabcc0886e2fbc886a30184107facb786e06d8b4",
	"workflows/prompts/codex-ticket-implement.md":             "b562d8eea5ecbfb99459c65e4c14994e4967e6664182cf80f5ee8619472a104d",
	"workflows/prompts/codex-ticket-light-fix.md":             "92aafe7b4787e9b00fedcf6a543b6050cc98b27a0e4ad11f141615929d3c5256",
	"workflows/prompts/codex-ticket-light-implement.md":       "b04f587feb0319221f4e0f1dbbab40203f21be54f45e8c537aca35631d78df7b",
	"workflows/prompts/codex-ticket-light-self-review-fix.md": "f4dbece09d861fdeb98f0865af367351f3bd8952a2d71e274051d92fd4498605",
	"workflows/prompts/codex-ticket-merge-review.md":          "9a417cfbf2d6d18ea3b7243c4839dd77022338e2fef34e887f4020ebbadd2bb6",
	"workflows/prompts/codex-ticket-merge.md":                 "6bd10785ce47de962cce50a8e0365851910106b7f3b90ff10cffbb0e875a7471",
	"workflows/prompts/codex-ticket-respond.md":               "d1741f50789a5738bad0a3409f96bae462455658a0e0a0d83fff7e49df794202",
	"workflows/prompts/codex-ticket-review-verify.md":         "d9594603b607827f0cee4ce18f808532cd50e9f248af44dbf93a0b0d5434fd90",
	"workflows/prompts/codex-ticket-self-review-fix.md":       "a550334bf98d1c668eb110e5063c1ffe5dace41b3529833b03b641332a72452f",
	"workflows/prompts/codex-ticket-self-review.md":           "501844249213d14646e9fe26b260f70b78f334433a3e7dac903763b98feba147",
	"workflows/prompts/codex-ticket-standard-review.md":       "3c5aa8558653f8624777b6ca0184761f829a36e7b8d2075f0c56994a87346889",
	"workflows/prompts/ticket-analyze.md":                     "fa2f80b96847b9e22e1909e34aaaf3b5eaa8979a4f35f17dc40f26283972218f",
	"workflows/prompts/ticket-commit.md":                      "17f6f6b04503d1af6e98de45845e865acd6f63875b9d7ef3182fbc670fcae68e",
	"workflows/prompts/ticket-e2e.md":                         "c752d58b55b1f79e256a9f00a651ea6a9bc607baa997e6686a52c8ad9dd4ffc5",
	"workflows/prompts/ticket-fix.md":                         "6f5eecf6d3fb2914a5749b294c3a63af7c273aed7db3dcacde2b543ab6197b17",
	"workflows/prompts/ticket-implement.md":                   "86a49b39090dec797aa3a1849ab71bc2ec7109a2179e64390f750b8beb3a32cd",
	"workflows/prompts/ticket-light-fix.md":                   "bc7806cab96dce6f51be98a7e37fe403c6ae8ec65cb3961a2d7589e8fd3b476a",
	"workflows/prompts/ticket-light-implement.md":             "1ffaffaff49da1e1927d095885114962e4ab9b67eb04429ce97dca2fa6ce6765",
	"workflows/prompts/ticket-light-self-review-fix.md":       "0d49d983dec880dd5353e6a2f2f343ea2ff3ef69bb5185798f2d2d453d314c00",
	"workflows/prompts/ticket-merge-review.md":                "b62648ca524a64e2d0e6432b474e5aa8049d4ed9a9667218136d93d58ccbf424",
	"workflows/prompts/ticket-merge.md":                       "c13504561ab9f50b6ba8e9eca7cccb04bd35136e18495f4edb7e30d21f280ee0",
	"workflows/prompts/ticket-respond.md":                     "a4fd87baa9af5bfed4cde8b063fb4af0300887b7cfd07cbdfbb2a562f9982b86",
	"workflows/prompts/ticket-self-review-fix.md":             "14891ed6697333df74df7d101518e58c913b0ae7607158cf31536a2ad97980c9",
	"workflows/prompts/ticket-self-review.md":                 "c67f45a01dd9c120f19efbe635686fe56226009b92660ef8874266a31f7b9643",
	"workflows/prompts/ticket-standard-peer-review.md":        "03b0acbcd224aad0586ff2fea3e7e9f43278c81ba9baa5b8507cec76a1a976c5",
	"workflows/schemas/codex-ticket-e2e-result.json":          "cca02c1b33fb5d955fe1e2d7289d78b61a4f4a9befae4d4e9a42edfbaf1284a5",
	"workflows/schemas/commit-result.json":                    "867ccad45788a84b2e7bd1735c8d858282fce929d4bb497fdca32d062660998b",
	"workflows/schemas/e2e-result.json":                       "0da9b579615fb10ecbc361845cf7b59203b6411dc08264aecf84f7b632a67d4d",
	"workflows/schemas/fix-result.json":                       "fb1df964be501918ecbd62f8518177296ad5f016d505a07ecc78b67e8baecd11",
	"workflows/schemas/implement-result.json":                 "424d676c68cac7b6ef42ac01ee28ac401dee0ec721f340d51fd6bf67893baa58",
	"workflows/schemas/self-review-result.json":               "d9407bd874fbb6dde1a6a6b26f376f4f1bcc7c49f9a6e7e9b98bdeee3d0a3cdb",
	"workflows/schemas/ticket-analysis.json":                  "61faecf6da607a81ed0e778fab3af6359ef93e90b870230043151d63bd23b868",
	"workflows/schemas/ticket-light-branch.json":              "34ea688a692e31b2384460b9302efbeb5864531589626277cab64d18e30f8dd2",
	"workflows/ticket-codex-claude-review.yaml":               "ca0d4ca36d78515340251d9abcb7d963c90f0617e0c48bf9229d78c8ff237178",
	"workflows/ticket-codex.yaml":                             "08a97f067f043f8fd753066b5caf8a9a8ad4370e449889b8ddfb9032a88fdf89",
	"workflows/ticket-light-codex-claude-review.yaml":         "e48754da72c1c24c15cccf3178bb8ea085ddf7ba6a43fb17730afb2d741f2731",
	"workflows/ticket-light-codex.yaml":                       "b62e03b5d31767d9ac0a7760dc15f93d86e2e8350071602668a5eff87b44e3c4",
	"workflows/ticket-light.yaml":                             "c4ce4eeea1bb8423997c10182af3342baa63b68d2b267864cad49a742757bc95",
	"workflows/ticket.yaml":                                   "ed9152317b863e2ccdc142b6e0f1dda853c82ac839c30c494ffc925afe3cc620",
	"workflows/prompts/peer-review.md":                        "77f89fd58c8ae470d7bf67688a9bb0a1f0a647e16fe8eafb5ad01256b565a75f",
	"workflows/prompts/sync-resolve.md":                       "4223c9176d287e1264e936545c66050aadbbe096a29efa7a6c6761a316f84b59",
	"workflows/schemas/ci-wait.json":                          "14953a84eb6018bae5e3c714eb38af83e4c838d79ecc3a60a9e95bbf792ceb87",
	"workflows/schemas/head-check.json":                       "614229b909bb008e59fc38d6b3368b05bb3000652b0a72adb3139841f60f928f",
	"workflows/schemas/linux-ci.json":                         "2246af1f941a73e750dd0d9dd2a12a95aadc946071afce8ea9f7814037aed8a2",
	"workflows/schemas/merge-review-result.json":              "309700ed25100e332b0747ca08429825bba54c8d5e8e8d55c5a376f68d464905",
	"workflows/schemas/quality-gate.json":                     "02d3d1dc63e1ed178f4f94e521426e1af721b87a1ec1faecc012e1afc9f0e36d",
	"workflows/schemas/resolve-ticket.json":                   "2949cfe8a8a86d31cb61e0d531b0daed4f373ef7469682b86cea41df4fc412de",
	"workflows/schemas/respond-result.json":                   "735a9eb5564aef20df6755e6a40ada23ac87fd3b49cd2d340e5d10c197fbd3e5",
	"workflows/schemas/standard-review-verification.json":     "66e18d23aa07d66b5d3a47d0444f6d8e59c3270cbeee2780350524eadeeb4246",
	"workflows/schemas/sync-resolve-result.json":              "a1f50208c264d89d1482ec734d9b4f9e87ee551feab08dab9f577c6d4070c117",
	"workflows/scripts/ci-wait-pr.sh":                         "d3da0ac3b6a4c3a98a8e4367e6047853b8c2df08f0d40b1398306044402fa309",
	"workflows/scripts/head-check.sh":                         "7ef659617cef5564355c05f5fc7a8f9ebce4859d70a0e651cc5b5c58bc5fac93",
	"workflows/scripts/linux-ci.sh":                           "26f804a74dafb4835fb06bf762641afeae6efea80b75ebb9bb3d98e993eef3b0",
	"workflows/scripts/quality-gate.sh":                       "15a640fd3133f6f96e7944ba6705d6f8f3b89e244b4aa1b7fd60506b03a8dc8f",
	"workflows/scripts/resolve-ticket.sh":                     "0a7026a6dfc8c4e6020c09f207bd63a3701a0597f15132d31baeab4e08d5b2ef",
	"workflows/scripts/ticket-light-branch.sh":                "9029f25ebb4462522a93bdb0261f2c49aa929a1f3e0794efd7ead5dac8f3d093",
}

// AC-2ec075e8: ticket・ticket-light とその派生の組み込みの定義・指示文・出力の型の中身は、ticket-v2 を足す前と同じ。
func TestTicketV2LeavesThePastVersionsUnchanged(t *testing.T) {
	for name, want := range ticketBeforeV2 {
		data, err := fs.ReadFile(assets.FS, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s changed: sha256 %s, want %s", name, got, want)
		}
	}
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
			{"`claude-harness:design-deviation-verifier`", "`claude-harness:attestation-verifier`", "呼べなかった", "`unverified`", "書いて進む"},
			{"呼べなかった役の名前", "確かめられなかった事項", "`unverified`"},
			{"Task の道具", "`run_in_background: false`"},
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
		{"`inputs.reviewers`", "Task ツール", "同時に起動"},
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
