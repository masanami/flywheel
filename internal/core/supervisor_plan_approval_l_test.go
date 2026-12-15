package core

// 任せるモードで、SV が大きさ L の計画の承認待ちを承認するか上げるか、承認と同じトランザクションで受け持たない受入基準を課題として起票するか
// （docs/features/delegate-mode-plan-approval.md の S1b。機能要件 7）。実ストアと、core の判断の IF の差し替えで確かめる。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// paCriteria は仕様の文書 docs/x.md の受入基準の一覧（識別 AC-1…。文は「基準 n」）。
func paCriteria(n int) map[string]any {
	items := make([]any, 0, n)
	for i := 1; i <= n; i++ {
		items = append(items, map[string]any{"id": fmt.Sprintf("AC-%d", i), "text": fmt.Sprintf("基準 %d", i)})
	}
	return map[string]any{"path": "docs/x.md", "items": items, "draft": false, "base_path": nil}
}

func paDeferred(ids ...string) []any {
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]any{"id": id, "reason": "理由-" + id})
	}
	return out
}

// paL は L の枠（100＋40）に収まる計画（実装 80・レビュー対応 30）。mut で欄を足す。
func paL(mut func(m map[string]any)) string {
	return paSpec(func(m map[string]any) {
		m["size"] = "L"
		m["budget_impl_usd"], m["budget_review_usd"] = 80.0, 30.0
		if mut != nil {
			mut(m)
		}
	})
}

// paLFileable は、受け持たない受入基準 2 件（AC-1・AC-2）を持つ、起票できる L の計画。
func paLFileable(mut func(m map[string]any)) string {
	return paL(func(m map[string]any) {
		m["acceptance_criteria"] = paCriteria(3)
		m["deferred_criteria"] = paDeferred("AC-1", "AC-2")
		m["source_issue_scope"] = "partial"
		if mut != nil {
			mut(m)
		}
	})
}

type paChallenge struct {
	ID, Title, Description, Origin, Status string
	Priority                               sql.NullString
}

// followups は元の課題 id を followup_of に持つ課題を、作った順（内部の ID の順）で返す。
func (f *planApprovalFixture) followups(t *testing.T, id string) []paChallenge {
	t.Helper()
	var out []paChallenge
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT 'C-' || id, title, description, origin, status, priority FROM challenge WHERE followup_of = ? ORDER BY id`, id)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c paChallenge
			if err := rows.Scan(&c.ID, &c.Title, &c.Description, &c.Origin, &c.Status, &c.Priority); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *planApprovalFixture) setPriority(t *testing.T, id, p string) {
	t.Helper()
	cid, _ := parseChallengeID(id)
	f.exec(t, `UPDATE challenge SET priority = ? WHERE id = ?`, p, cid)
}

func (f *planApprovalFixture) wantCalledAndApproved(t *testing.T, id string) {
	t.Helper()
	f.approve("範囲に収まる")
	f.stage(t)
	if len(f.inputs) != 1 {
		t.Fatalf("SV calls = %d, want 1", len(f.inputs))
	}
	if st := f.status(t, id); st != StatusInProgress {
		t.Fatalf("status = %s, want in_progress", st)
	}
}

// AC-c4759ef1・AC-b109f6c7・AC-8d794cf4・AC-2b5e9450: 大きさ L・枠内・仕様の文書を持たない計画を approve_plan で承認すると、課題は進行中になり、
// 承認した版のタスクが作られ、承認は plan・approved・supervisor・invoker・none で残り、対処の記録は plan_approval・approve_plan・版・executed になる。
func TestPlanApprovalSVL_WithinFrame_ApprovePlan_MovesToInProgressWithTasksAndRecords(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-plan", paL(func(m map[string]any) {
		tasks := j2TasksOf("a", "b")
		for _, tk := range tasks {
			tk.(map[string]any)["repo"], tk.(map[string]any)["operation"] = "main-repo", "impl"
		}
		m["tasks"] = tasks
	}))
	f.approve("範囲に収まる")
	res := f.stage(t)
	if len(f.inputs) != 1 || f.inputs[0].Judgment != JudgmentSV {
		t.Fatalf("SV calls = %d, want 1", len(f.inputs))
	}
	if st := f.status(t, id); st != StatusInProgress {
		t.Fatalf("status = %s, want in_progress (AC-c4759ef1)", st)
	}
	if res.SuperviseHands[HandApprovePlan] != 1 {
		t.Errorf("hands = %v, want approve_plan:1", res.SuperviseHands)
	}
	cid, _ := parseChallengeID(id)
	if got := taskRows(t, f.s, cid); len(got) != 2 || got[0].PlanVersion != 1 {
		t.Errorf("tasks = %+v, want the two tasks of version 1 (AC-b109f6c7)", got)
	}
	if got := f.approvals(t, id); len(got) != 1 || got[0] != "plan/approved/supervisor/invoker/none/1" {
		t.Errorf("approvals = %v, want one plan/approved/supervisor/invoker/none for version 1 (AC-8d794cf4)", got)
	}
	a := f.planAction(t, id)
	if a.Hand == nil || *a.Hand != HandApprovePlan || a.Result != ActionExecuted || a.PlanVersion == nil || *a.PlanVersion != 1 || a.StopKind != StopKindPlanApproval {
		t.Errorf("action = %+v, want plan_approval/approve_plan/version 1/executed (AC-2b5e9450)", a)
	}
	if got := f.followups(t, id); len(got) != 0 {
		t.Errorf("followups = %+v, want none (the plan has no deferred criteria)", got)
	}
	if got := pdAll(t, f.s); len(got) != 1 || got[0].Decision != "計画の版 1 を承認した。\n範囲に収まる" {
		t.Errorf("decisions = %+v, want one that files nothing", got)
	}
}

// AC-8cfecc91: L の見込みが L の枠を超えると呼ばない。枠ちょうど（100＋40）は呼ぶ。
func TestPlanApprovalSVL_EstimateOverLFrame_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-over", paSized("L", 120, 30))
	f.wantNotCalledAndNeedsHuman(t, id)
}

func TestPlanApprovalSVL_EstimateEqualToLFrame_IsCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-equal", paSized("L", 100, 40))
	f.wantCalledAndApproved(t, id)
}

// AC-dcdbfebb: 見込みは枠に収まっても、計画の上限が L の枠を超えるときは呼ばない。
func TestPlanApprovalSVL_BudgetLimitOverLFrame_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-limit", paL(func(m map[string]any) { m["budget_limit_usd"], m["budget_limit_reason"] = 150.0, "余裕" }))
	f.wantNotCalledAndNeedsHuman(t, id)
}

// AC-db327391: オーナーが前の版を却下した課題の、次の版の L の計画は渡さない。
func TestPlanApprovalSVL_OwnerRejectedAnEarlierVersion_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-rejected", paL(nil))
	reason := "やり直し"
	if _, _, err := f.s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: id, ExpectedVersion: f.challengeVersion(t, id),
		Decision: ApprovalDecisionRejected, Reason: &reason}, ttyAttestationForTest(t, id)); err != nil {
		t.Fatal(err)
	}
	cid, _ := parseChallengeID(id)
	setChallengeStatus(t, f.s, cid, StatusAwaitingPlanApproval)
	f.addPlan(t, id, 2, paL(nil))
	f.wantNotCalledAndNeedsHuman(t, id)
}

// AC-2a08ca90・AC-cef12f74: モードが standard・cautious のときは、L の計画に SV を呼ばない。
func TestPlanApprovalSVL_ModeStandardOrCautious_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	for _, m := range []AutonomyMode{AutonomyStandard, AutonomyCautious} {
		t.Run(string(m), func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			f.setMode(t, m)
			id := f.awaiting(t, "l-"+string(m), paL(nil))
			f.wantNotCalledAndNeedsHuman(t, id)
		})
	}
}

// AC-c62892e7: 任せる・auto_cycle が真で、SV がまだ判断していない L の対象の計画の承認待ちは supervisor_checking に入り、needs_human に入らない。
func TestOverviewPlanApproval_SizeLTarget_IsSupervisorCheckingOnly(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	if !f.agent.AutoCycle {
		t.Fatal("setup: auto_cycle must be true")
	}
	id := f.awaiting(t, "l-checking", paL(nil))
	f.wantOnlyChecking(t, id)
	fileable := f.awaiting(t, "l-checking-2", paLFileable(nil))
	f.wantOnlyChecking(t, fileable)
}

// AC-7dbbc6c1: 起票できない L の計画（partial で受け持たない受入基準が無い）は supervisor_checking に入らず、needs_human に入る。
func TestOverviewPlanApproval_UnfileableSizeL_IsNotSupervisorChecking(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-partial-empty", paL(func(m map[string]any) {
		m["source_issue_scope"] = "partial"
		m["acceptance_criteria"] = paCriteria(2)
		m["deferred_criteria"] = []any{}
	}))
	f.wantOnlyNeedsHuman(t, id)
}

// AC-ae377ac9: SV が L の計画に escalate を返すと、課題は計画の承認待ちのまま needs_human に入る。
func TestPlanApprovalSVL_Escalate_StaysAwaitingPlanApproval_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-esc", paLFileable(nil))
	f.inv.result = svResult(map[string]any{"hand": "escalate", "findings": "後回しの理由が足りない", "recommendation": "基準 2 を計画に入れる案を勧める"})
	f.stage(t)
	if st := f.status(t, id); st != StatusAwaitingPlanApproval {
		t.Errorf("status = %s, want awaiting_plan_approval", st)
	}
	needs, checking := overviewIDs(t, f.s, f.agent)
	if !needs[id] || checking[id] {
		t.Errorf("needs_human = %v, supervisor_checking = %v, want %s in needs_human", needs, checking, id)
	}
	if a := f.planAction(t, id); a.Hand == nil || *a.Hand != HandEscalate || a.Result != ActionExecuted {
		t.Errorf("action = %+v, want escalate/executed", a)
	}
	if got := f.followups(t, id); len(got) != 0 {
		t.Errorf("followups = %+v, want none (nothing is filed unless the plan is approved)", got)
	}
}

// AC-2feb60a0: 判断の間に計画の版が変わったら、L の計画への approve_plan は承認を書かず、rejected・state_changed。起票した課題も残らない。
func TestPlanApprovalSVL_PlanVersionChangesDuringJudgment_RejectedStateChanged(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-race", paLFileable(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		f.addPlan(t, id, 2, paLFileable(nil))
		cid, _ := parseChallengeID(id)
		f.exec(t, `UPDATE challenge SET version = version + 1 WHERE id = ?`, cid)
	}
	f.stage(t)
	a := f.planAction(t, id)
	if a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectStateChanged || a.PlanVersion == nil || *a.PlanVersion != 1 {
		t.Errorf("action = %+v, want rejected / state_changed for version 1", a)
	}
	if f.status(t, id) != StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 0 || len(f.followups(t, id)) != 0 {
		t.Errorf("status = %s, approvals = %v, followups = %v, want no approval and no filing", f.status(t, id), f.approvals(t, id), f.followups(t, id))
	}
}

// AC-5f6da048: L の対象の計画が受け持たない受入基準を持つとき、判断点の入力に、それらの基準の文・理由と、承認すると課題として起票されることを載せた区画が入る。
func TestPlanApprovalSVL_Input_CarriesDeferredCriteriaSection(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "l-input", paLFileable(nil))
	f.approve("ok")
	f.stage(t)
	var section *JudgmentDataSection
	for i, s := range f.inputs[0].Sections {
		if s.Label == planDeferralSectionLabel {
			section = &f.inputs[0].Sections[i]
		}
	}
	if section == nil {
		t.Fatalf("no %q section in %+v", planDeferralSectionLabel, f.inputs[0].Sections)
	}
	for _, want := range []string{"受け持たない受入基準: 2 件", "承認すると、これらは課題として起票される", "AC-1: 基準 1", "理由: 理由-AC-1", "AC-2: 基準 2", "理由: 理由-AC-2", "取り込み元の範囲: partial"} {
		if !strings.Contains(section.Content, want) {
			t.Errorf("section lacks %q:\n%s", want, section.Content)
		}
	}
	if strings.Contains(section.Content, "基準 3") {
		t.Errorf("section carries a criterion the plan covers:\n%s", section.Content)
	}
}

// 受け持たない受入基準が 0 件の L の計画の区画は、起票する課題が無いと書く（承認すると起票される、とは書かない）。
func TestPlanApprovalSVL_Input_WithoutDeferredSaysNothingIsFiled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "l-input-none", paL(nil))
	f.approve("ok")
	f.stage(t)
	for _, s := range f.inputs[0].Sections {
		if s.Label == planDeferralSectionLabel {
			if !strings.Contains(s.Content, "無い（承認しても起票する課題は無い）") || strings.Contains(s.Content, "課題として起票される") {
				t.Errorf("section = %q", s.Content)
			}
			return
		}
	}
	t.Error("no deferred criteria section for an L plan")
}

// AC-a03ab5b4: S の計画の入力に、受け持たない受入基準の区画は入らない。
func TestPlanApprovalSV_SizeS_Input_HasNoDeferredCriteriaSection(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "s-input", paSpec(func(m map[string]any) {
		m["acceptance_criteria"] = paCriteria(3)
		m["deferred_criteria"] = paDeferred("AC-1")
	}))
	f.approve("ok")
	f.stage(t)
	for _, s := range f.inputs[0].Sections {
		if s.Label == planDeferralSectionLabel || strings.Contains(s.Content, "課題として起票される") {
			t.Errorf("S input has the deferred criteria section: %+v", s)
		}
	}
}

// AC-d2b0e4a2・AC-2f5720a5・AC-7dc2e245・AC-fadf17a3・AC-a40e24fe・AC-2b6330e5・AC-351d3a4d・AC-458b1d1d・AC-fa1e360a:
// 受け持たない受入基準 2 件の L の計画を承認すると、基準ごとに課題が 1 件ずつ、deferred_criteria の並びの順に増える。
func TestPlanApprovalSVL_TwoDeferred_FilesOneChallengePerCriterion(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-file", paLFileable(nil))
	f.setPriority(t, id, "P2")
	f.wantCalledAndApproved(t, id)
	got := f.followups(t, id)
	if len(got) != 2 {
		t.Fatalf("followups = %+v, want 2 (AC-d2b0e4a2)", got)
	}
	for i, want := range []struct{ title, ac, reason string }{{"基準 1", "AC-1", "理由-AC-1"}, {"基準 2", "AC-2", "理由-AC-2"}} {
		c := got[i]
		if c.Title != want.title {
			t.Errorf("title[%d] = %q, want %q (AC-2f5720a5, in the order of deferred_criteria)", i, c.Title, want.title)
		}
		if c.Origin != "followup" || c.Status != string(StatusUnclassified) || !c.Priority.Valid || c.Priority.String != "P2" {
			t.Errorf("challenge[%d] = %+v, want origin followup, unclassified, priority P2 (AC-7dc2e245・AC-fadf17a3・AC-a40e24fe)", i, c)
		}
		for _, w := range []string{want.title, "基準の識別: " + want.ac, want.reason, "元の課題: " + id + "（計画の版 1）", "仕様の文書: docs/x.md"} {
			if !strings.Contains(c.Description, w) {
				t.Errorf("description[%d] lacks %q:\n%s (AC-351d3a4d・AC-458b1d1d)", i, w, c.Description)
			}
		}
		cid, _ := parseChallengeID(c.ID)
		orig, _ := parseChallengeID(id)
		if n := f.countRows(t, `SELECT COUNT(*) FROM challenge_dependency WHERE challenge_id = ? AND depends_on_id = ?`, cid, orig); n != 1 {
			t.Errorf("dependency of %s on %s = %d, want 1 (AC-2b6330e5)", c.ID, id, n)
		}
		if n := f.countRows(t, `SELECT COUNT(*) FROM activity WHERE entity = 'challenge' AND entity_id = ? AND action = 'create'`, cid); n != 1 {
			t.Errorf("create activities of %s = %d, want 1", c.ID, n)
		}
		if n := f.countRows(t, `SELECT COUNT(*) FROM activity WHERE entity = 'challenge' AND entity_id = ? AND action = ?`, cid, ActivityActionDepAdd); n != 1 {
			t.Errorf("dep_add activities of %s = %d, want 1", c.ID, n)
		}
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM challenge WHERE title = ?`, "l-fileのフォローアップ"); n != 0 {
		t.Errorf("「<元の課題の題名>のフォローアップ」の課題 = %d, want 0 (AC-fa1e360a)", n)
	}
}

// AC-710ae148: 「<元の課題の題名>のフォローアップ」の課題がすでにあるとき、その課題の本文と版は承認の前後で変わらない。
func TestPlanApprovalSVL_ExistingFollowupChallenge_DescriptionUnchanged(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-existing", paLFileable(nil))
	cid, _ := parseChallengeID(id)
	var fid int64
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		rec := &activityRecorder{tx: tx, at: f.s.currentTime(), actor: "tester", channel: ChannelCLI, verification: VerificationNone, insert: defaultInsertActivity}
		var err error
		fid, err = appendFollowupItems(context.Background(), tx, rec, cid, []FollowupItem{{Title: "既存の気づき"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	read := func() (string, int) {
		var d string
		var v int
		if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
			return tx.QueryRow(`SELECT description, version FROM challenge WHERE id = ?`, fid).Scan(&d, &v)
		}); err != nil {
			t.Fatal(err)
		}
		return d, v
	}
	beforeDesc, beforeVersion := read()
	f.wantCalledAndApproved(t, id)
	afterDesc, afterVersion := read()
	if beforeDesc != afterDesc || beforeVersion != afterVersion {
		t.Errorf("existing follow-up changed: %q v%d → %q v%d", beforeDesc, beforeVersion, afterDesc, afterVersion)
	}
	if n := len(f.followups(t, id)); n != 3 {
		t.Errorf("followups = %d, want the existing one plus 2 filed", n)
	}
}

// AC-6e6268ae: S の計画が受け持たない受入基準を持っていても、承認で課題は増えない。
func TestPlanApprovalSV_SizeSWithDeferred_ApprovePlan_FilesNothing(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "s-deferred", paSpec(func(m map[string]any) {
		m["acceptance_criteria"] = paCriteria(3)
		m["deferred_criteria"] = paDeferred("AC-1", "AC-2")
	}))
	f.wantCalledAndApproved(t, id)
	if got := f.followups(t, id); len(got) != 0 {
		t.Errorf("followups = %+v, want none", got)
	}
}

// AC-01e24161・AC-1bf27138: partial で受け持たない受入基準が 1 件も無い L の計画は、呼ばず、人の一覧に残り、対処の記録も増えない。
func TestPlanApprovalSVL_PartialWithoutDeferred_NotCalled_NeedsHuman_NoAction(t *testing.T) {
	t.Parallel()
	for name, mut := range map[string]func(m map[string]any){
		"empty-list":  func(m map[string]any) { m["deferred_criteria"] = []any{} },
		"no-criteria": func(m map[string]any) { delete(m, "acceptance_criteria"); delete(m, "deferred_criteria") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			id := f.awaiting(t, "l-partial-"+name, paL(func(m map[string]any) {
				m["acceptance_criteria"] = paCriteria(2)
				m["source_issue_scope"] = "partial"
				mut(m)
			}))
			f.wantNotCalledAndNeedsHuman(t, id)
			if as := f.actions(t, id); len(as) != 0 {
				t.Errorf("supervisor_actions = %+v, want none (AC-1bf27138)", as)
			}
		})
	}
}

// AC-2e9622ac: acceptance_criteria があり、根に deferred_criteria の欄が無い L の計画は、呼ばず、人の一覧に残る。null も欄が無いのと同じ。
func TestPlanApprovalSVL_CriteriaWithoutDeferredField_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	for name, mut := range map[string]func(m map[string]any){
		"missing": func(m map[string]any) { delete(m, "deferred_criteria") },
		"null":    func(m map[string]any) { m["deferred_criteria"] = nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			id := f.awaiting(t, "l-nofield-"+name, paL(func(m map[string]any) {
				m["acceptance_criteria"] = paCriteria(2)
				mut(m)
			}))
			f.wantNotCalledAndNeedsHuman(t, id)
		})
	}
}

// AC-272a80e1: deferred_criteria の要素の識別が、同じ記録の acceptance_criteria の items に無い L の計画は、呼ばず、人の一覧に残る。
func TestPlanApprovalSVL_DeferredIDNotInCriteria_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-unknown-id", paLFileable(func(m map[string]any) { m["deferred_criteria"] = paDeferred("AC-1", "AC-99") }))
	f.wantNotCalledAndNeedsHuman(t, id)
}

// AC-acc8f2c8: S の計画は、acceptance_criteria があって deferred_criteria の欄が無くても呼ばれる（S1 のまま）。
func TestPlanApprovalSV_SizeSCriteriaWithoutDeferredField_IsCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "s-nofield", paSpec(func(m map[string]any) { m["acceptance_criteria"] = paCriteria(2) }))
	f.wantCalledAndApproved(t, id)
}

// 起票できる計画の境界: whole で受け持たない受入基準が 0 件の L の計画と、acceptance_criteria を持たない partial でない L の計画は呼ばれる。
func TestPlanApprovalSVL_WholeWithEmptyDeferred_IsCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-whole", paL(func(m map[string]any) {
		m["acceptance_criteria"] = paCriteria(2)
		m["deferred_criteria"] = []any{}
		m["source_issue_scope"] = "whole"
	}))
	f.wantCalledAndApproved(t, id)
}

// AC-caf058f8・AC-3b37938e・AC-6dcb645f・AC-238f5e7b・AC-60cd3632: 残りの起票が誤りで終わると、承認は記録されず（1 件目の起票も巻き戻る）、課題は計画の承認待ちのまま
// 人の一覧に入り、対処の記録は止まり方 plan_approval・手 null・failed が 1 件だけ残り、その版は SV へ渡し直されない。
func TestPlanApprovalSVL_FilingFails_RollsBackAndLeavesOneFailedAction(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.s.fileDeferredFault = func(_ *sql.Tx, criterionID string) error {
		if criterionID == "AC-2" {
			return errors.New("injected filing failure")
		}
		return nil
	}
	id := f.awaiting(t, "l-fail", paLFileable(nil))
	f.approve("ok")
	res := f.stage(t)
	if len(f.inputs) != 1 {
		t.Fatalf("SV calls = %d, want 1", len(f.inputs))
	}
	if got := f.approvals(t, id); len(got) != 0 {
		t.Errorf("approvals = %v, want none (AC-caf058f8)", got)
	}
	if st := f.status(t, id); st != StatusAwaitingPlanApproval {
		t.Errorf("status = %s, want awaiting_plan_approval (AC-3b37938e)", st)
	}
	needs, checking := overviewIDs(t, f.s, f.agent)
	if !needs[id] || checking[id] {
		t.Errorf("needs_human = %v, supervisor_checking = %v, want %s in needs_human only (AC-6dcb645f)", needs, checking, id)
	}
	a := f.planAction(t, id)
	if a.StopKind != StopKindPlanApproval || a.Hand != nil || a.Result != ActionFailed || a.PlanVersion == nil || *a.PlanVersion != 1 || !strings.Contains(a.Findings, "残りを起票できなかった") {
		t.Errorf("action = %+v, want plan_approval / no hand / failed with 「残りを起票できなかった」 (AC-238f5e7b)", a)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM supervisor_action WHERE result = 'executed'`); n != 0 {
		t.Errorf("executed actions = %d, want 0", n)
	}
	if got := f.followups(t, id); len(got) != 0 {
		t.Errorf("followups = %+v, want none (AC-60cd3632; the first filing is rolled back too)", got)
	}
	if got := pdAll(t, f.s); len(got) != 0 {
		t.Errorf("provisional decisions = %+v, want none", got)
	}
	if res.SuperviseHands[HandApprovePlan] != 0 {
		t.Errorf("hands = %v, want no approve_plan counted", res.SuperviseHands)
	}
	f.inputs = nil
	f.stage(t)
	if len(f.inputs) != 0 || len(f.planActions(t, id)) != 1 {
		t.Errorf("calls = %d, actions = %d, want the failed version not handed to the SV again", len(f.inputs), len(f.planActions(t, id)))
	}
}

// AC-a26cdebd: L の計画の承認で、種類 approve_plan の仮決めが 1 件、承認の対処の記録の ID と大きさ L を問いに持って記録される。
func TestProvisional_ApprovePlanSizeLRecordsOneDecision(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-prov", paL(nil))
	f.wantCalledAndApproved(t, id)
	got := pdAll(t, f.s)
	if len(got) != 1 {
		t.Fatalf("decisions = %+v, want 1", got)
	}
	d, act := got[0], f.planAction(t, id)
	if d.Kind != ProvisionalKindApprovePlan || d.ChallengeID != id || d.SupervisorActionID != act.ID || !reflect.DeepEqual(d.Questions, []string{"計画の版 1（大きさ L）を承認してよいか"}) {
		t.Errorf("decision = %+v, want one approve_plan decision pointing at action %d with size L", d, act.ID)
	}
}

// AC-bda71ca0・AC-af05e964: 起票した承認の仮決めの decision は、起票した課題の ID（作った順）と「受け持たない受入基準 2 件を」を含む。
func TestProvisional_ApprovePlanSizeLDecisionNamesTheFiledChallenges(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-prov-filed", paLFileable(nil))
	f.wantCalledAndApproved(t, id)
	filed := f.followups(t, id)
	if len(filed) != 2 {
		t.Fatalf("followups = %+v, want 2", filed)
	}
	got := pdAll(t, f.s)
	if len(got) != 1 {
		t.Fatalf("decisions = %+v, want 1", got)
	}
	want := fmt.Sprintf("受け持たない受入基準 2 件を %s・%s へ起票した。", filed[0].ID, filed[1].ID)
	if !strings.Contains(got[0].Decision, want) || !strings.Contains(got[0].Decision, "受け持たない受入基準 2 件を") {
		t.Errorf("decision = %q, want it to contain %q", got[0].Decision, want)
	}
}

// AC-a2ce8a3c: L の計画を承認した段の後も、承認待ちの delete・external_send・other の不可逆操作は承認待ちのまま残り、操作の承認は増えない。
func TestPlanApprovalSVL_DelegatedMode_LeavesIrreversibleOperationsPending(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-plan", paL(nil))
	opHolder, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"delete", "external_send", "other"} {
		if _, err := f.s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: opHolder.ID, Kind: kind, Summary: "s-" + kind}); err != nil {
			t.Fatal(err)
		}
	}
	f.wantCalledAndApproved(t, id)
	if n := f.countRows(t, `SELECT COUNT(*) FROM operation WHERE state = 'pending'`); n != 3 {
		t.Errorf("pending operations = %d, want 3", n)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM approval WHERE operation_id IS NOT NULL`); n != 0 {
		t.Errorf("operation approvals = %d, want 0", n)
	}
}

// AC-ee14efae: L の計画のタスクの本文が削除・外への送信などの取り消せない操作を含んでいても、core は承認を断らず、課題は進行中になる。
func TestPlanApprovalSVL_TaskBodyWithIrreversibleOperations_IsApproved(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l-irreversible", paL(func(m map[string]any) {
		tasks := j2TasksOf("a")
		tasks[0].(map[string]any)["body"] = "本番のデータを削除し、結果を外部へ送信する"
		m["tasks"] = tasks
	}))
	f.wantCalledAndApproved(t, id)
	if a := f.planAction(t, id); a.Result != ActionExecuted || a.Hand == nil || *a.Hand != HandApprovePlan {
		t.Errorf("action = %+v, want approve_plan/executed", a)
	}
}

// loadPlanDeferral の規則を表で確かめる（起票できる計画か・読んだ材料）。
func TestLoadPlanDeferral_Table(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		mut  func(m map[string]any)
		ok   bool
		ids  []string
	}{
		{"no criteria, no deferred", nil, true, nil},
		{"criteria, empty deferred", func(m map[string]any) { m["acceptance_criteria"] = paCriteria(2); m["deferred_criteria"] = []any{} }, true, nil},
		{"criteria, deferred", func(m map[string]any) {
			m["acceptance_criteria"] = paCriteria(2)
			m["deferred_criteria"] = paDeferred("AC-2", "AC-1")
		}, true, []string{"AC-2", "AC-1"}},
		{"criteria, no deferred field", func(m map[string]any) { m["acceptance_criteria"] = paCriteria(2) }, false, nil},
		{"criteria, null deferred", func(m map[string]any) { m["acceptance_criteria"] = paCriteria(2); m["deferred_criteria"] = nil }, false, nil},
		{"unknown id", func(m map[string]any) {
			m["acceptance_criteria"] = paCriteria(2)
			m["deferred_criteria"] = paDeferred("AC-3")
		}, false, nil},
		{"deferred without criteria", func(m map[string]any) { m["deferred_criteria"] = paDeferred("AC-1") }, false, nil},
		{"partial without deferred", func(m map[string]any) { m["source_issue_scope"] = "partial" }, false, nil},
		{"whole without deferred", func(m map[string]any) { m["source_issue_scope"] = "whole" }, true, nil},
		{"criteria with zero items", func(m map[string]any) {
			m["acceptance_criteria"] = map[string]any{"path": "docs/x.md", "items": []any{}}
			m["deferred_criteria"] = []any{}
		}, false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, ok := loadPlanDeferral(paL(tc.mut))
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			var ids []string
			for _, c := range d.Deferred {
				ids = append(ids, c.ID)
			}
			if ok && !reflect.DeepEqual(ids, tc.ids) {
				t.Errorf("deferred ids = %v, want %v", ids, tc.ids)
			}
		})
	}
	if _, ok := loadPlanDeferral("not json"); ok {
		t.Error("a broken record must not be fileable")
	}
}
