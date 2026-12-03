package engine

import (
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

func envValues(env []string, name string) []string {
	var out []string
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); k == name {
			out = append(out, v)
		}
	}
	return out
}

// #1279: claude の子の環境の effort の変数。親の値はどのステップでも外し、定義で pin_effort: true を書いた
// ステップにだけ、定義の値を入れる（オプトイン）。
func TestEffortEnvForLLMSteps(t *testing.T) {
	parent := []string{"PATH=/bin", EffortEnv + "=low", SubagentEffortEnv + "=low"}
	reviewer := &workflow.Step{ID: "check", PinEffort: true, With: []*workflow.Binding{
		{Name: "reviewers", Value: workflow.Value{Literal: "claude-harness:code-reviewer"}},
	}}
	cases := []struct {
		name   string
		step   *workflow.Step
		effort string
		want   []string
	}{
		{"pinned agent step", &workflow.Step{ID: "implement", Agent: "claude-harness:feature-implementer", PinEffort: true}, "high", []string{"high"}},
		{"pinned step without agent", &workflow.Step{ID: "implement", PinEffort: true}, "medium", []string{"medium"}},
		{"unpinned agent step with effort", &workflow.Step{ID: "implement", Agent: "claude-harness:feature-implementer"}, "high", nil},
		{"unpinned step with effort (merge, respond, critique)", &workflow.Step{ID: "merge"}, "xhigh", nil},
		{"pinned step is decided by the mark, not by with.reviewers", reviewer, "xhigh", []string{"xhigh"}},
		{"pinned step without a resolved effort", &workflow.Step{ID: "implement", PinEffort: true}, "", nil},
		{"no effort", &workflow.Step{ID: "analyze"}, "", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := effortEnv(slices.Clone(parent), c.step, c.effort)
			if got := envValues(env, EffortEnv); !slices.Equal(got, c.want) {
				t.Errorf("%s = %v, want %v", EffortEnv, got, c.want)
			}
			if got := envValues(env, SubagentEffortEnv); len(got) != 0 {
				t.Errorf("%s from the parent must be removed: %v", SubagentEffortEnv, got)
			}
			if got := envValues(env, "PATH"); !slices.Equal(got, []string{"/bin"}) {
				t.Errorf("other variables must stay: PATH = %v", got)
			}
		})
	}
}
