package core

import (
	"reflect"
	"testing"
)

// #1694: 契約の出力の graph（フローの定義のステップと遷移）を contract_run.definition_graph に残し、課題の詳細のタスクの
// 委譲先の実行に載せる。無い出力・壊れた graph では前の記録を消さない。

func sampleGraph() *ContractGraph {
	return &ContractGraph{
		Steps: []ContractGraphStep{{ID: "implement", Kind: "llm"}, {ID: "quality", Kind: "command"}, {ID: "review", Kind: "gate"}},
		Transitions: []ContractGraphTransition{
			{From: "implement", Outcome: "pass", To: "quality"},
			{From: "quality", Outcome: "pass", To: "review"},
			{From: "review", Outcome: "respond", To: "implement"},
		},
	}
}

func (f *contractFixture) delegateGraph(t *testing.T) *ContractGraph {
	t.Helper()
	for _, tk := range f.detailOf(t, f.cid).Tasks {
		if tk.Detail.Delegate != nil {
			return tk.Detail.Delegate.Graph
		}
	}
	t.Fatal("no task has a delegate")
	return nil
}

func TestPollContractRuns_GraphIsRecordedAndShownInTheTaskDetail(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	if g := f.delegateGraph(t); g != nil {
		t.Fatalf("graph before any output = %+v, want nil", g)
	}
	f.pollWith(t, func(st *ContractStatus) { st.Graph = sampleGraph() })
	if g := f.delegateGraph(t); g == nil || !reflect.DeepEqual(*g, *sampleGraph()) {
		t.Fatalf("graph = %+v", g)
	}

	// 無い出力・壊れた graph では、前の記録を変えない。
	for name, bad := range map[string]*ContractGraph{
		"absent":          nil,
		"no steps":        {Steps: []ContractGraphStep{}, Transitions: []ContractGraphTransition{}},
		"empty id":        {Steps: []ContractGraphStep{{ID: "", Kind: "llm"}}},
		"duplicate id":    {Steps: []ContractGraphStep{{ID: "a", Kind: "llm"}, {ID: "a", Kind: "gate"}}},
		"dangling target": {Steps: []ContractGraphStep{{ID: "a", Kind: "llm"}}, Transitions: []ContractGraphTransition{{From: "a", Outcome: "pass", To: "b"}}},
		"dangling source": {Steps: []ContractGraphStep{{ID: "a", Kind: "llm"}}, Transitions: []ContractGraphTransition{{From: "b", Outcome: "pass", To: "a"}}},
		"empty outcome":   {Steps: []ContractGraphStep{{ID: "a", Kind: "llm"}}, Transitions: []ContractGraphTransition{{From: "a", Outcome: "", To: "a"}}},
	} {
		f.pollWith(t, func(st *ContractStatus) { st.Graph = bad })
		if g := f.delegateGraph(t); g == nil || !reflect.DeepEqual(*g, *sampleGraph()) {
			t.Fatalf("%s: graph = %+v, want the previous one", name, g)
		}
	}
}
