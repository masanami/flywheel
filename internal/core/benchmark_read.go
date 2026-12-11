package core

// このファイルは、ベンチマークの実行と試行を読む公開の関数を持つ。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// BenchmarkRun はベンチマークの実行。
type BenchmarkRun struct {
	ID         string // BM-<n>
	Flows      []string
	SetName    string
	SetVersion string
	Repeats    int
	BudgetUSD  float64
	// SpentUSD は費用の累計。
	SpentUSD float64
	// State は読んだ時点の状態（heartbeat が古ければ「中断」）。
	State       BenchmarkState
	StopReason  BenchmarkStopReason // 「止めてある」でなければ空
	HeartbeatAt time.Time
	CreatedAt   time.Time
	// Trials は回す順の試行。ListBenchmarkRuns は読まない（nil）。
	Trials []BenchmarkTrial
}

// BenchmarkTrial は試行（1 つのフローで 1 つの題材を 1 回回したもの）。
type BenchmarkTrial struct {
	Seq        int // 回す順（1 始まり）
	CaseID     string
	Repeat     int // 何回目（1 始まり）
	Flow       string
	SetName    string
	SetVersion string
	// DefinitionSource・DefinitionSHA256 は作った時点の定義の出どころ（workspace | builtin）とハッシュ。
	DefinitionSource string
	DefinitionSHA256 string
	Result           BenchmarkTrialResult // まだ結果が無ければ空
	Reason           string
	// CostUSD・DurationMS・ReworkCount は、試行を回す側が結果と一緒に記録する。成績はこの値をそのまま平均するので、
	// 通過・未通過の試行には 3 つとも記録する。
	// CostUSD はステップの記録の費用の合計。
	CostUSD *float64
	// DurationMS はフローを始めてから終わりの所に来るまでの時間（判定とサイクル待ちの時間は入れない）。
	DurationMS *int64
	// ReworkCount は定義の limits を消費した遷移を通った回数（ステップの繰り返しの数ではない）。
	ReworkCount *int
	// BudgetNarrowed は、1 試行の費用の上限をベンチマークの実行の残りの額に絞ったか。
	BudgetNarrowed bool
	// Models・Efforts は解決したモデルと effort。ステップごとの使ったモデルは Steps の ModelsUsed。
	Models          map[string]string
	Efforts         map[string]string
	PluginVersion   string
	FlywheelVersion string
	// HostArchitecture・HostMemTotalBytes は、回した時の docker info の Architecture と MemTotal（読めなければ空と nil）。
	HostArchitecture  string
	HostMemTotalBytes *int64
	StartedAt         *time.Time
	EndedAt           *time.Time
	// Steps はステップの記録（委譲の実行のステップの記録と同じ形）。
	Steps []ContractStep
}

const benchmarkRunIDPrefix = "BM-"

func formatBenchmarkRunID(id int64) string { return fmt.Sprintf("%s%d", benchmarkRunIDPrefix, id) }

func parseBenchmarkRunID(s string) (int64, bool) {
	digits, ok := strings.CutPrefix(s, benchmarkRunIDPrefix)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n <= 0 || formatBenchmarkRunID(n) != s {
		return 0, false
	}
	return n, true
}

// GetBenchmarkRun は id（BM-<n>）の実行を、試行とステップの記録つきで返す。無ければ ErrNotFound。
func (s *Store) GetBenchmarkRun(ctx context.Context, id string) (*BenchmarkRun, error) {
	n, ok := parseBenchmarkRunID(id)
	if !ok {
		return nil, fmt.Errorf("%w: benchmark run %q", ErrNotFound, id)
	}
	var out *BenchmarkRun
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		runs, err := s.queryBenchmarkRuns(ctx, tx, `WHERE id = ?`, n)
		if err != nil {
			return err
		}
		if len(runs) == 0 {
			return fmt.Errorf("%w: benchmark run %q", ErrNotFound, id)
		}
		out = &runs[0]
		out.Trials, err = loadBenchmarkTrials(ctx, tx, n)
		return err
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return out, nil
}

// ListBenchmarkRuns はすべての実行を作った順に返す（試行は読まない）。
func (s *Store) ListBenchmarkRuns(ctx context.Context) ([]BenchmarkRun, error) {
	var out []BenchmarkRun
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		out, err = s.queryBenchmarkRuns(ctx, tx, "")
		return err
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return out, nil
}

func (s *Store) queryBenchmarkRuns(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]BenchmarkRun, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, flows, set_name, set_version, repeats, budget_usd, spent_usd, state, stop_reason, heartbeat_at, created_at
		FROM benchmark_run `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	now := s.currentTime()
	out := []BenchmarkRun{}
	for rows.Next() {
		var r BenchmarkRun
		var id, budget, spent int64
		var flows, state, heartbeat, created string
		var stopReason sql.NullString
		if err := rows.Scan(&id, &flows, &r.SetName, &r.SetVersion, &r.Repeats, &budget, &spent, &state, &stopReason, &heartbeat, &created); err != nil {
			return nil, err
		}
		r.ID = formatBenchmarkRunID(id)
		if err := json.Unmarshal([]byte(flows), &r.Flows); err != nil {
			return nil, fmt.Errorf("%w: the flows of %s: %w", ErrStoreError, r.ID, err)
		}
		r.BudgetUSD, r.SpentUSD = microsToUSD(budget), microsToUSD(spent)
		// 回っている間の stop_reason は、まだ終わっていない止める指示なので、読む側には出さない。
		if BenchmarkState(state) == BenchmarkStateStopped {
			r.StopReason = BenchmarkStopReason(stopReason.String)
		}
		if r.HeartbeatAt, err = parseTimestamp(heartbeat); err != nil {
			return nil, fmt.Errorf("%w: the heartbeat of %s: %w", ErrStoreError, r.ID, err)
		}
		if r.CreatedAt, err = parseTimestamp(created); err != nil {
			return nil, fmt.Errorf("%w: the creation time of %s: %w", ErrStoreError, r.ID, err)
		}
		r.State = s.readBenchmarkState(BenchmarkState(state), r.HeartbeatAt, now)
		out = append(out, r)
	}
	return out, rows.Err()
}

func loadBenchmarkTrials(ctx context.Context, tx *sql.Tx, runID int64) ([]BenchmarkTrial, error) {
	steps, err := loadBenchmarkTrialSteps(ctx, tx, runID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, seq, case_id, repeat_no, flow, set_name, set_version, definition_source, definition_sha256,
		result, reason, cost_usd, duration_ms, rework_count, budget_narrowed, models, efforts, plugin_version, flywheel_version, started_at, ended_at,
		docker_architecture, docker_mem_total
		FROM benchmark_trial WHERE benchmark_run_id = ? ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []BenchmarkTrial{}
	for rows.Next() {
		var tr BenchmarkTrial
		var id int64
		var result, reason, started, ended sql.NullString
		var cost, duration, rework, memTotal sql.NullInt64
		var narrowed int64
		var models, efforts string
		if err := rows.Scan(&id, &tr.Seq, &tr.CaseID, &tr.Repeat, &tr.Flow, &tr.SetName, &tr.SetVersion, &tr.DefinitionSource, &tr.DefinitionSHA256,
			&result, &reason, &cost, &duration, &rework, &narrowed, &models, &efforts, &tr.PluginVersion, &tr.FlywheelVersion, &started, &ended,
			&tr.HostArchitecture, &memTotal); err != nil {
			return nil, err
		}
		tr.Result, tr.Reason = BenchmarkTrialResult(result.String), reason.String
		if cost.Valid {
			v := microsToUSD(cost.Int64)
			tr.CostUSD = &v
		}
		if duration.Valid {
			tr.DurationMS = &duration.Int64
		}
		if rework.Valid {
			v := int(rework.Int64)
			tr.ReworkCount = &v
		}
		if memTotal.Valid {
			tr.HostMemTotalBytes = &memTotal.Int64
		}
		tr.BudgetNarrowed = narrowed != 0
		if err := errors.Join(json.Unmarshal([]byte(models), &tr.Models), json.Unmarshal([]byte(efforts), &tr.Efforts)); err != nil {
			return nil, fmt.Errorf("%w: the models of trial %d: %w", ErrStoreError, tr.Seq, err)
		}
		if tr.StartedAt, err = optionalTimestamp(started); err != nil {
			return nil, fmt.Errorf("%w: the start time of trial %d: %w", ErrStoreError, tr.Seq, err)
		}
		if tr.EndedAt, err = optionalTimestamp(ended); err != nil {
			return nil, fmt.Errorf("%w: the end time of trial %d: %w", ErrStoreError, tr.Seq, err)
		}
		tr.Steps = steps[id]
		out = append(out, tr)
	}
	return out, rows.Err()
}

func optionalTimestamp(s sql.NullString) (*time.Time, error) {
	if !s.Valid {
		return nil, nil
	}
	t, err := parseTimestamp(s.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// loadBenchmarkTrialSteps は実行 runID のステップの記録を、試行の行の ID ごとに seq の昇順で返す。
// 時刻はフローの出力の文字列のまま返す。
func loadBenchmarkTrialSteps(ctx context.Context, tx *sql.Tx, runID int64) (map[int64][]ContractStep, error) {
	rows, err := tx.QueryContext(ctx, `SELECT st.benchmark_trial_id, st.seq, st.step, st.kind, st.attempt, st.state, st.outcome, st.started_at, st.ended_at,
		st.cost_usd, st.cost_unknown, st.model, st.models_used, st.effort, st.findings_count, st.engine, st.provider_usage, st.cost_estimated
		FROM benchmark_trial_step st JOIN benchmark_trial tr ON tr.id = st.benchmark_trial_id
		WHERE tr.benchmark_run_id = ? ORDER BY st.benchmark_trial_id, st.seq`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64][]ContractStep{}
	for rows.Next() {
		var trialID int64
		var sp ContractStep
		var outcome, ended, model, effort sql.NullString
		var cost, findings sql.NullInt64
		var unknown, estimated int64
		var models string
		if err := rows.Scan(&trialID, &sp.Seq, &sp.Step, &sp.Kind, &sp.Attempt, &sp.State, &outcome, &sp.StartedAt, &ended,
			&cost, &unknown, &model, &models, &effort, &findings, &sp.Engine, &sp.ProviderUsage, &estimated); err != nil {
			return nil, err
		}
		sp.CostUnknown, sp.CostEstimated = unknown != 0, estimated != 0
		for _, f := range []struct {
			from sql.NullString
			to   **string
		}{{outcome, &sp.Outcome}, {ended, &sp.EndedAt}, {model, &sp.Model}, {effort, &sp.Effort}} {
			if f.from.Valid {
				v := f.from.String
				*f.to = &v
			}
		}
		if cost.Valid {
			v := microsToUSD(cost.Int64)
			sp.CostUSD = &v
		}
		if findings.Valid {
			v := int(findings.Int64)
			sp.FindingsCount = &v
		}
		if err := json.Unmarshal([]byte(models), &sp.ModelsUsed); err != nil {
			return nil, fmt.Errorf("%w: the models used of a benchmark step: %w", ErrStoreError, err)
		}
		out[trialID] = append(out[trialID], sp)
	}
	return out, rows.Err()
}
