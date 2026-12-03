package engine

import (
	"os/exec"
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

// gh pr merge を許すのは、組み込みの ticket・ticket-light の merge ステップだけ。既定ブランチへの push はそこでも拒否する。
func TestOnlyBuiltinTicketMergeStepMayMergePR(t *testing.T) {
	builtin := &runstate.DefinitionRecord{Source: runstate.DefinitionBuiltin}
	workspace := &runstate.DefinitionRecord{Source: runstate.DefinitionWorkspace}
	cases := []struct {
		workflow, step string
		def            *runstate.DefinitionRecord
		allowed        bool
	}{
		{"ticket", "merge", builtin, true},
		{"ticket-light", "merge", builtin, true},
		{"ticket", "respond", builtin, false},
		{"ticket", "implement", builtin, false},
		{"reflect", "merge", builtin, false},
		{"my-flow", "merge", builtin, false},
		{"ticket", "merge", workspace, false},
		{"ticket", "merge", nil, false},
	}
	for _, c := range cases {
		st := &runstate.State{Definition: c.def}
		st.Workflow.ID = c.workflow
		got := disallowedTools(st, &workflow.Step{ID: c.step}, []string{"main"})
		if denied := slices.Contains(got, "Bash(gh pr merge:*)"); denied == c.allowed {
			t.Errorf("%s/%s %+v: merge denied = %v", c.workflow, c.step, c.def, denied)
		}
		if !slices.Contains(got, "Bash(git push * main)") {
			t.Errorf("%s/%s: default branch push is not denied", c.workflow, c.step)
		}
	}
}

// 拒否する既定ブランチは origin/HEAD から読み、読めなければ main と master にする。
func TestDefaultBranchesForDenyRules(t *testing.T) {
	e := &Engine{}
	if got := e.protectedBranches(t.TempDir()); !slices.Equal(got, []string{"main", "master"}) {
		t.Errorf("without a repository = %q", got)
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if got := e.protectedBranches(dir); !slices.Equal(got, []string{"main", "trunk"}) {
		t.Errorf("with origin/HEAD = %q", got)
	}
}
