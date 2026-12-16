package flow

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// evlog は畳み込みへ渡す記録を、通し番号と時刻を付けて組み立てる。
type evlog struct {
	t  *testing.T
	ev []runstate.Event
}

func newEvlog(t *testing.T, entry string) *evlog {
	t.Helper()
	// 定義は埋め込みの ticket（analyze・implement は llm、ci は command）を読む。
	def, err := filepath.Abs(builtinYAMLPath("ticket"))
	if err != nil {
		t.Fatal(err)
	}
	l := &evlog{t: t}
	l.add(runstate.Event{Type: runstate.EvRunStarted, RunStarted: &runstate.RunStarted{
		RunID: "r1", Workflow: runstate.WorkflowRecord{WorkflowRef: runstate.WorkflowRef{ID: "ticket", Path: def, Hash: defHash(t, def)}},
		Limits: map[string]float64{runstate.BudgetLimitName: 100}, Units: []string{mainUnit}, EntryStep: entry,
	}})
	l.add(runstate.Event{Type: runstate.EvRoundStarted, RoundStarted: &runstate.RoundStarted{Unit: mainUnit, Round: 1, Trigger: runstate.Trigger{Kind: "start"}}})
	return l
}

func defHash(t *testing.T, path string) string {
	t.Helper()
	wf, err := workflow.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return wf.Hash
}

func (l *evlog) add(e runstate.Event) int {
	e.Seq = len(l.ev) + 1
	e.TS = "2026-11-24T00:00:" + string(rune('0'+e.Seq/10%6)) + string(rune('0'+e.Seq%10)) + "Z"
	l.ev = append(l.ev, e)
	return e.Seq
}

func (l *evlog) start(step string, attempt int) int {
	return l.add(runstate.Event{Type: runstate.EvStepStarted, StepStarted: &runstate.StepStarted{Unit: mainUnit, Step: step, Attempt: attempt}})
}

func (l *evlog) finish(f runstate.StepFinished) {
	f.Unit = mainUnit
	l.add(runstate.Event{Type: runstate.EvStepFinished, StepFinished: &f})
}

func (l *evlog) goTo(from, to string) {
	l.add(runstate.Event{Type: runstate.EvTransition, Transition: &runstate.Transition{Unit: mainUnit, From: from, Outcome: "ok", Action: "step", To: to}})
}

func (l *evlog) doc() contractDoc {
	l.t.Helper()
	st, err := runstate.Fold(l.ev)
	if err != nil {
		l.t.Fatal(err)
	}
	return contractFromView(newView(st), "")
}

func fp(v float64) *float64 { return &v }

func TestContractFlowIsTheStartedFlowName(t *testing.T) { // AC-88
	t.Parallel()
	d := newEvlog(t, "analyze").doc()
	if d.Flow == nil || *d.Flow != "ticket" {
		t.Fatalf("flow = %v", d.Flow)
	}
	if d.ContractVersion != 1 {
		t.Errorf("contract_version = %d, want 1", d.ContractVersion)
	}
}

func TestContractStepsListEachStartedExecutionInOrderWithSeqAndKind(t *testing.T) { // AC-89・AC-90・AC-91
	t.Parallel()
	l := newEvlog(t, "analyze")
	s1 := l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", CostUSD: fp(0.3)})
	l.goTo("analyze", "implement")
	s2 := l.start("implement", 1)
	l.finish(runstate.StepFinished{Step: "implement", Attempt: 1, Outcome: "pass", CostUSD: fp(4)})
	l.goTo("implement", "ci")
	s3 := l.start("ci", 1)
	steps := *l.doc().Steps
	if len(steps) != 3 {
		t.Fatalf("steps = %+v", steps)
	}
	want := []struct {
		step, kind string
		seq        int
	}{{"analyze", "llm", s1}, {"implement", "llm", s2}, {"ci", "command", s3}}
	for i, w := range want {
		if steps[i].Step != w.step || steps[i].Kind != w.kind || steps[i].Seq != w.seq {
			t.Errorf("steps[%d] = %s/%s/seq %d, want %s/%s/seq %d", i, steps[i].Step, steps[i].Kind, steps[i].Seq, w.step, w.kind, w.seq)
		}
	}
	if steps[0].Seq >= steps[1].Seq || steps[1].Seq >= steps[2].Seq || steps[0].Seq == 1 {
		t.Errorf("seq is not the record's sequence number: %d %d %d", steps[0].Seq, steps[1].Seq, steps[2].Seq)
	}
}

func TestContractFinishedStepCarriesOutcomeAndEndedAt(t *testing.T) { // AC-92・AC-93・AC-94
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", CostUSD: fp(0.3)})
	s := (*l.doc().Steps)[0]
	if s.State != "finished" || s.Outcome == nil || *s.Outcome != "ok" || s.EndedAt == nil || *s.EndedAt != l.ev[len(l.ev)-1].TS {
		t.Errorf("step = %+v", s)
	}
	if s.StartedAt == "" || s.Attempt != 1 {
		t.Errorf("started_at/attempt = %q/%d", s.StartedAt, s.Attempt)
	}
}

func TestContractRunningStepHasNullOutcomeEndedAtAndCost(t *testing.T) { // AC-95
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.start("analyze", 1)
	d := l.doc()
	b, err := json.Marshal((*d.Steps)[0])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["state"] != "running" {
		t.Errorf("state = %v", m["state"])
	}
	for _, k := range []string{"outcome", "ended_at", "cost_usd"} {
		if v, ok := m[k]; !ok || v != nil {
			t.Errorf("%s = %v (present %v), want null", k, v, ok)
		}
	}
}

func TestContractCancelledAndInterruptedStepStates(t *testing.T) { // AC-96
	t.Parallel()
	for _, c := range []struct {
		name string
		f    runstate.StepFinished
		want string
	}{
		{"cancelled", runstate.StepFinished{Step: "analyze", Attempt: 1, Cancelled: true}, "cancelled"},
		{"interrupted", runstate.StepFinished{Step: "analyze", Attempt: 1, Interrupted: true}, "interrupted"},
	} {
		l := newEvlog(t, "analyze")
		l.start("analyze", 1)
		l.finish(c.f)
		s := (*l.doc().Steps)[0]
		if s.State != c.want || s.Outcome != nil || s.EndedAt == nil {
			t.Errorf("%s: step = %+v", c.name, s)
		}
	}
}

func TestContractCostUSDIsTheAmountAddedAndNonLLMIsNull(t *testing.T) { // AC-97・AC-98
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", CostUSD: fp(0.3)})
	l.goTo("analyze", "ci")
	l.start("ci", 1)
	l.finish(runstate.StepFinished{Step: "ci", Attempt: 1, Outcome: "green"})
	steps := *l.doc().Steps
	if steps[0].CostUSD == nil || *steps[0].CostUSD != 0.3 {
		t.Errorf("llm cost_usd = %v, want 0.3", steps[0].CostUSD)
	}
	if steps[1].Kind != "command" || steps[1].CostUSD != nil {
		t.Errorf("command step = %+v, want kind command with null cost_usd", steps[1])
	}
}

func TestContractCostUnknownMarksConservativeCharges(t *testing.T) { // AC-99・AC-100
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", CostUSD: fp(0.3)})
	l.goTo("analyze", "implement")
	l.start("implement", 1)
	// 費用を得られなかった実行は、渡した上限額（5）を使ったものとして加える。
	l.finish(runstate.StepFinished{Step: "implement", Attempt: 1, Outcome: "pass", CostUSD: fp(5), CostUnknown: true})
	d := l.doc()
	steps := *d.Steps
	if steps[0].CostUnknown {
		t.Errorf("analyze cost_unknown = true, want false")
	}
	if !steps[1].CostUnknown || steps[1].CostUSD == nil || *steps[1].CostUSD != 5 {
		t.Errorf("implement = %+v, want cost_unknown with the granted limit as cost_usd", steps[1])
	}
}

func TestContractSummaryDescribesConservativeChargesEvenWithReportedCost(t *testing.T) {
	t.Parallel()
	for _, reported := range []*float64{nil, fp(0.122616)} {
		l := newEvlog(t, "implement")
		l.start("implement", 1)
		charged := 0.003
		if reported != nil {
			charged = *reported
		}
		l.finish(runstate.StepFinished{Step: "implement", Attempt: 1, Outcome: "budget_exhausted", CostUSD: fp(charged), CostUnknown: true, CostReportedUSD: reported})
		d := l.doc()
		if d.CostUSD == nil || *d.CostUSD != charged || !(*d.Steps)[0].CostUnknown {
			t.Fatalf("reported=%v: incorrect cost or conservative charge flag: %+v", reported, d)
		}
		if !strings.Contains(d.Summary, "conservative charges for 1 launch(es) whose actual cost could not be confirmed") || strings.Contains(d.Summary, "cost was not reported") {
			t.Errorf("reported=%v: misleading summary %q", reported, d.Summary)
		}
	}
}

func TestContractStepCostsSumToTheContractCost(t *testing.T) { // AC-101
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", CostUSD: fp(0.3)})
	l.goTo("analyze", "implement")
	l.start("implement", 1)
	l.finish(runstate.StepFinished{Step: "implement", Attempt: 1, Outcome: "pass", CostUSD: fp(5), CostUnknown: true})
	l.goTo("implement", "ci")
	l.start("ci", 1)
	l.finish(runstate.StepFinished{Step: "ci", Attempt: 1, Outcome: "green"})
	d := l.doc()
	var sum float64
	for _, s := range *d.Steps {
		if s.CostUSD != nil {
			sum += *s.CostUSD
		}
	}
	if d.CostUSD == nil || math.Abs(sum-*d.CostUSD) > 1e-9 || sum == 0 {
		t.Errorf("sum of steps = %v, contract cost_usd = %v", sum, d.CostUSD)
	}
}

func TestContractRepeatedStepIsTwoElements(t *testing.T) { // AC-102
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", CostUSD: fp(0.3)})
	l.goTo("analyze", "analyze")
	l.start("analyze", 2)
	steps := *l.doc().Steps
	if len(steps) != 2 || steps[0].Step != "analyze" || steps[1].Step != "analyze" || steps[0].Seq == steps[1].Seq || steps[1].Attempt != 2 || steps[1].State != "running" {
		t.Errorf("steps = %+v", steps)
	}
}

func TestContractStepsAreEmptyArrayBeforeAnyStep(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "analyze")
	b, err := json.Marshal(l.doc())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if string(m["steps"]) != "[]" {
		t.Errorf("steps = %s, want []", m["steps"])
	}
	// 失敗の契約（run を読めない）には flow・steps を出さない。
	b, _ = json.Marshal(failedDoc(nil, "x"))
	m = map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"flow", "steps"} {
		if _, ok := m[k]; ok {
			t.Errorf("failed contract has %s: %s", k, b)
		}
	}
}

func TestContractStepsCoverEveryRoundInSeqOrder(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "analyze")
	s1 := l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", CostUSD: fp(0.3)})
	l.goTo("analyze", "implement")
	l.add(runstate.Event{Type: runstate.EvRoundStarted, RoundStarted: &runstate.RoundStarted{Unit: mainUnit, Round: 2, Trigger: runstate.Trigger{Kind: "start"}}})
	s2 := l.start("implement", 1)
	steps := *l.doc().Steps
	if len(steps) != 2 || steps[0].Seq != s1 || steps[1].Seq != s2 {
		t.Errorf("steps = %+v", steps)
	}
}

func TestContractStepKindIsEmptyWhenTheDefinitionHashDiffers(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.ev[0].RunStarted.Workflow.Hash = "other"
	l.start("analyze", 1)
	if k := (*l.doc().Steps)[0].Kind; k != "" {
		t.Errorf("kind = %q", k)
	}
}

func TestContractStepKindIsEmptyWhenTheDefinitionCannotBeRead(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.ev[0].RunStarted.Workflow.Path = filepath.Join(t.TempDir(), "missing.yaml")
	l.start("analyze", 1)
	steps := *l.doc().Steps
	if len(steps) != 1 || steps[0].Kind != "" {
		t.Errorf("steps = %+v", steps)
	}
}

// 実物の流れ（偽の claude で ticket をレビュー待ちまで進めた run）の status に、flow と steps が出る。
func TestStatusOfARealRunListsTheStepsWithTheirKinds(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	d := f.status(id)
	if d.Flow == nil || *d.Flow != "ticket" || d.Steps == nil || len(*d.Steps) == 0 {
		t.Fatalf("flow/steps = %v / %v", d.Flow, d.Steps)
	}
	byStep := map[string]contractStep{}
	var sum float64
	prev := 0
	for _, s := range *d.Steps {
		byStep[s.Step] = s
		if s.Seq <= prev || s.Kind == "" || s.State != "finished" {
			t.Errorf("step %+v (prev seq %d)", s, prev)
		}
		prev = s.Seq
		if s.CostUSD != nil {
			sum += *s.CostUSD
		}
	}
	if byStep["analyze"].Kind != "llm" || byStep["analyze"].CostUSD == nil || byStep["ci"].Kind != "command" || byStep["ci"].CostUSD != nil {
		t.Errorf("analyze = %+v, ci = %+v", byStep["analyze"], byStep["ci"])
	}
	if d.CostUSD == nil || math.Abs(sum-*d.CostUSD) > 1e-9 {
		t.Errorf("sum %v != cost_usd %v", sum, d.CostUSD)
	}
}

// AC-97・AC-98: effort の変数を指したステップの steps の要素は解決した値を持ち、指さないステップは null（JSON の null）。
func TestContractStepEffortIsTheResolvedValueOrNull(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.add(runstate.Event{Type: runstate.EvStepStarted, StepStarted: &runstate.StepStarted{Unit: mainUnit, Step: "analyze", Attempt: 1, Effort: "high"}})
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", CostUSD: fp(0.3)})
	l.goTo("analyze", "implement")
	l.start("implement", 1)
	steps := *l.doc().Steps
	if steps[0].Effort == nil || *steps[0].Effort != "high" {
		t.Errorf("analyze effort = %v, want high", steps[0].Effort)
	}
	if steps[1].Effort != nil {
		t.Errorf("implement effort = %v, want nil", *steps[1].Effort)
	}
	b, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	var raw []map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if v, ok := raw[0]["effort"]; !ok || v != "high" {
		t.Errorf("steps[0].effort = %v (present %v), want \"high\"", v, ok)
	}
	if v, ok := raw[1]["effort"]; !ok || v != nil {
		t.Errorf("steps[1].effort = %v (present %v), want null", v, ok)
	}
}

// AC-136・AC-137: 変数を指したステップの steps の要素は model に解決値を持ち、指さないステップは null。
// AC-133〜AC-135: models_used は modelUsage の名前（1 つ・2 つ・無ければ空の配列）。
func TestContractStepsCarryModelAndModelsUsed(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.add(runstate.Event{Type: runstate.EvStepStarted, StepStarted: &runstate.StepStarted{Unit: mainUnit, Step: "analyze", Attempt: 1, Model: "model-light"}})
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", CostUSD: fp(0.1), ModelsUsed: []string{"claude-a"}})
	l.goTo("analyze", "workspace")
	l.start("workspace", 1)
	l.finish(runstate.StepFinished{Step: "workspace", Attempt: 1, Outcome: "ok"})
	l.goTo("workspace", "implement")
	l.add(runstate.Event{Type: runstate.EvStepStarted, StepStarted: &runstate.StepStarted{Unit: mainUnit, Step: "implement", Attempt: 1, Model: "model-main"}})
	l.finish(runstate.StepFinished{Step: "implement", Attempt: 1, Outcome: "pass", CostUSD: fp(0.2), ModelsUsed: []string{"claude-a", "claude-b"}})
	l.goTo("implement", "ci")
	l.start("ci", 1)
	steps := *l.doc().Steps
	if len(steps) != 4 {
		t.Fatalf("steps = %+v", steps)
	}
	raw, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		model any
		used  []any
	}{
		{"model-light", []any{"claude-a"}},
		{nil, []any{}},
		{"model-main", []any{"claude-a", "claude-b"}},
		{nil, []any{}},
	} {
		m, used := out[i]["model"], out[i]["models_used"]
		if v, ok := out[i]["model"]; !ok || v != c.model {
			t.Errorf("step %d model = %v (present %v), want %v", i, m, ok, c.model)
		}
		u, isList := used.([]any)
		if !isList || len(u) != len(c.used) {
			t.Fatalf("step %d models_used = %#v, want %v", i, used, c.used)
		}
		for j := range u {
			if u[j] != c.used[j] {
				t.Errorf("step %d models_used = %v, want %v", i, u, c.used)
			}
		}
	}
}

func qualityOutput(result, sha string, status string, exit int) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"result":%q,"commit_sha":%q,"base":"main","declaration":{"source":"base","path":"p","ref":"r","commit":"","sha256":"x"},`+
		`"gates":{"result":%q,"commands":[{"argv":["make","gate-pr"],"status":%q,"exit_code":%d,"duration_seconds":3}]},"failure_excerpt":"","message":""}`, result, sha, result, status, exit))
}

func TestContractQualityGateIsAbsentUntilTheQualityStepReturnsOutput(t *testing.T) { // #1520
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok"})
	l.goTo("analyze", "quality")
	l.start("quality", 1)
	if g := l.doc().QualityGate; g != nil {
		t.Fatalf("quality_gate = %+v, want nil while the step is running", g)
	}
	b, err := json.Marshal(l.doc())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "quality_gate") {
		t.Errorf("quality_gate key must be omitted: %s", b)
	}
}

func TestContractQualityGateCarriesTheLastFinishedRunsSHACommandsAndResult(t *testing.T) { // #1520
	t.Parallel()
	l := newEvlog(t, "quality")
	l.start("quality", 1)
	l.finish(runstate.StepFinished{Step: "quality", Attempt: 1, Outcome: "fail", Output: qualityOutput("fail", "aaa111", "fail", 2)})
	l.goTo("quality", "quality")
	l.start("quality", 2)
	l.finish(runstate.StepFinished{Step: "quality", Attempt: 2, Outcome: "pass", Output: qualityOutput("pass", "bbb222", "pass", 0)})
	g := l.doc().QualityGate
	if g == nil {
		t.Fatal("quality_gate is missing")
	}
	if g.Result != "pass" || g.CommitSHA != "bbb222" || g.Attempt != 2 || g.Base != "main" {
		t.Errorf("quality_gate = %+v, want the last run (attempt 2, pass, bbb222)", g)
	}
	if len(g.Commands) != 1 || strings.Join(g.Commands[0].Argv, " ") != "make gate-pr" || g.Commands[0].Status != "pass" || g.Commands[0].ExitCode == nil || *g.Commands[0].ExitCode != 0 {
		t.Errorf("commands = %+v", g.Commands)
	}
}

func TestContractQualityGateKeepsAFailedResult(t *testing.T) { // #1520
	t.Parallel()
	l := newEvlog(t, "quality")
	l.start("quality", 1)
	l.finish(runstate.StepFinished{Step: "quality", Attempt: 1, Outcome: "fail", Output: qualityOutput("fail", "aaa111", "fail", 2)})
	g := l.doc().QualityGate
	if g == nil || g.Result != "fail" || g.CommitSHA != "aaa111" || g.Commands[0].ExitCode == nil || *g.Commands[0].ExitCode != 2 {
		t.Fatalf("quality_gate = %+v", g)
	}
}

// 最後に終わった実行の出力が読めないときは、前の実行へ遡らない（古い版の結果を、最後の版の結果として出さない）。
func TestContractQualityGateDoesNotFallBackToAnEarlierRunWhenTheLastIsUnreadable(t *testing.T) { // #1520
	t.Parallel()
	l := newEvlog(t, "quality")
	l.start("quality", 1)
	l.finish(runstate.StepFinished{Step: "quality", Attempt: 1, Outcome: "pass", Output: qualityOutput("pass", "aaa111", "pass", 0)})
	l.goTo("quality", "quality")
	l.start("quality", 2)
	l.finish(runstate.StepFinished{Step: "quality", Attempt: 2, Outcome: "error", Output: json.RawMessage(`{"result":7}`)})
	if g := l.doc().QualityGate; g != nil {
		t.Fatalf("quality_gate = %+v, want none", g)
	}
}

// まだ終わっていない実行は数えず、前の終わった実行の記録を出す。
func TestContractQualityGateIgnoresARunThatHasNotFinished(t *testing.T) { // #1520
	t.Parallel()
	l := newEvlog(t, "quality")
	l.start("quality", 1)
	l.finish(runstate.StepFinished{Step: "quality", Attempt: 1, Outcome: "pass", Output: qualityOutput("pass", "aaa111", "pass", 0)})
	l.goTo("quality", "quality")
	l.start("quality", 2)
	if g := l.doc().QualityGate; g == nil || g.CommitSHA != "aaa111" {
		t.Fatalf("quality_gate = %+v", g)
	}
}

// 既定の検査の runner は、コマンドの一覧でなく、ゲートごとの結果（gates.gates）を返す。名前の辞書順に写す。
func TestContractQualityGateCarriesTheRunnersPerGateResults(t *testing.T) { // #1520
	t.Parallel()
	l := newEvlog(t, "quality")
	l.start("quality", 1)
	out := json.RawMessage(`{"result":"fail","commit_sha":"aaa111","base":"main","declaration":{"source":"base","path":"p","ref":"r","commit":"","sha256":"x"},` +
		`"gates":{"result":"fail","auto_fix":false,"gates":{"test":{"status":"fail","passed":1,"failed":2,"skipped":0},"lint":{"status":"pass","errors":0,"warnings":0},"typecheck":{"status":"skip"}}},` +
		`"failure_excerpt":"x","message":""}`)
	l.finish(runstate.StepFinished{Step: "quality", Attempt: 1, Outcome: "fail", Output: out})
	g := l.doc().QualityGate
	if g == nil || len(g.Commands) != 0 || len(g.Checks) != 3 {
		t.Fatalf("quality_gate = %+v", g)
	}
	want := []contractGateCheck{{"lint", "pass"}, {"test", "fail"}, {"typecheck", "skip"}}
	for i, c := range want {
		if g.Checks[i] != c {
			t.Errorf("checks[%d] = %+v, want %+v", i, g.Checks[i], c)
		}
	}
}

func TestContractQualityGateIgnoresOtherSteps(t *testing.T) { // #1520
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok", Output: qualityOutput("pass", "aaa111", "pass", 0)})
	if g := l.doc().QualityGate; g != nil {
		t.Fatalf("quality_gate = %+v, want nil for a non-quality step", g)
	}
}

// 委譲先が答える待ち（answer・review）の問いの文は、本文と [gate …; choices: …] だけを持ち、
// 再開のコマンドの案内（Answer with: flywheel flow resume …）も land の添え書きも含まない。
func TestGateActionAnswerTextHasNoCommandGuidance(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"", workflow.ContractKindReview} {
		a := gateAction("run-1", waitingView{
			Unit: "main", Gate: "g1", Decider: workflow.DeciderParent,
			RequestedAction: "どちらにしますか", Inputs: []string{"land", "abort"}, ContractKind: kind,
		})
		want := "どちらにしますか [gate g1, unit main; choices: land|abort]"
		if a.Text != want {
			t.Errorf("kind %q: text = %q, want %q", kind, a.Text, want)
		}
		for _, bad := range []string{"Answer with", "flywheel flow resume", "--approved-ref", "--input"} {
			if strings.Contains(a.Text, bad) {
				t.Errorf("kind %q: text contains %q: %s", kind, bad, a.Text)
			}
		}
		if !slices.Equal(a.Options, []string{"land", "abort"}) {
			t.Errorf("kind %q: options = %v", kind, a.Options)
		}
	}
}

func checkGateTitle(t *testing.T, f *fixture, id string, a *requestedAction, want string) {
	t.Helper()
	g := f.load(id).Units[0].Gate
	if g == nil || string(g.QuestionTitle) != want || a == nil || a.QuestionTitle != want {
		t.Fatalf("gate=%+v action=%+v want=%s", g, a, want)
	}
}

// AC-f830db87、AC-277db32b
func TestBudgetGateQuestionTitle(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	d, stderr, code := f.startWith(StartOptions{PermissionMode: "auto", DelegatedRun: "R-start", BudgetCapUSD: 0.1})
	if code != ExitOK || d.RunID == nil {
		t.Fatal(code, stderr)
	}
	id := *d.RunID
	w := f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	checkGateTitle(t, f, id, w.RequestedAction, "予算の上限を引き上げるか")
}

// AC-cfd01918、AC-d7540ea9、AC-7e691ba6、AC-a29cc698
func TestGateQuestionTitleCompatibility(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"", ""}, {"123", ""}, {"true", ""}, {"null", ""}, {`["案"]`, ""},
		{`"　 "`, "　 "}, {`"表示を\n続けるか"`, "表示を\n続けるか"},
		{`"` + strings.Repeat("あ", 61) + `"`, strings.Repeat("あ", 61)},
		{`"　本文　"`, "　本文　"}, {`"独自検査を続けるか"`, "独自検査を続けるか"},
	} {
		raw := tc.raw
		want := tc.want
		if raw != "" {
			raw = `,"question_title":` + raw
		}
		if want == "　本文　" {
			want = ""
		} // 詳細を加える前の本文との一致
		var g runstate.GateOpened
		if err := json.Unmarshal([]byte(`{"unit":"main","gate":"quality-failed","type":"input","decider":"any","requested_action":"本文","inputs":["A","B"]`+raw+`}`), &g); err != nil {
			t.Fatal(err)
		}
		l := newEvlog(t, "quality-failed")
		l.add(runstate.Event{Type: runstate.EvGateOpened, GateOpened: &g})
		a := l.doc().RequestedAction
		if a == nil || a.QuestionTitle != want || a.Text != "本文 [gate quality-failed, unit main; choices: A|B]" || !slices.Equal(a.Options, []string{"A", "B"}) {
			t.Errorf("%s: %+v", raw, a)
		}
	}
}
