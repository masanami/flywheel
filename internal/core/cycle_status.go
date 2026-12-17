package core

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// CycleState はサイクルの実行の状態（UI の「1 周回す」の表示用）。
type CycleState string

// CycleState の 3 値。
const (
	CycleStateIdle    CycleState = "idle"
	CycleStateRunning CycleState = "running"
	CycleStateStale   CycleState = "stale"
)

// CycleStatus は ReadCycleStatus の結果。
type CycleStatus struct {
	State CycleState
	Scope *CycleScope
	// LockHeld はサイクルの排他ロックの行があること（heartbeat の新旧によらない）。
	LockHeld bool
	// CycleLastValues は側を問わない値（側を持たない周を含む）。
	CycleLastValues
	// Running は走っているサイクル（State が running のとき）の様子。複数の側が走っていれば allCycleLockNames の順で最初の側。走っていなければ nil。
	Running *RunningCycle
	// Sides は計画の側・実行の側・振り返りの側の順の 3 要素。
	Sides        []CycleSideStatus
	SharedBudget CycleSharedBudget
}

// CycleLastValues は最後の周の値。個別の操作の周は数えない。
type CycleLastValues struct {
	// LastStartedAt は周のうち ID が最大のものの開始時刻。LastEndedAt・LastResult は終了した周のうち ID が最大のものの値。
	// 該当が無ければ nil。
	LastStartedAt *time.Time
	LastEndedAt   *time.Time
	LastResult    *CycleResult
	// LastEndReason は LastEndedAt の周の終わった理由（過去の行・理由の無い周は nil）。
	LastEndReason *CycleEndReason
	// LastSpentUSD は LastEndedAt の周の使った額（終わった周が無ければ 0）。
	LastSpentUSD float64
}

// CycleSideStatus は側 1 つの状況。State はその側の排他だけで決め、CycleLastValues はその側の周だけから読む
// （側を持たない周はどの側にも入れない）。
type CycleSideStatus struct {
	Side  CycleSide
	State CycleState
	// Running はその側の排他を持つ周の様子。走っていなければ nil。
	Running *RunningCycle
	CycleLastValues
}

// CycleSharedBudget は 3 つの側で共有する費用の上限の様子。
type CycleSharedBudget struct {
	// LimitUSD は宣言の cycle_budget_usd（宣言が不備で読めなければ nil）。
	LimitUSD *float64
	// SpentUSD・ReservedUSD は開いているすべての側の周の、使った額・予約額の合計。
	SpentUSD    float64
	ReservedUSD float64
	// HaltedBy はいま効いている止まりの印の理由（無ければ空）。
	HaltedBy CycleEndReason
}

// WatchState はサイクルが見ている実行の様子（表示の区分。core が決める）。
type WatchState string

// WatchState の 3 値。working は同時に走らせる数に数える実行、waiting_owner はオーナーの回答か承認を待つ実行
// （課題が保留・完了確認待ち）、verifying はそのどちらでもない終わっていない実行。
const (
	WatchStateWorking      WatchState = "working"
	WatchStateVerifying    WatchState = "verifying"
	WatchStateWaitingOwner WatchState = "waiting_owner"
)

// WatchStateValues は WatchState の閉集合の全値を返す。
func WatchStateValues() []WatchState {
	return []WatchState{WatchStateWorking, WatchStateVerifying, WatchStateWaitingOwner}
}

// WatchedRun はサイクルが見ている、終わっていない実行 1 件。
type WatchedRun struct {
	ChallengeID  string
	TaskID       string // タスクに結び付かない実行では空。
	Title        string // タスクの題名（タスクに結び付かない実行では課題の題名）。
	State        WatchState
	RunStartedAt time.Time
	SpentUSD     float64
}

// RunningCycle は走っているサイクルの様子。
type RunningCycle struct {
	StartedAt  time.Time
	Trigger    string
	Rounds     int
	ActiveRuns int
	// MaxParallelRuns は宣言の同時に動かす数。宣言を読めないとき（SettingsError が空でない）は 0 で、意味を持たない。
	MaxParallelRuns int
	// SettingsError は宣言を読めない理由（読めるときは空）。サイクルは最後に読めた値で動き続けるが、
	// このコマンドは別のプロセスでその値を知らないので、件数は出さない。
	SettingsError string
	SpentUSD      float64
	// BudgetUSD は次の起動の判定に使うサイクル 1 回の上限（宣言の額）。宣言を読めないとき（SettingsError が空でない）は nil で、
	// 額を出さない（このコマンドは別のプロセスで、サイクルが最後に読めた値を知らない）。
	BudgetUSD     *float64
	Watching      []WatchedRun
	StopRequested bool
}

// notIndividualOpFilter は個別の操作（run・classify --auto・plan --auto・verify --auto・improve・learn・op exec）の周を
// 除く条件。トリガーの値は internal/cli の各コマンドの Trigger に固定されている。手動の improve・learn・
// op exec も個別の操作として除く。
const notIndividualOpFilter = `trigger NOT IN ('run', 'classify --auto', 'plan --auto', 'verify --auto', 'improve', 'learn', '` + ReleaseExecTriggerOpExec + `')`

// ReadCycleStatus はサイクルの排他ロックと周の記録を読んで状態を導く。古いロックの回収・
// ロックの保持者の周の終了・止まった run の回収はしない（回収は次の cycle の BeginCycle が行う）。書くのは、終わりの記録が
// 無いまま止まった周（保持者でなく、終わっていない run が無く、動いているプロセスが無いもの。findOrphanCycleIDs）を
// 中断で閉じることだけで、閉じる対象が無ければ書き込みを取らない。
//
// state は周の排他だけで決める（cycleStateOf。トップは allCycleLockNames の全部、側はその側の排他だけ）。
// トップの Running は、生きている排他のうち allCycleLockNames の順で最初のものの周。
func (s *Store) ReadCycleStatus(ctx context.Context) (*CycleStatus, error) {
	now := s.currentTime()
	threshold := s.lockStaleThreshold()
	out := &CycleStatus{}
	// 終わりの記録が無いまま止まった周（動いているプロセスが無いもの）を中断で閉じる。閉じる対象があるかを、閉じるときと
	// 同じ判定（findOrphanCycleIDs）で先に読んで確かめ、対象が無ければ書き込みの口（BEGIN IMMEDIATE）を取らない。
	var orphans []int64
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		ids, err := s.findOrphanCycleIDs(ctx, tx, now)
		orphans = ids
		return err
	}); err != nil {
		return nil, classifyReadWriteErr(err)
	}
	if len(orphans) > 0 {
		if err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := s.reapOrphanCycles(ctx, tx, now)
			return err
		}); err != nil {
			return nil, classifyReadWriteErr(err)
		}
	}
	// 宣言は、走っているとき（同時に走らせる数の上限）にだけ必須にする（宣言が不備でも、state・last_* は読める）。
	decl, declErr := LoadAgentDeclaration(s.workspace)
	if declErr == nil {
		limit := decl.CycleBudgetUSD
		out.SharedBudget.LimitUSD = &limit
	}
	// 走っている間に出す上限は、周の記録の額（次の起動までは古いことがある）ではなく、宣言の額。判定と同じ額にそろえる。
	var declBudget *float64
	if declErr == nil {
		b := decl.CycleBudgetUSD
		declBudget = &b
	}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		scope, err := readCycleScopeTx(ctx, tx)
		if err != nil {
			return err
		}
		out.Scope = &scope.CycleScope

		running := func(names []string) (CycleState, *RunningCycle, error) {
			locks, err := loadCycleLocks(ctx, tx, names)
			if err != nil {
				return "", nil, err
			}
			state, live := cycleStateOf(locks, now, threshold)
			if state != CycleStateRunning {
				return state, nil, nil
			}
			maxParallel := 0
			if declErr == nil {
				maxParallel = decl.MaxParallelRuns
			}
			r, err := readRunningCycle(ctx, tx, live[0].Holder, maxParallel, declBudget)
			if r != nil && declErr != nil {
				r.SettingsError = declErr.Error()
			}
			return state, r, err
		}
		locks, err := loadCycleLocks(ctx, tx, allCycleLockNames)
		if err != nil {
			return err
		}
		out.LockHeld = len(locks) > 0
		if out.State, out.Running, err = running(allCycleLockNames); err != nil {
			return err
		}
		if out.CycleLastValues, err = readLastCycleValues(ctx, tx, CycleSideNone); err != nil {
			return err
		}

		out.Sides = nil
		for _, side := range []CycleSide{CycleSidePlan, CycleSideExec, CycleSideRetro} {
			st := CycleSideStatus{Side: side}
			if st.State, st.Running, err = running([]string{cycleLockNameFor(side)}); err != nil {
				return err
			}
			if st.CycleLastValues, err = readLastCycleValues(ctx, tx, side); err != nil {
				return err
			}
			out.Sides = append(out.Sides, st)
		}

		spent, reserved, err := sharedUsageTx(ctx, tx)
		if err != nil {
			return err
		}
		out.SharedBudget.SpentUSD, out.SharedBudget.ReservedUSD = microsToUSD(spent), microsToUSD(reserved)
		out.SharedBudget.HaltedBy, err = sharedHaltTx(ctx, tx)
		return err
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return out, nil
}

// cycleStateOf は排他の行から状態と生きている排他を返す。どれかの heartbeat_at が閾値（300 秒。BeginCycle の回収と同じ値）以内なら
// running、どれもそれより古ければ stale（保持者のプロセスの生死は見ない）、行が無ければ idle（終了していない周の有無は数えない）。
func cycleStateOf(locks []*lockRow, now time.Time, threshold time.Duration) (CycleState, []*lockRow) {
	live := liveLocks(locks, now, threshold)
	switch {
	case len(live) > 0:
		return CycleStateRunning, live
	case len(locks) > 0:
		return CycleStateStale, nil
	}
	return CycleStateIdle, nil
}

// readLastCycleValues は側 side の最後の周の値を読む（CycleSideNone は側を問わない）。
func readLastCycleValues(ctx context.Context, tx *sql.Tx, side CycleSide) (CycleLastValues, error) {
	var out CycleLastValues
	cond, args := notIndividualOpFilter, []any{}
	if side != CycleSideNone {
		cond, args = cond+` AND side = ?`, append(args, string(side))
	}
	// ID は整数の主キー（表示は "Y-<n>"）なので、最大は整数で比べる。
	latest, err := scanOptionalCycle(tx.QueryRowContext(ctx, cycleSelectColumns+` WHERE `+cond+` ORDER BY id DESC LIMIT 1`, args...))
	if err != nil {
		return out, err
	}
	if latest != nil {
		t := latest.StartedAt
		out.LastStartedAt = &t
	}
	ended, err := scanOptionalCycle(tx.QueryRowContext(ctx, cycleSelectColumns+` WHERE ended_at IS NOT NULL AND `+cond+` ORDER BY id DESC LIMIT 1`, args...))
	if err != nil || ended == nil {
		return out, err
	}
	e := *ended.EndedAt
	r := ended.Result
	out.LastEndedAt, out.LastResult, out.LastSpentUSD = &e, &r, microsToUSD(ended.SpentUSD)
	if ended.EndReason != "" {
		er := CycleEndReason(ended.EndReason)
		out.LastEndReason = &er
	}
	return out, nil
}

func scanOptionalCycle(row interface{ Scan(dest ...any) error }) (*cycleRow, error) {
	c, err := scanCycleRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

// readRunningCycle は排他を持つ周 holder（"Y-<n>"）の様子を読む。周の記録が無ければ nil。
func readRunningCycle(ctx context.Context, tx *sql.Tx, holder string, maxParallel int, budgetUSD *float64) (*RunningCycle, error) {
	id, ok := parseCycleID(holder)
	if !ok {
		return nil, nil
	}
	c, err := scanOptionalCycle(tx.QueryRowContext(ctx, cycleSelectColumns+` WHERE id = ?`, id))
	if err != nil || c == nil {
		return nil, err
	}
	var stop sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT stop_requested_at FROM cycle WHERE id = ?`, id).Scan(&stop); err != nil {
		return nil, err
	}
	watching, err := readWatchedRuns(ctx, tx)
	if err != nil {
		return nil, err
	}
	// 作業中の件数は、同時に走らせる数の判定（スケジューラ）と同じ数え方の 1 か所に任せる。
	active, err := activeDelegationCount(ctx, tx)
	if err != nil {
		return nil, err
	}
	// 使った額は、その周の終わっている run の費用の合計（周の記録の spent_usd は、周が終わるときにだけ書かれる）。
	spent, err := cycleSpentMicros(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return &RunningCycle{
		StartedAt: c.StartedAt, Trigger: c.Trigger, Rounds: c.Rounds, ActiveRuns: active, MaxParallelRuns: maxParallel,
		SpentUSD: microsToUSD(spent), BudgetUSD: budgetUSD, Watching: watching,
		StopRequested: stop.Valid,
	}, nil
}

// readWatchedRuns は終わっていない実行（委譲の run・終わっていない契約の run）を、課題とタスクの組ごとに 1 件、
// 実行の始まった順に返す。working は activeDelegationCount の数え方と同じ条件（同時に走らせる数に数える実行）。
func readWatchedRuns(ctx context.Context, tx *sql.Tx) ([]WatchedRun, error) {
	const q = `
SELECT challenge_id, task_id, title, started_at, cost, working, owner_wait FROM (
  SELECT r.challenge_id AS challenge_id, r.task_id AS task_id, COALESCE(t.title, c.title) AS title, r.started_at AS started_at,
         COALESCE(r.cost_usd, 0) AS cost, 1 AS working, 0 AS owner_wait, r.id AS seq
    FROM run r JOIN challenge c ON c.id = r.challenge_id LEFT JOIN task t ON t.id = r.task_id
   WHERE r.kind = 'delegate' AND r.result IS NULL AND c.status NOT IN ` + terminalChallengeStatuses + `
  UNION ALL
  SELECT k.challenge_id, k.task_id, COALESCE(t.title, c.title), k.started_at, k.cost_usd,
         CASE WHEN NOT ` + contractRunReviewWaitWhere + ` AND NOT ` + ownerWaitContractRunWhere + ` AND NOT ` + endRecordedContractRunWhere + ` THEN 1 ELSE 0 END,
         CASE WHEN c.status IN ('awaiting_human', 'awaiting_completion_approval') THEN 1 ELSE 0 END, k.id
    FROM contract_run k JOIN challenge c ON c.id = k.challenge_id LEFT JOIN task t ON t.id = k.task_id
   WHERE k.ended_at IS NULL AND ` + notTerminalContractRunWhere + `
  UNION ALL
  SELECT r.challenge_id, r.task_id, COALESCE(t.title, c.title), r.started_at, COALESCE(r.cost_usd, 0), 1, 0, r.id
    FROM run r JOIN challenge c ON c.id = r.challenge_id LEFT JOIN task t ON t.id = r.task_id
   WHERE r.kind = 'contract' AND r.result IS NULL AND c.status NOT IN ` + terminalChallengeStatuses + `
) ORDER BY started_at, seq`
	rows, err := tx.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []WatchedRun{}
	seen := map[[2]int64]int{}
	for rows.Next() {
		var (
			cid                   int64
			taskID                sql.NullInt64
			title, startedAt      string
			cost                  int64
			working, ownerWaiting int
		)
		if err := rows.Scan(&cid, &taskID, &title, &startedAt, &cost, &working, &ownerWaiting); err != nil {
			return nil, err
		}
		started, err := parseTimestamp(startedAt)
		if err != nil {
			return nil, err
		}
		w := WatchedRun{ChallengeID: formatChallengeID(cid), Title: title, RunStartedAt: started, SpentUSD: microsToUSD(cost)}
		if taskID.Valid {
			w.TaskID = formatTaskID(taskID.Int64)
		}
		switch {
		case working == 1:
			w.State = WatchStateWorking
		case ownerWaiting == 1:
			w.State = WatchStateWaitingOwner
		default:
			w.State = WatchStateVerifying
		}
		// 課題とタスクの組ごとに 1 件（契約の実行は同時に走らせる数の数え方と同じく組ごとに 1 と見る。件数 active_runs は数え方の 1 か所の値を使う）。
		key := [2]int64{cid, taskID.Int64}
		if i, dup := seen[key]; dup {
			if out[i].State != WatchStateWorking && w.State == WatchStateWorking {
				out[i].State = WatchStateWorking
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, w)
	}
	return out, rows.Err()
}

// CycleStopResult は RequestCycleStop の結果。
type CycleStopResult struct {
	// Requested は走っているサイクルの記録へ止める指示（stop_requested_at）を書いたこと。
	// 走っているサイクルが無い（排他が無い・heartbeat が回収の時間を過ぎている）ときは false で、何も書かない。
	Requested bool
	// CycleID は止める指示を書いたサイクル（Requested が true のとき）。複数なら CycleIDs の先頭。
	CycleID string
	// CycleIDs は止める指示を書いたサイクルの全部。
	CycleIDs []string
}

// RequestCycleStop は、周の排他を持っているサイクル（heartbeat が回収の時間以内）の記録の stop_requested_at に時刻を書く。
// side を指定すればその側の排他の持ち主の周（flywheel run の周を含む）だけに、CycleSideNone なら走っている全部（allCycleLockNames の順）に
// 書く。知らない側は ErrValidation。走っているサイクルが無ければ何も書かずに Requested=false を返す（エラーにしない）。
// すでに止める指示があれば時刻を書き換えない。委譲先の実行は取り消さない。
func (s *Store) RequestCycleStop(ctx context.Context, side CycleSide) (*CycleStopResult, error) {
	if !side.validOrNone() {
		return nil, ErrValidation
	}
	names := allCycleLockNames
	if side != CycleSideNone {
		names = []string{cycleLockNameFor(side)}
	}
	now := s.currentTime()
	threshold := s.lockStaleThreshold()
	out := &CycleStopResult{}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		*out = CycleStopResult{}
		locks, err := loadCycleLocks(ctx, tx, names)
		if err != nil {
			return err
		}
		for _, lock := range liveLocks(locks, now, threshold) {
			id, ok := parseCycleID(lock.Holder)
			if !ok {
				continue
			}
			res, err := tx.ExecContext(ctx, `UPDATE cycle SET stop_requested_at = COALESCE(stop_requested_at, ?) WHERE id = ? AND ended_at IS NULL`, formatTimestamp(now), id)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				out.CycleIDs = append(out.CycleIDs, formatCycleID(id))
			}
		}
		if len(out.CycleIDs) > 0 {
			out.Requested, out.CycleID = true, out.CycleIDs[0]
		}
		return nil
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return out, nil
}
