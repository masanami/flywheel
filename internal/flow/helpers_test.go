package flow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// 切り離した runner は flywheel 自身の実行ファイルを `flow __run-detached --workspace <ws> <id>` で起動し直す。
// 試験では実行ファイルがテストのバイナリなので、その形の起動をここで受けて RunDetached へ渡す。
func TestMain(m *testing.M) {
	useRetiredFixture() // 試験の題材の引退したフロー（retired_fixture_test.go）。切り離した runner も同じ資材で動く
	if len(os.Args) == 6 && os.Args[1] == "flow" && os.Args[2] == DetachedRunnerCmd && os.Args[3] == "--workspace" {
		ws, id := os.Args[4], os.Args[5]
		env := loadToolEnv(ws)
		marker := env["FLYWHEEL_TEST_RUNNER_MARKER"]
		if marker != "" {
			writeRunnerMarker(marker+".pid", fmt.Sprint(os.Getpid()))
			go watchSaveRunnerStop(marker)
		}
		code := RunDetached(Env{Workspace: ws, Stdout: os.Stdout, Stderr: os.Stderr}, id)
		if marker != "" {
			writeRunnerMarker(marker+".done", id)
			if env["FLYWHEEL_TEST_HOLD_RUNNER"] == "1" {
				select {} // 回帰試験では停止要求まで終了を保留する。
			}
		}
		os.Exit(code)
	}
	// 全試験で同じ値の環境変数（試験ごとに違う値は fixture の包みスクリプトと Env.Getenv で子のプロセスへ渡す）。
	for _, kv := range append([]string{"POLL_SLEEP_CMD=true", "LINUX_CI_POLL_SLEEP=0.05", "LINUX_CI_DISCOVER_TIMEOUT=1"}, gitIdentity...) {
		k, v, _ := strings.Cut(kv, "=")
		_ = os.Setenv(k, v)
	}
	os.Exit(m.Run())
}

// loadToolEnv は、切り離した runner（このバイナリの子のプロセス）の環境へ、その試験の fixture が置いた値（tool-env.json。ワークスペースの隣）を足す。
// 試験のプロセスの環境は変えないので、並べた試験が互いの値を見ない。runner の子（品質ゲートのスクリプト・gh・git など）はこの環境を引き継ぐ。
func loadToolEnv(workspace string) map[string]string {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(workspace), "tool-env.json"))
	if err != nil {
		return nil
	}
	var kv map[string]string
	if json.Unmarshal(b, &kv) != nil {
		return nil
	}
	for k, v := range kv {
		_ = os.Setenv(k, v)
	}
	return kv
}

var gitIdentity = []string{
	"GIT_AUTHOR_NAME=flow-test", "GIT_AUTHOR_EMAIL=flow-test@example.invalid",
	"GIT_COMMITTER_NAME=flow-test", "GIT_COMMITTER_EMAIL=flow-test@example.invalid",
	"GIT_CONFIG_NOSYSTEM=1",
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), gitIdentity...), "HOME="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func abs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// fixture は ticket フローを、偽の claude・gh・プラグインと、一時リポジトリ（bare の origin つき）で通す準備。
// 試験ごとの環境は t.Setenv（プロセス全体）に書かず、子のプロセスにだけ届ける。試験は t.Parallel() で並べられる。
//   - Env.Getenv の上書き（f.envOver。flow が直接読む値と、切り離した runner へ渡す runnerPass の値）
//   - runner の環境（ワークスペースの隣の tool-env.json を、runner として起動し直したこのバイナリの TestMain が読む。loadToolEnv）。
//     runner の子（品質ゲートのスクリプト・偽の claude・gh・git・codex）が引き継ぐ
//   - bin の下の包みスクリプト（偽の claude・gh・git・codex）。tool-env.sh の export を読み込んでから偽の実物を exec する
//
// 全試験で同じ値の環境変数（GIT_*・LINUX_CI_*・POLL_SLEEP_CMD）は TestMain がプロセスの環境に置く。
// このプロセス自身の環境（os.Environ()）を読む製品のコードの試験は、t.Setenv で渡し、t.Parallel() を付けずに理由を書く。
type fixture struct {
	t                  *testing.T
	root, repo, origin string
	ws                 string // ワークスペース（.flywheel を持つ）
	plugin             string // 偽のプラグインのルート
	bin                string // PATH の先頭に置く偽の実行ファイル（claude-harness-run・gh）
	fdir, ghDir        string // 偽の claude・gh の作業場所
	branch             string
	envOver            map[string]string // Env.Getenv の上書き
	toolEnv            map[string]string // 包みスクリプトが export する値（FAKE_* など）。runner の環境にも入る
	runnerEnv          map[string]string // runner の環境にだけ入る値（包みスクリプトの子には入れない）
}

// setEnv は Env.Getenv の上書き（flow が直接読む値と、runner へ渡す runnerPass）と、runner の環境の両方へ値を足す（t.Setenv の代わり）。
func (f *fixture) setEnv(k, v string) {
	f.t.Helper()
	f.envOver[k] = v
	f.setRunnerEnv(k, v)
}

// setRunnerEnv は runner の環境にだけ値を足す（t.Setenv の代わり。runner の子が引き継ぐが、偽の claude・gh・git・codex の包みスクリプトは足さない）。
func (f *fixture) setRunnerEnv(k, v string) {
	f.t.Helper()
	f.runnerEnv[k] = v
	f.writeRunnerEnv()
}

func (f *fixture) writeRunnerEnv() {
	f.t.Helper()
	all := map[string]string{}
	for k, v := range f.toolEnv {
		all[k] = v
	}
	for k, v := range f.runnerEnv {
		all[k] = v
	}
	j, err := json.Marshal(all)
	if err != nil {
		f.t.Fatal(err)
	}
	writeFile(f.t, filepath.Join(f.root, "tool-env.json"), string(j), 0o644)
}

// setToolEnv は runner の環境（その子の品質ゲートのスクリプト・偽の claude・gh・git・codex を含む）と、包みスクリプトが export する値を足す（t.Setenv の代わり）。
func (f *fixture) setToolEnv(k, v string) {
	f.t.Helper()
	f.toolEnv[k] = v
	var b strings.Builder
	keys := make([]string, 0, len(f.toolEnv))
	for k := range f.toolEnv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "export %s=%q\n", k, f.toolEnv[k])
	}
	writeFile(f.t, filepath.Join(f.root, "tool-env.sh"), b.String(), 0o644)
	f.writeRunnerEnv()
}

// installCodex は偽の codex（script）を bin に置き、FLYWHEEL_CODEX_BIN をそれへ向ける（包みスクリプトが f.toolEnv を export する）。
func (f *fixture) installCodex(body string) {
	f.t.Helper()
	script := filepath.Join(f.root, "codex-real")
	writeFile(f.t, script, body, 0o755)
	f.setEnv("FLYWHEEL_CODEX_BIN", f.wrapTool("codex", script))
}

// wrapTool は bin の下に name の包みスクリプトを置く: tool-env.sh を読み込んでから target を exec する。
func (f *fixture) wrapTool(name, target string) string {
	p := filepath.Join(f.bin, name)
	writeFile(f.t, p, fmt.Sprintf("#!/bin/sh\n. %q\nexec %q \"$@\"\n", filepath.Join(f.root, "tool-env.sh"), target), 0o755)
	return p
}

const issueJSON = `{"number":42,"title":"Add the widget","body":"## 背景\nwidget が要る\n","state":"OPEN"}`

func claudeStructured(v any, cost float64) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"session_id":"@SID@","total_cost_usd":%v,"structured_output":%s}`, cost, b)
}

func (f *fixture) respond(n int, stdout string) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.fdir, "responses", fmt.Sprint(n)), fmt.Sprintf("0\n%s\n", stdout), 0o644)
}

func (f *fixture) ghFile(name, content string) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.ghDir, name), content, 0o644)
}

// newFixture はプラグインの版を pluginVersion にした偽のプラグインを PATH の claude-harness-run に結ぶ。
func newFixture(t *testing.T, pluginVersion string) *fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: root, branch: "feature/issue-42-add-widget"}
	f.origin, f.repo = filepath.Join(root, "origin.git"), filepath.Join(root, "repo")
	git(t, root, "init", "-q", "--bare", "-b", "main", f.origin)
	git(t, root, "init", "-q", "-b", "main", f.repo)
	writeFile(t, filepath.Join(f.repo, "README.md"), "widget\n", 0o644)
	writeFile(t, filepath.Join(f.repo, ".claude-harness", "quality-gate.json"), `{"test": "true"}`+"\n", 0o644)
	git(t, f.repo, "add", ".")
	git(t, f.repo, "commit", "-q", "-m", "init")
	git(t, f.repo, "remote", "add", "origin", f.origin)
	git(t, f.repo, "push", "-q", "-u", "origin", "main")

	f.ws = filepath.Join(root, "ws")
	writeFile(t, filepath.Join(f.ws, ".flywheel", "keep"), "", 0o644)

	// 偽のプラグイン: 版・scripts（品質ゲートの runner と CI の観測）・agents（実在の検査だけに使う）。
	f.plugin = filepath.Join(root, "plugin")
	writeFile(t, filepath.Join(f.plugin, ".claude-plugin", "plugin.json"), fmt.Sprintf(`{"name":"claude-harness","version":%q}`, pluginVersion), 0o644)
	writeFile(t, filepath.Join(f.plugin, "scripts", "quality-check-runner.sh"),
		"#!/bin/bash\nprintf '%s' \"${HARNESS_PLUGIN_VERSION:-unset}\" > \""+filepath.Join(root, "fgh")+"/plugin-version\"\nprintf '%s' \"${FLYWHEEL_DELEGATED_RUN-UNSET}\" > \""+filepath.Join(root, "fgh")+"/script-marker\"\nprintf '%s\\n' '{\"result\":\"pass\",\"auto_fix\":{},\"gates\":{\"test\":{\"status\":\"pass\"}}}'\n", 0o755)
	writeFile(t, filepath.Join(f.plugin, "scripts", "ci-wait.sh"),
		"#!/bin/bash\nprintf '%s\\n' '{\"ci\":\"green\",\"failed_checks\":[],\"failure_log_excerpt\":\"\",\"pr_url\":\"https://github.com/o/r/pull/7\",\"pr_number\":7,\"pr_exists\":true}'\n", 0o755)
	// 作業ツリーの払い出しと片付け（実物のプラグインのスクリプトと同じ引数・出力の形。git の作業ツリーを作る）。
	writeFile(t, filepath.Join(f.plugin, "scripts", "worktree-setup.sh"), `#!/bin/bash
set -eu
detached=false
if [ "$1" = --detach ]; then detached=true; shift; fi
case "$1" in *[!0-9]*) issue=null; key="$1" ;; *) issue="$1"; key="issue-$1" ;; esac
top=$(git rev-parse --show-toplevel)
wt="$(dirname "$top")/$(basename "$top")-worktrees/$key"
git fetch -q origin "$3"
if $detached; then
  git fetch -q origin "$2"
  git worktree add -q --detach "$wt" "origin/$2"
else
  git worktree add -q -b "$2" "$wt" "origin/$3"
fi
wt=$(cd "$wt" && pwd -P)
printf '{"issue":%s,"key":"%s","branch":"%s","base":"%s","worktree_path":"%s","created":true,"reused":false,"branch_existed":false}\n' "$issue" "$key" "$2" "$3" "$wt"
`, 0o755)
	writeFile(t, filepath.Join(f.plugin, "scripts", "worktree-cleanup.sh"), `#!/bin/bash
set -u
git worktree remove --force "$1" >/dev/null 2>&1
printf '{"worktree_path":"%s","removed":true,"skipped":false,"dirty":false,"reason":null}\n' "$1"
`, 0o755)
	writeFile(t, filepath.Join(f.plugin, "agents", "feature-implementer.md"), "---\nname: feature-implementer\ndescription: test double\n---\n", 0o644)

	f.bin = filepath.Join(root, "bin")
	writeFile(t, filepath.Join(f.bin, LauncherName), fmt.Sprintf("#!/bin/sh\n[ \"$1\" = --plugin-root ] && echo %q\n", f.plugin), 0o755)
	f.fdir, f.ghDir = filepath.Join(root, "fclaude"), filepath.Join(root, "fgh")
	f.envOver, f.toolEnv, f.runnerEnv = map[string]string{}, map[string]string{}, map[string]string{}
	f.setToolEnv("FAKE_CLAUDE_DIR", f.fdir)
	f.setToolEnv("FAKE_GH_DIR", f.ghDir)
	f.wrapTool("gh", abs(t, "testdata/scripts/fake-gh.sh"))
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	f.wrapTool("git", realGit) // GIT_CEILING_DIRECTORIES など、試験ごとの git の環境を子へ届ける口
	writeFile(t, filepath.Join(f.fdir, "responses", ".keep"), "", 0o644)
	f.ghFile("issue.json", issueJSON)

	f.setEnv("PATH", f.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	f.setEnv("HOME", root)
	f.setEnv("HARNESS_CLAUDE_BIN", f.wrapTool("fake-claude", abs(t, "testdata/scripts/fake-claude.sh")))
	f.setEnv("HARNESS_GH_BIN", filepath.Join(f.bin, "gh"))
	f.setEnv("HARNESS_GIT_BIN", filepath.Join(f.bin, "git"))

	// analyze → implement → self-review（直すべき指摘なし）→ commit。CI は偽のプラグインの ci-wait.sh が green を返す。
	// レビューのステップの費用は 0 にして、累計の額を前と同じにする。
	f.respond(1, claudeStructured(map[string]any{"outcome": "ok", "e2e_target": "no", "e2e_reason": "internal only", "branch": f.branch, "critical_design": ""}, 0.3))
	f.respond(2, claudeStructured(implementPass, 4.0))
	f.respond(3, claudeStructured(reviewResult("clean"), 0))
	f.respond(4, claudeStructured(map[string]any{"outcome": "committed", "commit_sha": "abc", "summary": "committed"}, 4.5))
	return f
}

// implementPass は実装のステップの pass の出力。
var implementPass = map[string]any{"outcome": "pass", "pr_title": "feat: add the widget", "summary": "Adds the widget.",
	"behaviors": []map[string]string{}, "unverified": []string{}, "cross_repo_attestation": "", "deviation_report": ""}

// reviewResult はレビューのステップの出力（outcome は findings・clean・incomplete）。findings のときは直すべき指摘を 1 件持つ。
func reviewResult(outcome string) map[string]any {
	sr := "complete"
	if outcome == "incomplete" {
		sr = "incomplete"
	}
	findings := []map[string]any{}
	residual := []map[string]any{}
	if outcome == "findings" {
		findings = append(findings, map[string]any{"file": "README.md", "line": 1, "severity": "medium", "claim": "typo", "evidence": "widget", "source": "claude-harness:code-reviewer"})
		residual = append(residual, map[string]any{"location": "README.md:1", "severity": "medium", "claim": "typo", "reason": "直すべき指摘（未修正）"})
	}
	return map[string]any{"outcome": outcome, "self_review": sr, "codex_review": "off", "summary": "reviewed",
		"findings": findings, "residual_findings": residual, "unverified": []string{}}
}

// env は cwd をリポジトリにした Env と、標準出力・標準エラーの取り込み先を返す。
func (f *fixture) env() (Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	getenv := func(k string) string {
		if v, ok := f.envOver[k]; ok {
			return v
		}
		return os.Getenv(k)
	}
	return Env{Workspace: f.ws, Stdout: &out, Stderr: &errb, Getenv: getenv, Getwd: func() (string, error) { return f.repo, nil }, Version: "test-version"}, &out, &errb
}

func (f *fixture) start(extra ...string) (contractDoc, string, int) {
	f.t.Helper()
	return f.startWith(StartOptions{PermissionMode: "auto", DelegatedRun: "R-start"}, extra...)
}

// startWith は o（Name・Inputs は足す）で ticket を始める。
func (f *fixture) startWith(o StartOptions, extra ...string) (contractDoc, string, int) {
	f.t.Helper()
	env, out, errb := f.env()
	o.Name, o.Inputs = "ticket", append([]string{"issue=42"}, extra...)
	code := Start(env, o)
	return decodeDoc(f.t, out.String()), errb.String(), code
}

func decodeDoc(t *testing.T, out string) contractDoc {
	t.Helper()
	var d contractDoc
	if strings.TrimSpace(out) == "" {
		return d // 標準出力が空（始める前の確かめに通らなかった start）
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("stdout is not a contract JSON: %v\n%s", err, out)
	}
	return d
}

func (f *fixture) status(id string) contractDoc {
	f.t.Helper()
	env, out, _ := f.env()
	if code := Status(env, id); code != ExitOK {
		f.t.Fatalf("status exit %d", code)
	}
	return decodeDoc(f.t, out.String())
}

// waitState は status の state が want になるまで待つ。
func (f *fixture) waitState(id, want string) contractDoc {
	f.t.Helper()
	// 上限は時計で順番を判定するものではなく、止まった試験を終わらせるための天井（並べて負荷が高い機械では、状態の変化まで 1 分を超えることがあった）。
	deadline := time.Now().Add(5 * time.Minute)
	for {
		d := f.status(id)
		if d.State == want {
			return d
		}
		if d.State == "failed" || d.State == "succeeded" || d.State == "cancelled" {
			f.dumpRun(id)
			f.t.Fatalf("run %s ended as %s (%s), want %s", id, d.State, d.Summary, want)
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("run %s is %s (%s), want %s", id, d.State, d.Summary, want)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (f *fixture) load(id string) *runstate.State {
	f.t.Helper()
	run, err := runstate.Open(runsDir(f.ws), id)
	if err != nil {
		f.t.Fatal(err)
	}
	st, _, err := run.Load()
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

// waitRunnerExit は、待ちか終端に達した run の runner が終わるまで待つ（一時ディレクトリを消す前に書き終えさせる）。
func (f *fixture) waitRunnerExit(id string) {
	f.t.Helper()
	// 上限は天井（waitState と同じ。並べて負荷が高い機械では、runner の終わりまで 30 秒を超えることがあった）。
	deadline := time.Now().Add(5 * time.Minute)
	for {
		pid := f.load(id).PID
		if pid == os.Getpid() || !runstate.Alive(pid) {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("the runner (pid %d) of run %s did not end", pid, id)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// runToReview は ticket をレビュー待ちまで進める。
func (f *fixture) runToReview() string {
	f.t.Helper()
	d, errOut, code := f.start()
	if code != ExitOK || d.RunID == nil || *d.RunID == "" {
		f.t.Fatalf("start exit %d\n%s", code, errOut)
	}
	id := *d.RunID
	w := f.waitState(id, "waiting")
	if w.RequestedAction == nil || w.RequestedAction.Kind != "review" {
		f.t.Fatalf("waiting but not at review: %+v (%s)", w.RequestedAction, w.Summary)
	}
	f.waitRunnerExit(id)
	return id
}

func killGroup(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

// dumpRun は失敗の調べに、run の記録と runner.log を出す。
func (f *fixture) dumpRun(id string) {
	dir := filepath.Join(runsDir(f.ws), id)
	for _, n := range []string{runstate.EventsFile, runstate.RunnerLogFile} {
		b, _ := os.ReadFile(filepath.Join(dir, n))
		if len(b) > 3000 {
			b = b[len(b)-3000:]
		}
		f.t.Logf("--- %s (tail)\n%s", n, b)
	}
}

// sendQualityFailureToFix は、品質ゲートが落ちた待ち（quality-failed。#1901）で止まるのを待ち、fix（直すステップへ回す）で解く。
// 解いた後は、続きの runner が動いている（呼び出し側が、次の待ちを待つ）。
func (f *fixture) sendQualityFailureToFix(id string) {
	f.t.Helper()
	d := f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	if d.RequestedAction == nil || d.RequestedAction.Kind != "answer" || !strings.Contains(d.RequestedAction.Text, "gate quality-failed") {
		f.dumpRun(id)
		f.t.Fatalf("waiting but not at quality-failed: %+v (%s)", d.RequestedAction, d.Summary)
	}
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "fix", HasInput: true, PermissionMode: "auto", DelegatedRun: "R-resume"}); code != ExitOK {
		f.t.Fatalf("resume exit %d\n%s", code, errOut)
	}
}

// runToReviewFixingQuality は runToReview と同じだが、途中で品質ゲートが 1 回落ちる実行で、落ちた待ちを fix で解いてからレビュー待ちまで待つ。
func (f *fixture) runToReviewFixingQuality() string {
	f.t.Helper()
	d, errOut, code := f.start()
	if code != ExitOK || d.RunID == nil || *d.RunID == "" {
		f.t.Fatalf("start exit %d\n%s", code, errOut)
	}
	id := *d.RunID
	f.sendQualityFailureToFix(id)
	f.reviewWait(id)
	return id
}
