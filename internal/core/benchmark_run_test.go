package core

// docs/features/benchmark.md の、試行を 1 つずつ順に回す規則。実ストアで確かめる。
// 差し替えるのは、フローのコマンド・題材のリポジトリ・判定の 3 つの口。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// fakeBenchmarkFlows はフローのコマンドの差し替え。start は run-<n> を running で返し、status は script(n) の状態を返す。
type fakeBenchmarkFlows struct {
	*fakeFlowCheck
	mu       sync.Mutex
	script   func(n int) ContractStatus
	onStart  func(in ContractLaunchInput)
	started  []ContractLaunchInput
	canceled []string
	onCancel func(st ContractStatus) ContractStatus // nil でなければ、取り消した後の状態を置き換える
}

func (f *fakeBenchmarkFlows) out(st ContractStatus, n int) ContractLaunchOutput {
	st.RunID = fmt.Sprintf("run-%d", n)
	return ContractLaunchOutput{Result: RunResultSucceeded, Status: &st}
}

func (f *fakeBenchmarkFlows) Start(_ context.Context, in ContractLaunchInput) (ContractLaunchOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, in)
	if f.onStart != nil {
		f.onStart(in)
	}
	return f.out(ContractStatus{State: ContractStateRunning}, len(f.started)), nil
}

func (f *fakeBenchmarkFlows) Status(_ context.Context, _ ContractLaunchInput) (ContractLaunchOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.out(f.script(len(f.started)), len(f.started)), nil
}

func (f *fakeBenchmarkFlows) Cancel(_ context.Context, in ContractLaunchInput) (ContractLaunchOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, in.Command[len(in.Command)-1])
	st := f.script(len(f.started))
	if f.onCancel != nil {
		return f.out(f.onCancel(st), len(f.started)), nil
	}
	st.State, st.RequestedAction = ContractStateCancelled, nil
	return f.out(st, len(f.started)), nil
}

func (f *fakeBenchmarkFlows) Resume(context.Context, ContractLaunchInput) (ContractLaunchOutput, error) {
	return ContractLaunchOutput{}, errors.New("a benchmark never resumes a flow")
}

type fakeBenchmarkRepos struct{ specs []BenchmarkRepoSpec }

func (r *fakeBenchmarkRepos) CreateBenchmarkRepo(_ context.Context, spec BenchmarkRepoSpec) error {
	r.specs = append(r.specs, spec)
	return os.MkdirAll(spec.Dir, 0o755)
}

func (r *fakeBenchmarkRepos) HeadCommit(context.Context, string) (string, error) {
	return "head-sha", nil
}

type fakeBenchmarkJudge struct {
	inputs []BenchmarkJudgeInput
	judge  func(in BenchmarkJudgeInput) (BenchmarkVerdict, error)
}

func (j *fakeBenchmarkJudge) Judge(_ context.Context, in BenchmarkJudgeInput) (BenchmarkVerdict, error) {
	j.inputs = append(j.inputs, in)
	if j.judge != nil {
		return j.judge(in)
	}
	return BenchmarkVerdict{Passed: true}, nil
}

const hiddenTestMarker = "HIDDEN-JUDGE-TEST-7f3a"

func runnableBenchmarkSets() testBenchmarkSets {
	c := func(id string) BenchmarkCase {
		return BenchmarkCase{ID: id, Repo: "/src/" + id, BaseCommit: "base-" + id, Prompt: "fix " + id + "\n",
			Tests: []BenchmarkFile{{Path: "judge_test.txt", Content: []byte(hiddenTestMarker)}}}
	}
	return testBenchmarkSets{"default": {Name: "default", Version: "test-1", Repeats: 1, Cases: []BenchmarkCase{c("case-a"), c("case-b")}}}
}

type benchmarkRunFixture struct {
	*benchmarkFixture
	flows *fakeBenchmarkFlows
	repos *fakeBenchmarkRepos
	judge *fakeBenchmarkJudge
}

func succeededTrialStatus() ContractStatus {
	cost1, cost2 := 0.25, 1.5
	model := "opus"
	return ContractStatus{
		State: ContractStateSucceeded,
		Steps: []ContractStep{
			{Seq: 1, Step: "analyze", Kind: "llm", Attempt: 1, State: "finished", StartedAt: "2026-12-11T00:00:00Z", CostUSD: &cost1, Model: &model, ModelsUsed: []string{"model-analyze"}},
			{Seq: 2, Step: "implement", Kind: "llm", Attempt: 1, State: "finished", StartedAt: "2026-12-11T00:01:00Z", CostUSD: &cost2, ModelsUsed: []string{"model-implement"}},
		},
		RunConditions: &ContractRunConditions{Models: map[string]string{"main": "opus"}, Efforts: map[string]string{"main": "xhigh"}, PluginVersion: "5.3.0", ReworkCount: 2},
	}
}

func newBenchmarkRunFixture(t *testing.T) *benchmarkRunFixture {
	t.Helper()
	base := newBenchmarkFixture(t)
	return &benchmarkRunFixture{
		benchmarkFixture: base,
		flows:            &fakeBenchmarkFlows{fakeFlowCheck: base.flows, script: func(int) ContractStatus { return succeededTrialStatus() }},
		repos:            &fakeBenchmarkRepos{},
		judge:            &fakeBenchmarkJudge{},
	}
}

func (f *benchmarkRunFixture) deps() BenchmarkRunDeps {
	return BenchmarkRunDeps{Sets: runnableBenchmarkSets(), Flows: f.flows, Repos: f.repos, Judge: f.judge, PollInterval: time.Millisecond}
}

func (f *benchmarkRunFixture) createRunnable(t *testing.T, flows ...string) *BenchmarkRun {
	t.Helper()
	r, err := f.s.CreateBenchmarkRun(context.Background(), runnableBenchmarkSets(), f.flows,
		CreateBenchmarkRunInput{Flows: flows, SetName: "default", BudgetUSD: 200})
	if err != nil {
		t.Fatalf("CreateBenchmarkRun: %v", err)
	}
	return r
}

func (f *benchmarkRunFixture) run(t *testing.T, id string) *BenchmarkRun {
	t.Helper()
	if err := f.s.RunBenchmark(context.Background(), f.deps(), id); err != nil {
		t.Fatalf("RunBenchmark: %v", err)
	}
	r, err := f.s.GetBenchmarkRun(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// AC-1485ee8a・AC-bbada700・AC-64fb27c1・AC-600ff898・AC-5d643f4a: 試行を回す順に回し、条件・ステップ・費用を残して終わる。
func TestRunBenchmark_RunsEveryTrialAndRecordsItsConditions(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	created := f.createRunnable(t, "ticket", "ticket-light")
	r := f.run(t, created.ID)

	if r.State != BenchmarkStateFinished || r.SpentUSD != 4*1.75 {
		t.Errorf("state = %s, spent = %v, want finished and 7", r.State, r.SpentUSD)
	}
	var delegated []string
	for _, in := range f.flows.started {
		delegated = append(delegated, in.Command[slices.Index(in.Command, "--delegated-run")+1]+" "+in.Command[3])
	}
	if want := []string{"BM-1/1 ticket", "BM-1/2 ticket-light", "BM-1/3 ticket", "BM-1/4 ticket-light"}; !slices.Equal(delegated, want) {
		t.Errorf("started = %v, want %v", delegated, want)
	}
	for i, tr := range r.Trials {
		if tr.Result != BenchmarkTrialPassed || tr.CostUSD == nil || *tr.CostUSD != 1.75 || tr.DurationMS == nil || tr.ReworkCount == nil || *tr.ReworkCount != 2 {
			t.Errorf("trial %d = %+v", i+1, tr)
		}
		if tr.Flow != created.Trials[i].Flow || tr.DefinitionSource != "builtin" || tr.DefinitionSHA256 != created.Trials[i].DefinitionSHA256 {
			t.Errorf("trial %d: flow and definition = %s %s %s", i+1, tr.Flow, tr.DefinitionSource, tr.DefinitionSHA256)
		}
		if tr.Models["main"] != "opus" || tr.Efforts["main"] != "xhigh" || tr.PluginVersion != "5.3.0" || tr.FlywheelVersion != buildFlywheelVersion() {
			t.Errorf("trial %d: conditions = %v %v %q %q", i+1, tr.Models, tr.Efforts, tr.PluginVersion, tr.FlywheelVersion)
		}
		if tr.SetName != "default" || tr.SetVersion != "test-1" || tr.Repeat != 1 {
			t.Errorf("trial %d: set = %s %s repeat %d", i+1, tr.SetName, tr.SetVersion, tr.Repeat)
		}
		if len(tr.Steps) != 2 || !slices.Equal(tr.Steps[1].ModelsUsed, []string{"model-implement"}) || tr.Steps[0].Model == nil || *tr.Steps[0].Model != "opus" {
			t.Errorf("trial %d: steps = %+v", i+1, tr.Steps)
		}
	}
}

// AC-12027b70・AC-629242df: 題材のリポジトリは評価の場所の下に起点のコミットで作り、フローは評価の場所を --workspace にして、
// uses_integration=false と、pull-request の前で止める指定で始める。宣言していない入力は渡さない。
func TestRunBenchmark_StartsTheFlowInTheIsolatedPlace(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	f.run(t, r.ID)

	place := filepath.Join(f.ws, ".flywheel", "benchmark", r.ID)
	spec := f.repos.specs[0]
	if spec.Dir != filepath.Join(place, "trials", "1", "repo") || spec.Source != "/src/case-a" || spec.Commit != "base-case-a" || spec.WorkBranch == spec.BaseBranch {
		t.Errorf("repo spec = %+v", spec)
	}
	in := f.flows.started[0]
	args := strings.Join(in.Command, " ")
	taskFile := filepath.Join(place, "trials", "1", "task.md")
	for _, want := range []string{"flow start ticket --workspace " + place, "--stop-before-pull-request", "--input uses_integration=false",
		"--input worktree=" + spec.Dir, "--input task_file=" + taskFile, "--input task_id=T-1"} {
		if !strings.Contains(args, want) {
			t.Errorf("start command %q does not contain %q", args, want)
		}
	}
	if strings.Contains(args, "base=") { // ticket の差し替えの定義は base を宣言していない
		t.Errorf("an undeclared input was passed: %q", args)
	}
	if in.WorkDir != spec.Dir {
		t.Errorf("work dir = %q, want %q", in.WorkDir, spec.Dir)
	}
	if got, err := os.ReadFile(taskFile); err != nil || string(got) != "fix case-a\n" {
		t.Errorf("task file = %q, %v", got, err)
	}
}

// AC-61bc7e77・AC-5bddca03: 判定の試験の中身は、フローを始める時も判定の時も、評価の場所（作業ツリー・タスクの文面を含む）に無い。
func TestRunBenchmark_JudgeTestsAreNeverWrittenBeforeTheJudge(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	checks := 0
	assertHidden := func() {
		checks++
		err := filepath.WalkDir(filepath.Join(f.ws, ".flywheel"), func(p string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(p)
			if err == nil && bytes.Contains(data, []byte(hiddenTestMarker)) {
				t.Errorf("%s contains the judge test", p)
			}
			return err
		})
		if err != nil {
			t.Error(err)
		}
	}
	f.flows.onStart = func(ContractLaunchInput) { assertHidden() }
	f.judge.judge = func(in BenchmarkJudgeInput) (BenchmarkVerdict, error) {
		assertHidden()
		if len(in.Case.Tests) != 1 || in.Commit != "head-sha" {
			t.Errorf("judge input = %+v", in)
		}
		return BenchmarkVerdict{Reason: "tests failed"}, nil
	}
	got := f.run(t, r.ID)
	if checks != 4 {
		t.Errorf("checked %d times, want 4", checks)
	}
	if got.Trials[0].Result != BenchmarkTrialFailed || got.Trials[0].Reason != "tests failed" {
		t.Errorf("trial = %s %q", got.Trials[0].Result, got.Trials[0].Reason)
	}
}

// AC-e0e6447d・AC-4f4cf08f・AC-6975a453: 答えを求めて待つ状態になったら、待たずに取り消して未通過にし、次の試行へ進む。
func TestRunBenchmark_AWaitingFlowIsCancelledAndFailsTheTrial(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		action ContractRequestedAction
		want   string
	}{
		"design deviation": {ContractRequestedAction{Kind: "answer", Decider: "parent"}, "答えを待つ所に来た（kind=answer, decider=parent）"},
		"input by a human": {ContractRequestedAction{Kind: "approve", Decider: "human", ResolvableBy: "terminal"}, "答えを待つ所に来た（kind=approve, decider=human）"},
		"observe":          {ContractRequestedAction{Kind: "observe", Decider: "parent"}, "答えを待つ所に来た（kind=observe, decider=parent）"},
		"budget":           {ContractRequestedAction{Kind: "answer", Decider: "parent", Budget: &ContractBudgetStop{Step: "implement"}}, "試行の費用の上限（kind=answer, decider=parent）"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkRunFixture(t)
			r := f.createRunnable(t, "ticket")
			f.flows.script = func(n int) ContractStatus {
				st := succeededTrialStatus()
				if n == 1 {
					st.State, st.RequestedAction = ContractStateWaiting, &tc.action
				}
				return st
			}
			got := f.run(t, r.ID)
			if first := got.Trials[0]; first.Result != BenchmarkTrialFailed || first.Reason != tc.want || first.CostUSD == nil || *first.CostUSD != 1.75 {
				t.Errorf("first trial = %s %q %v", first.Result, first.Reason, first.CostUSD)
			}
			if !slices.Equal(f.flows.canceled, []string{"run-1"}) {
				t.Errorf("cancelled = %v, want [run-1]", f.flows.canceled)
			}
			if got.Trials[1].Result != BenchmarkTrialPassed || len(f.judge.inputs) != 1 {
				t.Errorf("second trial = %s, judged %d times", got.Trials[1].Result, len(f.judge.inputs))
			}
		})
	}
}

// AC-ab54c07f: フローが失敗で止まった試行は、判定を走らせずに未通過にし、止まった理由を残す。
func TestRunBenchmark_AFailedFlowIsNotJudged(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	f.flows.script = func(int) ContractStatus {
		return ContractStatus{State: ContractStateFailed, Steps: []ContractStep{}, Summary: "failed: quality_gate"}
	}
	got := f.run(t, r.ID)
	for _, tr := range got.Trials {
		if tr.Result != BenchmarkTrialFailed || !strings.Contains(tr.Reason, "failed: quality_gate") {
			t.Errorf("trial = %s %q", tr.Result, tr.Reason)
		}
	}
	if len(f.judge.inputs) != 0 || len(f.flows.canceled) != 0 {
		t.Errorf("judged %d times, cancelled %v", len(f.judge.inputs), f.flows.canceled)
	}
}

// AC-c2142270: 実行を作った後でワークスペースの定義を書き換えても、写しの定義で回る。
func TestRunBenchmark_UsesTheDefinitionCopiedAtTheStart(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	const before = "inputs: task_file,task_id,worktree\nbefore\n"
	f.writeFlowFile(t, "mine.yaml", before)
	r := f.createRunnable(t, "mine")
	f.writeFlowFile(t, "mine.yaml", "inputs: task_file,task_id,worktree\nBROKEN\n")
	var seen []string
	f.flows.onStart = func(in ContractLaunchInput) {
		data, err := os.ReadFile(filepath.Join(in.Workspace, ".flywheel", "flows", "mine.yaml"))
		if err != nil {
			t.Error(err)
		}
		seen = append(seen, string(data))
	}
	got := f.run(t, r.ID)
	if !slices.Equal(seen, []string{before, before}) {
		t.Errorf("definitions seen by the flow = %q", seen)
	}
	if got.Trials[1].DefinitionSHA256 != r.Trials[1].DefinitionSHA256 {
		t.Errorf("the recorded hash changed")
	}
}

// 取り消されたら、走っているフローを取り消し、その試行の結果は残さない。status は、その試行を「いま回している」と読む。
func TestRunBenchmark_CancelledContextCancelsTheFlowAndLeavesTheTrialOpen(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.flows.script = func(int) ContractStatus {
		cancel()
		return ContractStatus{State: ContractStateRunning}
	}
	if err := f.s.RunBenchmark(ctx, f.deps(), r.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	got, err := f.s.GetBenchmarkRun(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.flows.canceled, []string{"run-1"}) || got.Trials[0].Result != "" || got.State != BenchmarkStateRunning {
		t.Errorf("cancelled %v, trial %q, state %s", f.flows.canceled, got.Trials[0].Result, got.State)
	}
	if c := got.CurrentTrial(); c == nil || c.CaseID != "case-a" {
		t.Errorf("current trial = %+v", c)
	}
	if p := got.FlowProgress(); len(p) != 1 || p[0] != (BenchmarkFlowProgress{Flow: "ticket", Finished: 0, Total: 2}) {
		t.Errorf("progress = %+v", p)
	}
}

// 回している間は heartbeat を更新する。判定の口は、heartbeat が進むのを見るまで返らない。
func TestRunBenchmark_KeepsTheHeartbeatWhileRunning(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	r := f.createRunnable(t, "ticket")
	var mu sync.Mutex
	now := f.now
	f.s.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(time.Second)
		return now
	}
	f.s.lockHeartbeatInterval = time.Millisecond
	f.judge.judge = func(BenchmarkJudgeInput) (BenchmarkVerdict, error) {
		first, err := f.s.GetBenchmarkRun(context.Background(), r.ID)
		for err == nil {
			var next *BenchmarkRun
			if next, err = f.s.GetBenchmarkRun(context.Background(), r.ID); err == nil && next.HeartbeatAt.After(first.HeartbeatAt) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		return BenchmarkVerdict{Passed: true}, err
	}
	if got := f.run(t, r.ID); got.Trials[0].Result != BenchmarkTrialPassed {
		t.Errorf("trial = %s %q", got.Trials[0].Result, got.Trials[0].Reason)
	}
}

type methodVerifier struct{ method Verification }

func (v methodVerifier) Method() Verification { return v.method }
func (v methodVerifier) Evidence() RelayEvidence {
	return RelayEvidence{Session: "s1", Quote: "start it"}
}
func (v methodVerifier) Confirm(_, _ string) (string, error) { return "owner", nil }

// AC-5908f52b: 始められるのは、端末の確認か relayed の指示だけ。
func TestConfirmBenchmarkStart_AcceptsOnlyTerminalOrRelayed(t *testing.T) {
	t.Parallel()
	for _, m := range []Verification{VerificationTTYConfirm, VerificationRelayed} {
		if _, err := ConfirmBenchmarkStart(methodVerifier{m}, "s", "start"); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
	// 画面の確認なしと、対話の欄の印（手がかりを持たない）は受けない。
	for name, v := range map[string]Verifier{"none": methodVerifier{VerificationNone}, "chat mark": NewChatMarkVerifier("session")} {
		if _, err := ConfirmBenchmarkStart(v, "s", "start"); !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("%s: err = %v, want ErrVerificationRejected", name, err)
		}
	}
}

// AC-43cdc828: 実行を作ってから回し終えるまで、課題・タスク・run・承認・保留・作業ログの行は変わらない。
func TestRunBenchmark_LeavesTheOperationalTablesAlone(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	coretest.FillAllTables(t, f.ws)
	f.exec(t, `DELETE FROM benchmark_trial_step`)
	f.exec(t, `DELETE FROM benchmark_trial`)
	f.exec(t, `DELETE FROM benchmark_run`)
	tables := []string{"challenge", "task", "run", "approval", "hold", "activity", "occurrence", "contract_run", "contract_run_step", "cycle", "lock"}
	before := coretest.DumpTables(t, f.ws, tables...)
	r := f.createRunnable(t, "ticket")
	if got := f.run(t, r.ID); got.State != BenchmarkStateFinished {
		t.Fatalf("state = %s", got.State)
	}
	if after := coretest.DumpTables(t, f.ws, tables...); after != before {
		t.Errorf("operational tables changed:\n%s\nwant\n%s", after, before)
	}
}

// 取り消してもフローが終わったと確かめられなければ、試行の結果を残さず、次の試行を始めない。
func TestRunBenchmark_DoesNotStartTheNextTrialUntilTheFlowHasEnded(t *testing.T) {
	t.Parallel()
	waiting := ContractStatus{State: ContractStateWaiting, RequestedAction: &ContractRequestedAction{Kind: "answer", Decider: "parent"}}
	// flow のコマンドが実行の記録を読めないときに返す形。
	unreadable := ContractStatus{State: ContractStateFailed, Summary: "cannot read the run"}
	for name, c := range map[string]struct{ status, afterCancel ContractStatus }{
		"still running after cancel":       {waiting, ContractStatus{State: ContractStateRunning}},
		"unreadable after cancel":          {waiting, unreadable},
		"unreadable while the flow is run": {unreadable, unreadable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkRunFixture(t)
			canceled := false
			f.flows.script = func(int) ContractStatus {
				if canceled {
					return c.afterCancel
				}
				return c.status
			}
			f.flows.onCancel = func(ContractStatus) ContractStatus { canceled = true; return c.afterCancel }
			created := f.createRunnable(t, "ticket")
			err := f.s.RunBenchmark(context.Background(), f.deps(), created.ID)
			if err == nil || !strings.Contains(err.Error(), "cannot confirm that the flow run run-1 ended") {
				t.Fatalf("RunBenchmark = %v", err)
			}
			r, err := f.s.GetBenchmarkRun(context.Background(), created.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.flows.started) != 1 || r.Trials[0].Result != "" || r.State != BenchmarkStateRunning {
				t.Errorf("started = %d, trial = %+v, state = %s", len(f.flows.started), r.Trials[0], r.State)
			}
		})
	}
}

// 同じ実行を回すプロセスは 1 つだけ。
func TestRunBenchmark_RefusesASecondRunnerOfTheSameRun(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	created := f.createRunnable(t, "ticket")
	var second error
	f.judge.judge = func(BenchmarkJudgeInput) (BenchmarkVerdict, error) {
		if second == nil {
			second = f.s.RunBenchmark(context.Background(), f.deps(), created.ID)
		}
		return BenchmarkVerdict{Passed: true}, nil
	}
	f.run(t, created.ID)
	if !errors.Is(second, ErrValidation) || !strings.Contains(second.Error(), "already being run") {
		t.Errorf("the second runner = %v", second)
	}
	if len(f.flows.started) != 2 || f.s.BenchmarkRunnerPID(created.ID) != os.Getpid() {
		t.Errorf("started = %d, pid = %d", len(f.flows.started), f.s.BenchmarkRunnerPID(created.ID))
	}
}

// 回し始められなかった実行は、時間を待たずに中断になって、次を作れる。
func TestAbandonBenchmarkRun_FreesTheSlot(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	created := f.createRunnable(t, "ticket")
	if err := f.s.AbandonBenchmarkRun(context.Background(), created.ID); err != nil {
		t.Fatal(err)
	}
	r, err := f.s.GetBenchmarkRun(context.Background(), created.ID)
	if err != nil || r.State != BenchmarkStateInterrupted {
		t.Fatalf("run = %+v, %v", r, err)
	}
	f.createRunnable(t, "ticket")
}

// 実行が落ちて開いた待ちは「フローが失敗で止まった」と残す。時間は取り消す前のフローの記録の値。
func TestRunBenchmark_AnInterruptedFlowIsAFailureAndKeepsItsElapsedTime(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	elapsed, afterCancel := int64(1234), int64(999999)
	f.flows.script = func(int) ContractStatus {
		return ContractStatus{State: ContractStateWaiting, Summary: "the runner is gone",
			RequestedAction: &ContractRequestedAction{Kind: "answer", Decider: "parent"},
			RunConditions:   &ContractRunConditions{Interrupted: true, ElapsedMS: &elapsed}}
	}
	f.flows.onCancel = func(ContractStatus) ContractStatus {
		return ContractStatus{State: ContractStateCancelled, RunConditions: &ContractRunConditions{ElapsedMS: &afterCancel}}
	}
	r := f.run(t, f.createRunnable(t, "ticket").ID)
	tr := r.Trials[0]
	if tr.Result != BenchmarkTrialFailed || !strings.HasPrefix(tr.Reason, BenchmarkReasonFlowStopped) || !strings.Contains(tr.Reason, "中断") {
		t.Errorf("result = %s, reason = %q", tr.Result, tr.Reason)
	}
	if tr.DurationMS == nil || *tr.DurationMS != elapsed {
		t.Errorf("duration = %v, want %d", tr.DurationMS, elapsed)
	}
}

// 走っている試行のここまでの費用は、試行が終わる前から累計に入り、終わっても二重に足されない。
func TestRunBenchmark_ShowsTheCostOfTheRunningTrial(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	created := f.createRunnable(t, "ticket")
	reads := 0
	var mid *BenchmarkRun
	f.flows.script = func(n int) ContractStatus {
		if n > 1 {
			return succeededTrialStatus()
		}
		reads++
		if reads == 1 {
			st := succeededTrialStatus()
			st.State, st.Steps = ContractStateRunning, st.Steps[:1]
			return st
		}
		if reads == 2 {
			mid, _ = f.s.GetBenchmarkRun(context.Background(), created.ID)
		}
		return succeededTrialStatus()
	}
	r := f.run(t, created.ID)
	if mid == nil || mid.SpentUSD != 0.25 || mid.Trials[0].CostUSD == nil || *mid.Trials[0].CostUSD != 0.25 {
		t.Fatalf("in the middle of the trial = %+v", mid)
	}
	if r.SpentUSD != 2*1.75 || *r.Trials[0].CostUSD != 1.75 {
		t.Errorf("spent = %v, trial = %v", r.SpentUSD, *r.Trials[0].CostUSD)
	}
}
