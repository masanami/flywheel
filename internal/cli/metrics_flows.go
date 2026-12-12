package cli

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// runMetricsFlows は `flywheel metrics flows [--since <日付>] [--until <日付>] [--repo <owner/name>]... [--flow <名前>]... [--json]`
// の実装（docs/features/flow-metrics.md の「4. 出し方」）。core.Store.FlowMetrics に現在時刻を渡して呼ぶだけで、
// 集計の規則は core が持つ。判断点も `claude` も起動せず、ストアを書かない。
func runMetricsFlows(a Args) (any, error) {
	since, until, err := metricsPeriodArgs(a)
	if err != nil {
		return nil, err
	}
	if since != nil && until != nil && since.After(*until) {
		return nil, NewError(CodeUsageError, fmt.Sprintf("--since は --until 以前の日付を指定してください: %q は %q より後です", a.Values["since"], a.Values["until"]))
	}
	r, err := a.Store.FlowMetrics(context.Background(), core.FlowMetricsOptions{
		Since: since, Until: until, Repos: a.Multi["repo"], Flows: a.Multi["flow"],
	}, time.Now())
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromFlowMetrics(r), text: flowMetricsText(r)}, nil
}

// flowYAMLOnlyMark は YAML だけのハッシュの版の hash の後ろに付ける記号。
const flowYAMLOnlyMark = "*"

const flowYAMLOnlyNote = flowYAMLOnlyMark + " は「YAML だけのハッシュ」の版（定義の YAML だけから作ったハッシュで、指示文・出力の型・スクリプトの違いは見分けない）"

var (
	flowComparisonColumns = []string{
		"flow", "source", "hash", "first_seen", "tasks",
		"cost", "duration_total", "human_wait", "human_stops", "completion_rejections", "rework_count", "residual_findings", "redelegations",
		"duration_by_step.work", "duration_by_step.wait",
		"outcomes.succeeded", "outcomes.failed", "outcomes.cancelled",
	}
	flowStepColumns = []string{"name", "runs", "outcomes", "duration_total", "duration_median", "cost_total", "models_used", "effort"}
)

// flowMetricsText は --json 無しの metrics flows の表示。版ごとに 1 行の比較の表と、その下に版ごとのステップの表。
// 版が無ければ比較の表の見出しだけを出す。
func flowMetricsText(r *core.FlowMetricsResult) string {
	rows := make([][]string, 0, len(r.Versions))
	yamlOnly := false
	for _, v := range r.Versions {
		yamlOnly = yamlOnly || v.HashKind == core.FlowHashKindYAMLOnly
		rows = append(rows, flowComparisonRow(v))
	}
	var b strings.Builder
	writeTable(&b, flowComparisonColumns, rows)
	if yamlOnly {
		b.WriteString(flowYAMLOnlyNote + "\n")
	}
	for _, v := range r.Versions {
		fmt.Fprintf(&b, "\nステップ: %s %s (first_seen %s)\n", escapeControl(v.Flow), flowHashCell(v), v.FirstSeenAt)
		steps := make([][]string, 0, len(v.Steps))
		for _, s := range v.Steps {
			steps = append(steps, flowStepCells(s))
		}
		writeTable(&b, flowStepColumns, steps)
	}
	return b.String()
}

// writeTable は見出しと行を、列の幅を揃えて書く。欄はタブと改行を含まないこと。
func writeTable(b *strings.Builder, header []string, rows [][]string) {
	w := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)
	for _, row := range append([][]string{header}, rows...) {
		// strings.Builder への書き込みは失敗しない。
		_, _ = fmt.Fprintln(w, strings.Join(row, "\t"))
	}
	_ = w.Flush()
}

// flowComparisonRow は比較の表の 1 行（flowComparisonColumns の順）。
func flowComparisonRow(v core.FlowVersionMetrics) []string {
	m := v.Metrics
	perTask := func(total float64) string {
		if v.TaskCount == 0 {
			return "-"
		}
		mean := total / float64(v.TaskCount)
		return flowSeconds(&mean)
	}
	return []string{
		escapeControl(v.Flow), flowListCell(v.Source), flowHashCell(v), v.FirstSeenAt, fmt.Sprint(v.TaskCount),
		metricsFloat(m.Cost.Mean, "%.4f"),
		flowSeconds(m.DurationTotal.Mean),
		flowSeconds(m.HumanWait.Mean),
		metricsFloat(m.HumanStops.Mean, "%.3f"),
		metricsFloat(m.CompletionRejections.Mean, "%.3f"),
		metricsFloat(m.ReworkCount.Mean, "%.3f"),
		metricsFloat(m.ResidualFindings.Mean, "%.3f"),
		metricsFloat(m.Redelegations.Mean, "%.3f"),
		perTask(m.DurationByStep.Work),
		perTask(m.DurationByStep.Wait),
		fmt.Sprint(m.Outcomes.Succeeded), fmt.Sprint(m.Outcomes.Failed), fmt.Sprint(m.Outcomes.Cancelled),
	}
}

// flowStepCells はステップの表の 1 行（flowStepColumns の順）。
func flowStepCells(s core.FlowStepMetrics) []string {
	names := make([]string, 0, len(s.Outcomes))
	for name := range s.Outcomes {
		names = append(names, name)
	}
	slices.Sort(names)
	outcomes := make([]string, 0, len(names))
	for _, name := range names {
		outcomes = append(outcomes, fmt.Sprintf("%s=%d", name, s.Outcomes[name]))
	}
	return []string{
		escapeControl(s.Name), fmt.Sprint(s.Runs), flowListCell(outcomes),
		flowSeconds(&s.DurationTotal), flowSeconds(s.DurationMedian), metricsFloat(&s.CostTotal, "%.4f"),
		flowListCell(s.ModelsUsed), flowListCell(s.Effort),
	}
}

// flowHashCell は版のハッシュの先頭 12 文字。YAML だけのハッシュには * を付け、ハッシュの無い版は - にする。
func flowHashCell(v core.FlowVersionMetrics) string {
	if v.HashKind == core.FlowHashKindUnknown || v.ContentSHA256 == nil {
		return "-"
	}
	hash := []rune(*v.ContentSHA256)
	cell := escapeControl(string(hash[:min(len(hash), 12)]))
	if v.HashKind == core.FlowHashKindYAMLOnly {
		cell += flowYAMLOnlyMark
	}
	return cell
}

// flowListCell は値の一覧をカンマでつないだ欄。空の一覧は -。値は委譲先の出力の写しなので、制御文字を見える形にする。
func flowListCell(values []string) string {
	if len(values) == 0 {
		return "-"
	}
	return escapeControl(strings.Join(values, ","))
}

// flowSeconds は秒を四捨五入した整数で出す（%.0f の偶数への丸めは使わない）。nil は -。
func flowSeconds(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.0f", math.Round(*v))
}
