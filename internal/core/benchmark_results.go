package core

// このファイルは、ベンチマークの成績の集計を持つ（docs/features/benchmark.md の「成績」）。ストアを読むだけで（書かない）、
// 同じストアには同じ結果を返す。
//
// 成績は試行の単位で数え、数えるのは結果が「通過」か「未通過」の試行だけ（取り消した試行と、まだ結果の無い試行は
// 数にも平均にも幅にも入れない）。費用・時間・手戻りの回数は試行の行に記録された値で（何を記録するかは BenchmarkTrial）、
// ステップの記録からは計算し直さない。数える試行のうち 1 つでも値の無い指標は、平均と幅を出さず、値の無い試行の数を返す
// （平均と幅の n は、いつも試行の数）。
//
// 手戻りの回数は flywheel metrics flows の rework_count（同じ名前のステップの繰り返し）とは数え方が違うので、
// 別の名前（LimitReworkCount）にする。

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"time"
)

// BenchmarkResultsOptions は BenchmarkResults の絞り込み。空の欄は絞らない。
type BenchmarkResultsOptions struct {
	// RunID はベンチマークの実行の識別（BM-<n>）。指定すると、題材 × 何回目 ごとの結果（Cases）も返す。
	RunID string
	// SetName は題材の組の名前。
	SetName string
	// Flow はフローの内部の名前。指定すると、そのフローの行（と題材ごとの結果の試行）だけにする。
	Flow string
}

// BenchmarkResults はベンチマークの成績。
type BenchmarkResults struct {
	// Tables は題材の組と版ごとの表。組の名前・版の昇順。
	Tables []BenchmarkResultTable
	// Cases は指定した実行の、題材 × 何回目 ごとの結果（回す順）。実行を指定しなければ空。
	Cases []BenchmarkCaseResult
}

// BenchmarkResultTable は 1 つの題材の組の 1 つの版の成績の表。
type BenchmarkResultTable struct {
	SetName    string
	SetVersion string
	// Rows はベンチマークの実行 × フロー の行。実行を作った順、その中はフローを選んだ順。
	Rows []BenchmarkFlowResult
}

// BenchmarkFlowResult はベンチマークの実行 × フロー の成績。
type BenchmarkFlowResult struct {
	RunID string
	Flow  string
	// DefinitionSource・DefinitionSHA256 は回した定義の出どころ（workspace | builtin）とハッシュ。
	DefinitionSource string
	DefinitionSHA256 string
	// Models・Efforts は数えた試行の解決したモデル・effort。変数の名前ごとに、重ねずに昇順に並べる。
	Models  map[string][]string
	Efforts map[string][]string
	// RunDate は実行を始めた日（ローカルの時刻の YYYY-MM-DD）。
	RunDate string
	Passed  int
	Trials  int
	// PassedRange は通過した試行の数の幅。試行が 2 未満なら nil。
	PassedRange *BenchmarkCountRange
	// Cost は 1 試行あたりの費用（USD）、DurationSeconds は時間（秒）、LimitReworkCount は手戻りの回数。
	Cost             BenchmarkMean
	DurationSeconds  BenchmarkMean
	LimitReworkCount BenchmarkMean
	// CostPerPassed・DurationSecondsPerPassed は通過 1 試行あたりの費用（USD）・時間（秒）。数える試行の合計 ÷ 通過した試行の数。
	// 通過が 0 か、費用・時間のどちらかに値の記録の無い試行がある（Cost・DurationSeconds の MissingTrials が 0 でない）ときは、両方とも nil。
	CostPerPassed            *float64
	DurationSecondsPerPassed *float64
	// RunFinished はこの行のベンチマークの実行が終わったか（読んだ時点の状態が「終わった」。中断・止めてある・実行中は false）。
	RunFinished bool
}

// BenchmarkMean は 1 試行あたりの値。
type BenchmarkMean struct {
	Mean  *float64        // 試行が無いか、値の無い試行があれば nil
	Range *BenchmarkRange // Mean が nil か、試行が 2 未満なら nil
	// MissingTrials は、数える試行のうち値の記録が無いものの数。
	MissingTrials int
}

// BenchmarkRange は平均の幅。
type BenchmarkRange struct {
	Low, High float64
}

// BenchmarkCountRange は件数の幅。
type BenchmarkCountRange struct {
	Low, High int
}

// BenchmarkCaseResult は題材 × 何回目 の結果。
type BenchmarkCaseResult struct {
	CaseID string
	Repeat int
	// Trials はフローごとの試行（回す順）。
	Trials []BenchmarkCaseTrial
}

// BenchmarkCaseTrial は題材 × 何回目 の中の、1 つのフローの試行の結果。
type BenchmarkCaseTrial struct {
	Flow   string
	Result BenchmarkTrialResult // まだ結果が無ければ空
	Reason string               // 止まった理由
	// CostUSD・DurationSeconds・LimitReworkCount は、通過・未通過の試行の値。ほかの試行と、記録の無い値は nil。
	CostUSD          *float64
	DurationSeconds  *float64
	LimitReworkCount *int
}

// benchmarkRangeZ は幅の係数（正規分布の両側 90%）。
const benchmarkRangeZ = 1.645

// counted は成績に数える試行か。
func (r BenchmarkTrialResult) counted() bool {
	return r == BenchmarkTrialPassed || r == BenchmarkTrialFailed
}

// BenchmarkResults はベンチマークの成績を返す。ストアを書かない。opt.RunID の実行が無ければ ErrNotFound。
func (s *Store) BenchmarkResults(ctx context.Context, opt BenchmarkResultsOptions) (*BenchmarkResults, error) {
	where, args := "", []any{}
	if opt.RunID != "" {
		n, ok := parseBenchmarkRunID(opt.RunID)
		if !ok {
			return nil, fmt.Errorf("%w: benchmark run %q", ErrNotFound, opt.RunID)
		}
		where, args = `WHERE id = ?`, []any{n}
	}
	var runs []BenchmarkRun
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		if runs, err = s.queryBenchmarkRuns(ctx, tx, where, args...); err != nil {
			return err
		}
		if opt.RunID != "" && len(runs) == 0 {
			return fmt.Errorf("%w: benchmark run %q", ErrNotFound, opt.RunID)
		}
		if opt.SetName != "" {
			runs = slices.DeleteFunc(runs, func(r BenchmarkRun) bool { return r.SetName != opt.SetName })
		}
		if opt.Flow != "" {
			runs = slices.DeleteFunc(runs, func(r BenchmarkRun) bool { return !slices.Contains(r.Flows, opt.Flow) })
			for i := range runs {
				runs[i].Flows = []string{opt.Flow}
			}
		}
		for i := range runs {
			// queryBenchmarkRuns が返した ID なので、読めないことは無い。
			n, _ := parseBenchmarkRunID(runs[i].ID)
			if runs[i].Trials, err = loadBenchmarkTrials(ctx, tx, n); err != nil {
				return err
			}
			if opt.Flow != "" {
				runs[i].Trials = slices.DeleteFunc(runs[i].Trials, func(t BenchmarkTrial) bool { return t.Flow != opt.Flow })
			}
		}
		return nil
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	out := &BenchmarkResults{Tables: benchmarkResultTables(runs), Cases: []BenchmarkCaseResult{}}
	if opt.RunID != "" && len(runs) == 1 {
		out.Cases = benchmarkCaseResults(runs[0].Trials)
	}
	return out, nil
}

// benchmarkResultTables は実行（作った順）を、題材の組と版ごとの表にまとめる。
func benchmarkResultTables(runs []BenchmarkRun) []BenchmarkResultTable {
	type key struct{ name, version string }
	rows := map[key][]BenchmarkFlowResult{}
	for _, r := range runs {
		k := key{r.SetName, r.SetVersion}
		for _, flow := range r.Flows {
			rows[k] = append(rows[k], benchmarkFlowResult(r, flow))
		}
	}
	out := make([]BenchmarkResultTable, 0, len(rows))
	for k, v := range rows {
		out = append(out, BenchmarkResultTable{SetName: k.name, SetVersion: k.version, Rows: v})
	}
	slices.SortFunc(out, func(a, b BenchmarkResultTable) int {
		return cmp.Or(cmp.Compare(a.SetName, b.SetName), cmp.Compare(a.SetVersion, b.SetVersion))
	})
	return out
}

// benchmarkFlowResult は実行 r の中のフロー flow の成績を数える。
func benchmarkFlowResult(r BenchmarkRun, flow string) BenchmarkFlowResult {
	out := BenchmarkFlowResult{RunID: r.ID, Flow: flow, RunDate: r.CreatedAt.In(time.Local).Format(MetricsDateLayout)}
	models, efforts := map[string]map[string]bool{}, map[string]map[string]bool{}
	var costs, durations, reworks []float64
	out.RunFinished = r.State == BenchmarkStateFinished
	for _, tr := range r.Trials {
		if tr.Flow != flow {
			continue
		}
		// 定義は実行を作った時点の写しなので、同じフローの試行はどれも同じ値。
		out.DefinitionSource, out.DefinitionSHA256 = tr.DefinitionSource, tr.DefinitionSHA256
		if !tr.Result.counted() {
			continue
		}
		out.Trials++
		if tr.Result == BenchmarkTrialPassed {
			out.Passed++
		}
		addBenchmarkConditions(models, tr.Models)
		addBenchmarkConditions(efforts, tr.Efforts)
		if tr.CostUSD != nil {
			costs = append(costs, *tr.CostUSD)
		}
		if tr.DurationMS != nil {
			durations = append(durations, float64(*tr.DurationMS)/1000)
		}
		if tr.ReworkCount != nil {
			reworks = append(reworks, float64(*tr.ReworkCount))
		}
	}
	out.Models, out.Efforts = benchmarkConditions(models), benchmarkConditions(efforts)
	out.PassedRange = benchmarkPassedRange(out.Passed, out.Trials)
	out.Cost = benchmarkMean(costs, out.Trials)
	out.DurationSeconds = benchmarkMean(durations, out.Trials)
	out.LimitReworkCount = benchmarkMean(reworks, out.Trials)
	// 費用か時間のどちらかに値の無い試行があれば、両方を null にする（値の記録の無い試行がある行）。
	if len(costs) == out.Trials && len(durations) == out.Trials {
		out.CostPerPassed = benchmarkPerPassed(costs, out.Trials, out.Passed)
		out.DurationSecondsPerPassed = benchmarkPerPassed(durations, out.Trials, out.Passed)
	}
	return out
}

// benchmarkPerPassed は、数える試行 trials 件の値の合計を通過した試行の数 passed で割った値。
// 通過が 0、または値の記録の無い試行がある（values が trials 件に満たない）ときは nil。
func benchmarkPerPassed(values []float64, trials, passed int) *float64 {
	if passed == 0 || len(values) < trials {
		return nil
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	per := sum / float64(passed)
	return &per
}

func addBenchmarkConditions(into map[string]map[string]bool, values map[string]string) {
	for name, v := range values {
		if into[name] == nil {
			into[name] = map[string]bool{}
		}
		into[name][v] = true
	}
}

func benchmarkConditions(sets map[string]map[string]bool) map[string][]string {
	out := make(map[string][]string, len(sets))
	for name, set := range sets {
		out[name] = sortedKeys(set)
	}
	return out
}

// benchmarkPassedRange は、Wilson の方法の通過の割合の 90% の範囲に試行の数を掛け、外側へ丸めた整数の幅。
// 試行が 2 未満なら nil。
func benchmarkPassedRange(passed, trials int) *BenchmarkCountRange {
	if trials < 2 {
		return nil
	}
	n := float64(trials)
	p := float64(passed) / n
	z2 := benchmarkRangeZ * benchmarkRangeZ
	denom := 1 + z2/n
	center := (p + z2/(2*n)) / denom
	half := benchmarkRangeZ * math.Sqrt(p*(1-p)/n+z2/(4*n*n)) / denom
	// 端（通過が 0 か全部）では範囲の端がちょうど 0 か n になる。浮動小数の誤差で外の整数へ丸めないようにする。
	const tolerance = 1e-9
	return &BenchmarkCountRange{
		Low:  max(0, int(math.Floor((center-half)*n+tolerance))),
		High: min(trials, int(math.Ceil((center+half)*n-tolerance))),
	}
}

// benchmarkMean は trials 件の試行の値の平均と、平均 ± 1.645 × 標本の標準偏差（n−1 で割る）÷ √n の幅（0 未満は 0）。
// values は値の記録がある試行の分で、trials 件に満たなければ、足りない数だけを返す。
func benchmarkMean(values []float64, trials int) BenchmarkMean {
	if missing := trials - len(values); missing > 0 || trials == 0 {
		return BenchmarkMean{MissingTrials: missing}
	}
	n := float64(len(values))
	var sum float64
	for _, v := range values {
		sum += v
	}
	mean := sum / n
	out := BenchmarkMean{Mean: &mean}
	if len(values) < 2 {
		return out
	}
	var squares float64
	for _, v := range values {
		squares += (v - mean) * (v - mean)
	}
	half := benchmarkRangeZ * math.Sqrt(squares/(n-1)) / math.Sqrt(n)
	out.Range = &BenchmarkRange{Low: max(0, mean-half), High: max(0, mean+half)}
	return out
}

// benchmarkCaseResults は回す順の試行を、題材 × 何回目 ごとの行にまとめる。
func benchmarkCaseResults(trials []BenchmarkTrial) []BenchmarkCaseResult {
	type key struct {
		caseID string
		repeat int
	}
	index := map[key]int{}
	out := []BenchmarkCaseResult{}
	for _, tr := range trials {
		k := key{tr.CaseID, tr.Repeat}
		i, ok := index[k]
		if !ok {
			i = len(out)
			index[k] = i
			out = append(out, BenchmarkCaseResult{CaseID: tr.CaseID, Repeat: tr.Repeat})
		}
		c := BenchmarkCaseTrial{Flow: tr.Flow, Result: tr.Result, Reason: tr.Reason}
		if tr.Result.counted() {
			c.CostUSD, c.LimitReworkCount = tr.CostUSD, tr.ReworkCount
			if tr.DurationMS != nil {
				seconds := float64(*tr.DurationMS) / 1000
				c.DurationSeconds = &seconds
			}
		}
		out[i].Trials = append(out[i].Trials, c)
	}
	return out
}
