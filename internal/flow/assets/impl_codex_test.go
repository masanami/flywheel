package assets_test

import (
	"slices"
	"strings"
	"testing"
)

// impl-codex（impl の Codex 主体の形。flywheel#1867）の定義の形。

func TestEmbeddedImplCodexPassesValidation(t *testing.T) { validateEmbedded(t, "impl-codex") }

// ステップの集合は impl（skip-ci-mark を除く）と同じで、Codex のレビュー（codex-review）が Claude の別系統のレビュー（peer-review）に替わるだけ。
func TestImplCodexHasTheStepsOfImplWithAPeerReview(t *testing.T) {
	want := []string{}
	for _, id := range stepIDs(parseEmbedded(t, "impl")) {
		if id == "skip-ci-mark" {
			continue // [skip ci] の印（flywheel#2010）は impl だけが付ける。impl-codex は skip_ci_on_push を読まない（S2 として後回し）
		}
		if id == "codex-review" {
			id = "peer-review"
		}
		want = append(want, id)
	}
	slices.Sort(want)
	if got := stepIDs(parseEmbedded(t, "impl-codex")); !slices.Equal(got, want) {
		t.Errorf("impl-codex の steps = %v\nimpl から作った期待 = %v", got, want)
	}
}

// llm のステップは、別系統のレビュー（peer-review）だけが Claude で、ほかはすべて engine: codex を明示する（Codex のワークスペースで動く）。
// Codex のステップには pin_effort を書かない。
func TestImplCodexRunsEveryLLMStepOnCodexExceptThePeerReview(t *testing.T) {
	wf := parseEmbedded(t, "impl-codex")
	for _, s := range wf.Steps {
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

// 別系統のレビューのどの結果（使えないときを含む）でも、レビューのステップ（判断点）へ進み、結果と報告を遷移で渡す。
func TestImplCodexPeerReviewAlwaysGoesToTheReviewStep(t *testing.T) {
	wf := parseEmbedded(t, "impl-codex")
	peer := wf.Step("peer-review")
	if peer == nil {
		t.Fatal("peer-review が無い")
	}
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
	review := wf.Step("self-review")
	with := bindingText(review.With)
	if !strings.Contains(with, "peer=$edge.peer,") || !strings.Contains(with, "peer_report=$edge.peer_report") {
		t.Errorf("self-review.with = %s", with)
	}
	if review.Prompt != "prompts/impl-codex-review.md" || peer.Prompt != "prompts/impl-codex-peer-review.md" {
		t.Errorf("prompts: self-review %s, peer-review %s", review.Prompt, peer.Prompt)
	}
}
