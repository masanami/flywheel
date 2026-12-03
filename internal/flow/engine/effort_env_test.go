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

// #1279: claude の子の環境の effort の変数。親の値はどのステップでも外し、effort を指すステップのうち
// レビュアーを起動するステップ（with に reviewers を持つ）以外にだけ、定義の値を入れる。
func TestEffortEnvForLLMSteps(t *testing.T) {
	parent := []string{"PATH=/bin", EffortEnv + "=low", SubagentEffortEnv + "=low"}
	reviewer := &workflow.Step{ID: "check", With: []*workflow.Binding{
		{Name: ReviewersWith, Value: workflow.Value{Literal: "claude-harness:code-reviewer"}},
	}}
	cases := []struct {
		name   string
		step   *workflow.Step
		effort string
		want   []string
	}{
		{"agent with effort", &workflow.Step{ID: "implement", Agent: "claude-harness:feature-implementer"}, "high", []string{"high"}},
		{"no agent with effort", &workflow.Step{ID: "implement"}, "medium", []string{"medium"}},
		{"reviewer launcher with effort", reviewer, "xhigh", nil},
		{"agent without effort", &workflow.Step{ID: "implement", Agent: "claude-harness:feature-implementer"}, "", nil},
		{"no agent without effort", &workflow.Step{ID: "analyze"}, "", nil},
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
