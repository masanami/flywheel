package flow

import (
	"path/filepath"
	"testing"
)

func TestCodexBuiltinDefinitions(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.4.0")
	env, _, _ := f.env()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		claude     int
	}{
		{"impl", "impl-codex", 1}, // 別系統のレビュー（peer-review）だけが Claude
		{"impl-heavy", "impl-heavy-codex", 1},
		{"ticket-light-v2", "impl-codex", 1}, // 古い名前は、いまの名前（impl）を読み替えた先
		{"ticket-v2", "impl-heavy-codex", 1},
		{"ticket-codex-claude-review", "ticket-codex-claude-review", 1},
		{"merge-to-default", "merge-to-default-codex", 0},
		{"spec-draft", "spec-draft-codex", 0},
		{"ticket-light-codex-claude-review", "ticket-light-codex-claude-review", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := resolveDefinitionForEngine(f.ws, tc.name, layout.WorkflowDir, filepath.Join(f.plugin, "scripts"), t.TempDir(), "codex")
			if err != nil || !d.ok() {
				t.Fatalf("definition %v, %v", d, err)
			}
			defer d.cleanup()
			if d.WF.ID != tc.want {
				t.Fatalf("workflow %q", d.WF.ID)
			}
			count := 0
			for _, s := range d.WF.Steps {
				if s.Kind == "llm" && s.Provider() == "claude" {
					count++
				}
			}
			if count != tc.claude {
				t.Fatalf("Claude steps=%d, want %d", count, tc.claude)
			}
		})
	}
	if _, err := resolveDefinitionForEngine(f.ws, "unknown-builtin", layout.WorkflowDir, filepath.Join(f.plugin, "scripts"), t.TempDir(), "codex"); err == nil {
		t.Fatal("unknown flow silently accepted")
	}
	for _, name := range []string{"impl-heavy", "impl-minimal", "spec-draft"} {
		d, err := resolveDefinitionForEngine(f.ws, name, layout.WorkflowDir, filepath.Join(f.plugin, "scripts"), t.TempDir(), "claude")
		if err != nil || !d.ok() || d.WF.ID != name {
			t.Fatalf("Claude default changed: %v %v", d, err)
		}
		for _, step := range d.WF.Steps {
			if step.Kind == "llm" && step.Provider() != "claude" {
				t.Fatalf("Claude default %q has provider %q", name, step.Provider())
			}
		}
	}
}
