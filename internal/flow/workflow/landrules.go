package workflow

import "fmt"

// 入れる段（pull-request の action: land）の検査（規則 7 のうち、元の定義の検査。例外の正本は internal/flow/README.md
// 「規則 7 の例外」）。
//
// 通した中身の識別（approved_ref）は、例外を除き、ゲートの解決（$gate.approved_ref）からしか入れる段へ届かない:
//   - 入れる段の with.approved_ref は $edge.<名前> でなければならず、入れる段へ入るすべての遷移は、その名前を $gate.approved_ref で渡す
//   - $gate.approved_ref を渡せる先は、入れる段の with.approved_ref だけ
//
// 例外: with.forbid_default_base がリテラルの true の入れる段（既定ブランチ宛ての PR を入れない段）は、with.approved_ref を
// $steps.<id>.<欄> でも受けてよい。ただし <id> の種類が llm で、その段へ入るすべての遷移が <id> から出るときだけ。
//
// 段の名前は書かず、種類と action で決める。
func (v *validator) landRules(g *graph) {
	reads := map[string]string{} // 入れる段の id → with.approved_ref が読む $edge の名前
	for _, s := range v.wf.Steps {
		if !IsLandStep(s) {
			continue
		}
		var b *Binding
		for _, x := range s.With {
			if x.Name == "approved_ref" {
				b = x
			}
		}
		if b == nil {
			continue // 必須の with の検査が報告済み
		}
		if r := b.Value.Ref; r != nil && r.Kind == RefSteps && refusesDefaultBase(s) {
			v.landFromCheckStep(g, s, b)
			continue
		}
		if r := b.Value.Ref; r == nil || r.Kind != RefEdge {
			v.errf(b.Line, "steps.%s.with.approved_ref: a step that lands the pull request must read it as $edge.<name>, passed by a transition leaving an input gate as $gate.approved_ref (§6.2 rule 7)", s.ID)
			continue
		}
		reads[s.ID] = b.Value.Ref.Name
		for _, e := range g.incoming(s.ID) {
			ok := false
			for _, x := range e.t.With {
				if x.Name == b.Value.Ref.Name && x.Value.Ref != nil && x.Value.Ref.Kind == RefGate && x.Value.Ref.Name == GateApprovedRef {
					ok = true
				}
			}
			if !ok {
				v.errf(e.t.Line, "steps.%s.on.%s: the transition into %q (a step that lands the pull request) must pass %s as $gate.approved_ref in its with; the identity of the approved content reaches it only from the resolution of a gate (§6.2 rule 7)", e.from, e.outcome, s.ID, b.Value.Ref.Name)
			}
		}
	}
	for _, s := range v.wf.Steps {
		for _, en := range s.On {
			eachTransition(en.T, func(t *Transition) {
				for _, b := range t.With {
					r := b.Value.Ref
					if r == nil || r.Kind != RefGate || r.Name != GateApprovedRef {
						continue
					}
					target := v.wf.Step(t.Target)
					if t.Kind != TGoto || !IsLandStep(target) || reads[t.Target] != b.Name {
						v.errf(b.Line, "steps.%s.on.%s.with.%s: $gate.approved_ref can be passed only to the with.approved_ref of a step that lands the pull request (pull-request action: land), read there as $edge.%s (§6.2 rule 7)", s.ID, en.Outcome, b.Name, b.Name)
					}
				}
			})
		}
	}
}

// landFromCheckStep は規則 7 の例外の形（既定ブランチ宛てを拒む入れる段 s が、with.approved_ref を $steps.<id>.<欄> で
// 受ける）を検査する: <id> の種類が llm で、s へ入るすべての遷移が <id> から出ること。
func (v *validator) landFromCheckStep(g *graph, s *Step, b *Binding) {
	id := b.Value.Ref.Step
	if src := v.wf.Step(id); src == nil || src.Kind != "llm" {
		v.errf(b.Line, "steps.%s.with.approved_ref: step %q is not of kind llm; a step with forbid_default_base: true that lands the pull request can read the output of an llm step only (rule 7; see internal/flow/README.md)", s.ID, id)
		return
	}
	for _, e := range g.incoming(s.ID) {
		if e.from != id {
			v.errf(e.t.Line, "steps.%s.on.%s: the transition into %q (a step that lands the pull request) does not leave step %q, whose output it reads as approved_ref; every transition into it must leave that step (rule 7; see internal/flow/README.md)", e.from, e.outcome, s.ID, id)
		}
	}
}

// landLocked は、遷移が規則 7 で付け替えられないものなら、その理由を返す（入れる段から出る遷移・$gate.approved_ref を渡す
// 遷移・既定ブランチ宛てを拒む入れる段〔規則 7 の例外の対象〕へ入る遷移）。
func landLocked(wf *Workflow, from *Step, t *Transition) string {
	if IsLandStep(from) {
		return fmt.Sprintf("leaves step %q, which lands the pull request (pull-request action: land)", from.ID)
	}
	for _, b := range t.With {
		if r := b.Value.Ref; r != nil && r.Kind == RefGate && r.Name == GateApprovedRef {
			return "passes $gate.approved_ref to a step that lands the pull request"
		}
	}
	reason := ""
	eachTransition(t, func(x *Transition) {
		switch x.Kind {
		case TStep, TGate, TGoto:
			if target := wf.Step(x.Target); reason == "" && refusesDefaultBase(target) {
				reason = fmt.Sprintf("leads to step %q, which lands the pull request and refuses the default branch (pull-request action: land, forbid_default_base: true)", target.ID)
			}
		}
	})
	return reason
}

// branchGuardLocked は、遷移が §6.2 の規則 8 で付け替えられないものなら、その理由を返す（origin のブランチを作る・消す・PR を作る段
// （ensure-base・open・retire）から出る遷移と、そこへ入る遷移）。
func branchGuardLocked(wf *Workflow, from *Step, t *Transition) string {
	if IsBranchGuardStep(from) {
		return fmt.Sprintf("leaves step %q, which creates or deletes a branch or opens a pull request (pull-request action: %s)", from.ID, from.Action)
	}
	switch t.Kind {
	case TStep, TGate, TGoto:
		if target := wf.Step(t.Target); IsBranchGuardStep(target) {
			return fmt.Sprintf("leads to step %q, which creates or deletes a branch or opens a pull request (pull-request action: %s)", target.ID, target.Action)
		}
	}
	return ""
}
