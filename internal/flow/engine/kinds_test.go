package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// tools は偽の git・gh・worktree スクリプトの置き場（実際の git・gh を呼ばずに PR-4 の種類を試す）。
type tools struct {
	t             *testing.T
	git, gh, wt   string
	gitBin, ghBin string
	cwd           string
}

func newTools(t *testing.T) *tools {
	t.Helper()
	tl := &tools{t: t, git: t.TempDir(), gh: t.TempDir(), wt: t.TempDir(), cwd: t.TempDir(),
		gitBin: testdata(t, "scripts", "fake-git.sh"), ghBin: testdata(t, "scripts", "fake-gh.sh")}
	t.Setenv("FAKE_GIT_DIR", tl.git)
	t.Setenv("FAKE_GH_DIR", tl.gh)
	t.Setenv("FAKE_WT_DIR", tl.wt)
	return tl
}

func (tl *tools) write(dir, name, content string) {
	tl.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		tl.t.Fatal(err)
	}
}

func (tl *tools) read(dir, name string) string {
	tl.t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return string(data)
}

// start は tools の偽物を使って run を開始し、最初のゲートか終端まで進める。
func (tl *tools) start(name string, inputs map[string]any) (*runstate.State, *Engine) {
	tl.t.Helper()
	return tl.startFile(testdata(tl.t, "workflows", name+".yaml"), inputs)
}

// startFile は start の、定義のファイルのパスを直に渡す版（定義のディレクトリはそのファイルのもの）。
func (tl *tools) startFile(path string, inputs map[string]any) (*runstate.State, *Engine) {
	t := tl.t
	t.Helper()
	scripts := testdata(t, "scripts")
	wf, err := workflow.LoadAndValidate(path, workflow.Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	raw := map[string]json.RawMessage{}
	for k, v := range inputs {
		b, _ := json.Marshal(v)
		raw[k] = b
	}
	e, err := Start(StartParams{RunsDir: t.TempDir(), WF: wf, Inputs: raw, ScriptsDir: scripts, WorkflowDir: filepath.Dir(path), Cwd: tl.cwd, Origin: "test"})
	if err != nil {
		t.Fatal(err)
	}
	e.GitBin, e.GhBin = tl.gitBin, tl.ghBin
	e.KillGrace, e.PollInterval = time.Second, 20*time.Millisecond
	st, err := e.Loop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st, e
}

func (tl *tools) resume(e *Engine) *runstate.State {
	tl.t.Helper()
	st, _, err := e.Run.Load()
	if err != nil {
		tl.t.Fatal(err)
	}
	e2, err := Reopen(e.Run, st)
	if err != nil {
		tl.t.Fatal(err)
	}
	e2.GitBin, e2.GhBin, e2.KillGrace, e2.PollInterval = e.GitBin, e.GhBin, e.KillGrace, e.PollInterval
	st, err = e2.Resolve(context.Background(), Resolution{Actor: "resume", Channel: "non-tty"})
	if err != nil {
		tl.t.Fatal(err)
	}
	return st
}

func output(t *testing.T, st *runstate.State, step string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(st.Unit(MainUnit).Outputs[step], &m); err != nil {
		t.Fatalf("output of %s: %v (%s)", step, err, st.Unit(MainUnit).Outputs[step])
	}
	return m
}

func realpath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// --- select -----------------------------------------------------------------

func TestSelectTakesTheEnumValueAsTheOutcome(t *testing.T) {
	for _, choice := range []string{"left", "right"} {
		st, _ := run(t, "sel", map[string]any{"json": fmt.Sprintf(`{"outcome":"ok","choice":%q}`, choice)})
		if st.Status != runstate.StatusSucceeded || st.Reason != "went_"+choice {
			t.Fatalf("choice %s: status %s reason %s", choice, st.Status, st.Reason)
		}
		if got := steps(st); strings.Join(got, ",") != "route:ok,pick:"+choice {
			t.Fatalf("steps = %v", got)
		}
	}
}

// --- workspace ----------------------------------------------------------------

// acquire が worktree-setup で作った作業ツリーの中で後続のステップが動き、release はそれを消す。
func TestWorkspaceCreatedIsUsedAndReleased(t *testing.T) {
	tl := newTools(t)
	st, _ := tl.start("ws", nil)
	if st.Status != runstate.StatusSucceeded || st.Reason != "released" {
		t.Fatalf("status %s reason %s: %s", st.Status, st.Reason, steps(st))
	}
	wt := filepath.Join(realpath(t, tl.wt), "wt")
	if got := strings.TrimSpace(tl.read(tl.wt, "setup.calls")); got != "7 feature/issue-7-x main" {
		t.Errorf("worktree-setup args = %q", got)
	}
	if got := output(t, st, "acquire"); got["outcome"] != "created" || got["worktree_path"] != wt || got["provided_by"] != "runtime" {
		t.Errorf("acquire output = %v", got)
	}
	if got := output(t, st, "work")["dir"]; got != wt {
		t.Errorf("the step after acquire ran in %v, want the worktree %s", got, wt)
	}
	if got := output(t, st, "work")["scripts_dir"]; got != testdata(t, "scripts") {
		t.Errorf("HARNESS_SCRIPTS_DIR = %v", got)
	}
	if got := strings.TrimSpace(tl.read(tl.wt, "cleanup.calls")); got != wt+" --skip-if-dirty" {
		t.Errorf("worktree-cleanup args = %q", got)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("the worktree the run created was not removed: %v", err)
	}
	ws := st.Unit(MainUnit).Workspace
	if ws == nil || !ws.Created || !ws.Released || !ws.Removed || ws.ProvidedBy != "runtime" {
		t.Errorf("workspace = %+v", ws)
	}
}

// 呼び出し元が渡した作業ツリーは検証して provided とし、release は消さない（worktree-cleanup を呼ばない）。
func TestWorkspaceProvidedIsNeverRemoved(t *testing.T) {
	tl := newTools(t)
	provided := t.TempDir()
	tl.write(provided, ".fake-branch", "feature/issue-7-callers\n")
	st, _ := tl.start("ws", map[string]any{"provided": provided})
	if st.Status != runstate.StatusSucceeded || st.Reason != "kept" {
		t.Fatalf("status %s reason %s: %s", st.Status, st.Reason, steps(st))
	}
	if tl.read(tl.wt, "setup.calls") != "" {
		t.Errorf("worktree-setup was called for a provided worktree")
	}
	if tl.read(tl.wt, "cleanup.calls") != "" {
		t.Errorf("worktree-cleanup was called for a worktree the caller provided")
	}
	if _, err := os.Stat(provided); err != nil {
		t.Errorf("the provided worktree is gone: %v", err)
	}
	acq := output(t, st, "acquire")
	if acq["outcome"] != "provided" || acq["provided_by"] != "caller" || acq["branch"] != "feature/issue-7-callers" {
		t.Errorf("acquire output = %v", acq)
	}
	if got := output(t, st, "work")["dir"]; got != realpath(t, provided) {
		t.Errorf("the step after acquire ran in %v, want the provided worktree %s", got, provided)
	}
	if ws := st.Unit(MainUnit).Workspace; ws.Created || ws.Removed || ws.ProvidedBy != "caller" {
		t.Errorf("workspace = %+v", ws)
	}
}

// 同じブランチの既存の作業ツリーを再利用した（この run が作っていない）場合も、release は消さない。
func TestWorkspaceReusedThatThisRunDidNotCreateIsKept(t *testing.T) {
	tl := newTools(t)
	if err := os.Mkdir(filepath.Join(tl.wt, "wt"), 0o755); err != nil { // 同じブランチの worktree が既に在る
		t.Fatal(err)
	}
	st, _ := tl.start("ws", nil)
	if st.Status != runstate.StatusSucceeded || st.Reason != "kept" {
		t.Fatalf("status %s reason %s", st.Status, st.Reason)
	}
	if output(t, st, "acquire")["outcome"] != "reused" {
		t.Errorf("acquire = %v", output(t, st, "acquire"))
	}
	if tl.read(tl.wt, "cleanup.calls") != "" {
		t.Errorf("worktree-cleanup was called for a reused worktree this run did not create")
	}
}

// この run が作った作業ツリーを取り直した（reused）なら、作ったのはこの run のままで、release が消す。
func TestWorkspaceReacquiredByTheSameRunIsStillRemoved(t *testing.T) {
	tl := newTools(t)
	st, _ := tl.start("ws-twice", nil)
	if st.Status != runstate.StatusSucceeded || st.Reason != "released" {
		t.Fatalf("status %s reason %s: %v", st.Status, st.Reason, steps(st))
	}
	if output(t, st, "again")["outcome"] != "reused" {
		t.Fatalf("again = %v", output(t, st, "again"))
	}
	if _, err := os.Stat(filepath.Join(tl.wt, "wt")); !os.IsNotExist(err) {
		t.Errorf("the worktree this run created was not removed: %v", err)
	}
}

// run が止まっている間に作業ツリーが消され、同じパスに別の run が作り直したら、release はそれを消さない
// （パスが同じでも、この run の印が無い作業ツリーは自分のものではない）。
func TestWorkspaceReleaseKeepsAWorktreeRecreatedBySomeoneElse(t *testing.T) {
	tl := newTools(t)
	st, e := tl.start("ws-gate", nil)
	if st.Status != runstate.StatusWaiting {
		t.Fatalf("status %s", st.Status)
	}
	mark := filepath.Join(tl.wt, "wt", ".fake-gitdir", ownerFile)
	if got := tl.read(filepath.Dir(mark), ownerFile); got != st.RunID+" main\n" {
		t.Fatalf("ownership mark = %q", got)
	}
	tl.write(filepath.Dir(mark), ownerFile, "20260101-000000-other main\n") // 別の run が作り直した
	st, err := resolve(t, e, input("go"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != runstate.StatusSucceeded || st.Reason != "kept" {
		t.Fatalf("status %s reason %s", st.Status, st.Reason)
	}
	if tl.read(tl.wt, "cleanup.calls") != "" {
		t.Errorf("worktree-cleanup was called for a worktree another run re-created")
	}
}

// 呼び出し元の作業ツリーが base そのもの・detached なら、後続が base へ push しうるので conflict。
func TestWorkspaceProvidedOnTheBaseIsAConflict(t *testing.T) {
	for _, b := range []string{"main", "HEAD"} {
		tl := newTools(t)
		provided := t.TempDir()
		tl.write(provided, ".fake-branch", b+"\n")
		st, _ := tl.start("ws", map[string]any{"provided": provided})
		if st.Status != runstate.StatusFailed || st.Reason != "conflict" {
			t.Fatalf("branch %s: status %s reason %s", b, st.Status, st.Reason)
		}
	}
}

func TestWorkspaceDirtyIsKept(t *testing.T) {
	tl := newTools(t)
	tl.write(tl.wt, "cleanup.dirty", "")
	st, _ := tl.start("ws", nil)
	if st.Status != runstate.StatusSucceeded || st.Reason != "dirty" {
		t.Fatalf("status %s reason %s", st.Status, st.Reason)
	}
	if ws := st.Unit(MainUnit).Workspace; !ws.Released || ws.Removed {
		t.Errorf("workspace = %+v", ws)
	}
}

// 払い出し先が使えない（別ブランチの worktree・未登録のディレクトリ・別のリポジトリ）なら conflict。
// それ以外の worktree-setup の失敗は step_error（conflict に丸めない）。
func TestWorkspaceConflict(t *testing.T) {
	t.Run("different branch", func(t *testing.T) {
		tl := newTools(t)
		tl.write(tl.wt, "setup.stderr", "Error: worktree path '/x/issue-7' is already registered for a different branch ('other', expected 'feature/issue-7-x'). Refusing to overwrite; resolve manually.\n")
		st, _ := tl.start("ws", nil)
		if st.Status != runstate.StatusFailed || st.Reason != "conflict" {
			t.Fatalf("status %s reason %s", st.Status, st.Reason)
		}
		if st.Unit(MainUnit).Workspace != nil {
			t.Errorf("a conflict must not record a workspace")
		}
	})
	t.Run("unregistered directory", func(t *testing.T) {
		tl := newTools(t)
		tl.write(tl.wt, "setup.stderr", "Error: worktree path '/x/issue-7' already exists but is not a registered git worktree (stale directory?). Refusing to overwrite; resolve manually.\n")
		st, _ := tl.start("ws", nil)
		if st.Reason != "conflict" {
			t.Fatalf("status %s reason %s", st.Status, st.Reason)
		}
	})
	t.Run("other failure is a step error", func(t *testing.T) {
		tl := newTools(t)
		tl.write(tl.wt, "setup.stderr", "Error: base branch 'main' does not exist on remote 'origin'\n")
		st, _ := tl.start("ws", nil)
		if st.Status != runstate.StatusFailed || st.Reason != "step_error" {
			t.Fatalf("status %s reason %s", st.Status, st.Reason)
		}
	})
	t.Run("provided worktree of another repository", func(t *testing.T) {
		tl := newTools(t)
		provided := t.TempDir()
		tl.write(provided, ".fake-common", "/elsewhere/.git\n")
		st, _ := tl.start("ws", map[string]any{"provided": provided})
		if st.Reason != "conflict" || !strings.Contains(output(t, st, "acquire")["detail"].(string), "different repository") {
			t.Fatalf("status %s reason %s", st.Status, st.Reason)
		}
	})
	t.Run("provided directory that is not a worktree top", func(t *testing.T) {
		tl := newTools(t)
		provided := t.TempDir()
		tl.write(provided, ".fake-top", "/somewhere/else\n")
		st, _ := tl.start("ws", map[string]any{"provided": provided})
		if st.Reason != "conflict" {
			t.Fatalf("status %s reason %s", st.Status, st.Reason)
		}
	})
}

// worktree-setup.sh が conflict の判定に使う文言を今も出していることを、実物のスクリプトで確かめる
// （文言が変わると conflict が step_error に落ちる。fail-closed だが、利用者に見える失敗の理由が変わる）。
func TestWorktreeSetupStillPrintsTheConflictMarkers(t *testing.T) {
	needPluginScripts(t)
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "plugin", "scripts", "worktree-setup.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range worktreeConflictMarkers {
		if !strings.Contains(string(data), m) {
			t.Errorf("plugin/scripts/worktree-setup.sh no longer contains %q", m)
		}
	}
}

// --- pull-request -------------------------------------------------------------

var findings = []map[string]string{
	{"location": "a.go:10", "severity": "major", "claim": "nil map write | when empty", "reason": "below_fix_threshold"},
	{"location": "b.go:3", "severity": "minor", "claim": "naming\nspans two lines", "reason": "out of scope"},
	{"location": "c.go:99", "severity": "info", "claim": "third finding", "reason": "converged: true but left"},
}

func TestPullRequestOpensWithTheTranscribedSections(t *testing.T) {
	tl := newTools(t)
	st, e := tl.start("pr", map[string]any{"findings": findings, "unverified": []string{"E2E を実行できなかった（ブラウザが無い）"}, "quality": "skip"})
	if st.Status != runstate.StatusWaiting {
		t.Fatalf("status %s reason %s", st.Status, st.Reason)
	}
	out := output(t, st, "publish")
	if out["outcome"] != "opened" || out["pr_number"] != float64(7) || out["branch"] != "feature/issue-7-x" || out["head_sha"] != "0123abcd" {
		t.Fatalf("publish output = %v", out)
	}
	calls := tl.read(tl.git, "calls")
	if !strings.Contains(calls, "push\t-u\torigin\trefs/heads/feature/issue-7-x:refs/heads/feature/issue-7-x\n") {
		t.Errorf("git calls = %s", calls)
	}
	gh := tl.read(tl.gh, "calls")
	if !strings.Contains(gh, "pr\tcreate\t--base\tmain\t--head\tfeature/issue-7-x\t--title\tfeat: add the widget\t--body-file") {
		t.Errorf("gh calls = %s", gh)
	}
	body := tl.read(tl.gh, "body.1.md")
	for _, want := range []string{
		"Adds the widget.", "Closes #9",
		"skip（未検証あり）", "## 未検証", "E2E を実行できなかった（ブラウザが無い）",
		"## 残指摘（全 3 件）", "nil map write | when empty", "naming\n   spans two lines", "third finding", "below_fix_threshold", "`c.go:99`",
		"## クロスリポジトリ確証", "masanami/other#12: confirmed the API returns 404 (attested)",
		st.RunID,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("PR body lacks %q:\n%s", want, body)
		}
	}
	if st.Unit(MainUnit).Workspace.PRNumber != 7 {
		t.Errorf("workspace = %+v", st.Unit(MainUnit).Workspace)
	}
	// 観測（pr-state）: まだ open ならゲートに留まり、マージされたら先へ進む。人の申告は受け付けない。
	st = tl.resume(e)
	if st.Status != runstate.StatusWaiting {
		t.Fatalf("an open PR must keep the gate open: %s", st.Status)
	}
	tl.write(tl.gh, "pr-state", "MERGED")
	st = tl.resume(e)
	if st.Status != runstate.StatusSucceeded || st.Reason != "merged" {
		t.Fatalf("status %s reason %s", st.Status, st.Reason)
	}
	g := st.Unit(MainUnit).Gates
	if res := g[len(g)-1].Resolution; res == nil || res.Outcome != "merged" || !strings.Contains(string(res.Observed), `"MERGED"`) {
		t.Errorf("resolution = %+v", res)
	}
}

// 既存の PR があれば push だけで終わる（PR を作り直さない。W4）。
func TestPullRequestUpdatesAnExistingPR(t *testing.T) {
	tl := newTools(t)
	tl.write(tl.gh, "pr-list", `[{"number":31,"url":"https://github.com/o/r/pull/31","baseRefName":"main"}]`)
	st, _ := tl.start("pr", map[string]any{"findings": []any{}, "unverified": []any{}, "quality": "pass"})
	out := output(t, st, "publish")
	if out["outcome"] != "updated" || out["pr_number"] != float64(31) {
		t.Fatalf("publish output = %v (%s)", out, st.Status)
	}
	if strings.Contains(tl.read(tl.gh, "calls"), "pr\tcreate") {
		t.Errorf("created a PR although one was open:\n%s", tl.read(tl.gh, "calls"))
	}
	if !strings.Contains(tl.read(tl.git, "calls"), "push\t-u\torigin") {
		t.Errorf("did not push")
	}
}

// 同じ名前のブランチから出た fork の PR は自分の PR ではない（push だけで終わらず、自分の PR を作る）。
func TestPullRequestIgnoresForkPRs(t *testing.T) {
	tl := newTools(t)
	tl.write(tl.gh, "pr-list", `[{"number":99,"url":"https://github.com/o/r/pull/99","baseRefName":"main","isCrossRepository":true}]`)
	st, _ := tl.start("pr", map[string]any{"findings": []any{}, "unverified": []any{}, "quality": "pass"})
	if out := output(t, st, "publish"); out["outcome"] != "opened" || out["pr_number"] != float64(7) {
		t.Fatalf("publish output = %v", out)
	}
}

func TestPullRequestRefusals(t *testing.T) {
	t.Run("open PR to another base", func(t *testing.T) {
		tl := newTools(t)
		tl.write(tl.gh, "pr-list", `[{"number":31,"url":"u","baseRefName":"release"}]`)
		st, _ := tl.start("pr", map[string]any{"findings": []any{}, "unverified": []any{}, "quality": "pass"})
		if st.Status != runstate.StatusFailed || st.Reason != "step_error" {
			t.Fatalf("status %s reason %s", st.Status, st.Reason)
		}
	})
	t.Run("branch is the base", func(t *testing.T) {
		tl := newTools(t)
		tl.write(tl.cwd, ".fake-branch", "main\n")
		st, _ := tl.start("pr", map[string]any{"findings": []any{}, "unverified": []any{}, "quality": "pass"})
		if st.Status != runstate.StatusFailed || strings.Contains(tl.read(tl.git, "calls"), "push") {
			t.Fatalf("status %s; git calls:\n%s", st.Status, tl.read(tl.git, "calls"))
		}
	})
	t.Run("branch is the default branch", func(t *testing.T) {
		tl := newTools(t)
		tl.write(tl.gh, "default-branch", "feature/issue-7-x\n") // base（main）とは別の既定ブランチ
		st, _ := tl.start("pr", map[string]any{"findings": []any{}, "unverified": []any{}, "quality": "pass"})
		if st.Status != runstate.StatusFailed || strings.Contains(tl.read(tl.git, "calls"), "push") {
			t.Fatalf("status %s; git calls:\n%s", st.Status, tl.read(tl.git, "calls"))
		}
	})
	t.Run("push that does not reach origin once is retried", func(t *testing.T) {
		tl := newTools(t)
		tl.write(tl.git, "push.fail-once", "")
		tl.write(tl.gh, "pr-list", `[{"number":31,"url":"https://github.com/o/r/pull/31","baseRefName":"main"}]`)
		st, _ := tl.start("pr", map[string]any{"findings": []any{}, "unverified": []any{}, "quality": "pass"})
		if out := output(t, st, "publish"); out["outcome"] != "updated" {
			t.Fatalf("status %s, publish output = %v", st.Status, out)
		}
		if n := strings.Count(tl.read(tl.git, "calls"), "push\t-u\torigin"); n != 2 {
			t.Errorf("push was tried %d times, want 2", n)
		}
	})
	t.Run("push rejected", func(t *testing.T) {
		tl := newTools(t)
		tl.write(tl.git, "push.code", "1")
		st, _ := tl.start("pr", map[string]any{"findings": []any{}, "unverified": []any{}, "quality": "pass"})
		if st.Status != runstate.StatusFailed || strings.Contains(tl.read(tl.gh, "calls"), "pr\tcreate") {
			t.Fatalf("status %s", st.Status)
		}
	})
}

// with の closes は省略か 0 で「書かない」、refs は正の Issue 番号の配列だけを受ける（#305）。
func TestPRInputFromLinks(t *testing.T) {
	base := `"base":"main","title":"t","summary":"s"`
	for _, c := range []struct {
		with    string
		closes  int64
		refs    []int64
		wantErr string
	}{
		{with: `{` + base + `}`},
		{with: `{` + base + `,"closes":0,"refs":[]}`, refs: []int64{}},
		{with: `{` + base + `,"closes":9,"refs":[159,160]}`, closes: 9, refs: []int64{159, 160}},
		{with: `{` + base + `,"closes":-1}`, wantErr: "with.closes"},
		{with: `{` + base + `,"refs":[0]}`, wantErr: "with.refs"},
		{with: `{` + base + `,"refs":["#159"]}`, wantErr: "with.refs"},
	} {
		var with map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.with), &with); err != nil {
			t.Fatal(err)
		}
		in, err := prInputFrom(with)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: err = %v, want %q", c.with, err, c.wantErr)
			}
			continue
		}
		if err != nil || in.Closes != c.closes || fmt.Sprint(in.Refs) != fmt.Sprint(c.refs) {
			t.Errorf("%s: closes %d refs %v err %v", c.with, in.Closes, in.Refs, err)
		}
	}
}

func TestRenderPRBody(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	body := RenderPRBody(PRInput{RunID: "r1", Base: "main", Closes: 4, Title: "t", Summary: "s",
		Quality: "pass", QualityGiven: true, FindingsGiven: true, CrossRepoGiven: true})
	for _, want := range []string{"- 結果: pass", "## 残指摘（全 0 件）", "なし（0 件）", "なし（クロスリポジトリ依存なし）"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "## 未検証") || strings.Contains(body, "注意: 実装ステップは") {
		t.Errorf("a pass without unverified items must not have the unverified section or the caveat:\n%s", body)
	}
	// 実装ステップが逸脱で止まった後の経路では、0 件を「指摘なし」と読ませない。
	body = RenderPRBody(PRInput{RunID: "r1", Closes: 4, Quality: "deviation", QualityGiven: true, FindingsGiven: true})
	if !strings.Contains(body, "注意: 実装ステップは deviation で終わっている") {
		t.Errorf("a deviated implementation must carry the caveat:\n%s", body)
	}
	// Issue 参照（#305）: Refs は Closes の後に 1 行ずつ。closes が 0 なら closing キーワードを書かない。
	body = RenderPRBody(PRInput{RunID: "r1", Closes: 4, Refs: []int64{159, 160}, Summary: "s"})
	if !strings.Contains(body, "s\n\nCloses #4\nRefs #159\nRefs #160\n\n## 振る舞いの一覧") {
		t.Errorf("body lacks the Closes and Refs lines:\n%s", body)
	}
	body = RenderPRBody(PRInput{RunID: "r1", Refs: []int64{155}, Summary: "s"})
	if !strings.Contains(body, "s\n\nRefs #155\n\n## 振る舞いの一覧") || regexp.MustCompile(`(?i)\b(close[sd]?|fix(e[sd])?|resolve[sd]?) #`).MatchString(body) {
		t.Errorf("closes 0 must write Refs only, without a closing keyword:\n%s", body)
	}
	body = RenderPRBody(PRInput{RunID: "r1", Summary: "s"})
	if !strings.Contains(body, "s\n\n## 振る舞いの一覧") {
		t.Errorf("no closes and no refs must write no reference line:\n%s", body)
	}
	// 形の分からない要素も落とさない（JSON のまま載せる）。知っているフィールド以外も残す。
	body = RenderPRBody(PRInput{RunID: "r1", Closes: 4, Quality: "skip", QualityGiven: true, FindingsGiven: true,
		ResidualFindings: []json.RawMessage{raw(`{"file":"x.go","line":3,"claim":"c","extra":{"k":1}}`), raw(`"plain text finding"`), raw(`42`)}})
	for _, want := range []string{"## 残指摘（全 3 件）", "`x.go:3` c", "extra: `{\"k\":1}`", "2. plain text finding", "3. `42`",
		"## 未検証", "未検証の事項は列挙されていない", "（渡されていない）"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
}

// 振る舞いの一覧（#304）: 渡された全件を表で載せる。0 件は「なし」、渡されていなければその旨を書く（0 件と区別する）。
func TestRenderPRBodyBehaviors(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	body := RenderPRBody(PRInput{RunID: "r1", Summary: "s", BehaviorsGiven: true, Behaviors: []json.RawMessage{
		raw(`{"kind":"test","name":"TestWidgetRejectsEmpty","guarantees":"空の入力は 400 を返す"}`),
		raw(`{"kind":"e2e","name":"widget を作成して一覧に出る","guarantees":"作成後の一覧に\n新しい widget が | 付きで出る"}`),
		raw(`{"kind":"signature","name":"func NewWidget(name string) (*Widget, error)","guarantees":"name が空ならエラー","note":"extra"}`),
		raw(`"free text"`),
	}})
	for _, want := range []string{
		"## 振る舞いの一覧（全 4 件）\n\n| 種別 | テスト名・ケース名・シグネチャ | 保証すること |\n|---|---|---|\n",
		"| テスト | `TestWidgetRejectsEmpty` | 空の入力は 400 を返す |\n",
		"| E2E | `widget を作成して一覧に出る` | 作成後の一覧に 新しい widget が \\| 付きで出る |\n",
		"| シグネチャ | `func NewWidget(name string) (*Widget, error)` | name が空ならエラー `{\"note\":\"extra\"}` |\n",
		"| ? | `\"free text\"` | |\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if i, j := strings.Index(body, "## 振る舞いの一覧"), strings.Index(body, "## 品質ゲート"); i < 0 || j < i {
		t.Errorf("the behaviors section must come before the quality gate section:\n%s", body)
	}
	body = RenderPRBody(PRInput{RunID: "r1", Summary: "s", BehaviorsGiven: true})
	if !strings.Contains(body, "## 振る舞いの一覧（全 0 件）\n\nなし（変更した振る舞いは無い）\n") {
		t.Errorf("no behaviors must be written as なし:\n%s", body)
	}
	body = RenderPRBody(PRInput{RunID: "r1", Summary: "s"})
	if !strings.Contains(body, "## 振る舞いの一覧\n\n（振る舞いの一覧は渡されていない）") || strings.Contains(body, "全 0 件）\n\nなし") {
		t.Errorf("behaviors that were not passed must not read as なし:\n%s", body)
	}
	var with map[string]json.RawMessage
	_ = json.Unmarshal([]byte(`{"base":"main","title":"t","summary":"s","behaviors":"not an array"}`), &with)
	if _, err := prInputFrom(with); err == nil || !strings.Contains(err.Error(), "with.behaviors") {
		t.Errorf("a non-array behaviors must be rejected: %v", err)
	}
}

// 振る舞いの種別は implement-result.json の enum と表示名の表（behaviorKinds）で一致する（片方だけに足すと、生の値が PR 本文に出る）。
func TestBehaviorKindsMatchTheSchema(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(bundledWorkflowDir(t), "schemas", "implement-result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties struct {
			Behaviors struct {
				Items struct {
					Properties struct {
						Kind struct {
							Enum []string `json:"enum"`
						} `json:"kind"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"behaviors"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	enum := schema.Properties.Behaviors.Items.Properties.Kind.Enum
	if len(enum) == 0 || len(enum) != len(behaviorKinds) {
		t.Fatalf("schema enum %v and behaviorKinds %v differ in size", enum, behaviorKinds)
	}
	for _, k := range enum {
		if _, ok := behaviorKinds[k]; !ok {
			t.Errorf("schema kind %q has no label in behaviorKinds", k)
		}
	}
}

// acquire は、key があれば key を、無ければ issue（issue-<数字>）を worktree-setup の第 1 引数に渡す（#388 S3-1）。
func TestWorkspaceAcquirePassesTheKeyOrTheIssue(t *testing.T) {
	for _, c := range []struct {
		name   string
		inputs map[string]any
		want   string
	}{
		{"key", map[string]any{"key": "task-12"}, "task-12 feature/task-12-x main"},
		{"issue", map[string]any{"issue": 7}, "7 feature/task-12-x main"},
		{"key wins over issue", map[string]any{"key": "task-12", "issue": 7}, "task-12 feature/task-12-x main"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tl := newTools(t)
			st, _ := tl.start("ws-key", c.inputs)
			if st.Status != runstate.StatusSucceeded || st.Reason != "released" {
				t.Fatalf("status %s reason %s: %s", st.Status, st.Reason, steps(st))
			}
			if got := strings.TrimSpace(tl.read(tl.wt, "setup.calls")); got != c.want {
				t.Errorf("worktree-setup args = %q, want %q", got, c.want)
			}
		})
	}
}

// key も issue も無ければ、worktree-setup を呼ばずに step_error。
func TestWorkspaceAcquireNeedsAKeyOrAnIssue(t *testing.T) {
	tl := newTools(t)
	st, _ := tl.start("ws-key", nil)
	if st.Status != runstate.StatusFailed || st.Reason != "step_error" {
		t.Fatalf("status %s reason %s: %s", st.Status, st.Reason, steps(st))
	}
	if got := tl.read(tl.wt, "setup.calls"); got != "" {
		t.Errorf("worktree-setup was called: %q", got)
	}
}

// 本文の末尾の注記は、節ごとの出どころ（定義の with が指すステップ）を書く。残指摘をレビューのステップから渡す定義で、
// 「実装ステップの出力から作った」と書かない。
func TestRenderPRBodyProvenance(t *testing.T) {
	ref := func(s string) workflow.Value {
		r, err := workflow.ParseRef(s)
		if err != nil {
			t.Fatal(err)
		}
		return workflow.Value{Ref: r}
	}
	// システムの ticket・ticket-light の publish と同じ with の参照。
	reviewed := &workflow.Step{ID: "publish", With: []*workflow.Binding{
		{Name: "base", Value: ref("$inputs.base")},
		{Name: "title", Value: workflow.Value{Literal: "t"}},
		{Name: "behaviors", Value: ref("$steps.implement.behaviors")},
		{Name: "quality", Value: ref("$steps.implement.outcome")},
		{Name: "residual_findings", Value: ref("$steps.self-review.residual_findings")},
		{Name: "unverified", Value: ref("$steps.implement.unverified")},
		{Name: "review_unverified", Value: ref("$steps.self-review.unverified")},
		{Name: "cross_repo", Value: ref("$steps.implement.cross_repo_attestation")},
	}}
	src := prSources(reviewed)
	if src["residual_findings"] != "self-review" || src["behaviors"] != "implement" || src["base"] != "" || src["title"] != "" {
		t.Fatalf("prSources = %v", src)
	}
	body := RenderPRBody(PRInput{RunID: "r1", Summary: "s", Sources: src})
	want := "振る舞いの一覧・品質ゲート・未検証・クロスリポジトリ確証の節は実装ステップ（implement）の出力、" +
		"未検証・残指摘の節はレビューのステップ（self-review）の出力から作っている。"
	if !strings.Contains(body, want) {
		t.Errorf("body lacks %q:\n%s", want, body)
	}
	for _, bad := range []string{"残指摘・未検証・品質ゲートの節は実装ステップ", "差し戻しの修正（fix）の後の変化は反映されない", "実装ステップの型付きの出力から"} {
		if strings.Contains(body, bad) {
			t.Errorf("body still has the stale note %q:\n%s", bad, body)
		}
	}
	if !strings.Contains(body, "run `r1`") {
		t.Errorf("body lacks the run id:\n%s", body)
	}

	// レビューのステップを持たない定義（全部を実装ステップから渡す）では、全部を実装ステップの出どころとして書く。
	body = RenderPRBody(PRInput{RunID: "r1", Summary: "s", Sources: map[string]string{
		"behaviors": "implement", "quality": "implement", "unverified": "implement", "residual_findings": "implement", "cross_repo": "implement",
	}})
	if want := "振る舞いの一覧・品質ゲート・未検証・残指摘・クロスリポジトリ確証の節は実装ステップ（implement）の出力から作っている。"; !strings.Contains(body, want) {
		t.Errorf("body lacks %q:\n%s", want, body)
	}
	if strings.Contains(body, "self-review") {
		t.Errorf("a definition without a review step must not mention it:\n%s", body)
	}

	// 定義が独自の名前のステップを指せば、その名前で書く。ステップの出力でない値だけなら、出どころのステップを書かない。
	body = RenderPRBody(PRInput{RunID: "r1", Summary: "s", Sources: map[string]string{"residual_findings": "audit"}})
	if !strings.Contains(body, "残指摘の節はステップ（audit）の出力から作っている。") {
		t.Errorf("body lacks the custom step:\n%s", body)
	}
	body = RenderPRBody(PRInput{RunID: "r1", Summary: "s"})
	if !strings.Contains(body, "定義の with に渡された型付きの値から作っている。") || strings.Contains(body, "implement") {
		t.Errorf("without step references the note must not name a step:\n%s", body)
	}
}

// システムの impl・impl-heavy（flywheel#1867 の前は ticket-light-v2・ticket-v2）の publish は、残指摘とレビューの未検証を
// レビューのステップから渡している（本文の末尾の注記がその出どころを書く）。
func TestBuiltinPublishSources(t *testing.T) {
	for _, name := range []string{"impl", "impl-heavy"} {
		path := filepath.Join("..", "assets", "files", "workflows", name+".yaml")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		wf, err := workflow.Parse(path, data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var publish *workflow.Step
		for _, s := range wf.Steps {
			if s.Kind == "pull-request" && workflow.PRAction(s) == workflow.PRActionPublish {
				publish = s
			}
		}
		if publish == nil {
			t.Fatalf("%s: no publish step", name)
		}
		src := prSources(publish)
		if src["residual_findings"] != "self-review" || src["review_unverified"] != "self-review" || src["behaviors"] != "implement" {
			t.Errorf("%s: sources = %v", name, src)
		}
		body := RenderPRBody(PRInput{RunID: "r1", Summary: "s", Sources: src})
		if !strings.Contains(body, "残指摘の節はレビューのステップ（self-review）の出力から作っている。") {
			t.Errorf("%s: body lacks the review provenance:\n%s", name, body)
		}
	}
}

func criteriaWith(t *testing.T, criteria string) map[string]json.RawMessage {
	t.Helper()
	var with map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{"base":"main","title":"t","summary":"s","criteria_tests":`+criteria+`}`), &with); err != nil {
		t.Fatal(err)
	}
	return with
}

// criteria_tests を渡すと、受入基準と試験の対応の節が「振る舞いの一覧」の前にできる。1 基準 1 行で、受入基準・確かめ方・試験の名前が載る。
func TestRenderPRBodyCriteriaTests(t *testing.T) {
	in, err := prInputFrom(criteriaWith(t, `[
		{"criterion":"A が出る","method":"test","tests":["a_test.go:TestA","b_test.go:TestB"],"reason":""},
		{"criterion":"E2E で確かめる","method":"e2e","tests":[],"reason":""},
		{"criterion":"見た目 | 色\nが良い","method":"manual","tests":[],"reason":"画面の印象は人が見る\n必要がある | です"}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	in.RunID, in.BehaviorsGiven = "r1", true
	body := RenderPRBody(in)
	section := strings.Index(body, "## 受入基準と試験の対応（全 3 件）\n\n")
	behaviors := strings.Index(body, "## 振る舞いの一覧")
	if section < 0 || behaviors < 0 || section > behaviors {
		t.Fatalf("the section must come before 振る舞いの一覧 (section %d, behaviors %d):\n%s", section, behaviors, body)
	}
	for _, want := range []string{
		"| 受入基準 | 確かめ方 | 試験の名前・人が確かめる理由 |\n|---|---|---|\n",
		"| A が出る | 試験 | `a_test.go:TestA`<br>`b_test.go:TestB` |\n",
		"| E2E で確かめる | E2E |  |\n",
		"| 見た目 \\| 色 が良い | 人が確かめる | 画面の印象は人が見る 必要がある \\| です |\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	rows := 0
	for _, line := range strings.Split(body[section:behaviors], "\n") {
		if strings.HasPrefix(line, "| ") {
			rows++
		}
	}
	if rows != 1+3 { // 見出しの行 + 1 基準 1 行
		t.Errorf("want a header row and 3 rows, got %d:\n%s", rows, body[section:behaviors])
	}
}

// criteria_tests を渡さない定義（いまの ticket の publish と同じ with と出どころ）の本文は、この変更の前の出力と 1 文字も変わらない。
// 鍵が無いとき・[] のとき・null のときを、prInputFrom から描いた本文の全体で、変更の前（002dd86b）の出力を固定した期待値と比べる。
func TestRenderPRBodyWithoutCriteriaTestsIsUnchanged(t *testing.T) {
	const withTmpl = `{"base":"main","closes":4,"refs":[7],"title":"t","summary":"要約です",` +
		`"behaviors":[{"kind":"test","name":"TestA","guarantees":"A を保証する"}],"quality":"pass","residual_findings":[],` +
		`"unverified":["未検証 1"],"review_unverified":[],"cross_repo":""%s}`
	// 変更の前（002dd86b）の RenderPRBody の出力。
	want := "## 概要\n\n要約です\n\nCloses #4\nRefs #7\n\n" +
		"## 振る舞いの一覧（全 1 件）\n\n| 種別 | テスト名・ケース名・シグネチャ | 保証すること |\n|---|---|---|\n| テスト | `TestA` | A を保証する |\n\n" +
		"## 品質ゲート\n\n- 結果: pass\n\n" +
		"## 未検証\n\n- 未検証 1\n\n" +
		"## 残指摘（全 0 件）\n\nなし（0 件）\n\n" +
		"## クロスリポジトリ確証\n\nなし（クロスリポジトリ依存なし）\n\n" +
		"---\n\n" +
		"振る舞いの一覧・品質ゲート・未検証・クロスリポジトリ確証の節は実装ステップ（implement）の出力、未検証・残指摘の節はレビューのステップ（self-review）の出力から作っている。" +
		"各節はそのステップの最後の出力から作っており、そのステップより後の修正での変化は反映されない。\n\n" +
		"この PR は harness runtime（run `r1`）が作成した。これらの節は、各ステップの型付きの出力から runtime が転記した（LLM による要約・件数への丸めを経ていない）。\n"
	// 組み込みの ticket の publish と同じ出どころ。publish が criteria_tests の参照を持つ定義では、空の配列でも節も注記も作らない。
	sources := map[string]string{"behaviors": "implement", "quality": "implement", "residual_findings": "self-review",
		"unverified": "implement", "review_unverified": "self-review", "cross_repo": "implement"}
	for _, c := range []struct{ name, extra string }{
		{"key absent", ""},
		{"empty array", `,"criteria_tests":[]`},
		{"null", `,"criteria_tests":null`},
	} {
		t.Run(c.name, func(t *testing.T) {
			var with map[string]json.RawMessage
			if err := json.Unmarshal([]byte(fmt.Sprintf(withTmpl, c.extra)), &with); err != nil {
				t.Fatal(err)
			}
			in, err := prInputFrom(with)
			if err != nil {
				t.Fatal(err)
			}
			in.RunID, in.Sources = "r1", sources
			if c.extra != "" {
				in.Sources = map[string]string{}
				for k, v := range sources {
					in.Sources[k] = v
				}
				in.Sources["criteria_tests"] = "implement"
			}
			if got := RenderPRBody(in); got != want {
				t.Errorf("the body changed:\n%s\n--- want ---\n%s", got, want)
			}
		})
	}

	// 出どころの無い注記の固定の文言も変えない（Sources を渡さない呼び出し）。
	if got := RenderPRBody(PRInput{RunID: "r1", Summary: "s"}); !strings.Contains(got,
		"転記節（振る舞いの一覧・品質ゲート・未検証・残指摘・クロスリポジトリ確証）は、定義の with に渡された型付きの値から作っている。") {
		t.Errorf("the fixed provenance note changed:\n%s", got)
	}
	// 配列でない値は誤り。
	var with map[string]json.RawMessage
	_ = json.Unmarshal([]byte(`{"base":"main","title":"t","summary":"s","criteria_tests":"x"}`), &with)
	if _, err := prInputFrom(with); err == nil || !strings.Contains(err.Error(), "with.criteria_tests") {
		t.Errorf("a non-array criteria_tests must be rejected: %v", err)
	}
}

// 出どころの注記に、受入基準と試験の対応の節の出どころのステップが入る。
func TestRenderPRBodyProvenanceIncludesCriteriaTests(t *testing.T) {
	r, err := workflow.ParseRef("$steps.implement.criteria_tests")
	if err != nil {
		t.Fatal(err)
	}
	step := &workflow.Step{ID: "publish", With: []*workflow.Binding{
		{Name: "criteria_tests", Value: workflow.Value{Ref: r}},
		{Name: "behaviors", Value: workflow.Value{Ref: r}},
	}}
	src := prSources(step)
	body := RenderPRBody(PRInput{RunID: "r1", Summary: "s", Sources: src,
		CriteriaTests: []json.RawMessage{json.RawMessage(`{"criterion":"c","method":"manual","tests":[],"reason":"r"}`)}})
	if want := "受入基準と試験の対応・振る舞いの一覧の節は実装ステップ（implement）の出力から作っている。"; !strings.Contains(body, want) {
		t.Errorf("body lacks %q:\n%s", want, body)
	}
}
