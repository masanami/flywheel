package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// runMetrics は `flywheel metrics [--since <日付>] [--until <日付>] [--json]` の実装
// （docs/features/m4.5-learning-and-self-improvement.md §効果の測定）。core.Store.Metrics を呼ぶだけで、
// 集計の規則は core が持つ。判断点も `claude` も起動せず、ストアを書かない。
// `--compare <C-ID>`（S4）は適用の時点の前後の組を比べ、`--since`・`--until` とは同時に指定できない。
func runMetrics(a Args) (any, error) {
	if id, ok := a.Values["compare"]; ok {
		_, hasSince := a.Values["since"]
		_, hasUntil := a.Values["until"]
		if hasSince || hasUntil {
			return nil, NewError(CodeUsageError, "--compare は --since・--until と同時に指定できません")
		}
		r, err := a.Store.MetricsCompare(context.Background(), id)
		if err != nil {
			return nil, mapCoreErr(err)
		}
		return textOutput{json: view.FromMetricsCompare(r), text: metricsCompareText(r)}, nil
	}
	since, until, err := metricsPeriodArgs(a)
	if err != nil {
		return nil, err
	}
	m, err := a.Store.Metrics(context.Background(), core.MetricsOptions{Since: since, Until: until})
	if err != nil {
		return nil, mapCoreErr(err)
	}
	return textOutput{json: view.FromMetrics(m), text: metricsText(m)}, nil
}

// metricsPeriodArgs は --since・--until をローカルの時刻の日付として読む。指定の無い端は nil。
// `metrics` と `metrics flows` が同じ受け方をする。
func metricsPeriodArgs(a Args) (since, until *time.Time, err error) {
	for _, f := range []struct {
		name string
		dst  **time.Time
	}{{"since", &since}, {"until", &until}} {
		v, ok := a.Values[f.name]
		if !ok {
			continue
		}
		d, perr := time.ParseInLocation(core.MetricsDateLayout, v, time.Local)
		if perr != nil {
			return nil, nil, NewError(CodeUsageError, fmt.Sprintf("--%s は YYYY-MM-DD の日付で指定してください: %q", f.name, v))
		}
		*f.dst = &d
	}
	return since, until, nil
}

func metricsFloat(v *float64, format string) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf(format, *v)
}

func metricsCounts(m map[string]int) string {
	if len(m) == 0 {
		return "なし"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, " ")
}

// metricsText は --json 無しの metrics の表示（形式の安定は保証しない）。
func metricsText(m *core.MetricsResult) string {
	bound := func(p *string) string {
		if p == nil {
			return "(制限なし)"
		}
		return *p
	}
	var b strings.Builder
	fmt.Fprintf(&b, "期間: %s 〜 %s\n", bound(m.Since), bound(m.Until))
	fmt.Fprintf(&b, "対象の課題: %d 件\n", m.TargetChallenges)
	r := m.RejectionRate
	fmt.Fprintf(&b, "差し戻し率: %s (%d/%d) 欄ごと: %s\n", metricsFloat(r.Value, "%.3f"), r.Numerator, r.Denominator, metricsCounts(r.ByField))
	fmt.Fprintf(&b, "resume の回数: %d 課題あたり %s\n", m.ResumeCount.Total, metricsFloat(m.ResumeCount.PerChallenge, "%.3f"))
	c := m.CostPerChallenge
	fmt.Fprintf(&b, "1 課題あたりの費用: 平均 %s USD 中央値 %s USD 費用不明の run %d 件\n",
		metricsFloat(c.Mean, "%.4f"), metricsFloat(c.Median, "%.4f"), c.UnknownCostRuns)
	fmt.Fprintf(&b, "人の承認の件数: %d 件\n", m.ApprovalCount.Total)
	for _, row := range m.ApprovalCount.By {
		fmt.Fprintf(&b, "  %s %s channel=%s verification=%s: %d\n", row.Kind, row.Decision, row.Channel, row.Verification, row.Count)
	}
	o := m.Occurrences
	fmt.Fprintf(&b, "発生の件数: 種類 %s\n", metricsCounts(o.ByKind))
	fmt.Fprintf(&b, "  原因 %s\n", metricsCounts(o.ByCause))
	fmt.Fprintf(&b, "  層 %s\n", metricsCounts(o.ByLayer))
	fmt.Fprintf(&b, "  未分類 %d 未処理 %d\n", o.Unclassified, o.Unprocessed)
	return b.String()
}

// metricsCompareText は --json 無しの metrics --compare の表示（形式の安定は保証しない）。
func metricsCompareText(r *core.MetricsCompareResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "比べる課題: %s 適用の時点: %s\n", r.ChallengeID, r.AppliedAt)
	for _, g := range []struct {
		name string
		g    core.MetricsGroup
	}{{"前", r.Before}, {"後", r.After}} {
		fmt.Fprintf(&b, "[%s] 対象の課題: %d 件\n", g.name, g.g.TargetChallenges)
		rr := g.g.RejectionRate
		fmt.Fprintf(&b, "  差し戻し率: %s (%d/%d)\n", metricsFloat(rr.Value, "%.3f"), rr.Numerator, rr.Denominator)
		fmt.Fprintf(&b, "  resume の回数: %d 課題あたり %s\n", g.g.ResumeCount.Total, metricsFloat(g.g.ResumeCount.PerChallenge, "%.3f"))
		c := g.g.CostPerChallenge
		fmt.Fprintf(&b, "  1 課題あたりの費用: 平均 %s USD 中央値 %s USD 費用不明の run %d 件\n",
			metricsFloat(c.Mean, "%.4f"), metricsFloat(c.Median, "%.4f"), c.UnknownCostRuns)
		fmt.Fprintf(&b, "  人の承認の件数: %d 件\n", g.g.ApprovalCount.Total)
	}
	return b.String()
}
