package core

// SV の仮決めの記録（docs/features/supervisor-provisional-decisions.md の S1）を、実ストアで確かめる。
// 手を実際に通して、対処の記録と同じトランザクションの中で、仮決めの行が書かれる（書かれない）ことを見る。

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
)

func pdAll(t *testing.T, s *Store) []ProvisionalDecision {
	t.Helper()
	out, err := s.ListProvisionalDecisions(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func requireNoProvisional(t *testing.T, s *Store) {
	t.Helper()
	if got := pdAll(t, s); len(got) != 0 {
		t.Fatalf("provisional decisions = %+v, want none", got)
	}
}

func countSQL(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error { return tx.QueryRow(q, args...).Scan(&n) }); err != nil {
		t.Fatal(err)
	}
	return n
}

// AC-60acd68f: 子の問い 2 つに answer（executed）すると、未確認の仮決めが 2 件（種類 answer・問い・答え・根拠・順番）記録される。
func TestProvisional_ChildQuestionAnswerRecordsOnePendingDecisionPerQuestion(t *testing.T) {
	t.Parallel()
	c := newLimitCase(t)
	root := childWorkspace(t)
	qs := []ChildQuestion{{Question: "どちらにするか"}, {Question: "名前は"}}
	out, flaw := inspectChildQuestionOutput(svRun(answerJSON("A|docs/a.md", "foo|docs/link-in.md")), childOffered, qs, root)
	if flaw != nil {
		t.Fatalf("flaw = %+v", flaw)
	}
	task := int64(1)
	req := supervisorHandRequest{CycleID: c.cycID, Target: supervisorTarget{ChallengeID: 1, TaskID: &task, StopKind: StopKindChildQuestion}, Output: *out}
	id, executed, err := c.s.recordSupervisorAnswer(context.Background(), req, qs)
	if err != nil || !executed {
		t.Fatalf("executed = %v, err = %v", executed, err)
	}
	got := pdAll(t, c.s)
	if len(got) != 2 {
		t.Fatalf("decisions = %+v, want 2", got)
	}
	tid := "T-1"
	want := []struct {
		q, a  string
		path  string
		index int
	}{{"どちらにするか", "A", "docs/a.md", 0}, {"名前は", "foo", "docs/link-in.md", 1}}
	for i, w := range want {
		d := got[i]
		if d.Kind != ProvisionalKindAnswer || d.Status != ProvisionalStatusPending || d.ChallengeID != "C-1" || d.SupervisorActionID != id ||
			d.QuestionIndex == nil || *d.QuestionIndex != w.index || !reflect.DeepEqual(d.Questions, []string{w.q}) || d.Decision != w.a ||
			!reflect.DeepEqual(d.Basis, []SupervisorBasis{{Path: w.path, Locator: "節"}}) || d.TaskID == nil || *d.TaskID != tid ||
			d.ConfirmedAt != nil || d.ConfirmedRoute != nil || d.ByRecommendation {
			t.Errorf("decision[%d] = %+v, want pending answer %q -> %q (task T-1, index %d)", i, d, w.q, w.a, w.index)
		}
	}
	if got[0].ID == got[1].ID {
		t.Errorf("ids = %s and %s, want distinct", got[0].ID, got[1].ID)
	}
}

// 結果が rejected の子の問いへの答え（課題が進行中でなくなった）からは、仮決めを作らない。
func TestProvisional_RejectedChildAnswerRecordsNothing(t *testing.T) {
	t.Parallel()
	c := newLimitCase(t)
	root := childWorkspace(t)
	qs := []ChildQuestion{{Question: "q"}}
	out, flaw := inspectChildQuestionOutput(svRun(answerJSON("x|docs/a.md")), childOffered, qs, root)
	if flaw != nil {
		t.Fatal(flaw)
	}
	setChallengeStatus(t, c.s, 1, StatusWithdrawn)
	req := supervisorHandRequest{CycleID: c.cycID, Target: supervisorTarget{ChallengeID: 1, StopKind: StopKindChildQuestion}, Output: *out}
	if _, executed, err := c.s.recordSupervisorAnswer(context.Background(), req, qs); err != nil || executed {
		t.Fatalf("executed = %v, err = %v; want not executed", executed, err)
	}
	requireNoProvisional(t, c.s)
}

// AC-d38ae265: 下書きの問いに answer すると、答えた問いの数だけ仮決めが記録される（全部に答えた場合と、一部に答えて残りを上げた場合）。
func TestProvisional_SpecQuestionAnswerRecordsOnePerAnsweredQuestion(t *testing.T) {
	t.Parallel()
	t.Run("全部に答えた", func(t *testing.T) {
		t.Parallel()
		f := newSPQFixture(t)
		f.sv.out = spqAnswers(spqAnswer("a", "memory/a.md"), spqAnswer("d", "memory/a.md"))
		f.poll(t)
		got := pdAll(t, f.s)
		if len(got) != 2 {
			t.Fatalf("decisions = %+v, want 2", got)
		}
		acts := f.actions(t)
		for i, w := range []struct{ q, a string }{{"問いの一", "a"}, {"問いの二", "d"}} {
			d := got[i]
			if d.Kind != ProvisionalKindAnswer || d.Status != ProvisionalStatusPending || d.SupervisorActionID != acts[0].ID || d.TaskID != nil ||
				d.QuestionIndex == nil || *d.QuestionIndex != i || !reflect.DeepEqual(d.Questions, []string{w.q}) || d.Decision != w.a ||
				len(d.Basis) != 1 || d.Basis[0].Path != "memory/a.md" || d.ByRecommendation {
				t.Errorf("decision[%d] = %+v", i, d)
			}
		}
	})
	t.Run("一部に答えて残りを上げた", func(t *testing.T) {
		t.Parallel()
		f := newSPQFixture(t)
		f.sv.out = spqAnswers(spqAnswer("a", "memory/a.md"), nil)
		f.poll(t)
		f.requireQuestionHold(t, 1)
		got := pdAll(t, f.s)
		if len(got) != 1 || got[0].Kind != ProvisionalKindAnswer || !reflect.DeepEqual(got[0].Questions, []string{"問いの一"}) ||
			got[0].Decision != "a" || got[0].QuestionIndex == nil || *got[0].QuestionIndex != 0 {
			t.Fatalf("decisions = %+v, want one answer decision for the answered question only", got)
		}
	})
}

// AC-ca16f874: 回数の上限で proceed すると、種類 proceed の仮決めが 1 件記録され、その問いは残っていた下書きの問いの文の全部。
func TestProvisional_AttemptLimitProceedRecordsOneWithTheRemainingQuestions(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	f.sv.out = spqHand(t, "proceed", "言い回しだけで、振る舞いも範囲も変えない", []any{})
	f.poll(t)
	acts := f.actions(t)
	got := pdAll(t, f.s)
	if len(got) != 1 {
		t.Fatalf("decisions = %+v, want 1", got)
	}
	d := got[0]
	if d.Kind != ProvisionalKindProceed || d.Status != ProvisionalStatusPending || d.QuestionIndex != nil || d.SupervisorActionID != acts[0].ID ||
		!reflect.DeepEqual(d.Questions, []string{"問いの一", "問いの二"}) ||
		d.Decision != provisionalDecisionProceed+"\n言い回しだけで、振る舞いも範囲も変えない" || d.ByRecommendation {
		t.Errorf("decision = %+v", d)
	}
}

// AC-bdb58653: split_followup（executed）で、種類 split_followup の仮決めが 1 件記録され、questions は回した条件の文の全部（順序どおり）。
func TestProvisional_SplitFollowupRecordsOneWithEverySplitCondition(t *testing.T) {
	t.Parallel()
	f := newSplitFixture(t, [2]string{splitCondA, "after_release"}, [2]string{splitCondB, "after_human_action"})
	if o := f.do(t, 2, 1); o.Result != ActionExecuted {
		t.Fatalf("result = %s, want executed", o.Result)
	}
	acts := f.actions(t)
	got := pdAll(t, f.s)
	if len(got) != 1 {
		t.Fatalf("decisions = %+v, want 1", got)
	}
	d := got[0]
	if d.Kind != ProvisionalKindSplitFollowup || d.Status != ProvisionalStatusPending || d.QuestionIndex != nil || d.SupervisorActionID != acts[0].ID ||
		d.TaskID == nil || !reflect.DeepEqual(d.Questions, []string{splitCondB, splitCondA}) ||
		d.Decision != provisionalDecisionSplitFollowup+"\n別に追う" || d.ByRecommendation {
		t.Errorf("decision = %+v, want the conditions %q, %q in the order sent", d, splitCondB, splitCondA)
	}
}

// AC-9239d858: replan（executed）で、種類 replan の仮決めが 1 件記録され、questions は対処の調べた内容（findings）の 1 要素。
func TestProvisional_ReplanRecordsOneWithTheFindings(t *testing.T) {
	t.Parallel()
	f := newSBFixture(t)
	tg := f.hold(t, StatusInProgress, StopKindDelegateStopped, true)
	if out := f.apply(t, tg, HandReplan, "NOTE-RP"); out.Result != ActionExecuted {
		t.Fatalf("outcome = %+v, want executed", out)
	}
	got := pdAll(t, f.s)
	if len(got) != 1 || got[0].Kind != ProvisionalKindReplan || got[0].Status != ProvisionalStatusPending || got[0].QuestionIndex != nil ||
		!reflect.DeepEqual(got[0].Questions, []string{"FINDINGS-SB"}) || got[0].Decision != provisionalDecisionReplan+"\nNOTE-RP" || got[0].ByRecommendation {
		t.Fatalf("decisions = %+v, want one replan decision with findings and the note", got)
	}
}

// AC-cd359f5e・AC-0735e58f・AC-d3910956: reverify・send_back・retry は結果 executed で書かれても、仮決めを作らない。
func TestProvisional_MechanicalHandsRecordNothing(t *testing.T) {
	t.Parallel()
	t.Run("reverify", func(t *testing.T) {
		t.Parallel()
		f := artifactMissingPending(t)
		superviseHand(t, f.s, f.agent, f.cycle(t, 300), "reverify")
		if n := f.queryString(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'reverify' AND result = 'executed'`); n != "1" {
			t.Fatalf("executed reverify actions = %s, want 1", n)
		}
		requireNoProvisional(t, f.s)
	})
	t.Run("send_back", func(t *testing.T) {
		t.Parallel()
		f := newSBFixture(t)
		tg := f.hold(t, StatusInProgress, StopKindVerifyUncertain, true)
		f.exec2(t, `UPDATE task SET status = 'verifying' WHERE id = ?`, f.taskID)
		if out := f.apply(t, tg, HandSendBack, "NOTE-SB"); out.Result != ActionExecuted {
			t.Fatalf("outcome = %+v, want executed", out)
		}
		requireNoProvisional(t, f.s)
	})
	t.Run("retry", func(t *testing.T) {
		t.Parallel()
		f := artifactMissingPending(t)
		superviseHand(t, f.s, f.agent, f.cycle(t, 300), "retry")
		if n := f.queryString(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'retry' AND result = 'executed'`); n != "1" {
			t.Fatalf("executed retry actions = %s, want 1", n)
		}
		requireNoProvisional(t, f.s)
	})
}

// AC-67b8b766: 結果が rejected の対処（作業中の契約の実行があって断られた replan・判断の間にオーナーが回答した手）からは、仮決めを作らない。
func TestProvisional_RejectedActionRecordsNothing(t *testing.T) {
	t.Parallel()
	t.Run("作業中の契約の実行がある replan", func(t *testing.T) {
		t.Parallel()
		f := newSBFixture(t)
		tg := f.hold(t, StatusInProgress, StopKindDelegateStopped, true)
		f.setRun(t, `state = 'running', requested_kind = NULL, ended_at = NULL`)
		f.apply(t, tg, HandReplan, "n")
		if n := f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'replan' AND result = 'rejected'`); n != 1 {
			t.Fatalf("rejected replan actions = %d, want 1", n)
		}
		requireNoProvisional(t, f.s)
	})
	t.Run("判断の間にオーナーが回答した", func(t *testing.T) {
		t.Parallel()
		f := newSBFixture(t)
		tg := f.hold(t, StatusInProgress, StopKindDelegateStopped, true)
		f.exec2(t, `UPDATE hold SET answer = 'x', answered_at = '2026-11-22T00:00:00.000Z', answered_by = 'owner' WHERE id = ?`, tg.HoldID)
		if out := f.apply(t, tg, HandReplan, "n"); out.Result != ActionRejected {
			t.Fatalf("outcome = %+v, want rejected", out)
		}
		requireNoProvisional(t, f.s)
	})
}

// AC-2e767603: 結果が failed の対処（回せる条件に無い番号を返した split_followup）からは、仮決めを作らない。
func TestProvisional_FailedActionRecordsNothing(t *testing.T) {
	t.Parallel()
	f := newSplitFixture(t, [2]string{splitCondA, "after_release"})
	if o := f.do(t, 1, 3); o.Result != ActionFailed {
		t.Fatalf("result = %s, want failed", o.Result)
	}
	requireNoProvisional(t, f.s)
}

// 手が断った・失敗して巻き戻ったとき、先に書いた仮決めの行も残らない（split_followup の実行の中の断り）。
func TestProvisional_RolledBackHandLeavesNoDecision(t *testing.T) {
	t.Parallel()
	f := newSplitFixture(t, [2]string{splitCondA, "after_release"})
	f.exec2(t, `UPDATE hold SET answer = 'x', answered_at = '2026-11-22T00:00:00.000Z', answered_by = 'owner' WHERE id = ?`, f.tg.HoldID)
	if o := f.do(t, 1); o.Result != ActionRejected {
		t.Fatalf("result = %s, want rejected", o.Result)
	}
	requireNoProvisional(t, f.s)
}

// AC-d5c26472: 下書きの問いへの答えを書く間に記録が実行中でなくなって断られた（最後の対処が rejected・state_changed）とき、仮決めは作らない。
func TestProvisional_SpecStateChangedRecordsNothing(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	f.sv.out = spqAnswers(spqAnswer("a", "memory/a.md"), spqAnswer("d", "memory/a.md"))
	f.sv.during = func() {
		spec := "docs/spec.md"
		if _, err := f.s.EditChallenge(context.Background(), ChannelCLI, f.id, EditInput{Spec: &spec,
			SpecDraftCancel: func() (ContractCancelInput, error) {
				return ContractCancelInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client}, nil
			}}); err != nil {
			t.Errorf("edit --spec: %v", err)
		}
	}
	f.poll(t)
	a := f.actions(t)
	if len(a) != 1 || a[0].Result != ActionRejected || a[0].RejectReason == nil || *a[0].RejectReason != RejectStateChanged {
		t.Fatalf("actions = %+v, want one rejected state_changed", a)
	}
	requireNoProvisional(t, f.s)
}

// 呼び直しの前の対処が executed のままでも、状態が変わって書き直す道では、仮決めを作らない（proceed の最初の呼び出しが executed で、呼び直しが無い場合の道）。
func TestProvisional_SpecAttemptLimitStateChangedRecordsNothing(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	f.sv.out = spqHand(t, "proceed", "振る舞いも範囲も変えない", []any{})
	f.sv.during = func() {
		spec := "docs/spec.md"
		if _, err := f.s.EditChallenge(context.Background(), ChannelCLI, f.id, EditInput{Spec: &spec,
			SpecDraftCancel: func() (ContractCancelInput, error) {
				return ContractCancelInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client}, nil
			}}); err != nil {
			t.Errorf("edit --spec: %v", err)
		}
	}
	f.poll(t)
	requireNoProvisional(t, f.s)
}

// AC-7f6b23ad: 手 escalate（保留の escalate・下書きの問いの escalate）の対処からは、仮決めを作らない。
func TestProvisional_EscalateRecordsNothing(t *testing.T) {
	t.Parallel()
	t.Run("保留", func(t *testing.T) {
		t.Parallel()
		f := newSVFixture(t)
		f.pendingHold(t, StopKindUpstreamUnreadable)
		f.inv.result = svResult(nil)
		f.stage(t)
		if n := countSQL(t, f.s, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'escalate' AND result = 'executed'`); n != 1 {
			t.Fatalf("executed escalate actions = %d, want 1", n)
		}
		requireNoProvisional(t, f.s)
	})
	t.Run("下書きの問い", func(t *testing.T) {
		t.Parallel()
		f := newSPQFixture(t)
		f.sv.out = spqOutput("escalate", []any{})
		f.poll(t)
		f.requireQuestionHold(t, 2)
		requireNoProvisional(t, f.s)
	})
}

// AC-72723a11: 手 defer の対処からは、仮決めを作らない。
func TestProvisional_DeferRecordsNothing(t *testing.T) {
	t.Parallel()
	f := newSVFixture(t)
	f.pendingHold(t, StopKindUpstreamUnreadable)
	f.inv.result = svResult(map[string]any{"hand": "defer", "note": "次のサイクルで見る"})
	f.stage(t)
	requireNoProvisional(t, f.s)
}

// AC-45c96d8a・AC-57178e7f: SV が S の計画を approve_plan で承認すると、種類 approve_plan の仮決めが 1 件（版の番号を含む decision・
// 課題は承認した課題・task_id と question_index は null・questions は版と大きさの 1 件）記録される。
func TestProvisional_ApprovePlanRecordsOnePendingDecisionWithTheVersion(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "s-plan", paSpec(nil))
	f.approve("範囲と達成条件に収まる")
	f.stage(t)
	if n := f.countRows(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'approve_plan' AND result = 'executed'`); n != 1 {
		t.Fatalf("executed approve_plan actions = %d, want 1", n)
	}
	got := pdAll(t, f.s)
	if len(got) != 1 {
		t.Fatalf("decisions = %+v, want 1", got)
	}
	d := got[0]
	act := f.planAction(t, id)
	if d.Kind != ProvisionalKindApprovePlan || d.Status != ProvisionalStatusPending || d.ChallengeID != id || d.TaskID != nil || d.QuestionIndex != nil ||
		d.SupervisorActionID != act.ID || !reflect.DeepEqual(d.Questions, []string{"計画の版 1（大きさ S）を承認してよいか"}) ||
		d.Decision != "計画の版 1 を承認した。\n範囲と達成条件に収まる" || !reflect.DeepEqual(d.Basis, act.Basis) {
		t.Errorf("decision = %+v, want one approve_plan decision for %s with version 1", d, id)
	}
}

// 大きさ M でも種類 approve_plan の仮決めが 1 件記録される。
func TestProvisional_ApprovePlanSizeMRecordsTheSizeInTheQuestion(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "m-plan", paSized("M", 20, 10))
	f.approve("収まる")
	f.stage(t)
	got := pdAll(t, f.s)
	if len(got) != 1 || got[0].Kind != ProvisionalKindApprovePlan || !reflect.DeepEqual(got[0].Questions, []string{"計画の版 1（大きさ M）を承認してよいか"}) {
		t.Fatalf("decisions = %+v, want one approve_plan decision of size M", got)
	}
}

// 起票した課題の ID を渡したときの decision の組み立て（T4 が実際の起票でつなぐ）。起票が無ければ版の文だけで、添え書きは改行を挟んで続く。
func TestProvisional_ApprovePlanDecisionTextWithFiledChallenges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		filed []string
		note  string
		want  string
	}{
		"none":    {nil, "収まる", "計画の版 3 を承認した。\n収まる"},
		"two":     {[]string{"C-7", "C-8"}, "収まる", "計画の版 3 を承認した。受け持たない受入基準 2 件を C-7・C-8 へ起票した。\n収まる"},
		"no note": {[]string{"C-7"}, "", "計画の版 3 を承認した。受け持たない受入基準 1 件を C-7 へ起票した。"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newLimitCase(t)
			v := int64(3)
			a, err := c.s.recordSupervisorAction(ctx, SupervisorActionInput{CycleID: c.cycID, ChallengeID: c.cid, StopKind: StopKindPlanApproval, PlanVersion: &v,
				Hand: HandApprovePlan, Findings: "f", Note: tc.note, Result: ActionExecuted})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.s.db.Write(ctx, func(tx *sql.Tx) error {
				return recordProvisionalDecisions(ctx, tx, a.ID, provisionalRecordOptions{Approval: &provisionalApproval{Size: "L", FiledChallengeIDs: tc.filed}})
			}); err != nil {
				t.Fatal(err)
			}
			got := pdAll(t, c.s)
			if len(got) != 1 || got[0].Decision != tc.want || !reflect.DeepEqual(got[0].Questions, []string{"計画の版 3（大きさ L）を承認してよいか"}) {
				t.Errorf("decisions = %+v, want decision %q", got, tc.want)
			}
		})
	}
}

// AC-a9a91ba1: 計画の承認の出番で SV が escalate を返したとき、仮決めは増えない。
func TestProvisional_PlanApprovalEscalateRecordsNothing(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "esc", paSpec(nil))
	f.inv.result = svResult(map[string]any{"hand": "escalate", "findings": "範囲を確かめた", "recommendation": "分けて承認する案を勧める"})
	f.stage(t)
	if n := f.countRows(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'escalate' AND result = 'executed'`); n != 1 {
		t.Fatalf("executed escalate actions = %d, want 1", n)
	}
	requireNoProvisional(t, f.s)
}

// AC-06e9f9d9: 計画の承認の出番で SV が判断できなかった（結果 failed）とき、仮決めは増えない。
func TestProvisional_PlanApprovalFailedRecordsNothing(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "fail", paSpec(nil))
	f.inv.result = JudgmentLaunchOutput{Result: RunResultErrored, ErrorSummary: "boom"}
	f.stage(t)
	f.wantFailedRecord(t, id)
	requireNoProvisional(t, f.s)
}

// AC-92950224: 種類 approve_plan の仮決めは provisional confirm で認められ、一覧（--all）の status が confirmed になる。
func TestProvisional_ApprovePlanDecisionCanBeConfirmed(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	f.awaiting(t, "s-plan", paSpec(nil))
	f.approve("収まる")
	f.stage(t)
	d, err := f.s.ConfirmProvisionalDecision(context.Background(), "PD-1", verifiedAttestationForTest(t, "PD-1"))
	if err != nil || d.Status != ProvisionalStatusConfirmed || d.Kind != ProvisionalKindApprovePlan {
		t.Fatalf("confirm = %+v, %v, want confirmed approve_plan", d, err)
	}
	if got := pdAll(t, f.s); len(got) != 1 || got[0].Status != ProvisionalStatusConfirmed {
		t.Errorf("list --all = %+v, want one confirmed", got)
	}
}

// AC-c122ad61・AC-b26c2f21・AC-5de61e89・AC-3cd710a9: 手ごとの decision の文を、定数ではなく文面そのものと照らす。
func TestProvisional_DecisionTextsOfTheOtherHandsAreVerbatim(t *testing.T) {
	t.Parallel()
	c := newLimitCase(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		in   SupervisorActionInput
		want string
	}{
		{"split_followup", SupervisorActionInput{Hand: HandSplitFollowup, Note: "別に追う", Conditions: []SupervisorCondition{{Number: 1, Text: "条件"}}},
			"この条件をフォローアップの課題へ回し、残りの条件で判定させた。\n別に追う"},
		{"split_followup without note", SupervisorActionInput{Hand: HandSplitFollowup, Conditions: []SupervisorCondition{{Number: 1, Text: "条件"}}},
			"この条件をフォローアップの課題へ回し、残りの条件で判定させた。"},
		{"replan", SupervisorActionInput{Hand: HandReplan, Note: "NOTE"}, "計画を作り直す（課題を分類済へ戻した）。\nNOTE"},
		{"replan without note", SupervisorActionInput{Hand: HandReplan}, "計画を作り直す（課題を分類済へ戻した）。"},
		{"proceed", SupervisorActionInput{Hand: HandProceed, Note: "NOTE"}, "いまの下書きのまま計画へ進めた。\nNOTE"},
		{"proceed without note", SupervisorActionInput{Hand: HandProceed}, "いまの下書きのまま計画へ進めた。"},
		{"answer", SupervisorActionInput{Hand: HandAnswer, Questions: []SupervisorQuestion{{Question: "q", Answer: "答えの文そのもの"}}}, "答えの文そのもの"},
	} {
		in := tc.in
		in.CycleID, in.ChallengeID, in.TaskID, in.StopKind, in.Findings, in.Result = c.cycID, c.cid, c.task, StopKindChildQuestion, "f", ActionExecuted
		a, err := c.s.recordSupervisorAction(ctx, in)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := c.s.db.Write(ctx, func(tx *sql.Tx) error { return recordProvisionalDecisions(ctx, tx, a.ID, provisionalRecordOptions{}) }); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var got string
		if err := c.s.db.Read(ctx, func(tx *sql.Tx) error {
			return tx.QueryRow(`SELECT decision FROM provisional_decision WHERE supervisor_action_id = ?`, a.ID).Scan(&got)
		}); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: decision = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// 補助の関数は、結果が executed でない対処・手が無い対処・対象の表に無い手の対処からは、答えを持っていても行を書かない。
func TestProvisional_HelperIgnoresActionsThatAreNotExecutedDecisions(t *testing.T) {
	t.Parallel()
	c := newLimitCase(t)
	ctx := context.Background()
	q := []SupervisorQuestion{{Question: "q", Answer: "a"}}
	for name, in := range map[string]SupervisorActionInput{
		"failed": {CycleID: c.cycID, ChallengeID: c.cid, StopKind: StopKindChildQuestion, Hand: HandAnswer, Findings: "f", Questions: q, Result: ActionFailed},
		"rejected": {CycleID: c.cycID, ChallengeID: c.cid, StopKind: StopKindChildQuestion, Hand: HandAnswer, Findings: "f", Questions: q,
			Result: ActionRejected, RejectReason: RejectStateChanged},
		"no hand":  {CycleID: c.cycID, ChallengeID: c.cid, StopKind: StopKindChildQuestion, Findings: "f", Result: ActionFailed},
		"escalate": {CycleID: c.cycID, ChallengeID: c.cid, StopKind: StopKindChildQuestion, Hand: HandEscalate, Findings: "f", Result: ActionExecuted},
	} {
		a, err := c.s.recordSupervisorAction(ctx, in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := c.s.db.Write(ctx, func(tx *sql.Tx) error { return recordProvisionalDecisions(ctx, tx, a.ID, provisionalRecordOptions{}) }); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	requireNoProvisional(t, c.s)
}
