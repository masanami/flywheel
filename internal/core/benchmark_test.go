package core

// docs/features/benchmark.md の、ベンチマークの実行を作る・読む規則。実ストアで確かめる。
// 差し替えるのは、題材の組を引く口と、フローの定義の確かめ（flow check の起動）の口だけ。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

type testBenchmarkSets map[string]BenchmarkSet

func (s testBenchmarkSets) BenchmarkSet(name string) (BenchmarkSet, bool) {
	set, ok := s[name]
	return set, ok
}

func smallBenchmarkSets() testBenchmarkSets {
	return testBenchmarkSets{
		"default": {Name: "default", Version: "test-1", Repeats: 1, Cases: []BenchmarkCase{{ID: "case-a"}, {ID: "case-b"}}},
		"full":    {Name: "full", Version: "test-2", Repeats: 2, Cases: []BenchmarkCase{{ID: "case-a"}, {ID: "case-b"}}},
	}
}

// fakeFlowCheck は flow check の起動の差し替え。--workspace の下にその名前の定義があれば読み、無ければシステムの表を引く。
// ワークスペースの定義は 1 行目が「inputs: a,b,c」で、BROKEN を含めば検査を通らない。ハッシュは定義と prompts/p.md の中身から作る。
// 本物と同じく、primary_engine が codex の --workspace に ticket.yaml が無ければ、ticket は ticket-codex として探す。
type fakeFlowCheck struct {
	budgetUSD float64 // 定義の limits.budget_usd として返す額
	builtin   map[string][]string
	// after は 1 回の確かめの後に呼ぶ（確かめの間に定義やストアが変わる並びを作る）。
	after func(workspace, name string)
}

var taskFlowInputs = []string{"issue", "worktree", "task_file", "task_id", "uses_integration"}

func newFakeFlowCheck() *fakeFlowCheck {
	return &fakeFlowCheck{builtin: map[string][]string{
		"ticket":       taskFlowInputs,
		"ticket-light": taskFlowInputs,
		"reflect":      {"artifact_ref", "challenge_id", "challenge_issue"},
		"spec-draft":   {"draft_file", "brief_file", "brief_dir", "repo_dir"},
		"no-task-file": {"worktree", "task_id"},
		"no-task-id":   {"worktree", "task_file"},
		"no-worktree":  {"task_file", "task_id"},
	}}
}

func hashOf(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (f *fakeFlowCheck) CheckFlow(_ context.Context, in ContractLaunchInput) (FlowCheckOutput, error) {
	// <exe> flow check --workspace <ws> --json <name>
	workspace, name := in.Command[4], in.Command[6]
	if f.after != nil {
		defer f.after(workspace, name)
	}
	d := FlowCheckDefinition{Name: name, Source: FlowDefinitionSourceBuiltin, Kind: "builtin", BudgetUSD: f.budgetUSD}
	path := filepath.Join(workspace, ".flywheel", "flows", name+".yaml")
	data, err := os.ReadFile(path)
	if err != nil && name == "ticket" {
		if decl, derr := LoadAgentDeclaration(workspace); derr == nil && decl.Engine() == "codex" {
			path = filepath.Join(workspace, ".flywheel", "flows", "ticket-codex.yaml")
			data, err = os.ReadFile(path)
		}
	}
	inputs, builtin := f.builtin[name]
	switch {
	case err == nil && strings.Contains(string(data), "BROKEN"):
		d.Source, d.Kind, d.Path = FlowDefinitionSourceWorkspace, "new", path
		d.Problems = []FlowCheckProblem{{File: path, Line: 3, Message: "unknown key BROKEN"}}
	case err == nil:
		d.Source, d.Kind, d.Path = FlowDefinitionSourceWorkspace, "new", path
		prompt, _ := os.ReadFile(filepath.Join(workspace, ".flywheel", "flows", "prompts", "p.md"))
		first, _, _ := strings.Cut(string(data), "\n")
		d.Inputs = strings.Split(strings.TrimPrefix(first, "inputs: "), ",")
		d.OK, d.SHA256 = true, hashOf(data, prompt)
	case builtin:
		d.OK, d.SHA256, d.Inputs = true, hashOf([]byte("builtin "+name)), inputs
	default:
		d.Problems = []FlowCheckProblem{{Message: "no such flow " + name}}
	}
	return FlowCheckOutput{Result: RunResultSucceeded, Definitions: []FlowCheckDefinition{d}}, nil
}

type benchmarkFixture struct {
	s     *Store
	ws    string
	flows *fakeFlowCheck
	now   time.Time
}

func newBenchmarkFixture(t *testing.T) *benchmarkFixture {
	t.Helper()
	s, ws := newWorkspaceStore(t)
	f := &benchmarkFixture{s: s, ws: ws, flows: newFakeFlowCheck(), now: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)}
	s.now = func() time.Time { return f.now }
	s.SetFlowExecutable("/opt/flywheel")
	return f
}

func (f *benchmarkFixture) create(set string, flows ...string) (*BenchmarkRun, error) {
	return f.s.CreateBenchmarkRun(context.Background(), smallBenchmarkSets(), f.flows,
		CreateBenchmarkRunInput{Flows: flows, SetName: set, BudgetUSD: 200})
}

func (f *benchmarkFixture) mustCreate(t *testing.T, set string, flows ...string) *BenchmarkRun {
	t.Helper()
	r, err := f.create(set, flows...)
	if err != nil {
		t.Fatalf("CreateBenchmarkRun: %v", err)
	}
	return r
}

func (f *benchmarkFixture) writeFlowFile(t *testing.T, rel, body string) {
	t.Helper()
	p := filepath.Join(f.ws, ".flywheel", "flows", rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *benchmarkFixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(q, args...)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// assertNothingCreated は、ベンチマークの実行・試行の行も、評価の場所のディレクトリも残っていないことを確かめる。
func (f *benchmarkFixture) assertNothingCreated(t *testing.T) {
	t.Helper()
	for _, table := range []string{"benchmark_run", "benchmark_trial"} {
		if n := countRows(t, f.s, `SELECT COUNT(*) FROM `+table); n != 0 {
			t.Errorf("%s has %d rows, want 0", table, n)
		}
	}
	entries, err := os.ReadDir(filepath.Join(f.ws, ".flywheel", "benchmark"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range entries {
		t.Errorf("left in .flywheel/benchmark: %s", e.Name())
	}
}

func trialKeys(trials []BenchmarkTrial, flow string) []string {
	var out []string
	for _, tr := range trials {
		if flow == "" || tr.Flow == flow {
			key := tr.CaseID + "#" + string(rune('0'+tr.Repeat))
			if flow == "" {
				key += ":" + tr.Flow
			}
			out = append(out, key)
		}
	}
	return out
}

// AC-fa7a9ad3: 2 つ以上のフローを選ぶと、どのフローにも同じ題材の並びを回す。
func TestBenchmarkRun_EveryFlowGetsTheSameCases(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	r := f.mustCreate(t, "full", "ticket", "ticket-light")
	want := []string{"case-a#1", "case-a#2", "case-b#1", "case-b#2"}
	for _, flow := range []string{"ticket", "ticket-light"} {
		if got := trialKeys(r.Trials, flow); !slices.Equal(got, want) {
			t.Errorf("%s: cases = %v, want %v", flow, got, want)
		}
	}
	if len(r.Trials) != 8 {
		t.Errorf("trials = %d, want 8 (2 flows x 2 cases x 2 repeats)", len(r.Trials))
	}
}

// AC-1dd3f04b: 試行は題材 × 何回目 ごとに、選んだフローを選んだ順に並べる。
func TestBenchmarkRun_TrialsAreOrderedByCaseThenRepeatThenFlow(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	// 名前の順と逆に選び、選んだ順が使われることを確かめる。
	r := f.mustCreate(t, "full", "ticket-light", "ticket")
	want := []string{
		"case-a#1:ticket-light", "case-a#1:ticket", "case-a#2:ticket-light", "case-a#2:ticket",
		"case-b#1:ticket-light", "case-b#1:ticket", "case-b#2:ticket-light", "case-b#2:ticket",
	}
	if got := trialKeys(r.Trials, ""); !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	for i, tr := range r.Trials {
		if tr.Seq != i+1 {
			t.Errorf("trials[%d].Seq = %d, want %d", i, tr.Seq, i+1)
		}
	}
}

// 作った実行は、選んだフロー・題材の組と版・回数・費用の上限を持つ「実行中」で、試行はまだ結果を持たない。
func TestBenchmarkRun_RecordsWhatWasChosen(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	created := f.mustCreate(t, "full", "ticket", "ticket-light")
	got, err := f.s.GetBenchmarkRun(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, created) {
		t.Errorf("Get = %+v, want what Create returned %+v", got, created)
	}
	if got.ID != "BM-1" || !slices.Equal(got.Flows, []string{"ticket", "ticket-light"}) || got.SetName != "full" || got.SetVersion != "test-2" ||
		got.Repeats != 2 || got.BudgetUSD != 200 || got.SpentUSD != 0 || got.State != BenchmarkStateRunning || got.StopReason != "" ||
		!got.CreatedAt.Equal(f.now) || !got.HeartbeatAt.Equal(f.now) {
		t.Errorf("run = %+v", got)
	}
	tr := got.Trials[0]
	if tr.SetName != "full" || tr.SetVersion != "test-2" || tr.Repeat != 1 || tr.Flow != "ticket" ||
		tr.DefinitionSource != FlowDefinitionSourceBuiltin || tr.DefinitionSHA256 != hashOf([]byte("builtin ticket")) ||
		tr.Result != "" || tr.CostUSD != nil || tr.DurationMS != nil || tr.ReworkCount != nil || tr.BudgetNarrowed || len(tr.Steps) != 0 {
		t.Errorf("trial = %+v", tr)
	}
	list, err := f.s.ListBenchmarkRuns(context.Background())
	if err != nil || len(list) != 1 || list[0].ID != "BM-1" || list[0].State != BenchmarkStateRunning {
		t.Errorf("List = %+v, %v", list, err)
	}
}

func TestBenchmarkRun_GetOfAnUnknownIDIsNotFound(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	for _, id := range []string{"BM-1", "BM-0", "BM-x", "1", "C-1", ""} {
		if _, err := f.s.GetBenchmarkRun(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: err = %v, want ErrNotFound", id, err)
		}
	}
}

// AC-2f4dc8ce: 作った後にワークスペースの定義を書き換えても、試行の記録の定義のハッシュは始めた時点の値のまま。
// 評価の場所の写し（定義の YAML・指示文）も始めた時点の中身のまま。
func TestBenchmarkRun_DefinitionHashAndCopyStayAfterTheWorkspaceDefinitionChanges(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	const yaml = "inputs: task_file,task_id,worktree\n# first\n"
	f.writeFlowFile(t, "mine.yaml", yaml)
	f.writeFlowFile(t, "prompts/p.md", "first prompt\n")
	want := hashOf([]byte(yaml), []byte("first prompt\n"))
	r := f.mustCreate(t, "default", "mine", "ticket")

	f.writeFlowFile(t, "mine.yaml", "inputs: task_file,task_id,worktree\n# second\n")
	f.writeFlowFile(t, "prompts/p.md", "second prompt\n")

	got, err := f.s.GetBenchmarkRun(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range got.Trials {
		wantSource, wantHash := FlowDefinitionSourceWorkspace, want
		if tr.Flow == "ticket" {
			wantSource, wantHash = FlowDefinitionSourceBuiltin, hashOf([]byte("builtin ticket"))
		}
		if tr.DefinitionSource != wantSource || tr.DefinitionSHA256 != wantHash {
			t.Errorf("%s %s: definition = %s %s, want %s %s", tr.CaseID, tr.Flow, tr.DefinitionSource, tr.DefinitionSHA256, wantSource, wantHash)
		}
	}
	place, err := f.s.BenchmarkWorkspace(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(f.ws, ".flywheel", "benchmark", "BM-1"); place != want {
		t.Errorf("BenchmarkWorkspace = %s, want %s", place, want)
	}
	for rel, body := range map[string]string{"mine.yaml": yaml, "prompts/p.md": "first prompt\n"} {
		data, err := os.ReadFile(filepath.Join(place, ".flywheel", "flows", rel))
		if err != nil || string(data) != body {
			t.Errorf("copy of %s = %q, %v; want %q", rel, data, err, body)
		}
	}
}

// 評価の場所には、定義の解決に使うエージェントの宣言（primary_engine）も写す。システムだけを選べば定義は写さない。
func TestBenchmarkRun_CopiesTheAgentDeclarationAndOnlyWorkspaceDefinitions(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	decl := []byte(`{"primary_engine":"claude"}`)
	if err := os.WriteFile(filepath.Join(f.ws, ".flywheel", "agent.json"), decl, 0o644); err != nil {
		t.Fatal(err)
	}
	f.writeFlowFile(t, "unselected.yaml", "inputs: task_file,task_id,worktree\n")
	r := f.mustCreate(t, "default", "ticket")
	place, err := f.s.BenchmarkWorkspace(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(place, ".flywheel", "agent.json")); err != nil || string(data) != string(decl) {
		t.Errorf("agent.json copy = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(place, ".flywheel", "flows", "unselected.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an unselected definition was copied: %v", err)
	}
}

// Codex のワークスペースでは、選んだ名前（ticket）と定義のファイル名（ticket-codex.yaml）が違う。確かめが解決したファイルを写す。
func TestBenchmarkRun_CopiesTheDefinitionFileTheCheckResolvedInACodexWorkspace(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	if err := os.WriteFile(filepath.Join(f.ws, ".flywheel", "agent.json"), []byte(`{"primary_engine":"codex"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const yaml = "inputs: task_file,task_id,worktree\n# codex\n"
	f.writeFlowFile(t, "ticket-codex.yaml", yaml)
	r := f.mustCreate(t, "default", "ticket")
	for _, tr := range r.Trials {
		if tr.Flow != "ticket" || tr.DefinitionSource != FlowDefinitionSourceWorkspace || tr.DefinitionSHA256 != hashOf([]byte(yaml), nil) {
			t.Errorf("trial = %s %s %s", tr.Flow, tr.DefinitionSource, tr.DefinitionSHA256)
		}
	}
	place, err := f.s.BenchmarkWorkspace(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(place, ".flywheel", "flows", "ticket-codex.yaml")); err != nil || string(data) != yaml {
		t.Errorf("copy of ticket-codex.yaml = %q, %v", data, err)
	}
}

// 確かめの後に定義のファイルが消えたら、写しを飛ばして先へ進まず、そのファイルを示して作らない。
func TestBenchmarkRun_NotCreatedWhenTheCheckedDefinitionFileIsGone(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.writeFlowFile(t, "mine.yaml", "inputs: task_file,task_id,worktree\n")
	path := filepath.Join(f.ws, ".flywheel", "flows", "mine.yaml")
	f.flows.after = func(workspace, _ string) {
		if workspace == f.ws {
			if err := os.Remove(path); err != nil {
				t.Error(err)
			}
		}
	}
	_, err := f.create("default", "mine")
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), path) {
		t.Fatalf("err = %v, want ErrValidation naming %s", err, path)
	}
	f.assertNothingCreated(t)
}

// .flywheel/benchmark/ は Git で追跡しない。.gitignore があって行が無ければ足し、ファイルが無ければ作らない（flow/ と同じ）。
func TestBenchmarkRun_AddsTheBenchmarkDirectoryToAnExistingGitignore(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	writeIgnore(t, f.ws, "mine\n")
	f.mustCreate(t, "default", "ticket")
	if got := readIgnore(t, f.ws); got != "mine\nbenchmark/\n" {
		t.Errorf(".gitignore = %q", got)
	}
	f.exec(t, `UPDATE benchmark_run SET state = 'finished'`)
	f.mustCreate(t, "default", "ticket")
	if got := readIgnore(t, f.ws); got != "mine\nbenchmark/\n" {
		t.Errorf(".gitignore after the second run = %q", got)
	}
}

func TestBenchmarkRun_DoesNotCreateAGitignore(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	if err := os.Remove(gitignorePath(f.ws)); err != nil {
		t.Fatal(err)
	}
	f.mustCreate(t, "default", "ticket")
	if _, err := os.Stat(gitignorePath(f.ws)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat .gitignore: %v, want not exist", err)
	}
}

// 確かめと写しの間に定義が変わったら、確かめていない中身で作らない。
func TestBenchmarkRun_NotCreatedWhenTheDefinitionChangesDuringTheCheck(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.writeFlowFile(t, "mine.yaml", "inputs: task_file,task_id,worktree\n# first\n")
	f.flows.after = func(workspace, _ string) {
		if workspace == f.ws {
			f.writeFlowFile(t, "mine.yaml", "inputs: task_file,task_id,worktree\n# second\n")
		}
	}
	_, err := f.create("default", "mine")
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "mine") {
		t.Fatalf("err = %v, want ErrValidation naming the flow", err)
	}
	f.assertNothingCreated(t)
}

// AC-dea50fb1: 入力に task_file・task_id・worktree を宣言していないフローを選ぶと、理由を示して作らない。
func TestBenchmarkRun_RejectsAFlowWithoutTheTaskInputs(t *testing.T) {
	t.Parallel()
	for flow, missing := range map[string]string{
		"reflect":      "task_file, task_id, worktree",
		"spec-draft":   "task_file, task_id, worktree",
		"no-task-file": "task_file",
		"no-task-id":   "task_id",
		"no-worktree":  "worktree",
	} {
		t.Run(flow, func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkFixture(t)
			// 選べるフローと一緒に選んでも作らない。
			_, err := f.create("default", "ticket", flow)
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			if !strings.Contains(err.Error(), `"`+flow+`"`) || !strings.Contains(err.Error(), "does not declare the inputs "+missing) {
				t.Errorf("err = %q, want the flow %q and the missing inputs %q", err, flow, missing)
			}
			f.assertNothingCreated(t)
		})
	}
}

// 検査を通らない定義を 1 つでも選ぶと、flow check と同じ理由（ファイルと場所）を示して作らない。
func TestBenchmarkRun_RejectsADefinitionThatFailsTheCheck(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.writeFlowFile(t, "broken.yaml", "inputs: task_file,task_id,worktree\n\nBROKEN: 1\n")
	_, err := f.create("default", "ticket", "broken", "nowhere")
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
	path := filepath.Join(f.ws, ".flywheel", "flows", "broken.yaml")
	for _, want := range []string{path + ":3: unknown key BROKEN", "no such flow nowhere"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", err, want)
		}
	}
	f.assertNothingCreated(t)
}

type unavailableFlowCheck struct{}

func (unavailableFlowCheck) CheckFlow(context.Context, ContractLaunchInput) (FlowCheckOutput, error) {
	return FlowCheckOutput{Result: RunResultErrored, ErrorSummary: "the plugin was not found"}, nil
}

func TestBenchmarkRun_NotCreatedWhenTheCheckCannotRun(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	_, err := f.s.CreateBenchmarkRun(context.Background(), smallBenchmarkSets(), unavailableFlowCheck{},
		CreateBenchmarkRunInput{Flows: []string{"ticket"}, SetName: "default", BudgetUSD: 1})
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "the plugin was not found") {
		t.Fatalf("err = %v, want ErrValidation with the reason", err)
	}
	f.assertNothingCreated(t)
}

// 費用の上限は正の数が必須で、既定の値を置かない。
func TestBenchmarkRun_RejectsABudgetThatIsNotPositive(t *testing.T) {
	t.Parallel()
	for name, budget := range map[string]float64{
		"unset": 0, "negative": -1, "NaN": math.NaN(), "infinite": math.Inf(1), "below one micro USD": 1e-9, "too large": 1e300,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkFixture(t)
			_, err := f.s.CreateBenchmarkRun(context.Background(), smallBenchmarkSets(), f.flows,
				CreateBenchmarkRunInput{Flows: []string{"ticket"}, SetName: "default", BudgetUSD: budget})
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			f.assertNothingCreated(t)
		})
	}
}

func TestBenchmarkRun_RejectsBadFlowNamesAndSets(t *testing.T) {
	t.Parallel()
	broken := testBenchmarkSets{
		"empty":     {Name: "empty", Version: "1", Repeats: 1},
		"no-repeat": {Name: "no-repeat", Version: "1", Cases: []BenchmarkCase{{ID: "a"}}},
		"twice":     {Name: "twice", Version: "1", Repeats: 1, Cases: []BenchmarkCase{{ID: "a"}, {ID: "a"}}},
		"default":   smallBenchmarkSets()["default"],
	}
	for name, in := range map[string]CreateBenchmarkRunInput{
		"no flows":        {SetName: "default"},
		"same flow twice": {Flows: []string{"ticket", "ticket"}, SetName: "default"},
		"a path":          {Flows: []string{"../ticket"}, SetName: "default"},
		"empty name":      {Flows: []string{""}, SetName: "default"},
		"unknown set":     {Flows: []string{"ticket"}, SetName: "huge"},
		"set of no cases": {Flows: []string{"ticket"}, SetName: "empty"},
		"set of 0 rounds": {Flows: []string{"ticket"}, SetName: "no-repeat"},
		"duplicate cases": {Flows: []string{"ticket"}, SetName: "twice"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkFixture(t)
			in.BudgetUSD = 1
			if _, err := f.s.CreateBenchmarkRun(context.Background(), broken, f.flows, in); !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			f.assertNothingCreated(t)
		})
	}
}

// 「実行中」か「サイクル待ち」の実行があるときは、新しく作らない。
func TestBenchmarkRun_NotCreatedWhileAnotherOneIsRunningOrWaiting(t *testing.T) {
	t.Parallel()
	for _, state := range []BenchmarkState{BenchmarkStateRunning, BenchmarkStateWaitingCycle} {
		t.Run(string(state), func(t *testing.T) {
			t.Parallel()
			f := newBenchmarkFixture(t)
			first := f.mustCreate(t, "default", "ticket")
			f.exec(t, `UPDATE benchmark_run SET state = ?`, string(state))
			f.now = f.now.Add(defaultLockStaleAfter) // 回収の時間ちょうどは、まだ生きている
			_, err := f.create("default", "ticket")
			if !errors.Is(err, ErrBenchmarkSlotTaken) || !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), first.ID) {
				t.Fatalf("err = %v, want ErrBenchmarkSlotTaken naming %s", err, first.ID)
			}
			if n := countRows(t, f.s, `SELECT COUNT(*) FROM benchmark_run`); n != 1 {
				t.Errorf("benchmark runs = %d, want 1", n)
			}
			entries, err := os.ReadDir(filepath.Join(f.ws, ".flywheel", "benchmark"))
			if err != nil || len(entries) != 1 {
				t.Errorf(".flywheel/benchmark = %v, %v; want only the first run's place", entries, err)
			}
		})
	}
}

// 確かめの間に別の実行ができたら、書き込みの中の確かめで断る。
func TestBenchmarkRun_SlotIsCheckedAgainWhenWriting(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	done := false
	f.flows.after = func(string, string) {
		if done {
			return
		}
		done = true
		f.exec(t, `INSERT INTO benchmark_run (flows, set_name, set_version, repeats, budget_usd, state, heartbeat_at, created_at)
			VALUES ('["ticket"]', 'default', 'test-1', 1, 1, 'running', ?, ?)`, formatTimestamp(f.now), formatTimestamp(f.now))
	}
	if _, err := f.create("default", "ticket"); !errors.Is(err, ErrBenchmarkSlotTaken) {
		t.Fatalf("err = %v, want ErrBenchmarkSlotTaken", err)
	}
	if n := countRows(t, f.s, `SELECT COUNT(*) FROM benchmark_run`); n != 1 {
		t.Errorf("benchmark runs = %d, want 1", n)
	}
	if entries, _ := os.ReadDir(filepath.Join(f.ws, ".flywheel", "benchmark")); len(entries) != 0 {
		t.Errorf(".flywheel/benchmark = %v, want empty", entries)
	}
}

// 「止めてある」「中断」「終わった」の実行は枠を占めない。
func TestBenchmarkRun_CreatedWhenTheOthersAreStoppedInterruptedOrFinished(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	f.mustCreate(t, "default", "ticket")
	f.exec(t, `UPDATE benchmark_run SET state = 'stopped', stop_reason = 'manual' WHERE id = 1`)
	f.mustCreate(t, "default", "ticket")
	f.exec(t, `UPDATE benchmark_run SET state = 'finished' WHERE id = 2`)
	f.mustCreate(t, "default", "ticket")
	f.now = f.now.Add(defaultLockStaleAfter + time.Millisecond) // 3 つ目は heartbeat が古くなり「中断」
	fourth := f.mustCreate(t, "default", "ticket")
	if fourth.ID != "BM-4" {
		t.Errorf("ID = %s, want BM-4", fourth.ID)
	}
	list, err := f.s.ListBenchmarkRuns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var states []BenchmarkState
	for _, r := range list {
		states = append(states, r.State)
	}
	want := []BenchmarkState{BenchmarkStateStopped, BenchmarkStateFinished, BenchmarkStateInterrupted, BenchmarkStateRunning}
	if !slices.Equal(states, want) {
		t.Errorf("states = %v, want %v", states, want)
	}
	if list[0].StopReason != BenchmarkStopManual {
		t.Errorf("stop reason = %q, want %q", list[0].StopReason, BenchmarkStopManual)
	}
}

// 「実行中」「サイクル待ち」で heartbeat が回収の時間（周の排他と同じ値）より古いものは「中断」と読む。行は書き換えない。
func TestBenchmarkRun_StaleHeartbeatReadsAsInterrupted(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		stored     BenchmarkState
		staleAfter time.Duration // 0 なら既定
		age        time.Duration
		want       BenchmarkState
	}{
		{BenchmarkStateRunning, 0, defaultLockStaleAfter, BenchmarkStateRunning},
		{BenchmarkStateRunning, 0, defaultLockStaleAfter + time.Millisecond, BenchmarkStateInterrupted},
		{BenchmarkStateWaitingCycle, 0, defaultLockStaleAfter, BenchmarkStateWaitingCycle},
		{BenchmarkStateWaitingCycle, 0, defaultLockStaleAfter + time.Millisecond, BenchmarkStateInterrupted},
		{BenchmarkStateRunning, time.Minute, time.Minute + time.Millisecond, BenchmarkStateInterrupted},
		{BenchmarkStateRunning, time.Hour, defaultLockStaleAfter + time.Millisecond, BenchmarkStateRunning},
		{BenchmarkStateStopped, 0, 24 * time.Hour, BenchmarkStateStopped},
		{BenchmarkStateFinished, 0, 24 * time.Hour, BenchmarkStateFinished},
	} {
		f := newBenchmarkFixture(t)
		f.s.lockStaleAfter = tc.staleAfter
		r := f.mustCreate(t, "default", "ticket")
		f.exec(t, `UPDATE benchmark_run SET state = ?`, string(tc.stored))
		f.now = f.now.Add(tc.age)
		got, err := f.s.GetBenchmarkRun(context.Background(), r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != tc.want {
			t.Errorf("stored %s, age %s, stale after %s: state = %s, want %s", tc.stored, tc.age, tc.staleAfter, got.State, tc.want)
		}
		if n := countRows(t, f.s, `SELECT COUNT(*) FROM benchmark_run WHERE state = ?`, string(tc.stored)); n != 1 {
			t.Errorf("stored %s: reading changed the row", tc.stored)
		}
	}
}

// 作っても、課題・タスク・run・承認・保留・作業ログの行は増えない。
func TestBenchmarkRun_CreatingLeavesTheOperationalTablesAlone(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	coretest.FillAllTables(t, f.ws)
	f.exec(t, `DELETE FROM benchmark_trial_step`)
	f.exec(t, `DELETE FROM benchmark_trial`)
	f.exec(t, `DELETE FROM benchmark_run`)
	tables := []string{"challenge", "task", "run", "approval", "hold", "activity", "occurrence", "contract_run", "contract_run_step", "cycle", "lock"}
	before := coretest.DumpTables(t, f.ws, tables...)
	f.mustCreate(t, "default", "ticket")
	if after := coretest.DumpTables(t, f.ws, tables...); after != before {
		t.Errorf("operational tables changed:\n%s\nwant\n%s", after, before)
	}
}

// AC-0648d7ce: 書き出しと再構築で、ベンチマークの実行と試行の記録（ステップの記録を含む）がそのまま戻る。
func TestBenchmarkRun_ExportAndImportRestoreRunsTrialsAndSteps(t *testing.T) {
	t.Parallel()
	f := newBenchmarkFixture(t)
	r := f.mustCreate(t, "full", "ticket", "ticket-light")
	at := formatTimestamp(f.now)
	f.exec(t, `UPDATE benchmark_run SET state = 'stopped', stop_reason = 'budget', spent_usd = 12345678`)
	f.exec(t, `UPDATE benchmark_trial SET result = 'failed', reason = '時間切れ "q"', cost_usd = 2500000, duration_ms = 90000, rework_count = 2,
		budget_narrowed = 1, models = '{"implement":"m1"}', efforts = '{"implement":"high"}', plugin_version = '4.9.0', flywheel_version = 'abc123',
		started_at = ?, ended_at = ? WHERE seq = 1`, at, at)
	f.exec(t, `INSERT INTO benchmark_trial_step (benchmark_trial_id, seq, step, kind, attempt, state, outcome, started_at, ended_at, cost_usd, cost_unknown,
		model, models_used, effort, findings_count, engine, provider_usage, cost_estimated)
		VALUES (1, 1, 'implement', 'llm', 1, 'finished', 'pass', ?, ?, 2500000, 1, 'm1', '["m1","m2"]', 'high', 3, 'codex', '{"in":1}', 1)`, at, at)
	want, err := f.s.GetBenchmarkRun(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 読んだ値が書いた値であることを先に確かめる（読み落とした欄があると、往復の比較が素通りする）。
	outcome, model, effort, findings, cost, rework, duration := "pass", "m1", "high", 3, 2.5, 2, int64(90000)
	first := want.Trials[0]
	wantStep := ContractStep{Engine: "codex", ProviderUsage: `{"in":1}`, CostEstimated: true, Seq: 1, Step: "implement", Kind: "llm", Attempt: 1,
		State: "finished", Outcome: &outcome, StartedAt: at, EndedAt: &at, CostUSD: &cost, CostUnknown: true, Model: &model,
		ModelsUsed: []string{"m1", "m2"}, Effort: &effort, FindingsCount: &findings}
	if len(first.Steps) != 1 || !reflect.DeepEqual(first.Steps[0], wantStep) {
		t.Errorf("steps = %+v, want %+v", first.Steps, wantStep)
	}
	if first.Result != BenchmarkTrialFailed || first.Reason != `時間切れ "q"` || !reflect.DeepEqual(first.CostUSD, &cost) ||
		!reflect.DeepEqual(first.DurationMS, &duration) || !reflect.DeepEqual(first.ReworkCount, &rework) || !first.BudgetNarrowed ||
		first.Models["implement"] != "m1" || first.Efforts["implement"] != "high" || first.PluginVersion != "4.9.0" || first.FlywheelVersion != "abc123" ||
		first.StartedAt == nil || !first.StartedAt.Equal(f.now) || first.EndedAt == nil || !first.EndedAt.Equal(f.now) {
		t.Errorf("trial = %+v", first)
	}
	if want.SpentUSD != 12.345678 || want.StopReason != BenchmarkStopBudget {
		t.Errorf("run = %+v", want)
	}

	data := mustExport(t, f.s)
	dst, _ := newWorkspaceStore(t)
	dst.now = f.s.now
	if _, err := dst.Import(context.Background(), data); err != nil {
		t.Fatalf("Import: %v", err)
	}
	got, err := dst.GetBenchmarkRun(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after import = %+v\nwant %+v", got, want)
	}
	if string(mustExport(t, dst)) != string(data) {
		t.Error("the export of the imported store differs from the original export")
	}
}

// ベンチマークの表が無い版 67 の書き出しは、ベンチマークの実行が無い状態として読み込める。版 68 の書き出しに表が欠けていれば断る。
func TestBenchmarkRun_ImportOfAVersion67ExportHasNoBenchmarkRuns(t *testing.T) {
	t.Parallel()
	src, ws := newWorkspaceStore(t)
	coretest.FillAllTables(t, ws)
	var doc map[string]any
	if err := json.Unmarshal(mustExport(t, src), &doc); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"benchmark_run", "benchmark_trial", "benchmark_trial_step"} {
		delete(doc["tables"].(map[string]any), table)
		delete(doc["sequences"].(map[string]any), table)
	}
	without, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	same, _ := newWorkspaceStore(t)
	if _, err := same.Import(context.Background(), without); !errors.Is(err, ErrValidation) {
		t.Errorf("version 68 without the benchmark tables: err = %v, want ErrValidation", err)
	}
	doc["schema_version"] = 67
	legacy, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := newWorkspaceStore(t)
	if version, err := dst.Import(context.Background(), legacy); err != nil || version != 67 {
		t.Fatalf("Import = %d, %v", version, err)
	}
	runs, err := dst.ListBenchmarkRuns(context.Background())
	if err != nil || len(runs) != 0 {
		t.Errorf("benchmark runs = %v, %v; want none", runs, err)
	}
}
