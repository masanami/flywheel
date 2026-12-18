package cli

// `flywheel benchmark start`・`status` を、試験用の小さな題材の組と差し替えた判定で通す。フローは実物（システムの ticket と
// ワークスペースの定義）で、claude・プラグイン・gh・docker だけを偽物にする。切り離して回すプロセスとフローのコマンドは、
// この試験のバイナリ自身（busy_test.go の TestMain）。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
	"github.com/masanami/flywheel/internal/view"
)

const (
	benchSourceEnv   = "FLYWHEEL_CLI_TEST_BENCH_SOURCE"
	benchCommitEnv   = "FLYWHEEL_CLI_TEST_BENCH_COMMIT"
	benchJudgeLogEnv = "FLYWHEEL_CLI_TEST_BENCH_JUDGE_LOG"
	benchHiddenTest  = "HIDDEN-JUDGE-TEST-c41d"
	// 入っていると、判定を差し替えず、偽の docker を通るコンテナの判定を使う。
	benchContainerJudgeEnv = "FLYWHEEL_CLI_TEST_BENCH_CONTAINER_JUDGE"
	// 入っていると、回すプロセスにだけ違う版の題材の組を見せる（回し始められない状況を作る）。
	benchChildVersionEnv = "FLYWHEEL_CLI_TEST_BENCH_CHILD_VERSION"
)

type benchTestSets struct{}

func (benchTestSets) BenchmarkSet(name string) (core.BenchmarkSet, bool) {
	if name != "default" {
		return core.BenchmarkSet{}, false
	}
	set := core.BenchmarkSet{Name: "default", Version: "cli-test-1", Repeats: 1}
	if v := os.Getenv(benchChildVersionEnv); v != "" && len(os.Args) > 2 && os.Args[2] == benchmarkRunnerCmd {
		set.Version = v
	}
	for _, id := range []string{"case-a", "case-b"} {
		set.Cases = append(set.Cases, core.BenchmarkCase{
			ID: id, Repo: os.Getenv(benchSourceEnv), BaseCommit: os.Getenv(benchCommitEnv), Prompt: "# " + id + "\nfix the widget\n",
			Tests: []core.BenchmarkFile{{Path: "judge_test.txt", Content: []byte(benchHiddenTest)}},
			Image: "registry.invalid/" + id, ImageDigest: "sha256:" + id, Platform: "linux/amd64", JudgeCommand: "bash /tests/test.sh",
			PassRule: "deepswe_reward", TimeoutSec: 60, Network: "none", CPUs: 2, MemoryMB: 8192,
		})
	}
	return set, true
}

// benchTestJudge は呼ばれたことをファイルに残し、case-a だけを通過にする。
type benchTestJudge struct{}

func (benchTestJudge) Judge(_ context.Context, in core.BenchmarkJudgeInput) (core.BenchmarkVerdict, error) {
	f, err := os.OpenFile(os.Getenv(benchJudgeLogEnv), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return core.BenchmarkVerdict{}, err
	}
	defer func() { _ = f.Close() }()
	_, err = fmt.Fprintf(f, "%s %s %s\n", in.Case.ID, in.Commit, in.RepoDir)
	return core.BenchmarkVerdict{Passed: in.Case.ID == "case-a", Reason: "tests failed"}, err
}

func installBenchmarkTestDoubles() {
	benchmarkSets, benchmarkJudge, benchmarkPollInterval = benchTestSets{}, benchTestJudge{}, 50*time.Millisecond
	if os.Getenv(benchContainerJudgeEnv) != "" {
		benchmarkJudge = nil
	}
}

// useBenchmarkTestDoubles はこのプロセスで start を呼ぶための差し替え。
func useBenchmarkTestDoubles(t *testing.T) {
	t.Helper()
	sets, judge, poll := benchmarkSets, benchmarkJudge, benchmarkPollInterval
	installBenchmarkTestDoubles()
	t.Cleanup(func() { benchmarkSets, benchmarkJudge, benchmarkPollInterval = sets, judge, poll })
}

func benchWrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func benchGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

const benchNoPRFlow = `schema: harness.workflow/v1
id: no-pr
inputs:
  task_file: { type: string }
  task_id:   { type: string }
  worktree:  { type: string }
steps:
  workspace:
    kind: workspace
    action: acquire
    with: { key: bench, branch: bench, base: main, provided: $inputs.worktree }
    on:
      provided: { done: finished }
      created:  { done: finished }
      reused:   { done: finished }
      conflict: { fail: worktree_conflict }
`

type benchEnv struct {
	ws, root, judgeLog, dockerLog, claudeDir string
}

func newBenchEnv(t *testing.T) benchEnv {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := benchEnv{ws: initializedWorkspace(t), root: root, judgeLog: filepath.Join(root, "judge.log"),
		dockerLog: filepath.Join(root, "docker.log"), claudeDir: filepath.Join(root, "fclaude")}
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "bench", "GIT_AUTHOR_EMAIL": "bench@example.invalid", "GIT_COMMITTER_NAME": "bench",
		"GIT_COMMITTER_EMAIL": "bench@example.invalid", "GIT_CONFIG_NOSYSTEM": "1", "HOME": root,
	} {
		t.Setenv(k, v)
	}
	source := filepath.Join(root, "source")
	benchWrite(t, filepath.Join(source, "README.md"), "widget\n", 0o644)
	benchGit(t, source, "init", "-q", "-b", "main")
	benchGit(t, source, "add", ".")
	benchGit(t, source, "commit", "-q", "-m", "base")

	plugin := filepath.Join(root, "plugin")
	benchWrite(t, filepath.Join(plugin, ".claude-plugin", "plugin.json"), `{"name":"claude-harness","version":"5.3.0"}`, 0o644)
	benchWrite(t, filepath.Join(plugin, "scripts", "quality-check-runner.sh"), "#!/bin/bash\nexit 1\n", 0o755)
	benchWrite(t, filepath.Join(plugin, "agents", "feature-implementer.md"), "---\nname: feature-implementer\ndescription: test double\n---\n", 0o644)
	bin := filepath.Join(root, "bin")
	benchWrite(t, filepath.Join(bin, "claude-harness-run"), fmt.Sprintf("#!/bin/sh\n[ \"$1\" = --plugin-root ] && echo %q\n", plugin), 0o755)
	// 題材のリポジトリには remote が無いので、gh は呼ばれても失敗する。docker は呼ばれた引数を記録し、docker-down の
	// ファイルがあればデーモンに届かない。判定のコンテナの reward.json は通過。
	benchWrite(t, filepath.Join(bin, "gh"), "#!/bin/sh\necho 'no git remotes found' >&2\nexit 1\n", 0o755)
	benchWrite(t, filepath.Join(bin, "docker"), fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
if [ -e %q ]; then echo 'Cannot connect to the Docker daemon' >&2; exit 1; fi
case "$1" in
info) echo '{"Architecture":"aarch64","MemTotal":8589934592}';;
cp) case "$2" in *:/logs/verifier/reward.json) echo '{"reward":1}' > "$3";; esac;;
esac
`, e.dockerLog, filepath.Join(root, "docker-down")), 0o755)
	fake, err := filepath.Abs("../flow/testdata/scripts/fake-claude.sh")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HARNESS_CLAUDE_BIN", fake)
	t.Setenv("FAKE_CLAUDE_DIR", e.claudeDir)
	t.Setenv(benchSourceEnv, source)
	t.Setenv(benchCommitEnv, benchGit(t, source, "rev-parse", "HEAD"))
	t.Setenv(benchJudgeLogEnv, e.judgeLog)
	// 試験が途中で失敗しても、切り離したプロセスを残したまま一時ディレクトリを消さない（後に登録した Cleanup が先に動く）。
	t.Cleanup(func() { stopBenchProcesses(t, e.ws) })
	return e
}

// stopBenchProcesses は回すプロセスを止め、それとフローの実行のプロセスが終わるのを待つ。終わっていれば何もしない。
func stopBenchProcesses(t *testing.T, ws string) {
	t.Helper()
	places := filepath.Join(ws, ".flywheel", "benchmark", "*")
	runners, _ := filepath.Glob(filepath.Join(places, "runner.lock"))
	for _, lock := range runners {
		pid := func() int {
			data, _ := os.ReadFile(lock)
			n, _ := strconv.Atoi(strings.TrimSpace(string(data)))
			return n
		}
		// 回すプロセスは SIGTERM を受けると、走っているフローを取り消して終わる。
		if !benchLockFree(lock) && pid() > 0 {
			_ = syscall.Kill(pid(), syscall.SIGTERM)
		}
		if !benchWaitLockFree(lock) {
			if pid() > 0 {
				_ = syscall.Kill(-pid(), syscall.SIGKILL)
			}
			t.Errorf("the benchmark runner did not end: %s", lock)
		}
	}
	flows, _ := filepath.Glob(filepath.Join(places, ".flywheel", "flow", "runs", "*", "runner.lock"))
	for _, lock := range flows {
		if !benchWaitLockFree(lock) {
			t.Errorf("a flow runner did not end: %s", lock)
		}
	}
}

func benchLockFree(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer func() { _ = f.Close() }()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

func benchWaitLockFree(path string) bool {
	deadline := time.Now().Add(60 * time.Second)
	for !benchLockFree(path) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true
}

// 回すプロセスが回し始められなければ start は失敗し、実行は中断になって、次の start がすぐに実行を作れる。
func TestBenchmark_StartFailsAndFreesTheSlotWhenTheRunnerCannotStart(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	t.Setenv(benchChildVersionEnv, "cli-test-other")
	for _, id := range []string{"BM-1", "BM-2"} {
		code, out, errOut := e.run(benchStartArgs("impl-heavy", benchRelayed...)...)
		if code == 0 || !strings.Contains(out+errOut, id+" を作りましたが、回すプロセスを起動できません") {
			t.Fatalf("start of %s: exit %d\n%s\n%s", id, code, out, errOut)
		}
		code, out, errOut = e.run("status", id, "--json")
		if code != 0 || !strings.Contains(out, `"state":"interrupted"`) {
			t.Fatalf("status of %s: exit %d\n%s\n%s", id, code, out, errOut)
		}
	}
}

// implHeavyResponses は ticket の 1 試行ぶん（analyze・implement・self-review・commit）の claude の応答を、from 番目から置く。
func (e benchEnv) implHeavyResponses(t *testing.T, from int) {
	t.Helper()
	for i, r := range []struct {
		out  string
		cost float64
	}{
		{`{"outcome":"ok","e2e_target":"no","e2e_reason":"internal only","design_needed":"no","design_reason":"small","branch":"feature/task-1-widget","critical_design":""}`, 0.25},
		{`{"outcome":"pass","pr_title":"feat: widget","summary":"widget","behaviors":[],"criteria_tests":[{"criterion":"widget","method":"test","tests":["widget_test.go:TestWidget"],"reason":""}],"tests_run":[],"unverified":[],"cross_repo_attestation":"","deviation_report":""}`, 1.5},
		{`{"outcome":"clean","self_review":"complete","codex_review":"off","summary":"reviewed","findings":[],"residual_findings":[],"unverified":[]}`, 0},
		// commit は implement の会話の続きなので、claude が返す費用は会話の累計（このステップの分は 0.25）。
		{`{"outcome":"committed","commit_sha":"abc","summary":"committed"}`, 1.75},
	} {
		benchWrite(t, filepath.Join(e.claudeDir, "responses", fmt.Sprint(from+i)), fmt.Sprintf(
			"0\n{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"session_id\":\"@SID@\",\"total_cost_usd\":%v,\"modelUsage\":{\"model-x\":{}},\"structured_output\":%s}\n",
			r.cost, r.out), 0o644)
	}
}

// run は benchmark のコマンドをこのプロセスで実行する。
func (e benchEnv) run(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := Run(append(append([]string{"benchmark"}, args...), "--workspace", e.ws), strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

var benchRelayed = []string{"--relayed", "--session", "s-1", "--quote", "ベンチマークを回して"}

func benchStartArgs(flows string, extra ...string) []string {
	return append([]string{"start", "--flows", flows, "--set", "default", "--budget-usd", "200"}, extra...)
}

func (e benchEnv) assertNoRun(t *testing.T) {
	t.Helper()
	code, out, errOut := e.run("status", "--json")
	if code != 0 || strings.TrimSpace(out) != `{"runs":[]}` {
		t.Errorf("a benchmark run exists: exit %d %s %s", code, out, errOut)
	}
}

func assertNoStatisticsWords(t *testing.T, out string) {
	t.Helper()
	for _, word := range []string{"有意", "検定", "差があるとは言えない"} {
		if strings.Contains(out, word) {
			t.Errorf("the output contains %q:\n%s", word, out)
		}
	}
}

// start から最後の試行の記録までを通す。
// AC-12027b70・AC-b65a66c8・AC-3c5265c0・AC-e6715b9f・AC-71471882・AC-a35bdec4・AC-ecc4fd21・AC-9c519808・AC-df5d841a・
// AC-86b927c4・AC-a8ef10b0・AC-645fcf15・AC-36341af9・AC-7e53050b。
func TestBenchmark_StartRunsEveryTrialToItsRecord(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	benchWrite(t, filepath.Join(e.ws, ".flywheel", "flows", "no-pr.yaml"), benchNoPRFlow, 0o644)
	gitignore := filepath.Join(e.ws, ".flywheel", ".gitignore")
	benchWrite(t, gitignore, "flow/\n", 0o644)
	e.implHeavyResponses(t, 1) // case-a の ticket
	e.implHeavyResponses(t, 5) // case-b の ticket

	code, out, errOut := e.run(append(benchStartArgs("impl-heavy,no-pr", benchRelayed...), "--json")...)
	if code != 0 {
		t.Fatalf("start: exit %d\n%s%s", code, out, errOut)
	}
	if !strings.Contains(errOut, "回す試行の数: 4（2 フロー × 2 題材 × 1 回）") {
		t.Errorf("the number of trials is not shown: %s", errOut)
	}
	var started struct {
		ID     string `json:"id"`
		Trials int    `json:"trials"`
	}
	if err := json.Unmarshal([]byte(out), &started); err != nil || started.ID != "BM-1" || started.Trials != 4 {
		t.Fatalf("start output = %s (%v)", out, err)
	}
	if data, err := os.ReadFile(gitignore); err != nil || !slices.Contains(strings.Split(string(data), "\n"), "benchmark/") {
		t.Errorf(".gitignore = %q, %v", data, err)
	}
	place := filepath.Join(e.ws, ".flywheel", "benchmark", "BM-1")

	// 回し終えるまで status を読む。
	var status string
	deadline := time.Now().Add(3 * time.Minute)
	for {
		code, status, errOut = e.run("status", "BM-1", "--json")
		if code != 0 {
			t.Fatalf("status: exit %d %s", code, errOut)
		}
		if strings.Contains(status, `"state":"finished"`) {
			break
		}
		if !strings.Contains(status, `"state":"running"`) || time.Now().After(deadline) {
			log, _ := os.ReadFile(filepath.Join(place, benchmarkRunnerLogFile))
			t.Fatalf("the run did not finish: %s\n%s", status, log)
		}
		time.Sleep(50 * time.Millisecond)
	}
	assertNoStatisticsWords(t, status)
	want := `{"runs":[{"budget_usd":200,"current":null,"flows":[{"finished":2,"flow":"impl-heavy","total":2},{"finished":2,"flow":"no-pr","total":2}],"id":"BM-1","set":"default","set_version":"cli-test-1","spent_usd":4,"state":"finished","stop_reason":null,"wait_reason":null}]}`
	if strings.TrimSpace(status) != want {
		t.Errorf("status --json = %s\nwant %s", status, want)
	}
	code, text, errOut := e.run("status", "BM-1")
	if code != 0 {
		t.Fatalf("status: exit %d %s", code, errOut)
	}
	assertNoStatisticsWords(t, text)
	for _, w := range []string{"BM-1", "default", "cli-test-1", "状態: 終わった (finished)", "止めた理由: なし", "費用の累計: 4 USD / 上限: 200 USD",
		"impl-heavy: 終わった試行 2 / 2", "no-pr: 終わった試行 2 / 2", "いま回している題材: なし"} {
		if !strings.Contains(text, w) {
			t.Errorf("status text does not contain %q:\n%s", w, text)
		}
	}

	store, err := core.OpenWorkspace(e.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	run, err := store.GetBenchmarkRun(context.Background(), "BM-1")
	if err != nil {
		t.Fatal(err)
	}
	wantSteps := map[string][]string{
		// 定義で先にある integration（pull-request）は通らず、commit の後の check-where・skip-ci-mark（command）は通るが、その後の sync（pull-request）は始めない。
		"impl-heavy": {"resolve", "integration-route", "analyze", "workspace", "design-route", "implement", "e2e-route", "self-review", "commit", "check-where", "skip-ci-mark"},
		// pull-request のステップに入らないフローは、定義の終わりまで回る。
		"no-pr": {"workspace"},
	}
	for _, tr := range run.Trials {
		var names []string
		for _, s := range tr.Steps {
			names = append(names, s.Step)
		}
		if !slices.Equal(names, wantSteps[tr.Flow]) {
			t.Errorf("trial %d (%s): steps = %v, want %v（%s）", tr.Seq, tr.Flow, names, wantSteps[tr.Flow], tr.Reason)
		}
		wantResult := core.BenchmarkTrialFailed
		if tr.CaseID == "case-a" {
			wantResult = core.BenchmarkTrialPassed
		}
		if tr.Result != wantResult || tr.PluginVersion != "5.3.0" || tr.ReworkCount == nil || *tr.ReworkCount != 0 {
			t.Errorf("trial %d: result %s (%s), plugin %q, rework %v", tr.Seq, tr.Result, tr.Reason, tr.PluginVersion, tr.ReworkCount)
		}
		if tr.Flow == "impl-heavy" && (tr.Models["main"] != "opus" || tr.Efforts["implementer"] != "high" || *tr.CostUSD != 2) {
			t.Errorf("trial %d: models %v efforts %v cost %v", tr.Seq, tr.Models, tr.Efforts, *tr.CostUSD)
		}
		repo := filepath.Join(place, "trials", fmt.Sprint(tr.Seq), "repo")
		if remotes := benchGit(t, repo, "remote"); remotes != "" {
			t.Errorf("trial %d: the repository has remotes: %q", tr.Seq, remotes)
		}
		if base := benchGit(t, repo, "rev-parse", "HEAD"); base != os.Getenv(benchCommitEnv) {
			t.Errorf("trial %d: HEAD = %s, want the base commit", tr.Seq, base)
		}
	}
	if data, err := os.ReadFile(e.judgeLog); err != nil || strings.Count(string(data), "\n") != 4 {
		t.Errorf("judge log = %q, %v", data, err)
	}
	// フローの記録は評価の場所にあり、運用の置き場には無い。ステップは docker を介さず手元で走る。
	if entries, err := os.ReadDir(filepath.Join(place, ".flywheel", "flow", "runs")); err != nil || len(entries) != 4 {
		t.Errorf("flow runs in the benchmark place = %d, %v", len(entries), err)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.ws, ".flywheel", "flow", "runs")); len(entries) != 0 {
		t.Errorf("the operational flow runs have %d entries", len(entries))
	}
	// 作ったコンテナは、始める前の確かめの 1 つだけ（判定は差し替えている）。
	if created := e.dockerCalls(t, "create"); len(created) != 1 || !strings.HasSuffix(created[0], "--entrypoint true registry.invalid/case-a@sha256:case-a") {
		t.Errorf("containers = %q", created)
	}
	for _, tr := range run.Trials {
		if tr.HostArchitecture != "aarch64" || tr.HostMemTotalBytes == nil || *tr.HostMemTotalBytes != 8589934592 {
			t.Errorf("trial %d: host %q %v", tr.Seq, tr.HostArchitecture, tr.HostMemTotalBytes)
		}
	}
	if data, err := os.ReadFile(filepath.Join(place, "started-by.json")); err != nil || !strings.Contains(string(data), "ベンチマークを回して") {
		t.Errorf("started-by.json = %q, %v", data, err)
	}

	// 終わった実行だけなら、新しく始められる。
	code, out, errOut = e.run(benchStartArgs("no-pr", benchRelayed...)...)
	if code != 0 || !strings.Contains(out, "BM-2 を始めました") {
		t.Fatalf("second start: exit %d %s %s", code, out, errOut)
	}
	deadline = time.Now().Add(time.Minute)
	for {
		if _, s, _ := e.run("status", "BM-2"); strings.Contains(s, "(finished)") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("BM-2 did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// AC-84d839f9
func TestBenchmarkStart_NeedsAPositiveBudget(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	base := append([]string{"start", "--flows", "impl-heavy", "--set", "default"}, benchRelayed...)
	for _, budget := range [][]string{nil, {"--budget-usd", "0"}, {"--budget-usd", "-1"}, {"--budget-usd", "abc"}, {"--budget-usd", "NaN"}} {
		code, _, errOut := e.run(append(slices.Clone(base), budget...)...)
		if code != 2 || !strings.Contains(errOut, "--budget-usd") {
			t.Errorf("%v: exit %d %s, want a usage error", budget, code, errOut)
		}
	}
	e.assertNoRun(t)
}

// AC-dea50fb1・AC-855d45fc
func TestBenchmarkStart_RejectsFlowsThatCannotBeRun(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	broken := filepath.Join(e.ws, ".flywheel", "flows", "broken.yaml")
	benchWrite(t, broken, "schema: harness.workflow/v1\nid: broken\nunknown_key: 1\n", 0o644)
	for flows, want := range map[string]string{"reflect": "task_file", "spec-draft": "task_file", "impl-heavy,broken": broken} {
		code, _, errOut := e.run(benchStartArgs(flows, benchRelayed...)...)
		if code == 0 || !strings.Contains(errOut, want) {
			t.Errorf("%s: exit %d %s, want an error naming %s", flows, code, errOut, want)
		}
	}
	e.assertNoRun(t)
}

// AC-f867f415: 実行中の実行があれば、新しく作らない。
func TestBenchmarkStart_RefusedWhileAnotherRunIsRunning(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	store, err := core.OpenWorkspace(e.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	store.SetFlowExecutable(exe)
	// 回すプロセスを起動せずに、実行中の実行を 1 つ置く。
	benchWrite(t, filepath.Join(e.ws, ".flywheel", "flows", "no-pr.yaml"), benchNoPRFlow, 0o644)
	if _, err := store.CreateBenchmarkRun(context.Background(), benchTestSets{}, flowCheckerForTest(t),
		core.CreateBenchmarkRunInput{Flows: []string{"no-pr"}, SetName: "default", BudgetUSD: 1}); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := e.run(benchStartArgs("no-pr", benchRelayed...)...)
	if code == 0 || !strings.Contains(errOut, "BM-1") {
		t.Errorf("exit %d %s, want a refusal naming BM-1", code, errOut)
	}
	if runs, err := store.ListBenchmarkRuns(context.Background()); err != nil || len(runs) != 1 {
		t.Errorf("runs = %d, %v", len(runs), err)
	}
}

// AC-5908f52b: 端末でなく --relayed も無い start は、作らない。
func TestBenchmarkStart_NeedsATerminalOrRelayed(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	for _, extra := range [][]string{nil, {"--relayed"}, {"--relayed", "--session", "s"}} {
		if code, _, errOut := e.run(benchStartArgs("impl-heavy", extra...)...); code == 0 {
			t.Errorf("%v: exit 0 %s", extra, errOut)
		}
	}
	e.assertNoRun(t)
}

// AC-13042aee・AC-dba82246: 委譲の子の目印のある環境からは、start も status も拒む。
func TestBenchmark_RefusedInADelegatedChild(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	t.Run("delegated", func(t *testing.T) {
		t.Setenv(core.DelegatedRunEnvVar, "R-1")
		for _, args := range [][]string{benchStartArgs("impl-heavy", benchRelayed...), {"status"}} {
			code, out, errOut := e.run(args...)
			if code == 0 || out != "" {
				t.Errorf("%v: exit %d %s %s", args[0], code, out, errOut)
			}
		}
	})
	e.assertNoRun(t)
	if _, err := os.Stat(filepath.Join(e.ws, ".flywheel", "benchmark")); err == nil {
		t.Error("the benchmark directory was created")
	}
}

// 対話の欄の印があるときは、--relayed を付けても、開いていない会話からは始められない。
func TestBenchmarkStart_ChecksTheChatMark(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	t.Run("marked", func(t *testing.T) {
		t.Setenv(core.ChatEnvSession, "no-such-session")
		if code, _, errOut := e.run(benchStartArgs("impl-heavy", benchRelayed...)...); code == 0 {
			t.Errorf("exit 0 %s", errOut)
		}
	})
	e.assertNoRun(t)
}

// dockerCalls は偽の docker が受けた呼び出しのうち、サブコマンドが sub のもの。
func (e benchEnv) dockerCalls(t *testing.T, sub string) []string {
	t.Helper()
	data, err := os.ReadFile(e.dockerLog)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, sub+" ") {
			out = append(out, line)
		}
	}
	return out
}

func (e benchEnv) dockerDown(t *testing.T) {
	t.Helper()
	benchWrite(t, filepath.Join(e.root, "docker-down"), "", 0o644)
}

// AC-dc2d80ba: docker が応答しない・コマンドが無いとき、start は実行を作らずに理由と準備の手順を出して失敗する。
func TestBenchmarkStart_CreatesNothingWhenDockerCannotBeUsed(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	check := func(t *testing.T, code int, errOut string) {
		t.Helper()
		if code == 0 || !strings.Contains(errOut, "コンテナの実行環境が使えません") || !strings.Contains(errOut, "準備の手順") {
			t.Errorf("exit %d %s", code, errOut)
		}
		e.assertNoRun(t)
	}
	t.Run("応答しない", func(t *testing.T) {
		e.dockerDown(t)
		code, _, errOut := e.run(benchStartArgs("impl-heavy", benchRelayed...)...)
		check(t, code, errOut)
		if !strings.Contains(errOut, "Cannot connect to the Docker daemon") {
			t.Errorf("the reason is not shown: %s", errOut)
		}
	})
	t.Run("コマンドが無い", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		args := append(append([]string{"benchmark"}, benchStartArgs("impl-heavy", benchRelayed...)...), "--workspace", e.ws)
		code := runWithLookPath(args, strings.NewReader(""), &stdout, &stderr, defaultCommands(), func(file string) (string, error) {
			if file == "docker" {
				return "", exec.ErrNotFound
			}
			return exec.LookPath(file)
		})
		check(t, code, stderr.String())
	})
}

// AC-a9ded91a: docker が使えないとき、resume は試行を始めずに失敗する。
func TestBenchmarkResume_StartsNoTrialWhenDockerCannotBeUsed(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	benchWrite(t, filepath.Join(e.ws, ".flywheel", "flows", "no-pr.yaml"), benchNoPRFlow, 0o644)
	store, err := core.OpenWorkspace(e.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	store.SetFlowExecutable(exe)
	run, err := store.CreateBenchmarkRun(context.Background(), benchTestSets{}, flowCheckerForTest(t),
		core.CreateBenchmarkRunInput{Flows: []string{"no-pr"}, SetName: "default", BudgetUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AbandonBenchmarkRun(context.Background(), run.ID); err != nil {
		t.Fatal(err)
	}
	e.dockerDown(t)
	code, _, errOut := e.run(append([]string{"resume", run.ID}, benchRelayed...)...)
	if code == 0 || !strings.Contains(errOut, "コンテナの実行環境が使えません") {
		t.Errorf("exit %d %s", code, errOut)
	}
	got, err := store.GetBenchmarkRun(context.Background(), run.ID)
	if err != nil || got.State != core.BenchmarkStateInterrupted {
		t.Fatalf("state = %v, %v", got.State, err)
	}
	for _, tr := range got.Trials {
		if tr.StartedAt != nil {
			t.Errorf("trial %d was started", tr.Seq)
		}
	}
}

// 判定を差し替えなければ、回すプロセスは題材のイメージのコンテナで判定する。
func TestBenchmark_JudgesEachTrialInTheContainerOfItsCase(t *testing.T) {
	t.Setenv(benchContainerJudgeEnv, "1")
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	benchWrite(t, filepath.Join(e.ws, ".flywheel", "flows", "no-pr.yaml"), benchNoPRFlow, 0o644)
	if code, out, errOut := e.run(benchStartArgs("no-pr", benchRelayed...)...); code != 0 {
		t.Fatalf("start: exit %d %s %s", code, out, errOut)
	}
	deadline := time.Now().Add(time.Minute)
	for {
		if _, s, _ := e.run("status", "BM-1"); strings.Contains(s, "(finished)") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("BM-1 did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
	var judged []string
	for _, c := range e.dockerCalls(t, "create") {
		if strings.Contains(c, "--name flywheel-bench-judge-") {
			judged = append(judged, c[strings.Index(c, "--platform"):])
		}
	}
	const args = "--platform linux/amd64 --network none --cpus 2 --memory 8192m --entrypoint bash registry.invalid/"
	want := []string{args + "case-a@sha256:case-a /tests/test.sh", args + "case-b@sha256:case-b /tests/test.sh"}
	if !slices.Equal(judged, want) {
		t.Errorf("judge containers = %q, want %q", judged, want)
	}
	_, results, _ := e.run("results", "BM-1", "--json")
	if strings.Count(results, `"result":"passed"`) != 2 {
		t.Errorf("results = %s", results)
	}
}

// 製品の start はシステムの組を回す（docker に届かないので、回す数を示した後、実行は作らない）。
func TestBenchmarkStart_UsesTheBuiltInSets(t *testing.T) {
	e := newBenchEnv(t)
	e.dockerDown(t)
	for set, want := range map[string]string{"default": "回す試行の数: 10（1 フロー × 10 題材 × 1 回）", "full": "回す試行の数: 90（1 フロー × 30 題材 × 3 回）"} {
		code, _, errOut := e.run(append([]string{"start", "--flows", "impl-heavy", "--set", set, "--budget-usd", "200"}, benchRelayed...)...)
		if code == 0 || !strings.Contains(errOut, want) {
			t.Errorf("%s: exit %d %s", set, code, errOut)
		}
	}
	e.assertNoRun(t)
}

// コマンドの一覧には start と status を出し、内部の入口は出さない。
func TestBenchmark_TheInternalEntryIsNotListed(t *testing.T) {
	if !strings.Contains(usageText, "benchmark start") || !strings.Contains(usageText, "benchmark status") || strings.Contains(usageText, benchmarkRunnerCmd+" <識別>") || strings.Contains(usageText, "benchmark "+benchmarkRunnerCmd) {
		t.Errorf("usage = %s", usageText)
	}
}

func flowCheckerForTest(t *testing.T) core.BenchmarkFlowChecker {
	t.Helper()
	return invoker.NewLauncherWithLookPath(lookPathFor(t))
}

// AC-86b927c4・AC-645fcf15: 止めた理由と、いま回している題材と経過も、テキストと JSON に同じ値で出る。
func TestBenchmarkStatus_ShowsTheStopReasonAndTheCurrentTrial(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 1, 30, 0, time.UTC)
	started := now.Add(-90 * time.Second)
	run := &core.BenchmarkRun{
		ID: "BM-1", Flows: []string{"ticket"}, SetName: "default", SetVersion: "v1", BudgetUSD: 20, SpentUSD: 1.5,
		State:  core.BenchmarkStateRunning,
		Trials: []core.BenchmarkTrial{{Seq: 1, CaseID: "case-a", Repeat: 1, Flow: "ticket", StartedAt: &started}},
	}
	running := view.FromBenchmarkRun(run, now)
	run.State, run.StopReason = core.BenchmarkStateStopped, core.BenchmarkStopBudget
	res := view.BenchmarkStatusResponse{Runs: []view.BenchmarkRunStatus{running, view.FromBenchmarkRun(run, now)}}
	text := benchmarkStatusText(res)
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"状態: 実行中 (running)", "いま回している題材: case-a（フロー ticket・1 回目・経過 90 秒）",
		"状態: 止めてある (stopped)", "止めた理由: 費用の上限 (budget)", "費用の累計: 1.5 USD / 上限: 20 USD", "ticket: 終わった試行 0 / 1"} {
		if !strings.Contains(text, w) {
			t.Errorf("text does not contain %q:\n%s", w, text)
		}
	}
	for _, w := range []string{`"current":{"case":"case-a","elapsed_seconds":90,"flow":"ticket","repeat":1}`, `"stop_reason":"budget"`, `"state":"stopped"`} {
		if !strings.Contains(string(data), w) {
			t.Errorf("JSON does not contain %s:\n%s", w, data)
		}
	}
	assertNoStatisticsWords(t, text+string(data))
}
