package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// scripts/land-ci.sh を、実際の git（bare の origin と作業ツリー）と偽の gh で直接動かす試験（flywheel#1915）。本物の GitHub は呼ばない。

type landCIDoc struct {
	Outcome   string `json:"outcome"`
	CommitSHA string `json:"commit_sha"`
	Previous  string `json:"previous_sha"`
	Branch    string `json:"branch"`
	Workflow  string `json:"workflow"`
	RunID     string `json:"run_id"`
	RunURL    string `json:"run_url"`
	Reused    bool   `json:"reused"`
	Detail    string `json:"detail"`
}

// landCIRepo は、作業ブランチ feat の先頭（prev）に宛先 main の新しいコミットを取り込んで push した後（先頭は merged）の状態。
type landCIRepo struct {
	*linuxCIRepo
	prev, merged string
}

func newLandCIRepo(t *testing.T, mainFiles map[string]string) *landCIRepo {
	t.Helper()
	r := newLinuxCIRepo(t, mainFiles, map[string]string{"internal/x/x.go": "package x\n"})
	git(t, r.wt, "checkout", "-q", "main")
	writeFile(t, filepath.Join(r.wt, "other.txt"), "main moved\n", 0o644)
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "main moves")
	git(t, r.wt, "push", "-q", "origin", "main")
	git(t, r.wt, "checkout", "-q", r.branch)
	git(t, r.wt, "merge", "-q", "--no-ff", "-m", "Merge branch 'main'", "main")
	git(t, r.wt, "push", "-q", "origin", r.branch)
	return &landCIRepo{linuxCIRepo: r, prev: r.head, merged: git(t, r.wt, "rev-parse", "HEAD")}
}

func landCIRun(sha string, id int, status, conclusion string) string {
	return fmt.Sprintf(`{"databaseId":%d,"headSha":%q,"status":%q,"conclusion":%q,"url":"https://github.com/o/r/actions/runs/%d"}`, id, sha, status, conclusion, id)
}

func (r *landCIRepo) run(args ...string) (landCIDoc, int, string) {
	r.t.Helper()
	bin := filepath.Join(r.root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		r.t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(bin, "gh")); err != nil {
		if err := os.Symlink(abs(r.t, "testdata/scripts/fake-gh-linux-ci.sh"), filepath.Join(bin, "gh")); err != nil {
			r.t.Fatal(err)
		}
	}
	if args == nil {
		args = []string{"--base", "main", "--head", r.merged, "--prev", r.prev}
	}
	cmd := exec.Command("bash", append([]string{abs(r.t, "assets/files/workflows/scripts/land-ci.sh")}, args...)...)
	cmd.Dir = r.wt
	cmd.Env = append(append(os.Environ(), gitIdentity...),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "FAKE_GH_DIR="+r.ghDir,
		"LINUX_CI_POLL_SLEEP=0.05", "LINUX_CI_DISCOVER_TIMEOUT=1", "HOME="+r.root,
		"GIT_CONFIG_GLOBAL="+filepath.Join(r.root, ".gitconfig"), "GIT_CONFIG_NOSYSTEM=1")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	code := 0
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			r.t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	var doc landCIDoc
	if strings.TrimSpace(out.String()) != "" {
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			r.t.Fatalf("stdout is not JSON: %v\n%s", err, out.String())
		}
	}
	return doc, code, errb.String()
}

func (r *landCIRepo) dispatched() bool {
	return strings.Contains(r.calls(), "workflow\trun\t")
}

// 取り込む前の先頭に、手動で起動した run があれば、取り込みの後の先頭でも同じワークフローを作業ブランチで起動し、結果を待たずに返す。
func TestLandCIScriptDispatchesAtTheNewHeadWhenThePreviousHeadHadARun(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	old := landCIRun(r.prev, 100, "completed", "success")
	r.gh("run-list.before", "["+old+"]")
	r.gh("run-list.after", "["+landCIRun(r.merged, 101, "queued", "")+","+old+"]")
	d, code, errOut := r.run()
	if code != 0 || d.Outcome != "started" || d.Reused || d.RunID != "101" || d.CommitSHA != r.merged || d.Previous != r.prev || d.Workflow != "CI" || d.Branch != "feat" {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
	if !strings.Contains(r.calls(), "workflow\trun\tCI\t--ref\tfeat\n") {
		t.Errorf("CI was not dispatched at the branch:\n%s", r.calls())
	}
	if strings.Contains(r.calls(), "run\tview") {
		t.Errorf("the script waited for the run:\n%s", r.calls())
	}
}

// 取り込む前の先頭の run が失敗でも、あったことに変わりはない（呼び出し元は、前の先頭にチェックが 1 件でもあれば待つ）ので、起動する。
func TestLandCIScriptDispatchesEvenWhenThePreviousRunFailed(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	old := landCIRun(r.prev, 100, "completed", "failure")
	r.gh("run-list.before", "["+old+"]")
	r.gh("run-list.after", "["+landCIRun(r.merged, 101, "queued", "")+","+old+"]")
	if d, code, errOut := r.run(); code != 0 || d.Outcome != "started" || !r.dispatched() {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
}

// 取り込む前の先頭に手動の run が無ければ、起動しない（呼び出し元も、前の先頭にチェックが無ければ待たない）。
func TestLandCIScriptDoesNotDispatchWhenThePreviousHeadHadNoRun(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	r.gh("run-list.before", "["+landCIRun("0000000000000000000000000000000000000001", 90, "completed", "success")+"]")
	d, code, errOut := r.run()
	if code != 0 || d.Outcome != "not_needed" || d.RunID != "" {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
	if r.dispatched() {
		t.Errorf("CI was dispatched:\n%s", r.calls())
	}
}

// 取り込みの後の先頭に、進行中か成功の run が既にあれば、起動し直さない。失敗した run は使い回さず、起動し直す。
func TestLandCIScriptReusesARunAtTheNewHeadUnlessItFailed(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	old := landCIRun(r.prev, 100, "completed", "success")
	r.gh("run-list.before", "["+landCIRun(r.merged, 101, "in_progress", "")+","+old+"]")
	d, code, errOut := r.run()
	if code != 0 || d.Outcome != "started" || !d.Reused || d.RunID != "101" || r.dispatched() {
		t.Fatalf("code %d doc %+v stderr %s calls %s", code, d, errOut, r.calls())
	}

	r = newLandCIRepo(t, ciMain)
	old = landCIRun(r.prev, 100, "completed", "success")
	failed := landCIRun(r.merged, 101, "completed", "failure")
	r.gh("run-list.before", "["+failed+","+old+"]")
	r.gh("run-list.after", "["+landCIRun(r.merged, 102, "queued", "")+","+failed+","+old+"]")
	d, code, errOut = r.run()
	if code != 0 || d.Outcome != "started" || d.Reused || d.RunID != "102" || !r.dispatched() {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
}

// 宛先の宣言（.claude-harness/linux-ci.json）の workflow の名前で起動し、enabled: false なら起動しない。
func TestLandCIScriptFollowsTheDeclarationOfTheDestination(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, map[string]string{".github/workflows/linux.yml": linuxCIWorkflowNamed("Linux"), ".claude-harness/linux-ci.json": `{"workflow": "Linux"}`})
	old := landCIRun(r.prev, 100, "completed", "success")
	r.gh("run-list.before", "["+old+"]")
	r.gh("run-list.after", "["+landCIRun(r.merged, 101, "queued", "")+","+old+"]")
	if d, code, errOut := r.run(); code != 0 || d.Outcome != "started" || d.Workflow != "Linux" || !strings.Contains(r.calls(), "workflow\trun\tLinux\t--ref\tfeat\n") {
		t.Fatalf("code %d doc %+v stderr %s calls %s", code, d, errOut, r.calls())
	}

	r = newLandCIRepo(t, map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": `{"enabled": false}`})
	r.gh("run-list.before", "["+landCIRun(r.prev, 100, "completed", "success")+"]")
	if d, code, errOut := r.run(); code != 0 || d.Outcome != "disabled" || r.dispatched() {
		t.Fatalf("code %d doc %+v stderr %s calls %s", code, d, errOut, r.calls())
	}
}

// 宣言のワークフローの名前が - で始まるときは、宣言を使わず既定の名前（CI）で起動する（gh workflow run の引数として読まれない）。
func TestLandCIScriptIgnoresAWorkflowNameThatLooksLikeAFlag(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": `{"workflow": "--repo=evil/x", "enabled": false}`})
	old := landCIRun(r.prev, 100, "completed", "success")
	r.gh("run-list.before", "["+old+"]")
	r.gh("run-list.after", "["+landCIRun(r.merged, 101, "queued", "")+","+old+"]")
	d, code, errOut := r.run()
	if code != 0 || d.Outcome != "started" || d.Workflow != "CI" || strings.Contains(r.calls(), "evil") || !strings.Contains(r.calls(), "workflow\trun\tCI\t--ref\tfeat\n") {
		t.Fatalf("code %d doc %+v stderr %s calls %s", code, d, errOut, r.calls())
	}
}

// 作業ツリーのブランチが宛先と同じなら、宛先の ref では起動せず unverified で返す。
func TestLandCIScriptDoesNotDispatchAtTheDestinationBranch(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	r.gh("run-list.before", "["+landCIRun(r.prev, 100, "completed", "success")+"]")
	d, code, errOut := r.run("--base", "feat", "--head", r.merged, "--prev", r.prev)
	if code != 0 || d.Outcome != "unverified" || r.dispatched() || strings.Contains(r.calls(), "run\tlist") {
		t.Fatalf("code %d doc %+v stderr %s calls %s", code, d, errOut, r.calls())
	}
}

// 起動できない・run の一覧が読めない・起動した run が見つからない・起動の間に先頭が動いたときは、実行の失敗にせず unverified で返す。
func TestLandCIScriptReturnsUnverifiedInsteadOfFailing(t *testing.T) {
	t.Parallel()
	t.Run("the dispatch fails", func(t *testing.T) {
		r := newLandCIRepo(t, ciMain)
		r.gh("run-list.before", "["+landCIRun(r.prev, 100, "completed", "success")+"]")
		r.gh("workflow-run.code", "1")
		r.gh("workflow-run.err", "HTTP 403: Resource not accessible\n")
		if d, code, errOut := r.run(); code != 0 || d.Outcome != "unverified" || !strings.Contains(d.Detail, "HTTP 403") {
			t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
		}
	})
	t.Run("the run list is unreadable", func(t *testing.T) {
		r := newLandCIRepo(t, ciMain)
		r.gh("run-list.code", "1")
		if d, code, errOut := r.run(); code != 0 || d.Outcome != "unverified" || r.dispatched() {
			t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
		}
	})
	t.Run("the dispatched run never shows up", func(t *testing.T) {
		r := newLandCIRepo(t, ciMain)
		old := "[" + landCIRun(r.prev, 100, "completed", "success") + "]"
		r.gh("run-list.before", old)
		r.gh("run-list.after", old)
		if d, code, errOut := r.run(); code != 0 || d.Outcome != "unverified" || !r.dispatched() {
			t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
		}
	})
	t.Run("the head moved during the dispatch", func(t *testing.T) {
		r := newLandCIRepo(t, ciMain)
		old := landCIRun(r.prev, 100, "completed", "success")
		r.gh("run-list.before", "["+old+"]")
		r.gh("run-list.after", "["+landCIRun("0000000000000000000000000000000000000002", 101, "queued", "")+","+old+"]")
		if d, code, errOut := r.run(); code != 0 || d.Outcome != "unverified" || d.RunID != "101" {
			t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
		}
	})
}

// 引数の誤りだけが非 0。
func TestLandCIScriptRejectsBadArguments(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	for _, args := range [][]string{
		{"--base", "main", "--head", r.merged},
		{"--base", "main", "--head", "zzz", "--prev", r.prev},
		{"--base", "-x", "--head", r.merged, "--prev", r.prev},
		{"--base", "main", "--head", r.merged, "--prev", r.prev, "--extra", "1"},
		{"--base", "main", "--head", r.merged, "--prev", r.prev, "--branch", "-x"},
		{"--base", "main", "--head", r.merged, "--prev", r.prev, "--branch", ""},
	} {
		if d, code, _ := r.run(args...); code != 2 || d.Outcome != "" {
			t.Errorf("args %v: code %d doc %+v, want exit 2 and no output", args, code, d)
		}
	}
}

// flywheel#1922: reflect 系のフローは作業ツリーをブランチの上に置かない（detached）。起動する先（PR のブランチ）を --branch で受け取れば、
// そのブランチの run の一覧を読み、そのブランチで起動する。受け取らなければ、起動する先を決められず unverified（止めない）。
func TestLandCIScriptDispatchesAtTheGivenBranchFromADetachedWorktree(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	git(t, r.wt, "checkout", "-q", "--detach", r.merged)
	old := landCIRun(r.prev, 100, "completed", "success")
	r.gh("run-list.before", "["+old+"]")
	r.gh("run-list.after", "["+landCIRun(r.merged, 101, "queued", "")+","+old+"]")

	if d, code, errOut := r.run(); code != 0 || d.Outcome != "unverified" || r.dispatched() {
		t.Fatalf("without --branch: code %d doc %+v stderr %s, want unverified and no dispatch", code, d, errOut)
	}
	d, code, errOut := r.run("--base", "main", "--head", r.merged, "--prev", r.prev, "--branch", "feat")
	if code != 0 || d.Outcome != "started" || d.RunID != "101" || d.Branch != "feat" || d.CommitSHA != r.merged {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
	if !strings.Contains(r.calls(), "workflow\trun\tCI\t--ref\tfeat\n") {
		t.Errorf("CI was not dispatched at the given branch:\n%s", r.calls())
	}
	if !strings.Contains(r.calls(), "--branch\tfeat") {
		t.Errorf("the runs were not listed for the given branch:\n%s", r.calls())
	}
}

// flywheel#1995: --from_merge は、取り込みで中身が変わった道（land-push を通らない）で、publish が更新で、先頭の祖先の run から宛先を取り込んだマージが鎖にあるときだけ、
// その祖先の先頭を --prev にする。
func (r *landCIRepo) fromMerge(head string) (landCIDoc, int, string) {
	return r.run("--base", "main", "--head", head, "--from_merge", "true", "--published", "updated")
}

// ①取り込む前の先頭（マージの第 1 親）に手動の run があれば、取り込みの後の先頭で起動する。
func TestLandCIScriptFromMergeDispatchesWhenTheFirstParentHadARun(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	old := landCIRun(r.prev, 100, "completed", "success")
	r.gh("run-list.before", "["+old+"]")
	r.gh("run-list.after", "["+landCIRun(r.merged, 101, "queued", "")+","+old+"]")
	d, code, errOut := r.fromMerge(r.merged)
	if code != 0 || d.Outcome != "started" || d.RunID != "101" || d.CommitSHA != r.merged || d.Previous != r.prev {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
	if !strings.Contains(r.calls(), "workflow\trun\tCI\t--ref\tfeat\n") {
		t.Errorf("CI was not dispatched at the branch:\n%s", r.calls())
	}
}

// ②第 1 親に手動の run が無ければ起動しない。
func TestLandCIScriptFromMergeDoesNotDispatchWhenTheFirstParentHadNoRun(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	r.gh("run-list.before", "["+landCIRun("0000000000000000000000000000000000000001", 90, "completed", "success")+"]")
	d, code, errOut := r.fromMerge(r.merged)
	if code != 0 || d.Outcome != "not_needed" {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
	if r.dispatched() {
		t.Errorf("CI was dispatched:\n%s", r.calls())
	}
}

// ③最初の publish（opened）では、先頭が取り込みのマージでも起動しない（gh も呼ばない）。取り込みの無い先頭（マージが鎖に無い）も同じ。
func TestLandCIScriptFromMergeDoesNotDispatchOnTheFirstPublishOrWithoutAMerge(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	r.gh("run-list.before", "["+landCIRun(r.prev, 100, "completed", "success")+"]")
	if d, code, errOut := r.run("--base", "main", "--head", r.merged, "--from_merge", "true", "--published", "opened"); code != 0 || d.Outcome != "not_needed" {
		t.Fatalf("opened: code %d doc %+v stderr %s", code, d, errOut)
	}
	// マージの前の先頭（鎖にマージが無い）。祖先の run も無い。
	if d, code, errOut := r.fromMerge(r.prev); code != 0 || d.Outcome != "not_needed" {
		t.Fatalf("no merge: code %d doc %+v stderr %s", code, d, errOut)
	}
	if r.dispatched() {
		t.Errorf("CI was dispatched:\n%s", r.calls())
	}
}

// 取り込みの後に fix のコミットが増えても（先頭がマージでなくても）、手動の run がある先頭からマージが鎖にあれば、新しい先頭で起動する。
func TestLandCIScriptFromMergeDispatchesWhenCommitsFollowTheMerge(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	writeFile(t, filepath.Join(r.wt, "internal/x/y.go"), "package x\n", 0o644)
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "fix after the merge")
	fix := git(t, r.wt, "rev-parse", "HEAD")
	old := landCIRun(r.prev, 100, "completed", "success")
	r.gh("run-list.before", "["+old+"]")
	r.gh("run-list.after", "["+landCIRun(fix, 101, "queued", "")+","+old+"]")
	d, code, errOut := r.fromMerge(fix)
	if code != 0 || d.Outcome != "started" || d.Previous != r.prev || d.CommitSHA != fix {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
}

// 新しい先頭に失敗した run が既にある（linux-ci が起動して落ちた等）ときは、起動し直さない。
func TestLandCIScriptFromMergeDoesNotRedispatchOverAFailedRunAtTheHead(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	r.gh("run-list.before", "["+landCIRun(r.prev, 100, "completed", "success")+","+landCIRun(r.merged, 101, "completed", "failure")+"]")
	d, code, errOut := r.fromMerge(r.merged)
	if code != 0 || d.Outcome != "not_needed" || r.dispatched() {
		t.Fatalf("code %d doc %+v stderr %s calls %s", code, d, errOut, r.calls())
	}
}

// --prev と --from_merge は同時に渡せない。
func TestLandCIScriptRejectsPrevWithFromMerge(t *testing.T) {
	t.Parallel()
	r := newLandCIRepo(t, ciMain)
	if _, code, _ := r.run("--base", "main", "--head", r.merged, "--prev", r.prev, "--from_merge", "true", "--published", "updated"); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}
