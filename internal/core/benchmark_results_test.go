package core

// docs/features/benchmark.md「成績」の集計。実ストアに実行と試行の行を直接用意して確かめる（試行は回さない）。

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

// resultTrial は用意する試行の行 1 つ。result が空なら結果の無い行。cost が負なら費用・時間・手戻りの回数を NULL にする。
type resultTrial struct {
	flow    string // 空は ticket
	caseID  string // 空は行ごとに別の題材
	repeat  int    // 0 は 1
	result  BenchmarkTrialResult
	reason  string
	cost    float64
	seconds int
	rework  int
	models  string // 空は {}
	efforts string // 空は {}
}

type resultRun struct {
	set, version string // 空は default・v1
	flows        []string
	createdAt    time.Time // ゼロは 2026-12-11 03:00 UTC
	trials       []resultTrial
}

// insertResultRun は実行と試行の行を入れて、実行の識別を返す。
func (f *benchmarkFixture) insertResultRun(t *testing.T, r resultRun) string {
	t.Helper()
	if r.set == "" {
		r.set = "default"
	}
	if r.version == "" {
		r.version = "v1"
	}
	if r.flows == nil {
		r.flows = []string{"ticket"}
	}
	if r.createdAt.IsZero() {
		r.createdAt = time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)
	}
	id := countRows(t, f.s, `SELECT COUNT(*) FROM benchmark_run`) + 1
	at := formatTimestamp(r.createdAt)
	f.exec(t, `INSERT INTO benchmark_run (id, flows, set_name, set_version, repeats, budget_usd, state, heartbeat_at, created_at)
		VALUES (?, ?, ?, ?, 1, 200000000, 'finished', ?, ?)`, id, `["`+strings.Join(r.flows, `","`)+`"]`, r.set, r.version, at, at)
	for i, tr := range r.trials {
		if tr.flow == "" {
			tr.flow = r.flows[0]
		}
		if tr.caseID == "" {
			tr.caseID = "case-" + string(rune('a'+i))
		}
		if tr.repeat == 0 {
			tr.repeat = 1
		}
		if tr.models == "" {
			tr.models = "{}"
		}
		if tr.efforts == "" {
			tr.efforts = "{}"
		}
		var result, reason, cost, duration, rework any
		if tr.result != "" {
			result = string(tr.result)
			if tr.cost >= 0 {
				cost, duration, rework = usdToMicros(tr.cost), tr.seconds*1000, tr.rework
			}
		}
		if tr.reason != "" {
			reason = tr.reason
		}
		f.exec(t, `INSERT INTO benchmark_trial (benchmark_run_id, seq, case_id, repeat_no, flow, set_name, set_version, definition_source, definition_sha256,
			result, reason, cost_usd, duration_ms, rework_count, models, efforts)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'builtin', ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, i+1, tr.caseID, tr.repeat, tr.flow, r.set, r.version, hashOf([]byte(tr.flow)), result, reason, cost, duration, rework, tr.models, tr.efforts)
	}
	return formatBenchmarkRunID(id)
}

func (f *benchmarkFixture) results(t *testing.T, opt BenchmarkResultsOptions) *BenchmarkResults {
	t.Helper()
	r, err := f.s.BenchmarkResults(context.Background(), opt)
	if err != nil {
		t.Fatalf("BenchmarkResults: %v", err)
	}
	return r
}

// onlyRow は表が 1 つで行が 1 つの成績の、その行を返す。
func onlyRow(t *testing.T, r *BenchmarkResults) BenchmarkFlowResult {
	t.Helper()
	if len(r.Tables) != 1 || len(r.Tables[0].Rows) != 1 {
		t.Fatalf("tables = %+v, want 1 table with 1 row", r.Tables)
	}
	return r.Tables[0].Rows[0]
}

func assertMean(t *testing.T, name string, got BenchmarkMean, mean float64) {
	t.Helper()
	if got.Mean == nil || math.Abs(*got.Mean-mean) > 1e-9 {
		t.Errorf("%s mean = %v, want %v", name, deref(got.Mean), mean)
	}
}

func assertRange(t *testing.T, name string, got BenchmarkMean, low, high float64) {
	t.Helper()
	if got.Range == nil {
		t.Errorf("%s range = nil, want %v..%v", name, low, high)
		return
	}
	if math.Abs(got.Range.Low-low) > 0.005 || math.Abs(got.Range.High-high) > 0.005 {
		t.Errorf("%s range = %.4f..%.4f, want %v..%v", name, got.Range.Low, got.Range.High, low, high)
	}
}

func deref(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

// AC-b2c94415: ベンチマークの実行 × フロー ごとに、通過した試行の数 / 試行の数を出す。
func TestBenchmarkResults_PassedOverTrialsPerRunAndFlow(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{flows: []string{"ticket", "ticket-light"}, trials: []resultTrial{
		{flow: "ticket", caseID: "a", result: BenchmarkTrialPassed},
		{flow: "ticket-light", caseID: "a", result: BenchmarkTrialFailed},
		{flow: "ticket", caseID: "b", result: BenchmarkTrialPassed},
		{flow: "ticket-light", caseID: "b", result: BenchmarkTrialPassed},
		{flow: "ticket", caseID: "c", result: BenchmarkTrialFailed},
		{flow: "ticket-light", caseID: "c"}, // まだ回していない試行は数えない
	}})
	f.insertResultRun(t, resultRun{trials: []resultTrial{{result: BenchmarkTrialFailed}}})

	r := f.results(t, BenchmarkResultsOptions{})
	if len(r.Tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(r.Tables))
	}
	var got []string
	for _, row := range r.Tables[0].Rows {
		got = append(got, strings.Join([]string{row.RunID, row.Flow, string(rune('0' + row.Passed)), string(rune('0' + row.Trials))}, " "))
	}
	want := []string{"BM-1 ticket 2 3", "BM-1 ticket-light 1 2", "BM-2 ticket 0 1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

// AC-7337ef3d・AC-9ddac6de・AC-d7728fad: 1 試行あたりの費用・時間・手戻りの回数は、試行の値の平均。
func TestBenchmarkResults_MeansPerTrial(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: []resultTrial{
		{result: BenchmarkTrialPassed, cost: 1.5, seconds: 60, rework: 0},
		{result: BenchmarkTrialFailed, cost: 2.5, seconds: 120, rework: 1},
		{result: BenchmarkTrialPassed, cost: 5, seconds: 330, rework: 3},
	}})
	row := onlyRow(t, f.results(t, BenchmarkResultsOptions{}))
	assertMean(t, "cost", row.Cost, 3)
	assertMean(t, "duration", row.DurationSeconds, 170)
	assertMean(t, "rework", row.LimitReworkCount, 4.0/3)
}

// AC-20edcd2b の集計の側: 手戻りの回数は、試行の行に記録した回数の平均で、同じ名前のステップの繰り返し
// （flywheel metrics flows の rework_count の数え方）からは数えない。limits を消費した遷移を数えて行に書くのは
// 試行を回す側で、この試験は確かめない。
func TestBenchmarkResults_ReworkIsTheMeanOfTheRecordedCountsNotRepeatedSteps(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: []resultTrial{
		{result: BenchmarkTrialPassed, rework: 1},
		{result: BenchmarkTrialPassed, rework: 2},
	}})
	// 1 つ目の試行は review が 4 回始まっている（繰り返しは 3 回）が、記録した回数は 1。
	for seq := 1; seq <= 4; seq++ {
		f.exec(t, `INSERT INTO benchmark_trial_step (benchmark_trial_id, seq, step, kind, attempt, state, started_at)
			VALUES (1, ?, 'review', 'llm', ?, 'finished', '2026-12-11T00:00:00.000Z')`, seq, seq)
	}
	assertMean(t, "rework", onlyRow(t, f.results(t, BenchmarkResultsOptions{})).LimitReworkCount, 1.5)
}

// AC-c2017cda: 条件（モデル・effort・定義の出どころとハッシュ）と回した日を出す。
func TestBenchmarkResults_ConditionsAndRunDate(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	created := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	f.insertResultRun(t, resultRun{createdAt: created, trials: []resultTrial{
		{result: BenchmarkTrialPassed, models: `{"implement":"m-b","review":"m-r"}`, efforts: `{"implement":"high"}`},
		{result: BenchmarkTrialFailed, models: `{"implement":"m-a","review":"m-r"}`, efforts: `{"implement":"high"}`},
		{result: BenchmarkTrialCancelled, models: `{"implement":"m-cancelled"}`, efforts: `{"implement":"low"}`},
	}})
	row := onlyRow(t, f.results(t, BenchmarkResultsOptions{}))
	if want := map[string][]string{"implement": {"m-a", "m-b"}, "review": {"m-r"}}; !reflect.DeepEqual(row.Models, want) {
		t.Errorf("models = %v, want %v", row.Models, want)
	}
	if want := map[string][]string{"implement": {"high"}}; !reflect.DeepEqual(row.Efforts, want) {
		t.Errorf("efforts = %v, want %v", row.Efforts, want)
	}
	if row.DefinitionSource != "builtin" || row.DefinitionSHA256 != hashOf([]byte("ticket")) {
		t.Errorf("definition = %s %s", row.DefinitionSource, row.DefinitionSHA256)
	}
	if want := created.In(time.Local).Format("2006-01-02"); row.RunDate != want {
		t.Errorf("run date = %s, want %s", row.RunDate, want)
	}
}

// AC-22b74a86: 取り消した試行は、試行の数にも平均にも幅にも数えず、費用も成績の費用に入れない。
func TestBenchmarkResults_CancelledTrialsAreNotCounted(t *testing.T) {
	t.Parallel()
	counted := []resultTrial{
		{caseID: "a", result: BenchmarkTrialPassed, cost: 1, seconds: 10, rework: 1},
		{caseID: "b", result: BenchmarkTrialFailed, cost: 3, seconds: 30, rework: 3},
	}
	without := newBenchmarkFixture(t)
	without.insertResultRun(t, resultRun{trials: counted})
	with := newBenchmarkFixture(t)
	with.insertResultRun(t, resultRun{trials: append(append([]resultTrial{}, counted...),
		resultTrial{caseID: "c", result: BenchmarkTrialCancelled, reason: "budget", cost: 100, seconds: 9000, rework: 50})})

	want := onlyRow(t, without.results(t, BenchmarkResultsOptions{}))
	got := onlyRow(t, with.results(t, BenchmarkResultsOptions{}))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("row with a cancelled trial = %+v, want the same as without it %+v", got, want)
	}
	if got.Trials != 2 || got.Passed != 1 {
		t.Errorf("passed / trials = %d / %d, want 1 / 2", got.Passed, got.Trials)
	}
	assertMean(t, "cost", got.Cost, 2)
}

// AC-d44f14f0: 通過した試行の数の幅は、Wilson の方法の 90% の範囲 × 試行の数を外側へ丸めた整数。
func TestBenchmarkPassedRange_Wilson(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		passed, trials, low, high int
	}{
		{8, 10, 5, 10}, // 仕様の例
		{0, 10, 0, 3},
		{10, 10, 7, 10},
		{1, 2, 0, 2},
		{0, 2, 0, 2},
		{2, 2, 0, 2},
		{15, 30, 10, 20},
		{0, 90, 0, 3},
		{90, 90, 87, 90},
	} {
		got := benchmarkPassedRange(c.passed, c.trials)
		if got == nil || got.Low != c.low || got.High != c.high {
			t.Errorf("%d / %d: range = %+v, want %d..%d", c.passed, c.trials, got, c.low, c.high)
		}
	}
}

// AC-d44f14f0: 幅は集計の行にも載る。
func TestBenchmarkResults_PassedRangeOnTheRow(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	var trials []resultTrial
	for i := range 10 {
		result := BenchmarkTrialPassed
		if i >= 8 {
			result = BenchmarkTrialFailed
		}
		trials = append(trials, resultTrial{result: result})
	}
	f.insertResultRun(t, resultRun{trials: trials})
	row := onlyRow(t, f.results(t, BenchmarkResultsOptions{}))
	if want := (&BenchmarkCountRange{Low: 5, High: 10}); !reflect.DeepEqual(row.PassedRange, want) {
		t.Errorf("passed range = %+v, want %+v", row.PassedRange, want)
	}
}

// AC-d85bf8fe: 費用・時間・手戻りの回数の幅は、平均 ± 1.645 × 標本の標準偏差 ÷ √n で、0 未満は 0。
func TestBenchmarkResults_MeanRanges(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: []resultTrial{
		{result: BenchmarkTrialPassed, cost: 1, seconds: 1, rework: 1},
		{result: BenchmarkTrialFailed, cost: 2, seconds: 2, rework: 2},
		{result: BenchmarkTrialPassed, cost: 3, seconds: 3, rework: 3},
	}})
	row := onlyRow(t, f.results(t, BenchmarkResultsOptions{}))
	for name, m := range map[string]BenchmarkMean{"cost": row.Cost, "duration": row.DurationSeconds, "rework": row.LimitReworkCount} {
		assertMean(t, name, m, 2)
		assertRange(t, name, m, 1.05, 2.95) // 仕様の例
	}
}

// AC-d85bf8fe: 下の端が 0 未満になる幅は 0 にする。
func TestBenchmarkResults_MeanRangeIsNotNegative(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: []resultTrial{
		{result: BenchmarkTrialPassed, rework: 0},
		{result: BenchmarkTrialPassed, rework: 0},
		{result: BenchmarkTrialPassed, rework: 3},
	}})
	// 平均 1・標準偏差 √3 → 1 ± 1.645
	assertRange(t, "rework", onlyRow(t, f.results(t, BenchmarkResultsOptions{})).LimitReworkCount, 0, 2.645)
}

// AC-7da796e2: 試行の数が 2 未満の行には幅を出さない。0 件の行は 0 / 0 で、平均も出さない。
func TestBenchmarkResults_NoRangeBelowTwoTrials(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{flows: []string{"ticket", "ticket-light"}, trials: []resultTrial{
		{flow: "ticket", caseID: "a", result: BenchmarkTrialPassed, cost: 1, seconds: 10, rework: 1},
		{flow: "ticket", caseID: "b", result: BenchmarkTrialCancelled, cost: 2, seconds: 20, rework: 2},
		{flow: "ticket-light", caseID: "a", result: BenchmarkTrialCancelled, cost: 2},
		{flow: "ticket-light", caseID: "b"},
	}})
	rows := f.results(t, BenchmarkResultsOptions{}).Tables[0].Rows
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	one, none := rows[0], rows[1]
	if one.Trials != 1 || one.PassedRange != nil || one.Cost.Range != nil || one.DurationSeconds.Range != nil || one.LimitReworkCount.Range != nil {
		t.Errorf("row with 1 trial has a range: %+v", one)
	}
	assertMean(t, "cost", one.Cost, 1)
	empty := BenchmarkMean{}
	if none.Flow != "ticket-light" || none.Trials != 0 || none.Passed != 0 || none.PassedRange != nil ||
		none.Cost != empty || none.DurationSeconds != empty || none.LimitReworkCount != empty {
		t.Errorf("row with no trials = %+v, want 0 / 0 without means and ranges", none)
	}
}

// 数える試行に値の記録が無い指標は、平均と幅を出さず、記録の無い試行の数を返す（平均と幅の n を試行の数から
// ずらさない）。値のそろっている指標は出す。
func TestBenchmarkResults_NoMeanWhenACountedTrialHasNoValue(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: []resultTrial{
		{result: BenchmarkTrialPassed, cost: 4, seconds: 10, rework: 1},
		{result: BenchmarkTrialPassed, cost: 6, seconds: 20, rework: 1},
		{result: BenchmarkTrialFailed, cost: 8, seconds: 30, rework: 1},
		{result: BenchmarkTrialCancelled, cost: -1}, // 取り消した試行の記録の無さは数えない
	}})
	f.exec(t, `UPDATE benchmark_trial SET cost_usd = NULL WHERE seq IN (2, 3)`)
	f.exec(t, `UPDATE benchmark_trial SET rework_count = NULL WHERE seq = 3`)
	row := onlyRow(t, f.results(t, BenchmarkResultsOptions{}))
	if row.Trials != 3 || row.Passed != 2 {
		t.Errorf("passed / trials = %d / %d, want 2 / 3", row.Passed, row.Trials)
	}
	for name, c := range map[string]struct {
		got  BenchmarkMean
		want BenchmarkMean
	}{
		"cost":   {row.Cost, BenchmarkMean{MissingTrials: 2}},
		"rework": {row.LimitReworkCount, BenchmarkMean{MissingTrials: 1}},
	} {
		if c.got != c.want {
			t.Errorf("%s = %+v, want %+v", name, c.got, c.want)
		}
	}
	assertMean(t, "duration", row.DurationSeconds, 20)
	if row.DurationSeconds.MissingTrials != 0 || row.DurationSeconds.Range == nil {
		t.Errorf("duration = %+v, want a range and no missing trials", row.DurationSeconds)
	}
}

// AC-65ec3eab: 題材の組か組の版が違う成績は、同じ表に混ぜない。表は組・版の順、行は実行の順に並ぶ。
func TestBenchmarkResults_OneTablePerSetAndVersion(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	passed := []resultTrial{{result: BenchmarkTrialPassed}}
	f.insertResultRun(t, resultRun{set: "full", version: "v1", trials: passed})    // BM-1
	f.insertResultRun(t, resultRun{set: "default", version: "v2", trials: passed}) // BM-2
	f.insertResultRun(t, resultRun{set: "default", version: "v1", trials: passed}) // BM-3
	f.insertResultRun(t, resultRun{set: "default", version: "v2", trials: passed}) // BM-4

	tables := func(opt BenchmarkResultsOptions) []string {
		var out []string
		for _, table := range f.results(t, opt).Tables {
			s := table.SetName + "/" + table.SetVersion + ":"
			for _, row := range table.Rows {
				s += " " + row.RunID
			}
			out = append(out, s)
		}
		return out
	}
	for _, c := range []struct {
		opt  BenchmarkResultsOptions
		want []string
	}{
		{BenchmarkResultsOptions{}, []string{"default/v1: BM-3", "default/v2: BM-2 BM-4", "full/v1: BM-1"}},
		{BenchmarkResultsOptions{SetName: "default"}, []string{"default/v1: BM-3", "default/v2: BM-2 BM-4"}},
		{BenchmarkResultsOptions{SetName: "full"}, []string{"full/v1: BM-1"}},
		{BenchmarkResultsOptions{RunID: "BM-4"}, []string{"default/v2: BM-4"}},
		{BenchmarkResultsOptions{RunID: "BM-4", SetName: "full"}, nil},
	} {
		if got := tables(c.opt); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%+v: tables = %q, want %q", c.opt, got, c.want)
		}
	}
}

// AC-c3de9639・AC-341e27f1: 実行を指定すると、題材 × 何回目 ごとに 1 行を回す順に返し、各行はフローごとの結果を持つ。
func TestBenchmarkResults_CaseRows(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	id := f.insertResultRun(t, resultRun{flows: []string{"ticket", "ticket-light"}, trials: []resultTrial{
		{flow: "ticket", caseID: "b", repeat: 1, result: BenchmarkTrialPassed, cost: 1.25, seconds: 90, rework: 2},
		{flow: "ticket-light", caseID: "b", repeat: 1, result: BenchmarkTrialFailed, reason: "時間切れ", cost: 0.5, seconds: 30},
		{flow: "ticket", caseID: "b", repeat: 2, result: BenchmarkTrialCancelled, reason: "手で止めた", cost: 9, seconds: 9, rework: 9},
		{flow: "ticket-light", caseID: "b", repeat: 2},
		{flow: "ticket", caseID: "a", repeat: 1},
		{flow: "ticket-light", caseID: "a", repeat: 1},
	}})
	cost := func(v float64) *float64 { return &v }
	count := func(v int) *int { return &v }
	want := []BenchmarkCaseResult{
		{CaseID: "b", Repeat: 1, Trials: []BenchmarkCaseTrial{
			{Flow: "ticket", Result: BenchmarkTrialPassed, CostUSD: cost(1.25), DurationSeconds: cost(90), LimitReworkCount: count(2)},
			{Flow: "ticket-light", Result: BenchmarkTrialFailed, Reason: "時間切れ", CostUSD: cost(0.5), DurationSeconds: cost(30), LimitReworkCount: count(0)},
		}},
		{CaseID: "b", Repeat: 2, Trials: []BenchmarkCaseTrial{
			// 取り消した試行の費用・時間・手戻りの回数は、成績に出さない。
			{Flow: "ticket", Result: BenchmarkTrialCancelled, Reason: "手で止めた"},
			{Flow: "ticket-light"},
		}},
		{CaseID: "a", Repeat: 1, Trials: []BenchmarkCaseTrial{{Flow: "ticket"}, {Flow: "ticket-light"}}},
	}
	if got := f.results(t, BenchmarkResultsOptions{RunID: id}).Cases; !reflect.DeepEqual(got, want) {
		t.Errorf("cases = %+v, want %+v", got, want)
	}
	if got := f.results(t, BenchmarkResultsOptions{}).Cases; len(got) != 0 {
		t.Errorf("cases without a run = %+v, want none", got)
	}
}

func TestBenchmarkResults_UnknownRunIsNotFound(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	for _, id := range []string{"BM-1", "x"} {
		if _, err := f.s.BenchmarkResults(context.Background(), BenchmarkResultsOptions{RunID: id}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: err = %v, want ErrNotFound", id, err)
		}
	}
}

// 同じストアには同じ結果を返し、時刻が進んでも変わらない。
func TestBenchmarkResults_SameStoreSameResult(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	id := f.insertResultRun(t, resultRun{flows: []string{"ticket", "ticket-light"}, trials: []resultTrial{
		{flow: "ticket", caseID: "a", result: BenchmarkTrialPassed, cost: 1, models: `{"a":"1","b":"2","c":"3"}`},
		{flow: "ticket-light", caseID: "a", result: BenchmarkTrialFailed, cost: 2},
	}})
	first := f.results(t, BenchmarkResultsOptions{RunID: id})
	f.now = f.now.Add(48 * time.Hour)
	for range 5 {
		if got := f.results(t, BenchmarkResultsOptions{RunID: id}); !reflect.DeepEqual(got, first) {
			t.Fatalf("results changed: %+v, want %+v", got, first)
		}
	}
}

// AC-83d8f1c2: 通過 1 試行あたりの時間・費用は、数える試行の合計 ÷ 通過した試行の数（取り消した試行は数えない）。
func TestBenchmarkResults_PerPassedIsTotalOverPassedTrials(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: []resultTrial{
		{result: BenchmarkTrialPassed, cost: 1, seconds: 10},
		{result: BenchmarkTrialFailed, cost: 2, seconds: 20},
		{result: BenchmarkTrialPassed, cost: 3, seconds: 30},
		{result: BenchmarkTrialCancelled, cost: 100, seconds: 1000},
	}})
	row := onlyRow(t, f.results(t, BenchmarkResultsOptions{}))
	if row.CostPerPassed == nil || math.Abs(*row.CostPerPassed-3) > 1e-9 {
		t.Errorf("CostPerPassed = %v, want 3", deref(row.CostPerPassed))
	}
	if row.DurationSecondsPerPassed == nil || math.Abs(*row.DurationSecondsPerPassed-30) > 1e-9 {
		t.Errorf("DurationSecondsPerPassed = %v, want 30", deref(row.DurationSecondsPerPassed))
	}
}

// AC-3bc32e86: 通過が 0 の行と、値の記録の無い試行がある行では、通過 1 試行あたりは nil。
func TestBenchmarkResults_PerPassedIsNilWithoutPassedOrWithMissingValues(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: []resultTrial{{result: BenchmarkTrialFailed, cost: 1, seconds: 1}}})
	f.insertResultRun(t, resultRun{trials: []resultTrial{
		{result: BenchmarkTrialPassed, cost: 1, seconds: 1},
		{result: BenchmarkTrialPassed, cost: -1}, // 値の記録が無い
	}})
	f.insertResultRun(t, resultRun{trials: []resultTrial{{result: BenchmarkTrialPassed, cost: 1, seconds: 1}}})
	f.exec(t, `UPDATE benchmark_trial SET cost_usd = NULL WHERE benchmark_run_id = 3`) // 費用だけ欠けても時間も nil
	r := f.results(t, BenchmarkResultsOptions{})
	for _, row := range r.Tables[0].Rows {
		if row.RunID == "BM-3" {
			if row.CostPerPassed != nil || row.DurationSecondsPerPassed != nil {
				t.Errorf("BM-3 per passed = %v, %v, want nil", deref(row.CostPerPassed), deref(row.DurationSecondsPerPassed))
			}
			continue
		}
		if row.CostPerPassed != nil || row.DurationSecondsPerPassed != nil {
			t.Errorf("%s per passed = %v, %v, want nil", row.RunID, deref(row.CostPerPassed), deref(row.DurationSecondsPerPassed))
		}
	}
}

// AC-b02be7fd: run_finished は、その行の実行の状態が「終わった」ときだけ true。
func TestBenchmarkResults_RunFinishedFollowsTheRunState(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{trials: []resultTrial{{result: BenchmarkTrialPassed}}})
	f.insertResultRun(t, resultRun{trials: []resultTrial{{result: BenchmarkTrialPassed}}})
	f.exec(t, `UPDATE benchmark_run SET state = 'stopped', stop_reason = 'manual' WHERE id = 2`)
	var got []bool
	for _, row := range f.results(t, BenchmarkResultsOptions{}).Tables[0].Rows {
		got = append(got, row.RunFinished)
	}
	if want := []bool{true, false}; !reflect.DeepEqual(got, want) {
		t.Errorf("RunFinished = %v, want %v", got, want)
	}
}

// 詳細の小さなタブ用: Flow を指定すると、そのフローの行（と題材ごとの結果の試行）だけを core が返す。
func TestBenchmarkResults_FlowFilterKeepsOnlyThatFlow(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.insertResultRun(t, resultRun{flows: []string{"ticket", "ticket-light"}, trials: []resultTrial{
		{flow: "ticket", caseID: "a", result: BenchmarkTrialPassed},
		{flow: "ticket-light", caseID: "a", result: BenchmarkTrialFailed},
	}})
	f.insertResultRun(t, resultRun{flows: []string{"ticket"}, trials: []resultTrial{{flow: "ticket", result: BenchmarkTrialPassed}}})

	r := f.results(t, BenchmarkResultsOptions{Flow: "ticket-light"})
	if row := onlyRow(t, r); row.Flow != "ticket-light" || row.RunID != "BM-1" || row.Passed != 0 || row.Trials != 1 {
		t.Errorf("row = %+v", row)
	}
	if r := f.results(t, BenchmarkResultsOptions{Flow: "none"}); len(r.Tables) != 0 {
		t.Errorf("unknown flow tables = %+v", r.Tables)
	}
	r = f.results(t, BenchmarkResultsOptions{Flow: "ticket", RunID: "BM-1"})
	if row := onlyRow(t, r); row.Flow != "ticket" || row.Trials != 1 {
		t.Errorf("row = %+v", row)
	}
	if len(r.Cases) != 1 || len(r.Cases[0].Trials) != 1 || r.Cases[0].Trials[0].Flow != "ticket" {
		t.Errorf("cases = %+v", r.Cases)
	}
}

func TestListBuiltinBenchmarkSets_NameVersionCasesRepeatsInNameOrder(t *testing.T) {
	t.Parallel()
	got, err := ListBuiltinBenchmarkSets()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "default" || got[1].Name != "full" {
		t.Fatalf("sets = %+v", got)
	}
	for _, s := range got {
		set, ok := BuiltinBenchmarkSets().BenchmarkSet(s.Name)
		if !ok || s.Version != set.Version || s.Cases != len(set.Cases) || s.Repeats != set.Repeats || s.Cases == 0 || s.Repeats == 0 {
			t.Errorf("summary %+v != set %q", s, set.Name)
		}
	}
}
