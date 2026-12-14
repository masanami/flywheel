package cli

// `flywheel benchmark stop`・`resume` と、サイクル待ちの表示。回すプロセスとフローは実物で、claude だけを差し替える。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

func (e benchEnv) status(t *testing.T) view.BenchmarkRunStatus {
	t.Helper()
	code, out, errOut := e.run("status", "BM-1", "--json")
	var res view.BenchmarkStatusResponse
	if err := json.Unmarshal([]byte(out), &res); code != 0 || err != nil || len(res.Runs) != 1 {
		t.Fatalf("status: exit %d %v %s %s", code, err, out, errOut)
	}
	return res.Runs[0]
}

// waitFor は cond が真になるまで待つ。上限は、固まった試験を終わらせるためだけのもの。
func (e benchEnv) waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Minute)
	for !cond() {
		select {
		case <-deadline:
			log, _ := os.ReadFile(filepath.Join(e.ws, ".flywheel", "benchmark", "BM-1", benchmarkRunnerLogFile))
			t.Fatalf("timed out waiting for %s\n%s", what, log)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// runnerEnded は回すプロセスが排他を放したか。
func (e benchEnv) runnerEnded() bool {
	return benchLockFree(filepath.Join(e.ws, ".flywheel", "benchmark", "BM-1", "runner.lock"))
}

// AC-779a35e9・AC-ed262008・AC-2c73f888・AC-3a948940・AC-f3a12245・AC-67bc3016・AC-5908f52b: 走っている試行を stop で
// 取り消し、resume で終わりまで回す。委譲の子の環境からの stop・resume と、確認の無い resume は何もしない。
func TestBenchmark_StopCancelsTheRunningFlowAndResumeFinishesTheRun(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	e.implHeavyResponses(t, 1)
	// 実装のステップの claude は返らない。
	benchWrite(t, filepath.Join(e.claudeDir, "responses", "2.sleep"), "", 0o644)
	if code, out, errOut := e.run(benchStartArgs("impl-heavy", benchRelayed...)...); code != 0 {
		t.Fatalf("start: exit %d %s %s", code, out, errOut)
	}
	e.waitFor(t, "the implement step", func() bool {
		_, err := os.Stat(filepath.Join(e.claudeDir, "pids"))
		return err == nil
	})

	t.Run("a delegated child cannot stop", func(t *testing.T) {
		t.Setenv(core.DelegatedRunEnvVar, "R-1")
		if code, out, errOut := e.run("stop", "BM-1"); code == 0 || out != "" {
			t.Errorf("stop: exit %d %s %s", code, out, errOut)
		}
	})
	if got := e.status(t); got.State != "running" {
		t.Fatalf("state after the refused stop = %s", got.State)
	}

	code, out, errOut := e.run("stop", "BM-1", "--json")
	if code != 0 {
		t.Fatalf("stop: exit %d %s %s", code, out, errOut)
	}
	got := e.status(t)
	if got.State != "stopped" || got.StopReason == nil || *got.StopReason != "manual" {
		t.Fatalf("after stop: %+v", got)
	}
	flowRuns, _ := filepath.Glob(filepath.Join(e.ws, ".flywheel", "benchmark", "BM-1", ".flywheel", "flow", "runs", "*"))
	if len(flowRuns) != 1 {
		t.Fatalf("flow runs = %v", flowRuns)
	}
	var flowOut, flowErr strings.Builder
	code = Run([]string{"flow", "status", filepath.Base(flowRuns[0]), "--workspace", filepath.Join(e.ws, ".flywheel", "benchmark", "BM-1")},
		strings.NewReader(""), &flowOut, &flowErr)
	var flowStatus struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(flowOut.String()), &flowStatus); code != 0 || err != nil || flowStatus.State != "cancelled" {
		t.Errorf("the flow run was not cancelled: exit %d %v %s %s", code, err, flowStatus.State, flowErr.String())
	}

	e.waitFor(t, "the runner to end", e.runnerEnded)
	if code, _, errOut := e.run("resume", "BM-1"); code == 0 {
		t.Errorf("resume without a terminal or --relayed: exit 0 %s", errOut)
	}
	t.Run("a delegated child cannot resume", func(t *testing.T) {
		t.Setenv(core.DelegatedRunEnvVar, "R-1")
		if code, out, errOut := e.run(append([]string{"resume", "BM-1"}, benchRelayed...)...); code == 0 || out != "" {
			t.Errorf("resume: exit %d %s %s", code, out, errOut)
		}
	})
	if got := e.status(t); got.State != "stopped" {
		t.Fatalf("state after the refused resumes = %s", got.State)
	}

	e.implHeavyResponses(t, 3) // case-a を最初から
	e.implHeavyResponses(t, 7) // case-b
	if code, out, errOut := e.run(append([]string{"resume", "BM-1"}, benchRelayed...)...); code != 0 {
		t.Fatalf("resume: exit %d %s %s", code, out, errOut)
	}
	e.waitFor(t, "the resumed run to finish", func() bool { return e.status(t).State == "finished" })
	got = e.status(t)
	if len(got.Flows) != 1 || got.Flows[0].Finished != 2 {
		t.Errorf("flows = %+v", got.Flows)
	}
}

// AC-1b6f11b4・AC-7c0405ab・AC-1c2f84b3・AC-5282ef18 とオーナーの決定 (2): 残りが定義の上限より少ない実行は実物のフローへ
// 上限を渡し、累計が達したら止まる。額の無い resume と、累計以下の額の resume は使い方の誤り。
func TestBenchmark_StopsAtTheBudgetAndResumesOnlyWithALargerOne(t *testing.T) {
	useBenchmarkTestDoubles(t)
	e := newBenchEnv(t)
	e.implHeavyResponses(t, 1)
	// 定義の上限（40 USD）より少なく、実装のステップ（累計 1.75 USD）で超える額。
	args := []string{"start", "--flows", "impl-heavy", "--set", "default", "--budget-usd", "1.6"}
	if code, out, errOut := e.run(append(args, benchRelayed...)...); code != 0 {
		t.Fatalf("start: exit %d %s %s", code, out, errOut)
	}
	e.waitFor(t, "the budget stop", func() bool { return e.status(t).State == "stopped" })
	e.waitFor(t, "the runner to end", e.runnerEnded)
	got := e.status(t)
	if got.StopReason == nil || *got.StopReason != "budget" || got.SpentUSD <= 1 || got.Flows[0].Finished != 0 {
		t.Fatalf("status = %+v", got)
	}
	// 実物のフローは、絞った上限の残り（1.6 - 0.25）を実装の claude に付ける。
	argv, err := os.ReadFile(filepath.Join(e.claudeDir, "calls", "2.argv"))
	if err != nil || !strings.Contains(string(argv), "--max-budget-usd\n1.35\n") {
		t.Errorf("implement was not launched with the narrowed remainder: %v\n%s", err, argv)
	}

	for name, c := range map[string]struct {
		extra []string
		want  string
	}{
		"no amount":              {nil, "上限を上げる額が要ります"},
		"not above the spending": {[]string{"--budget-usd", "1"}, "費用の累計より大きい額"},
	} {
		code, out, errOut := e.run(append(append([]string{"resume", "BM-1", "--json"}, c.extra...), benchRelayed...)...)
		if code == 0 || !strings.Contains(errOut, string(CodeUsageError)) || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d %s %s", name, code, out, errOut)
		}
	}
	if after := e.status(t); after.State != "stopped" || after.BudgetUSD != 1.6 {
		t.Fatalf("after the refused resumes: %+v", after)
	}

	// 止めた試行は最初から回る。上限は定義の上限より大きいので絞らない。
	data, err := os.ReadFile(filepath.Join(e.claudeDir, "count"))
	if err != nil {
		t.Fatal(err)
	}
	calls, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	next := calls + 1
	e.implHeavyResponses(t, next)
	e.implHeavyResponses(t, next+4)
	code, out, errOut := e.run(append([]string{"resume", "BM-1", "--budget-usd", "100", "--json"}, benchRelayed...)...)
	if code != 0 {
		t.Fatalf("resume: exit %d %s %s", code, out, errOut)
	}
	e.waitFor(t, "the resumed run to finish", func() bool { return e.status(t).State == "finished" })
	if final := e.status(t); final.BudgetUSD != 100 || final.Flows[0].Finished != 2 {
		t.Errorf("final = %+v", final)
	}
}

// AC-e0093fea・AC-d0076fa5: サイクル待ちは理由を、中断は「中断」を、テキストと JSON に出す。
func TestBenchmarkStatus_ShowsTheCycleWaitAndTheInterruption(t *testing.T) {
	run := &core.BenchmarkRun{ID: "BM-1", Flows: []string{"ticket"}, SetName: "default", SetVersion: "v1", BudgetUSD: 20,
		State: core.BenchmarkStateWaitingCycle}
	waiting := view.FromBenchmarkRun(run, time.Time{})
	run.State = core.BenchmarkStateInterrupted
	interrupted := view.FromBenchmarkRun(run, time.Time{})
	for _, c := range []struct {
		status view.BenchmarkRunStatus
		text   []string
		json   string
	}{
		{waiting, []string{"状態: サイクル待ち (waiting_cycle)", "待っている理由: 開発のサイクルが動いている (cycle_running)"}, `"wait_reason":"cycle_running"`},
		{interrupted, []string{"状態: 中断 (interrupted)"}, `"wait_reason":null`},
	} {
		text := benchmarkStatusText(view.BenchmarkStatusResponse{Runs: []view.BenchmarkRunStatus{c.status}})
		for _, w := range c.text {
			if !strings.Contains(text, w) {
				t.Errorf("text does not contain %q:\n%s", w, text)
			}
		}
		data, err := json.Marshal(c.status)
		if err != nil || !strings.Contains(string(data), c.json) {
			t.Errorf("JSON does not contain %s: %s %v", c.json, data, err)
		}
	}
}
