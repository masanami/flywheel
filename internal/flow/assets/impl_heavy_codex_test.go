package assets_test

import (
	"slices"
	"strings"
	"testing"
)

// impl-heavy-codex（impl-heavy の Codex 主体の形。flywheel#1867）の定義の形。

func TestEmbeddedImplHeavyCodexPassesValidation(t *testing.T) {
	validateEmbedded(t, "impl-heavy-codex")
}

// ステップの集合は impl-heavy に peer-review（Claude の別系統のレビュー）を足したもの。
func TestImplHeavyCodexHasTheStepsOfImplHeavyAndAPeerReview(t *testing.T) {
	want := append(stepIDs(parseEmbedded(t, "impl-heavy")), "peer-review")
	slices.Sort(want)
	if got := stepIDs(parseEmbedded(t, "impl-heavy-codex")); !slices.Equal(got, want) {
		t.Errorf("impl-heavy-codex の steps = %v\nwant %v", got, want)
	}
}

// レビューのステップより前の道（e2e-route の no・e2e の pass）と、直した後（self-review-fix の pass）は peer-review へ入る。
// ほかのステップの種類・遷移・with は impl-heavy と同じ（変えたのは engine・model・effort・指示文と、レビューの 2 つのステップだけ）。
func TestImplHeavyCodexKeepsTheRouteOfImplHeavy(t *testing.T) {
	heavy, codex := parseEmbedded(t, "impl-heavy"), parseEmbedded(t, "impl-heavy-codex")
	prompts := map[string]string{
		"implement":    "prompts/impl-heavy-codex-implement.md",
		"respond":      "prompts/codex-ticket-respond.md",
		"merge-review": "prompts/codex-ticket-merge-review.md",
	}
	for _, s := range heavy.Steps {
		if s.ID == "self-review" {
			continue
		}
		c := codex.Step(s.ID)
		want := stepText(s)
		if p, ok := prompts[s.ID]; ok {
			want = strings.Replace(want, "prompt="+s.Prompt, "prompt="+p, 1)
		}
		want = strings.ReplaceAll(want, "|self-review|", "|peer-review|")
		if got := stepText(c); got != want {
			t.Errorf("%s differs from impl-heavy:\n%s\n---\n%s", s.ID, got, want)
		}
	}
	for _, id := range []string{"self-review"} {
		want := strings.Replace(stepText(heavy.Step(id)), "output=schemas/self-review-result.json", "output=schemas/impl-heavy-codex-review-result.json", 1)
		got := stepText(codex.Step(id))
		for _, line := range []string{"on=", "kind=llm"} {
			if strings.Contains(want, line) && !strings.Contains(got, line) {
				t.Errorf("self-review lost %s", line)
			}
		}
		if !strings.Contains(got, "on=findings=>goto|self-review-fix|") || !strings.Contains(got, "clean=>step|commit|") {
			t.Errorf("self-review transitions = %s", got)
		}
	}
}

// llm のステップは、別系統のレビュー（peer-review）だけが Claude で、ほかはすべて engine: codex を明示する。pin_effort は書かない。
func TestImplHeavyCodexRunsEveryLLMStepOnCodexExceptThePeerReview(t *testing.T) {
	for _, s := range parseEmbedded(t, "impl-heavy-codex").Steps {
		if s.Kind != "llm" {
			continue
		}
		want := "codex"
		if s.ID == "peer-review" {
			want = "claude"
		}
		if s.Engine != want {
			t.Errorf("%s: engine %q, want %q", s.ID, s.Engine, want)
		}
		if s.PinEffort {
			t.Errorf("%s: pin_effort は Codex のステップに書かない", s.ID)
		}
	}
}

// 別系統のレビューのどの結果（使えないときを含む）でも、レビューのステップへ進み、結果と報告を遷移で渡す。
func TestImplHeavyCodexPeerReviewAlwaysGoesToTheReviewStep(t *testing.T) {
	wf := parseEmbedded(t, "impl-heavy-codex")
	peer := wf.Step("peer-review")
	on := map[string]string{}
	for _, e := range peer.On {
		on[e.Outcome] = transitionText(e.T)
	}
	for _, outcome := range []string{"reviewed", "incomplete", "step_error", "step_timeout", "invalid_output"} {
		got := on[outcome]
		if !strings.Contains(got, "|self-review|") || !strings.Contains(got, "peer=") || !strings.Contains(got, "peer_report=") {
			t.Errorf("peer-review.%s = %s", outcome, got)
		}
	}
	with := bindingText(wf.Step("self-review").With)
	for _, b := range []string{"peer=$edge.peer,", "peer_report=$edge.peer_report", "criteria_tests=$steps.implement.criteria_tests"} {
		if !strings.Contains(with, b) {
			t.Errorf("self-review.with = %s, want %s", with, b)
		}
	}
}

// Codex のステップの指示文は、サブエージェント（@名前）を呼ぶ手順を持たない（Codex には渡す口が無い）。
func TestImplHeavyCodexPromptsOnCodexStepsCallNoSubagents(t *testing.T) {
	for _, s := range parseEmbedded(t, "impl-heavy-codex").Steps {
		if s.Kind != "llm" || s.Engine != "codex" {
			continue
		}
		p := embeddedPrompt(t, strings.TrimPrefix(s.Prompt, "prompts/"))
		for _, bad := range []string{"`subagent_type`", "@code-reviewer", "@finding-verifier", "@design-deviation-verifier", "@attestation-verifier", "@pr-comment-classifier"} {
			if strings.Contains(p, bad) {
				t.Errorf("%s (%s) still reads %s", s.ID, s.Prompt, bad)
			}
		}
	}
}
