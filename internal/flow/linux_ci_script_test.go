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

// scripts/linux-ci.sh を、実際の git（bare の origin と作業ツリー）と偽の gh で直接動かす試験（#1536）。本物の GitHub は呼ばない。

const linuxCIWorkflow = "name: CI\non:\n  push:\n    branches: [main]\n  workflow_dispatch:\n"

func linuxCIWorkflowNamed(name string) string {
	return "name: " + name + "\non:\n  workflow_dispatch:\n"
}

type linuxCIRepo struct {
	t            *testing.T
	root, origin string
	wt           string
	ghDir        string
	branch       string
	head         string
}

// newLinuxCIRepo は、宛先 main（.github/workflows/ci.yml を持つ）と、そこから分かれた作業ブランチ feat（変更は change が作る）を用意する。
func newLinuxCIRepo(t *testing.T, mainFiles map[string]string, change map[string]string) *linuxCIRepo {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &linuxCIRepo{t: t, root: root, branch: "feat", ghDir: filepath.Join(root, "fgh")}
	r.origin, r.wt = filepath.Join(root, "origin.git"), filepath.Join(root, "wt")
	git(t, root, "init", "-q", "--bare", "-b", "main", r.origin)
	git(t, root, "clone", "-q", r.origin, r.wt)
	writeFile(t, filepath.Join(r.wt, "README.txt"), "a\n", 0o644)
	for p, c := range mainFiles {
		writeFile(t, filepath.Join(r.wt, p), c, 0o644)
	}
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "init")
	git(t, r.wt, "push", "-q", "origin", "HEAD:main")
	git(t, r.wt, "checkout", "-q", "-b", r.branch)
	for p, c := range change {
		writeFile(t, filepath.Join(r.wt, p), c, 0o644)
	}
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "change")
	git(t, r.wt, "push", "-q", "origin", r.branch)
	r.head = git(t, r.wt, "rev-parse", "HEAD")
	if err := os.MkdirAll(r.ghDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *linuxCIRepo) gh(name, content string) {
	r.t.Helper()
	writeFile(r.t, filepath.Join(r.ghDir, name), content, 0o644)
}

func (r *linuxCIRepo) runList(sha string, id int, status, conclusion string) string {
	return fmt.Sprintf(`[{"databaseId":%d,"headSha":%q,"status":%q,"conclusion":%q,"url":"https://github.com/o/r/actions/runs/%d"}]`, id, sha, status, conclusion, id)
}

func (r *linuxCIRepo) runView(sha string, id int, status, conclusion string) string {
	return fmt.Sprintf(`{"status":%q,"conclusion":%q,"url":"https://github.com/o/r/actions/runs/%d","headSha":%q}`, status, conclusion, id, sha)
}

func (r *linuxCIRepo) calls() string {
	b, _ := os.ReadFile(filepath.Join(r.ghDir, "calls"))
	return string(b)
}

type linuxCIResult struct {
	out, errOut string
	code        int
	doc         struct {
		Outcome    string   `json:"outcome"`
		Needed     bool     `json:"needed"`
		WFChanged  bool     `json:"workflow_changed"`
		DeclChange bool     `json:"declaration_changed"`
		CommitSHA  string   `json:"commit_sha"`
		RunID      string   `json:"run_id"`
		RunURL     string   `json:"run_url"`
		Conclusion string   `json:"conclusion"`
		Workflow   string   `json:"workflow"`
		Reasons    []string `json:"reasons"`
		Detail     string   `json:"detail"`
		Excerpt    string   `json:"failure_log_excerpt"`
	}
}

func (r *linuxCIRepo) run(extraEnv []string, args ...string) linuxCIResult {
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
	cmd := exec.Command("bash", append([]string{abs(r.t, "assets/files/workflows/scripts/linux-ci.sh")}, args...)...)
	cmd.Dir = r.wt
	env := append(append(os.Environ(), gitIdentity...),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "FAKE_GH_DIR="+r.ghDir,
		"LINUX_CI_POLL_SLEEP=0.05", "LINUX_CI_DISCOVER_TIMEOUT=1", "HOME="+r.root,
		// 利用者の git の設定に左右されない。試験が使う設定は、HOME の .gitconfig だけ（GIT_CONFIG_GLOBAL でここを指す。無ければ設定なし）。
		"GIT_CONFIG_GLOBAL="+filepath.Join(r.root, ".gitconfig"), "GIT_CONFIG_NOSYSTEM=1")
	cmd.Env = append(env, extraEnv...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	res := linuxCIResult{}
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			r.t.Fatal(err)
		}
		res.code = ee.ExitCode()
	}
	res.out, res.errOut = out.String(), errb.String()
	if strings.TrimSpace(res.out) != "" {
		if err := json.Unmarshal([]byte(res.out), &res.doc); err != nil {
			r.t.Fatalf("stdout is not JSON: %v\n%s", err, res.out)
		}
	}
	return res
}

func (r *linuxCIRepo) std(extraEnv ...string) linuxCIResult {
	// 時間切れを試す試験は --timeout を自分で渡す。ここの上限は、負荷（-race・並列）で判定や起動に数秒かかっても
	// 終わる run を取りこぼさない長さにする（run が終われば待ちはすぐ返る）。
	return r.run(extraEnv, "--pr", "7", "--base", "main", "--head", r.head, "--timeout", "60")
}

var ciMain = map[string]string{".github/workflows/ci.yml": linuxCIWorkflow}

// 当たらない変更（ドキュメントだけ。Markdown の中の語にも当たらない）では、CI を起動しない。
func TestLinuxCIScriptDoesNotRunForAChangeThatCannotBreakOnlyOnLinux(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"docs/a.md": "exec.Command and syscall.Kill in prose\n", "internal/x/x.go": "package x\n\nfunc F() int { return 1 }\n"})
	res := r.std()
	if res.code != 0 || res.doc.Outcome != "not_needed" || res.doc.Needed || res.doc.CommitSHA != r.head {
		t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
	}
	if strings.Contains(r.calls(), "workflow") {
		t.Errorf("gh was called for a change that does not need Linux CI:\n%s", r.calls())
	}
}

// パスの規則に当たる変更（web/ の見た目）は、PR の先頭の ref で CI を起動し、成功すれば passed と run の URL・結論・コミットを返す。
func TestLinuxCIScriptDispatchesAndRecordsASuccessfulRun(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"web/src/a.css": "a{}\n"})
	r.gh("run-list.before", `[]`)
	r.gh("run-list.after", r.runList(r.head, 4242, "queued", ""))
	r.gh("run-view.1", r.runView(r.head, 4242, "in_progress", ""))
	r.gh("run-view.json", r.runView(r.head, 4242, "completed", "success"))
	res := r.std()
	d := res.doc
	if res.code != 0 || d.Outcome != "passed" || !d.Needed || d.Conclusion != "success" || d.CommitSHA != r.head ||
		d.RunID != "4242" || d.RunURL != "https://github.com/o/r/actions/runs/4242" || d.Workflow != "CI" {
		t.Fatalf("code %d doc %+v stderr %s", res.code, d, res.errOut)
	}
	if len(d.Reasons) != 1 || !strings.Contains(d.Reasons[0], "web/src/a.css") {
		t.Errorf("reasons = %v", d.Reasons)
	}
	if !strings.Contains(r.calls(), "workflow\trun\tCI\t--ref\tfeat\n") {
		t.Errorf("CI was not dispatched at the branch:\n%s", r.calls())
	}
}

// 追加した行の語（exec.Command など）にも当たる。Markdown は見ない。
func TestLinuxCIScriptMatchesAddedWordsOutsideMarkdown(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, file, body string
		want             bool
	}{
		{"exec in go", "internal/x/x.go", "package x\n\nimport \"os/exec\"\n\nvar _ = exec.Command\n", true},
		{"signal", "internal/x/y.go", "package x\n\nvar _ = \"os/signal\"\n", true},
		{"sleep", "internal/x/z.go", "package x\n\nfunc f() { time.Sleep(1) }\n", true},
		{"plain time", "internal/x/w.go", "package x\n\nfunc f() { _ = time.Now() }\n", false},
		{"empty is not pty", "internal/x/v.go", "package x\n\nvar empty = 1\n", false},
		{"shell script by name", "tools/run.sh", "echo hi\n", true},
		{"markdown only", "docs/x.md", "exec.Command\n", false},
		{"exec in a test file is not enough", "internal/x/x_test.go", "package x\n\nvar _ = exec.Command\n", false},
		{"t.Parallel alone is not enough", "internal/x/p_test.go", "package x\n\nfunc TestP(t *testing.T) { t.Parallel() }\n", false},
		{"pty in a test file", "internal/x/pty_test.go", "package x\n\nvar _ = \"openpty\"\n", true},
		{"a file name with spaces", "internal/x/a b.go", "package x\n\nvar _ = syscall.Kill\n", true},
		{"a test file name with spaces is still a test file", "internal/x/a b_test.go", "package x\n\nvar _ = exec.Command\n", false},
		{"an added line that starts with plus signs", "internal/x/plus.go", "package x\n\n++ exec.Command\n", true},
		{"plain css", "web/src/a.css", "a{}\n", true},
		{"plain tsx is not enough", "web/src/a.tsx", "export const a = 1;\n", false},
		{"e2e spec", "web/e2e/a.spec.ts", "test();\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newLinuxCIRepo(t, ciMain, map[string]string{tc.file: tc.body})
			r.gh("run-list.after", r.runList(r.head, 9, "completed", "success"))
			r.gh("run-view.json", r.runView(r.head, 9, "completed", "success"))
			res := r.std()
			if res.code != 0 || res.doc.Needed != tc.want {
				t.Fatalf("needed = %v want %v: %+v stderr %s", res.doc.Needed, tc.want, res.doc, res.errOut)
			}
		})
	}
}

// 失敗した run は failed と失敗ログの末尾を返す（fix へ渡す）。失敗ログが空なら failed_no_log。
func TestLinuxCIScriptReportsAFailedRunWithItsLog(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"scripts/x.go": "package x\n"})
	r.gh("run-list.after", r.runList(r.head, 5, "completed", "failure"))
	r.gh("run-view.json", r.runView(r.head, 5, "completed", "failure"))
	r.gh("run-log", "--- FAIL: TestPty\nwidth 80 != 79\n")
	res := r.std()
	if res.code != 0 || res.doc.Outcome != "failed" || res.doc.Conclusion != "failure" || !strings.Contains(res.doc.Excerpt, "width 80 != 79") || !strings.Contains(res.doc.Excerpt, "actions/runs/5") {
		t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
	}
	for _, n := range []string{"run-log", "dispatched", "run-list.count", "run-view.count"} {
		if err := os.Remove(filepath.Join(r.ghDir, n)); err != nil {
			t.Fatal(err)
		}
	}
	res = r.std()
	if res.doc.Outcome != "failed_no_log" || res.doc.Excerpt != "" {
		t.Fatalf("doc %+v", res.doc)
	}
}

// 同じ先頭の run が既にあれば、起動し直さずそれを待つ。
func TestLinuxCIScriptReusesARunOfTheSameHead(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"scripts/x.go": "package x\n"})
	r.gh("run-list.before", r.runList(r.head, 77, "in_progress", ""))
	r.gh("run-view.json", r.runView(r.head, 77, "completed", "success"))
	res := r.std()
	if res.code != 0 || res.doc.Outcome != "passed" || res.doc.RunID != "77" {
		t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
	}
	if strings.Contains(r.calls(), "workflow\trun") {
		t.Errorf("a new run was dispatched although one exists for the head:\n%s", r.calls())
	}
	// 取り消された run は使わず、起動し直す。
	r2 := newLinuxCIRepo(t, ciMain, map[string]string{"scripts/x.go": "package x\n"})
	r2.gh("run-list.before", r2.runList(r2.head, 77, "completed", "cancelled"))
	r2.gh("run-list.after", `[{"databaseId":78,"headSha":"`+r2.head+`","status":"queued","conclusion":"","url":"https://github.com/o/r/actions/runs/78"},{"databaseId":77,"headSha":"`+r2.head+`","status":"completed","conclusion":"cancelled","url":"u"}]`)
	r2.gh("run-view.json", r2.runView(r2.head, 78, "completed", "success"))
	res = r2.std()
	if res.doc.Outcome != "passed" || res.doc.RunID != "78" || !strings.Contains(r2.calls(), "workflow\trun") {
		t.Fatalf("doc %+v calls\n%s", res.doc, r2.calls())
	}
}

// 起動できない・結果が取れない・待ちきれない・別のコミットの run は、実行を失敗にせず、Linux 未確認として返す（exit 0）。
func TestLinuxCIScriptRecordsLinuxUnverifiedWithoutFailingTheStep(t *testing.T) {
	t.Parallel()
	changed := map[string]string{"scripts/x.go": "package x\n"}
	t.Run("dispatch fails", func(t *testing.T) {
		r := newLinuxCIRepo(t, ciMain, changed)
		r.gh("workflow-run.code", "1")
		r.gh("workflow-run.err", "HTTP 403: Resource not accessible by integration")
		res := r.std()
		if res.code != 0 || res.doc.Outcome != "unverified" || !res.doc.Needed || !strings.Contains(res.doc.Detail, "Linux 未確認") || !strings.Contains(res.doc.Detail, "403") {
			t.Fatalf("code %d doc %+v", res.code, res.doc)
		}
	})
	t.Run("run list unreadable", func(t *testing.T) {
		r := newLinuxCIRepo(t, ciMain, changed)
		r.gh("run-list.code", "1")
		res := r.std()
		if res.code != 0 || res.doc.Outcome != "unverified" {
			t.Fatalf("code %d doc %+v", res.code, res.doc)
		}
	})
	t.Run("the started run never shows up", func(t *testing.T) {
		r := newLinuxCIRepo(t, ciMain, changed)
		res := r.std()
		if res.code != 0 || res.doc.Outcome != "unverified" || !strings.Contains(res.doc.Detail, "見つからなかった") {
			t.Fatalf("code %d doc %+v", res.code, res.doc)
		}
	})
	t.Run("the run does not finish in time", func(t *testing.T) {
		r := newLinuxCIRepo(t, ciMain, changed)
		r.gh("run-list.after", r.runList(r.head, 5, "queued", ""))
		r.gh("run-view.json", r.runView(r.head, 5, "in_progress", ""))
		res := r.run(nil, "--pr", "7", "--base", "main", "--head", r.head, "--timeout", "1")
		if res.code != 0 || res.doc.Outcome != "unverified" || res.doc.RunURL == "" || !strings.Contains(res.doc.Detail, "終わらなかった") {
			t.Fatalf("code %d doc %+v", res.code, res.doc)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		r := newLinuxCIRepo(t, ciMain, changed)
		r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
		r.gh("run-view.json", r.runView(r.head, 5, "completed", "cancelled"))
		res := r.std()
		if res.code != 0 || res.doc.Outcome != "unverified" || res.doc.Conclusion != "cancelled" {
			t.Fatalf("code %d doc %+v", res.code, res.doc)
		}
	})
	t.Run("the started run is for another commit", func(t *testing.T) {
		r := newLinuxCIRepo(t, ciMain, changed)
		r.gh("run-list.after", r.runList("0123456789abcdef0123456789abcdef01234567", 5, "completed", "success"))
		res := r.std()
		if res.code != 0 || res.doc.Outcome != "unverified" || res.doc.Conclusion != "" || !strings.Contains(res.doc.Detail, "先頭が PR の先頭") {
			t.Fatalf("code %d doc %+v", res.code, res.doc)
		}
	})
}

// 宛先の宣言で規則を上書きできる。
func TestLinuxCIScriptReadsTheDeclarationFromTheBase(t *testing.T) {
	t.Parallel()
	run := func(decl string, change map[string]string) linuxCIResult {
		mainFiles := map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": decl}
		r := newLinuxCIRepo(t, mainFiles, change)
		r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
		r.gh("run-view.json", r.runView(r.head, 5, "completed", "success"))
		return r.std()
	}
	// paths を置き換える: web/ は外れ、internal/pty/ が当たる。
	if res := run(`{"paths":["internal/pty/"],"diff_patterns":[]}`, map[string]string{"web/a.css": "a\n"}); res.doc.Needed || res.doc.Outcome != "not_needed" {
		t.Errorf("web/ should be dropped by the declaration: %+v", res.doc)
	}
	if res := run(`{"paths":["internal/pty/"],"diff_patterns":[]}`, map[string]string{"internal/pty/a.go": "package pty\n"}); !res.doc.Needed || res.doc.Outcome != "passed" {
		t.Errorf("declared path should match: %+v stderr %s", res.doc, res.errOut)
	}
	// 語の規則だけを外す。
	if res := run(`{"diff_patterns":[],"diff_patterns_non_test":[]}`, map[string]string{"internal/x.go": "var _ = exec.Command\n"}); res.doc.Needed {
		t.Errorf("diff_patterns: [] and diff_patterns_non_test: [] should drop the word rules: %+v", res.doc)
	}
	// enabled: false は起動しない。当たったときは needed のまま disabled（当たらないとは言わない）、当たらなければ not_needed。
	if res := run(`{"enabled":false}`, map[string]string{"web/a.css": "a\n"}); res.doc.Outcome != "disabled" || !res.doc.Needed || !strings.Contains(res.doc.Detail, "enabled: false") {
		t.Errorf("enabled false: %+v", res.doc)
	}
	if res := run(`{"enabled":false}`, map[string]string{"docs/a.md": "a\n"}); res.doc.Outcome != "not_needed" || res.doc.Needed {
		t.Errorf("enabled false, not matching: %+v", res.doc)
	}
	// 壊れた宣言は、既定の規則で続け、理由を書く。
	if res := run(`{"paths": "web/"}`, map[string]string{"web/a.css": "a\n"}); !res.doc.Needed || !strings.Contains(res.doc.Detail, "宣言の形になっていない") {
		t.Errorf("malformed declaration: %+v", res.doc)
	}
	// 宣言の workflow を使う。
	for name, wf := range map[string]map[string]string{
		"by its name":      {".github/workflows/lc.yml": linuxCIWorkflowNamed(`"Linux Check"`)},
		"by its file name": {".github/workflows/Linux Check": linuxCIWorkflowNamed("Other")},
	} {
		mainFiles := map[string]string{".claude-harness/linux-ci.json": `{"workflow":"Linux Check"}`}
		for k, v := range wf {
			mainFiles[k] = v
		}
		r := newLinuxCIRepo(t, mainFiles, map[string]string{"web/a.css": "a\n"})
		r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
		r.gh("run-view.json", r.runView(r.head, 5, "completed", "success"))
		if res := r.std(); res.doc.Workflow != "Linux Check" || res.doc.Outcome != "passed" || !strings.Contains(r.calls(), "workflow\trun\tLinux Check\t") {
			t.Errorf("workflow %s: %+v\n%s", name, res.doc, r.calls())
		}
	}
}

// 宣言ファイル自身の変更は、宣言の paths に関わらず当たる。宣言を変える PR の判定は、宛先の版の宣言で行う（PR の中の宣言は効かない）。
func TestLinuxCIScriptAlwaysRunsForAChangeOfTheDeclarationItself(t *testing.T) {
	t.Parallel()
	mainFiles := map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": `{"paths":["internal/pty/"],"diff_patterns":[],"diff_patterns_non_test":[]}`}
	r := newLinuxCIRepo(t, mainFiles, map[string]string{".claude-harness/linux-ci.json": `{"enabled":false}`})
	r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
	r.gh("run-view.json", r.runView(r.head, 5, "completed", "success"))
	res := r.std()
	if res.doc.Outcome != "passed" || !res.doc.Needed || len(res.doc.Reasons) != 1 || !strings.Contains(res.doc.Reasons[0], ".claude-harness/linux-ci.json") {
		t.Fatalf("doc %+v", res.doc)
	}
	// 宣言を変えていることを、印と detail に残す（成功しても、人が確かめる）。変えていなければ立てない。
	if !res.doc.DeclChange || !strings.Contains(res.doc.Detail, "宣言 .claude-harness/linux-ci.json を変えている") {
		t.Errorf("declaration_changed is not recorded: %+v", res.doc)
	}
	r2 := newLinuxCIRepo(t, mainFiles, map[string]string{"web/e2e/a.spec.ts": "test();\n"})
	r2.gh("run-list.after", r2.runList(r2.head, 5, "completed", "success"))
	r2.gh("run-view.json", r2.runView(r2.head, 5, "completed", "success"))
	if res := r2.std(); res.doc.DeclChange || strings.Contains(res.doc.Detail, "宣言") {
		t.Errorf("declaration_changed is set without a change of the declaration: %+v", res.doc)
	}
}

// 宛先の宣言が enabled: false のとき、宣言を変える PR は disabled になる（起動しない）。宣言を変えている印は立つ。
func TestLinuxCIScriptDeclarationChangeOnADisabledBaseIsDisabledButMarked(t *testing.T) {
	t.Parallel()
	mainFiles := map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": `{"enabled":false}`}
	r := newLinuxCIRepo(t, mainFiles, map[string]string{".claude-harness/linux-ci.json": `{"enabled":true}`})
	res := r.std()
	if res.code != 0 || res.doc.Outcome != "disabled" || !res.doc.Needed || !res.doc.DeclChange || strings.Contains(r.calls(), "workflow\trun") {
		t.Fatalf("code %d doc %+v calls %s", res.code, res.doc, r.calls())
	}
	if !strings.Contains(res.doc.Detail, "宣言 .claude-harness/linux-ci.json を変えている") {
		t.Errorf("detail lacks the declaration change: %s", res.doc.Detail)
	}
}

// 宣言ファイルの名前の変更は、変更前の名前の削除として見える（名前の変更の検出で、宣言ファイルの変更を見落とさない）。
func TestLinuxCIScriptSeesARenameOfTheDeclaration(t *testing.T) {
	t.Parallel()
	mainFiles := map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": `{"enabled":true}`}
	r := newLinuxCIRepo(t, mainFiles, map[string]string{"notes.txt": "n\n"})
	git(t, r.wt, "mv", ".claude-harness/linux-ci.json", ".claude-harness/moved.json")
	git(t, r.wt, "commit", "-q", "-m", "rename the declaration")
	git(t, r.wt, "push", "-q", "origin", r.branch)
	r.head = git(t, r.wt, "rev-parse", "HEAD")
	r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
	r.gh("run-view.json", r.runView(r.head, 5, "completed", "success"))
	res := r.std()
	if res.doc.Outcome != "passed" || !res.doc.Needed || !res.doc.DeclChange || len(res.doc.Reasons) == 0 || !strings.Contains(res.doc.Reasons[0], ".claude-harness/linux-ci.json") {
		t.Fatalf("doc %+v stderr %s", res.doc, res.errOut)
	}
}

// PR が .github/workflows/ を変えているときは、成功しても、PR が変えた定義で走ったことを記録に残す。
func TestLinuxCIScriptRecordsThatThePRChangedTheWorkflow(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{".github/workflows/ci.yml": linuxCIWorkflow + "# changed\n"})
	r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
	r.gh("run-view.json", r.runView(r.head, 5, "completed", "success"))
	res := r.std()
	if res.doc.Outcome != "passed" || !res.doc.WFChanged || !strings.Contains(res.doc.Detail, "PR が変えたワークフローの定義で走る") {
		t.Fatalf("doc %+v", res.doc)
	}
	// 変えていなければ立てない。
	r2 := newLinuxCIRepo(t, ciMain, map[string]string{"web/a.css": "a\n"})
	r2.gh("run-list.after", r2.runList(r2.head, 5, "completed", "success"))
	r2.gh("run-view.json", r2.runView(r2.head, 5, "completed", "success"))
	if res := r2.std(); res.doc.WFChanged {
		t.Errorf("workflow_changed is set without a change of the workflows: %+v", res.doc)
	}
}

// 当たったのに、宛先に起動できる CI が無いときは、当たらないとは言わず、needed のまま skipped_no_ci を返す（起動しない）。
// 起動できるかは、起動対象のワークフローの workflow_dispatch だけで見る（別のワークフローの workflow_dispatch は数えない）。
func TestLinuxCIScriptReportsSkippedNoCIWhenAMatchingChangeHasNothingToRun(t *testing.T) {
	t.Parallel()
	for name, wf := range map[string]string{
		"push only":                     "name: CI\non: [push]\n",
		"another workflow dispatchable": "name: Release\non:\n  workflow_dispatch:\n",
		"dispatch only in a comment":    "name: CI\non: [push]\n# workflow_dispatch:\n  # workflow_dispatch: later\n",
	} {
		r := newLinuxCIRepo(t, map[string]string{".github/workflows/ci.yml": wf}, map[string]string{"web/a.css": "a\n"})
		res := r.std() // another workflow dispatchable: ci.yml の名前は Release なので、CI という名前のワークフローは無い
		if res.code != 0 || res.doc.Outcome != "skipped_no_ci" || !res.doc.Needed || strings.Contains(r.calls(), "workflow\trun") || len(res.doc.Reasons) == 0 {
			t.Fatalf("%s: code %d doc %+v calls %s", name, res.code, res.doc, r.calls())
		}
	}
	// 当たらない変更は、CI が無くても not_needed（当たるかの見分けが先）。
	r := newLinuxCIRepo(t, map[string]string{}, map[string]string{"docs/a.md": "a\n"})
	if res := r.std(); res.doc.Outcome != "not_needed" || res.doc.Needed {
		t.Fatalf("doc %+v", res.doc)
	}
}

// 宣言の timeout_minutes から待ちの上限を導く。小数は切り捨て（jq 1.7 で 1.0 と出ても壊れない）、60 を超えれば 60 にする。
// LINUX_CI_MINUTE_SECS は 1 分を何秒として数えるか（試験用。既定 60）。
func TestLinuxCIScriptDerivesTheWaitFromTheDeclaredTimeout(t *testing.T) {
	t.Parallel()
	waitFor := func(decl string) linuxCIResult {
		mainFiles := map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": decl}
		r := newLinuxCIRepo(t, mainFiles, map[string]string{"web/a.css": "a\n"})
		r.gh("run-list.after", r.runList(r.head, 5, "queued", ""))
		r.gh("run-view.json", r.runView(r.head, 5, "in_progress", ""))
		return r.run([]string{"LINUX_CI_MINUTE_SECS=1"}, "--pr", "7", "--base", "main", "--head", r.head)
	}
	for decl, want := range map[string]string{
		`{"timeout_minutes":1}`:   "1 秒たっても終わらなかった",
		`{"timeout_minutes":1.0}`: "1 秒たっても終わらなかった",
		`{"timeout_minutes":2.9}`: "2 秒たっても終わらなかった",
	} {
		res := waitFor(decl)
		if res.code != 0 || res.doc.Outcome != "unverified" || !strings.Contains(res.doc.Detail, want) {
			t.Errorf("%s: code %d doc %+v stderr %s", decl, res.code, res.doc, res.errOut)
		}
	}
	// 60 を超える値は 60 にする（ステップの時間切れ 75 分に収める。待ちきれない run ではなく、すぐ終わる run で、切り詰めた旨の注記を確かめる）。
	for _, decl := range []string{`{"timeout_minutes":500}`, `{"timeout_minutes":61}`, `{"timeout_minutes":70}`} {
		mainFiles := map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": decl}
		r := newLinuxCIRepo(t, mainFiles, map[string]string{"web/a.css": "a\n"})
		r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
		r.gh("run-view.json", r.runView(r.head, 5, "completed", "success"))
		if res := r.std(); res.doc.Outcome != "passed" || !strings.Contains(res.doc.Detail, "60 にした") {
			t.Errorf("clamp %s: %+v", decl, res.doc)
		}
	}
	// 上限ちょうど（60）と、それより短い値は、注記を付けない。
	for _, decl := range []string{`{"timeout_minutes":60}`, `{"timeout_minutes":10}`} {
		mainFiles := map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": decl}
		r := newLinuxCIRepo(t, mainFiles, map[string]string{"web/a.css": "a\n"})
		r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
		r.gh("run-view.json", r.runView(r.head, 5, "completed", "success"))
		if res := r.std(); res.doc.Outcome != "passed" || strings.Contains(res.doc.Detail, "にした") {
			t.Errorf("no clamp %s: %+v", decl, res.doc)
		}
	}
	// 1 未満・数でない値は、宣言の形になっていない（既定で続ける）。
	for _, decl := range []string{`{"timeout_minutes":0}`, `{"timeout_minutes":"60"}`} {
		mainFiles := map[string]string{".github/workflows/ci.yml": linuxCIWorkflow, ".claude-harness/linux-ci.json": decl}
		r := newLinuxCIRepo(t, mainFiles, map[string]string{"web/a.css": "a\n"})
		r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
		r.gh("run-view.json", r.runView(r.head, 5, "completed", "success"))
		if res := r.std(); !strings.Contains(res.doc.Detail, "宣言の形になっていない") {
			t.Errorf("%s: %+v", decl, res.doc)
		}
	}
}

// 利用者の git の設定（color.ui=always・diff.noprefix・mnemonicPrefix）に左右されず、追加した行の語の規則が当たる。
func TestLinuxCIScriptIsNotAffectedByTheUsersGitDiffConfig(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"internal/x/x.go": "package x\n\nvar _ = exec.Command\n"})
	writeFile(t, filepath.Join(r.root, ".gitconfig"), "[color]\n\tui = always\n[diff]\n\tnoprefix = true\n\tmnemonicPrefix = true\n", 0o644)
	r.gh("run-list.after", r.runList(r.head, 5, "completed", "success"))
	r.gh("run-view.json", r.runView(r.head, 5, "completed", "success"))
	res := r.std()
	if res.doc.Outcome != "passed" || len(res.doc.Reasons) != 1 || !strings.Contains(res.doc.Reasons[0], "追加した行: internal/x/x.go") {
		t.Fatalf("doc %+v stderr %s", res.doc, res.errOut)
	}
}

// 失敗した run は、同じ先頭でも使い回さず、起動し直す（不安定な失敗や直しの無い再実行で、同じ失敗を拾い続けない）。
func TestLinuxCIScriptDoesNotReuseAFailedRun(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"scripts/x.go": "package x\n"})
	r.gh("run-list.before", r.runList(r.head, 77, "completed", "failure"))
	r.gh("run-list.after", `[{"databaseId":78,"headSha":"`+r.head+`","status":"queued","conclusion":"","url":"https://github.com/o/r/actions/runs/78"},{"databaseId":77,"headSha":"`+r.head+`","status":"completed","conclusion":"failure","url":"u"}]`)
	r.gh("run-view.json", r.runView(r.head, 78, "completed", "success"))
	res := r.std()
	if res.doc.Outcome != "passed" || res.doc.RunID != "78" || !strings.Contains(r.calls(), "workflow\trun") {
		t.Fatalf("doc %+v calls\n%s", res.doc, r.calls())
	}
	// 同じ先頭で先に落ちた run があったことを、passed の detail に残す。
	if !strings.Contains(res.doc.Detail, "先に失敗した run があった") || !strings.Contains(res.doc.Detail, "failure") {
		t.Errorf("detail does not mention the earlier failed run: %s", res.doc.Detail)
	}
}

// 同じ先頭でいちばん新しい run が落ちているときは、古い成功の run があっても使い回さず、起動し直す。
func TestLinuxCIScriptPrefersTheNewestRunOfTheSameHead(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"scripts/x.go": "package x\n"})
	r.gh("run-list.before", `[{"databaseId":70,"headSha":"`+r.head+`","status":"completed","conclusion":"success","url":"https://github.com/o/r/actions/runs/70"},`+
		`{"databaseId":77,"headSha":"`+r.head+`","status":"completed","conclusion":"failure","url":"https://github.com/o/r/actions/runs/77"}]`)
	r.gh("run-list.after", `[{"databaseId":78,"headSha":"`+r.head+`","status":"queued","conclusion":"","url":"https://github.com/o/r/actions/runs/78"},`+
		`{"databaseId":77,"headSha":"`+r.head+`","status":"completed","conclusion":"failure","url":"https://github.com/o/r/actions/runs/77"}]`)
	r.gh("run-view.json", r.runView(r.head, 78, "completed", "success"))
	res := r.std()
	if res.doc.Outcome != "passed" || res.doc.RunID != "78" || !strings.Contains(r.calls(), "workflow\trun") {
		t.Fatalf("an older success was reused although the newest run of the head failed: %+v calls\n%s", res.doc, r.calls())
	}
	// 進行中のいちばん新しい run は、古い失敗があっても使う。
	r2 := newLinuxCIRepo(t, ciMain, map[string]string{"scripts/x.go": "package x\n"})
	r2.gh("run-list.before", `[{"databaseId":80,"headSha":"`+r2.head+`","status":"in_progress","conclusion":"","url":"https://github.com/o/r/actions/runs/80"},`+
		`{"databaseId":77,"headSha":"`+r2.head+`","status":"completed","conclusion":"failure","url":"u"}]`)
	r2.gh("run-view.json", r2.runView(r2.head, 80, "completed", "success"))
	res = r2.std()
	if res.doc.Outcome != "passed" || res.doc.RunID != "80" || strings.Contains(r2.calls(), "workflow\trun") {
		t.Fatalf("doc %+v calls\n%s", res.doc, r2.calls())
	}
}

// run の待ちは、スクリプトの開始からの経過で打ち切る（判定・起動・run の探索で使った時間も、待ちの上限に数える）。
// 探索に上限の秒数以上かかったあとは、run の状態を 1 回読んで時間切れにする（待ちの開始から数え直さない）。
func TestLinuxCIScriptCountsTheWaitFromTheStartOfTheStep(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"scripts/x.go": "package x\n"})
	// 起動した run が現れるまでに、約 1.5 秒（30 回 × 0.05 秒）かかる。
	for i := 1; i <= 30; i++ {
		r.gh(fmt.Sprintf("run-list.after.%d", i), "[]")
	}
	r.gh("run-list.after", r.runList(r.head, 5, "queued", ""))
	r.gh("run-view.json", r.runView(r.head, 5, "in_progress", ""))
	res := r.run([]string{"LINUX_CI_DISCOVER_TIMEOUT=30"}, "--pr", "7", "--base", "main", "--head", r.head, "--timeout", "1")
	if res.code != 0 || res.doc.Outcome != "unverified" || !strings.Contains(res.doc.Detail, "1 秒たっても終わらなかった") {
		t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
	}
	if views := strings.Count(r.calls(), "run\tview"); views > 3 {
		t.Errorf("the wait was counted from its own start: %d run view calls\n%s", views, r.calls())
	}
}

// 起動した run の先頭が PR の先頭と同じなら、終わり方が startup_failure でも、先頭が動いたとは言わず、その結論を理由にする。
func TestLinuxCIScriptReportsTheConclusionOfAStartedRunForTheSameHead(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"scripts/x.go": "package x\n"})
	r.gh("run-list.after", r.runList(r.head, 5, "completed", "startup_failure"))
	r.gh("run-view.json", r.runView(r.head, 5, "completed", "startup_failure"))
	res := r.std()
	if res.doc.Outcome != "unverified" || res.doc.Conclusion != "startup_failure" || !strings.Contains(res.doc.Detail, "startup_failure") || strings.Contains(res.doc.Detail, "先頭が動いた") {
		t.Fatalf("doc %+v", res.doc)
	}
}

// gh run list は、一時的な失敗に備えて 1 回だけ読み直す。
func TestLinuxCIScriptRereadsTheRunListOnce(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"scripts/x.go": "package x\n"})
	r.gh("run-list.fail-first", "1")
	r.gh("run-list.before", r.runList(r.head, 77, "in_progress", ""))
	r.gh("run-view.json", r.runView(r.head, 77, "completed", "success"))
	if res := r.std(); res.doc.Outcome != "passed" || res.doc.RunID != "77" {
		t.Fatalf("doc %+v calls\n%s", res.doc, r.calls())
	}
}

// PR の先頭のコミットが手元に無いとき（取れなかったとき）は、判定できないので、止めずに Linux 未確認として返す。
func TestLinuxCIScriptIsUnverifiedWhenThePRHeadCannotBeRead(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"web/a.css": "a\n"})
	res := r.run(nil, "--pr", "7", "--base", "main", "--head", "0123456789abcdef0123456789abcdef01234567")
	if res.code != 0 || res.doc.Outcome != "unverified" || !res.doc.Needed || !strings.Contains(res.doc.Detail, "手元に無く") || strings.Contains(r.calls(), "workflow") {
		t.Fatalf("code %d doc %+v", res.code, res.doc)
	}
}

func TestLinuxCIScriptRejectsBadArguments(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"web/a.css": "a\n"})
	for _, args := range [][]string{
		{"--base", "main", "--head", r.head},
		{"--pr", "7", "--head", r.head},
		{"--pr", "7", "--base", "main"},
		{"--pr", "7", "--base", "-x", "--head", r.head},
		{"--pr", "7", "--base", "main", "--head", "zz"},
		{"--pr", "7", "--base", "main", "--head", r.head, "--timeout", "0"},
		{"--pr", "7", "--base", "main", "--head", r.head, "--what"},
		{"--pr", "7", "--base", "main", "--head", r.head, "--branch"},
		{"--pr", "7", "--base", "main", "--head", r.head, "--branch", "-x"},
		{"--pr", "7", "--base", "main", "--head", r.head, "--branch", "a b"},
	} {
		if res := r.run(nil, args...); res.code != 2 {
			t.Errorf("args %v: exit %d, want 2 (%s)", args, res.code, res.errOut)
		}
	}
}

// --branch を渡すと、作業ツリーが detached（ブランチの上に無い）でも、渡したブランチで CI を起動して run を探す。
// 渡さない呼び出しは、detached のとき従来どおり unverified（起動する先を決められない）。
func TestLinuxCIScriptBranchFlagDispatchesFromADetachedWorktree(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"web/src/a.css": "a{}\n"})
	git(t, r.wt, "checkout", "-q", "--detach", r.head)
	r.gh("run-list.before", `[]`)
	r.gh("run-list.after", r.runList(r.head, 4242, "queued", ""))
	r.gh("run-view.json", r.runView(r.head, 4242, "completed", "success"))

	// 渡さない: 従来の結果（unverified。CI は起動しない）。
	res := r.std()
	if res.code != 0 || res.doc.Outcome != "unverified" || strings.Contains(r.calls(), "workflow\trun") {
		t.Fatalf("without --branch: code %d doc %+v calls %s", res.code, res.doc, r.calls())
	}

	// 渡す: 渡したブランチを --ref にして起動し、同じ先頭の run の結果を返す。
	res = r.run(nil, "--pr", "7", "--base", "main", "--head", r.head, "--timeout", "60", "--branch", r.branch)
	d := res.doc
	if res.code != 0 || d.Outcome != "passed" || d.CommitSHA != r.head || d.RunID != "4242" {
		t.Fatalf("with --branch: code %d doc %+v stderr %s", res.code, d, res.errOut)
	}
	if !strings.Contains(r.calls(), "workflow\trun\tCI\t--ref\tfeat\n") {
		t.Errorf("CI was not dispatched at the given branch:\n%s", r.calls())
	}
	if !strings.Contains(res.out, `"branch": "feat"`) && !strings.Contains(res.out, `"branch":"feat"`) {
		t.Errorf("the record does not name the branch:\n%s", res.out)
	}
}

// --branch を渡さない呼び出しの結果は、ブランチの上の作業ツリーでは変わらない（今のブランチを使う）。
func TestLinuxCIScriptWithoutBranchFlagUsesTheCurrentBranch(t *testing.T) {
	t.Parallel()
	r := newLinuxCIRepo(t, ciMain, map[string]string{"web/src/a.css": "a{}\n"})
	r.gh("run-list.before", `[]`)
	r.gh("run-list.after", r.runList(r.head, 4242, "queued", ""))
	r.gh("run-view.json", r.runView(r.head, 4242, "completed", "success"))
	res := r.std()
	if res.code != 0 || res.doc.Outcome != "passed" || !strings.Contains(r.calls(), "workflow\trun\tCI\t--ref\tfeat\n") {
		t.Fatalf("code %d doc %+v calls %s", res.code, res.doc, r.calls())
	}
}
