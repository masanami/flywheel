package core

// docs/features/benchmark.md の「開発のサイクルとの関係」「費用の上限と時間」「止めて続きから再開」。実ストアで確かめる。
// 時計は差し替え、周の排他は BeginCycle・EndCycle で実物の行を作る・消す。順番は、状態と呼び出しの待ち合わせで見る。

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type benchmarkTestClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *benchmarkTestClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *benchmarkTestClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func newBenchmarkControlFixture(t *testing.T) (*benchmarkRunFixture, *benchmarkTestClock) {
	t.Helper()
	f := newBenchmarkRunFixture(t)
	clock := &benchmarkTestClock{t: f.now}
	f.s.now = clock.now
	return f, clock
}

func (f *benchmarkRunFixture) createWithBudget(t *testing.T, budget float64, flows ...string) *BenchmarkRun {
	t.Helper()
	r, err := f.s.CreateBenchmarkRun(context.Background(), runnableBenchmarkSets(), f.flows,
		CreateBenchmarkRunInput{Flows: flows, SetName: "default", BudgetUSD: budget})
	if err != nil {
		t.Fatalf("CreateBenchmarkRun: %v", err)
	}
	return r
}

func (f *benchmarkRunFixture) get(t *testing.T, id string) *BenchmarkRun {
	t.Helper()
	r, err := f.s.GetBenchmarkRun(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// runInBackground は回すのを別の goroutine で始め、終わりを待つ関数を返す。試験が失敗しても、回し手を残さない。
func (f *benchmarkRunFixture) runInBackground(t *testing.T, id string) (wait func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var err error
	deps := f.deps()
	go func() {
		defer close(done)
		err = f.s.RunBenchmark(ctx, deps, id)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return func() error {
		t.Helper()
		select {
		case <-done:
			return err
		case <-time.After(30 * time.Second):
			t.Fatal("the benchmark runner did not end")
			return nil
		}
	}
}

func waitForBenchmark(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for !cond() {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		case <-time.After(time.Millisecond):
		}
	}
}

func (f *fakeBenchmarkFlows) startedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

func (f *fakeBenchmarkFlows) cancelledRuns() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.canceled)
}

func (f *fakeBenchmarkFlows) setScript(script func(n int) ContractStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script = script
}

// runningTrialStatus は、ここまでに cost USD を使って走っているフローの状態。
func runningTrialStatus(cost float64) ContractStatus {
	return ContractStatus{State: ContractStateRunning, Steps: []ContractStep{
		{Seq: 1, Step: "implement", Kind: "llm", Attempt: 1, State: "running", StartedAt: "2026-12-11T00:00:00Z", CostUSD: &cost},
	}}
}

func budgetGateStatus() ContractStatus {
	st := succeededTrialStatus()
	st.State = ContractStateWaiting
	st.RequestedAction = &ContractRequestedAction{Kind: "answer", Decider: "parent", Budget: &ContractBudgetStop{Step: "implement"}}
	return st
}

func (f *benchmarkRunFixture) beginCycle(t *testing.T, side CycleSide) *Cycle {
	t.Helper()
	c, err := f.s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: "cycle", BudgetUSD: 10, Exclusive: true, Side: side})
	if err != nil {
		t.Fatalf("BeginCycle: %v", err)
	}
	return c
}

func (f *benchmarkRunFixture) endCycle(t *testing.T, c *Cycle) {
	t.Helper()
	if _, err := f.s.EndCycle(context.Background(), c.ID, CycleResultCompleted); err != nil {
		t.Fatalf("EndCycle: %v", err)
	}
}

func (f *benchmarkRunFixture) stopRun(t *testing.T, id string) {
	t.Helper()
	if err := f.s.StopBenchmarkRun(context.Background(), BenchmarkStopDeps{Flows: f.flows, PollInterval: time.Millisecond}, id); err != nil {
		t.Fatalf("StopBenchmarkRun: %v", err)
	}
}

func (f *benchmarkRunFixture) resume(t *testing.T, id string, budget ...float64) {
	t.Helper()
	var in BenchmarkResumeInput
	if len(budget) > 0 {
		in.BudgetUSD = &budget[0]
	}
	if _, err := f.s.ResumeBenchmarkRun(context.Background(), id, in); err != nil {
		t.Fatalf("ResumeBenchmarkRun: %v", err)
	}
}

func trialResults(r *BenchmarkRun) []BenchmarkTrialResult {
	var out []BenchmarkTrialResult
	for _, tr := range r.Trials {
		out = append(out, tr.Result)
	}
	return out
}

// AC-586b9b87・AC-e0093fea・AC-bc2e65e1・AC-45f59ade: どの側の周の排他でも、生きている間は次の試行を始めずに「サイクル待ち」に
// して heartbeat を更新し続ける。排他が無くなったら始める。待った時間は試行の時間に入らない。
func TestRunBenchmark_WaitsWhileACycleIsRunning(t *testing.T) {
	t.Parallel()
	for _, side := range []CycleSide{"", CycleSidePlan, CycleSideExec, CycleSideRetro} {
		t.Run("side="+string(side), func(t *testing.T) {
			t.Parallel()
			f, clock := newBenchmarkControlFixture(t)
			r := f.createRunnable(t, "ticket")
			cycle := f.beginCycle(t, side)
			wait := f.runInBackground(t, r.ID)
			waitForBenchmark(t, "waiting_cycle", func() bool { return f.get(t, r.ID).State == BenchmarkStateWaitingCycle })

			// 1 時間たっても、周の排他が生きていれば（heartbeat も進んでいる）待ち続ける。
			later := clock.now().Add(time.Hour)
			f.exec(t, `UPDATE lock SET heartbeat_at = ?`, formatTimestamp(later))
			clock.set(later)
			waitForBenchmark(t, "the heartbeat of the waiting run", func() bool { return f.get(t, r.ID).HeartbeatAt.Equal(later) })
			got := f.get(t, r.ID)
			if got.State != BenchmarkStateWaitingCycle || f.flows.startedCount() != 0 || got.Trials[0].StartedAt != nil || got.SpentUSD != 0 {
				t.Fatalf("state = %s, started = %d, trial = %+v, spent = %v", got.State, f.flows.startedCount(), got.Trials[0], got.SpentUSD)
			}

			f.endCycle(t, cycle)
			if err := wait(); err != nil {
				t.Fatal(err)
			}
			got = f.get(t, r.ID)
			if got.State != BenchmarkStateFinished || f.flows.startedCount() != 2 {
				t.Fatalf("state = %s, started = %d", got.State, f.flows.startedCount())
			}
			if d := got.Trials[0].DurationMS; d == nil || *d != 0 {
				t.Errorf("duration = %v ms, want 0 (the hour of waiting is not counted)", d)
			}
		})
	}
}

// 回収の時間より古い周の排他は、生きていないので待たない。
func TestRunBenchmark_DoesNotWaitForAStaleCycleLock(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	f.beginCycle(t, CycleSideExec)
	f.exec(t, `UPDATE lock SET heartbeat_at = ?`, formatTimestamp(f.now.Add(-defaultLockStaleAfter-time.Second)))
	if got := f.run(t, r.ID); got.State != BenchmarkStateFinished {
		t.Errorf("state = %s", got.State)
	}
	if n := countRows(t, f.s, `SELECT COUNT(*) FROM lock WHERE name = 'cycle_exec'`); n != 1 {
		t.Errorf("the benchmark changed the cycle lock: %d rows", n)
	}
}

// AC-17ef1c21: 試行が走っている間にサイクルが始まっても、その試行は最後まで回る。次の試行は待つ。
func TestRunBenchmark_ACycleThatStartsDoesNotStopTheRunningTrial(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	reads := 0
	var cycle *Cycle
	began := make(chan struct{})
	f.flows.script = func(int) ContractStatus {
		reads++
		if reads == 1 {
			cycle = f.beginCycle(t, CycleSideExec)
			close(began)
		}
		if reads < 5 {
			return runningTrialStatus(0.1)
		}
		return succeededTrialStatus()
	}
	wait := f.runInBackground(t, r.ID)
	<-began
	waitForBenchmark(t, "waiting_cycle", func() bool { return f.get(t, r.ID).State == BenchmarkStateWaitingCycle })
	got := f.get(t, r.ID)
	if got.Trials[0].Result != BenchmarkTrialPassed || len(f.flows.cancelledRuns()) != 0 || f.flows.startedCount() != 1 {
		t.Fatalf("trial = %s, cancelled = %v, started = %d", got.Trials[0].Result, f.flows.cancelledRuns(), f.flows.startedCount())
	}
	f.endCycle(t, cycle)
	if err := wait(); err != nil {
		t.Fatal(err)
	}
}

// AC-1b6f11b4: 1 試行の上限は、定義の limits.budget_usd と実行の残りの小さい方。絞ったときだけ指定を渡して、記録する。
func TestRunBenchmark_GivesEachTrialTheSmallerOfTheDefinitionBudgetAndTheRemainder(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		budget float64
		want   []string // 試行ごとの --budget-cap-usd（空は指定なし）
	}{
		"plenty left":                {200, []string{"", ""}},
		"exactly the definition's":   {41.75, []string{"", ""}},
		"less than the definition's": {30, []string{"30", "28.25"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkRunFixture(t)
			f.flows.budgetUSD = 40
			r := f.createWithBudget(t, tc.budget, "ticket")
			got := f.run(t, r.ID)
			if len(f.flows.started) != len(tc.want) {
				t.Fatalf("started = %d trials, want %d", len(f.flows.started), len(tc.want))
			}
			for i, in := range f.flows.started {
				value := ""
				if at := slices.Index(in.Command, "--budget-cap-usd"); at >= 0 {
					value = in.Command[at+1]
				}
				if value != tc.want[i] || got.Trials[i].BudgetNarrowed != (tc.want[i] != "") {
					t.Errorf("trial %d: cap = %q narrowed = %v, want %q", i+1, value, got.Trials[i].BudgetNarrowed, tc.want[i])
				}
			}
		})
	}
}

// AC-525b56f7・AC-7c0405ab・AC-48f2862e・AC-557dc481 とオーナーの決定 (1): 累計が上限ちょうどになったら走っている試行を止めて
// 取り消した試行にし、実行を「止めてある」（理由: 費用の上限）にして次を始めない。上限を上げて再開すると最初から回り、
// 取り消した試行の費用は累計に残り、成績の費用には入らない。
func TestRunBenchmark_StopsAtTheBudgetAndRunsTheCancelledTrialAgain(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createWithBudget(t, 3, "ticket")
	f.flows.script = func(int) ContractStatus { return runningTrialStatus(3) }
	got := f.run(t, r.ID)
	if got.State != BenchmarkStateStopped || got.StopReason != BenchmarkStopBudget || got.SpentUSD != 3 {
		t.Fatalf("state = %s %s, spent = %v", got.State, got.StopReason, got.SpentUSD)
	}
	if !slices.Equal(f.flows.canceled, []string{"run-1"}) || len(f.flows.started) != 1 || len(f.judge.inputs) != 0 {
		t.Errorf("cancelled = %v, started = %d, judged = %d", f.flows.canceled, len(f.flows.started), len(f.judge.inputs))
	}
	if want := []BenchmarkTrialResult{BenchmarkTrialCancelled, ""}; !slices.Equal(trialResults(got), want) {
		t.Fatalf("results = %v, want %v", trialResults(got), want)
	}

	f.flows.script = func(int) ContractStatus { return succeededTrialStatus() }
	f.resume(t, r.ID, 100)
	got = f.run(t, r.ID)
	if want := []BenchmarkTrialResult{BenchmarkTrialPassed, BenchmarkTrialPassed}; got.State != BenchmarkStateFinished || !slices.Equal(trialResults(got), want) {
		t.Fatalf("state = %s, results = %v", got.State, trialResults(got))
	}
	if got.SpentUSD != 3+2*1.75 || *got.Trials[0].CostUSD != 1.75 || len(got.Trials[0].Steps) != 2 {
		t.Errorf("spent = %v, trial 1 cost = %v, steps = %d", got.SpentUSD, *got.Trials[0].CostUSD, len(got.Trials[0].Steps))
	}
	results, err := f.s.BenchmarkResults(context.Background(), BenchmarkResultsOptions{RunID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	row := results.Tables[0].Rows[0]
	if row.Trials != 2 || row.Cost.Mean == nil || *row.Cost.Mean != 1.75 {
		t.Errorf("results = %d trials, mean cost %v, want 2 and 1.75", row.Trials, row.Cost.Mean)
	}
}

// 取り消した試行は、回し直すまで成績に数えず、その費用は累計にだけ入る。
func TestBenchmarkResults_DoNotCountTheCostOfACancelledTrial(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createWithBudget(t, 4, "ticket")
	f.flows.script = func(n int) ContractStatus {
		if n == 1 {
			return succeededTrialStatus()
		}
		return runningTrialStatus(9)
	}
	got := f.run(t, r.ID)
	results, err := f.s.BenchmarkResults(context.Background(), BenchmarkResultsOptions{RunID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	row := results.Tables[0].Rows[0]
	if got.SpentUSD != 1.75+9 || row.Trials != 1 || row.Cost.Mean == nil || *row.Cost.Mean != 1.75 {
		t.Errorf("spent = %v, counted = %d, mean = %v", got.SpentUSD, row.Trials, row.Cost.Mean)
	}
}

// 終わった試行の費用で上限に達したときは、その試行の結果は残し、次を始めない。残りの試行が無ければ「終わった」。
func TestRunBenchmark_AFinishedTrialThatReachesTheBudgetKeepsItsResult(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		budget  float64
		state   BenchmarkState
		started int
	}{
		"with a trial left": {1.75, BenchmarkStateStopped, 1},
		"on the last trial": {3.5, BenchmarkStateFinished, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkRunFixture(t)
			r := f.createWithBudget(t, tc.budget, "ticket")
			got := f.run(t, r.ID)
			if got.State != tc.state || len(f.flows.started) != tc.started || got.Trials[0].Result != BenchmarkTrialPassed {
				t.Errorf("state = %s, started = %d, trial 1 = %s", got.State, len(f.flows.started), got.Trials[0].Result)
			}
		})
	}
}

// AC-fa6ec573: 残りの額に絞った上限で予算の関門に来た試行は、未通過にせず取り消した試行にする。残りが足りないので、
// 実行は費用の上限で止める。
func TestRunBenchmark_ANarrowedTrialAtTheBudgetGateIsCancelled(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	f.flows.budgetUSD = 40
	r := f.createWithBudget(t, 10, "ticket")
	f.flows.script = func(int) ContractStatus { return budgetGateStatus() }
	got := f.run(t, r.ID)
	if first := got.Trials[0]; first.Result != BenchmarkTrialCancelled || !first.BudgetNarrowed {
		t.Errorf("trial = %s %q narrowed = %v", first.Result, first.Reason, first.BudgetNarrowed)
	}
	if got.State != BenchmarkStateStopped || got.StopReason != BenchmarkStopBudget || len(f.flows.started) != 1 {
		t.Errorf("state = %s %s, started = %d", got.State, got.StopReason, len(f.flows.started))
	}
}

// 定義の上限（絞っていない上限）で予算の関門に来た試行は、未通過（理由: 試行の費用の上限）で、次の試行へ進む。
func TestRunBenchmark_ATrialAtTheDefinitionBudgetGateFails(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	f.flows.budgetUSD = 40
	r := f.createWithBudget(t, 200, "ticket")
	f.flows.script = func(int) ContractStatus { return budgetGateStatus() }
	got := f.run(t, r.ID)
	for _, tr := range got.Trials {
		if tr.Result != BenchmarkTrialFailed || tr.BudgetNarrowed || tr.Reason != "試行の費用の上限（kind=answer, decider=parent）" {
			t.Errorf("trial = %s %q narrowed = %v", tr.Result, tr.Reason, tr.BudgetNarrowed)
		}
	}
	if got.State != BenchmarkStateFinished {
		t.Errorf("state = %s", got.State)
	}
}

// AC-779a35e9・AC-ed262008・AC-2c73f888・AC-9e700f8b・AC-6c22e258・AC-09237381: stop は走っているフローを取り消して
// 「止めてある」（理由: 手で止めた）にする。上限の指定なしで再開でき、終わった試行は回し直さず、取り消した試行は
// 題材のリポジトリを作り直して最初から回る。結果は題材 × 回 × フローに 1 つで、定義は始めた時点の写し。
func TestStopAndResumeBenchmarkRun(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	const before = "inputs: task_file,task_id,worktree\nbefore\n"
	f.writeFlowFile(t, "mine.yaml", before)
	r := f.createRunnable(t, "mine")
	var seen []string
	f.flows.onStart = func(in ContractLaunchInput) {
		data, err := os.ReadFile(filepath.Join(in.Workspace, ".flywheel", "flows", "mine.yaml"))
		if err != nil {
			t.Error(err)
		}
		seen = append(seen, string(data))
		// 前の回の作りかけが残っていれば、題材のリポジトリの中に目印がある。
		if _, err := os.Stat(filepath.Join(in.WorkDir, "left-over")); err == nil {
			t.Error("the repository of the trial was not created again")
		}
		if err := os.WriteFile(filepath.Join(in.WorkDir, "left-over"), nil, 0o644); err != nil {
			t.Error(err)
		}
	}
	// 1 つ目の試行は終わり、2 つ目は走り続ける。
	f.flows.script = func(n int) ContractStatus {
		if n == 1 {
			return succeededTrialStatus()
		}
		return runningTrialStatus(0.5)
	}
	wait := f.runInBackground(t, r.ID)
	waitForBenchmark(t, "the cost of the second trial", func() bool { return f.get(t, r.ID).SpentUSD == 2.25 })
	f.stopRun(t, r.ID)

	// stop が返った時点で、フローは取り消されている。
	if got := f.flows.cancelledRuns(); !slices.Equal(got, []string{"run-2"}) {
		t.Fatalf("cancelled = %v, want [run-2]", got)
	}
	if err := wait(); err != nil {
		t.Fatal(err)
	}
	got := f.get(t, r.ID)
	if got.State != BenchmarkStateStopped || got.StopReason != BenchmarkStopManual {
		t.Fatalf("state = %s %s", got.State, got.StopReason)
	}
	if want := []BenchmarkTrialResult{BenchmarkTrialPassed, BenchmarkTrialCancelled}; !slices.Equal(trialResults(got), want) {
		t.Fatalf("results = %v, want %v", trialResults(got), want)
	}
	firstEnded := *got.Trials[0].EndedAt

	f.writeFlowFile(t, "mine.yaml", "inputs: task_file,task_id,worktree\nBROKEN\n")
	f.flows.setScript(func(int) ContractStatus { return succeededTrialStatus() })
	f.resume(t, r.ID)
	if resumed := f.get(t, r.ID); resumed.State != BenchmarkStateRunning || resumed.StopReason != "" || resumed.BudgetUSD != 200 {
		t.Fatalf("resumed = %s %q %v", resumed.State, resumed.StopReason, resumed.BudgetUSD)
	}
	got = f.run(t, r.ID)
	if len(f.flows.started) != 3 || len(f.repos.specs) != 3 || f.repos.specs[2].Dir != f.repos.specs[1].Dir {
		t.Fatalf("started = %d, repositories = %+v", len(f.flows.started), f.repos.specs)
	}
	if want := []BenchmarkTrialResult{BenchmarkTrialPassed, BenchmarkTrialPassed}; got.State != BenchmarkStateFinished || !slices.Equal(trialResults(got), want) {
		t.Fatalf("state = %s, results = %v", got.State, trialResults(got))
	}
	if !got.Trials[0].EndedAt.Equal(firstEnded) {
		t.Error("the finished trial was run again")
	}
	if second := got.Trials[1]; second.Reason != "" || *second.CostUSD != 1.75 || len(second.Steps) != 2 || got.SpentUSD != 1.75+0.5+1.75 {
		t.Errorf("second trial = %q %v, %d steps; spent = %v", second.Reason, *second.CostUSD, len(second.Steps), got.SpentUSD)
	}
	if !slices.Equal(seen, []string{before, before, before}) {
		t.Errorf("definitions seen by the flow = %q", seen)
	}
}

// サイクルを待っている実行も止められる。
func TestStopBenchmarkRun_WhileWaitingForACycle(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	f.beginCycle(t, CycleSideExec)
	wait := f.runInBackground(t, r.ID)
	waitForBenchmark(t, "waiting_cycle", func() bool { return f.get(t, r.ID).State == BenchmarkStateWaitingCycle })
	f.stopRun(t, r.ID)
	if err := wait(); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, r.ID); got.State != BenchmarkStateStopped || got.StopReason != BenchmarkStopManual || f.flows.startedCount() != 0 {
		t.Errorf("state = %s %s, started = %d", got.State, got.StopReason, f.flows.startedCount())
	}
}

func TestStopBenchmarkRun_RefusesFinishedAndBudgetStoppedRuns(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	deps := BenchmarkStopDeps{Flows: f.flows, PollInterval: time.Millisecond}
	for _, set := range []string{`state = 'finished'`, `state = 'stopped', stop_reason = 'budget'`} {
		f.exec(t, `UPDATE benchmark_run SET `+set)
		before := f.get(t, r.ID)
		if err := f.s.StopBenchmarkRun(context.Background(), deps, r.ID); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: StopBenchmarkRun = %v", set, err)
		}
		if after := f.get(t, r.ID); after.State != before.State || after.StopReason != before.StopReason {
			t.Errorf("%s: changed to %s %s", set, after.State, after.StopReason)
		}
	}
	if err := f.s.StopBenchmarkRun(context.Background(), deps, "BM-99"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown run: %v", err)
	}
}

// leaveTrialOpen は、試行 1 を回している途中でプロセスが落ちた形を作る（フロー run-0 は走ったまま）。
func (f *benchmarkRunFixture) leaveTrialOpen(t *testing.T, r *BenchmarkRun) {
	t.Helper()
	runID, _ := parseBenchmarkRunID(r.ID)
	dir := filepath.Join(f.s.benchmarkPlace(runID), "trials", strconv.Itoa(1))
	if err := os.MkdirAll(filepath.Join(dir, "repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, benchmarkFlowRunIDFile), []byte("run-0"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		return startBenchmarkTrial(context.Background(), tx, runID, 1, false, f.s.currentTime())
	}); err != nil {
		t.Fatal(err)
	}
}

// AC-d0076fa5・AC-3a948940・AC-9e700f8b・AC-6c22e258: 回すプロセスが居なくなった実行は「中断」と読め、resume で続きから回る。
// 走ったまま残ったフローは取り消してその費用を累計に足し、途中で切れた試行は最初から回る。
func TestResumeBenchmarkRun_AnInterruptedRunContinues(t *testing.T) {
	t.Parallel()
	for _, state := range []BenchmarkState{BenchmarkStateRunning, BenchmarkStateWaitingCycle} {
		t.Run(string(state), func(t *testing.T) {
			t.Parallel()
			f, clock := newBenchmarkControlFixture(t)
			r := f.createRunnable(t, "ticket")
			f.leaveTrialOpen(t, r)
			f.exec(t, `UPDATE benchmark_run SET state = ?`, string(state))
			clock.set(clock.now().Add(defaultLockStaleAfter + time.Millisecond))
			if got := f.get(t, r.ID); got.State != BenchmarkStateInterrupted {
				t.Fatalf("state = %s, want interrupted", got.State)
			}
			f.resume(t, r.ID)
			f.flows.script = func(n int) ContractStatus {
				if n == 0 { // 残っていたフロー
					return runningTrialStatus(0.75)
				}
				return succeededTrialStatus()
			}
			got := f.run(t, r.ID)
			if !slices.Equal(f.flows.canceled, []string{"run-0"}) || len(f.flows.started) != 2 {
				t.Errorf("cancelled = %v, started = %d", f.flows.canceled, len(f.flows.started))
			}
			if got.State != BenchmarkStateFinished || got.Trials[0].Result != BenchmarkTrialPassed || *got.Trials[0].CostUSD != 1.75 {
				t.Errorf("state = %s, trial 1 = %+v", got.State, got.Trials[0])
			}
			if got.SpentUSD != 0.75+2*1.75 {
				t.Errorf("spent = %v, want 4.25", got.SpentUSD)
			}
		})
	}
}

// 回すプロセスがいない実行を stop すると、残ったフローをここで取り消す。
func TestStopBenchmarkRun_CancelsTheFlowLeftByADeadRunner(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	f.leaveTrialOpen(t, r)
	f.flows.script = func(int) ContractStatus { return runningTrialStatus(0.75) }
	f.stopRun(t, r.ID)
	got := f.get(t, r.ID)
	if !slices.Equal(f.flows.canceled, []string{"run-0"}) || got.State != BenchmarkStateStopped || got.StopReason != BenchmarkStopManual {
		t.Errorf("cancelled = %v, state = %s %s", f.flows.canceled, got.State, got.StopReason)
	}
	if got.Trials[0].Result != BenchmarkTrialCancelled || got.SpentUSD != 0.75 {
		t.Errorf("trial = %s, spent = %v", got.Trials[0].Result, got.SpentUSD)
	}
}

// AC-3ffb2fb9: 別の実行が「実行中」か「サイクル待ち」なら resume を拒む。heartbeat が新しい実行そのものも引き継がない。
func TestResumeBenchmarkRun_RefusedWhileARunOccupiesTheSlot(t *testing.T) {
	t.Parallel()
	for _, state := range []BenchmarkState{BenchmarkStateRunning, BenchmarkStateWaitingCycle} {
		t.Run(string(state), func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkRunFixture(t)
			first := f.createRunnable(t, "ticket")
			f.exec(t, `UPDATE benchmark_run SET state = 'stopped', stop_reason = 'manual'`)
			second := f.createRunnable(t, "ticket")
			f.exec(t, `UPDATE benchmark_run SET state = ? WHERE id = 2`, string(state))

			if _, err := f.s.ResumeBenchmarkRun(context.Background(), first.ID, BenchmarkResumeInput{}); !errors.Is(err, ErrBenchmarkSlotTaken) {
				t.Errorf("resume while another run is %s = %v", state, err)
			}
			if _, err := f.s.ResumeBenchmarkRun(context.Background(), second.ID, BenchmarkResumeInput{}); !errors.Is(err, ErrValidation) {
				t.Errorf("resume of the live run itself = %v", err)
			}
			if got := f.get(t, first.ID); got.State != BenchmarkStateStopped {
				t.Errorf("first = %s", got.State)
			}
			if len(f.flows.started) != 0 {
				t.Errorf("started = %d", len(f.flows.started))
			}
		})
	}
}

// 回すプロセスがまだ残っている実行は、状態が「止めてある」でも引き継がない。
func TestResumeBenchmarkRun_RefusedWhileTheRunnerIsAlive(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	f.exec(t, `UPDATE benchmark_run SET state = 'stopped', stop_reason = 'manual'`)
	_, unlock, err := f.s.lockBenchmarkRunner(1)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := f.s.ResumeBenchmarkRun(context.Background(), r.ID, BenchmarkResumeInput{}); !errors.Is(err, ErrValidation) {
		t.Errorf("resume = %v", err)
	}
	if got := f.get(t, r.ID); got.State != BenchmarkStateStopped {
		t.Errorf("state = %s", got.State)
	}
}

// AC-5282ef18・AC-1c2f84b3 とオーナーの決定 (2): 累計より大きい額は上限になる。累計以下は上限を変えずに拒む。費用の上限で
// 止めてある実行は、額が無ければ拒む。
func TestResumeBenchmarkRun_Budget(t *testing.T) {
	t.Parallel()
	usd := func(v float64) *float64 { return &v }
	for name, tc := range map[string]struct {
		reason     BenchmarkStopReason
		budget     *float64
		wantErr    error
		wantBudget float64
	}{
		"above the spent amount":             {BenchmarkStopBudget, usd(12.5), nil, 12.5},
		"equal to the spent amount":          {BenchmarkStopBudget, usd(10), ErrBenchmarkBudgetNotAboveSpent, 10},
		"below the spent amount":             {BenchmarkStopManual, usd(9), ErrBenchmarkBudgetNotAboveSpent, 10},
		"stopped by the budget, no amount":   {BenchmarkStopBudget, nil, ErrBenchmarkBudgetRequired, 10},
		"stopped by hand, no amount":         {BenchmarkStopManual, nil, nil, 10},
		"stopped by hand, with a new amount": {BenchmarkStopManual, usd(50), nil, 50},
		"not a positive amount":              {BenchmarkStopManual, usd(-1), ErrValidation, 10},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkRunFixture(t)
			r := f.createWithBudget(t, 10, "ticket")
			f.exec(t, `UPDATE benchmark_run SET state = 'stopped', stop_reason = ?, spent_usd = 10000000`, string(tc.reason))
			_, err := f.s.ResumeBenchmarkRun(context.Background(), r.ID, BenchmarkResumeInput{BudgetUSD: tc.budget})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ResumeBenchmarkRun = %v, want %v", err, tc.wantErr)
			}
			got := f.get(t, r.ID)
			wantState := BenchmarkStateRunning
			if tc.wantErr != nil {
				wantState = BenchmarkStateStopped
			}
			if got.State != wantState || got.BudgetUSD != tc.wantBudget {
				t.Errorf("state = %s, budget = %v, want %s %v", got.State, got.BudgetUSD, wantState, tc.wantBudget)
			}
		})
	}
}

// 回し直しを始めた直後にプロセスが落ちても、前の回のフローの識別は残っていないので、前の回の費用を 2 回数えない。
func TestRunBenchmark_ForgetsTheFlowOfTheLastAttemptBeforeStartingAgain(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	f.leaveTrialOpen(t, r)
	f.exec(t, `UPDATE benchmark_trial SET result = 'cancelled' WHERE seq = 1`)
	runID, _ := parseBenchmarkRunID(r.ID)
	record := filepath.Join(f.s.benchmarkPlace(runID), "trials", "1", benchmarkFlowRunIDFile)
	// 試行を始めた記録（周の排他の確かめと同じ書き込み）の時点を、周の排他で止めて見る。
	cycle := f.beginCycle(t, CycleSideExec)
	wait := f.runInBackground(t, r.ID)
	waitForBenchmark(t, "waiting_cycle", func() bool { return f.get(t, r.ID).State == BenchmarkStateWaitingCycle })
	if _, err := os.Stat(record); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the flow of the last attempt is still recorded: %v", err)
	}
	f.endCycle(t, cycle)
	if err := wait(); err != nil {
		t.Fatal(err)
	}
}

// 上限を絞った試行でも、ステップ自身の上限の関門は、絞らなくても当たるので未通過にする。
func TestRunBenchmark_ANarrowedTrialAtAStepLimitGateFails(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	f.flows.budgetUSD = 40
	r := f.createWithBudget(t, 30, "ticket")
	f.flows.script = func(int) ContractStatus {
		st := budgetGateStatus()
		st.RequestedAction.Budget.StepCapped = true
		return st
	}
	got := f.run(t, r.ID)
	for _, tr := range got.Trials {
		if tr.Result != BenchmarkTrialFailed || !tr.BudgetNarrowed || tr.Reason != "試行の費用の上限（kind=answer, decider=parent）" {
			t.Errorf("trial = %s %q narrowed = %v", tr.Result, tr.Reason, tr.BudgetNarrowed)
		}
	}
	if got.State != BenchmarkStateFinished {
		t.Errorf("state = %s", got.State)
	}
}

// stop は、走っているフローが終わったことを確かめるまで「止めてある」にしない（枠を空けない）。
func TestStopBenchmarkRun_HoldsTheSlotUntilTheFlowHasEnded(t *testing.T) {
	t.Parallel()
	for name, ends := range map[string]bool{"the flow ends": true, "the flow cannot be cancelled": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkRunFixture(t)
			r := f.createRunnable(t, "ticket")
			f.leaveTrialOpen(t, r)
			f.flows.script = func(int) ContractStatus { return runningTrialStatus(0.5) }
			var during []BenchmarkState
			f.flows.onCancel = func(st ContractStatus) ContractStatus {
				during = append(during, f.get(t, r.ID).State)
				if ends {
					st.State = ContractStateCancelled
				}
				return st
			}
			err := f.s.StopBenchmarkRun(context.Background(), BenchmarkStopDeps{Flows: f.flows, PollInterval: time.Millisecond}, r.ID)
			if (err == nil) != ends {
				t.Fatalf("StopBenchmarkRun = %v", err)
			}
			if len(during) == 0 || during[0] != BenchmarkStateRunning {
				t.Errorf("state while cancelling = %v, want running", during)
			}
			got := f.get(t, r.ID)
			want, reason := BenchmarkStateStopped, BenchmarkStopManual
			if !ends {
				want, reason = BenchmarkStateRunning, ""
			}
			if got.State != want || got.StopReason != reason {
				t.Errorf("state = %s %q, want %s %q", got.State, got.StopReason, want, reason)
			}
			if _, err := f.create("default", "ticket"); errors.Is(err, ErrBenchmarkSlotTaken) == ends {
				t.Errorf("create after stop = %v", err)
			}
		})
	}
}

// フローを始めた後、識別を書く前にプロセスが落ちても、始める前の一覧に無いフローの実行を取り消して費用を数える。
// 前からあった実行には触れない。
func TestResumeBenchmarkRun_CancelsAFlowWhoseIDWasNeverRecorded(t *testing.T) {
	t.Parallel()
	f, clock := newBenchmarkControlFixture(t)
	r := f.createRunnable(t, "ticket")
	f.leaveTrialOpen(t, r)
	runID, _ := parseBenchmarkRunID(r.ID)
	place := f.s.benchmarkPlace(runID)
	dir := filepath.Join(place, "trials", "1")
	if err := os.Remove(filepath.Join(dir, benchmarkFlowRunIDFile)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"older", "run-0"} {
		if err := os.MkdirAll(filepath.Join(place, ".flywheel", "flow", "runs", id), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, benchmarkFlowRunsBeforeFile), []byte(`["older"]`), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.set(clock.now().Add(defaultLockStaleAfter + time.Millisecond))
	f.resume(t, r.ID)
	f.flows.script = func(n int) ContractStatus {
		if n == 0 {
			return runningTrialStatus(0.75)
		}
		return succeededTrialStatus()
	}
	got := f.run(t, r.ID)
	if !slices.Equal(f.flows.canceled, []string{"run-0"}) || got.SpentUSD != 0.75+2*1.75 {
		t.Errorf("cancelled = %v, spent = %v, want [run-0] and 4.25", f.flows.canceled, got.SpentUSD)
	}
}

// 回し手が止まっている間（heartbeat が古い間）に別の実行が始まったら、戻ってきた回し手は次の試行を始めず、枠も取り返さない。
func TestRunBenchmark_ASuspendedRunnerDoesNotTakeTheSlotBack(t *testing.T) {
	t.Parallel()
	f, clock := newBenchmarkControlFixture(t)
	first := f.createRunnable(t, "ticket")
	var second *BenchmarkRun
	f.judge.judge = func(BenchmarkJudgeInput) (BenchmarkVerdict, error) {
		clock.set(clock.now().Add(defaultLockStaleAfter + time.Second))
		second = f.createRunnable(t, "ticket")
		return BenchmarkVerdict{Passed: true}, nil
	}
	err := f.s.RunBenchmark(context.Background(), f.deps(), first.ID)
	if !errors.Is(err, ErrBenchmarkSlotTaken) || len(f.flows.started) != 1 {
		t.Fatalf("RunBenchmark = %v, started = %d", err, len(f.flows.started))
	}
	runID, _ := parseBenchmarkRunID(first.ID)
	if err := f.s.heartbeatBenchmarkRun(context.Background(), runID); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, first.ID); got.State != BenchmarkStateInterrupted || got.Trials[0].Result != BenchmarkTrialPassed {
		t.Errorf("first = %s, trial 1 = %s", got.State, got.Trials[0].Result)
	}
	if got := f.get(t, second.ID); got.State != BenchmarkStateRunning {
		t.Errorf("second = %s", got.State)
	}
}

// システムの定義は写さないので、始めた時点とハッシュが違えば回さない。終わった試行だけのフローは問わない。
func TestRunBenchmark_RefusesADefinitionThatChangedSinceTheStart(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	f.exec(t, `UPDATE benchmark_trial SET definition_sha256 = ?`, hashOf([]byte("the definition at the start")))
	err := f.s.RunBenchmark(context.Background(), f.deps(), r.ID)
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "changed since") || len(f.flows.started) != 0 {
		t.Errorf("RunBenchmark = %v, started = %d", err, len(f.flows.started))
	}
}
