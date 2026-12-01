package flow

import (
	"path/filepath"
	"testing"
)

func TestCodexBuiltinDefinitions(t *testing.T) {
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
		{"ticket-light", "ticket-light-codex", 0},
		{"reflect", "reflect-codex", 0},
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
	if _, err := resolveDefinitionForEngine(f.ws, "ticket", layout.WorkflowDir, filepath.Join(f.plugin, "scripts"), t.TempDir(), "codex"); err == nil {
		t.Fatal("unsupported builtin silently accepted")
	}
	d, err := resolveDefinitionForEngine(f.ws, "ticket-light", layout.WorkflowDir, filepath.Join(f.plugin, "scripts"), t.TempDir(), "claude")
	if err != nil || !d.ok() || d.WF.ID != "ticket-light" {
		t.Fatalf("Claude default changed: %v %v", d, err)
	}
}
