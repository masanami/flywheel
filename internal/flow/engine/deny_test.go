package engine

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

func disallowedValues(argv []string) []string {
	i := slices.Index(argv, "--disallowedTools")
	if i < 0 {
		return nil
	}
	var out []string
	for _, a := range argv[i+1:] {
		if strings.HasPrefix(a, "--") {
			break
		}
		out = append(out, a)
	}
	return out
}

// llm ステップが起動する claude には、gh pr merge と既定ブランチへの git push の拒否を渡し、作業ブランチへの push は拒否しない。
func TestLLMLaunchDeniesMergeAndDefaultBranchPush(t *testing.T) {
	f := newFake(t)
	f.respond(1, 0, claudeResult("pass", 0.4))
	start(t, "llm", map[string]any{"issue": 42})
	got := disallowedValues(f.argv(1))
	for _, w := range []string{"Bash(gh pr merge:*)", "Bash(git push * main)", "Bash(git push *:main)", "Bash(git push *--all*)"} {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
	for _, bad := range []string{"Bash(git push:*)", "Bash(git push *)"} {
		if slices.Contains(got, bad) {
			t.Errorf("%q would block pushing the work branch", bad)
		}
	}
}

// gh pr merge を許すかは、ステップの宣言 allow_pr_merge で決める（フロー名や出どころによらない）。
// 宣言が無いときは、移行の間だけ、システムか出どころの記録が無い run の ticket・ticket-light の merge を許す。
func TestMayMergePRFollowsStepDeclaration(t *testing.T) {
	builtin := &runstate.DefinitionRecord{Source: runstate.DefinitionBuiltin}
	workspace := &runstate.DefinitionRecord{Source: runstate.DefinitionWorkspace}
	cases := []struct {
		name, workflow, step string
		def                  *runstate.DefinitionRecord
		set, allow           bool
		allowed              bool
	}{
		{"declared builtin", "ticket", "merge", builtin, true, true, true},
		{"declared workspace ticket", "ticket", "merge", workspace, true, true, true},
		{"declared other flow and step", "my-flow", "land", workspace, true, true, true},
		{"declared false on ticket merge", "ticket", "merge", builtin, true, false, false},
		{"legacy builtin ticket merge", "ticket", "merge", builtin, false, false, true},
		{"legacy builtin ticket-light merge", "ticket-light", "merge", builtin, false, false, true},
		{"legacy unrecorded ticket merge", "ticket", "merge", nil, false, false, true},
		{"legacy workspace ticket merge", "ticket", "merge", workspace, false, false, false},
		{"legacy builtin ticket respond", "ticket", "respond", builtin, false, false, false},
		{"legacy builtin reflect merge", "merge-to-default", "merge", builtin, false, false, false},
		{"legacy unrecorded other flow", "my-flow", "merge", nil, false, false, false},
		{"lineage ticket does not allow", "my-flow", "merge", &runstate.DefinitionRecord{Source: runstate.DefinitionBuiltin, Lineage: "ticket"}, false, false, false},
	}
	for _, c := range cases {
		st := &runstate.State{Definition: c.def}
		st.Workflow.ID = c.workflow
		got := disallowedTools(st, &workflow.Step{ID: c.step, AllowPRMerge: c.allow, AllowPRMergeSet: c.set}, "main")
		if denied := slices.Contains(got, "Bash(gh pr merge:*)"); denied == c.allowed {
			t.Errorf("%s: merge denied = %v", c.name, denied)
		}
		if !slices.Contains(got, "Bash(git push * main)") {
			t.Errorf("%s: default branch push is not denied", c.name)
		}
	}
}

// 引用符で囲んだ名前の形も拒否する。
func TestPushDenyRulesCoverQuotedNames(t *testing.T) {
	got := PushDenyRules("trunk")
	for _, w := range []string{
		"Bash(git push * 'main')", `Bash(git push * "main")`, `Bash(git push *:main")`, "Bash(git push *:main')",
		`Bash(git push * "+refs/heads/trunk" *)`, "Bash(git push * +trunk)", "Bash(git push *:refs/heads/trunk)",
	} {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q", w)
		}
	}
}

// 守る既定ブランチは resolve の出力の default_branch、無ければ origin/HEAD。どちらも無ければ空（main と master を拒否する）。
func TestDefaultBranchForDenyRules(t *testing.T) {
	for k, v := range map[string]string{"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.DevNull, "HOME": t.TempDir()} {
		t.Setenv(k, v)
	}
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	e := &Engine{}
	if got := e.defaultBranch(&runstate.Unit{}, t.TempDir()); got != "" {
		t.Errorf("without a repository = %q", got)
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if got := e.defaultBranch(&runstate.Unit{}, dir); got != "trunk" {
		t.Errorf("with origin/HEAD = %q", got)
	}
	u := &runstate.Unit{Outputs: map[string]json.RawMessage{"resolve": json.RawMessage(`{"default_branch":"develop"}`)}}
	if got := e.defaultBranch(u, dir); got != "develop" {
		t.Errorf("with resolve output = %q", got)
	}
	if got := PushDenyRules(""); !slices.Contains(got, "Bash(git push * master)") || !slices.Contains(got, "Bash(git push * main)") {
		t.Errorf("unknown default branch must deny main and master: %q", got)
	}
}

// llm ステップの起動は、解決した既定ブランチ（ここでは origin/HEAD の指す trunk）への push の拒否を渡す。
func TestLLMLaunchDeniesPushToResolvedDefaultBranch(t *testing.T) {
	f := newFake(t)
	f.respond(1, 0, claudeResult("pass", 0.4))
	git := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(git, []byte("#!/bin/sh\necho refs/remotes/origin/trunk\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	startWith(t, "llm", map[string]any{"issue": 42}, func(e *Engine) { e.GitBin = git })
	got := disallowedValues(f.argv(1))
	for _, w := range []string{"Bash(git push * trunk)", "Bash(git push *:trunk)", "Bash(git push * main)"} {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
}

// 昇格前の検査が落ちたときの直し（promotion-fix）は、どの作業ブランチへも git push させない（検査が通った後にだけフローが push する）。ほかのステップは作業ブランチへの push を拒否しない。
func TestDisallowedToolsDenyPushOnlyForPromotionFix(t *testing.T) {
	st := &runstate.State{}
	st.Workflow.ID = "merge-to-default"
	fix := disallowedTools(st, &workflow.Step{ID: "promotion-fix"}, "main")
	for _, w := range []string{"Bash(git push)", "Bash(git push *)"} {
		if !slices.Contains(fix, w) {
			t.Errorf("promotion-fix: missing %q", w)
		}
	}
	other := disallowedTools(st, &workflow.Step{ID: "sync-resolve"}, "main")
	if slices.Contains(other, "Bash(git push *)") {
		t.Errorf("sync-resolve: a work branch push must not be denied")
	}
}
