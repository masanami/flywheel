package core

// このファイルは、ベンチマークの試行を 1 つずつ順に回す規則を持つ（docs/features/benchmark.md「回す範囲と隔離」「記録する条件」）。
//
// 試行は、評価の場所の trials/<回す順>/ に題材のリポジトリ（remote なし）とタスクの文面のファイルを作り、評価の場所を
// --workspace にしたフローを「pull-request のステップに入る前で止める」指定つきで始める。フローが正常に終われば判定の口へ渡し、
// 答えを求めて待つ状態になれば待たずに取り消して未通過にする。判定の試験（BenchmarkCase.Tests）は判定の口へ渡すだけで、
// ディスクには書かない。書くのは benchmark_ で始まる表と評価の場所の下だけ。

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

// 未通過の理由。後ろに補足を足す。
const (
	BenchmarkReasonWaiting     = "答えを待つ所に来た"
	BenchmarkReasonTrialBudget = "試行の費用の上限"
	BenchmarkReasonFlowStopped = "フローが失敗で止まった"
	BenchmarkReasonNotStarted  = "フローを始められなかった"
	BenchmarkReasonNoRepo      = "題材のリポジトリを作れなかった"
	BenchmarkReasonNotJudged   = "判定できなかった"
)

// benchmarkTrialOutcome は回し終えた試行の記録。
type benchmarkTrialOutcome struct {
	result   BenchmarkTrialResult
	reason   string
	status   *ContractStatus // 最後に読めたフローの状態（始められなかったら nil）
	duration *time.Duration  // フローを始めてから終わりの所まで（始められなかったら nil）
}

// RunBenchmark は実行 id の結果の無い試行を回す順に 1 つずつ回し、すべて終われば実行を「終わった」にする。回している間は
// heartbeat を更新する。ctx が取り消されたら、走っているフローを取り消して、その試行の結果を残さずに返る。
// 同じ実行をほかのプロセスが回していれば ErrValidation。フローが終わったことを確かめられなければ、次の試行を始めずに返る。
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
	inputs := map[string][]string{} // フローの名前 → 写しの定義が宣言している入力
	for _, name := range run.Flows {
		v := s.checkFlowDefinitionIn(ctx, deps.Flows, place, 0, name)
		if !v.OK {
			return fmt.Errorf("%w: the copy of the flow %q does not pass the check: %s", ErrValidation, name, v.Error)
		}
		inputs[name] = v.Definition.Inputs
	}
	// 始める前の確かめが通ってから名乗る（起動した側は、名乗る前に終わったら起動の失敗と扱う）。
	if err := announce(); err != nil {
		return err
	}

	for _, trial := range run.Trials {
		if trial.Result != "" {
			continue
		}
		c, ok := cases[trial.CaseID]
		if !ok {
			return fmt.Errorf("%w: the benchmark set %q has no case %q", ErrValidation, set.Name, trial.CaseID)
		}
		if err := s.startBenchmarkTrial(ctx, runID, trial.Seq); err != nil {
			return err
		}
		outcome, err := s.runBenchmarkTrial(ctx, deps, runID, trial, c, inputs[trial.Flow])
		if err != nil {
			return err
		}
		if err := s.finishBenchmarkTrial(ctx, runID, trial.Seq, outcome); err != nil {
			return err
		}
	}
	stop()
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE benchmark_run SET state = ?, heartbeat_at = ? WHERE id = ? AND state = ?`,
			string(BenchmarkStateFinished), formatTimestamp(s.currentTime()), runID, string(BenchmarkStateRunning))
		return err
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	return nil
}

func (s *Store) heartbeatBenchmarkRun(ctx context.Context, runID int64) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE benchmark_run SET heartbeat_at = ? WHERE id = ? AND state IN (?, ?)`,
			formatTimestamp(s.currentTime()), runID, string(BenchmarkStateRunning), string(BenchmarkStateWaitingCycle))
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

// runBenchmarkTrial は試行を 1 つ回して結果を返す。error は ctx の取り消しだけで、ほかの失敗は未通過の結果にする。
func (s *Store) runBenchmarkTrial(ctx context.Context, deps BenchmarkRunDeps, runID int64, trial BenchmarkTrial, c BenchmarkCase, declared []string) (benchmarkTrialOutcome, error) {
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
	st, reason, err := s.driveBenchmarkFlow(ctx, deps, benchmarkFlowCall{
		place: place, dir: dir, repo: repo, flow: trial.Flow,
		// 委譲の子の目印（FLYWHEEL_DELEGATED_RUN）になる、試行の識別。ストアの run の行は作らない。
		delegated: fmt.Sprintf("%s/%d", formatBenchmarkRunID(runID), trial.Seq),
		inputs:    benchmarkFlowInputValues(declared, taskFile, repo, trial.Seq),
		record: func(st *ContractStatus) {
			// 途中の費用の記録は次の読み取りでも書けるので、失敗しても試行は続ける。
			_ = s.recordBenchmarkTrialCost(context.WithoutCancel(ctx), runID, trial.Seq, benchmarkStepCost(st.Steps))
		},
	})
	if err != nil {
		return benchmarkTrialOutcome{}, err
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
		return benchmarkTrialOutcome{}, ctx.Err()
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
	record           func(*ContractStatus) // 状態を読むたびに呼ぶ
}

// driveBenchmarkFlow はフローを始め、終わるか答えを求めて待つ状態になるまで見る。返す reason が空なら、フローは正常に終わった。
// 空でなければ未通過の理由。始められなかったら状態は nil。error は ctx の取り消しか、フローが終わったことを確かめられないこと。
// 状態を返すのは、フローが終わったことを確かめたときだけ。
func (s *Store) driveBenchmarkFlow(ctx context.Context, deps BenchmarkRunDeps, call benchmarkFlowCall) (*ContractStatus, string, error) {
	input := func(name string, args ...string) ContractLaunchInput {
		return ContractLaunchInput{
			Workspace: call.place, WorkDir: call.repo, RunDir: filepath.Join(call.dir, "commands", name),
			Command: append([]string{s.flowExecutable, "flow"}, args...), TimeoutSec: benchmarkCommandTimeoutSec,
		}
	}
	start := []string{"start", call.flow, "--workspace", call.place, "--permission-mode", string(PermissionModeAuto),
		"--delegated-run", call.delegated, "--stop-before-pull-request"}
	for _, kv := range call.inputs {
		start = append(start, "--input", kv)
	}
	out, err := deps.Flows.Start(ctx, input("start", start...))
	if err != nil {
		return nil, err.Error(), ctx.Err()
	}
	st := out.Status
	if st == nil || st.RunID == "" {
		detail := out.ErrorSummary
		if st != nil && st.Summary != "" {
			detail = st.Summary
		}
		return nil, detail, ctx.Err()
	}
	runID := st.RunID
	interval := deps.PollInterval
	if interval <= 0 {
		interval = defaultBenchmarkPollInterval
	}
	// stop はフローを取り消し、終わったことを確かめて、終わった状態を返す。
	stop := func() (*ContractStatus, error) {
		cctx := context.WithoutCancel(ctx)
		detail := ""
		for attempt := 0; attempt < benchmarkStatusFailureLimit; attempt++ {
			if attempt > 0 {
				time.Sleep(interval)
			}
			out, err := deps.Flows.Cancel(cctx, input("cancel", "cancel", "--workspace", call.place, runID))
			if end := readBenchmarkFlowStatus(out, err, runID); end != nil && benchmarkFlowEnded(end.State) {
				call.record(end)
				return end, nil
			}
			out, err = deps.Flows.Status(cctx, input("status", "status", "--workspace", call.place, runID))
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
		return nil, fmt.Errorf("core: cannot confirm that the flow run %s ended after cancelling it: %s", runID, detail)
	}
	// stopWith はフローを止めて、理由つきで返す。
	stopWith := func(reason string) (*ContractStatus, string, error) {
		end, err := stop()
		if err != nil {
			return nil, "", err
		}
		return end, reason, nil
	}
	call.record(st)
	failures := 0
	for {
		if ctx.Err() != nil {
			_, err := stop()
			return nil, "", errors.Join(ctx.Err(), err)
		}
		switch st.State {
		case ContractStateSucceeded:
			return st, "", nil
		case ContractStateRunning:
		case ContractStateWaiting:
			if a := st.RequestedAction; a != nil {
				wait := fmt.Sprintf("kind=%s, decider=%s", a.Kind, a.Decider)
				reason := benchmarkReason(BenchmarkReasonWaiting, wait)
				if a.Budget != nil {
					reason = benchmarkReason(BenchmarkReasonTrialBudget, wait)
				}
				// 実行が落ちて開く待ちは、フローが答えを求めたのではなく、止まったもの。
				if c := st.RunConditions; c != nil && c.Interrupted {
					reason = benchmarkReason(BenchmarkReasonFlowStopped, fmt.Sprintf("フローの実行が中断した（%s）: %s", wait, st.Summary))
				}
				end, reason, err := stopWith(reason)
				if end != nil {
					// 時間は待つ所に来るまで（取り消しまでの時間を入れない）。
					keepBenchmarkElapsed(end, st)
				}
				return end, reason, err
			}
		case ContractStateFailed, ContractStateCancelled:
			return st, benchmarkReason(BenchmarkReasonFlowStopped, fmt.Sprintf("state=%s: %s", st.State, st.Summary)), nil
		default:
			// 正常に終わらずに止まった、終わっていない状態。
			return stopWith(benchmarkReason(BenchmarkReasonFlowStopped, fmt.Sprintf("state=%s: %s", st.State, st.Summary)))
		}
		select {
		case <-ctx.Done():
			continue
		case <-time.After(interval):
		}
		out, err := deps.Flows.Status(ctx, input("status", "status", "--workspace", call.place, runID))
		if next := readBenchmarkFlowStatus(out, err, runID); next != nil {
			st, failures = next, 0
			call.record(st)
			continue
		}
		if failures++; failures >= benchmarkStatusFailureLimit && ctx.Err() == nil {
			detail := out.ErrorSummary
			if err != nil {
				detail = err.Error()
			} else if out.Status != nil {
				detail = out.Status.Summary
			}
			return stopWith(benchmarkReason(BenchmarkReasonFlowStopped, "フローの状態を読めない: "+detail))
		}
	}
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

// recordBenchmarkTrialCost は走っている試行のここまでの費用を残し、増えた分を実行の累計に足す。
func (s *Store) recordBenchmarkTrialCost(ctx context.Context, runID int64, seq int, cost int64) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := addBenchmarkTrialCost(ctx, tx, runID, seq, cost)
		return err
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	return nil
}

// addBenchmarkTrialCost は試行の費用を cost にして、前に記録した額から増えた分を実行の累計に足す。費用は減らさない。
// 記録した後の試行の費用を返す。
func addBenchmarkTrialCost(ctx context.Context, tx *sql.Tx, runID int64, seq int, cost int64) (int64, error) {
	var before sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT cost_usd FROM benchmark_trial WHERE benchmark_run_id = ? AND seq = ?`, runID, seq).Scan(&before); err != nil {
		return 0, err
	}
	cost = max(cost, before.Int64)
	if _, err := tx.ExecContext(ctx, `UPDATE benchmark_trial SET cost_usd = ? WHERE benchmark_run_id = ? AND seq = ?`, cost, runID, seq); err != nil {
		return 0, err
	}
	_, err := tx.ExecContext(ctx, `UPDATE benchmark_run SET spent_usd = spent_usd + ? WHERE id = ?`, cost-before.Int64, runID)
	return cost, err
}

// startBenchmarkTrial は試行を始めた時刻と flywheel の版を残す（status は、始まっていて結果の無い試行を「いま回している」と読む）。
func (s *Store) startBenchmarkTrial(ctx context.Context, runID int64, seq int) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE benchmark_trial SET started_at = ?, ended_at = NULL, cost_usd = NULL, flywheel_version = ?
			WHERE benchmark_run_id = ? AND seq = ?`, formatTimestamp(s.currentTime()), buildFlywheelVersion(), runID, seq)
		return err
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	return nil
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
			rework_count = ?, models = ?, efforts = ?, plugin_version = ?, ended_at = ? WHERE id = ?`,
			string(o.result), o.reason, duration, rework, models, efforts, conditions.PluginVersion, formatTimestamp(s.currentTime()), trialID); err != nil {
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
