package flow

import (
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// graphHas は graph に from から outcome で to へ行く遷移があるか。
func graphHas(g *contractGraph, from, outcome, to string) bool {
	for _, tr := range g.Transitions {
		if tr.From == from && tr.Outcome == outcome && tr.To == to {
			return true
		}
	}
	return false
}

func graphStepIDs(g *contractGraph) []string {
	out := make([]string, 0, len(g.Steps))
	for _, s := range g.Steps {
		out = append(out, s.ID)
	}
	return out
}

// #1694: 契約の graph は、run が動いた定義のステップ（宣言順・種類つき）と、ステップへ行く遷移を持つ。
func TestContractGraphListsTheDefinitionsStepsAndTransitions(t *testing.T) {
	t.Parallel()
	g := newEvlog(t, "analyze").doc().Graph
	if g == nil {
		t.Fatal("graph is missing")
	}
	ids := graphStepIDs(g)
	if len(ids) == 0 || ids[0] != "resolve" {
		t.Fatalf("steps = %v, want the start step resolve first", ids)
	}
	kinds := map[string]string{}
	for _, s := range g.Steps {
		kinds[s.ID] = s.Kind
	}
	for id, k := range map[string]string{"analyze": "llm", "ci": "command", "review": "gate", "integration-route": "select", "publish": "pull-request", "workspace": "workspace"} {
		if kinds[id] != k {
			t.Errorf("kind of %s = %q, want %q", id, kinds[id], k)
		}
	}
	for _, tr := range [][3]string{
		{"implement", "pass", "self-review"},
		{"self-review", "findings", "self-review-fix"},
		{"self-review", "findings", "commit"},          // goto の上限が尽きたときの行き先
		{"implement", "deviation", "design-deviation"}, // gate の遷移
		{"ci", "timeout", "ci-pending"},                // retry が尽きたときの行き先
		{"review", "respond", "respond"},               // ゲートから出る goto
		{"quality", "fail", "quality-failed"},          // #1901: 落ちたら待ちで止まる
		{"quality", "step_timeout", "quality-stalled"}, // #1901: 時間切れ（予約の結果）も待ちで止まる
		{"quality-failed", "rerun", "quality"},         // #1901: 品質ゲートだけを回し直す
		{"quality-failed", "fix", "fix"},
		{"land", "mismatch", "review"}, // 戻りの遷移
	} {
		if !graphHas(g, tr[0], tr[1], tr[2]) {
			t.Errorf("transition %s --%s--> %s is missing", tr[0], tr[1], tr[2])
		}
	}
	for _, tr := range g.Transitions {
		if kinds[tr.From] == "" || kinds[tr.To] == "" {
			t.Errorf("transition %+v points outside the steps (fail・done are not drawn)", tr)
		}
		if tr.From == tr.To && tr.From == "ci" && tr.Outcome == "timeout" {
			t.Errorf("retry is not a transition: %+v", tr)
		}
	}
	seen := map[contractGraphTransition]bool{}
	for _, tr := range g.Transitions {
		if seen[tr] {
			t.Errorf("duplicate transition %+v", tr)
		}
		seen[tr] = true
	}
}

// #1694: ticket と ticket-light は図の形が違う（ステップの並びが定義から来る）。
func TestContractGraphDiffersBetweenTicketAndTicketLight(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "branch")
	def, err := filepath.Abs("assets/files/workflows/ticket-light.yaml")
	if err != nil {
		t.Fatal(err)
	}
	l.ev[0].RunStarted.Workflow.WorkflowRef = runstate.WorkflowRef{ID: "ticket-light", Path: def, Hash: defHash(t, def)}
	light := l.doc().Graph
	full := newEvlog(t, "analyze").doc().Graph
	if light == nil || full == nil {
		t.Fatal("graph is missing")
	}
	has := func(g *contractGraph, id string) bool {
		for _, s := range g.Steps {
			if s.ID == id {
				return true
			}
		}
		return false
	}
	if !has(full, "analyze") || !has(full, "e2e") || has(full, "branch") {
		t.Errorf("ticket steps = %v", graphStepIDs(full))
	}
	if has(light, "analyze") || has(light, "e2e") || !has(light, "branch") {
		t.Errorf("ticket-light steps = %v", graphStepIDs(light))
	}
}

// #1694: 開始時と違う定義（ハッシュが合わない）・読めない定義からは graph を出さない。
func TestContractGraphIsAbsentWhenTheDefinitionIsNotTheStartedOne(t *testing.T) {
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.ev[0].RunStarted.Workflow.Hash = "other"
	if g := l.doc().Graph; g != nil {
		t.Errorf("graph = %+v, want absent", g)
	}
	l = newEvlog(t, "analyze")
	l.ev[0].RunStarted.Workflow.Path = filepath.Join(t.TempDir(), "missing.yaml")
	if g := l.doc().Graph; g != nil {
		t.Errorf("graph = %+v, want absent", g)
	}
}

// #1694: 実物の run（偽の claude でレビュー待ちまで進めた ticket）の status に graph が出る。
func TestStatusOfARealRunCarriesTheGraph(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	d := f.status(id)
	if d.Graph == nil || len(d.Graph.Steps) == 0 || !graphHas(d.Graph, "ci", "green", "linux-ci") {
		t.Fatalf("graph = %+v", d.Graph)
	}
}
