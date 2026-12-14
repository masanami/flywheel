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
	for _, b := range parseEmbedded(t, "impl-heavy").Step("self-review").With {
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

// AC-2ec075e8: ticket・ticket-light の派生（Codex 主体の 4 本）の定義・指示文・出力の型の中身は、この変更の前と同じ（資材のハッシュを固定する）。
// 引退した ticket・ticket-light と、それだけが使っていた指示文は flywheel#1867 で消したので、ここから外した。
var unchangedTicketMaterials = map[string]string{
	"workflows/prompts/codex-ticket-merge-review.md": "9a417cfbf2d6d18ea3b7243c4839dd77022338e2fef34e887f4020ebbadd2bb6",
	"workflows/prompts/codex-ticket-merge.md":        "6bd10785ce47de962cce50a8e0365851910106b7f3b90ff10cffbb0e875a7471",
	"workflows/prompts/codex-ticket-respond.md":      "65cf613917fdaf89aecfe7873f46a16be24ae8d4564519fa1db353fe6a9a5e0c",
	"workflows/prompts/ticket-commit.md":             "17f6f6b04503d1af6e98de45845e865acd6f63875b9d7ef3182fbc670fcae68e",
	"workflows/prompts/ticket-implement.md":          "86a49b39090dec797aa3a1849ab71bc2ec7109a2179e64390f750b8beb3a32cd",
	"workflows/prompts/ticket-light-implement.md":    "1ffaffaff49da1e1927d095885114962e4ab9b67eb04429ce97dca2fa6ce6765",
	"workflows/prompts/ticket-merge-review.md":       "b62648ca524a64e2d0e6432b474e5aa8049d4ed9a9667218136d93d58ccbf424",
	"workflows/prompts/ticket-merge.md":              "c13504561ab9f50b6ba8e9eca7cccb04bd35136e18495f4edb7e30d21f280ee0",
	"workflows/prompts/ticket-respond-continue.md":   "aba734d1924fb6fd7b1bbc7e98bd84144b9b4519693f2098a68b1e08d8ba57c4",
	"workflows/prompts/ticket-respond.md":            "a4fd87baa9af5bfed4cde8b063fb4af0300887b7cfd07cbdfbb2a562f9982b86",
	"workflows/schemas/codex-ticket-e2e-result.json": "cca02c1b33fb5d955fe1e2d7289d78b61a4f4a9befae4d4e9a42edfbaf1284a5",
	"workflows/schemas/resolve-ticket.json":          "5e291fbe418a757d5792423811fce2f8930ef1168f06ead6ceaaa9711f22fb2c",
	"workflows/schemas/ticket-analysis.json":         "61faecf6da607a81ed0e778fab3af6359ef93e90b870230043151d63bd23b868",
	"workflows/schemas/ticket-light-branch.json":     "34ea688a692e31b2384460b9302efbeb5864531589626277cab64d18e30f8dd2",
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
		if !ok || id == "impl-heavy" || id == "spec-draft-v2" {
			continue
		}
		for _, s := range parseEmbedded(t, id).Steps {
			if s.Prompt == "" {
				continue
			}
			seen++
			got := mentionNames(t, strings.TrimPrefix(s.Prompt, "prompts/"))
			if id == "impl" && s.ID == "self-review" {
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
