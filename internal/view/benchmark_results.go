package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは `flywheel benchmark results --json` の成功時の形（docs/features/benchmark.md の「成績」）と、
// 成績に添える注記を置く。types.gen.ts の根には入れない。

// BenchmarkCostNote は成績の費用に添える注記。
const BenchmarkCostNote = "フローの記録に入らない費用（標準のフローの Codex のレビューなど）は含まない"

// BenchmarkResultsResponse は benchmark results の --json の最上位。cases は実行を指定したときだけ行を持つ。
type BenchmarkResultsResponse struct {
	Cases  []BenchmarkCaseRow `json:"cases"`
	Note   string             `json:"note"`
	Tables []BenchmarkTable   `json:"tables"`
}

// BenchmarkTable は 1 つの題材の組の 1 つの版の成績の表。
type BenchmarkTable struct {
	Rows       []BenchmarkRow `json:"rows"`
	SetName    string         `json:"set_name"`
	SetVersion string         `json:"set_version"`
}

// BenchmarkRow はベンチマークの実行 × フロー の成績。費用は USD、時間は秒。passed_range は試行が 2 未満なら null。
// cost_usd_per_passed・duration_seconds_per_passed は通過 1 試行あたりの値で、通過が 0 か値の記録の無い試行があれば null。
// run_finished はそのベンチマークの実行が終わったか。
type BenchmarkRow struct {
	BenchmarkRunID           string               `json:"benchmark_run_id"`
	CostUSD                  BenchmarkMean        `json:"cost_usd"`
	CostUSDPerPassed         *float64             `json:"cost_usd_per_passed"`
	DefinitionSHA256         string               `json:"definition_sha256"`
	DefinitionSource         string               `json:"definition_source"`
	DurationSeconds          BenchmarkMean        `json:"duration_seconds"`
	DurationSecondsPerPassed *float64             `json:"duration_seconds_per_passed"`
	Efforts                  map[string][]string  `json:"efforts"`
	Flow                     string               `json:"flow"`
	LimitReworkCount         BenchmarkMean        `json:"limit_rework_count"`
	Models                   map[string][]string  `json:"models"`
	Passed                   int                  `json:"passed"`
	PassedRange              *BenchmarkCountRange `json:"passed_range"`
	RunDate                  string               `json:"run_date"`
	RunFinished              bool                 `json:"run_finished"`
	Trials                   int                  `json:"trials"`
}

// BenchmarkMean は 1 試行あたりの値。mean は試行が無いか値の無い試行があれば null、range は mean が null か
// 試行が 2 未満なら null。missing_trials は、数える試行のうち値の記録が無いものの数。
type BenchmarkMean struct {
	Mean          *float64        `json:"mean"`
	MissingTrials int             `json:"missing_trials"`
	Range         *BenchmarkRange `json:"range"`
}

// BenchmarkRange は平均の幅。
type BenchmarkRange struct {
	High float64 `json:"high"`
	Low  float64 `json:"low"`
}

// BenchmarkCountRange は件数の幅。
type BenchmarkCountRange struct {
	High int `json:"high"`
	Low  int `json:"low"`
}

// BenchmarkCaseRow は題材 × 何回目 の結果。trials はフローごと。
type BenchmarkCaseRow struct {
	CaseID string               `json:"case_id"`
	Repeat int                  `json:"repeat"`
	Trials []BenchmarkCaseTrial `json:"trials"`
}

// BenchmarkCaseTrial は 1 つのフローの試行の結果。result は passed・failed・cancelled で、まだ結果が無ければ null。
// reason は止まった理由。費用・時間・手戻りの回数は、通過・未通過でない試行では null。
type BenchmarkCaseTrial struct {
	CostUSD          *float64 `json:"cost_usd"`
	DurationSeconds  *float64 `json:"duration_seconds"`
	Flow             string   `json:"flow"`
	LimitReworkCount *int     `json:"limit_rework_count"`
	Reason           *string  `json:"reason"`
	Result           *string  `json:"result"`
}

// FromBenchmarkResults は core の成績を --json の形へ写す。
func FromBenchmarkResults(r *core.BenchmarkResults) BenchmarkResultsResponse {
	tables := make([]BenchmarkTable, 0, len(r.Tables))
	for _, t := range r.Tables {
		rows := make([]BenchmarkRow, 0, len(t.Rows))
		for _, row := range t.Rows {
			var passedRange *BenchmarkCountRange
			if row.PassedRange != nil {
				passedRange = &BenchmarkCountRange{High: row.PassedRange.High, Low: row.PassedRange.Low}
			}
			rows = append(rows, BenchmarkRow{
				BenchmarkRunID: row.RunID, CostUSD: benchmarkMean(row.Cost),
				DefinitionSHA256: row.DefinitionSHA256, DefinitionSource: row.DefinitionSource,
				DurationSeconds: benchmarkMean(row.DurationSeconds), Efforts: row.Efforts, Flow: row.Flow,
				LimitReworkCount: benchmarkMean(row.LimitReworkCount), Models: row.Models,
				Passed: row.Passed, PassedRange: passedRange, RunDate: row.RunDate, Trials: row.Trials,
				CostUSDPerPassed: row.CostPerPassed, DurationSecondsPerPassed: row.DurationSecondsPerPassed, RunFinished: row.RunFinished,
			})
		}
		tables = append(tables, BenchmarkTable{Rows: rows, SetName: t.SetName, SetVersion: t.SetVersion})
	}
	cases := make([]BenchmarkCaseRow, 0, len(r.Cases))
	for _, c := range r.Cases {
		trials := make([]BenchmarkCaseTrial, 0, len(c.Trials))
		for _, tr := range c.Trials {
			trials = append(trials, BenchmarkCaseTrial{
				CostUSD: tr.CostUSD, DurationSeconds: tr.DurationSeconds, Flow: tr.Flow, LimitReworkCount: tr.LimitReworkCount,
				Reason: nonEmpty(tr.Reason), Result: nonEmpty(string(tr.Result)),
			})
		}
		cases = append(cases, BenchmarkCaseRow{CaseID: c.CaseID, Repeat: c.Repeat, Trials: trials})
	}
	return BenchmarkResultsResponse{Cases: cases, Note: BenchmarkCostNote, Tables: tables}
}

func benchmarkMean(m core.BenchmarkMean) BenchmarkMean {
	out := BenchmarkMean{Mean: m.Mean, MissingTrials: m.MissingTrials}
	if m.Range != nil {
		out.Range = &BenchmarkRange{High: m.Range.High, Low: m.Range.Low}
	}
	return out
}

// nonEmpty は空文字を null にする。
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
