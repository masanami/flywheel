package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは `flywheel benchmark results`（docs/features/benchmark.md の「CLI（S1）」）を CLI の入口から検査する。
// 集計の規則は core の benchmark_results_test.go が検査する。ここは引数・テキストの表・--json の形を確かめる。
// 試行は回さず、ストアに行を直接用意する。

var benchmarkTestHash = "0123456789ab" + strings.Repeat("d", 52)

const benchmarkNoteText = "フローの記録に入らない費用（標準のフローの Codex のレビューなど）は含まない"

func insertBenchmarkRunRow(t *testing.T, ws string, id int, flows, set, version string) {
	t.Helper()
	at := localStamp(t, "2026-12-09", 12)
	coretest.Exec(t, ws, `INSERT INTO benchmark_run (id, flows, set_name, set_version, repeats, budget_usd, state, heartbeat_at, created_at)
		VALUES (?, ?, ?, ?, 1, 200000000, 'finished', ?, ?)`, id, flows, set, version, at, at)
}

// insertBenchmarkTrialRow は試行の行を入れる。result が空なら結果の無い行。
func insertBenchmarkTrialRow(t *testing.T, ws string, run, seq int, caseID, flow, result, reason string, costMicros, durationMS, rework int) {
	t.Helper()
	var res, why, cost, duration, count any
	if result != "" {
		res, cost, duration, count = result, costMicros, durationMS, rework
	}
	if reason != "" {
		why = reason
	}
	coretest.Exec(t, ws, `INSERT INTO benchmark_trial (benchmark_run_id, seq, case_id, repeat_no, flow, set_name, set_version, definition_source, definition_sha256,
		result, reason, cost_usd, duration_ms, rework_count, models, efforts)
		SELECT id, ?, ?, 1, ?, set_name, set_version, 'builtin', ?, ?, ?, ?, ?, ?, '{"implement":"model-x"}', '{"implement":"high"}' FROM benchmark_run WHERE id = ?`,
		seq, caseID, flow, benchmarkTestHash, res, why, cost, duration, count, run)
}

// benchmarkResultsWorkspace は 2 フローの実行 BM-1（default v1）と、組の版が違う実行 BM-2 を持つワークスペース。
// BM-1 の ticket は費用 1・2・3 USD、時間 1・2・3 秒、手戻り 1・2・3 回の 3 試行（2 通過）と、取り消した 1 試行。
// BM-1 の ticket-light は結果の無い 1 試行。
func benchmarkResultsWorkspace(t *testing.T) string {
	t.Helper()
	ws := initializedWorkspace(t)
	insertBenchmarkRunRow(t, ws, 1, `["ticket","ticket-light"]`, "default", "v1")
	insertBenchmarkTrialRow(t, ws, 1, 1, "case-a", "ticket", "passed", "", 1_000_000, 1000, 1)
	insertBenchmarkTrialRow(t, ws, 1, 2, "case-a", "ticket-light", "", "", 0, 0, 0)
	insertBenchmarkTrialRow(t, ws, 1, 3, "case-b", "ticket", "failed", "時間切れ\n2 行目", 2_000_000, 2000, 2)
	insertBenchmarkTrialRow(t, ws, 1, 4, "case-c", "ticket", "passed", "", 3_000_000, 3000, 3)
	insertBenchmarkTrialRow(t, ws, 1, 5, "case-d", "ticket", "cancelled", "手で止めた", 90_000_000, 90000, 9)
	insertBenchmarkRunRow(t, ws, 2, `["ticket"]`, "default", "v2")
	insertBenchmarkTrialRow(t, ws, 2, 1, "case-a", "ticket", "passed", "", 500_000, 4000, 0)
	return ws
}

func benchmarkResultsOutput(t *testing.T, ws string, args ...string) string {
	t.Helper()
	full := append(append([]string{"benchmark", "results"}, args...), "--workspace", ws)
	var stdout, stderr bytes.Buffer
	if code := run(full, strings.NewReader(""), &stdout, &stderr, defaultCommands()); code != 0 {
		t.Fatalf("%v: exit = %d, stderr = %s", full, code, stderr.String())
	}
	return stdout.String()
}

func benchmarkSlice(t *testing.T, v any) []any {
	t.Helper()
	s, ok := v.([]any)
	if !ok {
		t.Fatalf("not an array: %#v", v)
	}
	return s
}

// benchmarkTextRow は先頭の欄が一致する最初の行の欄を、空白で区切って返す。
func benchmarkTextRow(t *testing.T, text string, first ...string) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= len(first) && slices.Equal(fields[:len(first)], first) {
			return strings.Join(fields, " ")
		}
	}
	t.Fatalf("no line starting with %v in:\n%s", first, text)
	return ""
}

// AC-b2c94415・AC-7337ef3d・AC-9ddac6de・AC-d7728fad・AC-c2017cda: 表は実行 × フロー の 1 行に、通過した数 / 試行の数・
// 費用・時間・手戻りの回数（幅つき）と、条件・回した日を出す。
func TestBenchmarkResultsText_Table(t *testing.T) {
	t.Parallel()
	ws := benchmarkResultsWorkspace(t)
	text := benchmarkResultsOutput(t, ws)

	if got, want := benchmarkTextRow(t, text, "run", "flow"), "run flow passed cost_usd duration_seconds limit_rework_count models effort source hash date"; got != want {
		t.Errorf("header = %q, want %q", got, want)
	}
	for _, c := range []struct{ run, flow, want string }{
		{"BM-1", "ticket", "BM-1 ticket 2 / 3〔0〜3〕 2.0000〔1.0503〜2.9497〕 2〔1〜3〕 2.000〔1.050〜2.950〕 implement=model-x implement=high builtin 0123456789ab 2026-12-09"},
		// 試行が 0 件の行は 0 / 0 で、平均と幅を出さない。
		{"BM-1", "ticket-light", "BM-1 ticket-light 0 / 0 - - - - - builtin 0123456789ab 2026-12-09"},
		// 試行が 1 件の行には幅を出さない（AC-7da796e2）。
		{"BM-2", "ticket", "BM-2 ticket 1 / 1 0.5000 4 0.000 implement=model-x implement=high builtin 0123456789ab 2026-12-09"},
	} {
		if got := benchmarkTextRow(t, text, c.run, c.flow); got != c.want {
			t.Errorf("row = %q, want %q", got, c.want)
		}
	}
	if strings.Contains(text, "題材ごとの結果") {
		t.Errorf("case results are shown without a run:\n%s", text)
	}
}

// AC-65ec3eab: 組の版が違う成績は、別の表に出る。
func TestBenchmarkResults_SeparateTablesPerSetVersion(t *testing.T) {
	t.Parallel()
	ws := benchmarkResultsWorkspace(t)
	text := benchmarkResultsOutput(t, ws)
	v1 := strings.Index(text, "題材の組: default（版 v1）")
	v2 := strings.Index(text, "題材の組: default（版 v2）")
	if v1 < 0 || v2 < v1 {
		t.Fatalf("tables for v1 and v2 are missing or out of order:\n%s", text)
	}
	if first := text[v1:v2]; !strings.Contains(first, "BM-1") || strings.Contains(first, "BM-2") {
		t.Errorf("the v1 table = %q, want only BM-1", first)
	}

	tables := benchmarkSlice(t, runJSON(t, ws, "benchmark", "results")["tables"])
	var got []string
	for _, raw := range tables {
		table := asMap(t, raw)
		s := fmt.Sprintf("%v/%v:", table["set_name"], table["set_version"])
		for _, row := range benchmarkSlice(t, table["rows"]) {
			s += fmt.Sprintf(" %v/%v", asMap(t, row)["benchmark_run_id"], asMap(t, row)["flow"])
		}
		got = append(got, s)
	}
	if want := []string{"default/v1: BM-1/ticket BM-1/ticket-light", "default/v2: BM-2/ticket"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tables = %q, want %q", got, want)
	}
}

// --json の表の行の形と値（AC-b2c94415・AC-c2017cda・AC-d44f14f0・AC-d85bf8fe・AC-7da796e2）。
func TestBenchmarkResultsJSON_Row(t *testing.T) {
	t.Parallel()
	ws := benchmarkResultsWorkspace(t)
	out := runJSON(t, ws, "benchmark", "results")
	if got := benchmarkSlice(t, out["cases"]); len(got) != 0 {
		t.Errorf("cases without a run = %v, want []", got)
	}
	rows := benchmarkSlice(t, asMap(t, benchmarkSlice(t, out["tables"])[0])["rows"])
	row := asMap(t, rows[0])
	wantKeys := contractKeys("benchmark_run_id cost_usd cost_usd_per_passed definition_sha256 definition_source duration_seconds duration_seconds_per_passed efforts flow limit_rework_count models passed passed_range run_date run_finished trials")
	if got := keysOf(row); !reflect.DeepEqual(got, wantKeys) {
		t.Errorf("row keys = %v, want %v", sortedKeys(got), sortedKeys(wantKeys))
	}
	for key, want := range map[string]string{
		"passed":            `2`,
		"trials":            `3`,
		"passed_range":      `{"high":3,"low":0}`,
		"models":            `{"implement":["model-x"]}`,
		"efforts":           `{"implement":["high"]}`,
		"definition_source": `"builtin"`,
		"definition_sha256": `"` + benchmarkTestHash + `"`,
		"run_date":          `"2026-12-09"`,
		// 費用・時間は 1・2・3 の 3 試行（2 通過）なので、合計 6 ÷ 通過 2 = 3。
		"cost_usd_per_passed":         `3`,
		"duration_seconds_per_passed": `3`,
		"run_finished":                `true`,
	} {
		if got, _ := json.Marshal(row[key]); string(got) != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	for _, key := range []string{"cost_usd", "duration_seconds", "limit_rework_count"} {
		m := asMap(t, row[key])
		r := asMap(t, m["range"])
		if m["mean"] != 2.0 || fmt.Sprintf("%.2f %.2f", r["low"], r["high"]) != "1.05 2.95" {
			t.Errorf("%s = %v, want mean 2 with range 1.05..2.95", key, m)
		}
	}
	empty, _ := json.Marshal(rows[1])
	for _, want := range []string{
		`"passed":0`, `"trials":0`, `"passed_range":null`, `"cost_usd":{"mean":null,"missing_trials":0,"range":null}`,
		`"duration_seconds":{"mean":null,"missing_trials":0,"range":null}`, `"limit_rework_count":{"mean":null,"missing_trials":0,"range":null}`,
		`"models":{}`, `"efforts":{}`, `"cost_usd_per_passed":null`, `"duration_seconds_per_passed":null`, `"run_finished":true`,
	} {
		if !strings.Contains(string(empty), want) {
			t.Errorf("row without trials = %s, want %s in it", empty, want)
		}
	}
}

// 値の記録の無い試行がある指標は、テキストにも --json にも平均を出さず、記録の無い試行の数を示す。
func TestBenchmarkResults_MissingValuesAreShown(t *testing.T) {
	t.Parallel()
	ws := benchmarkResultsWorkspace(t)
	coretest.Exec(t, ws, `UPDATE benchmark_trial SET cost_usd = NULL WHERE benchmark_run_id = 1 AND case_id = 'case-b'`)
	want := "BM-1 ticket 2 / 3〔0〜3〕 -（記録なし 1 試行） 2〔1〜3〕 2.000〔1.050〜2.950〕 implement=model-x implement=high builtin 0123456789ab 2026-12-09"
	if got := benchmarkTextRow(t, benchmarkResultsOutput(t, ws), "BM-1", "ticket"); got != want {
		t.Errorf("row = %q, want %q", got, want)
	}
	row := asMap(t, benchmarkSlice(t, asMap(t, benchmarkSlice(t, runJSON(t, ws, "benchmark", "results", "BM-1")["tables"])[0])["rows"])[0])
	if got, _ := json.Marshal(row["cost_usd"]); string(got) != `{"mean":null,"missing_trials":1,"range":null}` {
		t.Errorf("cost_usd = %s", got)
	}
	// 費用だけが欠けた行でも、通過 1 試行あたりの費用と時間は両方 null。
	if row["cost_usd_per_passed"] != nil || row["duration_seconds_per_passed"] != nil {
		t.Errorf("per passed = cost %v, duration %v, want both null", row["cost_usd_per_passed"], row["duration_seconds_per_passed"])
	}
}

// AC-c3de9639・AC-341e27f1: results <識別> --json は題材 × 何回目 ごとに 1 行を出し、各行は結果を持つ。
func TestBenchmarkResultsJSON_CaseRows(t *testing.T) {
	t.Parallel()
	ws := benchmarkResultsWorkspace(t)
	out := runJSON(t, ws, "benchmark", "results", "BM-1")
	got, err := json.Marshal(out["cases"])
	if err != nil {
		t.Fatal(err)
	}
	none := func(flow string) string {
		return `"cost_usd":null,"duration_seconds":null,"flow":"` + flow + `","limit_rework_count":null`
	}
	want := `[` +
		`{"case_id":"case-a","repeat":1,"trials":[` +
		`{"cost_usd":1,"duration_seconds":1,"flow":"ticket","limit_rework_count":1,"reason":null,"result":"passed"},` +
		`{` + none("ticket-light") + `,"reason":null,"result":null}]},` +
		`{"case_id":"case-b","repeat":1,"trials":[{"cost_usd":2,"duration_seconds":2,"flow":"ticket","limit_rework_count":2,"reason":"時間切れ\n2 行目","result":"failed"}]},` +
		`{"case_id":"case-c","repeat":1,"trials":[{"cost_usd":3,"duration_seconds":3,"flow":"ticket","limit_rework_count":3,"reason":null,"result":"passed"}]},` +
		`{"case_id":"case-d","repeat":1,"trials":[{` + none("ticket") + `,"reason":"手で止めた","result":"cancelled"}]}` +
		`]`
	if string(got) != want {
		t.Errorf("cases =\n%s\nwant\n%s", got, want)
	}
	tables := benchmarkSlice(t, out["tables"])
	if len(tables) != 1 || len(benchmarkSlice(t, asMap(t, tables[0])["rows"])) != 2 {
		t.Errorf("tables = %v, want only the 2 rows of BM-1", tables)
	}
}

// 実行を指定したテキストは、成績の表の下に題材ごとの結果を出す。理由の改行は表を崩さない。
func TestBenchmarkResultsText_CaseRows(t *testing.T) {
	t.Parallel()
	ws := benchmarkResultsWorkspace(t)
	text := benchmarkResultsOutput(t, ws, "BM-1")
	_, cases, found := strings.Cut(text, "題材ごとの結果")
	if !found {
		t.Fatalf("no case results:\n%s", text)
	}
	for _, c := range []struct{ caseID, flow, want string }{
		{"case-a", "ticket", "case-a 1 ticket 通過 1.0000 1 1 -"},
		{"case-a", "ticket-light", "case-a 1 ticket-light - - - - -"},
		{"case-b", "ticket", `case-b 1 ticket 未通過 2.0000 2 2 時間切れ\n2 行目`},
		{"case-d", "ticket", "case-d 1 ticket 取り消し - - - 手で止めた"},
	} {
		if got := benchmarkTextRow(t, cases, c.caseID, "1", c.flow); got != c.want {
			t.Errorf("case row = %q, want %q", got, c.want)
		}
	}
}

// AC-9dc1de70: results の出力には、フローの記録に入らない費用は含まない旨の注記が付く（成績が無くても）。
func TestBenchmarkResults_CostNote(t *testing.T) {
	t.Parallel()
	for name, ws := range map[string]string{"with results": benchmarkResultsWorkspace(t), "no runs": initializedWorkspace(t)} {
		if text := benchmarkResultsOutput(t, ws); !strings.Contains(text, benchmarkNoteText) {
			t.Errorf("%s: text has no note:\n%s", name, text)
		}
		if got := runJSON(t, ws, "benchmark", "results")["note"]; got != benchmarkNoteText {
			t.Errorf("%s: note = %v, want %q", name, got, benchmarkNoteText)
		}
	}
	ws := benchmarkResultsWorkspace(t)
	if text := benchmarkResultsOutput(t, ws, "BM-1"); !strings.Contains(text, benchmarkNoteText) {
		t.Errorf("text of a run has no note:\n%s", text)
	}
}

// AC-36341af9: results の出力（テキストと --json）に、検定の言い方が含まれない。
func TestBenchmarkResults_NoSignificanceWording(t *testing.T) {
	t.Parallel()
	ws := benchmarkResultsWorkspace(t)
	empty := initializedWorkspace(t)
	var outputs []string
	for _, c := range []struct {
		ws   string
		args []string
	}{{ws, nil}, {ws, []string{"BM-1"}}, {ws, []string{"BM-2"}}, {ws, []string{"--set", "full"}}, {empty, nil}} {
		outputs = append(outputs, benchmarkResultsOutput(t, c.ws, c.args...),
			benchmarkResultsOutput(t, c.ws, append(slices.Clone(c.args), "--json")...))
	}
	var help, stderr bytes.Buffer
	if code := run([]string{"benchmark", "results", "--help"}, strings.NewReader(""), &help, &stderr, defaultCommands()); code != 0 {
		t.Fatalf("--help: exit = %d, stderr = %s", code, stderr.String())
	}
	outputs = append(outputs, help.String())
	for _, out := range outputs {
		for _, word := range []string{"有意", "検定", "差があるとは言えない"} {
			if strings.Contains(out, word) {
				t.Errorf("output contains %q:\n%s", word, out)
			}
		}
	}
}

func TestBenchmarkResults_SetFilterAndArguments(t *testing.T) {
	t.Parallel()
	ws := benchmarkResultsWorkspace(t)
	insertBenchmarkRunRow(t, ws, 3, `["ticket"]`, "full", "v1")
	for set, want := range map[string]int{"default": 2, "full": 1} {
		tables := benchmarkSlice(t, runJSON(t, ws, "benchmark", "results", "--set", set)["tables"])
		if len(tables) != want {
			t.Errorf("--set %s: %d tables, want %d", set, len(tables), want)
		}
		for _, table := range tables {
			if got := asMap(t, table)["set_name"]; got != set {
				t.Errorf("--set %s: a table of %v", set, got)
			}
		}
	}
	for _, c := range []struct {
		args []string
		exit int
		code ErrorCode
	}{
		{[]string{"--set", "small"}, 2, CodeUsageError},
		{[]string{"--set", ""}, 2, CodeUsageError},
		{[]string{"BM-1", "BM-2"}, 2, CodeUsageError},
		{[]string{"BM-9"}, 1, CodeNotFound},
		{[]string{""}, 1, CodeNotFound},
	} {
		full := append(append([]string{"benchmark", "results"}, c.args...), "--workspace", ws)
		var stdout, stderr bytes.Buffer
		if code := run(full, strings.NewReader(""), &stdout, &stderr, defaultCommands()); code != c.exit || !strings.Contains(stderr.String(), string(c.code)) {
			t.Errorf("%q: exit = %d, stderr = %q, want %d %s", c.args, code, stderr.String(), c.exit, c.code)
		}
	}
}

// AC-3700f9bf: 委譲の子の目印のある環境（値が空でも）からは、何も出さずに 0 でない終了コードで終わる。
func TestBenchmarkResults_RefusedFromADelegatedChild(t *testing.T) {
	ws := benchmarkResultsWorkspace(t)
	for _, mark := range []string{"R-1", ""} {
		for _, args := range [][]string{
			{"benchmark", "results", "--workspace", ws},
			{"benchmark", "results", "BM-1", "--json", "--workspace", ws},
		} {
			t.Setenv(core.DelegatedRunEnvVar, mark)
			var stdout, stderr bytes.Buffer
			code := run(args, strings.NewReader(""), &stdout, &stderr, defaultCommands())
			if code == 0 || stdout.Len() != 0 || !strings.Contains(stderr.String(), string(CodeVerificationRejected)) {
				t.Errorf("mark %q %v: exit = %d, stdout = %q, stderr = %q", mark, args, code, stdout.String(), stderr.String())
			}
		}
	}
}
