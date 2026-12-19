package workflow

import (
	"testing"
)

// 重いフロー（impl-heavy・impl-heavy-codex）の respond.pushed を ci に付け替えた既存の上書きは、書き換えずに読み込め、
// レビュー対応の push の後に ci へ直接進む（決めるステップ ci-decide を通らない。docs/features/ci-wait-once-before-main.md の機能要件 7）。
// ci へ入る遷移が $edge を渡さなくても、定義の検査を通る（ci・ci-head・linux-ci は、付け替えで入っても値の無い経路を作らない）。
func TestRespondPushedOverrideToCIStillLoadsAndGoesStraightToCI(t *testing.T) {
	RegisterObservation("pr-state", []string{"merged", "open", "closed"})
	RegisterObservationInputs("pr-state", "pr")
	for _, id := range []string{"impl-heavy", "impl-heavy-codex"} {
		t.Run(id, func(t *testing.T) {
			src := OverrideSource{Layer: LayerRepo, Path: "/ov/respond-pushed.yaml", Data: []byte("schema: harness.workflow-override/v1\nworkflow: " + id + "\nsteps:\n  respond: { on: { pushed: ci } }\n")}
			wf, err := LoadWithOverrides(bundledPath(t, id), bundledOpts(t), []OverrideSource{src})
			if err != nil {
				t.Fatalf("the override must load unchanged: %v", err)
			}
			tr := wf.Step("respond").OnFor("pushed")
			if tr == nil || tr.Kind != TStep || tr.Target != "ci" {
				t.Fatalf("respond.pushed = %+v, want the plain step ci", tr)
			}
			// 付け替えた道は ci-decide を通らず、ci → ci-head → linux-ci へ進む。
			for _, outcome := range []string{"green", "none", "skipped"} {
				if ci := wf.Step("ci").OnFor(outcome); ci == nil || ci.Target != "ci-head" {
					t.Errorf("ci.%s = %+v, want ci-head", outcome, ci)
				}
			}
		})
	}
}
