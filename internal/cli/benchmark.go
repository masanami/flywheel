package cli

// このファイルは `flywheel benchmark`（start・status・stop・resume と、切り離して回す内部の入口 __run-detached）の配線を持つ。
// 回し方と規則は core にある（docs/features/benchmark.md）。

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/masanami/flywheel/internal/adapters/git"
	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/invoker"
	"github.com/masanami/flywheel/internal/view"
)

// benchmarkRunnerCmd は切り離して回す内部の入口（flywheel help に出さない。人が呼ぶものではない）。
const benchmarkRunnerCmd = "__run-detached"

const benchmarkRunnerLogFile = "runner.log"

// 題材の組・判定の口（nil ならコンテナで判定する）・フローの状態を読む間隔（0 は core の既定）。試験が差し替える。
var (
	benchmarkSets         = core.BuiltinBenchmarkSets()
	benchmarkJudge        core.BenchmarkJudge
	benchmarkPollInterval time.Duration
)

// checkBenchmarkContainers は、判定のコンテナの実行環境が使えるかを確かめる（初めてなら題材のイメージの取得に時間がかかる）。
func checkBenchmarkContainers(ctx context.Context, a Args, setName string) error {
	_, _ = fmt.Fprintln(a.Stderr, "コンテナの実行環境を確かめます（題材のイメージが手元に無ければ取得します）")
	if err := core.CheckBenchmarkContainers(ctx, invoker.NewLauncherWithLookPath(a.LookPath), benchmarkSets, setName); err != nil {
		return mapCoreErr(err)
	}
	return nil
}

var benchmarkSetNames = []string{"default", "full"}

// benchmarkStartInput は start の引数を検査する。--budget-usd は正の有限の数が必須（既定の値は無い）。
func benchmarkStartInput(a Args) (core.CreateBenchmarkRunInput, *Error) {
	var in core.CreateBenchmarkRunInput
	usage := func(format string, args ...any) (core.CreateBenchmarkRunInput, *Error) {
		return in, NewError(CodeUsageError, fmt.Sprintf(format, args...))
	}
	raw, ok := a.Values["budget-usd"]
	if !ok {
		return usage("--budget-usd は必須です（費用の上限の USD。既定の値はありません）")
	}
	budget, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(budget > 0) || math.IsInf(budget, 0) {
		return usage("--budget-usd は正の数を指定してください: %q", raw)
	}
	for _, name := range strings.Split(a.Values["flows"], ",") {
		if name = strings.TrimSpace(name); name != "" {
			in.Flows = append(in.Flows, name)
		}
	}
	if len(in.Flows) == 0 {
		return usage("--flows にフローの名前を 1 つ以上指定してください（カンマで区切る）")
	}
	in.SetName = a.Values["set"]
	if in.SetName != benchmarkSetNames[0] && in.SetName != benchmarkSetNames[1] {
		return usage("--set は %s のいずれかを指定してください: %q", strings.Join(benchmarkSetNames, "・"), in.SetName)
	}
	in.BudgetUSD = budget
	return in, nil
}

// runBenchmarkStart は `flywheel benchmark start`。回す試行の数を示し、利用者の指示を確かめてから実行を作り、
// 切り離したプロセスに回させて、識別を返す。
func runBenchmarkStart(a Args) (any, error) {
	in, uerr := benchmarkStartInput(a)
	if uerr != nil {
		return nil, uerr
	}
	// 対話の欄の印は確認の代わりにしない（端末か --relayed が要る）。印があるときの会話の検査は、ほかの記録するコマンドと
	// 同じく Run の前に行われる（needsChatMarkCheck）。
	unmarked := a
	unmarked.Chat = nil
	verifier, err := verifierFor(unmarked)
	if err != nil {
		return nil, err
	}
	total, cases, repeats, err := core.BenchmarkTrialCount(benchmarkSets, in.Flows, in.SetName)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	summary := fmt.Sprintf("ベンチマークを始めます。回す試行の数: %d（%d フロー × %d 題材 × %d 回）、費用の上限: %s USD",
		total, len(in.Flows), cases, repeats, formatUSDValue(in.BudgetUSD))
	_, _ = fmt.Fprintln(a.Stderr, summary)
	confirmation, err := core.ConfirmBenchmarkStart(verifier, summary, "start")
	if err != nil {
		return nil, mapCoreErr(err)
	}
	ctx := context.Background()
	if err := checkBenchmarkContainers(ctx, a, in.SetName); err != nil {
		return nil, err
	}
	run, err := a.Store.CreateBenchmarkRun(ctx, benchmarkSets, invoker.NewLauncherWithLookPath(a.LookPath), in)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	// ここから先で失敗したら回すプロセスはいないので、実行をすぐに中断にして枠を空ける。
	abandon := func() {
		if err := a.Store.AbandonBenchmarkRun(ctx, run.ID); err != nil {
			_, _ = fmt.Fprintf(a.Stderr, "%s を中断にできません: %v\n", run.ID, err)
		}
	}
	if err := a.Store.RecordBenchmarkStart(run.ID, confirmation); err != nil {
		abandon()
		return nil, mapCoreErr(err)
	}
	if err := spawnBenchmarkRunner(a, run.ID); err != nil {
		abandon()
		return nil, NewError(CodeInternalError, fmt.Sprintf("%s を作りましたが、回すプロセスを起動できません: %v", run.ID, err))
	}
	return textOutput{
		json: view.BenchmarkStartResponse{BudgetUSD: run.BudgetUSD, Cases: cases, Flows: run.Flows, ID: run.ID, Repeats: repeats, Set: run.SetName, Trials: total},
		text: fmt.Sprintf("%s を始めました（回す試行の数: %d）。進み具合: flywheel benchmark status %s\n", run.ID, total, run.ID),
	}, nil
}

// runBenchmarkResume は `flywheel benchmark resume <識別> [--budget-usd <額>]`。利用者の指示を確かめてから実行を
// 「実行中」に戻し、切り離したプロセスに続きから回させる。
func runBenchmarkResume(a Args) (any, error) {
	id := a.Positional[0]
	var in core.BenchmarkResumeInput
	if raw, ok := a.Values["budget-usd"]; ok {
		budget, err := strconv.ParseFloat(raw, 64)
		if err != nil || !(budget > 0) || math.IsInf(budget, 0) {
			return nil, NewError(CodeUsageError, fmt.Sprintf("--budget-usd は正の数を指定してください: %q", raw))
		}
		in.BudgetUSD = &budget
	}
	// start と同じく、対話の欄の印は確認の代わりにしない。
	unmarked := a
	unmarked.Chat = nil
	verifier, err := verifierFor(unmarked)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	// 受けられない指示は、確認を求める前に断る。
	run, err := a.Store.CheckBenchmarkResume(ctx, id, in)
	if err != nil {
		return nil, benchmarkResumeErr(id, err)
	}
	if _, _, _, err := core.BenchmarkTrialCount(benchmarkSets, run.Flows, run.SetName); err != nil {
		return nil, mapCoreErr(err)
	}
	remaining, total := 0, 0
	for _, f := range run.FlowProgress() {
		remaining, total = remaining+f.Total-f.Finished, total+f.Total
	}
	budget := run.BudgetUSD
	if in.BudgetUSD != nil {
		budget = *in.BudgetUSD
	}
	summary := fmt.Sprintf("%s を続きから回します。残りの試行の数: %d / %d、費用の累計: %s USD、費用の上限: %s USD",
		run.ID, remaining, total, formatUSDValue(run.SpentUSD), formatUSDValue(budget))
	_, _ = fmt.Fprintln(a.Stderr, summary)
	confirmation, err := core.ConfirmBenchmarkStart(verifier, summary, "resume")
	if err != nil {
		return nil, mapCoreErr(err)
	}
	if err := checkBenchmarkContainers(ctx, a, run.SetName); err != nil {
		return nil, err
	}
	if run, err = a.Store.ResumeBenchmarkRun(ctx, id, in); err != nil {
		return nil, benchmarkResumeErr(id, err)
	}
	// ここから先で失敗したら回すプロセスはいないので、実行をすぐに中断にして枠を空ける。
	abandon := func() {
		if err := a.Store.AbandonBenchmarkRun(ctx, run.ID); err != nil {
			_, _ = fmt.Fprintf(a.Stderr, "%s を中断にできません: %v\n", run.ID, err)
		}
	}
	if err := a.Store.RecordBenchmarkResume(run.ID, confirmation); err != nil {
		abandon()
		return nil, mapCoreErr(err)
	}
	if err := spawnBenchmarkRunner(a, run.ID); err != nil {
		abandon()
		return nil, NewError(CodeInternalError, fmt.Sprintf("%s を回すプロセスを起動できません: %v", run.ID, err))
	}
	return textOutput{
		json: view.FromBenchmarkRun(run, time.Now()),
		text: fmt.Sprintf("%s を続きから回し始めました。進み具合: flywheel benchmark status %s\n", run.ID, run.ID),
	}, nil
}

// benchmarkResumeErr は再開を断る core のエラーを CLI のエラーにする。上限の額の誤りは使い方の誤り。
func benchmarkResumeErr(id string, err error) error {
	switch {
	case errors.Is(err, core.ErrBenchmarkBudgetRequired):
		return NewError(CodeUsageError, fmt.Sprintf(
			"%s は費用の上限で止めてあるので、上限を上げる額が要ります: flywheel benchmark resume %s --budget-usd <額>（%v）", id, id, err))
	case errors.Is(err, core.ErrBenchmarkBudgetNotAboveSpent):
		return NewError(CodeUsageError, fmt.Sprintf("--budget-usd は費用の累計より大きい額を指定してください（上限は変えていません。%v）", err))
	}
	return mapCoreErr(err)
}

// runBenchmarkStop は `flywheel benchmark stop <識別>`。走っているフローの実行が取り消されるまで待つ。
func runBenchmarkStop(a Args) (any, error) {
	ctx := context.Background()
	id := a.Positional[0]
	err := a.Store.StopBenchmarkRun(ctx, core.BenchmarkStopDeps{Flows: invoker.NewLauncherWithLookPath(a.LookPath)}, id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	run, err := a.Store.GetBenchmarkRun(ctx, id)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{
		json: view.FromBenchmarkRun(run, time.Now()),
		text: fmt.Sprintf("%s を止めました。続きから回す: flywheel benchmark resume %s\n", run.ID, run.ID),
	}, nil
}

// spawnBenchmarkRunner は自分自身を新しいセッションの子プロセスとして起動して、実行 id を回させる。呼び出し元の寿命と
// シグナルから切り離す。出力は評価の場所の runner.log へ流す。子が回し始めたと名乗るまで待ち、名乗る前に終わったか、
// 時間内に名乗らなければ error。
func spawnBenchmarkRunner(a Args, id string) error {
	ws, err := core.ResolveWorkspaceDir(a.Values["workspace"])
	if err != nil {
		return err
	}
	if ws, err = filepath.Abs(ws); err != nil {
		return err
	}
	place, err := a.Store.BenchmarkWorkspace(id)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(place, benchmarkRunnerLogFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	cmd := exec.Command(exe, "benchmark", benchmarkRunnerCmd, id, "--workspace", ws)
	cmd.Dir = ws
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait() // 終わり方は cmd.ProcessState で見る
		close(exited)
	}()
	deadline := time.After(benchmarkTakeoverTimeout)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	started := func() bool { return a.Store.BenchmarkRunnerPID(id) == cmd.Process.Pid }
	for !started() {
		select {
		case <-exited:
			// 名乗ってすぐに回し終えたときは起動できている。
			if started() {
				return nil
			}
			return fmt.Errorf("回し始める前に終わりました（%s）。%s を確かめてください", cmd.ProcessState, log.Name())
		case <-deadline:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
			return fmt.Errorf("%s の間に回し始めませんでした。%s を確かめてください", benchmarkTakeoverTimeout, log.Name())
		case <-tick.C:
		}
	}
	return nil
}

// benchmarkTakeoverTimeout は、回すプロセスが回し始めるのを待つ上限。
const benchmarkTakeoverTimeout = 30 * time.Second

// runBenchmarkDetached は切り離したプロセスの本体。
func runBenchmarkDetached(a Args) (any, error) {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	launcher, repos := invoker.NewLauncherWithLookPath(a.LookPath), git.New()
	judge := benchmarkJudge
	if judge == nil {
		judge = core.NewBenchmarkContainerJudge(launcher, repos)
	}
	err := a.Store.RunBenchmark(ctx, core.BenchmarkRunDeps{
		Sets: benchmarkSets, Flows: launcher, Repos: repos, Judge: judge, Host: launcher, PollInterval: benchmarkPollInterval,
	}, a.Positional[0])
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{text: a.Positional[0] + " を回すのを終えました\n"}, nil
}

// runBenchmarkStatus は `flywheel benchmark status [<識別>] [--json]`。読み取りだけ。
func runBenchmarkStatus(a Args) (any, error) {
	ctx := context.Background()
	var ids []string
	if len(a.Positional) > 0 {
		ids = a.Positional[:1]
	} else {
		runs, err := a.Store.ListBenchmarkRuns(ctx)
		if err != nil {
			return nil, mapCoreErr(err)
		}
		for _, r := range runs {
			ids = append(ids, r.ID)
		}
	}
	res := view.BenchmarkStatusResponse{Runs: []view.BenchmarkRunStatus{}}
	for _, id := range ids {
		r, err := a.Store.GetBenchmarkRun(ctx, id)
		if err != nil {
			return nil, mapCoreErr(err)
		}
		res.Runs = append(res.Runs, view.FromBenchmarkRun(r, time.Now()))
	}
	return textOutput{json: res, text: benchmarkStatusText(res)}, nil
}

var benchmarkStateLabels = map[string]string{
	string(core.BenchmarkStateRunning):      "実行中",
	string(core.BenchmarkStateWaitingCycle): "サイクル待ち",
	string(core.BenchmarkStateStopped):      "止めてある",
	string(core.BenchmarkStateInterrupted):  "中断",
	string(core.BenchmarkStateFinished):     "終わった",
}

var benchmarkStopLabels = map[string]string{
	string(core.BenchmarkStopManual): "手で止めた",
	string(core.BenchmarkStopBudget): "費用の上限",
}

var benchmarkWaitLabels = map[string]string{
	view.BenchmarkWaitCycleRunning: "開発のサイクルが動いている",
}

// benchmarkStatusText は --json と同じ値のテキスト。
func benchmarkStatusText(res view.BenchmarkStatusResponse) string {
	if len(res.Runs) == 0 {
		return "ベンチマークの実行はありません\n"
	}
	var b strings.Builder
	for i, r := range res.Runs {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s  題材の組: %s（版 %s）\n", r.ID, escapeControl(r.Set), escapeControl(r.SetVersion))
		fmt.Fprintf(&b, "状態: %s (%s)\n", benchmarkStateLabels[r.State], r.State)
		reason := "なし"
		if r.StopReason != nil {
			reason = fmt.Sprintf("%s (%s)", benchmarkStopLabels[*r.StopReason], *r.StopReason)
		}
		fmt.Fprintf(&b, "止めた理由: %s\n", reason)
		if r.WaitReason != nil {
			fmt.Fprintf(&b, "待っている理由: %s (%s)\n", benchmarkWaitLabels[*r.WaitReason], *r.WaitReason)
		}
		fmt.Fprintf(&b, "費用の累計: %s USD / 上限: %s USD\n", formatUSDValue(r.SpentUSD), formatUSDValue(r.BudgetUSD))
		if c := r.Current; c != nil {
			fmt.Fprintf(&b, "いま回している題材: %s（フロー %s・%d 回目・経過 %d 秒）\n", escapeControl(c.Case), c.Flow, c.Repeat, c.ElapsedSeconds)
		} else {
			b.WriteString("いま回している題材: なし\n")
		}
		for _, f := range r.Flows {
			fmt.Fprintf(&b, "  %s: 終わった試行 %d / %d\n", f.Flow, f.Finished, f.Total)
		}
	}
	return b.String()
}

func formatUSDValue(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// benchmarkCommands は利用者が打つ benchmark のコマンドの登録。migrate と同じく、M1 の IF/API の表（defaultCommands）には
// 載せず、別の登録に置く。
func benchmarkCommands() []Command {
	return []Command{
		{
			Path: []string{"benchmark", "start"}, RequiresStore: true,
			Flags: append([]flagDef{
				{Name: "flows", HasValue: true, Required: true},
				{Name: "set", HasValue: true, Required: true},
				{Name: "budget-usd", HasValue: true},
			}, relayedFlags()...),
			Run: runBenchmarkStart,
		},
		{Path: []string{"benchmark", "status"}, MaxPositional: 1, RequiresStore: true, Run: runBenchmarkStatus},
		{Path: []string{"benchmark", "stop"}, MinPositional: 1, MaxPositional: 1, RequiresStore: true, Run: runBenchmarkStop},
		{
			Path: []string{"benchmark", "resume"}, MinPositional: 1, MaxPositional: 1, RequiresStore: true,
			Flags: append([]flagDef{{Name: "budget-usd", HasValue: true}}, relayedFlags()...),
			Run:   runBenchmarkResume,
		},
	}
}

// benchmarkInternalCommands は内部の入口の登録（コマンドの一覧に出さない）。
func benchmarkInternalCommands() []Command {
	return []Command{{Path: []string{"benchmark", benchmarkRunnerCmd}, MinPositional: 1, MaxPositional: 1, RequiresStore: true, Run: runBenchmarkDetached}}
}
