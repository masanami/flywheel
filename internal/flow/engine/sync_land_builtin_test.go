package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"gopkg.in/yaml.v3"
)

// builtinLandSyncWorkflow は、同梱の定義 path の land-sync・land-sync-resolved の実際の定義（with 以外の遷移）を使い、
// それ以外を差し替えた試験用の定義を一時のディレクトリへ書いて、そのパスを返す。
//   - 衝突を直す land-sync-resolve（llm）は、実際の名前のまま merge-fixer の command に差し替える（resolved の代わりの pass で land-sync-resolved へ進む）
//   - 遷移の行き先の別のステップ（quality・check-route・land-push 等）は、同じ名前の何もしない command に差し替え、着いたら reached_<名前> で終える
//   - gate の行き先は gate_<名前> で終える
func builtinLandSyncWorkflow(t *testing.T, path string) string {
	t.Helper()
	data, err := fs.ReadFile(assets.FS, path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Limits map[string]any            `yaml:"limits"`
		Steps  map[string]map[string]any `yaml:"steps"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	steps := map[string]any{}
	var order []string // 最初のステップは land-sync（到達の検査が先頭のステップから辿るため、書く順を固定する）
	stub := func(id string) {
		order = append(order, id)
		steps[id] = map[string]any{"kind": "command", "run": "merge-fixer", "with": map[string]any{"mode": "none"},
			"output": "schemas/pass.json", "on": map[string]any{"pass": map[string]any{"done": "reached_" + strings.ReplaceAll(id, "-", "_")}}}
	}
	for _, id := range []string{"land-sync", "land-sync-resolved"} {
		stepDef, ok := doc.Steps[id]
		if !ok {
			t.Fatalf("%s: no step %s", path, id)
		}
		on := map[string]any{}
		for outcome, v := range stepDef["on"].(map[string]any) {
			switch x := v.(type) {
			case string:
				on[outcome] = x
				if _, seen := steps[x]; !seen && x != "land-sync-resolve" && x != "land-sync-resolved" {
					stub(x)
				}
			case map[string]any:
				if g, ok := x["gate"]; ok {
					on[outcome] = map[string]any{"done": "gate_" + g.(string)}
				} else {
					on[outcome] = x
				}
			default:
				t.Fatalf("%s: %s: unexpected transition %v", path, id, v)
			}
		}
		order = append(order, id)
		steps[id] = map[string]any{"kind": "pull-request", "action": "sync",
			"with": map[string]any{"base": "$inputs.base", "expect_head": "$inputs.expect_head"}, "on": on}
	}
	order = append(order, "land-sync-resolve")
	steps["land-sync-resolve"] = map[string]any{"kind": "command", "run": "merge-fixer", "with": map[string]any{"mode": "$inputs.mode"},
		"output": "schemas/pass.json", "on": map[string]any{"pass": "land-sync-resolved"}}
	wf := map[string]any{
		"schema": "harness.workflow/v1", "id": "builtin-land-sync",
		"inputs": map[string]any{
			"base": map[string]any{"type": "string", "required": true}, "mode": map[string]any{"type": "string", "required": true},
			"expect_head": map[string]any{"type": "string"},
		},
		"limits": map[string]any{"sync_resolve": doc.Limits["sync_resolve"]},
	}
	head, err := yaml.Marshal(wf)
	if err != nil {
		t.Fatal(err)
	}
	order = append([]string{"land-sync"}, slices.DeleteFunc(order, func(id string) bool { return id == "land-sync" })...)
	var sb strings.Builder
	sb.Write(head)
	sb.WriteString("steps:\n")
	// land-sync を先頭に、stub は land-sync の後（書いた順）。
	for _, id := range order {
		body, err := yaml.Marshal(map[string]any{id: steps[id]})
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimRight(string(body), "\n"), "\n") {
			sb.WriteString("  " + line + "\n")
		}
	}
	out := []byte(sb.String())
	dir := t.TempDir()
	schemas, err := os.ReadFile(testdata(t, "workflows", "schemas", "pass.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "schemas"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "schemas", "pass.json"), schemas, 0o644); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "builtin-land-sync.yaml")
	if err := os.WriteFile(p, out, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// landSyncBuiltinPaths は、land-sync-resolved のステップを持つ同梱の定義（実際に測る。コメントの言及は数えない）。
func landSyncBuiltinPaths(t *testing.T) []string {
	t.Helper()
	entries, err := fs.Glob(assets.FS, "workflows/*.yaml")
	if err != nil || len(entries) == 0 {
		t.Fatalf("no embedded workflows: %v", err)
	}
	var paths []string
	for _, p := range entries {
		data, err := fs.ReadFile(assets.FS, p)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Steps map[string]any `yaml:"steps"`
		}
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		if _, ok := doc.Steps["land-sync-resolved"]; ok {
			paths = append(paths, p)
		}
	}
	return paths
}

// runBuiltinLandSync は、衝突する宛先の更新を用意して、同梱の定義の land-sync の道を最後まで進める。
func runBuiltinLandSync(t *testing.T, wfPath, mode string) *runstate.State {
	t.Helper()
	p := newPREnv(t)
	p.advanceBase("conflict.txt", "main side\n")
	before := commitFile(t, p.repo, "conflict.txt", "branch side\n", "feat: the same file")
	rgit(t, p.repo, "push", "-q", "origin", p.branch)
	st, _ := p.tl.startFile(wfPath, map[string]any{"base": "main", "mode": mode, "expect_head": before})
	return st
}

func stepOutcomes(st *runstate.State) string {
	var parts []string
	for _, r := range st.Unit(MainUnit).Rounds {
		for _, s := range r.Steps {
			parts = append(parts, s.Step+":"+s.Outcome)
		}
	}
	return strings.Join(parts, " ")
}

// 同梱の定義（land-sync-resolved を持つもの）の land の取り込みの道: land-sync が conflict → land-sync-resolve が resolved の代わりの pass →
// land-sync-resolved が synced → quality へ進む。定義の遷移どおりに quality へ着く（head_moved で失敗しない）。
func TestBuiltinLandSyncResolvedPathReachesQuality(t *testing.T) {
	paths := landSyncBuiltinPaths(t)
	if len(paths) < 2 {
		t.Fatalf("definitions with land-sync-resolved = %v, want at least impl and impl-codex", paths)
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			st := runBuiltinLandSync(t, builtinLandSyncWorkflow(t, path), "ok")
			if st.Status != runstate.StatusSucceeded || st.Reason != "reached_quality" {
				t.Fatalf("status %s reason %s, want succeeded reached_quality (%s)", st.Status, st.Reason, stepOutcomes(st))
			}
			if got, want := stepOutcomes(st), "land-sync:conflict land-sync-resolve:pass land-sync-resolved:synced quality:pass"; got != want {
				t.Errorf("path = %q, want %q", got, want)
			}
		})
	}
}

// 衝突を解いたマージの外にコミットが足されたら、land-sync-resolved が not_merge_only を返し、定義の遷移どおり sync_not_merge_only で失敗する。
func TestBuiltinLandSyncResolvedFailsWhenACommitIsAddedOutsideTheMerge(t *testing.T) {
	for _, path := range landSyncBuiltinPaths(t) {
		t.Run(path, func(t *testing.T) {
			st := runBuiltinLandSync(t, builtinLandSyncWorkflow(t, path), "extra")
			if st.Status != runstate.StatusFailed || st.Reason != "sync_not_merge_only" {
				t.Fatalf("status %s reason %s, want failed sync_not_merge_only (%s)", st.Status, st.Reason, stepOutcomes(st))
			}
			if got, want := stepOutcomes(st), "land-sync:conflict land-sync-resolve:pass land-sync-resolved:not_merge_only"; got != want {
				t.Errorf("path = %q, want %q", got, want)
			}
		})
	}
}
