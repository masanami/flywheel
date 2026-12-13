package flow

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// #1279（2026-12-03 の決定）: 埋め込んだ定義で pin_effort を書くのは、ticket・ticket-light・ticket-v2 の実装と直しの本体
// （implement・self-review-fix・fix）だけ。merge・respond・critique などレビュアーを起動しうるステップや、ほかの定義には書かない。
func TestEmbeddedDefinitionsPinEffortOnlyOnImplementationAndFixes(t *testing.T) {
	t.Parallel()
	dir := filepath.Join("assets", "files", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"ticket":          {"fix", "implement", "self-review-fix"},
		"ticket-light":    {"fix", "implement", "self-review-fix"},
		"ticket-v2":       {"fix", "implement", "self-review-fix"},
		"ticket-light-v2": {"fix", "implement", "implement-fix", "self-review-fix"}, // implement-fix は、実装の途中の逸脱の後の続き（fix と同じ形）
		"ticket-minimal":  {"delegate", "fix"},
	}
	seen := 0
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok {
			continue
		}
		seen++
		wf, err := workflow.Load(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		var pinned []string
		for _, s := range wf.Steps {
			if s.PinEffort {
				pinned = append(pinned, s.ID)
			}
		}
		slices.Sort(pinned)
		if !slices.Equal(pinned, want[id]) {
			t.Errorf("%s: steps with pin_effort = %v, want %v", id, pinned, want[id])
		}
	}
	if seen < 2 {
		t.Fatalf("read %d embedded definitions", seen)
	}
}
