package core

// このファイルは、ベンチマークの実行を止める・続きから再開する・待たせる規則を持つ（docs/features/benchmark.md
// 「開発のサイクルとの関係」「費用の上限と時間」「止めて続きから再開」）。周の排他は読むだけで、書き換えない。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"time"
)

var (
	// ErrBenchmarkBudgetRequired は、費用の上限で止めてある実行を、上限を上げる額なしで再開しようとしたこと。
	ErrBenchmarkBudgetRequired = fmt.Errorf("%w: the run was stopped by its budget; resuming it needs a larger budget", ErrValidation)
	// ErrBenchmarkBudgetNotAboveSpent は、再開で指定した上限が費用の累計以下であること。
	ErrBenchmarkBudgetNotAboveSpent = fmt.Errorf("%w: the budget must be larger than what the run has already spent", ErrValidation)

	// errBenchmarkStopRequested は、止める指示を受けて回している context を取り消した理由。
	errBenchmarkStopRequested = errors.New("core: the benchmark run was asked to stop")
)

// defaultBenchmarkStopTimeout は、止める指示の後、回しているプロセスが終わるのを待つ上限。
const defaultBenchmarkStopTimeout = 3 * time.Minute

func benchmarkStopRequested(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), errBenchmarkStopRequested)
}

// benchmarkTurn は始めてよいことになった試行の条件。
type benchmarkTurn struct {
	// budgetCap は 1 試行の費用の上限を実行の残りの額に絞るときの額（USD の 100 万分の 1。0 なら定義の上限のまま）。
	budgetCap int64
}

// awaitBenchmarkTurn は試行 seq を始めてよくなるまで待ち、始めた記録を残す。生きている周の排他がある間は、実行を
// 「サイクル待ち」にして interval ごとに読み直す（待つ間も heartbeat を更新する）。費用の累計が上限に達していれば実行を
// 「止めてある」（理由: 費用の上限）にし、止める指示があれば「止めてある」にする。proceed が偽で error が無ければ、試行を
// 始めずに回すのをやめる。回し手が止まっていた間に別の実行が枠を取っていれば ErrBenchmarkSlotTaken。
// definitionBudgetUSD は試行のフローの定義の limits.budget_usd（無ければ 0）。
//
// 周の排他の確かめと試行を始める記録は 1 つの書き込みで行う。
func (s *Store) awaitBenchmarkTurn(ctx context.Context, runID int64, seq int, definitionBudgetUSD float64, interval time.Duration) (turn benchmarkTurn, proceed bool, err error) {
	for {
		waiting := false
		err = s.db.Write(ctx, func(tx *sql.Tx) error {
			turn, proceed, waiting = benchmarkTurn{}, false, false
			var state string
			var requested sql.NullString
			var budget, spent int64
			if err := tx.QueryRowContext(ctx, `SELECT state, stop_reason, budget_usd, spent_usd FROM benchmark_run WHERE id = ?`, runID).Scan(&state, &requested, &budget, &spent); err != nil {
				return err
			}
			if !BenchmarkState(state).occupiesSlot() {
				return nil
			}
			now := s.currentTime()
			if requested.Valid {
				return setBenchmarkStopped(ctx, tx, runID, BenchmarkStopManual)
			}
			if err := s.checkBenchmarkNotSuperseded(ctx, tx, runID, now); err != nil {
				return err
			}
			if spent >= budget {
				return setBenchmarkStopped(ctx, tx, runID, BenchmarkStopBudget)
			}
			locks, err := loadCycleLocks(ctx, tx, allCycleLockNames)
			if err != nil {
				return err
			}
			next := BenchmarkStateRunning
			if len(liveLocks(locks, now, s.lockStaleThreshold())) > 0 {
				next, waiting = BenchmarkStateWaitingCycle, true
			}
			if _, err := tx.ExecContext(ctx, `UPDATE benchmark_run SET state = ?, heartbeat_at = ? WHERE id = ?`,
				string(next), formatTimestamp(now), runID); err != nil {
				return err
			}
			if waiting {
				return nil
			}
			if limit := usdToMicros(definitionBudgetUSD); limit > 0 && budget-spent < limit {
				turn.budgetCap = budget - spent
			}
			proceed = true
			return startBenchmarkTrial(ctx, tx, runID, seq, turn.budgetCap > 0, now)
		})
		switch {
		case ctx.Err() != nil:
			return benchmarkTurn{}, false, ctx.Err()
		case err != nil:
			if err = classifyReadWriteErr(err); !errors.Is(err, ErrStoreBusy) {
				return benchmarkTurn{}, false, err
			}
		case !waiting:
			return turn, proceed, nil
		}
		select {
		case <-ctx.Done():
			return benchmarkTurn{}, false, ctx.Err()
		case <-time.After(interval):
		}
	}
}

// startBenchmarkTrial は試行の行を始めた状態にする（status は、始まっていて結果の無い試行を「いま回している」と読む）。
// 回し直しでは前の結果とステップの記録を消すので、題材 × 何回目 × フロー の結果は 1 つだけになる。前に使った費用は
// 実行の累計に残る。
func startBenchmarkTrial(ctx context.Context, tx *sql.Tx, runID int64, seq int, narrowed bool, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM benchmark_trial_step WHERE benchmark_trial_id IN
		(SELECT id FROM benchmark_trial WHERE benchmark_run_id = ? AND seq = ?)`, runID, seq); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE benchmark_trial SET result = NULL, reason = NULL, cost_usd = NULL, duration_ms = NULL,
		rework_count = NULL, budget_narrowed = ?, models = '{}', efforts = '{}', plugin_version = '', flywheel_version = ?,
		started_at = ?, ended_at = NULL WHERE benchmark_run_id = ? AND seq = ?`,
		narrowed, buildFlywheelVersion(), formatTimestamp(now), runID, seq)
	return err
}

// checkBenchmarkNotSuperseded は、実行 runID の heartbeat が回収の時間より古くなっていて（機械の休止など）、その間に
// 別の実行が枠を取っていれば ErrBenchmarkSlotTaken を返す。そのときは heartbeat を更新せず、次の試行も始めない。
func (s *Store) checkBenchmarkNotSuperseded(ctx context.Context, tx *sql.Tx, runID int64, now time.Time) error {
	var heartbeat string
	if err := tx.QueryRowContext(ctx, `SELECT heartbeat_at FROM benchmark_run WHERE id = ?`, runID).Scan(&heartbeat); err != nil {
		return err
	}
	at, err := parseTimestamp(heartbeat)
	if err != nil || now.Sub(at) <= s.lockStaleThreshold() {
		return err
	}
	return s.checkBenchmarkSlot(ctx, tx, runID, now)
}

// setBenchmarkStopped は「実行中」か「サイクル待ち」の実行を「止めてある」にする。ほかの状態の実行は変えない。
// 止める指示（回っている間の stop_reason）があれば、その理由を残す。走っているフローが無いときにだけ呼ぶ。
func setBenchmarkStopped(ctx context.Context, tx *sql.Tx, runID int64, reason BenchmarkStopReason) error {
	_, err := tx.ExecContext(ctx, `UPDATE benchmark_run SET state = ?, stop_reason = COALESCE(stop_reason, ?) WHERE id = ? AND state IN (?, ?)`,
		string(BenchmarkStateStopped), string(reason), runID, string(BenchmarkStateRunning), string(BenchmarkStateWaitingCycle))
	return err
}

func (s *Store) markBenchmarkStopped(ctx context.Context, runID int64, reason BenchmarkStopReason) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error { return setBenchmarkStopped(ctx, tx, runID, reason) })
	if err != nil {
		return classifyReadWriteErr(err)
	}
	return nil
}

// watchBenchmarkStop は interval ごとに実行を読み、止める指示があるか「止めてある」になったら、cancel を
// errBenchmarkStopRequested で呼ぶ。返す関数は見張りを終えて、goroutine の終了を待つ。
func (s *Store) watchBenchmarkStop(ctx context.Context, runID int64, interval time.Duration, cancel context.CancelCauseFunc) (unwatch func()) {
	ctx, done := context.WithCancel(ctx)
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
			}
			var state string
			var requested sql.NullString
			err := s.db.Read(ctx, func(tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `SELECT state, stop_reason FROM benchmark_run WHERE id = ?`, runID).Scan(&state, &requested)
			})
			if err == nil && (requested.Valid || BenchmarkState(state) == BenchmarkStateStopped) {
				cancel(errBenchmarkStopRequested)
				return
			}
		}
	}()
	return func() {
		done()
		<-stopped
	}
}

// closeOpenBenchmarkTrials は、始まっていて結果の無い試行（回すプロセスが落ちて残ったもの）を取り消した試行にする。
// 走り続けているフローがあれば取り消し、そこまでの費用を実行の累計に足す。呼ぶのは、回す排他を持っているときだけ。
func (s *Store) closeOpenBenchmarkTrials(ctx context.Context, flows ContractClient, runID int64, interval time.Duration) error {
	var open []int
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		trials, err := loadBenchmarkTrials(ctx, tx, runID)
		for _, t := range trials {
			if t.Result == "" && t.StartedAt != nil {
				open = append(open, t.Seq)
			}
		}
		return err
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	place := s.benchmarkPlace(runID)
	for _, seq := range open {
		dir := filepath.Join(place, "trials", strconv.Itoa(seq))
		outcome := benchmarkTrialOutcome{result: BenchmarkTrialCancelled, reason: BenchmarkReasonCutOff}
		flowRuns, err := benchmarkTrialFlowRuns(place, dir)
		if err != nil {
			return fmt.Errorf("%w: find the flow run of trial %d: %w", ErrStoreError, seq, err)
		}
		for _, flowRunID := range flowRuns {
			call := benchmarkFlowCall{place: place, dir: dir, repo: filepath.Join(dir, "repo"), record: s.benchmarkCostRecorder(ctx, runID, seq)}
			if outcome.status, err = s.endBenchmarkFlow(ctx, flows, call, flowRunID, interval); err != nil {
				return err
			}
		}
		if err := s.finishBenchmarkTrial(ctx, runID, seq, outcome); err != nil {
			return err
		}
	}
	return nil
}

// BenchmarkStopDeps は StopBenchmarkRun が外界に触れる口。
type BenchmarkStopDeps struct {
	Flows ContractClient
	// PollInterval は回しているプロセスが終わったかを読む間隔（0 なら既定）。
	PollInterval time.Duration
	// Timeout は回しているプロセスが終わるのを待つ上限（0 なら既定）。
	Timeout time.Duration
}

// StopBenchmarkRun は実行 id に止める指示を残し、走っているフローの実行が取り消されたことを確かめてから「止めてある」
// （理由: 手で止めた）にする。それまで実行は枠を占めたまま。回しているプロセスは指示を読んで、走っている試行を取り消して
// 終わる。プロセスがいなければ、ここで取り消す。
// 終わった実行と、費用の上限で止めてある実行は ErrValidation（理由を書き換えると、上限を上げずに再開できてしまう）。
// 手で止めてある実行は、取り消しの残りがあれば片づける。
func (s *Store) StopBenchmarkRun(ctx context.Context, deps BenchmarkStopDeps, id string) error {
	if deps.Flows == nil {
		return fmt.Errorf("%w: stopping a benchmark needs the flow commands", ErrValidation)
	}
	runID, ok := parseBenchmarkRunID(id)
	if !ok {
		return fmt.Errorf("%w: benchmark run %q", ErrNotFound, id)
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var state string
		var reason sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT state, stop_reason FROM benchmark_run WHERE id = ?`, runID).Scan(&state, &reason)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: benchmark run %q", ErrNotFound, id)
		}
		if err != nil {
			return err
		}
		switch {
		case BenchmarkState(state) == BenchmarkStateFinished:
			return fmt.Errorf("%w: benchmark run %s has already finished", ErrValidation, id)
		case BenchmarkState(state) == BenchmarkStateStopped && BenchmarkStopReason(reason.String) == BenchmarkStopBudget:
			return fmt.Errorf("%w: benchmark run %s is already stopped by its budget", ErrValidation, id)
		}
		_, err = tx.ExecContext(ctx, `UPDATE benchmark_run SET stop_reason = ? WHERE id = ? AND state IN (?, ?)`,
			string(BenchmarkStopManual), runID, string(BenchmarkStateRunning), string(BenchmarkStateWaitingCycle))
		return err
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	interval, timeout := deps.PollInterval, deps.Timeout
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}
	if timeout <= 0 {
		timeout = defaultBenchmarkStopTimeout
	}
	deadline := time.After(timeout)
	for {
		_, unlock, err := s.lockBenchmarkRunner(runID)
		if err == nil {
			defer unlock()
			if err := s.closeOpenBenchmarkTrials(ctx, deps.Flows, runID, interval); err != nil {
				return err
			}
			return s.markBenchmarkStopped(ctx, runID, BenchmarkStopManual)
		}
		if !errors.Is(err, ErrValidation) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return fmt.Errorf("%w: %s was asked to stop, but the process running it has not ended yet; run stop again", ErrValidation, id)
		case <-time.After(interval):
		}
	}
}

// BenchmarkResumeInput は ResumeBenchmarkRun の入力。
type BenchmarkResumeInput struct {
	// BudgetUSD は新しい費用の上限。nil なら上限を変えない。
	BudgetUSD *float64
}

// CheckBenchmarkResume は実行 id を続きから再開できるかを、何も書かずに確かめて、いまの実行を返す。
// 利用者に確認を求める前に使う。
func (s *Store) CheckBenchmarkResume(ctx context.Context, id string, in BenchmarkResumeInput) (*BenchmarkRun, error) {
	runID, ok := parseBenchmarkRunID(id)
	if !ok {
		return nil, fmt.Errorf("%w: benchmark run %q", ErrNotFound, id)
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		_, err := s.checkBenchmarkResume(ctx, tx, runID, in, s.currentTime())
		return err
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return s.GetBenchmarkRun(ctx, id)
}

// ResumeBenchmarkRun は「止めてある」か「中断」の実行を「実行中」にする。試行は回さない（呼んだ側が RunBenchmark を呼ぶ）。
//
// 次のときは何も変えず ErrValidation を返す: 実行が終わっている・回っている／別の実行が枠を占めている
// （ErrBenchmarkSlotTaken）／新しい上限が費用の累計以下（ErrBenchmarkBudgetNotAboveSpent）／費用の上限で止めてある実行に
// 新しい上限が無い（ErrBenchmarkBudgetRequired）／回すプロセスがまだ残っている。
func (s *Store) ResumeBenchmarkRun(ctx context.Context, id string, in BenchmarkResumeInput) (*BenchmarkRun, error) {
	if _, err := s.CheckBenchmarkResume(ctx, id, in); err != nil {
		return nil, err
	}
	runID, _ := parseBenchmarkRunID(id) // 上の確かめを通っている
	_, unlock, err := s.lockBenchmarkRunner(runID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		now := s.currentTime()
		budget, err := s.checkBenchmarkResume(ctx, tx, runID, in, now)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE benchmark_run SET state = ?, stop_reason = NULL, budget_usd = ?, heartbeat_at = ? WHERE id = ?`,
			string(BenchmarkStateRunning), budget, formatTimestamp(now), runID)
		return err
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return s.GetBenchmarkRun(ctx, id)
}

// checkBenchmarkResume は再開できるかを確かめて、再開した後の費用の上限（USD の 100 万分の 1）を返す。
func (s *Store) checkBenchmarkResume(ctx context.Context, tx *sql.Tx, runID int64, in BenchmarkResumeInput, now time.Time) (int64, error) {
	id := formatBenchmarkRunID(runID)
	runs, err := s.queryBenchmarkRuns(ctx, tx, `WHERE id = ?`, runID)
	if err != nil {
		return 0, err
	}
	if len(runs) == 0 {
		return 0, fmt.Errorf("%w: benchmark run %q", ErrNotFound, id)
	}
	run := runs[0]
	if state := s.readBenchmarkState(run.State, run.HeartbeatAt, now); state != BenchmarkStateStopped && state != BenchmarkStateInterrupted {
		return 0, fmt.Errorf("%w: benchmark run %s is %s; only a stopped or interrupted run can be resumed", ErrValidation, id, state)
	}
	if err := s.checkBenchmarkSlot(ctx, tx, runID, now); err != nil {
		return 0, err
	}
	if in.BudgetUSD == nil {
		if run.State == BenchmarkStateStopped && run.StopReason == BenchmarkStopBudget {
			return 0, fmt.Errorf("%w (%s has spent %v USD of %v USD)", ErrBenchmarkBudgetRequired, id, run.SpentUSD, run.BudgetUSD)
		}
		return usdToMicros(run.BudgetUSD), nil
	}
	budget := *in.BudgetUSD
	if !(budget > 0 && budget < maxBenchmarkBudgetUSD) {
		return 0, fmt.Errorf("%w: the budget of a benchmark run must be a positive number of USD, got %v", ErrValidation, budget)
	}
	if usdToMicros(budget) <= usdToMicros(run.SpentUSD) {
		return 0, fmt.Errorf("%w (%s has spent %v USD)", ErrBenchmarkBudgetNotAboveSpent, id, run.SpentUSD)
	}
	return usdToMicros(budget), nil
}
