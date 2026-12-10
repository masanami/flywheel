package view

import "github.com/masanami/flywheel/internal/core"

// このファイルは `flywheel metrics flows --json` の成功時の形（docs/features/flow-metrics.md の「3. 指標の数え方」と
// 「4. 出し方」）と、指標の数え方の文を置く。types.gen.ts の根には入れない。

// FlowMetricsResponse は metrics flows の --json の最上位。
type FlowMetricsResponse struct {
	Definitions map[string]MetricsDefinition `json:"definitions"`
	Filters     FlowMetricsFilters           `json:"filters"`
	Period      MetricsPeriod                `json:"period"`
	Versions    []FlowVersion                `json:"versions"`
}

// FlowMetricsFilters は指定した絞り込み。指定が無ければ空の配列。
type FlowMetricsFilters struct {
	Flows []string `json:"flows"`
	Repos []string `json:"repos"`
}

// FlowVersion はフローの版 1 つ分。content_sha256 は、hash_kind が yaml_only なら定義の YAML のハッシュ、unknown なら null。
type FlowVersion struct {
	ContentSHA256         *string            `json:"content_sha256"`
	FirstSeenAt           string             `json:"first_seen_at"`
	Flow                  string             `json:"flow"`
	HashKind              string             `json:"hash_kind"`
	Metrics               FlowVersionMetrics `json:"metrics"`
	MixedVersionTaskCount int                `json:"mixed_version_task_count"`
	Source                []string           `json:"source"`
	Steps                 []FlowStep         `json:"steps"`
	TaskCount             int                `json:"task_count"`
}

// FlowVersionMetrics は版の 10 個の指標。
type FlowVersionMetrics struct {
	CompletionRejections FlowCount            `json:"completion_rejections"`
	Cost                 FlowCost             `json:"cost"`
	DurationByStep       FlowDurationByStep   `json:"duration_by_step"`
	DurationTotal        FlowDuration         `json:"duration_total"`
	HumanStops           FlowCount            `json:"human_stops"`
	HumanWait            FlowHumanWait        `json:"human_wait"`
	Outcomes             FlowOutcomes         `json:"outcomes"`
	Redelegations        FlowCount            `json:"redelegations"`
	ResidualFindings     FlowResidualFindings `json:"residual_findings"`
	ReworkCount          FlowCount            `json:"rework_count"`
}

// FlowCost は費用（USD）。
type FlowCost struct {
	Mean            *float64 `json:"mean"`
	Median          *float64 `json:"median"`
	Total           float64  `json:"total"`
	UnknownCostRuns int      `json:"unknown_cost_runs"`
}

// FlowDuration は時間（全体。秒）。
type FlowDuration struct {
	Mean   *float64 `json:"mean"`
	Median *float64 `json:"median"`
	Total  float64  `json:"total"`
}

// FlowHumanWait は人の待ち（秒）。
type FlowHumanWait struct {
	Mean      *float64 `json:"mean"`
	Median    *float64 `json:"median"`
	OpenHolds int      `json:"open_holds"`
	Total     float64  `json:"total"`
}

// FlowCount は件数の指標。中央値は持たない。
type FlowCount struct {
	Mean  *float64 `json:"mean"`
	Total int      `json:"total"`
}

// FlowResidualFindings は残った指摘。数えられるタスクが無ければ mean は null。
type FlowResidualFindings struct {
	Mean      *float64 `json:"mean"`
	Total     int      `json:"total"`
	Uncounted int      `json:"uncounted"`
}

// FlowDurationByStep はステップごとの時間の合計と、作業・待ちの小計（秒）。
type FlowDurationByStep struct {
	ByStep map[string]float64 `json:"by_step"`
	Wait   float64            `json:"wait"`
	Work   float64            `json:"work"`
}

// FlowOutcomes は最後の実行の終わり方ごとのタスクの件数。
type FlowOutcomes struct {
	Cancelled int `json:"cancelled"`
	Failed    int `json:"failed"`
	Succeeded int `json:"succeeded"`
}

// FlowStep は版の中のステップ 1 つ分。費用は USD、時間は秒。
type FlowStep struct {
	CostTotal      float64        `json:"cost_total"`
	DurationMedian *float64       `json:"duration_median"`
	DurationTotal  float64        `json:"duration_total"`
	Effort         []string       `json:"effort"`
	ModelsUsed     []string       `json:"models_used"`
	Name           string         `json:"name"`
	Outcomes       map[string]int `json:"outcomes"`
	Runs           int            `json:"runs"`
}

// flowMetricsPeriodText はどの指標にも共通の、対象のタスクの取り方。
const flowMetricsPeriodText = "対象のタスクは、最後の実行が終わった日（ローカルの時刻の日付）が期間（両端を含む）にあり、終わっていない実行を持たないタスク。版はタスクの最後の実行の版"

// FlowMetricsDefinitions は指標の識別子をキーにした数え方の文を返す。
func FlowMetricsDefinitions() map[string]MetricsDefinition {
	def := func(numerator, denominator string) MetricsDefinition {
		return MetricsDefinition{Numerator: numerator, Denominator: denominator, Period: flowMetricsPeriodText}
	}
	const perTask = "版の対象のタスクの数（合計と平均）"
	return map[string]MetricsDefinition{
		"cost": def("タスクの全部の実行の費用（USD）の合計。上限額で計上した（費用が分からない）ステップを含む実行の件数を unknown_cost_runs に添える。Claude のステップの中から別に起動する Codex のレビューの費用は、ステップの費用に入っていないので、含まない（Codex が実行するステップの概算の費用は含む）",
			"版の対象のタスクの数（合計・平均・中央値）"),
		"duration_total": def("タスクの最初の実行の開始から、最後の実行の終了まで（秒）",
			"版の対象のタスクの数（合計・平均・中央値）"),
		"duration_by_step": def("ステップの名前ごとの、終わったステップの時間（秒）の合計。関門のステップは待ち（wait）、ほかは作業（work）の小計に入れる",
			"なし（版の対象のタスクの全部の実行の合計）"),
		"human_wait": def("タスクに結んだ人の保留の、立ってから答えられる（答えが無ければ閉じる）まで（秒）の合計。答えも閉じもされていない保留は集計の時刻までを入れ、件数を open_holds に添える。ステップの時間からは引かない",
			"版の対象のタスクの数（合計・平均・中央値。保留の無いタスクは 0）"),
		"human_stops": def("タスクに結んだ人の保留の件数",
			"版の対象のタスクの数（合計と平均。保留の無いタスクは 0）"),
		"completion_rejections": def("完了の検証がタスクを「満たしていない」と判定した回数。コンフリクトと品質の検査の回し直しのために core が判定を置き換えた回と、オーナーの完了確認での差し戻しは含まない",
			perTask),
		"rework_count": def("各実行の中で、関門でない同じ名前のステップが 2 回目以降に始まった回数",
			perTask),
		"residual_findings": def("タスクの最後の実行で、指摘の数を持つ終わったステップのうち、いちばん後のものの指摘の数。そういうステップが無いタスクは数えず、件数を uncounted に添える",
			"版の対象のタスクのうち、指摘の数を数えられるタスクの数（合計と平均）"),
		"redelegations": def("タスクの実行の件数から 1 を引いた数",
			perTask),
		"outcomes": def("タスクの最後の実行の終わり方（成功・失敗・取り消し）ごとのタスクの件数",
			"なし（件数の内訳）"),
	}
}

// FromFlowMetrics は core の集計結果を --json の形へ写す。
func FromFlowMetrics(r *core.FlowMetricsResult) FlowMetricsResponse {
	versions := make([]FlowVersion, 0, len(r.Versions))
	for _, v := range r.Versions {
		steps := make([]FlowStep, 0, len(v.Steps))
		for _, s := range v.Steps {
			steps = append(steps, FlowStep{
				CostTotal: s.CostTotal, DurationMedian: s.DurationMedian, DurationTotal: s.DurationTotal,
				Effort: append([]string{}, s.Effort...), ModelsUsed: append([]string{}, s.ModelsUsed...), Name: s.Name, Outcomes: s.Outcomes, Runs: s.Runs,
			})
		}
		m := v.Metrics
		versions = append(versions, FlowVersion{
			ContentSHA256: v.ContentSHA256, FirstSeenAt: v.FirstSeenAt, Flow: v.Flow, HashKind: string(v.HashKind),
			Metrics: FlowVersionMetrics{
				CompletionRejections: flowCount(m.CompletionRejections),
				Cost:                 FlowCost{Mean: m.Cost.Mean, Median: m.Cost.Median, Total: m.Cost.Total, UnknownCostRuns: m.Cost.UnknownCostRuns},
				DurationByStep:       FlowDurationByStep{ByStep: m.DurationByStep.ByStep, Wait: m.DurationByStep.Wait, Work: m.DurationByStep.Work},
				DurationTotal:        FlowDuration{Mean: m.DurationTotal.Mean, Median: m.DurationTotal.Median, Total: m.DurationTotal.Total},
				HumanStops:           flowCount(m.HumanStops),
				HumanWait:            FlowHumanWait{Mean: m.HumanWait.Mean, Median: m.HumanWait.Median, OpenHolds: m.HumanWait.OpenHolds, Total: m.HumanWait.Total},
				Outcomes:             FlowOutcomes{Cancelled: m.Outcomes.Cancelled, Failed: m.Outcomes.Failed, Succeeded: m.Outcomes.Succeeded},
				Redelegations:        flowCount(m.Redelegations),
				ResidualFindings:     FlowResidualFindings{Mean: m.ResidualFindings.Mean, Total: m.ResidualFindings.Total, Uncounted: m.ResidualFindings.Uncounted},
				ReworkCount:          flowCount(m.ReworkCount),
			},
			MixedVersionTaskCount: v.MixedVersionTaskCount, Source: append([]string{}, v.Source...), Steps: steps, TaskCount: v.TaskCount,
		})
	}
	return FlowMetricsResponse{
		Definitions: FlowMetricsDefinitions(),
		Filters:     FlowMetricsFilters{Flows: append([]string{}, r.Flows...), Repos: append([]string{}, r.Repos...)},
		Period:      MetricsPeriod{Since: r.Since, Until: r.Until},
		Versions:    versions,
	}
}

func flowCount(c core.FlowCountMetric) FlowCount {
	return FlowCount{Mean: c.Mean, Total: c.Total}
}
