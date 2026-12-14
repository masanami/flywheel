package assets_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// ticket-v2 の指示文が @名前 で指すサブエージェント（指示文の本文から拾う）と、ticket・ticket-light の資材が変わっていないことの試験。

func mentionNames(t *testing.T, promptFile string) []string {
	t.Helper()
	b, err := fs.ReadFile(assets.FS, "workflows/prompts/"+promptFile)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range workflow.AgentMentions(string(b)) {
		names = append(names, m.Name)
	}
	slices.Sort(names)
	return names
}

// AC-708cb1d8・AC-43ed2491・AC-43593318・AC-b6750ca3・AC-aa1c2795・AC-d07e8910:
// ticket-v2 の指示文から拾う @名前 の集まりと、claude-harness の名前が無いこと。
func TestTicketV2PromptsMentionTheirAgents(t *testing.T) {
	for file, want := range map[string][]string{
		"ticket-v2-self-review.md":               {"code-reviewer", "design-reviewer", "finding-verifier"},
		"ticket-v2-implement.md":                 {"attestation-verifier", "design-deviation-verifier"},
		"ticket-v2-implement-acceptance-only.md": {"attestation-verifier", "design-deviation-verifier"},
		"ticket-v2-respond.md":                   {"claim-advocate", "pr-comment-classifier"},
		"ticket-v2-fix.md":                       nil,
		"ticket-v2-self-review-fix.md":           nil,
	} {
		if got := mentionNames(t, file); !slices.Equal(got, want) {
			t.Errorf("%s mentions %v, want %v", file, got, want)
		}
		b, err := fs.ReadFile(assets.FS, "workflows/prompts/"+file)
		if err != nil {
			t.Fatal(err)
		}
		bad := "claude-harness:"
		if want == nil {
			bad = "claude-harness" // fix 系は claude-harness の文字列そのものが無い
		}
		if strings.Contains(string(b), bad) {
			t.Errorf("%s contains %q", file, bad)
		}
	}
}

// AC-a90d4d44: ticket-v2 の self-review の with に reviewers・verifier が無い。ほかの with は残る。
func TestTicketV2SelfReviewWithHasNoReviewersOrVerifier(t *testing.T) {
	got := map[string]bool{}
	for _, b := range parseEmbedded(t, "ticket-v2").Step("self-review").With {
		got[b.Name] = true
	}
	for _, name := range []string{"reviewers", "verifier"} {
		if got[name] {
			t.Errorf("ticket-v2 self-review with has %s", name)
		}
	}
	for _, name := range []string{"fix_threshold", "codex_review", "criteria_tests", "issue", "task_file", "base", "critical_design"} {
		if !got[name] {
			t.Errorf("ticket-v2 self-review with lost %s", name)
		}
	}
}

// 役を呼ぶ文は、Agent（Task）の道具の subagent_type に名前を渡すよう求める。Codex を並べて呼ぶ部分は変えず、起動できなければ failed にして進む。
func TestTicketV2SelfReviewPromptCallsRolesByName(t *testing.T) {
	p := readPrompt(t, "ticket-v2-self-review.md")
	for _, terms := range [][]string{
		{"@code-reviewer", "@design-reviewer", "`subagent_type`", "同時に起動"},
		{"`inputs.criteria_tests`", "E2E のテスト", "レビューの対象として渡す"},
		{"@finding-verifier", "`subagent_type`"},
		{"`claude-harness-run codex-review-runner", "裏で起動"},
		{"起動できなかった", "`failed`"},
	} {
		if !hasSentenceWith(p, terms...) {
			t.Errorf("no single sentence of ticket-v2-self-review.md has all of %q", terms)
		}
	}
	for _, old := range []string{"`inputs.reviewers`", "`inputs.verifier`"} {
		if strings.Contains(p, old) {
			t.Errorf("ticket-v2-self-review.md still reads %s", old)
		}
	}
}

// AC-2ec075e8: ticket・ticket-light とその派生の定義・指示文・出力の型の中身は、この変更の前と同じ（資材のハッシュを固定する）。
var unchangedTicketMaterials = map[string]string{
	"workflows/prompts/codex-ticket-analyze.md":               "b007d1d88390b7f40a42b5219850d9697726aa82acf1dd688fdf464e97c8e246",
	"workflows/prompts/codex-ticket-e2e.md":                   "218ac58cabb25852d4eed1311b4ba9e792e65e18cf59ae24394c4cbde76adda4",
	"workflows/prompts/codex-ticket-fix.md":                   "bfd1d774d558f4cb05a24a903c6da5d55ab5abf222ea4bfc99d9bcbc0869e40e",
	"workflows/prompts/codex-ticket-implement.md":             "22e4835a7907bbae0826d42e4fa349c7b554a68b60af5d3151bcfac83f37164c",
	"workflows/prompts/codex-ticket-light-fix.md":             "12b1b5a4cd8f9176f23a37d64e25bd743948a5be1ac53faf9d5340bd34fa048b",
	"workflows/prompts/codex-ticket-light-implement.md":       "b04f587feb0319221f4e0f1dbbab40203f21be54f45e8c537aca35631d78df7b",
	"workflows/prompts/codex-ticket-light-self-review-fix.md": "f4dbece09d861fdeb98f0865af367351f3bd8952a2d71e274051d92fd4498605",
	"workflows/prompts/codex-ticket-merge-review.md":          "9a417cfbf2d6d18ea3b7243c4839dd77022338e2fef34e887f4020ebbadd2bb6",
	"workflows/prompts/codex-ticket-merge.md":                 "6bd10785ce47de962cce50a8e0365851910106b7f3b90ff10cffbb0e875a7471",
	"workflows/prompts/codex-ticket-respond.md":               "65cf613917fdaf89aecfe7873f46a16be24ae8d4564519fa1db353fe6a9a5e0c",
	"workflows/prompts/codex-ticket-review-verify.md":         "4629e24ad20adee3021bd2628e7194ffa2477ff12d84b7e23f23974ff5f43657",
	"workflows/prompts/codex-ticket-self-review-fix.md":       "a550334bf98d1c668eb110e5063c1ffe5dace41b3529833b03b641332a72452f",
	"workflows/prompts/codex-ticket-self-review.md":           "501844249213d14646e9fe26b260f70b78f334433a3e7dac903763b98feba147",
	"workflows/prompts/codex-ticket-standard-review.md":       "3c5aa8558653f8624777b6ca0184761f829a36e7b8d2075f0c56994a87346889",
	"workflows/prompts/ticket-analyze.md":                     "fa2f80b96847b9e22e1909e34aaaf3b5eaa8979a4f35f17dc40f26283972218f",
	"workflows/prompts/ticket-commit.md":                      "17f6f6b04503d1af6e98de45845e865acd6f63875b9d7ef3182fbc670fcae68e",
	"workflows/prompts/ticket-e2e.md":                         "c752d58b55b1f79e256a9f00a651ea6a9bc607baa997e6686a52c8ad9dd4ffc5",
	"workflows/prompts/ticket-fix.md":                         "efb8cede06251bd9b45512980ab5097e21a57a8c19ea96b77bdb1e0ab357b04b",
	"workflows/prompts/ticket-implement.md":                   "86a49b39090dec797aa3a1849ab71bc2ec7109a2179e64390f750b8beb3a32cd",
	"workflows/prompts/ticket-light-fix.md":                   "dfed853e35edc319574ce19de028eb0c2e8805b3439f1958c52fac284a96c28d",
	"workflows/prompts/ticket-light-implement.md":             "1ffaffaff49da1e1927d095885114962e4ab9b67eb04429ce97dca2fa6ce6765",
	"workflows/prompts/ticket-light-self-review-fix.md":       "0d49d983dec880dd5353e6a2f2f343ea2ff3ef69bb5185798f2d2d453d314c00",
	"workflows/prompts/ticket-merge-review.md":                "b62648ca524a64e2d0e6432b474e5aa8049d4ed9a9667218136d93d58ccbf424",
	"workflows/prompts/ticket-merge.md":                       "c13504561ab9f50b6ba8e9eca7cccb04bd35136e18495f4edb7e30d21f280ee0",
	"workflows/prompts/ticket-respond-continue.md":            "aba734d1924fb6fd7b1bbc7e98bd84144b9b4519693f2098a68b1e08d8ba57c4",
	"workflows/prompts/ticket-respond.md":                     "a4fd87baa9af5bfed4cde8b063fb4af0300887b7cfd07cbdfbb2a562f9982b86",
	"workflows/prompts/ticket-self-review-fix.md":             "14891ed6697333df74df7d101518e58c913b0ae7607158cf31536a2ad97980c9",
	"workflows/prompts/ticket-self-review.md":                 "cf62db7a8c0e481912ea92d1951eb29df5ff45b4d33a7dbe4243352c1caff108",
	"workflows/prompts/ticket-standard-peer-review.md":        "960832f172cd7a73ab36d78191fbf94782cdcb440cd2d98cfad6222bb810c789",
	"workflows/schemas/codex-ticket-e2e-result.json":          "cca02c1b33fb5d955fe1e2d7289d78b61a4f4a9befae4d4e9a42edfbaf1284a5",
	"workflows/schemas/resolve-ticket.json":                   "5e291fbe418a757d5792423811fce2f8930ef1168f06ead6ceaaa9711f22fb2c",
	"workflows/schemas/ticket-analysis.json":                  "61faecf6da607a81ed0e778fab3af6359ef93e90b870230043151d63bd23b868",
	"workflows/schemas/ticket-light-branch.json":              "34ea688a692e31b2384460b9302efbeb5864531589626277cab64d18e30f8dd2",
	"workflows/ticket-codex-claude-review.yaml":               "82352d1a456f9ecbc28ce5910aad5dca40e905dfc4218ec8c20512f3383c7483",
	"workflows/ticket-codex.yaml":                             "b1c79367d35ba0ffeab5e1aecce570b622a29231ba7620b923399be1359d6d0d",
	"workflows/ticket-light-codex-claude-review.yaml":         "0bac5ea1ffed707fc51b7f42902424930bb5e9a84ca34a8822072618f05f8ce2",
	"workflows/ticket-light-codex.yaml":                       "97b53f7d8b8fb8d6ad0a9d0adc993741c31c7e8c3826f6c85486ea690e768f4d",
	"workflows/ticket-light.yaml":                             "fd04378d4d6986ea5b2624bb9963f6fdc4d5696a376326f53916a338da15c9cb",
	"workflows/ticket.yaml":                                   "b3737854ffbf0195ac7d2d238bd984019ed0fa0886c939640dddc078bc8a8fb1",
}

func TestTicketAndTicketLightMaterialsAreUnchanged(t *testing.T) {
	for f, want := range unchangedTicketMaterials {
		b, err := fs.ReadFile(assets.FS, f)
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s changed: sha256 %s, want %s", f, got, want)
		}
	}
}

// AC-19b9dfa4: ticket-v2・spec-draft-v2（@名前 で役を呼ぶフロー。拾う名前は spec_draft_v2_test.go が確かめる）のほかの組み込みのフロー
// （ticket・ticket-light とその派生・reflect・spec-draft とその派生）の llm のステップの指示文は
// @名前 を拾わない。拾わなければ、起動の引数に --agents は付かない。例外は ticket-light-v2 のレビューのステップ（self-review）だけで、
// Codex が使えないときに代える Claude のレビュー役（code-reviewer・design-reviewer）を @名前 で指す（flywheel#1932）。
func TestOtherBuiltinFlowsPromptsMentionNoAgents(t *testing.T) {
	entries, err := fs.ReadDir(assets.FS, "workflows")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok || id == "ticket-v2" || id == "spec-draft-v2" {
			continue
		}
		for _, s := range parseEmbedded(t, id).Steps {
			if s.Prompt == "" {
				continue
			}
			seen++
			got := mentionNames(t, strings.TrimPrefix(s.Prompt, "prompts/"))
			if id == "ticket-light-v2" && s.ID == "self-review" {
				if !slices.Equal(got, []string{"code-reviewer", "design-reviewer"}) {
					t.Errorf("ticket-light-v2 self-review mentions %v, want code-reviewer and design-reviewer", got)
				}
				continue
			}
			if len(got) != 0 {
				t.Errorf("%s step %s (%s) mentions %v", id, s.ID, s.Prompt, got)
			}
		}
	}
	if seen == 0 {
		t.Error("no llm step was checked")
	}
}
