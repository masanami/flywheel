package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// runBenchmarkResults は `flywheel benchmark results [--set default|full] [<識別>] [--json]` の実装
// （docs/features/benchmark.md の「CLI（S1）」）。集計の規則は core が持つ。ストアを書かない。
func runBenchmarkResults(a Args) (any, error) {
	var opt core.BenchmarkResultsOptions
	if set, ok := a.Values["set"]; ok {
		if set != "default" && set != "full" {
			return nil, NewError(CodeUsageError, fmt.Sprintf("--set は default か full を指定してください: %q", set))
		}
		opt.SetName = set
	}
	if len(a.Positional) > 0 {
		if opt.RunID = a.Positional[0]; opt.RunID == "" {
			// core の空の RunID は「絞らない」なので、ここで断る。
			return nil, NewError(CodeNotFound, `ベンチマークの実行 "" はありません`)
		}
	}
	r, err := a.Store.BenchmarkResults(context.Background(), opt)
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromBenchmarkResults(r), text: benchmarkResultsText(r)}, nil
}

var (
	benchmarkResultColumns = []string{"run", "flow", "passed", "cost_usd", "duration_seconds", "limit_rework_count", "models", "effort", "source", "hash", "date"}
	benchmarkCaseColumns   = []string{"case", "repeat", "flow", "result", "cost_usd", "duration_seconds", "limit_rework_count", "reason"}
)

// benchmarkResultsText は --json 無しの benchmark results の表示。題材の組と版ごとの表と、実行を指定したときは
// 題材 × 何回目 ごとの結果（フローごとに 1 行）。数値の桁は metrics flows に合わせ、幅は〔下〜上〕で添える。
func benchmarkResultsText(r *core.BenchmarkResults) string {
	var b strings.Builder
	if len(r.Tables) == 0 {
		b.WriteString("ベンチマークの成績はありません\n")
	}
	for i, t := range r.Tables {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "題材の組: %s（版 %s）\n", escapeControl(t.SetName), escapeControl(t.SetVersion))
		rows := make([][]string, 0, len(t.Rows))
		for _, row := range t.Rows {
			rows = append(rows, benchmarkResultCells(row))
		}
		writeTable(&b, benchmarkResultColumns, rows)
	}
	if len(r.Cases) > 0 {
		b.WriteString("\n題材ごとの結果:\n")
		var rows [][]string
		for _, c := range r.Cases {
			for _, tr := range c.Trials {
				rows = append(rows, benchmarkCaseCells(c, tr))
			}
		}
		writeTable(&b, benchmarkCaseColumns, rows)
	}
	b.WriteString("\n注: " + view.BenchmarkCostNote + "\n")
	return b.String()
}

// benchmarkResultCells は成績の表の 1 行（benchmarkResultColumns の順）。
func benchmarkResultCells(r core.BenchmarkFlowResult) []string {
	passed := fmt.Sprintf("%d / %d", r.Passed, r.Trials)
	if r.PassedRange != nil {
		passed += fmt.Sprintf("〔%d〜%d〕", r.PassedRange.Low, r.PassedRange.High)
	}
	hash := []rune(r.DefinitionSHA256)
	return []string{
		r.RunID, escapeControl(r.Flow), passed,
		benchmarkMeanCell(r.Cost, func(v float64) string { return metricsFloat(&v, "%.4f") }),
		benchmarkMeanCell(r.DurationSeconds, func(v float64) string { return flowSeconds(&v) }),
		benchmarkMeanCell(r.LimitReworkCount, func(v float64) string { return metricsFloat(&v, "%.3f") }),
		benchmarkConditionCell(r.Models), benchmarkConditionCell(r.Efforts),
		escapeControl(r.DefinitionSource), escapeControl(string(hash[:min(len(hash), 12)])), r.RunDate,
	}
}

// benchmarkMeanCell は平均と、あれば幅。平均が無ければ -（値の記録が無い試行のためなら、その数を添える）。
func benchmarkMeanCell(m core.BenchmarkMean, format func(float64) string) string {
	if m.MissingTrials > 0 {
		return fmt.Sprintf("-（記録なし %d 試行）", m.MissingTrials)
	}
	if m.Mean == nil {
		return "-"
	}
	cell := format(*m.Mean)
	if m.Range != nil {
		cell += "〔" + format(m.Range.Low) + "〜" + format(m.Range.High) + "〕"
	}
	return cell
}

// benchmarkConditionCell は「変数=値」を変数の名前の順につないだ欄。1 つの変数の値が複数なら | でつなぐ。
func benchmarkConditionCell(values map[string][]string) string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	cells := make([]string, 0, len(names))
	for _, name := range names {
		cells = append(cells, name+"="+strings.Join(values[name], "|"))
	}
	return flowListCell(cells)
}

// benchmarkCaseCells は題材ごとの結果の 1 行（benchmarkCaseColumns の順）。
func benchmarkCaseCells(c core.BenchmarkCaseResult, tr core.BenchmarkCaseTrial) []string {
	result := "-"
	switch tr.Result {
	case core.BenchmarkTrialPassed:
		result = "通過"
	case core.BenchmarkTrialFailed:
		result = "未通過"
	case core.BenchmarkTrialCancelled:
		result = "取り消し"
	}
	rework := "-"
	if tr.LimitReworkCount != nil {
		rework = fmt.Sprint(*tr.LimitReworkCount)
	}
	reason := "-"
	if tr.Reason != "" {
		reason = escapeControl(tr.Reason)
	}
	return []string{
		escapeControl(c.CaseID), fmt.Sprint(c.Repeat), escapeControl(tr.Flow), result,
		metricsFloat(tr.CostUSD, "%.4f"), flowSeconds(tr.DurationSeconds), rework, reason,
	}
}
