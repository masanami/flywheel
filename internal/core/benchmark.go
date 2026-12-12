package core

// このファイルは、ベンチマークの実行を作る規則を持つ（docs/features/benchmark.md）。読む側は benchmark_read.go、
// 定義の確かめと写しは benchmark_definition.go。
//
// ベンチマークの実行は、課題・タスク・run・承認・保留・作業ログを作らない・変えない。書くのは benchmark_ で始まる表と、
// ワークスペースの .flywheel/benchmark/ の下と .flywheel/.gitignore の benchmark/ の行だけ（そのため作業ログを残す mutate を通さない）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"time"
)

// BenchmarkState はベンチマークの実行の状態。
type BenchmarkState string

// ベンチマークの実行の状態の値。
const (
	BenchmarkStateRunning      BenchmarkState = "running"       // 実行中
	BenchmarkStateWaitingCycle BenchmarkState = "waiting_cycle" // サイクル待ち
	BenchmarkStateStopped      BenchmarkState = "stopped"       // 止めてある
	BenchmarkStateFinished     BenchmarkState = "finished"      // 終わった
	// BenchmarkStateInterrupted は中断。ストアには書かず、読むときにだけ現れる（readBenchmarkState）。
	BenchmarkStateInterrupted BenchmarkState = "interrupted"
)

// occupiesSlot は、同じワークスペースに 1 つだけ置ける枠を占める状態か。
func (s BenchmarkState) occupiesSlot() bool {
	return s == BenchmarkStateRunning || s == BenchmarkStateWaitingCycle
}

// BenchmarkStopReason は「止めてある」理由。
type BenchmarkStopReason string

// 「止めてある」理由の値。
const (
	BenchmarkStopManual BenchmarkStopReason = "manual" // 手で止めた
	BenchmarkStopBudget BenchmarkStopReason = "budget" // 費用の上限
)

// BenchmarkTrialResult は試行の結果。空はまだ結果が無い。
type BenchmarkTrialResult string

// 試行の結果の値。
const (
	BenchmarkTrialPassed    BenchmarkTrialResult = "passed"    // 通過
	BenchmarkTrialFailed    BenchmarkTrialResult = "failed"    // 未通過
	BenchmarkTrialCancelled BenchmarkTrialResult = "cancelled" // 取り消した試行
)

// BenchmarkSet は題材の組。Version は組の中身が変われば変わる。Repeats は 1 つの題材を 1 つのフローで回す回数。
type BenchmarkSet struct {
	Name    string
	Version string
	// SourceURL・SourceCommit は題材の配布元のリポジトリと、取ったコミット。
	SourceURL    string
	SourceCommit string
	Repeats      int
	Cases        []BenchmarkCase
}

// BenchmarkCase は題材 1 つ。
type BenchmarkCase struct {
	ID       string
	Language string
	// Repo は題材のリポジトリの取得元（git が fetch できる URL かパス）、BaseCommit は起点のコミット。
	Repo       string
	BaseCommit string
	// Prompt は課題の文。タスクの文面のファイルにしてフローへ渡す。
	Prompt string
	// Image・ImageDigest・Platform は判定の試験を走らせるコンテナのイメージ。
	Image       string
	ImageDigest string
	Platform    string
	// Tests は判定の試験のファイル。判定の口へ渡すだけで、評価の場所・作業ツリー・タスクの文面には書かない。
	Tests []BenchmarkFile
	// JudgeCommand は判定の試験の走らせ方（空白で区切ったコマンド）、PassRule は通過の決め方。
	JudgeCommand string
	PassRule     string
	// TimeoutSec は判定のコマンドの時間の上限（イメージの取得は数えない）。
	TimeoutSec int
	// Network・CPUs・MemoryMB は判定のコンテナの条件。
	Network  string
	CPUs     int
	MemoryMB int
	// UpstreamLicense は元のプロジェクトのライセンスの名前と表示の文。
	UpstreamLicense string
}

// BenchmarkFile は判定の試験のファイル 1 つ（Path は判定のコンテナの /tests/ の下の相対パス）。
type BenchmarkFile struct {
	Path    string
	Content []byte
}

// imageRef は digest で固定したイメージの指し方。
func (c BenchmarkCase) imageRef() string {
	if c.ImageDigest == "" {
		return c.Image
	}
	return c.Image + "@" + c.ImageDigest
}

// BenchmarkSetSource は題材の組を名前で引く口。
type BenchmarkSetSource interface {
	BenchmarkSet(name string) (BenchmarkSet, bool)
}

// CreateBenchmarkRunInput は CreateBenchmarkRun の入力。
type CreateBenchmarkRunInput struct {
	// Flows は回すフローの名前（1 つ以上。この順に試行を並べる）。
	Flows []string
	// SetName は題材の組の名前。
	SetName string
	// BudgetUSD は費用の上限（正の数が必須。既定の値は無い）。
	BudgetUSD float64
}

// benchmarkSchemaVersion はベンチマークの 3 つの表を足したスキーマの版。
const benchmarkSchemaVersion = 68

// benchmarkHostSchemaVersion は列 benchmark_trial.docker_architecture・docker_mem_total を足したスキーマの版。
const benchmarkHostSchemaVersion = 69

// ErrBenchmarkSlotTaken は、同じワークスペースの別のベンチマークの実行が「実行中」か「サイクル待ち」であること。
var ErrBenchmarkSlotTaken = fmt.Errorf("%w: another benchmark run is running or waiting for a cycle", ErrValidation)

// maxBenchmarkBudgetUSD は、100 万分の 1 を単位にした整数で持てる費用の上限の最大。
const maxBenchmarkBudgetUSD = float64(math.MaxInt64 / usdMicrosPerUnit)

// CreateBenchmarkRun は、ベンチマークの実行を状態「実行中」で作り、試行の行を回す順に並べて、始めた時点の定義を
// 評価の場所（BenchmarkWorkspace）へ写す。試行は回さない。
//
// 次のときは何も作らず ErrValidation を返す: 費用の上限が正の数でない／フローの指定か題材の組が不正／
// 定義が検査を通らない・タスクを実装するフローでない／別の実行が枠を占めている（ErrBenchmarkSlotTaken）。
func (s *Store) CreateBenchmarkRun(ctx context.Context, sets BenchmarkSetSource, checker BenchmarkFlowChecker, in CreateBenchmarkRunInput) (*BenchmarkRun, error) {
	if !(in.BudgetUSD > 0 && in.BudgetUSD < maxBenchmarkBudgetUSD) || usdToMicros(in.BudgetUSD) <= 0 {
		return nil, fmt.Errorf("%w: the budget of a benchmark run must be a positive number of USD, got %v", ErrValidation, in.BudgetUSD)
	}
	if err := validateBenchmarkFlowNames(in.Flows); err != nil {
		return nil, err
	}
	set, err := loadBenchmarkSet(sets, in.SetName)
	if err != nil {
		return nil, err
	}
	// 定義の確かめ（外のコマンド）の前に枠を確かめる。書き込みの中でもう 1 度確かめる。
	if err := s.db.Read(ctx, func(tx *sql.Tx) error { return s.checkBenchmarkSlot(ctx, tx, 0, s.currentTime()) }); err != nil {
		return nil, classifyReadWriteErr(err)
	}
	snapshot, err := s.snapshotBenchmarkFlows(ctx, checker, in.Flows)
	if err != nil {
		return nil, err
	}
	defer snapshot.discard()

	flowsJSON, err := json.Marshal(in.Flows)
	if err != nil {
		return nil, err
	}
	var runID int64
	var place string // 写しを移した先。書き込みが失敗したら消す
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		now := s.currentTime()
		if err := s.checkBenchmarkSlot(ctx, tx, 0, now); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO benchmark_run (flows, set_name, set_version, repeats, budget_usd, state, heartbeat_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			string(flowsJSON), set.Name, set.Version, set.Repeats, usdToMicros(in.BudgetUSD), string(BenchmarkStateRunning),
			formatTimestamp(now), formatTimestamp(now))
		if err != nil {
			return err
		}
		if runID, err = res.LastInsertId(); err != nil {
			return err
		}
		if err := insertBenchmarkTrials(ctx, tx, runID, set, in.Flows, snapshot.definitions); err != nil {
			return err
		}
		dst := s.benchmarkPlace(runID)
		if err := snapshot.moveTo(dst, now); err != nil {
			return fmt.Errorf("%w: create %s: %w", ErrStoreError, dst, err)
		}
		place = dst
		return nil
	})
	if err != nil {
		if place != "" {
			_ = os.RemoveAll(place)
		}
		return nil, classifyReadWriteErr(err)
	}
	return s.GetBenchmarkRun(ctx, formatBenchmarkRunID(runID))
}

// insertBenchmarkTrials は試行の行を回す順に入れる: 題材 × 何回目 ごとに、フローを選んだ順に並べる。
// どのフローも同じ題材の並びになり、途中で止めても同じ題材まで回った状態に近くなる。
func insertBenchmarkTrials(ctx context.Context, tx *sql.Tx, runID int64, set BenchmarkSet, flows []string, definitions map[string]FlowCheckDefinition) error {
	seq := 0
	for _, c := range set.Cases {
		for repeat := 1; repeat <= set.Repeats; repeat++ {
			for _, flow := range flows {
				seq++
				d := definitions[flow]
				if _, err := tx.ExecContext(ctx, `INSERT INTO benchmark_trial
					(benchmark_run_id, seq, case_id, repeat_no, flow, set_name, set_version, definition_source, definition_sha256)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					runID, seq, c.ID, repeat, flow, set.Name, set.Version, d.Source, d.SHA256); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func loadBenchmarkSet(sets BenchmarkSetSource, name string) (BenchmarkSet, error) {
	if sets == nil {
		return BenchmarkSet{}, fmt.Errorf("%w: no benchmark sets are available", ErrValidation)
	}
	set, ok := sets.BenchmarkSet(name)
	if !ok {
		return BenchmarkSet{}, fmt.Errorf("%w: unknown benchmark set %q", ErrValidation, name)
	}
	if set.Name != name || set.Version == "" || set.Repeats < 1 || len(set.Cases) == 0 {
		return BenchmarkSet{}, fmt.Errorf("%w: benchmark set %q needs its name, a version, at least 1 repeat and at least 1 case", ErrValidation, name)
	}
	seen := map[string]bool{}
	for _, c := range set.Cases {
		if c.ID == "" || seen[c.ID] {
			return BenchmarkSet{}, fmt.Errorf("%w: benchmark set %q has an empty or repeated case ID %q", ErrValidation, name, c.ID)
		}
		seen[c.ID] = true
	}
	return set, nil
}

// checkBenchmarkSlot は、excludeID（無ければ 0）以外の実行が枠を占めていれば ErrBenchmarkSlotTaken を返す。
// 枠を占めるのは、now の時点で「実行中」か「サイクル待ち」と読める実行だけ（「中断」と読めるものは占めない）。
// 新しく作る前と、止めた実行を続ける前（excludeID にその実行を渡す）の両方で使う。
func (s *Store) checkBenchmarkSlot(ctx context.Context, tx *sql.Tx, excludeID int64, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, state, heartbeat_at FROM benchmark_run WHERE id <> ? ORDER BY id`, excludeID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var taken error
	for rows.Next() {
		var id int64
		var state, heartbeat string
		if err := rows.Scan(&id, &state, &heartbeat); err != nil {
			return err
		}
		at, err := parseTimestamp(heartbeat)
		if err != nil {
			return err
		}
		if read := s.readBenchmarkState(BenchmarkState(state), at, now); read.occupiesSlot() && taken == nil {
			taken = fmt.Errorf("%w: %s is %s", ErrBenchmarkSlotTaken, formatBenchmarkRunID(id), read)
		}
	}
	if err := rows.Err(); err != nil {
		return errors.Join(err, taken)
	}
	return taken
}

// readBenchmarkState はストアの状態を now の時点でどう読むかを返す。「実行中」「サイクル待ち」で、回しているプロセスの
// heartbeat が回収の時間（周の排他と同じ値）より古いものは「中断」。
func (s *Store) readBenchmarkState(stored BenchmarkState, heartbeatAt, now time.Time) BenchmarkState {
	if stored.occupiesSlot() && now.Sub(heartbeatAt) > s.lockStaleThreshold() {
		return BenchmarkStateInterrupted
	}
	return stored
}
