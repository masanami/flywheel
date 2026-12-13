package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// gitRepo は 1 コミットだけ持つ git の作業ツリーを作る（a.txt を追跡し、ignored/ を .gitignore で除く）。
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ignored"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"a.txt": "one\n", "b.txt": "two\n", ".gitignore": "ignored/\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// runIn は偽の claude が応答の前に実行する処理（カレントディレクトリは作業ツリー）を n 回目の応答に置く。
func (f *fake) runIn(n int, script string) {
	f.t.Helper()
	name := filepath.Join(f.dir, "responses", fmt.Sprintf("%d.run", n))
	if err := os.WriteFile(name, []byte(script), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func runReadOnlyFlow(t *testing.T, script string) (*runstate.State, *Engine, *fake, string) {
	t.Helper()
	repo := gitRepo(t)
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	if script != "" {
		f.runIn(1, script)
	}
	st, e := startWith(t, "llm-read-only", nil, func(e *Engine) { e.Cwd = repo })
	return st, e, f, repo
}

func firstExecution(t *testing.T, st *runstate.State) *runstate.StepExecution {
	t.Helper()
	steps := st.Unit(MainUnit).Rounds[0].Steps
	if len(steps) == 0 {
		t.Fatal("no step executions")
	}
	return steps[0]
}

// AC-44a9be6f: read_only のステップの終わりに作業ツリーが始まりと違うと、出力が成功でもステップは失敗になり、次へ進まない。
// 失敗の理由に変わったパスが入る。
func TestReadOnlyStepFailsWhenTheWorkingTreeChanges(t *testing.T) {
	for _, c := range []struct {
		name   string
		script string
		path   string
	}{
		{"modifies a tracked file", "echo changed >> a.txt\n", "a.txt"},
		{"adds an untracked file", "echo new > new.txt\n", "new.txt"},
		{"adds an untracked file in a new directory", "mkdir -p sub && echo new > sub/deep.txt\n", "sub/deep.txt"},
		{"stages a change", "echo staged >> b.txt && git add b.txt\n", "b.txt"},
		{"deletes a tracked file", "rm a.txt\n", "a.txt"},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, e, f, _ := runReadOnlyFlow(t, c.script)
			if st.Status != runstate.StatusFailed {
				t.Fatalf("status = %s (%s), want failed", st.Status, st.Reason)
			}
			x := firstExecution(t, st)
			if x.Step != "design" || x.Outcome != "step_error" {
				t.Fatalf("execution = %+v, want design step_error even though claude's output was a success", x)
			}
			if !strings.Contains(x.Error, "read_only") || !strings.Contains(x.Error, c.path) {
				t.Errorf("error = %q, want it to name read_only and %s", x.Error, c.path)
			}
			if startedCount(t, e, "next") != 0 || f.calls() != 1 {
				t.Errorf("the flow advanced past the failed read_only step (next started %d times, claude called %d times)", startedCount(t, e, "next"), f.calls())
			}
			if x.CostUSD == nil || !near(*x.CostUSD, 0.1) {
				t.Errorf("cost = %v, want the reported 0.1 kept on the failed step", x.CostUSD)
			}
		})
	}
}

// AC-64af68e8: 作業ツリーに差分が無ければ、read_only のステップは差分の確かめで失敗にならず、次へ進む。
func TestReadOnlyStepPassesWhenTheWorkingTreeIsUnchanged(t *testing.T) {
	for _, c := range []struct {
		name   string
		script string
	}{
		{"does nothing", ""},
		{"only reads", "cat a.txt > /dev/null && git status --short > /dev/null\n"},
		{"writes an ignored file", "echo log > ignored/out.txt\n"},
		{"changes and restores a file", "echo x >> a.txt && git checkout -- a.txt\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, e, f, _ := runReadOnlyFlow(t, c.script)
			if st.Status != runstate.StatusSucceeded {
				t.Fatalf("status = %s (%s), want succeeded", st.Status, st.Reason)
			}
			if startedCount(t, e, "next") != 1 || f.calls() != 2 {
				t.Errorf("next started %d times, claude called %d times, want 1 and 2", startedCount(t, e, "next"), f.calls())
			}
		})
	}
}

// 始まりから既に変わっていたパス（同じ状態のまま）は、差分に数えない。
func TestReadOnlyStepIgnoresChangesPresentAtTheStart(t *testing.T) {
	repo := gitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("u\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	st, _ := startWith(t, "llm-read-only", nil, func(e *Engine) { e.Cwd = repo })
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s), want succeeded", st.Status, st.Reason)
	}
}

// 始まりから変わっていたパスでも、状態が変わる（未ステージ → ステージ）と差分になる。
func TestReadOnlyStepDetectsAStateChangeOfAnAlreadyChangedPath(t *testing.T) {
	repo := gitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	f.runIn(1, "git add a.txt\n")
	st, _ := startWith(t, "llm-read-only", nil, func(e *Engine) { e.Cwd = repo })
	if st.Status != runstate.StatusFailed {
		t.Fatalf("status = %s (%s), want failed", st.Status, st.Reason)
	}
	if x := firstExecution(t, st); x.Outcome != "step_error" || !strings.Contains(x.Error, "a.txt") {
		t.Fatalf("execution = %+v", x)
	}
}

// gitStatusCalls は偽の git が記録した呼び出しのうち、作業ツリーの状態を取るもの（status --porcelain）を返す。
// 柵の組み立てが読む symbolic-ref など、read_only と関係のない呼び出しは数えない。
func gitStatusCalls(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.HasPrefix(l, "status --porcelain") {
			calls = append(calls, l)
		}
	}
	return calls
}

// read_only の無いステップは、作業ツリーを変えても失敗にならず、git を余計に起動しない。
func TestStepWithoutReadOnlyDoesNotRunGit(t *testing.T) {
	repo := gitRepo(t)
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	f.runIn(1, "echo changed >> a.txt\n")
	log := filepath.Join(t.TempDir(), "git-calls")
	gitStub := filepath.Join(t.TempDir(), "git")
	// 呼び出しを記録して本物の git へ渡す。
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gitStub, []byte("#!/bin/bash\necho \"$@\" >> '"+log+"'\nexec '"+realGit+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, _ := startWith(t, "llm-tools", nil, func(e *Engine) { e.Cwd, e.GitBin = repo, gitStub })
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s), want succeeded", st.Status, st.Reason)
	}
	if got := gitStatusCalls(t, log); len(got) != 0 {
		t.Errorf("git status was started for steps without read_only: %q", got)
	}
}

// read_only のステップは、起動の前後に git status を取る（鍵の無いステップとの対比）。
func TestReadOnlyStepRunsGitStatusBeforeAndAfter(t *testing.T) {
	repo := gitRepo(t)
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	log := filepath.Join(t.TempDir(), "git-calls")
	gitStub := filepath.Join(t.TempDir(), "git")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gitStub, []byte("#!/bin/bash\necho \"$@\" >> '"+log+"'\nexec '"+realGit+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, _ := startWith(t, "llm-read-only", nil, func(e *Engine) { e.Cwd, e.GitBin = repo, gitStub })
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	if got := gitStatusCalls(t, log); len(got) != 2 {
		t.Errorf("git status calls = %q, want exactly 2 (only the read_only step, before and after)", got)
	}
}

// 起動の前に作業ツリーの状態を取れないと（git の作業ツリーでない）、claude を起動せずにステップを失敗にする。
func TestReadOnlyStepFailsWithoutLaunchWhenTheTreeCannotBeRead(t *testing.T) {
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	st, _ := startWith(t, "llm-read-only", nil, func(e *Engine) { e.Cwd = t.TempDir() })
	if st.Status != runstate.StatusFailed {
		t.Fatalf("status = %s (%s), want failed", st.Status, st.Reason)
	}
	if x := firstExecution(t, st); x.Outcome != "step_error" || !strings.Contains(x.Error, "before the read_only step") {
		t.Fatalf("execution = %+v", x)
	}
	if f.calls() != 0 {
		t.Errorf("claude was launched %d times, want 0", f.calls())
	}
}

func TestParsePorcelainZAndChangedPaths(t *testing.T) {
	a := parsePorcelainZ([]byte(" M a.txt\x00?? new.txt\x00R  renamed.txt\x00old.txt\x00"))
	if len(a) != 3 {
		t.Fatalf("entries = %q", a)
	}
	b := parsePorcelainZ([]byte("M  a.txt\x00?? new.txt\x00R  renamed.txt\x00old.txt\x00A  extra.txt\x00"))
	got := strings.Join(changedPaths(a, b), ",")
	if got != "a.txt,extra.txt" {
		t.Errorf("changedPaths = %s, want a.txt,extra.txt", got)
	}
	if len(changedPaths(a, a)) != 0 {
		t.Error("identical states must have no changed paths")
	}
}

// 変えたまま非 0 終了した実行も、作業ツリーの変更として失敗にする（予約値の結果をそのまま返さない）。
func TestReadOnlyStepFailureAfterAChangeNamesTheChangedPaths(t *testing.T) {
	repo := gitRepo(t)
	f := newFake(t)
	f.respond(0, 1, "not json")
	f.runIn(1, "echo changed >> a.txt\n")
	st, _ := startWith(t, "llm-read-only", nil, func(e *Engine) { e.Cwd = repo })
	if st.Status != runstate.StatusFailed {
		t.Fatalf("status = %s (%s), want failed", st.Status, st.Reason)
	}
	if x := firstExecution(t, st); x.Outcome != "step_error" || !strings.Contains(x.Error, "a.txt") {
		t.Fatalf("execution = %+v, want the read_only violation naming a.txt", x)
	}
}

// 上限で止まった実行が作業ツリーを変えていたら、budget ゲートで待たせず（上限を上げて続けず）失敗にする。
func TestReadOnlyStepThatChangedTheTreeBeforeABudgetStopFails(t *testing.T) {
	repo := gitRepo(t)
	f := newFake(t)
	f.respond(0, 1, overBudget(1.9))
	f.runIn(1, "echo changed >> a.txt\n")
	st, _ := startWith(t, "llm-read-only", nil, func(e *Engine) { e.Cwd = repo })
	if st.Status != runstate.StatusFailed {
		t.Fatalf("status = %s (%s), want failed (not a budget gate)", st.Status, st.Reason)
	}
	if x := firstExecution(t, st); x.Outcome != "step_error" || !strings.Contains(x.Error, "a.txt") {
		t.Fatalf("execution = %+v", x)
	}
}

// 変えていない実行の上限での停止は、これまでどおり budget ゲートで待つ。
func TestReadOnlyStepBudgetStopWithoutAChangeStillWaits(t *testing.T) {
	repo := gitRepo(t)
	f := newFake(t)
	f.respond(0, 1, overBudget(1.9))
	st, _ := startWith(t, "llm-read-only", nil, func(e *Engine) { e.Cwd = repo })
	budgetGate(t, st)
}

// 最初の実行が作業ツリーを変えたまま失敗し、retry の実行が変えずに成功しても、retry は最初の実行の始まりと比べるので失敗のまま進まない。
func TestReadOnlyRetryDoesNotAdoptTheChangesOfThePreviousAttempt(t *testing.T) {
	repo := gitRepo(t)
	f := newFake(t)
	f.respond(0, 0, claudeResult("pass", 0.1))
	f.respond(1, 1, "not json")
	f.runIn(1, "echo changed >> a.txt\n")
	st, e := startWith(t, "llm-read-only-retry", nil, func(e *Engine) { e.Cwd = repo })
	if st.Status != runstate.StatusFailed || st.Reason != "design_error" {
		t.Fatalf("status = %s (%s), want failed design_error", st.Status, st.Reason)
	}
	if startedCount(t, e, "design") != 2 || startedCount(t, e, "next") != 0 {
		t.Errorf("design started %d times, next %d times, want 2 and 0", startedCount(t, e, "design"), startedCount(t, e, "next"))
	}
}
