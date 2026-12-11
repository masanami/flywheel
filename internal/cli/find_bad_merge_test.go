package cli

// 原因のマージを絞るスクリプト scripts/find-bad-merge.sh を、一時の git のリポジトリと偽の gh で流す試験。

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type badMergeRepo struct {
	dir string
	env []string
}

func (r badMergeRepo) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = r.dir, r.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newBadMergeRepo は、main に m0〜m5 を積み、m5 を origin/main にしたリポジトリを作る。m3 はマージコミットで、
// 取り込んだ側のコミット side は main の履歴（first parent）に数えない。手元の main は origin/main より 1 つ先にする。
func newBadMergeRepo(t *testing.T) (badMergeRepo, []string, string) {
	t.Helper()
	r := badMergeRepo{dir: t.TempDir()}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			r.env = append(r.env, kv)
		}
	}
	r.env = append(r.env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	r.git(t, "init", "-q", "-b", "main")
	var commits []string
	var side string
	for i := range 6 {
		if i == 3 {
			r.git(t, "checkout", "-q", "-b", "side")
			r.git(t, "commit", "-q", "--allow-empty", "-m", "side")
			side = r.git(t, "rev-parse", "HEAD")
			r.git(t, "checkout", "-q", "main")
			r.git(t, "merge", "-q", "--no-ff", "-m", "m3", "side")
		} else {
			r.git(t, "commit", "-q", "--allow-empty", "-m", fmt.Sprintf("m%d", i))
		}
		commits = append(commits, r.git(t, "rev-parse", "HEAD"))
	}
	r.git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	r.git(t, "commit", "-q", "--allow-empty", "-m", "local only")
	return r, commits, side
}

func (r badMergeRepo) run(t *testing.T, gh, ghFails string, args ...string) (string, string, error) {
	t.Helper()
	script := filepath.Join(repoRoot(t), "scripts", "find-bad-merge.sh")
	// スクリプトは子プロセスが読むため、go test のキャッシュは変更を知らない。読んでおけば変更でキャッシュが無効になる。
	if _, err := os.ReadFile(script); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", append([]string{script}, args...)...)
	cmd.Dir = r.dir
	cmd.Env = append(append([]string{}, r.env...), "PATH="+gh+":"+os.Getenv("PATH"), "TEST_GH_DIR="+gh, "TEST_GH_FAIL="+ghFails)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// ghRuns は、成功した手動の run の一覧（コミットと、その run がフルか）を偽の gh の応答にする。
func ghRuns(t *testing.T, runs ...struct {
	commit string
	jobs   string
}) string {
	t.Helper()
	fixtures := map[string]string{}
	var list []string
	for i, run := range runs {
		id := 100 + i
		list = append(list, fmt.Sprintf(`{"databaseId":%d,"headSha":%q}`, id, run.commit))
		fixtures[fmt.Sprintf("view-%d.json", id)] = run.jobs
	}
	fixtures["list-.json"] = "[" + strings.Join(list, ",") + "]"
	return newFakeGH(t, fixtures)
}

type ghRun = struct {
	commit string
	jobs   string
}

func TestFindBadMergeListsTheRangeSinceTheLastFullSuccess(t *testing.T) {
	t.Parallel()
	r, m, side := newBadMergeRepo(t)
	// m4 は軽い成功だけ、side は main の履歴の外。直近のフルの成功は m1（m0 はより古い）。
	gh := ghRuns(t, ghRun{m[4], lightRunJobs}, ghRun{side, fullRunJobs}, ghRun{m[0], fullRunJobs}, ghRun{m[1], fullRunJobs})
	refs := r.git(t, "for-each-ref")
	for name, args := range map[string][]string{"default is origin/main": nil, "given commit": {m[5]}} {
		out, errOut, err := r.run(t, gh, "", args...)
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, errOut)
		}
		want := "last full success: " + m[1] + " m1 (run 103)\n" +
			"failing commit: " + m[5] + " m5\n" +
			"commits since the last full success (4, oldest first):\n" +
			"  " + m[2] + " m2\n" +
			"  " + m[3] + " m3\n" +
			"  " + m[4] + " m4\n" +
			"  " + m[5] + " m5\n" +
			"midpoint: " + m[3] + " m3\n"
		if out != want {
			t.Fatalf("%s: output =\n%s\nwant\n%s", name, out, want)
		}
	}
	if after := r.git(t, "for-each-ref"); after != refs {
		t.Fatalf("the script changed refs:\n%s\n->\n%s", refs, after)
	}
	for _, call := range strings.Split(strings.TrimSpace(fakeGHCalls(t, gh)), "\n") {
		if !strings.HasPrefix(call, "run list ") && !strings.HasPrefix(call, "run view ") {
			t.Fatalf("the script must only read runs, but called gh %s", call)
		}
	}
}

func TestFindBadMergeWithOneCommitLeftNamesItAsTheCause(t *testing.T) {
	t.Parallel()
	r, m, _ := newBadMergeRepo(t)
	out, errOut, err := r.run(t, ghRuns(t, ghRun{m[1], fullRunJobs}), "", m[2])
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	for _, want := range []string{"(1, oldest first):\n  " + m[2] + " m2\n", "midpoint: none (the only commit left is the cause: " + m[2] + ")\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output does not contain %q:\n%s", want, out)
		}
	}
}

func TestFindBadMergeFailsWithAReason(t *testing.T) {
	t.Parallel()
	r, m, side := newBadMergeRepo(t)
	for _, tc := range []struct {
		name    string
		runs    []ghRun
		ghFails string
		args    []string
		reason  string
	}{
		{name: "no runs", reason: "no successful full CI run"},
		{name: "only light successes", runs: []ghRun{{m[1], lightRunJobs}, {m[4], lightRunJobs}}, reason: "no successful full CI run"},
		{name: "success only on the failing commit and outside its history", runs: []ghRun{{m[5], fullRunJobs}, {side, fullRunJobs}}, args: []string{m[2]}, reason: "no successful full CI run"},
		{name: "gh run list fails", runs: []ghRun{{m[1], fullRunJobs}}, ghFails: "list", reason: "gh run list failed"},
		{name: "gh run view fails", runs: []ghRun{{m[1], fullRunJobs}}, ghFails: "view", reason: "gh run view 100 failed"},
		{name: "unknown commit", args: []string{"no-such-commit"}, reason: "cannot find the commit no-such-commit"},
		{name: "too many arguments", args: []string{m[5], m[1]}, reason: "usage:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, errOut, err := r.run(t, ghRuns(t, tc.runs...), tc.ghFails, tc.args...)
			if err == nil || out != "" || !strings.Contains(errOut, tc.reason) {
				t.Fatalf("err=%v stdout=%q stderr=%q, want a failure mentioning %q", err, out, errOut, tc.reason)
			}
		})
	}
}
