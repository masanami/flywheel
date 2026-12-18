package core

// 任せるモードで、スーパーバイザーが計画を承認してよいかを、承認の前の 3 回の読み込み（1 件ごと・承認の直前・書き込みの中）で読んだ
// 宣言の大きさごとの枠とモードで決める（docs/features/settings-apply-to-running-cycle.md §計画の承認・§宣言を読めないとき）。
// 途中の変更は、偽の判断点が呼ばれた所で宣言のファイルを書き換えて作る。

import (
	"fmt"
	"testing"
)

// paDeclared は、任せるモードで、S の枠を impl＋review にした宣言の本文（M・L は既定に近い値）。paSpec の計画は実装 10＋レビュー対応 5 で、S の枠ちょうど。
func paDeclared(sImpl, sReview float64) string {
	return fmt.Sprintf(`{"version":1,"autonomy":"delegated","size_budgets_usd":{"S":{"impl":%s,"review":%s},"M":{"impl":50,"review":30},"L":{"impl":100,"review":40}}}`,
		trimFloat(sImpl), trimFloat(sReview))
}

// stageAsIs は、f.agent を宣言のファイルへ置かずに、そのままサイクルの始めの宣言として段を回す。
func (f *planApprovalFixture) stageAsIs(t *testing.T) CyclePhaseResult {
	return f.svFixture.stageAsIs(t)
}

// AC-980e5c87: 枠を変えた後に承認の判断を始める計画は、新しい枠で収まるかが決まる。枠ちょうどなら渡り、0.01 USD 超えると渡らない。
func TestPlanApprovalLive_TheFrameReadWhenDecidingDecidesWhetherThePlanIsHandedToTheSupervisor(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		declared string
		approved bool
	}{
		{"lowered below the plan", paDeclared(10, 4.99), false},
		{"exactly the plan", paDeclared(10, 5), true},
		{"raised above the plan", paDeclared(20, 10), true},
		{"over by 0.01 USD", paDeclared(9.99, 5), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			id := f.awaiting(t, "frame", paSpec(nil))
			f.approve("ok")
			writeAgentJSONAt(t, f.s.Workspace(), c.declared)
			before := *f.agent
			f.stageAsIs(t)
			if c.approved {
				if f.status(t, id) == StatusAwaitingPlanApproval || len(f.inputs) != 1 || len(f.approvals(t, id)) != 1 {
					t.Errorf("status = %s, calls = %d, approvals = %v, want approved", f.status(t, id), len(f.inputs), f.approvals(t, id))
				}
			} else if f.status(t, id) != StatusAwaitingPlanApproval || len(f.inputs) != 0 || len(f.approvals(t, id)) != 0 || len(f.planActions(t, id)) != 0 {
				t.Errorf("status = %s, calls = %d, approvals = %v, actions = %v, want it left awaiting the owner", f.status(t, id), len(f.inputs), f.approvals(t, id), f.planActions(t, id))
			}
			if before.SizeBudgetsUSD != f.agent.SizeBudgetsUSD {
				t.Errorf("サイクルが持つ宣言の枠が書き換わった: %+v", f.agent.SizeBudgetsUSD)
			}
		})
	}
}

// AC-980e5c87: 判断を始めた後・承認の前に枠を下げたら、承認せず（rejected・state_changed）、承認の行を残さず、計画は承認待ちに残る。
func TestPlanApprovalLive_FrameLoweredDuringTheJudgmentIsNotApproved(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "lowered-during", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		writeAgentJSONAt(t, f.s.Workspace(), paDeclared(10, 4))
	}
	f.stageAsIs(t)
	if a := f.planAction(t, id); a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectStateChanged {
		t.Errorf("action = %+v, want rejected / state_changed", a)
	}
	if f.status(t, id) != StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 0 || f.countRows(t, `SELECT COUNT(*) FROM task`) != 0 {
		t.Errorf("status = %s, approvals = %v, want no approval and no task", f.status(t, id), f.approvals(t, id))
	}
}

// AC-980e5c87: 判断を始めた後に枠を上げても、承認は成立する（枠の判定の条件を増やしただけで、緩めない）。
func TestPlanApprovalLive_FrameRaisedDuringTheJudgmentStillApproves(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "raised-during", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		writeAgentJSONAt(t, f.s.Workspace(), paDeclared(30, 25))
	}
	f.stageAsIs(t)
	if f.status(t, id) == StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 1 {
		t.Errorf("status = %s, approvals = %v, want approved", f.status(t, id), f.approvals(t, id))
	}
}

// AC-980e5c87: 2 件のうち 1 件目の判断中に枠を下げると、2 件目は判断点を呼ばず、人の承認待ちに残る。
func TestPlanApprovalLive_FrameLoweredDuringTheFirstJudgmentLeavesTheSecondForTheOwner(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	first := f.awaiting(t, "first", paSpec(nil))
	second := f.awaiting(t, "second", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		if len(f.inputs) == 1 {
			writeAgentJSONAt(t, f.s.Workspace(), paDeclared(10, 4))
		}
	}
	f.stageAsIs(t)
	if len(f.inputs) != 1 {
		t.Errorf("SV calls = %d, want 1（2 件目は呼ばない）", len(f.inputs))
	}
	for _, id := range []string{first, second} {
		if f.status(t, id) != StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 0 {
			t.Errorf("%s: status = %s, approvals = %v, want it left awaiting the owner", id, f.status(t, id), f.approvals(t, id))
		}
	}
	if len(f.planActions(t, second)) != 0 {
		t.Errorf("second plan actions = %+v, want none", f.planActions(t, second))
	}
}

// AC-6ed8e663: 標準で始めて任せるへ変えると、次の承認待ちはスーパーバイザーへ渡る。任せるで始めて標準へ変えると、渡らない。
func TestPlanApprovalLive_ModeReadWhenDecidingDecidesWhoGetsThePlan(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		start    AutonomyMode
		file     string
		approved bool
	}{
		{"standard to delegated", AutonomyStandard, `{"version":1,"autonomy":"delegated"}`, true},
		{"delegated to standard", AutonomyDelegated, `{"version":1,"autonomy":"standard"}`, false},
		{"delegated to cautious", AutonomyDelegated, `{"version":1,"autonomy":"cautious"}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			f.setMode(t, c.start)
			id := f.awaiting(t, "mode", paSpec(nil))
			f.approve("ok")
			writeAgentJSONAt(t, f.s.Workspace(), c.file)
			f.stageAsIs(t)
			got := f.status(t, id) != StatusAwaitingPlanApproval
			if got != c.approved || (!c.approved && (len(f.inputs) != 0 || len(f.planActions(t, id)) != 0)) {
				t.Errorf("approved = %v, calls = %d, actions = %v, want approved = %v", got, len(f.inputs), f.planActions(t, id), c.approved)
			}
		})
	}
}

// AC-dd8b90f7: 宣言を読めない間は承認しない（判断点を呼ぶ前）。最後に読めた値が任せるでも、判断点を呼ばず、記録も残さず、計画は承認待ちに残る。
// 直れば次の段で渡る。
func TestPlanApprovalLive_UnreadableBeforeTheCallIsNotApprovedAndRepairedIsApproved(t *testing.T) {
	t.Parallel()
	for name, broken := range liveBreakages {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			id := f.awaiting(t, "unreadable-before", paSpec(nil))
			f.approve("ok")
			_ = f.s.liveDeclaration(f.agent) // 最後に読めた値は任せる
			writeAgentJSONAt(t, f.s.Workspace(), broken)
			f.stageAsIs(t)
			if len(f.inputs) != 0 || f.status(t, id) != StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 0 || len(f.planActions(t, id)) != 0 {
				t.Fatalf("calls = %d, status = %s, approvals = %v, actions = %v, want nothing done", len(f.inputs), f.status(t, id), f.approvals(t, id), f.planActions(t, id))
			}
			writeAgentJSONAt(t, f.s.Workspace(), `{"version":1,"autonomy":"delegated"}`)
			f.stageAsIs(t)
			if f.status(t, id) == StatusAwaitingPlanApproval || len(f.inputs) != 1 {
				t.Errorf("after the repair: status = %s, calls = %d, want approved", f.status(t, id), len(f.inputs))
			}
		})
	}
}

// AC-dd8b90f7: 判断点を呼んでいる間に宣言を読めなくなったら、最後に読めた値が任せるでも承認しない（3 通りの壊し方）。
func TestPlanApprovalLive_UnreadableDuringTheJudgmentIsNotApproved(t *testing.T) {
	t.Parallel()
	for name, broken := range liveBreakages {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			id := f.awaiting(t, "unreadable-during", paSpec(nil))
			f.approve("ok")
			f.inv.onInvoke = func(in JudgmentLaunchInput) {
				f.inputs = append(f.inputs, in)
				_ = f.s.liveDeclaration(f.agent)
				writeAgentJSONAt(t, f.s.Workspace(), broken)
			}
			f.stageAsIs(t)
			if a := f.planAction(t, id); a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectStateChanged {
				t.Errorf("action = %+v, want rejected / state_changed", a)
			}
			if f.status(t, id) != StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 0 {
				t.Errorf("status = %s, approvals = %v, want it left awaiting", f.status(t, id), f.approvals(t, id))
			}
		})
	}
}
