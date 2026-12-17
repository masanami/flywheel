package core

// このファイルは、ベンチマークの試行を 1 つずつ順に回す規則を持つ（docs/features/benchmark.md「回す範囲と隔離」「記録する条件」）。
//
// 試行は、評価の場所の trials/<回す順>/ に題材のリポジトリ（remote なし）とタスクの文面のファイルを作り、評価の場所を
// --workspace にしたフローを「pull-request のステップに入る前で止める」指定つきで始める。フローが正常に終われば判定の口へ渡し、
// 答えを求めて待つ状態になれば待たずに取り消して未通過にする。判定の試験（BenchmarkCase.Tests）は判定の口へ渡すだけで、
// ディスクには書かない。書くのは benchmark_ で始まる表と評価の場所の下だけ。
//
// サイクル待ち・止める指示の受け取り・費用の上限・途中で切れた試行の後始末は benchmark_control.go。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// BenchmarkRepoSpec は試行の題材のリポジトリの作り方。Dir に Source の Commit を起点にして新しく作り、
// 作業ブランチ WorkBranch を checkout する。remote は 1 つも置かない。
type BenchmarkRepoSpec struct {
	Dir        string
	Source     string
	Commit     string
	BaseBranch string
	WorkBranch string
}

// BenchmarkRepoGit は試行の題材のリポジトリを扱う口（internal/adapters/git が実装する）。
type BenchmarkRepoGit interface {
	CreateBenchmarkRepo(ctx context.Context, spec BenchmarkRepoSpec) error
	// HeadCommit は dir で checkout しているブランチの先頭のコミットを返す。
	HeadCommit(ctx context.Context, dir string) (string, error)
}

// BenchmarkJudgeInput は判定の口へ渡すもの。判定の対象は RepoDir の Commit の中身だけ（コミットしていない変更は含めない）。
type BenchmarkJudgeInput struct {
	Case    BenchmarkCase
	RepoDir string
	Commit  string
}

// BenchmarkVerdict は判定の結果。Reason は未通過の理由。
type BenchmarkVerdict struct {
	Passed bool
	Reason string
}

// BenchmarkJudge は終わりの所まで来た試行を判定する口。error は判定できなかったことで、試行は未通過になる。
type BenchmarkJudge interface {
	Judge(ctx context.Context, in BenchmarkJudgeInput) (BenchmarkVerdict, error)
}

// BenchmarkRunDeps は RunBenchmark が外界に触れる口。
type BenchmarkRunDeps struct {
	Sets  BenchmarkSetSource
	Flows ContractClient
	Repos BenchmarkRepoGit
	Judge BenchmarkJudge
	// Host は試行の記録に残すコンテナの実行環境の手元を読む口（nil か読めなければ残さない）。
	Host BenchmarkContainerHostSource
	// PollInterval はフローの状態を読む間隔（0 なら defaultBenchmarkPollInterval）。
	PollInterval time.Duration
}

const (
	defaultBenchmarkPollInterval = 5 * time.Second
	// benchmarkCommandTimeoutSec はフローの 1 回のコマンド（start・status・cancel。どれもすぐ戻る）の時間の上限。
	benchmarkCommandTimeoutSec = 120
	// benchmarkStatusFailureLimit は、状態を続けて読めなかったときに試行を打ち切る回数。
	benchmarkStatusFailureLimit = 5

	benchmarkBaseBranch = "main"
)

// 試行の結果の理由（未通過と、取り消した試行）。後ろに補足を足す。
const (
	BenchmarkReasonWaiting     = "答えを待つ所に来た"
	BenchmarkReasonTrialBudget = "試行の費用の上限"
	BenchmarkReasonFlowStopped = "フローが失敗で止まった"
	BenchmarkReasonNotStarted  = "フローを始められなかった"
	BenchmarkReasonNoRepo      = "題材のリポジトリを作れなかった"
	BenchmarkReasonNotJudged   = "判定できなかった"

	// 判定の未通過の理由。
	BenchmarkReasonTestsFailed   = "試験が通らなかった"
	BenchmarkReasonNotApplicable = "試験を当てられない"
	BenchmarkReasonNotRunnable   = "試験を走らせられない"
	BenchmarkReasonTimeout       = "時間切れ"

	BenchmarkReasonRunBudget = "ベンチマークの実行の費用の上限"
	BenchmarkReasonStopped   = "手で止めた"
	BenchmarkReasonCutOff    = "途中で切れた"
)

// benchmarkFlowRunIDFile は試行の場所の、走らせたフローの実行の識別を残すファイル。回すプロセスが落ちても、
// 走り続けるフローを取り消せるようにする。
const benchmarkFlowRunIDFile = "flow-run-id"

// benchmarkFlowRunsBeforeFile は試行の場所の、フローを始める前に評価の場所にあった実行の識別の一覧（JSON の配列）。
// 識別を書く前に回すプロセスが落ちたときに、この試行が始めた実行を見分ける。
const benchmarkFlowRunsBeforeFile = "flow-runs-before.json"

// benchmarkFlowNotEndedError は、取り消したフローが終わったことを確かめられないこと。
type benchmarkFlowNotEndedError struct{ runID, detail string }

func (e *benchmarkFlowNotEndedError) Error() string {
	return fmt.Sprintf("core: cannot confirm that the flow run %s ended after cancelling it: %s", e.runID, e.detail)
}

func benchmarkFlowMayStillRun(err error) bool {
	var e *benchmarkFlowNotEndedError
	return errors.As(err, &e)
}

// benchmarkTrialOutcome は回し終えた試行の記録。
type benchmarkTrialOutcome struct {
	result   BenchmarkTrialResult
	reason   string
	status   *ContractStatus // 最後に読めたフローの状態（始められなかったら nil）
	duration *time.Duration  // フローを始めてから終わりの所まで（始められなかったら nil）
	host     BenchmarkContainerHost
}

// RunBenchmark は実行 id の終わっていない試行（通過でも未通過でもないもの）を回す順に 1 つずつ回し、すべて終われば実行を
// 「終わった」にする。回している間は heartbeat を更新する。生きている周の排他がある間は次の試行を始めずに「サイクル待ち」にする。
// 止める指示（StopBenchmarkRun）を受けたら走っている試行を取り消し、費用の累計が上限に達したら走っている試行を止めて
// 「止めてある」（理由: 費用の上限）にし、どちらも nil を返す。ctx が取り消されたら、走っているフローを取り消して、その試行の
// 結果を残さずに返る。同じ実行をほかのプロセスが回していれば ErrValidation。フローが終わったことを確かめられなければ、
// 次の試行を始めずに返る。
func (s *Store) RunBenchmark(ctx context.Context, deps BenchmarkRunDeps, id string) error {
	if deps.Flows == nil || deps.Repos == nil || deps.Judge == nil {
		return fmt.Errorf("%w: the benchmark runner needs the flow commands, the repository and the judge", ErrValidation)
	}
	runID, ok := parseBenchmarkRunID(id)
	if !ok {
		return fmt.Errorf("%w: benchmark run %q", ErrNotFound, id)
	}
	if _, err := s.GetBenchmarkRun(ctx, id); err != nil {
		return err
	}
	announce, unlock, err := s.lockBenchmarkRunner(runID)
	if err != nil {
		return err
	}
	defer unlock()
	// 排他を取った後の状態と試行を読む。
	run, err := s.GetBenchmarkRun(ctx, id)
	if err != nil {
		return err
	}
	if run.State != BenchmarkStateRunning {
		return fmt.Errorf("%w: benchmark run %s is %s, not running", ErrValidation, id, run.State)
	}
	set, err := loadBenchmarkSet(deps.Sets, run.SetName)
	if err != nil {
		return err
	}
	if set.Version != run.SetVersion {
		return fmt.Errorf("%w: the benchmark set %q is now version %s, but %s was created with version %s", ErrValidation, set.Name, set.Version, id, run.SetVersion)
	}
	cases := map[string]BenchmarkCase{}
	for _, c := range set.Cases {
		cases[c.ID] = c
	}
	if err := s.heartbeatBenchmarkRun(ctx, runID); err != nil {
		return err
	}
	stop := s.keepBenchmarkHeartbeat(ctx, runID)
	defer stop()

	place := s.benchmarkPlace(runID)
	definitions := map[string]FlowCheckDefinition{} // フローの名前 → 写しの定義
	for _, name := range run.Flows {
		v := s.checkFlowDefinitionIn(ctx, deps.Flows, place, 0, name, "")
		if !v.OK {
			return fmt.Errorf("%w: the copy of the flow %q does not pass the check: %s", ErrValidation, name, v.Error)
		}
		definitions[name] = *v.Definition
	}
	// システムの定義は写さないので、flywheel の更新で変わりうる。始めた時点と違う定義では回さない。
	for _, trial := range run.Trials {
		if !trial.Result.counted() && definitions[trial.Flow].SHA256 != trial.DefinitionSHA256 {
			return fmt.Errorf("%w: the definition of the flow %q changed since %s was started (a built-in flow changes with flywheel); start a new benchmark run",
				ErrValidation, trial.Flow, id)
		}
	}
	// 始める前の確かめが通ってから名乗る（起動した側は、名乗る前に終わったら起動の失敗と扱う）。
	if err := announce(); err != nil {
		return err
	}
	// 前に回したプロセスが落ちて残った試行は、走り続けているフローを取り消して、取り消した試行にする。
	if err := s.closeOpenBenchmarkTrials(ctx, deps.Flows, runID, deps.pollInterval()); err != nil {
		return err
	}
	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	unwatch := s.watchBenchmarkStop(runCtx, runID, deps.pollInterval(), cancel)
	defer unwatch()

	for _, trial := range run.Trials {
		if trial.Result.counted() {
			continue
		}
		c, ok := cases[trial.CaseID]
		if !ok {
			return fmt.Errorf("%w: the benchmark set %q has no case %q", ErrValidation, set.Name, trial.CaseID)
		}
		definition := definitions[trial.Flow]
		// 前の回のフローの記録は、試行を始めた記録の前に消す。残ると、落ちた後の後始末が前の回の費用をもう 1 度足す。
		for _, name := range []string{benchmarkFlowRunIDFile, benchmarkFlowRunsBeforeFile} {
			record := filepath.Join(place, "trials", strconv.Itoa(trial.Seq), name)
			if err := os.Remove(record); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%w: remove %s: %w", ErrStoreError, record, err)
			}
		}
		turn, proceed, err := s.awaitBenchmarkTurn(runCtx, runID, trial.Seq, definition.BudgetUSD, deps.pollInterval())
		if benchmarkStopRequested(runCtx) && !proceed {
			return s.markBenchmarkStopped(context.WithoutCancel(ctx), runID, BenchmarkStopManual)
		}
		if err != nil || !proceed {
			return err
		}
		var host BenchmarkContainerHost
		if deps.Host != nil {
			if h, err := deps.Host.ContainerHost(runCtx); err == nil {
				host = h
			}
		}
		outcome, err := s.runBenchmarkTrial(runCtx, deps, runID, trial, c, definition.Inputs, turn)
		switch {
		case err == nil:
		case benchmarkStopRequested(runCtx) && !benchmarkFlowMayStillRun(err):
			outcome.result, outcome.reason, outcome.duration = BenchmarkTrialCancelled, BenchmarkReasonStopped, nil
		default:
			return err
		}
		outcome.host = host
		if err := s.finishBenchmarkTrial(context.WithoutCancel(ctx), runID, trial.Seq, outcome); err != nil {
			return err
		}
		if outcome.result == BenchmarkTrialCancelled {
			// フローが終わったので「止めてある」にする。手で止める指示があれば理由は「手で止めた」。無ければ「費用の上限」で、
			// 累計が上限未満でも同じ（絞った上限の関門に来たなら、残りの額では試行を回しきれない）。
			return s.markBenchmarkStopped(context.WithoutCancel(ctx), runID, BenchmarkStopBudget)
		}
	}
	stop()
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE benchmark_run SET state = ?, stop_reason = NULL, heartbeat_at = ? WHERE id = ? AND state = ?`,
			string(BenchmarkStateFinished), formatTimestamp(s.currentTime()), runID, string(BenchmarkStateRunning))
		return err
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	return nil
}

func (d BenchmarkRunDeps) pollInterval() time.Duration {
	if d.PollInterval <= 0 {
		return defaultBenchmarkPollInterval
	}
	return d.PollInterval
}

func (s *Store) heartbeatBenchmarkRun(ctx context.Context, runID int64) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		now := s.currentTime()
		if err := s.checkBenchmarkNotSuperseded(ctx, tx, runID, now); errors.Is(err, ErrBenchmarkSlotTaken) {
			return nil // 「中断」のままにする
		} else if err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE benchmark_run SET heartbeat_at = ? WHERE id = ? AND state IN (?, ?)`,
			formatTimestamp(now), runID, string(BenchmarkStateRunning), string(BenchmarkStateWaitingCycle))
		return err
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	return nil
}

// keepBenchmarkHeartbeat は stop が呼ばれるか ctx が取り消されるまで、周の排他と同じ間隔で heartbeat を更新する。
// stop は goroutine の終了を待つ。何度呼んでもよい。更新の失敗は次の回に任せる。
func (s *Store) keepBenchmarkHeartbeat(ctx context.Context, runID int64) (stop func()) {
	interval := s.lockHeartbeatInterval
	if interval <= 0 {
		interval = defaultLockHeartbeatInterval
	}
	ctx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = s.heartbeatBenchmarkRun(ctx, runID)
			}
		}
	}()
	return func() {
		cancel()
		<-stopped
	}
}

// runBenchmarkTrial は試行を 1 つ回して結果を返す。費用の上限で止めた試行は「取り消した試行」の結果にする。error は ctx の
// 取り消しか、フローが終わったことを確かめられないことで、ほかの失敗は未通過の結果にする。error のときの結果は、
// 取り消して終わったフローの状態だけを持つ（無ければ空）。
func (s *Store) runBenchmarkTrial(ctx context.Context, deps BenchmarkRunDeps, runID int64, trial BenchmarkTrial, c BenchmarkCase, declared []string, turn benchmarkTurn) (benchmarkTrialOutcome, error) {
	failed := func(reason, detail string) benchmarkTrialOutcome {
		return benchmarkTrialOutcome{result: BenchmarkTrialFailed, reason: benchmarkReason(reason, detail)}
	}
	place := s.benchmarkPlace(runID)
	dir := filepath.Join(place, "trials", strconv.Itoa(trial.Seq))
	repo := filepath.Join(dir, "repo")
	taskFile := filepath.Join(dir, "task.md")
	// 途中で切れた試行の残りは使わず、作り直す。
	if err := os.RemoveAll(dir); err != nil {
		return failed(BenchmarkReasonNoRepo, err.Error()), nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return failed(BenchmarkReasonNoRepo, err.Error()), nil
	}
	if err := deps.Repos.CreateBenchmarkRepo(ctx, BenchmarkRepoSpec{
		Dir: repo, Source: c.Repo, Commit: c.BaseCommit, BaseBranch: benchmarkBaseBranch,
		WorkBranch: fmt.Sprintf("feature/task-%d", trial.Seq),
	}); err != nil {
		if ctx.Err() != nil {
			return benchmarkTrialOutcome{}, ctx.Err()
		}
		return failed(BenchmarkReasonNoRepo, err.Error()), nil
	}
	if err := os.WriteFile(taskFile, []byte(c.Prompt), 0o644); err != nil {
		return failed(BenchmarkReasonNotStarted, err.Error()), nil
	}

	started := s.currentTime()
	st, reason, cancelled, err := s.driveBenchmarkFlow(ctx, deps, benchmarkFlowCall{
		place: place, dir: dir, repo: repo, flow: trial.Flow, budgetCap: turn.budgetCap,
		// 委譲の子の目印（FLYWHEEL_DELEGATED_RUN）になる、試行の識別。ストアの run の行は作らない。
		delegated: fmt.Sprintf("%s/%d", formatBenchmarkRunID(runID), trial.Seq),
		inputs:    benchmarkFlowInputValues(declared, taskFile, repo, trial.Seq),
		record:    s.benchmarkCostRecorder(context.WithoutCancel(ctx), runID, trial.Seq),
	})
	if err != nil {
		return benchmarkTrialOutcome{status: st}, err
	}
	if cancelled {
		return benchmarkTrialOutcome{result: BenchmarkTrialCancelled, reason: reason, status: st}, nil
	}
	if st == nil {
		return failed(BenchmarkReasonNotStarted, reason), nil
	}
	// 時間はフロー自身の記録を使う（状態を読む間隔と取り消しの時間を入れない）。記録が無ければここまでの経過。
	elapsed := s.currentTime().Sub(started)
	if c := st.RunConditions; c != nil && c.ElapsedMS != nil {
		elapsed = time.Duration(*c.ElapsedMS) * time.Millisecond
	}
	out := benchmarkTrialOutcome{result: BenchmarkTrialFailed, reason: reason, status: st, duration: &elapsed}
	if reason != "" {
		return out, nil
	}
	commit, err := deps.Repos.HeadCommit(ctx, repo)
	var verdict BenchmarkVerdict
	if err == nil {
		verdict, err = deps.Judge.Judge(ctx, BenchmarkJudgeInput{Case: c, RepoDir: repo, Commit: commit})
	}
	switch {
	case ctx.Err() != nil:
		return benchmarkTrialOutcome{status: st}, ctx.Err()
	case err != nil:
		out.reason = benchmarkReason(BenchmarkReasonNotJudged, err.Error())
	case verdict.Passed:
		out.result = BenchmarkTrialPassed
	default:
		out.reason = verdict.Reason
	}
	return out, nil
}

func benchmarkReason(reason, detail string) string {
	if detail = strings.TrimSpace(detail); detail != "" {
		return reason + "（" + detail + "）"
	}
	return reason
}

// benchmarkFlowInputValues は試行のフローに渡す --input の値。定義が宣言していない入力は渡さない。
// 統合ブランチは使わないので、uses_integration には false を渡す。
func benchmarkFlowInputValues(declared []string, taskFile, repo string, seq int) []string {
	var out []string
	for _, in := range []struct{ name, value string }{
		{"task_file", taskFile},
		{"task_id", fmt.Sprintf("T-%d", seq)},
		{"worktree", repo},
		{"base", benchmarkBaseBranch},
		{"uses_integration", "false"},
	} {
		if slices.Contains(declared, in.name) {
			out = append(out, in.name+"="+in.value)
		}
	}
	return out
}

type benchmarkFlowCall struct {
	place, dir, repo string
	flow, delegated  string
	inputs           []string
	// budgetCap は 1 試行の費用の上限を絞る額（USD の 100 万分の 1。0 なら定義の上限のまま）。
	budgetCap int64
	// record は状態を読むたびに呼ぶ。返り値は、実行の費用の累計が上限に達しているか。
	record func(*ContractStatus) bool
}

func (c benchmarkFlowCall) input(executable, name string, args ...string) ContractLaunchInput {
	return ContractLaunchInput{
		Workspace: c.place, WorkDir: c.repo, RunDir: filepath.Join(c.dir, "commands", name),
		Command: append([]string{executable, "flow"}, args...), TimeoutSec: benchmarkCommandTimeoutSec,
	}
}

// driveBenchmarkFlow はフローを始め、終わるか答えを求めて待つ状態になるまで見る。返す reason が空なら、フローは正常に終わった。
// 空でなければ未通過の理由か、cancelled が真なら取り消した試行の理由（実行の費用の上限に達した・残りの額に絞った上限の
// 関門に来た。ステップ自身の上限の関門は、絞っていても未通過）。始められなかったら状態は nil。error は ctx の取り消しか、フローが終わったことを確かめられないこと
// （benchmarkFlowNotEndedError）。状態を返すのは、フローが終わったことを確かめたときだけ。
func (s *Store) driveBenchmarkFlow(ctx context.Context, deps BenchmarkRunDeps, call benchmarkFlowCall) (_ *ContractStatus, reason string, cancelled bool, _ error) {
	input := func(name string, args ...string) ContractLaunchInput {
		return call.input(s.flowExecutable, name, args...)
	}
	start := []string{"start", call.flow, "--workspace", call.place, "--permission-mode", string(PermissionModeAuto),
		"--delegated-run", call.delegated, "--stop-before-pull-request"}
	if call.budgetCap > 0 {
		start = append(start, "--budget-cap-usd", strconv.FormatFloat(microsToUSD(call.budgetCap), 'f', -1, 64))
	}
	for _, kv := range call.inputs {
		start = append(start, "--input", kv)
	}
	if err := recordBenchmarkFlowRunsBefore(call); err != nil {
		return nil, err.Error(), false, ctx.Err()
	}
	// 始めるコマンドは取り消さない（途中で切ると、識別の分からないフローが走り続けうる）。
	out, err := deps.Flows.Start(context.WithoutCancel(ctx), input("start", start...))
	if err != nil {
		return nil, err.Error(), false, ctx.Err()
	}
	st := out.Status
	if st == nil || st.RunID == "" {
		detail := out.ErrorSummary
		if st != nil && st.Summary != "" {
			detail = st.Summary
		}
		return nil, detail, false, ctx.Err()
	}
	runID := st.RunID
	interval := deps.pollInterval()
	stop := func() (*ContractStatus, error) {
		return s.endBenchmarkFlow(context.WithoutCancel(ctx), deps.Flows, call, runID, interval)
	}
	// stopWith はフローを止めて、理由つきで返す。
	stopWith := func(reason string, cancelled bool) (*ContractStatus, string, bool, error) {
		end, err := stop()
		if err != nil {
			return nil, "", false, err
		}
		return end, reason, cancelled, nil
	}
	if err := os.WriteFile(filepath.Join(call.dir, benchmarkFlowRunIDFile), []byte(runID), 0o644); err != nil {
		return stopWith(benchmarkReason(BenchmarkReasonNotStarted, err.Error()), false)
	}
	reached := call.record(st)
	failures := 0
	for {
		if ctx.Err() != nil {
			end, err := stop()
			return end, "", false, errors.Join(ctx.Err(), err)
		}
		switch st.State {
		case ContractStateSucceeded:
			return st, "", false, nil
		case ContractStateRunning:
		case ContractStateWaiting:
			if a := st.RequestedAction; a != nil {
				wait := fmt.Sprintf("kind=%s, decider=%s", a.Kind, a.Decider)
				reason, cancelled := benchmarkReason(BenchmarkReasonWaiting, wait), false
				if a.Budget != nil {
					// 残りの額に絞った上限の関門は、試行の成績ではないので取り消す。ステップ自身の上限（StepCapped）は
					// 絞らなくても当たるので、定義の上限と同じに扱う。
					if call.budgetCap > 0 && !a.Budget.StepCapped {
						reason, cancelled = benchmarkReason(BenchmarkReasonRunBudget, wait), true
					} else {
						reason = benchmarkReason(BenchmarkReasonTrialBudget, wait)
					}
				}
				// 実行が落ちて開く待ちは、フローが答えを求めたのではなく、止まったもの。
				if c := st.RunConditions; c != nil && c.Interrupted {
					reason, cancelled = benchmarkReason(BenchmarkReasonFlowStopped, fmt.Sprintf("フローの実行が中断した（%s）: %s", wait, st.Summary)), false
				}
				end, reason, cancelled, err := stopWith(reason, cancelled)
				if end != nil {
					// 時間は待つ所に来るまで（取り消しまでの時間を入れない）。
					keepBenchmarkElapsed(end, st)
				}
				return end, reason, cancelled, err
			}
		case ContractStateFailed, ContractStateCancelled:
			return st, benchmarkReason(BenchmarkReasonFlowStopped, fmt.Sprintf("state=%s: %s", st.State, st.Summary)), false, nil
		default:
			// 正常に終わらずに止まった、終わっていない状態。
			return stopWith(benchmarkReason(BenchmarkReasonFlowStopped, fmt.Sprintf("state=%s: %s", st.State, st.Summary)), false)
		}
		// 走っている試行は、実行の費用の累計が上限に達したら止める。
		if reached {
			return stopWith(BenchmarkReasonRunBudget, true)
		}
		select {
		case <-ctx.Done():
			continue
		case <-time.After(interval):
		}
		out, err := deps.Flows.Status(ctx, input("status", "status", "--workspace", call.place, runID))
		if next := readBenchmarkFlowStatus(out, err, runID); next != nil {
			st, failures = next, 0
			reached = call.record(st)
			continue
		}
		if failures++; failures >= benchmarkStatusFailureLimit && ctx.Err() == nil {
			detail := out.ErrorSummary
			if err != nil {
				detail = err.Error()
			} else if out.Status != nil {
				detail = out.Status.Summary
			}
			return stopWith(benchmarkReason(BenchmarkReasonFlowStopped, "フローの状態を読めない: "+detail), false)
		}
	}
}

// endBenchmarkFlow はフローの実行 runID を取り消し、終わったことを確かめて、終わった状態を返す。
// 確かめられなければ *benchmarkFlowNotEndedError。
func (s *Store) endBenchmarkFlow(ctx context.Context, flows ContractClient, call benchmarkFlowCall, runID string, interval time.Duration) (*ContractStatus, error) {
	detail := ""
	for attempt := 0; attempt < benchmarkStatusFailureLimit; attempt++ {
		if attempt > 0 {
			time.Sleep(interval)
		}
		out, err := flows.Cancel(ctx, call.input(s.flowExecutable, "cancel", "cancel", "--workspace", call.place, runID))
		if end := readBenchmarkFlowStatus(out, err, runID); end != nil && benchmarkFlowEnded(end.State) {
			call.record(end)
			return end, nil
		}
		out, err = flows.Status(ctx, call.input(s.flowExecutable, "status", "status", "--workspace", call.place, runID))
		end := readBenchmarkFlowStatus(out, err, runID)
		if end != nil {
			call.record(end)
			if benchmarkFlowEnded(end.State) {
				return end, nil
			}
			detail = fmt.Sprintf("state=%s: %s", end.State, end.Summary)
		} else if err != nil {
			detail = err.Error()
		} else {
			detail = out.ErrorSummary
		}
	}
	return nil, &benchmarkFlowNotEndedError{runID: runID, detail: detail}
}

// benchmarkFlowRuns は評価の場所にあるフローの実行の識別を返す。
func benchmarkFlowRuns(place string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(place, flywheelDirName, "flow", "runs"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ids := []string{}
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	return ids, nil
}

func recordBenchmarkFlowRunsBefore(call benchmarkFlowCall) error {
	ids, err := benchmarkFlowRuns(call.place)
	if err != nil {
		return err
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(call.dir, benchmarkFlowRunsBeforeFile), data, 0o644)
}

// benchmarkTrialFlowRuns は、試行の場所 dir の試行が始めたフローの実行の識別を返す。識別の記録が無ければ、
// 始める前の一覧に無い実行（試行は 1 つずつ回すので、この試行のもの）。どちらの記録も無ければ、始めていない。
func benchmarkTrialFlowRuns(place, dir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, benchmarkFlowRunIDFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if id := strings.TrimSpace(string(data)); id != "" {
		return []string{id}, nil
	}
	data, err = os.ReadFile(filepath.Join(dir, benchmarkFlowRunsBeforeFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var before []string
	if err := json.Unmarshal(data, &before); err != nil {
		return nil, err
	}
	ids, err := benchmarkFlowRuns(place)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ids, func(id string) bool { return slices.Contains(before, id) }), nil
}

// readBenchmarkFlowStatus は実行 runID の状態を読めたときだけ、その状態を返す。flow のコマンドが記録を読めないときに返す
// failed（フローの名前・ステップ・費用のどれも無い）は、読めた状態ではない。
func readBenchmarkFlowStatus(out ContractLaunchOutput, err error, runID string) *ContractStatus {
	st := out.Status
	if err != nil || out.Result != RunResultSucceeded || st == nil || st.RunID != runID {
		return nil
	}
	if st.State == ContractStateFailed && st.Flow == nil && st.Steps == nil && st.CostUSD == nil {
		return nil
	}
	return st
}

func benchmarkFlowEnded(s ContractState) bool {
	return s == ContractStateSucceeded || s == ContractStateFailed || s == ContractStateCancelled
}

// keepBenchmarkElapsed は、取り消した後の状態 end の時間を、取り消す前の状態 before の時間にする。
func keepBenchmarkElapsed(end, before *ContractStatus) {
	if end.RunConditions == nil || before.RunConditions == nil {
		return
	}
	c := *end.RunConditions
	c.ElapsedMS = before.RunConditions.ElapsedMS
	end.RunConditions = &c
}

func benchmarkStepCost(steps []ContractStep) int64 {
	var cost int64
	for _, sp := range steps {
		if sp.CostUSD != nil {
			cost += usdToMicros(*sp.CostUSD)
		}
	}
	return cost
}

// benchmarkCostRecorder は、読んだフローの状態から試行の費用を残し、実行の費用の累計が上限に達したかを返す関数を作る。
// 途中の費用の記録は次の読み取りでも書けるので、書けなくても試行は続ける。
func (s *Store) benchmarkCostRecorder(ctx context.Context, runID int64, seq int) func(*ContractStatus) bool {
	return func(st *ContractStatus) bool {
		var reached bool
		err := s.db.Write(ctx, func(tx *sql.Tx) (err error) {
			reached, err = addBenchmarkTrialCost(ctx, tx, runID, seq, benchmarkStepCost(st.Steps))
			return err
		})
		return err == nil && reached
	}
}

// addBenchmarkTrialCost は試行の費用を cost にして、前に記録した額から増えた分を実行の累計に足す。費用は減らさない。
// 実行の費用の累計を足し込むのはここだけ。返り値は、累計が上限以上になったか。
func addBenchmarkTrialCost(ctx context.Context, tx *sql.Tx, runID int64, seq int, cost int64) (reached bool, err error) {
	var before sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT cost_usd FROM benchmark_trial WHERE benchmark_run_id = ? AND seq = ?`, runID, seq).Scan(&before); err != nil {
		return false, err
	}
	cost = max(cost, before.Int64)
	if _, err := tx.ExecContext(ctx, `UPDATE benchmark_trial SET cost_usd = ? WHERE benchmark_run_id = ? AND seq = ?`, cost, runID, seq); err != nil {
		return false, err
	}
	err = tx.QueryRowContext(ctx, `UPDATE benchmark_run SET spent_usd = spent_usd + ? WHERE id = ? RETURNING spent_usd >= budget_usd`,
		cost-before.Int64, runID).Scan(&reached)
	return reached, err
}

// finishBenchmarkTrial は試行の結果・費用・時間・手戻りの回数・条件・ステップの記録を残し、費用を実行の累計に足す。
// 費用はステップの cost_usd の合計。
func (s *Store) finishBenchmarkTrial(ctx context.Context, runID int64, seq int, o benchmarkTrialOutcome) error {
	var steps []ContractStep
	var conditions ContractRunConditions
	var rework sql.NullInt64
	var duration sql.NullInt64
	if o.status != nil {
		steps = o.status.Steps
		if c := o.status.RunConditions; c != nil {
			conditions = *c
			rework = sql.NullInt64{Int64: int64(c.ReworkCount), Valid: true}
		}
	}
	if o.duration != nil {
		duration = sql.NullInt64{Int64: max(o.duration.Milliseconds(), 0), Valid: true}
	}
	models, err1 := marshalStringMap(conditions.Models)
	efforts, err2 := marshalStringMap(conditions.Efforts)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var trialID int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM benchmark_trial WHERE benchmark_run_id = ? AND seq = ?`, runID, seq).Scan(&trialID); err != nil {
			return err
		}
		if _, err := addBenchmarkTrialCost(ctx, tx, runID, seq, benchmarkStepCost(steps)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE benchmark_trial SET result = ?, reason = NULLIF(?, ''), duration_ms = ?,
			rework_count = ?, models = ?, efforts = ?, plugin_version = ?, ended_at = ?,
			docker_architecture = ?, docker_mem_total = NULLIF(?, 0) WHERE id = ?`,
			string(o.result), o.reason, duration, rework, models, efforts, conditions.PluginVersion, formatTimestamp(s.currentTime()),
			o.host.Architecture, o.host.MemTotalBytes, trialID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM benchmark_trial_step WHERE benchmark_trial_id = ?`, trialID); err != nil {
			return err
		}
		for _, sp := range steps {
			used := sp.ModelsUsed
			if used == nil {
				used = []string{}
			}
			usedJSON, err := json.Marshal(used)
			if err != nil {
				return err
			}
			var stepCost sql.NullInt64
			if sp.CostUSD != nil {
				stepCost = sql.NullInt64{Int64: usdToMicros(*sp.CostUSD), Valid: true}
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO benchmark_trial_step
				(benchmark_trial_id, seq, step, kind, attempt, state, outcome, started_at, ended_at, cost_usd, cost_unknown, model, models_used,
				 effort, findings_count, engine, provider_usage, cost_estimated)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				trialID, sp.Seq, sp.Step, sp.Kind, sp.Attempt, sp.State, sp.Outcome, sp.StartedAt, sp.EndedAt, stepCost, sp.CostUnknown,
				sp.Model, string(usedJSON), sp.Effort, sp.FindingsCount, sp.Engine, sp.ProviderUsage, sp.CostEstimated); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	return nil
}

func marshalStringMap(m map[string]string) (string, error) {
	if m == nil {
		m = map[string]string{}
	}
	b, err := json.Marshal(m)
	return string(b), err
}
