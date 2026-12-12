package core

// docs/features/flow-metrics.md の S1 の集計（(*Store).FlowMetrics）の試験。実ストアへ行を直接置き、固定の集計の時刻を渡す。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// fmNow は試験が渡す集計の時刻。
var fmNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)

// fmAt は 2026-12-day の hour:minute（ローカルの時刻）。
func fmAt(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, time.Local)
}

var (
	fmHashA = strings.Repeat("a", 64)
	fmHashB = strings.Repeat("b", 64)
	fmYAML  = strings.Repeat("c", 64)
)

type flowMetricsFixture struct {
	s        *Store
	dir      string
	startRun int64
	n        int
	seq      map[int64]int
}

func newFlowMetricsFixture(t *testing.T) *flowMetricsFixture {
	t.Helper()
	s, dir := newWorkspaceStore(t)
	coretest.InsertChallenge(t, dir, "flow metrics")
	f := &flowMetricsFixture{s: s, dir: dir, seq: map[int64]int{}}
	f.startRun = coretest.InsertRun(t, dir, coretest.InsertRunInput{
		ChallengeID: 1, Kind: "contract", ChallengeVersion: 1, SessionID: "11111111-1111-4111-8111-111111111111",
		PID: 1, Host: "h", HeartbeatAt: formatTimestamp(fmNow), StartedAt: formatTimestamp(fmNow), MaxBudgetUSD: 1_000_000, BudgetBucket: "impl",
	})
	return f
}

func (f *flowMetricsFixture) exec(t *testing.T, q string, args ...any) int64 {
	t.Helper()
	var id int64
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(q, args...)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *flowMetricsFixture) task(t *testing.T, repo string) int64 {
	t.Helper()
	at := formatTimestamp(fmAt(1, 0, 0))
	return f.exec(t, `INSERT INTO task (challenge_id, plan_version, title, body, done_criteria, repo, operation, status, created_at, updated_at)
		VALUES (1, 1, 't', 'b', 'd', ?, 'impl', 'done', ?, ?)`, repo, at, at)
}

// fmRun は contract_run の 1 行。空の kind は task、空の flow は ticket、空の state は succeeded。task が 0・flow が "-" は NULL。
// 空の content・yaml・source は NULL。end がゼロなら終わっていない実行。
type fmRun struct {
	task                  int64
	kind, flow, state     string
	content, yaml, source string
	costMicros            int64
	start, end            time.Time
}

func fmNullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func fmNullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return formatTimestamp(t)
}

func (f *flowMetricsFixture) run(t *testing.T, r fmRun) int64 {
	t.Helper()
	f.n++
	if r.kind == "" {
		r.kind = "task"
	}
	switch r.flow {
	case "":
		r.flow = "ticket"
	case "-":
		r.flow = ""
	}
	if r.state == "" {
		r.state = "succeeded"
		if r.end.IsZero() {
			r.state = "running"
		}
	}
	if r.start.IsZero() {
		r.start = fmAt(2, 10, 0)
		r.end = fmAt(2, 11, 0)
	}
	var task any
	if r.task != 0 {
		task = r.task
	}
	return f.exec(t, `INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd,
			started_at, observed_at, ended_at, task_id, kind, flow, definition_source, definition_sha256, definition_content_sha256)
		VALUES (1, 'c', ?, ?, ?, 's', ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		fmt.Sprintf("ext-%d", f.n), f.startRun, r.state, r.costMicros, formatTimestamp(r.start), formatTimestamp(r.start), fmNullableTime(r.end),
		task, r.kind, fmNullable(r.flow), fmNullable(r.source), fmNullable(r.yaml), fmNullable(r.content))
}

// fmStep は contract_run_step の 1 行。空の kind は llm。start がゼロなら fmAt(2,10,0)、seconds が負なら終わっていない行。
type fmStep struct {
	name, kind, outcome string
	start               time.Time
	seconds             int
	costMicros          int64
	costUnknown         bool
	models              []string
	effort              string
	findings            *int
}

func (f *flowMetricsFixture) step(t *testing.T, runID int64, s fmStep) {
	t.Helper()
	f.seq[runID]++
	if s.kind == "" {
		s.kind = "llm"
	}
	if s.start.IsZero() {
		s.start = fmAt(2, 10, 0)
	}
	state := "finished"
	var ended any
	if s.seconds < 0 {
		state = "running"
	} else {
		ended = s.start.Add(time.Duration(s.seconds) * time.Second).UTC().Format(time.RFC3339)
	}
	if s.models == nil {
		s.models = []string{}
	}
	models, err := json.Marshal(s.models)
	if err != nil {
		t.Fatal(err)
	}
	var findings any
	if s.findings != nil {
		findings = *s.findings
	}
	f.exec(t, `INSERT INTO contract_run_step (contract_run_id, seq, step, kind, attempt, state, outcome, started_at, ended_at, cost_usd, cost_unknown, models_used, effort, findings_count)
		VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		runID, f.seq[runID], s.name, s.kind, state, fmNullable(s.outcome), s.start.UTC().Format(time.RFC3339), ended,
		s.costMicros, boolToInt(s.costUnknown), string(models), fmNullable(s.effort), findings)
}

// hold は保留 1 件。task が 0 なら task_id は NULL で、そうでなければタスクを止める保留（開いた保留はタスクごとに 1 件まで置ける）。
// answered・closed がゼロなら NULL。
func (f *flowMetricsFixture) hold(t *testing.T, task int64, kind HoldKind, raised, answered, closed time.Time) {
	t.Helper()
	var tid, scope, answer any
	if task != 0 {
		tid, scope = task, "task"
	}
	if !answered.IsZero() {
		answer = "a"
	}
	f.exec(t, `INSERT INTO hold (challenge_id, question, from_status, raised_at, answer, answered_at, closed_at, kind, task_id, scope)
		VALUES (1, 'q', 'in_progress', ?, ?, ?, ?, ?, ?, ?)`,
		formatTimestamp(raised), answer, fmNullableTime(answered), fmNullableTime(closed), string(kind), tid, scope)
}

// verifyLog はタスクの検証の作業ログの 1 行。
func (f *flowMetricsFixture) verifyLog(t *testing.T, task int64, after string) {
	t.Helper()
	f.exec(t, `INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, after)
		VALUES (?, 'a', 'invoker', 'none', 'task', ?, ?, ?)`, formatTimestamp(fmAt(2, 12, 0)), task, ActivityActionTaskVerify, after)
}

func (f *flowMetricsFixture) metrics(t *testing.T, opt FlowMetricsOptions) *FlowMetricsResult {
	t.Helper()
	res, err := f.s.FlowMetrics(context.Background(), opt, fmNow)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// only は版がちょうど 1 つの結果の、その版。
func (f *flowMetricsFixture) only(t *testing.T) FlowVersionMetrics {
	t.Helper()
	res := f.metrics(t, FlowMetricsOptions{})
	if len(res.Versions) != 1 {
		t.Fatalf("versions = %+v, want exactly 1", res.Versions)
	}
	return res.Versions[0]
}

func fmTaskTotal(res *FlowMetricsResult) int {
	n := 0
	for _, v := range res.Versions {
		n += v.TaskCount
	}
	return n
}

func fmValue(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Errorf("%s = null, want %v", name, want)
		return
	}
	if d := *got - want; d > 1e-9 || d < -1e-9 {
		t.Errorf("%s = %v, want %v", name, *got, want)
	}
}

func fmStat(t *testing.T, name string, got FlowStat, total, mean, median float64) {
	t.Helper()
	fmValue(t, name+".total", &got.Total, total)
	fmValue(t, name+".mean", got.Mean, mean)
	fmValue(t, name+".median", got.Median, median)
}

func fmCount(t *testing.T, name string, got FlowCountMetric, total int, mean float64) {
	t.Helper()
	if got.Total != total {
		t.Errorf("%s.total = %d, want %d", name, got.Total, total)
	}
	fmValue(t, name+".mean", got.Mean, mean)
}

// AC-5e3fde3a: kind が task でない実行・task_id が NULL の実行・flow が NULL の実行は、どの版の数値にも入らない。
func TestFlowMetrics_OnlyTaskRunsWithATaskAndAFlowAreCounted(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	good := f.run(t, fmRun{task: task, content: fmHashA, costMicros: 1_000_000})
	f.step(t, good, fmStep{name: "implement", seconds: 10})
	for _, r := range []fmRun{
		{task: task, kind: "reflect", content: fmHashB, costMicros: 100_000_000},
		{content: fmHashB, costMicros: 100_000_000},
		{task: task, flow: "-", content: fmHashB, costMicros: 100_000_000},
	} {
		id := f.run(t, r)
		f.step(t, id, fmStep{name: "excluded", seconds: 100})
	}
	v := f.only(t)
	if v.TaskCount != 1 || v.MixedVersionTaskCount != 0 {
		t.Errorf("task_count = %d, mixed = %d, want 1 and 0", v.TaskCount, v.MixedVersionTaskCount)
	}
	fmValue(t, "cost.total", &v.Metrics.Cost.Total, 1)
	fmCount(t, "redelegations", v.Metrics.Redelegations, 0, 0)
	if len(v.Steps) != 1 || v.Steps[0].Name != "implement" {
		t.Errorf("steps = %+v, want only implement", v.Steps)
	}
}

// AC-dddfd26f: 判断点の run の費用は、どの版の数値にも入らない。
func TestFlowMetrics_JudgmentRunCostsAreNotCounted(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA, costMicros: 2_000_000})
	cost := int64(50_000_000)
	for i, j := range []string{"J1", "J2", "J3", "J4", "J5", "J6", "J8"} {
		id := coretest.InsertRun(t, f.dir, coretest.InsertRunInput{
			ChallengeID: 1, Kind: "judgment", Judgment: j, ChallengeVersion: 1, SessionID: fmt.Sprintf("22222222-2222-4222-8222-%012d", i),
			PID: 1, Host: "h", HeartbeatAt: formatTimestamp(fmNow), StartedAt: formatTimestamp(fmAt(2, 10, 0)), EndedAt: formatTimestamp(fmAt(2, 10, 5)),
			Result: "succeeded", MaxBudgetUSD: 100_000_000, BudgetBucket: "impl", CostUSD: &cost, CostSource: "reported",
		})
		f.exec(t, `UPDATE run SET task_id = ? WHERE id = ?`, task, id)
	}
	fmStat(t, "cost", f.only(t).Metrics.Cost.FlowStat, 2, 2, 2)
}

// AC-1e8ec34f: 下書きづくり（spec-draft）の実行は、どの版の数値にも入らない。
func TestFlowMetrics_SpecDraftRunsAreNotCounted(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	f.run(t, fmRun{kind: "spec", flow: SpecDraftFlowName, content: fmHashB, costMicros: 9_000_000})
	if res := f.metrics(t, FlowMetricsOptions{}); len(res.Versions) != 0 {
		t.Fatalf("versions = %+v, want none", res.Versions)
	}
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA, costMicros: 1_000_000})
	f.run(t, fmRun{task: task, kind: "spec", flow: SpecDraftFlowName, content: fmHashB, costMicros: 9_000_000})
	v := f.only(t)
	if v.Flow != "ticket" {
		t.Errorf("flow = %q", v.Flow)
	}
	fmValue(t, "cost.total", &v.Metrics.Cost.Total, 1)
}

// AC-c8ee6d0d: started_at が同じ 2 つの実行を持つタスクは、contract_run.id の大きい方の実行の版に数える。
func TestFlowMetrics_SameStartedAtPicksTheRunWithTheLargerID(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashB, start: fmAt(2, 10, 0), end: fmAt(2, 12, 0)})
	f.run(t, fmRun{task: task, content: fmHashA, state: "failed", start: fmAt(2, 10, 0), end: fmAt(2, 11, 0)})
	v := f.only(t)
	if v.ContentSHA256 == nil || *v.ContentSHA256 != fmHashA || v.Metrics.Outcomes.Failed != 1 {
		t.Errorf("version = %v, outcomes = %+v, want the version of the later row", v.ContentSHA256, v.Metrics.Outcomes)
	}
}

// AC-38c87a0a: 件数が偶数のときの median は中央の 2 値の平均になる。
func TestFlowMetrics_MedianOfAnEvenCountIsTheMeanOfTheMiddleTwo(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	for _, sec := range []int{20, 10} {
		start := fmAt(2, 10, 0)
		f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA, start: start, end: start.Add(time.Duration(sec) * time.Second), costMicros: int64(sec) * 100_000})
	}
	v := f.only(t)
	fmStat(t, "duration_total", v.Metrics.DurationTotal, 30, 15, 15)
	fmStat(t, "cost", v.Metrics.Cost.FlowStat, 3, 1.5, 1.5)
	// 奇数なら中央の値。
	start := fmAt(2, 10, 0)
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA, start: start, end: start.Add(90 * time.Second)})
	fmStat(t, "duration_total", f.only(t).Metrics.DurationTotal, 120, 40, 20)
}

// AC-50de1904: 同じフローの名前で content_sha256 が違う 2 つのタスクは、別々の版に数える。
func TestFlowMetrics_DifferentContentHashesAreDifferentVersions(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA, yaml: fmYAML})
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashB, yaml: fmYAML})
	res := f.metrics(t, FlowMetricsOptions{})
	if len(res.Versions) != 2 {
		t.Fatalf("versions = %d, want 2", len(res.Versions))
	}
	for i, want := range []string{fmHashA, fmHashB} {
		v := res.Versions[i]
		if v.HashKind != FlowHashKindContent || v.ContentSHA256 == nil || *v.ContentSHA256 != want || v.TaskCount != 1 {
			t.Errorf("versions[%d] = %+v, want content %s with 1 task", i, v, want[:4])
		}
	}
}

// AC-2243dfc9・AC-e81ab5af: content のハッシュが無ければ YAML のハッシュの版（content_sha256 の欄はそのハッシュ）、どちらも無ければ
// フローの名前ごとに 1 つの unknown の版（content_sha256 は null）。
func TestFlowMetrics_RunsWithoutAContentHashFallBackToYAMLOnlyOrUnknown(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	f.run(t, fmRun{task: f.task(t, "o/r"), yaml: fmYAML, start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	for _, flow := range []string{"ticket", "ticket", "ticket-light"} {
		f.run(t, fmRun{task: f.task(t, "o/r"), flow: flow, start: fmAt(3, 1, 0), end: fmAt(3, 2, 0)})
	}
	// 同じ値でも、content のハッシュと YAML だけのハッシュは別の版になる。
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmYAML, start: fmAt(4, 1, 0), end: fmAt(4, 2, 0)})
	res := f.metrics(t, FlowMetricsOptions{})
	var got []string
	for _, v := range res.Versions {
		hash := "null"
		if v.ContentSHA256 != nil {
			hash = *v.ContentSHA256
		}
		got = append(got, fmt.Sprintf("%s/%s/%s/%d", v.Flow, v.HashKind, hash, v.TaskCount))
	}
	want := []string{
		"ticket/yaml_only/" + fmYAML + "/1",
		"ticket/unknown/null/2",
		"ticket/content/" + fmYAML + "/1",
		"ticket-light/unknown/null/1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("versions = %v\nwant %v", got, want)
	}
}

// AC-3942a8a4・AC-63e4a67d: 同じ中身の定義は出どころに依らず 1 つの版で、source は重ねずに昇順の配列。
func TestFlowMetrics_SameContentFromBuiltinAndWorkspaceIsOneVersionWithBothSources(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	for _, source := range []string{"workspace", "builtin", "workspace", ""} {
		f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA, source: source})
	}
	v := f.only(t)
	if v.TaskCount != 4 || !reflect.DeepEqual(v.Source, []string{"builtin", "workspace"}) {
		t.Errorf("task_count = %d, source = %v", v.TaskCount, v.Source)
	}
}

// AC-48a28124: 版に属する実行の definition_source がどれも NULL なら source は空の配列。
func TestFlowMetrics_SourceIsAnEmptyListWhenNoRunHasASource(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	f.run(t, fmRun{task: f.task(t, "o/r")})
	if v := f.only(t); v.Source == nil || len(v.Source) != 0 {
		t.Errorf("source = %#v, want an empty non-nil list", v.Source)
	}
}

// AC-5aa71d2e: 版は flow の昇順、同じ flow の中では最初に見た時刻の昇順（同じ時刻なら hash_kind・ハッシュの値の昇順）。
func TestFlowMetrics_VersionsAreOrderedByFlowThenFirstSeen(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	add := func(flow, content, yaml string, day int) {
		f.run(t, fmRun{task: f.task(t, "o/r"), flow: flow, content: content, yaml: yaml, start: fmAt(day, 1, 0), end: fmAt(day, 2, 0)})
	}
	add("ticket-light", fmHashA, "", 1)
	add("ticket", fmHashA, "", 5)
	add("ticket", fmHashB, "", 3)
	add("ticket", "", fmYAML, 7)
	add("ticket", "", "", 7)
	add("ticket", fmYAML, "", 7)
	var got []string
	for _, v := range f.metrics(t, FlowMetricsOptions{}).Versions {
		hash := ""
		if v.ContentSHA256 != nil {
			hash = (*v.ContentSHA256)[:1]
		}
		got = append(got, v.Flow+"/"+string(v.HashKind)+"/"+hash)
	}
	want := []string{"ticket/content/b", "ticket/content/a", "ticket/content/c", "ticket/unknown/", "ticket/yaml_only/c", "ticket-light/content/a"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v\nwant %v", got, want)
	}
}

// AC-a6b3c524・AC-b1a41279: first_seen_at は、版の対象のタスクの全部の実行の started_at のうち最も早いものの、ローカルの時刻の日付。
func TestFlowMetrics_FirstSeenIsTheLocalDateOfTheEarliestStartAmongAllRunsOfTheVersion(t *testing.T) {
	t.Parallel()
	for _, hour := range []int{0, 23} { // 日付の境目の両側（UTC とローカルで日付がずれる時刻帯）
		t.Run(fmt.Sprintf("hour %d", hour), func(t *testing.T) {
			t.Parallel()
			f := newFlowMetricsFixture(t)
			// 最も早い実行は後に作るタスクに持たせる（タスクは ID の順に読むので、先頭のタスクだけを見ても通らないようにする）。
			f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA, start: fmAt(6, 12, 0), end: fmAt(6, 13, 0)})
			task := f.task(t, "o/r")
			// 別の版の実行でも、この版のタスクの実行なので first_seen_at に入る。
			f.run(t, fmRun{task: task, content: fmHashB, state: "failed", start: fmAt(3, hour, 30), end: fmAt(4, 12, 0)})
			f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(8, 12, 0), end: fmAt(8, 13, 0)})
			if v := f.only(t); v.FirstSeenAt != "2026-12-03" {
				t.Errorf("first_seen_at = %q, want 2026-12-03", v.FirstSeenAt)
			}
		})
	}
}

// AC-8e4841c9・AC-4075f107・AC-475127f8・AC-686c9d28・AC-625fd397: 実行が 2 件のタスクは最後の実行の版の 1 タスクで、
// 委譲のやり直しは 1、費用は 2 件の合計（USD）、版が混ざったタスクに数える。
func TestFlowMetrics_ARetriedTaskCountsOnceInTheLastRunsVersion(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA, state: "failed", costMicros: 1_250_000, start: fmAt(2, 10, 0), end: fmAt(2, 11, 0)})
	f.run(t, fmRun{task: task, content: fmHashB, costMicros: 2_500_000, start: fmAt(3, 10, 0), end: fmAt(3, 11, 0)})
	v := f.only(t)
	if v.ContentSHA256 == nil || *v.ContentSHA256 != fmHashB || v.TaskCount != 1 || v.MixedVersionTaskCount != 1 {
		t.Errorf("version = %v, task_count = %d, mixed = %d", v.ContentSHA256, v.TaskCount, v.MixedVersionTaskCount)
	}
	fmCount(t, "redelegations", v.Metrics.Redelegations, 1, 1)
	fmStat(t, "cost", v.Metrics.Cost.FlowStat, 3.75, 3.75, 3.75)
	if o := v.Metrics.Outcomes; o != (FlowOutcomeCounts{Succeeded: 1}) {
		t.Errorf("outcomes = %+v, want 1 succeeded", o)
	}

	// 同じ版の実行だけを持つタスクは、版の混ざったタスクに数えない。
	same := f.task(t, "o/r")
	f.run(t, fmRun{task: same, content: fmHashB, start: fmAt(2, 10, 0), end: fmAt(2, 11, 0)})
	f.run(t, fmRun{task: same, content: fmHashB, start: fmAt(3, 10, 0), end: fmAt(3, 11, 0)})
	v = f.only(t)
	if v.TaskCount != 2 || v.MixedVersionTaskCount != 1 {
		t.Errorf("task_count = %d, mixed = %d, want 2 and 1", v.TaskCount, v.MixedVersionTaskCount)
	}
}

// AC-27da677a・AC-bd32fca2: outcomes は最後の実行の state ごとのタスクの件数。該当の無い状態は 0。
func TestFlowMetrics_OutcomesCountTasksByTheStateOfTheLastRun(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	for _, state := range []string{"succeeded", "succeeded", "failed"} {
		f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA, state: state})
	}
	if o := f.only(t).Metrics.Outcomes; o != (FlowOutcomeCounts{Succeeded: 2, Failed: 1, Cancelled: 0}) {
		t.Errorf("outcomes = %+v", o)
	}
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA, state: "succeeded", start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	f.run(t, fmRun{task: task, content: fmHashA, state: "cancelled", start: fmAt(3, 1, 0), end: fmAt(3, 2, 0)})
	if o := f.only(t).Metrics.Outcomes; o != (FlowOutcomeCounts{Succeeded: 2, Failed: 1, Cancelled: 1}) {
		t.Errorf("outcomes = %+v", o)
	}
}

// AC-6d7a5ab4: 課題の取り下げ・タスクの取り下げで終わったタスクも、最後の実行が終わっていれば数える。
func TestFlowMetrics_WithdrawnTasksAndChallengesAreCounted(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA, state: "cancelled"})
	f.exec(t, `UPDATE task SET status = ? WHERE id = ?`, string(TaskStatusCancelled), task)
	if v := f.only(t); v.TaskCount != 1 || v.Metrics.Outcomes.Cancelled != 1 {
		t.Errorf("after the task is withdrawn: %+v", v)
	}
	f.exec(t, `UPDATE challenge SET status = ?`, string(StatusWithdrawn))
	if v := f.only(t); v.TaskCount != 1 {
		t.Errorf("after the challenge is withdrawn: task_count = %d", v.TaskCount)
	}
}

// AC-c432a733: 終わっていない実行を持つタスクは、どの版の task_count にも入らない。
func TestFlowMetrics_ATaskWithAnUnfinishedRunIsNotCounted(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA, state: "failed", start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	f.run(t, fmRun{task: task, content: fmHashB, start: fmAt(3, 1, 0)})
	if res := f.metrics(t, FlowMetricsOptions{}); len(res.Versions) != 0 {
		t.Fatalf("versions = %+v, want none", res.Versions)
	}
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	if res := f.metrics(t, FlowMetricsOptions{}); fmTaskTotal(res) != 1 {
		t.Errorf("tasks = %d, want 1", fmTaskTotal(res))
	}
}

// periodFixture は、最後の実行が 12/2・12/3・12/4 に終わる 3 タスク（版のハッシュは日ごとに違う）。各日の境目の時刻を使う。
func periodFixture(t *testing.T) *flowMetricsFixture {
	t.Helper()
	f := newFlowMetricsFixture(t)
	f.run(t, fmRun{task: f.task(t, "o/r"), content: strings.Repeat("2", 64), start: fmAt(1, 1, 0), end: fmAt(2, 23, 59)})
	f.run(t, fmRun{task: f.task(t, "o/r"), content: strings.Repeat("3", 64), start: fmAt(1, 2, 0), end: fmAt(3, 0, 0)})
	task := f.task(t, "o/r")
	// 最初の実行は 12/2 に終わっているが、期間は最後の実行の終わりで決まる。
	f.run(t, fmRun{task: task, content: strings.Repeat("4", 64), state: "failed", start: fmAt(1, 3, 0), end: fmAt(2, 4, 0)})
	f.run(t, fmRun{task: task, content: strings.Repeat("4", 64), start: fmAt(3, 3, 0), end: fmAt(4, 0, 30)})
	return f
}

func fmDays(res *FlowMetricsResult) string {
	out := ""
	for _, v := range res.Versions {
		out += (*v.ContentSHA256)[:1]
	}
	return out
}

// AC-94a9928d: since は、最後の実行の ended_at のローカルの日付がその日以後のタスクに絞る（その日を含む）。
func TestFlowMetrics_SinceKeepsTasksEndedOnOrAfterTheLocalDate(t *testing.T) {
	t.Parallel()
	f := periodFixture(t)
	since := fmAt(3, 0, 0)
	res := f.metrics(t, FlowMetricsOptions{Since: &since})
	if got := fmDays(res); got != "34" {
		t.Errorf("tasks ended on = %q, want 34", got)
	}
	if res.Since == nil || *res.Since != "2026-12-03" || res.Until != nil {
		t.Errorf("period = %v, %v", res.Since, res.Until)
	}
}

// AC-a6f96c09: until は、最後の実行の ended_at のローカルの日付がその日以前のタスクに絞る（その日を含む）。
func TestFlowMetrics_UntilKeepsTasksEndedOnOrBeforeTheLocalDate(t *testing.T) {
	t.Parallel()
	f := periodFixture(t)
	until := fmAt(3, 0, 0)
	res := f.metrics(t, FlowMetricsOptions{Until: &until})
	if got := fmDays(res); got != "23" {
		t.Errorf("tasks ended on = %q, want 23", got)
	}
	if res.Until == nil || *res.Until != "2026-12-03" || res.Since != nil {
		t.Errorf("period = %v, %v", res.Since, res.Until)
	}
	if got := fmDays(f.metrics(t, FlowMetricsOptions{Since: &until, Until: &until})); got != "3" {
		t.Errorf("single day = %q, want 3", got)
	}
}

// AC-de841a7b: repo の指定は、タスクの repo がどれかに完全一致するタスクだけを数える。
func TestFlowMetrics_RepoFilterKeepsTasksWhoseRepoMatchesExactly(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	for i, repo := range []string{"o/r", "o/r2", "o/other", "O/R"} {
		f.run(t, fmRun{task: f.task(t, repo), content: fmHashA, costMicros: int64(1) << i * 1_000_000})
	}
	res := f.metrics(t, FlowMetricsOptions{Repos: []string{"o/r", "o/other"}})
	if fmTaskTotal(res) != 2 || res.Versions[0].Metrics.Cost.Total != 5 {
		t.Errorf("versions = %+v, want the tasks of o/r and o/other", res.Versions)
	}
	if !reflect.DeepEqual(res.Repos, []string{"o/r", "o/other"}) || res.Flows == nil || len(res.Flows) != 0 {
		t.Errorf("filters = %v / %#v", res.Repos, res.Flows)
	}
}

// AC-04391063: flow の指定は、最後の実行の flow がどれかに一致するタスクだけを数える。
func TestFlowMetrics_FlowFilterMatchesTheFlowOfTheLastRun(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	f.run(t, fmRun{task: f.task(t, "o/r"), flow: "ticket", content: fmHashA})
	f.run(t, fmRun{task: f.task(t, "o/r"), flow: "ticket-light", content: fmHashA})
	f.run(t, fmRun{task: f.task(t, "o/r"), flow: "ticket-codex", content: fmHashA})
	// 最初の実行が ticket でも、最後の実行が ticket-codex なら ticket の指定に入らない。
	moved := f.task(t, "o/r")
	f.run(t, fmRun{task: moved, flow: "ticket", content: fmHashA, state: "failed", start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	f.run(t, fmRun{task: moved, flow: "ticket-codex", content: fmHashA, start: fmAt(3, 1, 0), end: fmAt(3, 2, 0)})
	res := f.metrics(t, FlowMetricsOptions{Flows: []string{"ticket", "ticket-light"}})
	var got []string
	for _, v := range res.Versions {
		got = append(got, fmt.Sprintf("%s/%d", v.Flow, v.TaskCount))
	}
	if !reflect.DeepEqual(got, []string{"ticket/1", "ticket-light/1"}) {
		t.Errorf("versions = %v", got)
	}
	if !reflect.DeepEqual(res.Flows, []string{"ticket", "ticket-light"}) || res.Repos == nil || len(res.Repos) != 0 {
		t.Errorf("filters = %v / %#v", res.Flows, res.Repos)
	}
}

// AC-fa7ea807・AC-19c5dc5b・AC-625fd397: cost はタスクの全部の実行の合計（USD）。cost_unknown のステップを含む実行の件数を添える。
func TestFlowMetrics_CostSumsAllRunsAndCountsRunsWithUnknownCostSteps(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	one := f.task(t, "o/r")
	a := f.run(t, fmRun{task: one, content: fmHashA, costMicros: 1_000_001, start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	f.step(t, a, fmStep{name: "a", seconds: 1, costUnknown: true})
	f.step(t, a, fmStep{name: "b", seconds: 1, costUnknown: true})
	b := f.run(t, fmRun{task: one, content: fmHashA, costMicros: 2_000_000, start: fmAt(3, 1, 0), end: fmAt(3, 2, 0)})
	f.step(t, b, fmStep{name: "a", seconds: 1})
	c := f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA, costMicros: 500_000})
	f.step(t, c, fmStep{name: "a", seconds: 1, costUnknown: true})
	cost := f.only(t).Metrics.Cost
	fmStat(t, "cost", cost.FlowStat, 3.500001, 1.7500005, 1.7500005)
	if cost.UnknownCostRuns != 2 {
		t.Errorf("unknown_cost_runs = %d, want 2（ステップの数ではなく実行の数）", cost.UnknownCostRuns)
	}
}

// AC-0e98cf91・AC-43c7fd32: duration_total は最初の実行の started_at から最後の実行の ended_at まで（秒）。
func TestFlowMetrics_DurationTotalSpansFromTheFirstStartToTheLastEndInSeconds(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(3, 10, 0), end: fmAt(3, 10, 30)})
	f.run(t, fmRun{task: task, content: fmHashA, state: "failed", start: fmAt(2, 10, 0), end: fmAt(2, 11, 0)})
	fmStat(t, "duration_total", f.only(t).Metrics.DurationTotal, 88200, 88200, 88200) // 24.5 時間
}

// AC-4414f876・AC-737c81b1・AC-c508d977: duration_by_step はステップの名前ごとの終わった行の秒の合計。gate は wait、ほかは work。
func TestFlowMetrics_DurationByStepSumsFinishedRowsAndSplitsGatesIntoWait(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	a := f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	f.step(t, a, fmStep{name: "implement", seconds: 100})
	f.step(t, a, fmStep{name: "quality", kind: "command", seconds: 30})
	f.step(t, a, fmStep{name: "review-gate", kind: "gate", seconds: 500})
	f.step(t, a, fmStep{name: "running", seconds: -1})
	b := f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(3, 1, 0), end: fmAt(3, 2, 0)})
	f.step(t, b, fmStep{name: "implement", seconds: 20})
	other := f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	f.step(t, other, fmStep{name: "implement", seconds: 3})
	f.step(t, other, fmStep{name: "review-gate", kind: "gate", seconds: 7})
	d := f.only(t).Metrics.DurationByStep
	if want := map[string]float64{"implement": 123, "quality": 30, "review-gate": 507}; !reflect.DeepEqual(d.ByStep, want) {
		t.Errorf("by_step = %v, want %v", d.ByStep, want)
	}
	if d.Work != 153 || d.Wait != 507 {
		t.Errorf("work = %v, wait = %v, want 153 and 507", d.Work, d.Wait)
	}
}

// AC-6c364008・AC-617dc40d: human_wait は人の保留の raised_at から answered_at（無ければ closed_at）までの合計（秒）。
func TestFlowMetrics_HumanWaitRunsFromRaisedToAnsweredOrClosedInSeconds(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA})
	f.hold(t, task, HoldKindHuman, fmAt(2, 1, 0), fmAt(2, 1, 1), time.Time{})    // 60 秒（答え）
	f.hold(t, task, HoldKindHuman, fmAt(2, 2, 0), time.Time{}, fmAt(2, 2, 2))    // 120 秒（閉じ）
	f.hold(t, task, HoldKindHuman, fmAt(2, 3, 0), fmAt(2, 3, 5), fmAt(2, 3, 50)) // 300 秒（両方あれば答え）
	f.hold(t, task, HoldKindParentDirect, fmAt(2, 4, 0), fmAt(2, 5, 0), time.Time{})
	w := f.only(t).Metrics.HumanWait
	fmStat(t, "human_wait", w.FlowStat, 480, 480, 480)
	if w.OpenHolds != 0 {
		t.Errorf("open_holds = %d, want 0", w.OpenHolds)
	}
}

// AC-6226ce7a: human_wait は duration_by_step の work・wait から引かない。
func TestFlowMetrics_HumanWaitIsNotSubtractedFromStepDurations(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	r := f.run(t, fmRun{task: task, content: fmHashA})
	f.step(t, r, fmStep{name: "implement", start: fmAt(2, 10, 0), seconds: 600})
	f.step(t, r, fmStep{name: "gate", kind: "gate", start: fmAt(2, 10, 10), seconds: 900})
	f.hold(t, task, HoldKindHuman, fmAt(2, 10, 0), fmAt(2, 10, 20), time.Time{})
	v := f.only(t)
	if v.Metrics.DurationByStep.Work != 600 || v.Metrics.DurationByStep.Wait != 900 || v.Metrics.HumanWait.Total != 1200 {
		t.Errorf("work = %v, wait = %v, human_wait = %v", v.Metrics.DurationByStep.Work, v.Metrics.DurationByStep.Wait, v.Metrics.HumanWait.Total)
	}
}

// AC-5551a66c・AC-aca55b73: 答えも閉じもされていない保留は渡した集計の時刻まで入れ、件数を open_holds に添える。
func TestFlowMetrics_OpenHoldsWaitUntilTheAggregationTime(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	for range 2 {
		task := f.task(t, "o/r")
		f.run(t, fmRun{task: task, content: fmHashA})
		f.hold(t, task, HoldKindHuman, fmNow.Add(-100*time.Second), time.Time{}, time.Time{})
	}
	w := f.only(t).Metrics.HumanWait
	fmStat(t, "human_wait", w.FlowStat, 200, 100, 100)
	if w.OpenHolds != 2 {
		t.Errorf("open_holds = %d, want 2", w.OpenHolds)
	}
	later, err := f.s.FlowMetrics(context.Background(), FlowMetricsOptions{}, fmNow.Add(50*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if got := later.Versions[0].Metrics.HumanWait.Total; got != 300 {
		t.Errorf("human_wait.total at now+50s = %v, want 300", got)
	}
}

// AC-f299639e・AC-60fdc99f: human_stops はそのタスクの人の保留の件数。task_id の無い保留は数えない。
func TestFlowMetrics_HumanStopsCountOnlyTheHumanHoldsOfTheTask(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA})
	f.hold(t, task, HoldKindHuman, fmAt(2, 1, 0), fmAt(2, 2, 0), time.Time{})
	f.hold(t, task, HoldKindHuman, fmAt(2, 3, 0), time.Time{}, time.Time{})
	f.hold(t, task, HoldKindParentDirect, fmAt(2, 3, 0), fmAt(2, 4, 0), time.Time{})
	f.hold(t, 0, HoldKindHuman, fmAt(2, 3, 0), time.Time{}, time.Time{})
	f.hold(t, f.task(t, "o/r"), HoldKindHuman, fmAt(2, 3, 0), time.Time{}, time.Time{}) // 実行の無いタスク
	v := f.only(t)
	fmCount(t, "human_stops", v.Metrics.HumanStops, 2, 2)
	if v.Metrics.HumanWait.OpenHolds != 1 {
		t.Errorf("open_holds = %d, want 1", v.Metrics.HumanWait.OpenHolds)
	}
}

// AC-cf850aa7・AC-8edc1072: human_wait の平均・中央値と human_stops の平均は、保留の無いタスクを 0 として全件を分母にする。
func TestFlowMetrics_TasksWithoutHoldsCountAsZeroInHumanWaitAndStops(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	held := f.task(t, "o/r")
	f.run(t, fmRun{task: held, content: fmHashA})
	f.hold(t, held, HoldKindHuman, fmAt(2, 1, 0), fmAt(2, 1, 5), time.Time{})
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	v := f.only(t)
	fmStat(t, "human_wait", v.Metrics.HumanWait.FlowStat, 300, 100, 0)
	fmCount(t, "human_stops", v.Metrics.HumanStops, 1, 1.0/3)
}

// AC-d084efbc: completion_rejections はタスクの検証の作業ログの行のうち after.verdict が not_met の行の件数。
func TestFlowMetrics_CompletionRejectionsCountNotMetVerificationRows(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA})
	f.verifyLog(t, task, `{"verdict":"not_met","reason":"x"}`)
	f.verifyLog(t, task, `{"verdict":"not_met","reason":"y"}`)
	f.verifyLog(t, task, `{"verdict":"met"}`)
	f.verifyLog(t, task, `{"verdict":"uncertain"}`)
	// 実行の無いタスクの行と、タスクの検証でない作業は数えない。
	f.verifyLog(t, f.task(t, "o/r"), `{"verdict":"not_met"}`)
	f.exec(t, `INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, after) VALUES ('2026-12-02T00:00:00.000Z','a','invoker','none','challenge',?,?,'{"verdict":"not_met"}')`,
		task, ActivityActionTaskVerify)
	f.exec(t, `INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, after) VALUES ('2026-12-02T00:00:00.000Z','a','invoker','none','task',?,'other','{"verdict":"not_met"}')`, task)
	fmCount(t, "completion_rejections", f.only(t).Metrics.CompletionRejections, 2, 2)
}

// core が判定を置き換えた回（コンフリクト・品質の検査の回し直し）の行は、after.verdict が not_met でも数えない。
func TestFlowMetrics_VerdictsReplacedByCoreAreNotCompletionRejections(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA})
	f.verifyLog(t, task, `{"verdict":"not_met","conflict_overridden_from":"met"}`)
	f.verifyLog(t, task, `{"verdict":"not_met","conflict_overridden_from":"not_met"}`)
	f.verifyLog(t, task, `{"verdict":"not_met","requality":{"head":"abc","record_commit":"def"}}`)
	f.verifyLog(t, task, `{"verdict":"not_met"}`)
	fmCount(t, "completion_rejections", f.only(t).Metrics.CompletionRejections, 1, 1)
}

// finishContractRun は、J5 の経路の試験のフィクスチャの契約の実行を終わらせて、集計の対象にする。
func finishContractRun(t *testing.T, f *reviewFlowFixture) {
	t.Helper()
	f.sql(t, `UPDATE contract_run SET state = 'succeeded', ended_at = started_at, flow = 'quick-build'`)
}

// 品質の検査の回し直しで core が実際に書いた作業ログの行は、completion_rejections に入らない。
func TestFlowMetrics_RequalityRowWrittenByVerificationIsNotACompletionRejection(t *testing.T) {
	t.Parallel()
	f := newIntegrationFixture(t)
	f.setPR(1, reviewPRURL, "open", integBranch)
	f.j5.checks.prs["o/r#1"] = withHead(prChecks("open", checkDone), "abc123")
	out := intakeOut(integOptsWithLd, append([]ContractArtifact{{Kind: "pr", Ref: reviewPRURL}}, integArtsOK...), nil)
	out.Status.Flow = ptr("quick-build")
	out.Status.Steps = []ContractStep{{Seq: 1, Step: "quality", Kind: "command", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:01:00Z", ModelsUsed: []string{}}}
	out.Status.QualityGate = qualityGate("0ld9999", "pass", "pass", 0)
	f.readOnce(t, out)
	f.setVerdict("not_met")
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	finishContractRun(t, f)
	assertOneVerifyRowAndNoRejection(t, f)
}

// コンフリクトで core が置き換えた判定は、作業ログの行の after に元の判定の印が残り（ほかの値はそのまま）、completion_rejections に入らない。
func TestFlowMetrics_ConflictOverrideRowCarriesAMarkAndIsNotACompletionRejection(t *testing.T) {
	t.Parallel()
	for _, original := range []string{"met", "not_met"} {
		t.Run(original, func(t *testing.T) {
			t.Parallel()
			f := newIntegrationFixture(t)
			f.setPR(1, reviewPRURL, "open", integBranch)
			f.j5.checks.prs["o/r#1"] = conflictingPR()
			f.readOnce(t, intakeOut(integOptsWithLd, append([]ContractArtifact{{Kind: "pr", Ref: reviewPRURL}}, integArtsOK...), nil))
			f.setVerdict(original)
			if _, err := f.verifyTasks(t, nil); err != nil {
				t.Fatal(err)
			}
			after := f.text(t, `SELECT after FROM activity WHERE entity = 'task' AND action = '`+ActivityActionTaskVerify+`'`)
			var rec map[string]any
			if err := json.Unmarshal([]byte(after), &rec); err != nil {
				t.Fatal(err)
			}
			if rec["verdict"] != "not_met" || rec["conflict_overridden_from"] != original || rec["reason"] == "" || rec["content_ref"] != "c0ffee1" {
				t.Fatalf("after = %s", after)
			}
			finishContractRun(t, f)
			assertOneVerifyRowAndNoRejection(t, f)
		})
	}
}

// 置き換えでない not_met の行には印が付かず、completion_rejections に 1 回と数える。
func TestFlowMetrics_RealNotMetVerificationIsACompletionRejection(t *testing.T) {
	t.Parallel()
	f := newTaskVerifyFixture(t)
	f.setVerdict("not_met")
	if _, err := f.verifyTasks(t, nil); err != nil {
		t.Fatal(err)
	}
	after := f.text(t, `SELECT after FROM activity WHERE entity = 'task' AND action = '`+ActivityActionTaskVerify+`'`)
	if strings.Contains(after, "conflict_overridden_from") || strings.Contains(after, "requality") {
		t.Fatalf("after = %s, want no replacement mark", after)
	}
	finishContractRun(t, f)
	res, err := f.s.FlowMetrics(context.Background(), FlowMetricsOptions{}, fmNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Versions) != 1 || res.Versions[0].Metrics.CompletionRejections.Total != 1 {
		t.Fatalf("versions = %+v", res.Versions)
	}
}

func assertOneVerifyRowAndNoRejection(t *testing.T, f *reviewFlowFixture) {
	t.Helper()
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE entity = 'task' AND action = '`+ActivityActionTaskVerify+`' AND after LIKE '%"verdict":"not_met"%'`); n != 1 {
		t.Fatalf("not_met task_verify rows = %d, want 1", n)
	}
	res, err := f.s.FlowMetrics(context.Background(), FlowMetricsOptions{}, fmNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Versions) != 1 || res.Versions[0].TaskCount != 1 {
		t.Fatalf("versions = %+v, want one version with the task", res.Versions)
	}
	if got := res.Versions[0].Metrics.CompletionRejections.Total; got != 0 {
		t.Errorf("completion_rejections.total = %d, want 0", got)
	}
}

// AC-a729ac03: オーナーの完了確認での差し戻しは completion_rejections に数えない。
func TestFlowMetrics_OwnerCompletionRejectionIsNotCounted(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	f.run(t, fmRun{task: task, content: fmHashA})
	f.exec(t, `INSERT INTO approval (challenge_id, kind, decision, target_version, actor, channel, verification, decided_at)
		VALUES (1, ?, ?, 1, 'owner', 'cli', 'tty', ?)`, string(ApprovalKindCompletion), string(ApprovalDecisionRejected), formatTimestamp(fmAt(3, 0, 0)))
	fmCount(t, "completion_rejections", f.only(t).Metrics.CompletionRejections, 0, 0)
}

// AC-3b53984c: rework_count は、各実行の中で、関門でない同じ名前のステップが 2 回目以降に始まった行の件数の合計。
func TestFlowMetrics_ReworkCountsRepeatedNonGateStepsWithinEachRun(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	a := f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	for _, name := range []string{"implement", "review", "fix", "review", "fix", "review"} {
		f.step(t, a, fmStep{name: name, seconds: 1})
	}
	f.step(t, a, fmStep{name: "gate", kind: "gate", seconds: 1})
	f.step(t, a, fmStep{name: "gate", kind: "gate", seconds: 1})
	b := f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(3, 1, 0), end: fmAt(3, 2, 0)})
	// 別の実行の同じ名前の 1 回目は数えない。始まっただけの行は数える。
	f.step(t, b, fmStep{name: "implement", seconds: 1})
	f.step(t, b, fmStep{name: "implement", seconds: -1})
	fmCount(t, "rework_count", f.only(t).Metrics.ReworkCount, 4, 4)
}

// AC-070e6baf: residual_findings は、最後の実行の findings_count を持つ終わったステップのうち seq が最大の行の値。
func TestFlowMetrics_ResidualFindingsReadTheLatestFinishedFindingsStepOfTheLastRun(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	a := f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	f.step(t, a, fmStep{name: "review", seconds: 1, findings: ptr(9)})
	b := f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(3, 1, 0), end: fmAt(3, 2, 0)})
	f.step(t, b, fmStep{name: "review", seconds: 1, findings: ptr(5)})
	f.step(t, b, fmStep{name: "review", seconds: 1, findings: ptr(2)})
	f.step(t, b, fmStep{name: "publish", seconds: 1})
	f.step(t, b, fmStep{name: "review", seconds: -1, findings: ptr(7)}) // 終わっていない行は見ない
	other := f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	f.step(t, other, fmStep{name: "review", seconds: 1, findings: ptr(0)}) // 0 件は「数えられた 0」
	r := f.only(t).Metrics.ResidualFindings
	fmCount(t, "residual_findings", r.FlowCountMetric, 2, 1)
	if r.Uncounted != 0 {
		t.Errorf("uncounted = %d, want 0", r.Uncounted)
	}
}

// AC-9ef37dc8・AC-c2409d7a・AC-f147c8c7・AC-c6e91732: findings_count の行が無いタスクは「数えられない」。合計にも平均の分母にも
// 入れず、件数を uncounted に添える。
func TestFlowMetrics_TasksWithoutAFindingsStepAreUncounted(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	counted := f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	f.step(t, counted, fmStep{name: "review", seconds: 1, findings: ptr(4)})
	none := f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	f.step(t, none, fmStep{name: "implement", seconds: 1})
	// 前の実行に値があっても、最後の実行に無ければ数えられない。
	task := f.task(t, "o/r")
	old := f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	f.step(t, old, fmStep{name: "review", seconds: 1, findings: ptr(100)})
	f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(3, 1, 0), end: fmAt(3, 2, 0)})
	r := f.only(t).Metrics.ResidualFindings
	fmCount(t, "residual_findings", r.FlowCountMetric, 4, 4)
	if r.Uncounted != 2 {
		t.Errorf("uncounted = %d, want 2", r.Uncounted)
	}
}

// AC-cf6ed535: 対象のタスクが全部「数えられない」版の residual_findings の mean は null、total は 0。
func TestFlowMetrics_ResidualFindingsMeanIsNullWhenEveryTaskIsUncounted(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	r := f.only(t).Metrics.ResidualFindings
	if r.Mean != nil || r.Total != 0 || r.Uncounted != 2 {
		t.Errorf("residual_findings = %+v, want mean null, total 0, uncounted 2", r)
	}
}

// AC-7a52b002・AC-078d8fac・AC-947b1968・AC-fd3a9b0e・AC-e3cdb566・AC-dfad30b4・AC-3cde77a8・AC-ee45b930: 版ごとの steps。
func TestFlowMetrics_StepsAggregateRowsByNameAcrossAllRunsOfTheVersion(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	task := f.task(t, "o/r")
	a := f.run(t, fmRun{task: task, content: fmHashB, state: "failed", start: fmAt(2, 1, 0), end: fmAt(2, 2, 0)})
	f.step(t, a, fmStep{name: "review", outcome: "findings", seconds: 10, costMicros: 100_000, models: []string{"opus", "haiku"}, effort: "high"})
	f.step(t, a, fmStep{name: "implement", outcome: "fail", seconds: 100, costMicros: 1_000_000, models: []string{"sonnet"}})
	b := f.run(t, fmRun{task: task, content: fmHashA, start: fmAt(3, 1, 0), end: fmAt(3, 2, 0)})
	f.step(t, b, fmStep{name: "implement", outcome: "pass", seconds: 200, costMicros: 2_000_000, models: []string{"sonnet", "opus"}, effort: "medium"})
	other := f.run(t, fmRun{task: f.task(t, "o/r"), content: fmHashA})
	f.step(t, other, fmStep{name: "implement", outcome: "pass", seconds: 40, effort: "high"})
	f.step(t, other, fmStep{name: "implement", outcome: "pass", seconds: 60, effort: "medium"})
	f.step(t, other, fmStep{name: "implement", seconds: -1, costMicros: 500_000}) // 終わっていない行は回数と費用に入り、時間と結果に入らない
	f.step(t, other, fmStep{name: "waiting", kind: "gate", seconds: -1})

	steps := f.only(t).Steps
	var names []string
	for _, s := range steps {
		names = append(names, s.Name)
	}
	if !reflect.DeepEqual(names, []string{"implement", "review", "waiting"}) {
		t.Fatalf("step names = %v", names)
	}
	impl := steps[0]
	if impl.Runs != 5 {
		t.Errorf("runs = %d, want 5", impl.Runs)
	}
	if !reflect.DeepEqual(impl.Outcomes, map[string]int{"pass": 3, "fail": 1}) {
		t.Errorf("outcomes = %v", impl.Outcomes)
	}
	if impl.DurationTotal != 400 {
		t.Errorf("duration_total = %v, want 400", impl.DurationTotal)
	}
	fmValue(t, "duration_median", impl.DurationMedian, 80) // 40・60・100・200
	fmValue(t, "cost_total", &impl.CostTotal, 3.5)
	if !reflect.DeepEqual(impl.ModelsUsed, []string{"opus", "sonnet"}) {
		t.Errorf("models_used = %v", impl.ModelsUsed)
	}
	if !reflect.DeepEqual(impl.Effort, []string{"high", "medium"}) {
		t.Errorf("effort = %v", impl.Effort)
	}
	waiting := steps[2]
	if waiting.DurationMedian != nil || waiting.DurationTotal != 0 || waiting.Runs != 1 {
		t.Errorf("waiting = %+v, want a null median", waiting)
	}
	if waiting.ModelsUsed == nil || waiting.Effort == nil || waiting.Outcomes == nil {
		t.Errorf("waiting lists must be empty, not nil: %+v", waiting)
	}
}

// AC-23c5db52: 同じストア・同じ条件・同じ集計の時刻なら同じ結果を返し、ストアを書かない。
func TestFlowMetrics_SameStoreAndTimeGiveTheSameResultWithoutWriting(t *testing.T) {
	t.Parallel()
	f := newFlowMetricsFixture(t)
	for i := range 6 {
		task := f.task(t, fmt.Sprintf("o/r%d", i%2))
		r := f.run(t, fmRun{task: task, content: []string{fmHashA, fmHashB, ""}[i%3], source: []string{"builtin", "workspace"}[i%2], costMicros: int64(i) * 333_333})
		for j := range 5 {
			f.step(t, r, fmStep{name: fmt.Sprintf("s%d", j), seconds: i + j, outcome: "pass", models: []string{fmt.Sprintf("m%d", j%3)}, effort: "low"})
		}
		f.hold(t, task, HoldKindHuman, fmAt(2, i, 0), time.Time{}, time.Time{})
	}
	tables := []string{"activity", "approval", "challenge", "contract_run", "contract_run_step", "hold", "run", "task"}
	before := coretest.DumpTables(t, f.dir, tables...)
	first := f.metrics(t, FlowMetricsOptions{})
	second := f.metrics(t, FlowMetricsOptions{})
	if !reflect.DeepEqual(first, second) {
		t.Errorf("results differ:\n%+v\n%+v", first, second)
	}
	if after := coretest.DumpTables(t, f.dir, tables...); after != before {
		t.Error("FlowMetrics changed the store")
	}
}
