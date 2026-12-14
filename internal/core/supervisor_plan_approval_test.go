package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 任せるモード（agent.json の autonomy が delegated）で、SV が S/M の計画の承認待ちを承認するか上げるかを決める出番（止まり方 plan_approval）。
// 実ストア（t.TempDir() の SQLite）と、core の JudgmentInvoker の差し替え（偽の判断の IF）で出力を与えて確かめる。

type planApprovalFixture struct {
	*svFixture
}

func newPlanApprovalFixture(t *testing.T) *planApprovalFixture {
	t.Helper()
	f := &planApprovalFixture{svFixture: newSVFixture(t)}
	f.setMode(t, AutonomyDelegated)
	return f
}

// setMode は agent.json と、サイクルの始めに読んだ宣言（f.agent）のモードを m にする。
func (f *planApprovalFixture) setMode(t *testing.T, m AutonomyMode) {
	t.Helper()
	writeAgentJSONAt(t, f.s.Workspace(), fmt.Sprintf(`{"version": 1, "autonomy": %q}`, string(m)))
	f.agent.Autonomy = m
}

// paSpec は S の枠に収まる計画の構造化した出力（実装 10・レビュー対応 5。S の枠は 30＋25）。
func paSpec(mut func(m map[string]any)) string {
	return planSpec(func(m map[string]any) {
		m["size"] = "S"
		m["budget_impl_usd"], m["budget_review_usd"] = 10.0, 5.0
		if mut != nil {
			mut(m)
		}
	})
}

func paSized(size string, impl, review float64) string {
	return paSpec(func(m map[string]any) {
		m["size"] = size
		m["budget_impl_usd"], m["budget_review_usd"] = impl, review
	})
}

// awaiting は計画の承認待ちの課題（版 1 の計画は spec）を作り、課題の ID を返す。
func (f *planApprovalFixture) awaiting(t *testing.T, title, spec string) string {
	t.Helper()
	ch, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: title, Description: "DESC-" + title, DoneCriteria: "DC-" + title})
	if err != nil {
		t.Fatal(err)
	}
	cid, _ := parseChallengeID(ch.ID)
	setChallengeStatus(t, f.s, cid, StatusAwaitingPlanApproval)
	f.addPlan(t, ch.ID, 1, spec)
	return ch.ID
}

func (f *planApprovalFixture) addPlan(t *testing.T, id string, version int, spec string) {
	t.Helper()
	cid, _ := parseChallengeID(id)
	var specArg any
	if spec != "" {
		specArg = spec
	}
	f.exec(t, `INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (?, ?, ?, '2026-09-25T00:00:00.000Z', ?)`,
		cid, version, fmt.Sprintf("PLAN-BODY-%d", version), specArg)
}

func (f *planApprovalFixture) status(t *testing.T, id string) Status {
	t.Helper()
	d, err := f.s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d.Status
}

// planActions はその課題の、止まり方 plan_approval の対処の記録。
func (f *planApprovalFixture) planActions(t *testing.T, id string) []SupervisorAction {
	t.Helper()
	var out []SupervisorAction
	for _, a := range f.actions(t, id) {
		if a.StopKind == StopKindPlanApproval {
			out = append(out, a)
		}
	}
	return out
}

func (f *planApprovalFixture) planAction(t *testing.T, id string) SupervisorAction {
	t.Helper()
	as := f.planActions(t, id)
	if len(as) != 1 {
		t.Fatalf("plan_approval actions of %s = %+v, want exactly 1", id, as)
	}
	return as[0]
}

func (f *planApprovalFixture) approvals(t *testing.T, id string) []string {
	t.Helper()
	cid, _ := parseChallengeID(id)
	var out []string
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT kind || '/' || decision || '/' || actor || '/' || channel || '/' || verification || '/' || COALESCE(plan_version, 0) FROM approval WHERE challenge_id = ? ORDER BY id`, cid)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				return err
			}
			out = append(out, s)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *planApprovalFixture) countRows(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error { return tx.QueryRow(q, args...).Scan(&n) }); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *planApprovalFixture) approve(note string) {
	f.inv.result = svResult(map[string]any{"hand": "approve_plan", "note": note, "findings": "計画を読んだ", "recommendation": ""})
}

func (f *planApprovalFixture) challengeVersion(t *testing.T, id string) int {
	t.Helper()
	d, err := f.s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d.Version
}

// wantNotCalledAndNeedsHuman は、SV が呼ばれず、課題が計画の承認待ちのまま人の一覧（needs_human）に出ていることを確かめる。
func (f *planApprovalFixture) wantNotCalledAndNeedsHuman(t *testing.T, id string) {
	t.Helper()
	f.stage(t)
	if len(f.inputs) != 0 {
		t.Errorf("SV calls = %d, want 0", len(f.inputs))
	}
	if st := f.status(t, id); st != StatusAwaitingPlanApproval {
		t.Errorf("status = %s, want awaiting_plan_approval", st)
	}
	if as := f.planActions(t, id); len(as) != 0 {
		t.Errorf("plan_approval actions = %+v, want none", as)
	}
	needs, checking := overviewIDs(t, f.s, f.agent)
	if !needs[id] || checking[id] {
		t.Errorf("needs_human = %v, supervisor_checking = %v, want %s in needs_human only", needs, checking, id)
	}
}

// AC-34d8f8e4・AC-b109f6c7・AC-b2b89078・AC-29b6b562: 大きさ S で枠内の計画を approve_plan で承認すると、課題は進行中になり、承認した版のタスクが作られ、
// 承認は種類 plan・決定 approved・回答した者 supervisor・経路 invoker・方式 none で残り、対処の記録は plan_approval・approve_plan・版・executed・保留なし。
func TestPlanApprovalSV_SizeS_WithinFrame_ApprovePlan_MovesToInProgress(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "s-plan", paSpec(nil))
	f.approve("範囲と達成条件に収まる")
	res := f.stage(t)
	if len(f.inputs) != 1 || f.inputs[0].Judgment != JudgmentSV {
		t.Fatalf("SV calls = %d, want 1", len(f.inputs))
	}
	if st := f.status(t, id); st != StatusInProgress {
		t.Fatalf("status = %s, want in_progress", st)
	}
	if res.SuperviseProcessed != 1 || res.SuperviseHands[HandApprovePlan] != 1 {
		t.Errorf("processed = %d, hands = %v, want 1 and approve_plan:1", res.SuperviseProcessed, res.SuperviseHands)
	}
	if got := f.approvals(t, id); len(got) != 1 || got[0] != "plan/approved/supervisor/invoker/none/1" {
		t.Errorf("approvals = %v, want one plan/approved/supervisor/invoker/none for version 1 (AC-b2b89078)", got)
	}
	a := f.planAction(t, id)
	if a.Hand == nil || *a.Hand != HandApprovePlan || a.Result != ActionExecuted || a.PlanVersion == nil || *a.PlanVersion != 1 || a.HoldID != nil || a.TaskID != nil ||
		a.RunID == nil || a.Recommendation != "" || a.Note != "範囲と達成条件に収まる" || a.CycleID != f.cycle {
		t.Errorf("action = %+v, want plan_approval/approve_plan/version 1/executed with no hold, task or recommendation (AC-29b6b562)", a)
	}
	if n, ch := f.superviseActivities(t, id); n != 1 || ch != "invoker" {
		t.Errorf("supervise activities = %d (channel %q), want 1 (invoker)", n, ch)
	}
}

func TestPlanApprovalSV_ApprovePlan_CreatesTheTasksOfTheApprovedVersion(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "tasks", paSpec(func(m map[string]any) {
		tasks := j2TasksOf("a", "b")
		for _, tk := range tasks {
			tk.(map[string]any)["repo"], tk.(map[string]any)["operation"] = "main-repo", "impl"
		}
		m["tasks"] = tasks
	}))
	f.approve("ok")
	f.stage(t)
	cid, _ := parseChallengeID(id)
	got := taskRows(t, f.s, cid)
	if len(got) != 2 || got[0].Title != "タスク a" || got[1].Title != "タスク b" || got[0].PlanVersion != 1 {
		t.Errorf("tasks = %+v, want the two tasks of version 1 (AC-b109f6c7)", got)
	}
}

func TestPlanApprovalSV_SizeM_WithinFrame_ApprovePlan_MovesToInProgress(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "m-plan", paSized("M", 40, 25)) // M の枠は 50＋30。S の枠（55）なら超える見込み 65 でも、M なら収まる
	f.approve("ok")
	f.stage(t)
	if len(f.inputs) != 1 || f.status(t, id) != StatusInProgress {
		t.Errorf("calls = %d, status = %s, want 1 and in_progress (AC-01de3bbb)", len(f.inputs), f.status(t, id))
	}
}

// AC-46cb25f6: 答えの無い論点の問いには推奨の選択肢が、回答した者 supervisor で記録される。答え済みの問いは足さない。
func TestPlanApprovalSV_UnansweredQuestion_RecordsTheRecommendedChoiceBySupervisor(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	opt := func(l string) map[string]any { return map[string]any{"label": l, "example": nil} }
	id := f.awaiting(t, "q", paSpec(func(m map[string]any) {
		m["topics"] = []any{map[string]any{"title": "T", "decision": "", "questions": []any{
			map[string]any{"question": "一つ目", "options": []any{opt("A"), opt("B")}, "recommended": 2},
			map[string]any{"question": "二つ目", "options": []any{opt("X"), opt("Y")}, "recommended": 1},
		}}}
	}))
	cid, _ := parseChallengeID(id)
	one := int64(1)
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := recordPlanAnswer(context.Background(), tx, PlanAnswerInput{ChallengeID: cid, PlanVersion: 1, QuestionNumber: 1, Choice: &one,
			Actor: "alice", Channel: ChannelCLI, Verification: VerificationTTYConfirm}, f.s.currentTime())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.approve("推奨で足りる")
	f.stage(t)
	var answers []PlanAnswer
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		answers, err = listPlanAnswers(context.Background(), tx, cid, 1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(answers) != 2 {
		t.Fatalf("answers = %+v, want 2", answers)
	}
	if a := answers[0]; a.Actor != "alice" || a.Recommended || a.Choice == nil || *a.Choice != 1 {
		t.Errorf("answered question changed: %+v", a)
	}
	if a := answers[1]; a.Actor != supervisorActorName || !a.Recommended || a.Choice == nil || *a.Choice != 1 || a.Channel != ChannelInvoker || a.Verification != VerificationNone {
		t.Errorf("unanswered question = %+v, want the recommended choice (1) by supervisor via invoker/none (AC-46cb25f6)", a)
	}
}

// 入力: 止まり方・計画の本文・大きさと枠・タスク・問いと推奨・選べる手（承認と上げるだけ）を渡す。
func TestPlanApprovalSV_Input_CarriesThePlanAndOffersOnlyTheTwoHands(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	opt := func(l string) map[string]any { return map[string]any{"label": l, "example": nil} }
	f.awaiting(t, "input", paSpec(func(m map[string]any) {
		m["topics"] = []any{map[string]any{"title": "T", "decision": "", "questions": []any{map[string]any{"question": "どちら？", "options": []any{opt("A"), opt("B")}, "recommended": 2}}}}
	}))
	f.approve("ok")
	f.stage(t)
	var b strings.Builder
	for _, s := range f.inputs[0].Sections {
		b.WriteString(s.Label + "\n" + s.Content + "\n")
	}
	text := b.String()
	for _, want := range []string{"止まり方: plan_approval", "版 1", "大きさ S", "PLAN-BODY-1", "DC-input", "タスク t1", "Q1. どちら？", "2. B（推奨）", "- approve_plan:", "- escalate:"} {
		if !strings.Contains(text, want) {
			t.Errorf("input lacks %q:\n%s", want, text)
		}
	}
	for _, not := range []string{"- answer:", "- defer:", "- reverify:", "- replan:"} {
		if strings.Contains(text, not) {
			t.Errorf("input offers %q", not)
		}
	}
}

// AC-7d452724・AC-ec3daab2: 大きさが L・null のときは SV を呼ばず、人の一覧に出る。
func TestPlanApprovalSV_SizeL_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "l", paSized("L", 10, 5))
	f.wantNotCalledAndNeedsHuman(t, id)
}

func TestPlanApprovalSV_SizeNull_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "null", paSpec(func(m map[string]any) { m["size"] = nil }))
	f.wantNotCalledAndNeedsHuman(t, id)
}

// 構造化した出力の無い計画（人が登録した計画）・JSON でない spec も対象外。
func TestPlanApprovalSV_PlanWithoutStructuredSpec_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "nospec", "")
	f.wantNotCalledAndNeedsHuman(t, id)
}

// AC-8ca78b23: モードが標準のときは、S の計画でも SV を呼ばない。
func TestPlanApprovalSV_ModeStandard_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.setMode(t, AutonomyStandard)
	id := f.awaiting(t, "std", paSpec(nil))
	f.wantNotCalledAndNeedsHuman(t, id)
}

// AC-0630b4d0（仕様の書き直しに合わせ、モードが控えめの行として）: supervisor が偽で autonomy が無い宣言（モード cautious）では SV を呼ばない。
func TestPlanApprovalSV_ModeCautious_SupervisorFalseWithoutAutonomy_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	writeAgentJSONAt(t, f.s.Workspace(), `{"version": 1, "supervisor": false}`)
	f.agent.Autonomy, f.agent.Supervisor = "", false
	if f.agent.Mode() != AutonomyCautious {
		t.Fatalf("mode = %s, want cautious", f.agent.Mode())
	}
	id := f.awaiting(t, "cautious", paSpec(nil))
	f.approve("ok")
	res := f.stage(t)
	if len(f.inputs) != 0 || !res.Skipped || f.status(t, id) != StatusAwaitingPlanApproval {
		t.Errorf("calls = %d, skipped = %v, status = %s, want 0, true, awaiting_plan_approval", len(f.inputs), res.Skipped, f.status(t, id))
	}
	if needs, _ := overviewIDs(t, f.s, f.agent); !needs[id] {
		t.Errorf("needs_human = %v, want %s", needs, id)
	}
}

// 優先の向き: autonomy が delegated なら、supervisor が偽でも宣言の誤りにならず、モードは任せる（SV を呼ぶ）。
func TestPlanApprovalSV_AutonomyDelegatedOverridesSupervisorFalse_IsCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	writeAgentJSONAt(t, f.s.Workspace(), `{"version": 1, "autonomy": "delegated", "supervisor": false}`)
	f.agent.Autonomy, f.agent.Supervisor = AutonomyDelegated, false
	id := f.awaiting(t, "override", paSpec(nil))
	f.approve("ok")
	f.stage(t)
	if len(f.inputs) != 1 || f.status(t, id) != StatusInProgress {
		t.Errorf("calls = %d, status = %s, want 1 and in_progress", len(f.inputs), f.status(t, id))
	}
}

// AC-e3f12243: 見込みが枠を超える（1 マイクロ USD でも）と呼ばない。枠ちょうどは呼ぶ（超えないので）。
func TestPlanApprovalSV_EstimateOverSizeFrame_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "over", paSized("S", 30, 25.000001))
	f.wantNotCalledAndNeedsHuman(t, id)
}

func TestPlanApprovalSV_EstimateEqualToFrame_IsCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "equal", paSized("S", 30, 25))
	f.approve("ok")
	f.stage(t)
	if len(f.inputs) != 1 || f.status(t, id) != StatusInProgress {
		t.Errorf("calls = %d, status = %s, want 1 and in_progress", len(f.inputs), f.status(t, id))
	}
}

// 見込みが計画に無いとき、大きさの既定の枠から解決する（既定は枠ちょうどなので呼ぶ）。
func TestPlanApprovalSV_EstimateFromTheSizeDefaults_IsCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "defaults", paSpec(func(m map[string]any) { m["budget_impl_usd"], m["budget_review_usd"] = nil, nil }))
	f.approve("ok")
	f.stage(t)
	if len(f.inputs) != 1 {
		t.Errorf("calls = %d, want 1", len(f.inputs))
	}
}

// AC-c5375e4d: 見込みは枠に収まっても、計画の上限が枠を超えるときは呼ばない。上限＝枠ちょうどは呼ぶ。
func TestPlanApprovalSV_BudgetLimitOverSizeFrame_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "limit", paSpec(func(m map[string]any) { m["budget_limit_usd"], m["budget_limit_reason"] = 55.01, "余裕" }))
	f.wantNotCalledAndNeedsHuman(t, id)
}

func TestPlanApprovalSV_BudgetLimitEqualToFrame_IsCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "limit-eq", paSpec(func(m map[string]any) { m["budget_limit_usd"], m["budget_limit_reason"] = 55.0, "余裕" }))
	f.approve("ok")
	f.stage(t)
	if len(f.inputs) != 1 {
		t.Errorf("calls = %d, want 1", len(f.inputs))
	}
}

// AC-6e422352: オーナーが前の版を却下した課題の次の版は、SV へ渡さない。
func TestPlanApprovalSV_OwnerRejectedAnEarlierVersion_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "rejected", paSpec(nil))
	reason := "やり直し"
	if _, _, err := f.s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: id, ExpectedVersion: f.challengeVersion(t, id),
		Decision: ApprovalDecisionRejected, Reason: &reason}, ttyAttestationForTest(t, id)); err != nil {
		t.Fatal(err)
	}
	cid, _ := parseChallengeID(id)
	setChallengeStatus(t, f.s, cid, StatusAwaitingPlanApproval)
	f.addPlan(t, id, 2, paSpec(nil))
	f.wantNotCalledAndNeedsHuman(t, id)
}

// AC-299716c3: オーナーが作り直しの印つきで保留へ回答した課題の、作り直された計画は渡さない。SV 自身の作り直しの回答は数えない。
func TestPlanApprovalSV_OwnerAnsweredWithReplan_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "replan", paSpec(nil))
	cid, _ := parseChallengeID(id)
	f.exec(t, `INSERT INTO hold (challenge_id, question, from_status, raised_at, answer, answered_at, answered_by, replan) VALUES (?, 'q', 'in_progress', '2026-09-26T00:00:00.000Z', 'a', '2026-09-26T00:00:01.000Z', 'alice', 1)`, cid)
	f.wantNotCalledAndNeedsHuman(t, id)
}

func TestPlanApprovalSV_SupervisorsOwnReplanAnswer_DoesNotCountAsTheOwners(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "sv-replan", paSpec(nil))
	cid, _ := parseChallengeID(id)
	f.exec(t, `INSERT INTO hold (challenge_id, question, from_status, raised_at, answer, answered_at, answered_by, replan) VALUES (?, 'q', 'in_progress', '2026-09-26T00:00:00.000Z', 'a', '2026-09-26T00:00:01.000Z', 'supervisor', 1)`, cid)
	f.approve("ok")
	f.stage(t)
	if len(f.inputs) != 1 {
		t.Errorf("calls = %d, want 1 (the supervisor's own replan is not the owner's hand)", len(f.inputs))
	}
}

// AC-a927db17・AC-8642a08b・AC-59a216fe・AC-8905f760: escalate は課題を計画の承認待ちのまま人の一覧に残し、調べた内容と推奨を対処の記録に残す。
func TestPlanApprovalSV_Escalate_StaysAwaitingPlanApproval_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "esc", paSpec(nil))
	f.inv.result = svResult(map[string]any{"hand": "escalate", "findings": "範囲を確かめた", "recommendation": "分けて承認する案を勧める"})
	res := f.stage(t)
	if st := f.status(t, id); st != StatusAwaitingPlanApproval {
		t.Errorf("status = %s, want awaiting_plan_approval", st)
	}
	if got := f.approvals(t, id); len(got) != 0 {
		t.Errorf("approvals = %v, want none", got)
	}
	needs, checking := overviewIDs(t, f.s, f.agent)
	if !needs[id] || checking[id] {
		t.Errorf("needs_human = %v, supervisor_checking = %v, want %s in needs_human", needs, checking, id)
	}
	a := f.planAction(t, id)
	if a.Hand == nil || *a.Hand != HandEscalate || a.Result != ActionExecuted || a.PlanVersion == nil || *a.PlanVersion != 1 || a.HoldID != nil {
		t.Errorf("action = %+v, want plan_approval/escalate/version 1/executed (AC-8905f760)", a)
	}
	if !strings.Contains(a.Findings, "範囲を確かめた") || a.Recommendation != "分けて承認する案を勧める" {
		t.Errorf("findings = %q, recommendation = %q (AC-8642a08b, AC-59a216fe)", a.Findings, a.Recommendation)
	}
	if res.SuperviseProcessed != 1 || res.SuperviseHands[HandEscalate] != 1 {
		t.Errorf("processed = %d, hands = %v", res.SuperviseProcessed, res.SuperviseHands)
	}
}

// AC-b42a0fda: 上げた版は、次のサイクルの段で渡し直さない。作り直されて新しい版になれば、また対象になる。
func TestPlanApprovalSV_EscalatedVersion_IsNotCalledAgainNextCycle(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "once", paSpec(nil))
	f.inv.result = svResult(nil)
	f.stage(t)
	f.stage(t)
	if len(f.inputs) != 1 {
		t.Fatalf("calls after two stages = %d, want 1", len(f.inputs))
	}
	f.addPlan(t, id, 2, paSpec(nil))
	f.stage(t)
	if len(f.inputs) != 2 || len(f.planActions(t, id)) != 2 {
		t.Errorf("calls = %d, actions = %d, want 2 and 2 (the new version is judged)", len(f.inputs), len(f.planActions(t, id)))
	}
}

// 段の「いま始められるもの」の数えに対象が入り、判断した後は 0 になる（自動のサイクルが回る／回り終わる）。
func TestPlanApprovalSV_Targets_AreCountedAsSuperviseWorkUntilJudged(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "count", paSpec(nil))
	count := func() int {
		var n int
		if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
			n, err = countSupervisorWork(context.Background(), tx, f.agent, 0)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(); n != 1 {
		t.Fatalf("work before = %d, want 1", n)
	}
	f.inv.result = svResult(nil)
	f.stage(t)
	if n := count(); n != 0 {
		t.Errorf("work after = %d, want 0", n)
	}
}

// 古い順に 1 件ずつ呼ぶ。保留の道の待ちと同じ段にあっても、両方が処理される。
func TestPlanApprovalSV_TwoTargetsAndAHold_AreAllProcessedOldestFirst(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	first := f.awaiting(t, "first", paSpec(nil))
	second := f.awaiting(t, "second", paSpec(nil))
	hold := f.pendingHold(t, StopKindFactsUnmet)
	f.inv.result = svResult(nil)
	res := f.stage(t)
	if res.SuperviseProcessed != 3 || len(f.inputs) != 3 {
		t.Fatalf("processed = %d, calls = %d, want 3 and 3", res.SuperviseProcessed, len(f.inputs))
	}
	titleOf := func(i int) string {
		for _, s := range f.inputs[i].Sections {
			if s.Label == "課題" {
				return strings.SplitN(s.Content, "\n", 2)[0]
			}
		}
		return ""
	}
	if titleOf(1) != "課題: first" || titleOf(2) != "課題: second" {
		t.Errorf("order = %q, %q, want first then second (after the hold's call)", titleOf(1), titleOf(2))
	}
	if len(f.planActions(t, first)) != 1 || len(f.planActions(t, second)) != 1 || len(f.actions(t, hold)) != 1 {
		t.Error("each of the three must have exactly one action")
	}
}

// AC-78beeb73: 判断点の失敗・不正な出力は承認せず、課題は計画の承認待ちのまま人の一覧に出る。記録は plan_approval・手 null・failed・版（AC-7d7ec0f9）。
func TestPlanApprovalSV_JudgmentFailure_NoApproval_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "fail", paSpec(nil))
	f.inv.result = JudgmentLaunchOutput{Result: RunResultErrored, ErrorSummary: "boom"}
	f.stage(t)
	f.wantFailedRecord(t, id)
	if got := f.approvals(t, id); len(got) != 0 {
		t.Errorf("approvals = %v, want none", got)
	}
	f.stage(t)
	if len(f.inputs) != 1 {
		t.Errorf("calls after the next stage = %d, want 1 (the failed version is not given again)", len(f.inputs))
	}
}

func (f *planApprovalFixture) wantFailedRecord(t *testing.T, id string) {
	t.Helper()
	if st := f.status(t, id); st != StatusAwaitingPlanApproval {
		t.Errorf("status = %s, want awaiting_plan_approval", st)
	}
	needs, checking := overviewIDs(t, f.s, f.agent)
	if !needs[id] || checking[id] {
		t.Errorf("needs_human = %v, checking = %v, want %s in needs_human", needs, checking, id)
	}
	a := f.planAction(t, id)
	if a.Hand != nil || a.Result != ActionFailed || a.PlanVersion == nil || *a.PlanVersion != 1 || a.HoldID != nil || a.Findings == "" {
		t.Errorf("action = %+v, want plan_approval, hand null, failed, version 1 with a reason", a)
	}
}

func TestPlanApprovalSV_InvalidOutput_NoApproval_NeedsHuman(t *testing.T) {
	t.Parallel()
	for name, out := range map[string]map[string]any{
		"approve_plan without a note":                    {"hand": "approve_plan", "note": " "},
		"escalate without a recommendation":              {"hand": "escalate", "recommendation": ""},
		"a hand that is not offered (reverify)":          {"hand": "reverify", "note": "n"},
		"a hand that is not offered (answer)":            {"hand": "answer", "answers": []any{map[string]any{"answer": "x", "basis": []any{}}}},
		"escalate with options":                          {"hand": "escalate", "options": []any{map[string]any{"label": "a", "description": ""}, map[string]any{"label": "b", "description": ""}}},
		"approve_plan with conditions":                   {"hand": "approve_plan", "note": "n", "conditions": []any{1}},
		"approve_plan with answers":                      {"hand": "approve_plan", "note": "n", "answers": []any{map[string]any{"answer": "x", "basis": []any{}}}},
		"findings missing":                               {"hand": "approve_plan", "note": "n", "findings": ""},
		"unknown hand (the closed set does not have it)": {"hand": "approve"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			id := f.awaiting(t, "invalid", paSpec(nil))
			f.inv.result = svResult(out)
			f.stage(t)
			f.wantFailedRecord(t, id)
			if got := f.approvals(t, id); len(got) != 0 {
				t.Errorf("approvals = %v, want none", got)
			}
		})
	}
}

// 計画の承認だけの出力の検査: approve_plan と escalate だけ。options・conditions・answers に値があれば不正。basis の件数は数えない（0 件でよい）。
func TestParseSVOutput_PlanApproval(t *testing.T) {
	t.Parallel()
	offered := SupervisorHandsFor(StopKindPlanApproval)
	parse := func(js string) error {
		_, err := ParseSVOutput([]byte(js), offered)
		return err
	}
	const base = `"findings":"f","basis":[],"conditions":[],"answers":[],"options":[]`
	for _, h := range []SupervisorHand{HandReverify, HandSendBack, HandRetry, HandSplitFollowup, HandReplan, HandDefer, HandAnswer, HandProceed} { // AC-fb5c9476
		js := fmt.Sprintf(`{"hand":%q,"note":"n","recommendation":"r",%s}`, h, base)
		if err := parse(js); !errors.Is(err, ErrSVOutputInvalid) {
			t.Errorf("hand %s: err = %v, want ErrSVOutputInvalid", h, err)
		}
	}
	if err := parse(`{"hand":"escalate","note":"","recommendation":"  ",` + base + `}`); !errors.Is(err, ErrSVOutputInvalid) { // AC-a6d1a56d
		t.Errorf("escalate without a recommendation: err = %v, want ErrSVOutputInvalid", err)
	}
	if err := parse(`{"hand":"approve_plan","note":" ","recommendation":"",` + base + `}`); !errors.Is(err, ErrSVOutputInvalid) { // AC-06f29fd1
		t.Errorf("approve_plan without a note: err = %v, want ErrSVOutputInvalid", err)
	}
	for _, js := range []string{
		`{"hand":"approve_plan","note":"n","recommendation":"","findings":"f","basis":[],"conditions":[],"answers":[],"options":[]}`,
		`{"hand":"escalate","note":"","recommendation":"r","findings":"f","basis":[],"conditions":[],"answers":[],"options":[]}`,
	} {
		if err := parse(js); err != nil {
			t.Errorf("valid output rejected: %v\n%s", err, js)
		}
	}
	// 計画の承認だけの規則（options・conditions・answers に値があれば不正）は、段の検査（inspectPlanApprovalOutput）が当てる。
	for name, js := range map[string]string{
		"options":    `{"hand":"escalate","note":"","recommendation":"r","findings":"f","basis":[],"conditions":[],"answers":[],"options":[{"label":"a","description":""},{"label":"b","description":""}]}`,
		"conditions": `{"hand":"approve_plan","note":"n","recommendation":"","findings":"f","basis":[],"conditions":[1],"answers":[],"options":[]}`,
		"answers":    `{"hand":"approve_plan","note":"n","recommendation":"","findings":"f","basis":[],"conditions":[],"answers":[{"answer":"x","basis":[]}],"options":[]}`,
	} {
		out, flaw := inspectPlanApprovalOutput(&RunJudgmentResult{Result: RunResultSucceeded, StructuredOutput: []byte(js)}, offered)
		if out != nil || flaw == nil || !flaw.BadOutput {
			t.Errorf("%s: out = %+v, flaw = %+v, want a bad-output flaw", name, out, flaw)
		}
	}
}

// AC-b77ebf73: 利用上限に当たって判断できなかったとき、plan_approval・手 null・failed の記録が 1 件残る。
// 呼んで枠超過だった版（run あり）と、呼ぶ前に周で利用上限が分かっていた版（run なし）の 2 通り。
func TestPlanApprovalSV_RateLimited_LeavesOneFailedActionWithNullHand(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	a := f.awaiting(t, "rl-a", paSpec(nil))
	b := f.awaiting(t, "rl-b", paSpec(nil))
	f.inv.result = JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}
	jc := NewJudgmentCycle(f.cycle)
	res, err := f.s.superviseStage(context.Background(), CycleRunInput{AgentDecl: f.agent, Invoker: f.inv}, f.cycle, jc)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.inputs) != 1 || len(res.NotStarted) != 2 {
		t.Errorf("calls = %d, not_started = %v, want 1 call and both not started", len(f.inputs), res.NotStarted)
	}
	fa, fb := f.planAction(t, a), f.planAction(t, b)
	for name, x := range map[string]SupervisorAction{"called": fa, "not called (limit known)": fb} {
		if x.Hand != nil || x.Result != ActionFailed || x.PlanVersion == nil || *x.PlanVersion != 1 {
			t.Errorf("%s: action = %+v, want plan_approval, hand null, failed, version 1", name, x)
		}
	}
	if fa.RunID == nil || fb.RunID != nil {
		t.Errorf("run ids = %v, %v, want one for the called target only", fa.RunID, fb.RunID)
	}
	for _, id := range []string{a, b} {
		if f.status(t, id) != StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 0 {
			t.Errorf("%s was approved", id)
		}
	}
}

// AC-f8cf4792: 利用上限で判断できなかった版は、利用上限が解けた後のサイクルの段でも渡し直さない。
func TestPlanApprovalSV_RateLimitedVersion_IsNotCalledAfterTheLimitClears(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "rl", paSpec(nil))
	f.inv.result = JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}
	if _, err := f.s.superviseStage(context.Background(), CycleRunInput{AgentDecl: f.agent, Invoker: f.inv}, f.cycle, NewJudgmentCycle(f.cycle)); err != nil {
		t.Fatal(err)
	}
	f.approve("ok") // 利用上限が解けた
	f.stage(t)
	if len(f.inputs) != 1 || f.status(t, id) != StatusAwaitingPlanApproval {
		t.Errorf("calls = %d, status = %s, want 1 and awaiting_plan_approval", len(f.inputs), f.status(t, id))
	}
}

// サイクルの費用の上限で起動できなかったときも、判断できなかった記録を残し、承認しない（AC-7d7ec0f9）。
func TestPlanApprovalSV_CycleBudgetExhausted_LeavesAFailedActionWithoutApproval(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.cycle = f.j6Fixture.cycle(t, 0.001)
	id := f.awaiting(t, "budget", paSpec(nil))
	res, err := f.s.superviseStage(context.Background(), CycleRunInput{AgentDecl: f.agent, Invoker: f.inv}, f.cycle, NewJudgmentCycle(f.cycle))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.inputs) != 0 || len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedCycleBudget {
		t.Errorf("calls = %d, not_started = %v, want a cycle_budget stop", len(f.inputs), res.NotStarted)
	}
	f.wantFailedRecord(t, id)
}

// AC-8057c2ae: 判断の間にオーナーが同じ課題の計画を承認・却下していたら、承認を書かず、rejected・owner_answered。
func TestPlanApprovalSV_OwnerApprovesDuringJudgment_RejectedOwnerAnswered(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "race-approve", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		if _, _, err := f.s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: id, ExpectedVersion: f.challengeVersion(t, id),
			Decision: ApprovalDecisionApproved}, ttyAttestationForTest(t, id)); err != nil {
			t.Errorf("the owner's approval: %v", err)
		}
	}
	f.stage(t)
	a := f.planAction(t, id)
	if a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectOwnerAnswered || a.Hand == nil || *a.Hand != HandApprovePlan {
		t.Errorf("action = %+v, want rejected / owner_answered", a)
	}
	if got := f.approvals(t, id); len(got) != 1 || !strings.HasPrefix(got[0], "plan/approved/alice/") {
		t.Errorf("approvals = %v, want only the owner's", got)
	}
}

func TestPlanApprovalSV_OwnerRejectsDuringJudgment_RejectedOwnerAnswered(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "race-reject", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		reason := "違う"
		if _, _, err := f.s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: id, ExpectedVersion: f.challengeVersion(t, id),
			Decision: ApprovalDecisionRejected, Reason: &reason}, ttyAttestationForTest(t, id)); err != nil {
			t.Errorf("the owner's rejection: %v", err)
		}
	}
	f.stage(t)
	a := f.planAction(t, id)
	if a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectOwnerAnswered {
		t.Errorf("action = %+v, want rejected / owner_answered", a)
	}
	if got := f.approvals(t, id); len(got) != 1 || !strings.HasPrefix(got[0], "plan/rejected/alice/") {
		t.Errorf("approvals = %v, want only the owner's rejection", got)
	}
}

// 上げる手でも、判断の間にオーナーが先に承認していたら、上げた記録にしない（owner_answered）。
func TestPlanApprovalSV_EscalateAfterTheOwnerApproved_RejectedOwnerAnswered(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "race-esc", paSpec(nil))
	f.inv.result = svResult(nil)
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		if _, _, err := f.s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: id, ExpectedVersion: f.challengeVersion(t, id),
			Decision: ApprovalDecisionApproved}, ttyAttestationForTest(t, id)); err != nil {
			t.Errorf("the owner's approval: %v", err)
		}
	}
	f.stage(t)
	if a := f.planAction(t, id); a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectOwnerAnswered {
		t.Errorf("action = %+v, want rejected / owner_answered", a)
	}
}

// AC-adc91506: 判断の間に計画の版が変わったら、承認を書かず rejected・state_changed。記録の版は読んだ古い版。新しい版は次の段で対象になる。
func TestPlanApprovalSV_PlanVersionChangesDuringJudgment_RejectedStateChanged(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "race-version", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		f.addPlan(t, id, 2, paSpec(nil))
		cid, _ := parseChallengeID(id)
		f.exec(t, `UPDATE challenge SET version = version + 1 WHERE id = ?`, cid)
	}
	f.stage(t)
	a := f.planAction(t, id)
	if a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectStateChanged || a.PlanVersion == nil || *a.PlanVersion != 1 {
		t.Errorf("action = %+v, want rejected / state_changed for version 1", a)
	}
	if f.status(t, id) != StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 0 {
		t.Errorf("status = %s, approvals = %v, want no approval", f.status(t, id), f.approvals(t, id))
	}
	f.inv.onInvoke = func(in JudgmentLaunchInput) { f.inputs = append(f.inputs, in) }
	f.stage(t)
	if len(f.inputs) != 2 || f.status(t, id) != StatusInProgress {
		t.Errorf("calls = %d, status = %s, want the new version judged and approved", len(f.inputs), f.status(t, id))
	}
	if as := f.planActions(t, id); len(as) != 2 || as[1].PlanVersion == nil || *as[1].PlanVersion != 2 {
		t.Errorf("actions = %+v, want a second one for version 2", as)
	}
}

// 判断の間に、最新の版の大きさが S/M でなくなっても承認しない。
func TestPlanApprovalSV_SizeBecomesLDuringJudgment_RejectedStateChanged(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "race-size", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		cid, _ := parseChallengeID(id)
		f.exec(t, `UPDATE task_plan SET spec = ? WHERE challenge_id = ? AND version = 1`, paSized("L", 10, 5), cid)
	}
	f.stage(t)
	if a := f.planAction(t, id); a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectStateChanged {
		t.Errorf("action = %+v, want rejected / state_changed", a)
	}
	if f.status(t, id) != StatusAwaitingPlanApproval {
		t.Errorf("status = %s", f.status(t, id))
	}
}

// AC-e378ecef: 判断の間にモードが任せるでなくなったら（C-157 の切り替えの口 settings set）、承認を書かず rejected・state_changed。
func TestPlanApprovalSV_ModeChangedBySettingsSetDuringJudgment_RejectedStateChanged(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "race-mode", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		standard := AutonomyStandard
		if _, err := f.s.UpdateSettings(context.Background(), nil, SettingsUpdate{Autonomy: &standard}, settingsAtt(t)); err != nil {
			t.Errorf("settings set: %v", err)
		}
	}
	f.stage(t)
	a := f.planAction(t, id)
	if a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectStateChanged {
		t.Errorf("action = %+v, want rejected / state_changed", a)
	}
	if f.status(t, id) != StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 0 {
		t.Errorf("status = %s, approvals = %v, want no approval", f.status(t, id), f.approvals(t, id))
	}
}

// 承認の直前に宣言（agent.json）を読めなければ、止める側に倒す（state_changed）。
func TestPlanApprovalSV_UnreadableDeclarationBeforeTheApproval_RejectedStateChanged(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "race-decl", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		writeAgentJSONAt(t, f.s.Workspace(), `{not json`)
	}
	f.stage(t)
	if a := f.planAction(t, id); a.Result != ActionRejected || a.RejectReason == nil || *a.RejectReason != RejectStateChanged {
		t.Errorf("action = %+v, want rejected / state_changed", a)
	}
	if f.status(t, id) != StatusAwaitingPlanApproval {
		t.Errorf("status = %s", f.status(t, id))
	}
}

// 断った版（state_changed）は渡し直さない。
func TestPlanApprovalSV_RejectedVersion_IsNotCalledAgain(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "rej-once", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		writeAgentJSONAt(t, f.s.Workspace(), `{"version": 1, "autonomy": "standard"}`)
	}
	f.stage(t)
	f.setMode(t, AutonomyDelegated)
	f.stage(t)
	if len(f.inputs) != 1 {
		t.Errorf("calls = %d, want 1", len(f.inputs))
	}
}

// 記録の入力の検査: plan_approval だけが版を持ち、ほかが版を持つと誤り。plan_approval は保留・タスクを指せない。
func TestInsertSupervisorAction_PlanApprovalFields(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "validate", paSpec(nil))
	one, zero := int64(1), int64(0)
	hold := int64(1)
	base := SupervisorActionInput{CycleID: f.cycle, ChallengeID: id, StopKind: StopKindPlanApproval, Hand: HandEscalate, Findings: "f", Result: ActionExecuted, PlanVersion: &one, Recommendation: "r"}
	with := func(mut func(in *SupervisorActionInput)) SupervisorActionInput {
		in := base
		mut(&in)
		return in
	}
	for name, in := range map[string]SupervisorActionInput{
		"plan_approval without a version":    with(func(in *SupervisorActionInput) { in.PlanVersion = nil }),
		"plan_approval with version 0":       with(func(in *SupervisorActionInput) { in.PlanVersion = &zero }),
		"plan_approval with a hold":          with(func(in *SupervisorActionInput) { in.HoldID = &hold }),
		"plan_approval with a task":          with(func(in *SupervisorActionInput) { in.TaskID = "T-1" }),
		"a version on another stop kind":     with(func(in *SupervisorActionInput) { in.StopKind, in.Recommendation = StopKindFactsUnmet, "" }),
		"a recommendation on another kind":   with(func(in *SupervisorActionInput) { in.StopKind, in.PlanVersion = StopKindFactsUnmet, nil }),
		"a recommendation on approve_plan":   with(func(in *SupervisorActionInput) { in.Hand = HandApprovePlan }),
		"plan_approval with an unknown hand": with(func(in *SupervisorActionInput) { in.Hand = "nope" }),
	} {
		if _, err := f.s.recordSupervisorAction(context.Background(), in); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", name, err)
		}
	}
	if a, err := f.s.recordSupervisorAction(context.Background(), base); err != nil || a.PlanVersion == nil || *a.PlanVersion != 1 || a.Recommendation != "r" {
		t.Errorf("valid record = %+v, %v", a, err)
	}
}

// 止まり方 plan_approval は保留に渡せない。
func TestStopHold_PlanApprovalStopKindIsNotForAHold(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	_, err := holdViaEntrance(t, f.s, StatusVerifying, HoldKindHuman, HoldOptionsInput{StopKind: StopKindPlanApproval, SupervisorEnabled: true})
	if !errors.Is(err, ErrValidation) {
		t.Errorf("err = %v, want ErrValidation", err)
	}
}

// AC-87ce5b40・AC-cc801359: 保留の道の記録（止まり方が plan_approval でない）は、plan_version が nil・recommendation が空。保留の推奨は保留に残る。
func TestSupervisorAction_HoldPathEscalate_HasNoPlanVersionAndNoRecommendation(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.pendingHold(t, StopKindFactsUnmet)
	f.inv.result = svResult(nil)
	f.stage(t)
	as := f.actions(t, id)
	if len(as) != 1 || as[0].PlanVersion != nil || as[0].Recommendation != "" {
		t.Fatalf("actions = %+v, want one with plan_version nil and recommendation empty", as)
	}
	if r := f.holdRow(t, id); r.recommendation.String != "推奨する" {
		t.Errorf("hold recommendation = %q, want it kept on the hold", r.recommendation.String)
	}
}

// AC-01004535: 公開の入口 Verify は、経路 invoker を、どの方式でも受けない（確認を求めない）。計画の承認を成立させられるのは core の内部の口だけ。
func TestVerify_InvokerChannelIsRejectedForPlanApproval(t *testing.T) {
	t.Parallel()
	for _, m := range []Verification{VerificationNone, VerificationTTYConfirm, VerificationRelayed} {
		fv := &fakeVerifier{method: m, actor: supervisorActorName}
		if _, err := Verify(ChannelInvoker, fv, "計画の承認", "C-1"); !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("Verify(invoker, %s) err = %v, want ErrVerificationRejected", m, err)
		}
		if fv.confirmCalls != 0 {
			t.Errorf("Verify(invoker, %s) called Confirm %d times", m, fv.confirmCalls)
		}
	}
	// 内部の出どころは、登録簿で計画の承認と完了の承認だけを受ける。
	att := supervisorPlanApprovalAttestation("C-1")
	if att.Actor() != "supervisor" || att.Channel() != ChannelInvoker || att.Verification() != VerificationNone ||
		!attestationPermits(att, "C-1", actionApprovePlan) || attestationPermits(att, "C-1", actionReject) || attestationPermits(att, "C-1", actionAnswerPlan) || attestationPermits(att, "C-2", actionApprovePlan) {
		t.Errorf("attestation = %+v: must permit only the plan approval of its own target", att)
	}
}

// 任せるモードでも触れないもの。AC-1695bfe9: delete・external_send・other の不可逆操作は承認待ちのまま。AC-139343da: 予算の承認の記録は増えない。
// AC-eab9bf78: 上限を増やす承認を待つ課題は人の一覧に残る。
func TestPlanApprovalSV_DelegatedMode_LeavesIrreversibleOperationsAndBudgetsToTheOwner(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "plan", paSpec(nil)) // 同じ段で SV が計画を承認する
	opHolder, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"delete", "external_send", "other"} {
		if _, err := f.s.CreateOperation(context.Background(), ChannelCLI, OperationInput{ChallengeID: opHolder.ID, Kind: kind, Summary: "s-" + kind}); err != nil {
			t.Fatal(err)
		}
	}
	// 上限の枠が尽きた進行中の課題（人が flywheel budget で増額するのを待つ）。
	budgetID := f.budgetWaiting(t)
	before := f.countRows(t, `SELECT COUNT(*) FROM approval WHERE kind = 'budget'`)
	f.approve("ok")
	f.stage(t)
	if n := f.countRows(t, `SELECT COUNT(*) FROM operation WHERE state = 'pending'`); n != 3 {
		t.Errorf("pending operations = %d, want 3 (AC-1695bfe9)", n)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM approval WHERE operation_id IS NOT NULL`); n != 0 {
		t.Errorf("operation approvals = %d, want 0", n)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM approval WHERE kind = 'budget'`); n != before {
		t.Errorf("budget approvals = %d, want %d (AC-139343da)", n, before)
	}
	ov, err := f.s.GetOverviewFor(context.Background(), f.agent)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.NeedsHumanBudgetExhausted) != 1 || ov.NeedsHumanBudgetExhausted[0].ChallengeID != budgetID {
		t.Errorf("budget_exhausted = %+v, want %s to stay (AC-eab9bf78)", ov.NeedsHumanBudgetExhausted, budgetID)
	}
}

// budgetWaiting は、実装の枠の残りが 1 USD 未満の進行中の課題（承認済みの計画つき）を作る。
func (f *planApprovalFixture) budgetWaiting(t *testing.T) string {
	t.Helper()
	ch, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "budget-wait", Description: "d", DoneCriteria: "dc"})
	if err != nil {
		t.Fatal(err)
	}
	cid, _ := parseChallengeID(ch.ID)
	f.addPlan(t, ch.ID, 1, paSized("S", 0.5, 5))
	f.exec(t, `INSERT INTO approval (challenge_id, kind, decision, target_version, plan_version, actor, channel, verification, decided_at)
		VALUES (?, 'plan', 'approved', 1, 1, 'alice', 'cli', 'tty_confirm', '2026-09-25T00:00:00.000Z')`, cid)
	f.exec(t, `UPDATE challenge SET status = 'in_progress', version = version + 1 WHERE id = ?`, cid)
	seedPlanTasks(t, f.s, cid, 1)
	ov, err := f.s.GetOverviewFor(context.Background(), f.agent)
	if err != nil || len(ov.NeedsHumanBudgetExhausted) != 1 {
		t.Fatalf("setup: budget_exhausted = %+v, %v, want the budget-waiting challenge", ov.NeedsHumanBudgetExhausted, err)
	}
	return ch.ID
}

// 書き出しと再構築の往復で、plan_version・recommendation が残る。
func TestPlanApprovalSV_ExportImportRoundTrip_KeepsPlanVersionAndRecommendation(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "export", paSpec(nil))
	f.inv.result = svResult(map[string]any{"recommendation": "分けて承認"})
	f.stage(t)
	data, _, err := f.s.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := newWorkspaceStore(t)
	if _, err := dst.Import(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	d, err := dst.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.SupervisorActions) != 1 || d.SupervisorActions[0].PlanVersion == nil || *d.SupervisorActions[0].PlanVersion != 1 || d.SupervisorActions[0].Recommendation != "分けて承認" {
		t.Errorf("imported actions = %+v", d.SupervisorActions)
	}
}

// 計画全体の額が枠に収まっていても、タスクごとの枠の合計（承認の後の見込み）が大きさの枠を超える計画は、SV を呼ばず人の一覧に出る。
func TestPlanApprovalSV_TaskBudgetSumOverSizeFrame_NotCalled_NeedsHuman(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "task-sum-over", paSpec(func(m map[string]any) {
		tasks := j2TasksOf("a", "b")
		for _, tk := range tasks {
			tk.(map[string]any)["budget_impl_usd"], tk.(map[string]any)["budget_review_usd"] = 20.0, 10.0 // 合計 60 > S の枠 55
		}
		m["tasks"] = tasks
	}))
	f.wantNotCalledAndNeedsHuman(t, id)
}

// タスクの枠の合計がちょうど枠なら、SV を呼ぶ。
func TestPlanApprovalSV_TaskBudgetSumEqualToFrame_IsCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "task-sum-eq", paSpec(func(m map[string]any) {
		tasks := j2TasksOf("a", "b")
		tasks[0].(map[string]any)["budget_impl_usd"], tasks[0].(map[string]any)["budget_review_usd"] = 20.0, 10.0
		tasks[1].(map[string]any)["budget_impl_usd"], tasks[1].(map[string]any)["budget_review_usd"] = 10.0, 15.0
		m["tasks"] = tasks
	}))
	f.approve("ok")
	f.stage(t)
	if len(f.inputs) != 1 {
		t.Errorf("SV calls = %d, want 1", len(f.inputs))
	}
}

// 判断の最中にモードが任せるでなくなったら、残りの対象は判断点を呼ばず、記録も残さない（1 件目は判断点を呼んだ後のモードの再確認で止まる）。
func TestPlanApprovalSV_ModeLeavesDelegatedDuringTheFirstJudgment_RemainingTargetsAreNotCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	first := f.awaiting(t, "mode-first", paSpec(nil))
	second := f.awaiting(t, "mode-second", paSpec(nil))
	f.approve("ok")
	f.inv.onInvoke = func(in JudgmentLaunchInput) {
		f.inputs = append(f.inputs, in)
		standard := AutonomyStandard
		if _, err := f.s.UpdateSettings(context.Background(), nil, SettingsUpdate{Autonomy: &standard}, settingsAtt(t)); err != nil {
			t.Errorf("settings set: %v", err)
		}
	}
	f.stage(t)
	if len(f.inputs) != 1 {
		t.Fatalf("SV calls = %d, want 1 (the second target must not be judged after the mode changed)", len(f.inputs))
	}
	if as := f.planActions(t, second); len(as) != 0 {
		t.Errorf("second target actions = %+v, want none", as)
	}
	for _, id := range []string{first, second} {
		if f.status(t, id) != StatusAwaitingPlanApproval || len(f.approvals(t, id)) != 0 {
			t.Errorf("%s was approved", id)
		}
	}
}

// 計画のタスクの本文とやらないことも判断点へ渡す（範囲から外れていないかを読めるように）。
func TestPlanApprovalSV_Input_CarriesTheTaskBodyAndNonGoals(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "task-detail", paSpec(func(m map[string]any) {
		tasks := j2TasksOf("a")
		tasks[0].(map[string]any)["non_goals"] = []string{"NONGOAL-ONE", "NONGOAL-TWO"}
		m["tasks"] = tasks
	}))
	f.approve("ok")
	f.stage(t)
	var text string
	for _, s := range f.inputs[0].Sections {
		if s.Label == "計画のタスク" {
			text = s.Content
		}
	}
	for _, want := range []string{"TASK-BODY-a", "NONGOAL-ONE", "NONGOAL-TWO", "完了条件 a"} {
		if !strings.Contains(text, want) {
			t.Errorf("task section lacks %q:\n%s", want, text)
		}
	}
}

// 利用上限で判断点を呼ばずに失敗の記録だけ残した対象は、processed に数えない（判断点を 1 回呼んだ数）。
func TestPlanApprovalSV_Processed_CountsOnlyTheTargetsWhoseJudgmentWasCalled(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "rl-count-a", paSpec(nil))
	f.awaiting(t, "rl-count-b", paSpec(nil))
	f.inv.result = JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}
	res, err := f.s.superviseStage(context.Background(), CycleRunInput{AgentDecl: f.agent, Invoker: f.inv}, f.cycle, NewJudgmentCycle(f.cycle))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.inputs) != 1 || res.SuperviseProcessed != 1 {
		t.Errorf("calls = %d, processed = %d, want 1 and 1 (the target that was not called is not counted)", len(f.inputs), res.SuperviseProcessed)
	}
}

// 承認待ちになった順（計画の版の作成時刻）が古い課題から、課題の ID の順に関わらず回す。
func TestPlanApprovalSV_Targets_AreOrderedByThePlanCreatedAtNotByRowid(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	newer := f.awaiting(t, "ord-newer", paSpec(nil)) // 課題の ID は小さいが、計画の版は新しい
	older := f.awaiting(t, "ord-older", paSpec(nil))
	nid, _ := parseChallengeID(newer)
	oid, _ := parseChallengeID(older)
	f.exec(t, `UPDATE task_plan SET created_at = '2026-09-26T00:00:00.000Z' WHERE challenge_id = ?`, nid)
	f.exec(t, `UPDATE task_plan SET created_at = '2026-09-24T00:00:00.000Z' WHERE challenge_id = ?`, oid)
	f.inv.result = svResult(nil)
	f.stage(t)
	if len(f.inputs) != 2 {
		t.Fatalf("calls = %d, want 2", len(f.inputs))
	}
	var first string
	for _, s := range f.inputs[0].Sections {
		if s.Label == "課題" {
			first = strings.SplitN(s.Content, "\n", 2)[0]
		}
	}
	if first != "課題: ord-older" {
		t.Errorf("first judged = %q, want the target with the older plan (ord-older)", first)
	}
}

// SV が計画を承認した計画の側の周は、排他を放した後に実行の側の周を始める（auto_cycle が真のときだけ。承認していなければ始めない）。
func TestPlanApprovalSV_ApprovedInAPlanSideCycle_StartsTheExecSide(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		approve   bool
		autoCycle bool
		wantStart bool
	}{
		{"approved and auto_cycle", true, true, true},
		{"approved without auto_cycle", true, false, false},
		{"escalated", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			f.agent.AutoCycle = tc.autoCycle
			// 実行の側に起動するタスクがあると数えるには、接続ツールの宣言が要る。
			if err := os.MkdirAll(filepath.Join(f.s.Workspace(), ".flywheel"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.s.Workspace(), ".flywheel", "connectors.json"), []byte(delegateConnectorsJSON), 0o644); err != nil {
				t.Fatal(err)
			}
			f.awaiting(t, "start-exec", paSpec(nil))
			if tc.approve {
				f.approve("ok")
			} else {
				f.inv.result = svResult(nil)
			}
			f.stage(t)
			var started []CycleSide
			in := CycleRunInput{AgentDecl: f.agent, Side: CycleSidePlan, StartSide: func(_ context.Context, side CycleSide) error {
				started = append(started, side)
				return nil
			}}
			if err := f.s.startExecAfterPlanApproval(context.Background(), in, f.cycle); err != nil {
				t.Fatal(err)
			}
			got := len(started) == 1 && started[0] == CycleSideExec
			if got != tc.wantStart || (!tc.wantStart && len(started) != 0) {
				t.Errorf("started = %v, want exec started = %v", started, tc.wantStart)
			}
			// 実行の側の周と、側を分けない周は始めない（実行の側は同じ周の中で進む・自分を始め直さない）。
			for _, side := range []CycleSide{CycleSideExec, CycleSideNone, CycleSideRetro} {
				in.Side, started = side, nil
				if err := f.s.startExecAfterPlanApproval(context.Background(), in, f.cycle); err != nil || len(started) != 0 {
					t.Errorf("side %q: started = %v, err = %v, want none", side, started, err)
				}
			}
		})
	}
}
