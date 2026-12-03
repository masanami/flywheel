package flow

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	denyMergeRule = "Bash(gh pr merge:*)"
	denyPushRule  = "Bash(git push * main)"
)

// claudeCalls は偽の claude が受けた起動の回数。
func (f *fixture) claudeCalls() int {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.fdir, "count"))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

// claudeArgvForStep は step の最初の起動が偽の claude へ渡した argv。起動の順に頼らず、
// 実行の記録の指示文のログ（logs/<step>.1.prompt.md）と、偽の claude が受けた標準入力を突き合わせて特定する。
func (f *fixture) claudeArgvForStep(id, step string) []string {
	f.t.Helper()
	prompt, err := os.ReadFile(filepath.Join(runsDir(f.ws), id, "logs", step+".1.prompt.md"))
	if err != nil {
		f.t.Fatalf("prompt log of %s: %v", step, err)
	}
	for n := 1; n <= f.claudeCalls(); n++ {
		if string(prompt) == f.claudeCallFile(n, "stdin") {
			return f.claudeArgv(n)
		}
	}
	f.t.Fatalf("no claude call for step %s", step)
	return nil
}

// assertDenied は argv に gh pr merge の拒否（merge）と既定ブランチへの push の拒否があるかを確かめる。
func assertDenied(t *testing.T, what string, argv []string, merge bool) {
	t.Helper()
	if got := slices.Contains(argv, denyMergeRule); got != merge {
		t.Errorf("%s: gh pr merge denied = %v, want %v", what, got, merge)
	}
	if !slices.Contains(argv, denyPushRule) {
		t.Errorf("%s: pushing the default branch is not denied: %v", what, argv)
	}
}

// 組み込みの ticket-light の merge（allow_pr_merge: true）には gh pr merge の拒否を付けず、ほかのステップには付ける。
func TestTicketLightMergeStepMayMergePR(t *testing.T) {
	f, extra := newLightFixture(t)
	id := f.startLight(append(extra, "uses_integration=true", "challenge_id=C-1")...)
	first := f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	if first.RequestedAction == nil || first.RequestedAction.Kind != "review" {
		t.Fatalf("not at review: %+v", first)
	}
	f.respond(f.claudeCalls()+1, claudeStructured(map[string]any{"outcome": "blocked", "summary": decisionReport}, 1))
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "ready", HasInput: true}); code != ExitOK {
		t.Fatalf("resume exit %d: %s", code, errOut)
	}
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	assertDenied(t, "merge", f.claudeArgvForStep(id, "merge"), false)
	for _, step := range []string{"implement", "self-review", "commit"} {
		assertDenied(t, step, f.claudeArgvForStep(id, step), true)
	}
}

// spec-draft の llm のステップには、gh pr merge と既定ブランチへの push の拒否を付ける。
func TestSpecDraftLLMStepsDenyMergeAndPush(t *testing.T) {
	f := newSpecFixture(t, `[]`)
	id := f.startSpec(0)
	f.finished(id, "succeeded")
	if f.claudeCalls() == 0 {
		t.Fatal("no claude call")
	}
	for n := 1; n <= f.claudeCalls(); n++ {
		assertDenied(t, "spec-draft call "+itoa(n), f.claudeArgv(n), true)
	}
}
