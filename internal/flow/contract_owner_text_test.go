package flow

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// requested_action の owner_text（止まった所の文と選択肢の表示名・使い切った行き先）と prior_answers（同じ関門への前の答えの回数）。

func newEvlogFor(t *testing.T, wfID, entry string, limits map[string]float64) *evlog {
	t.Helper()
	def, err := filepath.Abs(builtinYAMLPath(wfID))
	if err != nil {
		t.Fatal(err)
	}
	limits[runstate.BudgetLimitName] = 100
	l := &evlog{t: t}
	l.add(runstate.Event{Type: runstate.EvRunStarted, RunStarted: &runstate.RunStarted{
		RunID: "r1", Workflow: runstate.WorkflowRecord{WorkflowRef: runstate.WorkflowRef{ID: wfID, Path: def, Hash: defHash(t, def)}},
		Limits: limits, Units: []string{mainUnit}, EntryStep: entry,
	}})
	l.add(runstate.Event{Type: runstate.EvRoundStarted, RoundStarted: &runstate.RoundStarted{Unit: mainUnit, Round: 1, Trigger: runstate.Trigger{Kind: "start"}}})
	return l
}

func testOwnerText(inputs ...string) *runstate.OwnerText {
	ot := &runstate.OwnerText{Situation: "止まっています。", Options: map[string]runstate.OwnerTextOption{}}
	for _, in := range inputs {
		ot.Options[in] = runstate.OwnerTextOption{Label: "表示 " + in, Effect: "効果 " + in}
	}
	return ot
}

func (l *evlog) openGate(gate string, inputs []string, ot *runstate.OwnerText) {
	l.add(runstate.Event{Type: runstate.EvGateOpened, GateOpened: &runstate.GateOpened{
		Unit: mainUnit, Gate: gate, Type: "input", Decider: workflow.DeciderAny, RequestedAction: "本文", Inputs: inputs, OwnerText: ot,
	}})
}

// cycle は待っているゲート gate に答え、to へ進む遷移（limit があれば数える）を記録してから、to で止まって同じゲート again を
// 開き直す（開いた記録まで）。again が別のゲートなら、そのゲートの入力と owner_text を指定する。
func (l *evlog) cycle(gate, outcome, channel, to, limit, again string, inputs []string) {
	l.answer(gate, gate, outcome, channel, to, limit)
	l.add(runstate.Event{Type: runstate.EvTransition, Transition: &runstate.Transition{Unit: mainUnit, From: to, Outcome: "bad", Action: "gate", To: again}})
	l.openGate(again, inputs, testOwnerText(inputs...))
}

// answer は待っているゲートに答え、to へ進む遷移を記録する（from はいまの段。limit があれば数える）。
func (l *evlog) answer(gate, from, outcome, channel, to, limit string) {
	actor := "resume"
	if channel == runstate.ChannelSupervisor || channel == runstate.ChannelOwnerHold {
		actor = "approve"
	}
	l.add(runstate.Event{Type: runstate.EvGateResolved, GateResolved: &runstate.GateResolved{Unit: mainUnit, Gate: gate, Outcome: outcome, Actor: actor, Channel: channel}})
	l.add(runstate.Event{Type: runstate.EvTransition, Transition: &runstate.Transition{Unit: mainUnit, From: from, Outcome: outcome, Action: "step", To: to, Limit: limit}})
}

func TestOwnerTextReachesTheContractAndExhaustedMarksOnlyUsedUpOptions(t *testing.T) {
	inputs := []string{"fix", "rerun", "abort"}
	ot := testOwnerText(inputs...)
	l := newEvlogFor(t, "merge-to-default", "promotion-failed", map[string]float64{"promotion_fix": 2, "promotion_rerun": 2})
	l.openGate("promotion-failed", inputs, ot)
	exhausted := func() map[string]string {
		a := l.doc().RequestedAction
		if a == nil || a.OwnerText == nil {
			t.Fatalf("no owner_text: %+v", a)
		}
		if a.OwnerText.Situation != ot.Situation {
			t.Fatalf("situation = %q", a.OwnerText.Situation)
		}
		got := map[string]string{}
		for k, o := range a.OwnerText.Options {
			if o.Label != "表示 "+k || o.Effect != "効果 "+k {
				t.Errorf("option %s = %+v", k, o)
			}
			if o.Exhausted != "" {
				got[k] = o.Exhausted
			}
		}
		return got
	}
	if got := exhausted(); len(got) != 0 {
		t.Fatalf("before any use: exhausted = %v", got)
	}
	l.cycle("promotion-failed", "rerun", "non-tty", "promotion-gate", "promotion_rerun", "promotion-failed", inputs)
	if got := exhausted(); len(got) != 0 {
		t.Fatalf("after 1 use: exhausted = %v", got)
	}
	l.cycle("promotion-failed", "rerun", "non-tty", "promotion-gate", "promotion_rerun", "promotion-failed", inputs)
	if got := exhausted(); !reflect.DeepEqual(got, map[string]string{"rerun": "fail"}) {
		t.Fatalf("after 2 uses: exhausted = %v (want only rerun: fail)", got)
	}
	// 別の限度（fix）は使っていないので、fix は印を持たない。JSON にも exhausted は 1 つだけ出る。
	b, _ := json.Marshal(l.doc().RequestedAction.OwnerText)
	if strings.Count(string(b), `"exhausted"`) != 1 {
		t.Fatalf("json = %s", b)
	}
}

func TestExhaustedGateDestination(t *testing.T) {
	inputs := []string{"respond", "abort"}
	l := newEvlogFor(t, "impl", "review-continue", map[string]float64{"continue": 2})
	l.openGate("review-continue", inputs, testOwnerText(inputs...))
	l.cycle("review-continue", "respond", runstate.ChannelSupervisor, "respond", "continue", "review-continue", inputs)
	l.cycle("review-continue", "respond", runstate.ChannelSupervisor, "respond", "continue", "review-continue", inputs)
	opts := l.doc().RequestedAction.OwnerText.Options
	if opts["respond"].Exhausted != "gate" || opts["abort"].Exhausted != "" {
		t.Fatalf("options = %+v", opts)
	}
}

// 同じ limit の名前を共有する選択肢（quality-failed と quality-stalled の rerun）は、遷移の判定と同じく同じ回数を見る。
func TestExhaustedSharedLimitAcrossGates(t *testing.T) {
	l := newEvlogFor(t, "impl", "quality-failed", map[string]float64{"quality_rerun": 2})
	failed := []string{"fix", "rerun", "abort"}
	stalled := []string{"rerun", "abort"}
	l.openGate("quality-failed", failed, testOwnerText(failed...))
	l.cycle("quality-failed", "rerun", "non-tty", "quality", "quality_rerun", "quality-stalled", stalled)
	if opts := l.doc().RequestedAction.OwnerText.Options; opts["rerun"].Exhausted != "" {
		t.Fatalf("after 1 use: %+v", opts)
	}
	l.cycle("quality-stalled", "rerun", "non-tty", "quality", "quality_rerun", "quality-stalled", stalled)
	opts := l.doc().RequestedAction.OwnerText.Options
	if opts["rerun"].Exhausted != "fail" || opts["abort"].Exhausted != "" {
		t.Fatalf("quality-stalled options = %+v", opts)
	}
	// 答えの数は関門ごと（quality-stalled には 1 回）、使い切りは limit ごと（2 回で尽きる）。
	if a := l.doc().RequestedAction; !reflect.DeepEqual(a.PriorAnswers, map[string]int{"rerun": 1}) {
		t.Fatalf("prior_answers = %v", a.PriorAnswers)
	}
}

func TestPriorAnswers(t *testing.T) {
	inputs := []string{"fix", "rerun", "abort"}
	again := func(l *evlog, outcome, channel, to, limit string) {
		l.cycle("quality-failed", outcome, channel, to, limit, "quality-failed", inputs)
	}
	cases := []struct {
		name  string
		setup func(l *evlog)
		want  map[string]int
	}{
		{"none", func(*evlog) {}, nil},
		{"once", func(l *evlog) { again(l, "rerun", "non-tty", "quality", "quality_rerun") }, map[string]int{"rerun": 1}},
		{"twice, supervisor and person counted together", func(l *evlog) {
			again(l, "rerun", runstate.ChannelSupervisor, "quality", "quality_rerun")
			again(l, "rerun", runstate.ChannelOwnerHold, "quality", "quality_rerun")
		}, map[string]int{"rerun": 2}},
		{"two kinds", func(l *evlog) {
			again(l, "rerun", "non-tty", "quality", "quality_rerun")
			again(l, "fix", "non-tty", "fix", "rework")
		}, map[string]int{"rerun": 1, "fix": 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := newEvlogFor(t, "impl", "quality-failed", map[string]float64{"quality_rerun": 5, "rework": 5})
			l.openGate("quality-failed", inputs, testOwnerText(inputs...))
			c.setup(l)
			a := l.doc().RequestedAction
			if !reflect.DeepEqual(a.PriorAnswers, c.want) {
				t.Fatalf("prior_answers = %v, want %v", a.PriorAnswers, c.want)
			}
			b, _ := json.Marshal(a)
			if c.want == nil && strings.Contains(string(b), "prior_answers") {
				t.Fatalf("an empty prior_answers must be omitted: %s", b)
			}
		})
	}
}

// 別の関門への答えだけがあるとき（同じ実行・同じ unit の別の関門）は数えない。
func TestPriorAnswersIgnoreOtherGates(t *testing.T) {
	l := newEvlogFor(t, "impl", "quality-failed", map[string]float64{"quality_rerun": 5})
	failed := []string{"fix", "rerun", "abort"}
	stalled := []string{"rerun", "abort"}
	l.openGate("quality-failed", failed, testOwnerText(failed...))
	l.cycle("quality-failed", "rerun", "non-tty", "quality", "quality_rerun", "quality-stalled", stalled)
	if a := l.doc().RequestedAction; a.PriorAnswers != nil {
		t.Fatalf("prior_answers = %v, want none", a.PriorAnswers)
	}
}

// 処理の中断の関門は、同じ中断の関門への答えだけを数える。
func TestPriorAnswersOfTheInterruptedGate(t *testing.T) {
	l := newEvlogFor(t, "impl", "quality-failed", map[string]float64{})
	failed := []string{"fix", "rerun", "abort"}
	interrupted := func() {
		l.add(runstate.Event{Type: runstate.EvGateOpened, GateOpened: &runstate.GateOpened{Unit: mainUnit, Gate: workflow.InterruptedGate, Type: "input", Decider: workflow.DeciderAny,
			RequestedAction: "x", Inputs: []string{"rerun", "abort"}, Builtin: true, OwnerText: testOwnerText("rerun", "abort")}})
	}
	l.openGate("quality-failed", failed, testOwnerText(failed...))
	l.answer("quality-failed", "quality-failed", "rerun", "non-tty", "quality", "")
	interrupted()
	if a := l.doc().RequestedAction; a.PriorAnswers != nil || a.OwnerText == nil {
		t.Fatalf("first interruption: %+v", a)
	}
	l.answer(workflow.InterruptedGate, "quality", "rerun", "non-tty", "quality", "")
	interrupted()
	if a := l.doc().RequestedAction; !reflect.DeepEqual(a.PriorAnswers, map[string]int{"rerun": 1}) {
		t.Fatalf("second interruption: prior_answers = %v", a.PriorAnswers)
	}
}

// 欄の無い古い記録・型の合わない記録は、欄が無いものとして読む。契約の版は 1 のまま、問いは必ず作る。
func TestOwnerTextCompatibility(t *testing.T) {
	for _, raw := range []string{``, `,"owner_text":"文"`, `,"owner_text":123`, `,"owner_text":[1]`, `,"owner_text":null`,
		`,"owner_text":{"situation":1,"options":{}}`, `,"owner_text":{"options":{"A":{"label":"a","effect":"b"}}}`, `,"owner_text":{"situation":"s","options":"x"}`,
		`,"owner_text":{"situation":"s","options":null}`, `,"owner_text":{"situation":"s","options":{"A":{"label":"a","effect":"b"},"B":{"label":"b"}}}`} {
		var g runstate.GateOpened
		if err := json.Unmarshal([]byte(`{"unit":"main","gate":"quality-failed","type":"input","decider":"any","requested_action":"本文","inputs":["A","B"]`+raw+`}`), &g); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		l := newEvlog(t, "quality-failed")
		l.add(runstate.Event{Type: runstate.EvGateOpened, GateOpened: &g})
		d := l.doc()
		a := d.RequestedAction
		if d.ContractVersion != 1 || a == nil || a.OwnerText != nil || a.Text != "本文 [gate quality-failed, unit main; choices: A|B]" {
			t.Errorf("%s: version %d action %+v", raw, d.ContractVersion, a)
		}
		if b, _ := json.Marshal(a); strings.Contains(string(b), "owner_text") {
			t.Errorf("%s: owner_text must be omitted: %s", raw, b)
		}
	}
}

// 人が端末で解く待ち・観測の待ち・予算の関門には、owner_text も prior_answers も足さない。
func TestOwnerTextIsNotAddedToOtherWaits(t *testing.T) {
	ot := testOwnerText("A", "B")
	for _, g := range []runstate.GateOpened{
		{Unit: mainUnit, Gate: "g", Type: "input", Decider: "human", RequiresTTY: true, RequestedAction: "x", Inputs: []string{"A", "B"}, OwnerText: ot},
		{Unit: mainUnit, Gate: "g", Type: "observe", Decider: "any", RequestedAction: "x", Observe: "pr", OwnerText: ot},
		{Unit: mainUnit, Gate: "g", Type: "input", Decider: "any", RequestedAction: "x", Inputs: []string{"A", "B"}, OwnerText: ot, Budget: &runstate.BudgetStop{Step: "s"}},
	} {
		g.Gate = "quality-failed"
		l := newEvlog(t, "quality-failed")
		l.add(runstate.Event{Type: runstate.EvGateOpened, GateOpened: &g})
		if a := l.doc().RequestedAction; a == nil || a.OwnerText != nil || a.PriorAnswers != nil {
			t.Errorf("%+v: %+v", g, a)
		}
	}
}
