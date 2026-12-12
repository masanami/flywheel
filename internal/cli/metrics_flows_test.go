package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは `flywheel metrics flows`（docs/features/flow-metrics.md の「4. 出し方」の S1）を CLI の入口から検査する。
// 集計の規則は core の flow_metrics_test.go、--json の版の中の形は view の flow_metrics_test.go が検査する。
// ここは引数・テキストの表・--json の最上位・読み取りだけであること・環境を確かめる。

var (
	flowHashA    = "0123456789ab" + strings.Repeat("a", 52)
	flowHashYAML = "fedcba987654" + strings.Repeat("c", 52)
)

const flowComparisonHeader = "flow source hash first_seen tasks cost duration_total human_wait human_stops completion_rejections rework_count " +
	"residual_findings redelegations duration_by_step.work duration_by_step.wait outcomes.succeeded outcomes.failed outcomes.cancelled"

const flowStepHeader = "name runs outcomes duration_total duration_median cost_total models_used effort"

type flowStore struct {
	ws       string
	startRun int64
	runs     int
}

func newFlowStore(t *testing.T) *flowStore {
	t.Helper()
	ws := initializedWorkspace(t)
	createForCase(t, ws)
	at := localStamp(t, "2026-03-01", 0)
	startRun := coretest.InsertRun(t, ws, coretest.InsertRunInput{
		ChallengeID: 1, Kind: "contract", ChallengeVersion: 1, SessionID: "11111111-1111-4111-8111-111111111111",
		PID: 1, Host: "h", HeartbeatAt: at, StartedAt: at, EndedAt: at, Result: "ok", MaxBudgetUSD: 1_000_000, BudgetBucket: "impl",
	})
	return &flowStore{ws: ws, startRun: startRun}
}

func (f *flowStore) task(t *testing.T, id int, repo string) {
	t.Helper()
	at := localStamp(t, "2026-03-01", 0)
	coretest.Exec(t, f.ws, `INSERT INTO task (id, challenge_id, plan_version, title, body, done_criteria, repo, operation, status, created_at, updated_at)
		VALUES (?, 1, 1, 't', 'b', 'd', ?, 'impl', 'done', ?, ?)`, id, repo, at, at)
}

// flowRunRow はタスクの終わった実行 1 件。空の content・yaml・source は NULL。day の 10 時に始まり、11 時に終わる。
type flowRunRow struct {
	task                  int
	flow, state           string
	content, yaml, source string
	costMicros            int64
	day                   string
}

func (f *flowStore) run(t *testing.T, r flowRunRow) int {
	t.Helper()
	f.runs++
	if r.flow == "" {
		r.flow = "ticket"
	}
	if r.state == "" {
		r.state = "succeeded"
	}
	if r.day == "" {
		r.day = "2026-03-02"
	}
	null := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	start, end := localStamp(t, r.day, 10), localStamp(t, r.day, 11)
	coretest.Exec(t, f.ws, `INSERT INTO contract_run (id, challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd,
			started_at, observed_at, ended_at, task_id, kind, flow, definition_source, definition_sha256, definition_content_sha256)
		VALUES (?, 1, 'c', 'ext-' || ?, ?, ?, 's', ?, 0, ?, ?, ?, ?, 'task', ?, ?, ?, ?)`,
		f.runs, f.runs, f.startRun, r.state, r.costMicros, start, start, end, r.task, r.flow, null(r.source), null(r.yaml), null(r.content))
	return f.runs
}

func (f *flowStore) step(t *testing.T, run, seq int, name string) {
	t.Helper()
	coretest.Exec(t, f.ws, `INSERT INTO contract_run_step (contract_run_id, seq, step, kind, attempt, state, outcome, started_at, ended_at, cost_usd, cost_unknown, models_used, effort)
		VALUES (?, ?, ?, 'llm', 1, 'finished', 'pass', '2026-03-02T01:00:00Z', '2026-03-02T01:01:00Z', 250000, 0, '["model-a"]', 'high')`, run, seq, name)
}

// threeVersionStore は版を 3 つ持つ: ticket の中身のハッシュ（タスク 2 件。出どころは組み込みとワークスペース）・
// ticket の YAML だけのハッシュ（出どころの記録なし）・ticket-light の版不明。
func threeVersionStore(t *testing.T) *flowStore {
	t.Helper()
	f := newFlowStore(t)
	f.task(t, 1, "o/a")
	f.task(t, 2, "o/b")
	f.task(t, 3, "o/c")
	f.task(t, 4, "o/a")
	r1 := f.run(t, flowRunRow{task: 1, content: flowHashA, yaml: flowHashYAML, source: "workspace", costMicros: 1_000_000})
	f.run(t, flowRunRow{task: 2, content: flowHashA, source: "builtin", costMicros: 2_000_000})
	r3 := f.run(t, flowRunRow{task: 3, yaml: flowHashYAML, day: "2026-03-03"})
	f.run(t, flowRunRow{task: 4, flow: "ticket-light", source: "builtin", day: "2026-03-04"})
	// ステップは名前の順でない順に置く。
	f.step(t, r1, 1, "verify")
	f.step(t, r1, 2, "commit")
	f.step(t, r1, 3, "implement")
	f.step(t, r3, 1, "implement")
	return f
}

// flowText はテキストの出力を、比較の表（見出しを含む行を空白で区切ったもの）・注記の行・版ごとのステップの表に分けたもの。
type flowText struct {
	comparison [][]string
	notes      []string
	steps      []flowStepTable
}

type flowStepTable struct {
	title string
	rows  [][]string // 先頭は見出し
}

func parseFlowText(t *testing.T, out string) flowText {
	t.Helper()
	var p flowText
	blocks := strings.Split(strings.TrimSuffix(out, "\n"), "\n\n")
	for _, line := range strings.Split(blocks[0], "\n") {
		if strings.HasPrefix(line, "*") {
			p.notes = append(p.notes, line)
			continue
		}
		p.comparison = append(p.comparison, strings.Fields(line))
	}
	for _, b := range blocks[1:] {
		lines := strings.Split(b, "\n")
		table := flowStepTable{title: lines[0]}
		for _, line := range lines[1:] {
			table.rows = append(table.rows, strings.Fields(line))
		}
		p.steps = append(p.steps, table)
	}
	return p
}

// column は比較の表の row 行め（0 が最初の版）の、見出し name の欄。
func (p flowText) column(t *testing.T, row int, name string) string {
	t.Helper()
	i := slices.Index(p.comparison[0], name)
	if i < 0 || row+1 >= len(p.comparison) || i >= len(p.comparison[row+1]) {
		t.Fatalf("no column %q in row %d: %v", name, row, p.comparison)
	}
	return p.comparison[row+1][i]
}

func runFlowText(t *testing.T, ws string, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	full := append(append([]string{"metrics", "flows"}, args...), "--workspace", ws)
	if code := runWithLookPath(full, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t)); code != 0 {
		t.Fatalf("args=%v exit %d: %s", full, code, stderr.String())
	}
	return stdout.String()
}

// textSample は欄ごとに違う値を持つ版。丸め（四捨五入）と桁が見える値にしてある。
func textSample() core.FlowVersionMetrics {
	f := func(v float64) *float64 { return &v }
	hash := flowHashA
	return core.FlowVersionMetrics{
		Flow: "ticket", Source: []string{"builtin", "workspace"}, ContentSHA256: &hash, HashKind: core.FlowHashKindContent,
		FirstSeenAt: "2026-12-02", TaskCount: 4,
		Metrics: core.FlowMetricValues{
			Cost:                 core.FlowCostMetric{FlowStat: core.FlowStat{Total: 90, Mean: f(1.234567), Median: f(91)}},
			DurationTotal:        core.FlowStat{Total: 92, Mean: f(3600.5), Median: f(93)},
			DurationByStep:       core.FlowDurationByStep{ByStep: map[string]float64{}, Work: 4002, Wait: 10},
			HumanWait:            core.FlowHumanWaitMetric{FlowStat: core.FlowStat{Total: 94, Mean: f(12.5), Median: f(95)}},
			HumanStops:           core.FlowCountMetric{Total: 96, Mean: f(2)},
			CompletionRejections: core.FlowCountMetric{Total: 97, Mean: f(1.0 / 3)},
			ReworkCount:          core.FlowCountMetric{Total: 98, Mean: f(5.0 / 3)},
			ResidualFindings:     core.FlowResidualFindingsMetric{FlowCountMetric: core.FlowCountMetric{Total: 99, Mean: f(4.5)}},
			Redelegations:        core.FlowCountMetric{Total: 100, Mean: f(0.25)},
			Outcomes:             core.FlowOutcomeCounts{Succeeded: 7, Failed: 6, Cancelled: 5},
		},
		Steps: []core.FlowStepMetrics{
			{Name: "implement", Runs: 3, Outcomes: map[string]int{"pass": 2, "failure": 1}, DurationTotal: 100.5, DurationMedian: f(30.5),
				CostTotal: 0.123456, ModelsUsed: []string{"model-a", "model-b"}, Effort: []string{"high", "low"}},
			{Name: "review", Runs: 1, Outcomes: map[string]int{}, ModelsUsed: []string{}, Effort: []string{}},
		},
	}
}

func sampleText(t *testing.T, versions ...core.FlowVersionMetrics) flowText {
	t.Helper()
	return parseFlowText(t, flowMetricsText(&core.FlowMetricsResult{Versions: versions}))
}

// AC-da8a227a
func TestMetricsFlows_JSONHasTheFourTopLevelKeys(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	out := runJSON(t, f.ws, "metrics", "flows")
	if got := keysOf2(out); !sameSet(got, []string{"definitions", "filters", "period", "versions"}) {
		t.Errorf("top-level keys = %v", got)
	}
	if v, ok := out["versions"].([]any); !ok || len(v) != 3 {
		t.Errorf("versions = %#v, want 3 elements", out["versions"])
	}
}

// AC-635ce831
func TestMetricsFlows_JSONPeriodEchoesSinceAndUntil(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	p := asMap(t, runJSON(t, f.ws, "metrics", "flows", "--since", "2026-03-03", "--until", "2026-03-04")["period"])
	if !reflect.DeepEqual(p, map[string]any{"since": "2026-03-03", "until": "2026-03-04"}) {
		t.Errorf("period = %v", p)
	}
	out := runJSON(t, f.ws, "metrics", "flows", "--since", "2026-03-03", "--until", "2026-03-03")
	if v := out["versions"].([]any); len(v) != 1 {
		t.Errorf("the same since and until is a one-day period: versions = %v", v)
	}
	p = asMap(t, runJSON(t, f.ws, "metrics", "flows")["period"])
	if !reflect.DeepEqual(p, map[string]any{"since": nil, "until": nil}) {
		t.Errorf("unbounded period = %v", p)
	}
}

// AC-26f376d9
func TestMetricsFlows_JSONFiltersEchoEveryRepoAndFlow(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	out := runJSON(t, f.ws, "metrics", "flows", "--repo", "o/a", "--flow", "ticket", "--repo", "o/c", "--flow", "none")
	want := map[string]any{"repos": []any{"o/a", "o/c"}, "flows": []any{"ticket", "none"}}
	if got := asMap(t, out["filters"]); !reflect.DeepEqual(got, want) {
		t.Errorf("filters = %v, want %v", got, want)
	}
	// 指定した値はすべて集計へ渡る（タスク 1 と 3 だけが残る）。
	var tasks float64
	for _, v := range out["versions"].([]any) {
		tasks += asMap(t, v)["task_count"].(float64)
	}
	if tasks != 2 {
		t.Errorf("tasks = %v, want 2", tasks)
	}
	got := asMap(t, runJSON(t, f.ws, "metrics", "flows")["filters"])
	if !reflect.DeepEqual(got, map[string]any{"repos": []any{}, "flows": []any{}}) {
		t.Errorf("filters without flags = %v, want empty arrays", got)
	}
}

// AC-4c939dec
func TestMetricsFlows_JSONDefinitionsHaveNumeratorDenominatorAndPeriod(t *testing.T) {
	t.Parallel()
	f := newFlowStore(t)
	defs := asMap(t, runJSON(t, f.ws, "metrics", "flows")["definitions"])
	if len(defs) == 0 {
		t.Fatal("definitions is empty")
	}
	for id, v := range defs {
		d := asMap(t, v)
		if got := keysOf2(d); !sameSet(got, []string{"denominator", "numerator", "period"}) {
			t.Errorf("definitions.%s keys = %v", id, got)
		}
		for k, s := range d {
			if str, ok := s.(string); !ok || str == "" {
				t.Errorf("definitions.%s.%s = %#v, want a non-empty string", id, k, s)
			}
		}
	}
}

// AC-622c402f
func TestMetricsFlows_JSONDefinitionsHaveTheTenMetricKeys(t *testing.T) {
	t.Parallel()
	f := newFlowStore(t)
	got := keysOf2(asMap(t, runJSON(t, f.ws, "metrics", "flows")["definitions"]))
	want := []string{"cost", "duration_total", "duration_by_step", "human_wait", "human_stops",
		"completion_rejections", "rework_count", "residual_findings", "redelegations", "outcomes"}
	if !sameSet(got, want) {
		t.Errorf("definitions keys = %v, want %v", got, want)
	}
}

func sameSet(a, b []string) bool {
	return reflect.DeepEqual(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// requireUsageErrorWithoutOutput は、テキストと --json の両方で、標準出力に何も出さず usage_error（終了コード 2）で終わることを見る。
func requireUsageErrorWithoutOutput(t *testing.T, ws string, args ...string) {
	t.Helper()
	full := append(append([]string{"metrics", "flows"}, args...), "--workspace", ws)
	requireJSONErrorEnvelope(t, full, 2, CodeUsageError)
	var stdout, stderr bytes.Buffer
	if code := runWithLookPath(full, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t)); code != 2 || stdout.Len() != 0 {
		t.Errorf("args=%v exit=%d stdout=%q stderr=%q", full, code, stdout.String(), stderr.String())
	}
}

// AC-20f13704
func TestMetricsFlows_MalformedSinceIsAUsageError(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	for _, v := range []string{"2026-3-1", "20260301", "2026-02-30", "yesterday", ""} {
		requireUsageErrorWithoutOutput(t, f.ws, "--since", v)
	}
}

// AC-8f45f369
func TestMetricsFlows_MalformedUntilIsAUsageError(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	for _, v := range []string{"2026-3-1", "20260301", "2026-02-30", "yesterday", ""} {
		requireUsageErrorWithoutOutput(t, f.ws, "--until", v)
	}
}

// AC-59814e29
func TestMetricsFlows_SinceAfterUntilIsAUsageError(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	requireUsageErrorWithoutOutput(t, f.ws, "--since", "2026-03-04", "--until", "2026-03-03")
}

// AC-454894c7: 答えも閉じもされていない保留の待ちは、集計の時刻まで数える。コマンドの前後の現在時刻で挟んで確かめる。
func TestMetricsFlows_PassesTheCurrentTimeAsTheAggregationTime(t *testing.T) {
	t.Parallel()
	f := newFlowStore(t)
	f.task(t, 1, "o/a")
	f.run(t, flowRunRow{task: 1})
	raised := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	coretest.Exec(t, f.ws, `INSERT INTO hold (challenge_id, question, from_status, raised_at, kind, task_id, scope)
		VALUES (1, 'q', 'in_progress', ?, 'human', 1, 'task')`, raised.Format("2006-01-02T15:04:05.000Z"))

	before := time.Now()
	out := runJSON(t, f.ws, "metrics", "flows")
	after := time.Now()

	wait := asMap(t, asMap(t, asMap(t, out["versions"].([]any)[0])["metrics"])["human_wait"])
	total := wait["total"].(float64)
	if lo, hi := before.Sub(raised).Seconds(), after.Sub(raised).Seconds(); total < lo || total > hi {
		t.Errorf("human_wait.total = %v, want between %v and %v (the time of the run of the command)", total, lo, hi)
	}
}

// AC-819f9564
func TestMetricsFlows_HasNoFlagForTheAggregationTime(t *testing.T) {
	t.Parallel()
	cmd, _, ok := matchCommand([]string{"metrics", "flows"}, defaultCommands())
	if !ok || !slices.Equal(cmd.Path, []string{"metrics", "flows"}) {
		t.Fatalf("metrics flows is not registered: %v", cmd.Path)
	}
	var names []string
	for _, fl := range cmd.Flags {
		names = append(names, fl.Name)
	}
	if !sameSet(names, []string{"since", "until", "repo", "flow"}) {
		t.Errorf("flags = %v, want only the period and the filters", names)
	}
	f := newFlowStore(t)
	for _, flag := range []string{"--now", "--at", "--as-of"} {
		requireUsageErrorWithoutOutput(t, f.ws, flag, "2026-03-01")
	}
	requireUsageErrorWithoutOutput(t, f.ws, "2026-03-01") // 位置引数も取らない
}

// AC-5c5a6d0d
func TestMetricsFlows_DoesNotStartClaude(t *testing.T) {
	parallelTools(t, false)
	f := threeVersionStore(t)
	started := filepath.Join(t.TempDir(), "started")
	argv, _ := putFakeClaudeOnPATH(t, fakeClaudeOpts{Stdout: `{}`, StartedFile: started})
	for _, args := range [][]string{{"metrics", "flows", "--workspace", f.ws}, {"metrics", "flows", "--workspace", f.ws, "--json"}} {
		if code, _, stderr := runPiped(t, args); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
	}
	if _, err := os.Stat(started); err == nil {
		t.Error("metrics flows started claude")
	}
	if b, err := os.ReadFile(argv); err == nil && len(b) > 0 {
		t.Errorf("claude was invoked: %s", b)
	}
}

// AC-23352ae9
func TestMetricsFlows_DoesNotWriteTheStore(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	// 開いたままの保留（待ちを集計の時刻まで数える）があっても、閉じたり書き足したりしない。
	coretest.Exec(t, f.ws, `INSERT INTO hold (challenge_id, question, from_status, raised_at, kind, task_id, scope)
		VALUES (1, 'q', 'in_progress', ?, 'human', 1, 'task')`, localStamp(t, "2026-03-02", 10))
	dbPath := filepath.Join(f.ws, ".flywheel", "flywheel.db")
	tables := []string{"challenge", "task", "contract_run", "contract_run_step", "hold", "run", "cycle", "activity", "occurrence"}
	before := coretest.DumpTables(t, f.ws, tables...)
	bytesBefore, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	runFlowText(t, f.ws)
	runJSON(t, f.ws, "metrics", "flows")
	bytesAfter, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytesBefore, bytesAfter) {
		t.Error("the store file changed")
	}
	if after := coretest.DumpTables(t, f.ws, tables...); after != before {
		t.Error("the rows of the store changed")
	}
}

// AC-da7f714d
func TestMetricsFlows_RunsWithoutATerminalUnderClaudeCode(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	code, stdout, stderr := runPiped(t, []string{"metrics", "flows", "--workspace", f.ws}, claudeCodeEnvVar+"=1")
	if code != 0 || !strings.HasPrefix(stdout, "flow ") {
		t.Errorf("text: exit=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	code, stdout, stderr = runPiped(t, []string{"metrics", "flows", "--workspace", f.ws, "--json"}, claudeCodeEnvVar+"=1")
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); code != 0 || err != nil {
		t.Errorf("json: exit=%d err=%v stdout=%q stderr=%q", code, err, stdout, stderr)
	}
}

// AC-78b8d8fb
func TestMetricsFlows_TextHasOneComparisonRowPerVersion(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	p := parseFlowText(t, runFlowText(t, f.ws))
	if len(p.comparison) != 4 {
		t.Fatalf("comparison table = %v, want the header and 3 rows", p.comparison)
	}
	var got []string
	for i := range 3 {
		got = append(got, p.column(t, i, "flow")+" "+p.column(t, i, "first_seen")+" "+p.column(t, i, "tasks"))
	}
	want := []string{"ticket 2026-03-02 2", "ticket 2026-03-03 1", "ticket-light 2026-03-04 1"}
	if !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}

// AC-8557cd6b
func TestMetricsFlows_TextComparisonHeaderOrder(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	p := parseFlowText(t, runFlowText(t, f.ws))
	if got := strings.Join(p.comparison[0], " "); got != flowComparisonHeader {
		t.Errorf("header = %q\nwant     %q", got, flowComparisonHeader)
	}
	for i, row := range p.comparison[1:] {
		if len(row) != len(p.comparison[0]) {
			t.Errorf("row %d has %d cells, want %d: %v", i, len(row), len(p.comparison[0]), row)
		}
	}
}

func TestMetricsFlows_ZeroTasksPrintOnlyTheComparisonHeader(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	out := runFlowText(t, f.ws, "--repo", "o/none")
	if strings.Count(out, "\n") != 1 || strings.Join(strings.Fields(out), " ") != flowComparisonHeader {
		t.Errorf("output = %q, want only the header line", out)
	}
	if v, ok := runJSON(t, f.ws, "metrics", "flows", "--repo", "o/none")["versions"].([]any); !ok || len(v) != 0 {
		t.Errorf("versions = %#v, want an empty array", v)
	}
}

// AC-609f8be4
func TestMetricsFlows_TextSourceJoinsTheListWithCommas(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	p := parseFlowText(t, runFlowText(t, f.ws))
	if got := p.column(t, 0, "source"); got != "builtin,workspace" {
		t.Errorf("source = %q, want builtin,workspace", got)
	}
	if got := p.column(t, 1, "source"); got != "-" {
		t.Errorf("source of a version without a recorded source = %q, want -", got)
	}
	if got := p.column(t, 2, "source"); got != "builtin" {
		t.Errorf("source = %q, want builtin", got)
	}
}

// AC-09777c70
func TestMetricsFlows_TextHashIsTheFirstTwelveCharacters(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	p := parseFlowText(t, runFlowText(t, f.ws))
	if got := p.column(t, 0, "hash"); got != "0123456789ab" {
		t.Errorf("hash = %q", got)
	}
	if got := p.column(t, 1, "hash"); got != "fedcba987654*" {
		t.Errorf("hash of a yaml_only version = %q", got)
	}
	if got := p.column(t, 2, "hash"); got != "-" {
		t.Errorf("hash of an unknown version = %q, want -", got)
	}
}

// AC-5d98d034
func TestMetricsFlows_TextMarksYAMLOnlyVersions(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	p := parseFlowText(t, runFlowText(t, f.ws))
	if got := p.column(t, 1, "hash"); !strings.HasSuffix(got, "*") {
		t.Errorf("hash of the yaml_only version = %q, want a trailing *", got)
	}
	if len(p.notes) != 1 || !strings.Contains(p.notes[0], "YAML だけのハッシュ") {
		t.Errorf("notes = %q, want one line about the YAML-only mark", p.notes)
	}
}

// yaml_only の版があるときだけ * と注記が出て、2 つあっても注記は 1 行。
func TestMetricsFlows_TextShowsTheMarkAndTheNoteOnlyWithYAMLOnlyVersions(t *testing.T) {
	t.Parallel()
	content := textSample()
	unknown := textSample()
	unknown.HashKind, unknown.ContentSHA256 = core.FlowHashKindUnknown, nil
	yamlOnly := textSample()
	yamlOnly.HashKind = core.FlowHashKindYAMLOnly

	without := flowMetricsText(&core.FlowMetricsResult{Versions: []core.FlowVersionMetrics{content, unknown}})
	if strings.Contains(without, "*") || strings.Contains(without, "YAML だけのハッシュ") {
		t.Errorf("output without a yaml_only version has the mark:\n%s", without)
	}
	with := flowMetricsText(&core.FlowMetricsResult{Versions: []core.FlowVersionMetrics{content, yamlOnly, yamlOnly}})
	if n := strings.Count(with, "YAML だけのハッシュ"); n != 1 {
		t.Errorf("note appears %d times, want 1:\n%s", n, with)
	}
	p := parseFlowText(t, with)
	if p.column(t, 0, "hash") != "0123456789ab" || p.column(t, 1, "hash") != "0123456789ab*" || len(p.notes) != 1 {
		t.Errorf("only yaml_only versions carry the mark, and the note is under the comparison table:\n%s", with)
	}
}

// AC-c224e427
func TestMetricsFlows_TextMetricColumnsAreTheMeans(t *testing.T) {
	t.Parallel()
	p := sampleText(t, textSample())
	for name, want := range map[string]string{
		"cost": "1.2346", "duration_total": "3601", "human_wait": "13", "human_stops": "2.000",
		"completion_rejections": "0.333", "rework_count": "1.667", "residual_findings": "4.500", "redelegations": "0.250",
	} {
		if got := p.column(t, 0, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// AC-b25adef2
func TestMetricsFlows_TextNullMeansAreDashes(t *testing.T) {
	t.Parallel()
	v := textSample()
	v.Metrics = core.FlowMetricValues{}
	p := sampleText(t, v)
	for _, name := range []string{"cost", "duration_total", "human_wait", "human_stops", "completion_rejections", "rework_count", "residual_findings", "redelegations"} {
		if got := p.column(t, 0, name); got != "-" {
			t.Errorf("%s = %q, want -", name, got)
		}
	}
	// 実ストアでは、指摘の数を持つステップが無い版の residual_findings の平均が null になる。
	f := threeVersionStore(t)
	if got := parseFlowText(t, runFlowText(t, f.ws)).column(t, 0, "residual_findings"); got != "-" {
		t.Errorf("residual_findings of an uncounted version = %q, want -", got)
	}
}

// AC-40efcb3d
func TestMetricsFlows_TextDurationByStepColumnsAreSubtotalsPerTask(t *testing.T) {
	t.Parallel()
	p := sampleText(t, textSample()) // work 4002・wait 10 を 4 タスクで割る（1000.5・2.5 は四捨五入）
	if got := p.column(t, 0, "duration_by_step.work"); got != "1001" {
		t.Errorf("duration_by_step.work = %q, want 1001", got)
	}
	if got := p.column(t, 0, "duration_by_step.wait"); got != "3" {
		t.Errorf("duration_by_step.wait = %q, want 3", got)
	}
}

// AC-7b3d9de6
func TestMetricsFlows_TextOutcomeColumnsAreTheCounts(t *testing.T) {
	t.Parallel()
	p := sampleText(t, textSample())
	for name, want := range map[string]string{"outcomes.succeeded": "7", "outcomes.failed": "6", "outcomes.cancelled": "5"} {
		if got := p.column(t, 0, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// 桁: USD は小数 4 桁・件数の平均は小数 3 桁・時間は四捨五入した整数の秒・null は -（ステップの表も同じ）。
func TestMetricsFlows_TextNumberFormats(t *testing.T) {
	t.Parallel()
	p := sampleText(t, textSample())
	if len(p.steps) != 1 || len(p.steps[0].rows) != 3 {
		t.Fatalf("step tables = %+v", p.steps)
	}
	for i, want := range []string{
		"implement 3 failure=1,pass=2 101 31 0.1235 model-a,model-b high,low",
		"review 1 - 0 - 0.0000 - -",
	} {
		if got := strings.Join(p.steps[0].rows[i+1], " "); got != want {
			t.Errorf("step row %d = %q, want %q", i, got, want)
		}
	}
	wantRow := "ticket builtin,workspace 0123456789ab 2026-12-02 4 1.2346 3601 13 2.000 0.333 1.667 4.500 0.250 1001 3 7 6 5"
	if got := strings.Join(p.comparison[1], " "); got != wantRow {
		t.Errorf("comparison row = %q, want %q", got, wantRow)
	}
}

// AC-7f611a47
func TestMetricsFlows_TextHasOneStepTablePerVersion(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	p := parseFlowText(t, runFlowText(t, f.ws))
	var titles []string
	var rows []int
	for _, s := range p.steps {
		titles = append(titles, s.title)
		rows = append(rows, len(s.rows)-1)
	}
	wantTitles := []string{
		"ステップ: ticket 0123456789ab (first_seen 2026-03-02)",
		"ステップ: ticket fedcba987654* (first_seen 2026-03-03)",
		"ステップ: ticket-light - (first_seen 2026-03-04)",
	}
	if !slices.Equal(titles, wantTitles) || !slices.Equal(rows, []int{3, 1, 0}) {
		t.Errorf("step tables = %q with %v rows", titles, rows)
	}
}

// AC-f040cacb
func TestMetricsFlows_TextStepHeaderOrder(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t)
	p := parseFlowText(t, runFlowText(t, f.ws))
	if len(p.steps) != 3 {
		t.Fatalf("step tables = %+v", p.steps)
	}
	for _, s := range p.steps {
		if got := strings.Join(s.rows[0], " "); got != flowStepHeader {
			t.Errorf("%s: header = %q, want %q", s.title, got, flowStepHeader)
		}
	}
}

// AC-c8df9b32
func TestMetricsFlows_TextStepRowsAreSortedByName(t *testing.T) {
	t.Parallel()
	f := threeVersionStore(t) // 置いた順は verify・commit・implement
	p := parseFlowText(t, runFlowText(t, f.ws))
	var names []string
	for _, row := range p.steps[0].rows[1:] {
		names = append(names, row[0])
	}
	if !slices.Equal(names, []string{"commit", "implement", "verify"}) {
		t.Errorf("step names = %v", names)
	}
}

// 委譲先の出力から来る文字列は、制御文字を見える形にして出す（端末の表示を書き換えさせない）。
func TestMetricsFlows_TextEscapesControlCharacters(t *testing.T) {
	t.Parallel()
	v := textSample()
	v.Flow = "tic\x1b[2Jket"
	v.Source = []string{"built\nin"}
	v.Steps = []core.FlowStepMetrics{{
		Name: "imp\tlement", Runs: 1, Outcomes: map[string]int{"pa\rss": 1}, ModelsUsed: []string{"m\x07"}, Effort: []string{"hi\u202egh"},
	}}
	out := flowMetricsText(&core.FlowMetricsResult{Versions: []core.FlowVersionMetrics{v}})
	for _, r := range out {
		if (r < 0x20 && r != '\n') || r == 0x202e {
			t.Fatalf("raw control character %q in %q", r, out)
		}
	}
	for _, want := range []string{`tic\x1b[2Jket`, `built\nin`, `imp\tlement`, `pa\rss=1`, `m\x07`, `hi\u202egh`} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}
