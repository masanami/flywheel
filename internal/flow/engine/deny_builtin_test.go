package engine

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// システムのすべての定義の、すべての llm のステップに、gh pr merge の拒否を渡す（Claude の --disallowedTools と、Codex の柵が見る
// mayMergePR）。定義を書き出してワークスペースに置いた実行でも同じ。
func TestEveryBuiltinLLMStepDeniesPRMerge(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "assets", "files", "workflows", "*.yaml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no built-in definition: %v", err)
	}
	for _, path := range paths {
		wf, err := workflow.Load(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		llm := 0
		for _, step := range wf.Steps {
			if step.Kind != "llm" {
				continue
			}
			llm++
			for _, source := range []string{runstate.DefinitionBuiltin, runstate.DefinitionWorkspace} {
				st := &runstate.State{Definition: &runstate.DefinitionRecord{Source: source}}
				st.Workflow.ID = wf.ID
				if mayMergePR(st, step) || !slices.Contains(disallowedTools(st, step, "main"), denyPRMerge) {
					t.Errorf("%s (%s): step %s may merge a PR", wf.ID, source, step.ID)
				}
			}
		}
		if llm == 0 {
			t.Errorf("%s has no llm step", wf.ID)
		}
	}
}
