package core

import (
	"context"
	"testing"
)

// 任せるモードで SV がまだ判断していない計画の承認待ちを、一覧のどちらへ振り分けるか（overview の振り分け）。
// 実ストアと、core の判断の IF の差し替えで確かめる。対象の条件は SV の出番の選び方と同じ関数で判定する。

func (f *planApprovalFixture) wantOnlyChecking(t *testing.T, id string) {
	t.Helper()
	needs, checking := overviewIDs(t, f.s, f.agent)
	if needs[id] || !checking[id] {
		t.Errorf("needs_human = %v, supervisor_checking = %v, want %s in supervisor_checking only", needs, checking, id)
	}
}

func (f *planApprovalFixture) wantOnlyNeedsHuman(t *testing.T, id string) {
	t.Helper()
	needs, checking := overviewIDs(t, f.s, f.agent)
	if !needs[id] || checking[id] {
		t.Errorf("needs_human = %v, supervisor_checking = %v, want %s in needs_human only", needs, checking, id)
	}
}

// AC-24eb362a: 任せる・auto_cycle が真で、SV がまだ判断していない S・M の対象の計画の承認待ちは supervisor_checking に入り、needs_human に入らない。
func TestOverviewPlanApproval_UnjudgedTarget_IsSupervisorCheckingOnly(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	s := f.awaiting(t, "size-s", paSpec(nil))
	m := f.awaiting(t, "size-m", paSized("M", 20, 10))
	f.wantOnlyChecking(t, s)
	f.wantOnlyChecking(t, m)
	ov, err := f.s.GetOverviewFor(context.Background(), f.agent)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.NeedsHumanChallenges) != 0 || len(ov.SupervisorCheckingChallenges) != 2 {
		t.Errorf("needs_human = %d, supervisor_checking = %d, want 0 and 2", len(ov.NeedsHumanChallenges), len(ov.SupervisorCheckingChallenges))
	}
	// 通知・進み具合・停滞の判定は NeedsHumanChallenges を読むので、人の待ちに出ない（AC-dd1f4dd8 の core 側）。
	if _, ok := ov.Waiting.Challenges[s]; ok {
		t.Errorf("waiting.challenges has %s, want it absent", s)
	}
}

// 対象でない計画（L の枠超過・S の枠超過・モードが任せるでない・オーナーが手を入れた課題）は、auto_cycle が真でも needs_human のまま。
func TestOverviewPlanApproval_NotTarget_StaysNeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	l := f.awaiting(t, "size-l-over", paSized("L", 120, 30)) // L の枠は 100＋40。見込み 150 は超える
	over := f.awaiting(t, "over", paSized("S", 40, 20))
	f.wantOnlyNeedsHuman(t, l)
	f.wantOnlyNeedsHuman(t, over)
	f.setMode(t, AutonomyStandard)
	ok := f.awaiting(t, "standard", paSpec(nil))
	f.wantOnlyNeedsHuman(t, ok)
}

// AC-81cff368: auto_cycle が偽のとき、SV がまだ判断していない S の対象の計画の承認待ちは needs_human に入り、supervisor_checking に入らない。
func TestOverviewPlanApproval_AutoCycleOff_IsNeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "no-auto", paSpec(nil))
	f.wantOnlyChecking(t, id)
	f.agent.AutoCycle = false
	f.wantOnlyNeedsHuman(t, id)
}

// AC-0d2489c5: サイクルの費用の上限で SV の判断点を起動できなかった対象は needs_human に入り、supervisor_checking に入らない（判断前は checking）。
func TestOverviewPlanApproval_CycleBudgetExhausted_IsNeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.cycle = f.j6Fixture.cycle(t, 0.001)
	id := f.awaiting(t, "budget", paSpec(nil))
	f.wantOnlyChecking(t, id)
	if _, err := f.s.superviseStage(context.Background(), CycleRunInput{AgentDecl: f.pinned(), Invoker: f.inv}, f.cycle, NewJudgmentCycle(f.cycle)); err != nil {
		t.Fatal(err)
	}
	f.wantFailedRecord(t, id)
	f.wantOnlyNeedsHuman(t, id)
}

// AC-e9addc4b: 利用上限に当たって SV の判断点が判断できなかった対象は needs_human に入り、supervisor_checking に入らない。
func TestOverviewPlanApproval_RateLimited_IsNeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "rate", paSpec(nil))
	f.wantOnlyChecking(t, id)
	f.inv.result = JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}
	if _, err := f.s.superviseStage(context.Background(), CycleRunInput{AgentDecl: f.pinned(), Invoker: f.inv}, f.cycle, NewJudgmentCycle(f.cycle)); err != nil {
		t.Fatal(err)
	}
	f.wantFailedRecord(t, id)
	f.wantOnlyNeedsHuman(t, id)
}

// 上げた（escalate）版は、auto_cycle が偽でも真でも needs_human に入る。承認した課題は計画の承認待ちでなくなり、どちらにも入らない。
func TestOverviewPlanApproval_EscalatedAndApproved(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "esc", paSpec(nil))
	f.inv.result = svResult(map[string]any{"hand": "escalate", "findings": "確かめた", "recommendation": "分ける"})
	f.stage(t)
	f.wantOnlyNeedsHuman(t, id)
	f.agent.AutoCycle = false
	f.wantOnlyNeedsHuman(t, id)

	g := newPlanApprovalFixture(t)
	ok := g.awaiting(t, "ok", paSpec(nil))
	g.approve("確かめた")
	g.stage(t)
	needs, checking := overviewIDs(t, g.s, g.agent)
	if needs[ok] || checking[ok] {
		t.Errorf("approved: needs_human = %v, supervisor_checking = %v, want %s in neither", needs, checking, ok)
	}
}
