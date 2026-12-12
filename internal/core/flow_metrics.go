package core

// このファイルは、タスクのフローの実績を版ごと・ステップごとに数える集計（docs/features/flow-metrics.md の S1）を持つ。
// 判断点も `claude` も起動せず、ストアを読むだけで（書かない）数える。同じストア・条件・集計の時刻には同じ結果を返す。

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// FlowMetricsOptions は FlowMetrics の絞り込み。Since・Until はローカルの時刻の日付（両端の日を含む。nil の端は制限なし）で、
// タスクの最後の実行が終わった日に掛ける。Repos はタスクの repo、Flows は最後の実行の flow の完全一致で、空は制限なし。
type FlowMetricsOptions struct {
	Since *time.Time
	Until *time.Time
	Repos []string
	Flows []string
}

// FlowHashKind は版のハッシュの種類。
type FlowHashKind string

const (
	// FlowHashKindContent は定義が使うファイルの中身の全部から作ったハッシュ（definition_content_sha256）。
	FlowHashKindContent FlowHashKind = "content"
	// FlowHashKindYAMLOnly は中身のハッシュが無い実行の、定義のハッシュ（definition_sha256）で代えるもの。
	FlowHashKindYAMLOnly FlowHashKind = "yaml_only"
	// FlowHashKindUnknown はどちらのハッシュも無い実行。フローの名前ごとに 1 つの版にまとめる。
	FlowHashKindUnknown FlowHashKind = "unknown"
)

// FlowMetricsResult は FlowMetrics の結果。Since・Until は期間の端の日付（YYYY-MM-DD）で、制限なしは nil。
// Repos・Flows は指定した絞り込み（無ければ空）。
type FlowMetricsResult struct {
	Since    *string
	Until    *string
	Repos    []string
	Flows    []string
	Versions []FlowVersionMetrics
}

// FlowVersionMetrics はフローの版 1 つ分の実績。
type FlowVersionMetrics struct {
	Flow string
	// Source は版に属する実行の定義の出どころを、重ねずに昇順に並べたもの。
	Source []string
	// ContentSHA256 は版のハッシュの値（HashKind が yaml_only なら定義のハッシュ、unknown なら nil）。
	ContentSHA256 *string
	HashKind      FlowHashKind
	// FirstSeenAt は版に属する実行の最も早い started_at の、ローカルの時刻の日付（YYYY-MM-DD）。
	FirstSeenAt string
	TaskCount   int
	// MixedVersionTaskCount は、最後の実行と版が違う実行を含むタスクの件数。
	MixedVersionTaskCount int
	Metrics               FlowMetricValues
	// Steps はステップの名前の昇順。
	Steps []FlowStepMetrics
}

// FlowMetricValues は版の 10 個の指標。費用は USD、時間は秒。
type FlowMetricValues struct {
	Cost                 FlowCostMetric
	DurationTotal        FlowStat
	DurationByStep       FlowDurationByStep
	HumanWait            FlowHumanWaitMetric
	HumanStops           FlowCountMetric
	CompletionRejections FlowCountMetric
	ReworkCount          FlowCountMetric
	ResidualFindings     FlowResidualFindingsMetric
	Redelegations        FlowCountMetric
	Outcomes             FlowOutcomeCounts
}

// FlowStat は 1 タスクの値の合計・平均・中央値。Mean・Median は分母が 0 なら nil。
type FlowStat struct {
	Total  float64
	Mean   *float64
	Median *float64
}

// FlowCostMetric は費用。UnknownCostRuns は cost_unknown のステップを含む実行の件数。
type FlowCostMetric struct {
	FlowStat
	UnknownCostRuns int
}

// FlowHumanWaitMetric は人の待ち。OpenHolds は答えも閉じもされていない保留の件数。
type FlowHumanWaitMetric struct {
	FlowStat
	OpenHolds int
}

// FlowCountMetric は件数の指標の合計と平均。Mean は分母が 0 なら nil。
type FlowCountMetric struct {
	Total int
	Mean  *float64
}

// FlowResidualFindingsMetric は残った指摘。Uncounted は数えられないタスクの件数で、合計にも平均の分母にも入れない。
type FlowResidualFindingsMetric struct {
	FlowCountMetric
	Uncounted int
}

// FlowDurationByStep はステップの名前ごとの時間の合計と、関門（Wait）とそれ以外（Work）の小計（秒）。
type FlowDurationByStep struct {
	ByStep map[string]float64
	Work   float64
	Wait   float64
}

// FlowOutcomeCounts は最後の実行の終わり方ごとのタスクの件数。
type FlowOutcomeCounts struct {
	Succeeded int
	Failed    int
	Cancelled int
}

// FlowStepMetrics は版の中の、ステップの名前 1 つ分の実績。
type FlowStepMetrics struct {
	Name string
	// Runs はその名前のステップの行の件数。
	Runs int
	// Outcomes は結果の値ごとの件数（結果の無い行は入れない）。
	Outcomes      map[string]int
	DurationTotal float64
	// DurationMedian は終わった行の時間の中央値（秒）。終わった行が無ければ nil。
	DurationMedian *float64
	CostTotal      float64
	ModelsUsed     []string
	Effort         []string
}

// flowRun は集計が読む委譲の実行 1 件。
type flowRun struct {
	id        int64
	flow      string
	state     ContractState
	costMicro int64
	startedAt time.Time
	endedAt   time.Time
	source    string
	version   flowVersionKey
	steps     []flowStepRow
}

// flowStepRow はステップ 1 回ぶんの行。finished は開始と終わりの時刻が読める行で、duration はそのときだけ意味を持つ。
type flowStepRow struct {
	name        string
	kind        string
	outcome     string
	finished    bool
	duration    time.Duration
	costMicro   int64
	costUnknown bool
	models      []string
	effort      sql.NullString
	findings    sql.NullInt64
}

// flowStepKindGate は人や外の出来事を待つ関門のステップの種類。
const flowStepKindGate = "gate"

// flowVersionKey は版をまとめるキー。unknown の hash は空。
type flowVersionKey struct {
	flow string
	kind FlowHashKind
	hash string
}

// flowTask は集計の単位のタスク 1 件。runs は started_at の昇順（同じなら id の昇順）で、末尾が最後の実行。
type flowTask struct {
	id         int64
	repo       string
	unfinished bool
	runs       []*flowRun

	humanWait            time.Duration
	humanStops           int
	openHolds            int
	completionRejections int
}

func (t *flowTask) last() *flowRun { return t.runs[len(t.runs)-1] }

// FlowMetrics はタスクのフローの実績を版ごとに数える。now は集計の時刻で、答えも閉じもされていない保留の待ちの終わりに使う。
// ストアを書かない。
func (s *Store) FlowMetrics(ctx context.Context, opt FlowMetricsOptions, now time.Time) (*FlowMetricsResult, error) {
	res := &FlowMetricsResult{
		Repos:    append([]string{}, opt.Repos...),
		Flows:    append([]string{}, opt.Flows...),
		Versions: []FlowVersionMetrics{},
	}
	if opt.Since != nil {
		v := opt.Since.Format(MetricsDateLayout)
		res.Since = &v
	}
	if opt.Until != nil {
		v := opt.Until.Format(MetricsDateLayout)
		res.Until = &v
	}
	var tasks []*flowTask
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		byID, ordered, err := loadFlowTasks(ctx, tx)
		if err != nil {
			return err
		}
		for _, t := range ordered {
			if flowTaskSelected(t, res) {
				tasks = append(tasks, t)
			} else {
				delete(byID, t.id)
			}
		}
		if err := loadFlowSteps(ctx, tx, tasks); err != nil {
			return err
		}
		if err := loadFlowHolds(ctx, tx, byID, now); err != nil {
			return err
		}
		return loadFlowCompletionRejections(ctx, tx, byID)
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	res.Versions = flowVersions(tasks)
	return res, nil
}

// loadFlowTasks は、集計する実行（kind が task・task_id と flow がある行）を持つタスクを、タスクの ID の順に読む。
// flow の無い実行はどの数値にも入れないが、終わっていなければそのタスクはまだ終わっていない。
func loadFlowTasks(ctx context.Context, tx *sql.Tx) (map[int64]*flowTask, []*flowTask, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id, t.id, t.repo, r.flow, r.state, r.cost_usd, r.started_at, r.ended_at,
			r.definition_source, r.definition_sha256, r.definition_content_sha256
		FROM contract_run r JOIN task t ON t.id = r.task_id
		WHERE r.kind = 'task'
		ORDER BY t.id, r.started_at, r.id`)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	all := map[int64]*flowTask{}
	var ids []int64
	for rows.Next() {
		var r flowRun
		var taskID int64
		var repo, state, started string
		var flow, ended, source, yamlHash, contentHash sql.NullString
		if err := rows.Scan(&r.id, &taskID, &repo, &flow, &state, &r.costMicro, &started, &ended, &source, &yamlHash, &contentHash); err != nil {
			return nil, nil, err
		}
		t := all[taskID]
		if t == nil {
			t = &flowTask{id: taskID, repo: repo}
			all[taskID] = t
			ids = append(ids, taskID)
		}
		if !ended.Valid {
			t.unfinished = true
			continue
		}
		if !flow.Valid {
			continue
		}
		if r.startedAt, err = parseTimestamp(started); err != nil {
			return nil, nil, fmt.Errorf("core: parse contract_run.started_at: %w", err)
		}
		if r.endedAt, err = parseTimestamp(ended.String); err != nil {
			return nil, nil, fmt.Errorf("core: parse contract_run.ended_at: %w", err)
		}
		r.flow, r.state, r.source = flow.String, ContractState(state), source.String
		r.version = flowVersionKey{flow: flow.String, kind: FlowHashKindUnknown}
		switch {
		case contentHash.Valid:
			r.version.kind, r.version.hash = FlowHashKindContent, contentHash.String
		case yamlHash.Valid:
			r.version.kind, r.version.hash = FlowHashKindYAMLOnly, yamlHash.String
		}
		t.runs = append(t.runs, &r)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	byID := map[int64]*flowTask{}
	var ordered []*flowTask
	for _, id := range ids {
		if t := all[id]; !t.unfinished && len(t.runs) > 0 {
			byID[id] = t
			ordered = append(ordered, t)
		}
	}
	return byID, ordered, nil
}

// flowTaskSelected はタスクが期間・リポジトリ・フローの絞り込みを通るか。
func flowTaskSelected(t *flowTask, res *FlowMetricsResult) bool {
	ended := t.last().endedAt.In(time.Local).Format(MetricsDateLayout)
	if res.Since != nil && ended < *res.Since {
		return false
	}
	if res.Until != nil && ended > *res.Until {
		return false
	}
	if len(res.Repos) > 0 && !slices.Contains(res.Repos, t.repo) {
		return false
	}
	return len(res.Flows) == 0 || slices.Contains(res.Flows, t.last().flow)
}

// loadFlowSteps は対象のタスクの実行のステップの行を読む。
func loadFlowSteps(ctx context.Context, tx *sql.Tx, tasks []*flowTask) error {
	runs := map[int64]*flowRun{}
	for _, t := range tasks {
		for _, r := range t.runs {
			runs[r.id] = r
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT contract_run_id, step, kind, outcome, started_at, ended_at, cost_usd, cost_unknown, models_used, effort, findings_count
		FROM contract_run_step ORDER BY contract_run_id, seq`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var runID int64
		var sp flowStepRow
		var outcome, ended sql.NullString
		var cost sql.NullInt64
		var started, models string
		if err := rows.Scan(&runID, &sp.name, &sp.kind, &outcome, &started, &ended, &cost, &sp.costUnknown, &models, &sp.effort, &sp.findings); err != nil {
			return err
		}
		r := runs[runID]
		if r == nil {
			continue
		}
		sp.outcome, sp.costMicro = outcome.String, cost.Int64
		// ステップの時刻は委譲先の出力の写し。読めない値の行は、時間に数えない。
		if ended.Valid {
			from, ferr := time.Parse(time.RFC3339Nano, started)
			to, terr := time.Parse(time.RFC3339Nano, ended.String)
			if ferr == nil && terr == nil {
				sp.finished, sp.duration = true, to.Sub(from)
			}
		}
		if err := json.Unmarshal([]byte(models), &sp.models); err != nil {
			return fmt.Errorf("core: decode contract_run_step.models_used: %w", err)
		}
		r.steps = append(r.steps, sp)
	}
	return rows.Err()
}

// loadFlowHolds はタスクに結んだ人の保留の件数と待ちの時間を足す。
func loadFlowHolds(ctx context.Context, tx *sql.Tx, tasks map[int64]*flowTask, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT task_id, raised_at, answered_at, closed_at FROM hold WHERE kind = ? AND task_id IS NOT NULL`,
		string(HoldKindHuman))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var taskID int64
		var raised string
		var answered, closed sql.NullString
		if err := rows.Scan(&taskID, &raised, &answered, &closed); err != nil {
			return err
		}
		t := tasks[taskID]
		if t == nil {
			continue
		}
		from, err := parseTimestamp(raised)
		if err != nil {
			return fmt.Errorf("core: parse hold.raised_at: %w", err)
		}
		to := now
		end := answered
		if !end.Valid {
			end = closed
		}
		if end.Valid {
			if to, err = parseTimestamp(end.String); err != nil {
				return fmt.Errorf("core: parse the end of a hold: %w", err)
			}
		} else {
			t.openHolds++
		}
		t.humanStops++
		t.humanWait += to.Sub(from)
	}
	return rows.Err()
}

// loadFlowCompletionRejections は、タスクの検証の作業ログの行のうち「満たしていない」の回数を足す。core が判定を置き換えた回
// （after に置き換えの印がある行: コンフリクトの conflict_overridden_from・品質の検査の回し直しの requality）は数えない。
func loadFlowCompletionRejections(ctx context.Context, tx *sql.Tx, tasks map[int64]*flowTask) error {
	rows, err := tx.QueryContext(ctx, `SELECT entity_id, after FROM activity WHERE entity = 'task' AND action = ? AND after IS NOT NULL`,
		ActivityActionTaskVerify)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var taskID int64
		var after string
		if err := rows.Scan(&taskID, &after); err != nil {
			return err
		}
		t := tasks[taskID]
		if t == nil {
			continue
		}
		var rec map[string]json.RawMessage
		if err := json.Unmarshal([]byte(after), &rec); err != nil {
			return fmt.Errorf("core: decode activity.after of a task verification: %w", err)
		}
		var verdict string
		if json.Unmarshal(rec["verdict"], &verdict) != nil || J5Verdict(verdict) != J5VerdictNotMet {
			continue
		}
		_, conflict := rec[activityKeyConflictOverriddenFrom]
		_, requality := rec[activityKeyRequality]
		if !conflict && !requality {
			t.completionRejections++
		}
	}
	return rows.Err()
}

// flowVersions はタスクを最後の実行の版にまとめ、flow・最初に見た時刻・ハッシュの種類・ハッシュの値の昇順に並べる。
func flowVersions(tasks []*flowTask) []FlowVersionMetrics {
	groups := map[flowVersionKey][]*flowTask{}
	for _, t := range tasks {
		k := t.last().version
		groups[k] = append(groups[k], t)
	}
	firstSeen := map[flowVersionKey]time.Time{}
	keys := make([]flowVersionKey, 0, len(groups))
	for k, ts := range groups {
		keys = append(keys, k)
		first := ts[0].runs[0].startedAt
		for _, t := range ts {
			if t.runs[0].startedAt.Before(first) {
				first = t.runs[0].startedAt
			}
		}
		firstSeen[k] = first
	}
	slices.SortFunc(keys, func(a, b flowVersionKey) int {
		return cmp.Or(
			cmp.Compare(a.flow, b.flow),
			firstSeen[a].Compare(firstSeen[b]),
			cmp.Compare(a.kind, b.kind),
			cmp.Compare(a.hash, b.hash),
		)
	})
	out := make([]FlowVersionMetrics, 0, len(keys))
	for _, k := range keys {
		v := flowVersionMetrics(k, groups[k])
		v.FirstSeenAt = firstSeen[k].In(time.Local).Format(MetricsDateLayout)
		out = append(out, v)
	}
	return out
}

// flowVersionMetrics は版 k に属するタスクの指標とステップの内訳を数える（FirstSeenAt は呼び出し側が入れる）。
func flowVersionMetrics(k flowVersionKey, tasks []*flowTask) FlowVersionMetrics {
	v := FlowVersionMetrics{Flow: k.flow, HashKind: k.kind, TaskCount: len(tasks)}
	if k.kind != FlowHashKindUnknown {
		hash := k.hash
		v.ContentSHA256 = &hash
	}
	m := &v.Metrics
	var costs, durations, waits []int64
	var work, wait time.Duration
	byStep := map[string]time.Duration{}
	sources := map[string]bool{}
	steps := map[string]*flowStepTotals{}
	counted := 0
	for _, t := range tasks {
		var cost int64
		mixed := false
		for _, r := range t.runs {
			cost += r.costMicro
			mixed = mixed || r.version != k
			if r.source != "" {
				sources[r.source] = true
			}
			unknownCost := false
			started := map[string]int{}
			for _, sp := range r.steps {
				unknownCost = unknownCost || sp.costUnknown
				if sp.kind != flowStepKindGate {
					if started[sp.name] > 0 {
						m.ReworkCount.Total++
					}
					started[sp.name]++
				}
				if sp.finished {
					byStep[sp.name] += sp.duration
					if sp.kind == flowStepKindGate {
						wait += sp.duration
					} else {
						work += sp.duration
					}
				}
				st := steps[sp.name]
				if st == nil {
					st = &flowStepTotals{outcomes: map[string]int{}, models: map[string]bool{}, efforts: map[string]bool{}}
					steps[sp.name] = st
				}
				st.add(sp)
			}
			if unknownCost {
				m.Cost.UnknownCostRuns++
			}
		}
		if mixed {
			v.MixedVersionTaskCount++
		}
		costs = append(costs, cost)
		durations = append(durations, int64(t.last().endedAt.Sub(t.runs[0].startedAt)))
		waits = append(waits, int64(t.humanWait))
		m.HumanWait.OpenHolds += t.openHolds
		m.HumanStops.Total += t.humanStops
		m.CompletionRejections.Total += t.completionRejections
		m.Redelegations.Total += len(t.runs) - 1
		if n, ok := flowResidualFindings(t.last()); ok {
			m.ResidualFindings.Total += n
			counted++
		} else {
			m.ResidualFindings.Uncounted++
		}
		switch t.last().state {
		case ContractStateSucceeded:
			m.Outcomes.Succeeded++
		case ContractStateFailed:
			m.Outcomes.Failed++
		case ContractStateCancelled:
			m.Outcomes.Cancelled++
		}
	}
	m.Cost.FlowStat = flowStat(costs, usdMicrosPerUnit)
	m.DurationTotal = flowStat(durations, float64(time.Second))
	m.HumanWait.FlowStat = flowStat(waits, float64(time.Second))
	m.HumanStops.Mean = metricsRatio(m.HumanStops.Total, len(tasks))
	m.CompletionRejections.Mean = metricsRatio(m.CompletionRejections.Total, len(tasks))
	m.ReworkCount.Mean = metricsRatio(m.ReworkCount.Total, len(tasks))
	m.Redelegations.Mean = metricsRatio(m.Redelegations.Total, len(tasks))
	m.ResidualFindings.Mean = metricsRatio(m.ResidualFindings.Total, counted)
	m.DurationByStep = FlowDurationByStep{ByStep: map[string]float64{}, Work: work.Seconds(), Wait: wait.Seconds()}
	for name, d := range byStep {
		m.DurationByStep.ByStep[name] = d.Seconds()
	}
	v.Source = sortedKeys(sources)
	v.Steps = make([]FlowStepMetrics, 0, len(steps))
	for name, st := range steps {
		v.Steps = append(v.Steps, st.metrics(name))
	}
	slices.SortFunc(v.Steps, func(a, b FlowStepMetrics) int { return cmp.Compare(a.Name, b.Name) })
	return v
}

// flowResidualFindings は実行の、指摘の数を持つ終わったステップのうち seq が最大の行の値。そういう行が無ければ ok=false。
func flowResidualFindings(r *flowRun) (int, bool) {
	for i := len(r.steps) - 1; i >= 0; i-- {
		if sp := r.steps[i]; sp.finished && sp.findings.Valid {
			return int(sp.findings.Int64), true
		}
	}
	return 0, false
}

// flowStepTotals はステップの名前 1 つ分の途中の集まり。
type flowStepTotals struct {
	runs      int
	outcomes  map[string]int
	durations []int64
	costMicro int64
	models    map[string]bool
	efforts   map[string]bool
}

func (st *flowStepTotals) add(sp flowStepRow) {
	st.runs++
	if sp.outcome != "" {
		st.outcomes[sp.outcome]++
	}
	if sp.finished {
		st.durations = append(st.durations, int64(sp.duration))
	}
	st.costMicro += sp.costMicro
	for _, model := range sp.models {
		st.models[model] = true
	}
	if sp.effort.Valid {
		st.efforts[sp.effort.String] = true
	}
}

func (st *flowStepTotals) metrics(name string) FlowStepMetrics {
	d := flowStat(st.durations, float64(time.Second))
	return FlowStepMetrics{
		Name: name, Runs: st.runs, Outcomes: st.outcomes, DurationTotal: d.Total, DurationMedian: d.Median,
		CostTotal: microsToUSD(st.costMicro), ModelsUsed: sortedKeys(st.models), Effort: sortedKeys(st.efforts),
	}
}

// flowStat は整数の値の一覧の合計・平均・中央値を、unit で割った単位で返す。件数が偶数の中央値は中央の 2 値の平均。
// 一覧が空なら合計は 0 で、平均・中央値は nil。
func flowStat(values []int64, unit float64) FlowStat {
	n := len(values)
	if n == 0 {
		return FlowStat{}
	}
	sorted := slices.Sorted(slices.Values(values))
	var sum int64
	for _, v := range sorted {
		sum += v
	}
	total := float64(sum) / unit
	mean := total / float64(n)
	median := float64(sorted[n/2]) / unit
	if n%2 == 0 {
		median = (float64(sorted[n/2-1])/unit + median) / 2
	}
	return FlowStat{Total: total, Mean: &mean, Median: &median}
}

// sortedKeys は集合の要素を昇順に並べる（空でも nil にしない）。
func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
