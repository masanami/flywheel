package view_test

// `flywheel metrics flows --json` の形（docs/features/flow-metrics.md の S1）の試験。

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// flowMetricIDs は指標の識別子。
var flowMetricIDs = []string{"completion_rejections", "cost", "duration_by_step", "duration_total", "human_stops", "human_wait", "outcomes", "redelegations", "residual_findings", "rework_count"}

// flowMetricsJSON は版が 1 つの結果を --json の形にして読み戻す。
func flowMetricsJSON(t *testing.T, v core.FlowVersionMetrics) map[string]any {
	t.Helper()
	b, err := json.Marshal(view.FromFlowMetrics(&core.FlowMetricsResult{Versions: []core.FlowVersionMetrics{v}}))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func object(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", v)
	}
	return m
}

func keysOf(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func firstVersion(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	return object(t, out["versions"].([]any)[0])
}

func sampleFlowVersion() core.FlowVersionMetrics {
	one, two := 1.0, 2.0
	hash := strings.Repeat("a", 64)
	count := func(n int) core.FlowCountMetric { return core.FlowCountMetric{Total: n, Mean: &one} }
	return core.FlowVersionMetrics{
		Flow: "ticket", Source: []string{"builtin"}, ContentSHA256: &hash, HashKind: core.FlowHashKindContent, FirstSeenAt: "2026-12-01",
		TaskCount: 2, MixedVersionTaskCount: 1,
		Metrics: core.FlowMetricValues{
			Cost:                 core.FlowCostMetric{FlowStat: core.FlowStat{Total: 3.5, Mean: &one, Median: &two}, UnknownCostRuns: 4},
			DurationTotal:        core.FlowStat{Total: 30, Mean: &one, Median: &two},
			DurationByStep:       core.FlowDurationByStep{ByStep: map[string]float64{"implement": 12}, Work: 12, Wait: 5},
			HumanWait:            core.FlowHumanWaitMetric{FlowStat: core.FlowStat{Total: 40, Mean: &one, Median: &two}, OpenHolds: 6},
			HumanStops:           count(7),
			CompletionRejections: count(8),
			ReworkCount:          count(9),
			ResidualFindings:     core.FlowResidualFindingsMetric{FlowCountMetric: count(10), Uncounted: 11},
			Redelegations:        count(12),
			Outcomes:             core.FlowOutcomeCounts{Succeeded: 2},
		},
		Steps: []core.FlowStepMetrics{{Name: "implement", Runs: 2, Outcomes: map[string]int{"pass": 2}, DurationTotal: 12, DurationMedian: &two, CostTotal: 1.5, ModelsUsed: []string{"m"}, Effort: []string{"high"}}},
	}
}

// AC-b45f4fc9: versions の要素のキー。
func TestFlowMetricsJSON_VersionElementKeys(t *testing.T) {
	out := flowMetricsJSON(t, sampleFlowVersion())
	if got := keysOf(out); !reflect.DeepEqual(got, []string{"definitions", "filters", "period", "versions"}) {
		t.Errorf("top keys = %v", got)
	}
	want := []string{"content_sha256", "first_seen_at", "flow", "hash_kind", "metrics", "mixed_version_task_count", "source", "steps", "task_count"}
	if got := keysOf(firstVersion(t, out)); !reflect.DeepEqual(got, want) {
		t.Errorf("version keys = %v, want %v", got, want)
	}
}

// unknown の版の content_sha256 は null、yaml_only の版は渡されたハッシュの値になる。
func TestFlowMetricsJSON_ContentSHA256IsNullOnlyForUnknownVersions(t *testing.T) {
	v := sampleFlowVersion()
	v.HashKind, v.ContentSHA256 = core.FlowHashKindUnknown, nil
	got := firstVersion(t, flowMetricsJSON(t, v))
	if val, ok := got["content_sha256"]; !ok || val != nil || got["hash_kind"] != "unknown" {
		t.Errorf("unknown version: content_sha256 = %v (present %v), hash_kind = %v", val, ok, got["hash_kind"])
	}
	hash := strings.Repeat("c", 64)
	v.HashKind, v.ContentSHA256 = core.FlowHashKindYAMLOnly, &hash
	got = firstVersion(t, flowMetricsJSON(t, v))
	if got["content_sha256"] != hash || got["hash_kind"] != "yaml_only" {
		t.Errorf("yaml_only version: content_sha256 = %v, hash_kind = %v", got["content_sha256"], got["hash_kind"])
	}
}

// AC-33650b00・AC-8a05669a・AC-191ab3e2・AC-895f9555・AC-2e8dff8f・AC-47be5c91・AC-177067d4・AC-1539ecb2・AC-ef8ee488・AC-b55568c3・
// AC-18708b4d・AC-bd32fca2: metrics の 10 個のキーと、各指標の値の形。値は同じ階層に平らに持つ。
func TestFlowMetricsJSON_MetricKeysAndShapes(t *testing.T) {
	metrics := object(t, firstVersion(t, flowMetricsJSON(t, sampleFlowVersion()))["metrics"])
	if got := keysOf(metrics); !reflect.DeepEqual(got, flowMetricIDs) {
		t.Fatalf("metrics keys = %v, want %v", got, flowMetricIDs)
	}
	for id, want := range map[string]map[string]any{
		"cost":                  {"total": 3.5, "mean": 1.0, "median": 2.0, "unknown_cost_runs": 4.0},
		"duration_total":        {"total": 30.0, "mean": 1.0, "median": 2.0},
		"human_wait":            {"total": 40.0, "mean": 1.0, "median": 2.0, "open_holds": 6.0},
		"human_stops":           {"total": 7.0, "mean": 1.0},
		"completion_rejections": {"total": 8.0, "mean": 1.0},
		"rework_count":          {"total": 9.0, "mean": 1.0},
		"residual_findings":     {"total": 10.0, "mean": 1.0, "uncounted": 11.0},
		"redelegations":         {"total": 12.0, "mean": 1.0},
		"duration_by_step":      {"by_step": map[string]any{"implement": 12.0}, "work": 12.0, "wait": 5.0},
		"outcomes":              {"succeeded": 2.0, "failed": 0.0, "cancelled": 0.0},
	} {
		if got := object(t, metrics[id]); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", id, got, want)
		}
	}
}

// 数えられるタスクが無い版の residual_findings の mean は null として出る。
func TestFlowMetricsJSON_NullMeanIsKept(t *testing.T) {
	v := sampleFlowVersion()
	v.Metrics.ResidualFindings = core.FlowResidualFindingsMetric{Uncounted: 2}
	got := object(t, object(t, firstVersion(t, flowMetricsJSON(t, v))["metrics"])["residual_findings"])
	if want := map[string]any{"total": 0.0, "mean": nil, "uncounted": 2.0}; !reflect.DeepEqual(got, want) {
		t.Errorf("residual_findings = %v, want %v", got, want)
	}
}

// AC-10f95232: steps の要素のキーは 8 個。
func TestFlowMetricsJSON_StepElementKeys(t *testing.T) {
	step := object(t, firstVersion(t, flowMetricsJSON(t, sampleFlowVersion()))["steps"].([]any)[0])
	want := []string{"cost_total", "duration_median", "duration_total", "effort", "models_used", "name", "outcomes", "runs"}
	if got := keysOf(step); !reflect.DeepEqual(got, want) {
		t.Errorf("step keys = %v, want %v", got, want)
	}
}

// AC-75878c63: definitions にも metrics にも、指標の 10 個のほかのキー（後からの直し）は無い。定義の文は 3 つとも埋まる。
func TestFlowMetricsJSON_DefinitionsHaveExactlyTheTenMetricsWithoutPostMergeFixes(t *testing.T) {
	out := flowMetricsJSON(t, sampleFlowVersion())
	defs := object(t, out["definitions"])
	if got := keysOf(defs); !reflect.DeepEqual(got, flowMetricIDs) {
		t.Errorf("definitions keys = %v, want %v", got, flowMetricIDs)
	}
	if got := keysOf(object(t, firstVersion(t, out)["metrics"])); !reflect.DeepEqual(got, flowMetricIDs) {
		t.Errorf("metrics keys = %v, want %v", got, flowMetricIDs)
	}
	for id, d := range view.FlowMetricsDefinitions() {
		if d.Numerator == "" || d.Denominator == "" || d.Period == "" {
			t.Errorf("%s: %+v has an empty sentence", id, d)
		}
	}
	// 利用者が読む費用の数え方には、Claude のステップの中から起動する Codex のレビューの費用が入らないことと、
	// Codex が実行するステップの費用は入ることを書く。
	n := view.FlowMetricsDefinitions()["cost"].Numerator
	for _, want := range []string{"Claude のステップの中から別に起動する Codex のレビューの費用", "含まない", "Codex が実行するステップの概算の費用は含む"} {
		if !strings.Contains(n, want) {
			t.Errorf("cost definition = %q, want it to say %q", n, want)
		}
	}
}

// 結果が空でも、配列は [] で出る。
func TestFlowMetricsJSON_EmptyListsAreArrays(t *testing.T) {
	b, err := json.Marshal(view.FromFlowMetrics(&core.FlowMetricsResult{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"filters":{"flows":[],"repos":[]}`, `"period":{"since":null,"until":null}`, `"versions":[]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s lacks %s", b, want)
		}
	}
}
