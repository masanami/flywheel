package flow

import "github.com/masanami/flywheel/internal/flow/workflow"

// contractGraph は契約の graph（任意の欄。#1694）: run が動いた定義（実行のフォルダの写し、無ければ始めたときの組み込み）の
// ステップと、ステップへ行く遷移。画面がタスクのフローの図を描く材料で、見るだけに使う。
// Steps は定義の宣言順（先頭が開始ステップ）、Transitions はステップの on の宣言順。行き先がステップでない遷移
// （fail・done）と、同じステップをやり直す retry は持たない。goto の上限や retry が尽きたときの行き先（exhausted）は、
// 同じ outcome の遷移としてもう 1 つ持つ。同じ (from, outcome, to) は 1 つにまとめる。
type contractGraph struct {
	Steps       []contractGraphStep       `json:"steps"`
	Transitions []contractGraphTransition `json:"transitions"`
}

// contractGraphStep は graph のステップ 1 つ（id と種類）。
type contractGraphStep struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// contractGraphTransition は graph の遷移 1 つ（from のステップが outcome を返したら to のステップへ）。
type contractGraphTransition struct {
	From    string `json:"from"`
	Outcome string `json:"outcome"`
	To      string `json:"to"`
}

// graphOf は定義から graph を組み立てる。定義が無ければ nil。
func graphOf(wf *workflow.Workflow) *contractGraph {
	if wf == nil || len(wf.Steps) == 0 {
		return nil
	}
	g := &contractGraph{Steps: make([]contractGraphStep, 0, len(wf.Steps)), Transitions: []contractGraphTransition{}}
	ids := make(map[string]bool, len(wf.Steps))
	for _, s := range wf.Steps {
		g.Steps = append(g.Steps, contractGraphStep{ID: s.ID, Kind: s.Kind})
		ids[s.ID] = true
	}
	seen := map[contractGraphTransition]bool{}
	add := func(from, outcome, to string) {
		tr := contractGraphTransition{From: from, Outcome: outcome, To: to}
		if !ids[to] || seen[tr] {
			return
		}
		seen[tr] = true
		g.Transitions = append(g.Transitions, tr)
	}
	for _, s := range wf.Steps {
		for _, e := range s.On {
			for t := e.T; t != nil; t = t.Exhausted {
				switch t.Kind {
				case workflow.TStep, workflow.TGoto, workflow.TGate:
					add(s.ID, e.Outcome, t.Target)
				}
			}
		}
	}
	return g
}
