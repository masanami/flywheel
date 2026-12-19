package core

// 仮決めの区分・要約・理由・ほかの案の記録（docs/features/supervisor-provisional-decisions.md の §8・決定 14。S5）を、実ストアで確かめる。
// 子の問い・契約の待ち（品質検査の待ち）・人あてのゲート・下書きの問い・proceed・split_followup・replan・approve_plan の各経路で、
// 行に書く区分が §8 の表の順で決まり、要約・理由・ほかの案が規則どおりに読めること。

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// declAnswerJSON は手 answer の出力（答えごとに、"答え|根拠の path" と、区分などの申告の欄を足す写像）。
func declAnswerJSON(t *testing.T, top map[string]any, answers ...map[string]any) string {
	t.Helper()
	list := make([]any, len(answers))
	for i, a := range answers {
		list[i] = a
	}
	m := map[string]any{"hand": "answer", "findings": "調べた", "note": "", "basis": []any{}, "recommendation": "", "options": []any{}, "conditions": []any{}, "answers": list}
	for k, v := range top {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// declAnswer は 1 件の答え（根拠は docs/a.md）。extra に review_class・summary・reason・alternatives を入れる。
func declAnswer(answer string, extra map[string]any) map[string]any {
	m := map[string]any{"answer": answer, "basis": []any{map[string]any{"path": "docs/a.md", "locator": "節"}}}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func pdByIndex(t *testing.T, s *Store) []ProvisionalDecision {
	t.Helper()
	return pdAll(t, s)
}

// 1 回の対処で 2 問に答え、区分が違うと、行ごとに違う区分になる。要約・理由・ほかの案は、答えごとの申告か、無いときの規則。
func TestProvisionalClass_OneActionWithTwoAnswersRecordsADifferentClassPerRow(t *testing.T) {
	t.Parallel()
	c := newLimitCase(t)
	root := childWorkspace(t)
	qs := []ChildQuestion{{Question: "どちらにするか\n補足"}, {Question: "名前は", Options: []string{"案 A", "案 B", "案 C"}}}
	out, flaw := inspectChildQuestionOutput(svRun(declAnswerJSON(t, nil,
		declAnswer("foo", map[string]any{"review_class": "record_only", "summary": "  名前を\nfoo にした ", "reason": "受入基準の書き方だけ", "alternatives": []any{"bar", 7, " "}}),
		declAnswer("案 B", nil))), childOffered, qs, root)
	if flaw != nil {
		t.Fatalf("flaw = %+v", flaw)
	}
	task := int64(1)
	req := supervisorHandRequest{CycleID: c.cycID, Target: supervisorTarget{ChallengeID: 1, TaskID: &task, StopKind: StopKindChildQuestion}, Output: *out}
	if _, executed, err := c.s.recordSupervisorAnswer(context.Background(), req, qs); err != nil || !executed {
		t.Fatalf("executed = %v, err = %v", executed, err)
	}
	got := pdByIndex(t, c.s)
	if len(got) != 2 {
		t.Fatalf("decisions = %+v, want 2", got)
	}
	first, second := got[0], got[1]
	if first.ReviewClass != ReviewClassRecordOnly || first.Summary != "名前を foo にした" || first.Reason != "受入基準の書き方だけ" || !reflect.DeepEqual(first.Alternatives, []string{"bar"}) {
		t.Errorf("row 1 = class %q summary %q reason %q alternatives %v, want the declared values", first.ReviewClass, first.Summary, first.Reason, first.Alternatives)
	}
	// 2 つ目は申告が無い: 見てほしいもの。要約は問いの 1 行目と決めたことの 1 行目、理由は添え書きと調べた内容、ほかの案は選ばなかった選択肢。
	if second.ReviewClass != ReviewClassReview || second.Summary != "名前は → 案 B" || second.Reason != "調べた" || !reflect.DeepEqual(second.Alternatives, []string{"案 A", "案 C"}) {
		t.Errorf("row 2 = class %q summary %q reason %q alternatives %v, want review with the composed values", second.ReviewClass, second.Summary, second.Reason, second.Alternatives)
	}
	if got := first.Summary; strings.ContainsAny(got, "\n") {
		t.Errorf("summary %q has a newline, want one line", got)
	}
}

// 申告が record_only の完全一致でないとき（欠け・null・知らない値・型違い）は、すべて見てほしいものになる。
func TestProvisionalClass_AnUnreadableDeclarationRecordsReview(t *testing.T) {
	t.Parallel()
	for name, v := range map[string]any{"absent": "<absent>", "null": nil, "unknown": "important", "upper case": "RECORD_ONLY", "number": 3, "array": []any{"record_only"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newLimitCase(t)
			root := childWorkspace(t)
			qs := []ChildQuestion{{Question: "q"}}
			extra := map[string]any{"review_class": v}
			if v == "<absent>" {
				extra = nil
			}
			out, flaw := inspectChildQuestionOutput(svRun(declAnswerJSON(t, nil, declAnswer("x", extra))), childOffered, qs, root)
			if flaw != nil {
				t.Fatalf("flaw = %+v, want the output accepted", flaw)
			}
			task := int64(1)
			req := supervisorHandRequest{CycleID: c.cycID, Target: supervisorTarget{ChallengeID: 1, TaskID: &task, StopKind: StopKindChildQuestion}, Output: *out}
			if _, executed, err := c.s.recordSupervisorAnswer(context.Background(), req, qs); err != nil || !executed {
				t.Fatalf("executed = %v, err = %v", executed, err)
			}
			if got := pdAll(t, c.s); len(got) != 1 || got[0].ReviewClass != ReviewClassReview {
				t.Errorf("decisions = %+v, want one review", got)
			}
		})
	}
}

// 品質検査の待ち: fix・rerun で答えたものは、監督役が review と書いていても記録だけ。abort は申告に従う（無ければ見てほしいもの）。
func TestProvisionalClass_QualityGateAnswers(t *testing.T) {
	t.Parallel()
	const log = ".flywheel/flow/runs/ext-1/logs/quality.1.stderr"
	for _, c := range []struct {
		name     string
		ra       ContractRequestedAction
		answer   string
		declared any
		want     ReviewClass
	}{
		{"failed gate fix declared review", qualityFailedAction(), "fix", "review", ReviewClassRecordOnly},
		{"failed gate fix with no declaration", qualityFailedAction(), "fix", nil, ReviewClassRecordOnly},
		{"failed gate rerun declared review", qualityFailedAction(), "rerun", "review", ReviewClassRecordOnly},
		{"stalled gate rerun declared review", qualityStalledAction(), "rerun", "review", ReviewClassRecordOnly},
		{"failed gate abort declared record_only", qualityFailedAction(), "abort", "record_only", ReviewClassRecordOnly},
		{"failed gate abort with no declaration", qualityFailedAction(), "abort", nil, ReviewClassReview},
		{"stalled gate abort declared review", qualityStalledAction(), "abort", "review", ReviewClassReview},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := qualityFixture(t, c.ra)
			a := map[string]any{"answer": c.answer, "basis": []any{map[string]any{"path": log, "locator": "末尾"}}}
			if c.declared != nil {
				a["review_class"] = c.declared
			}
			f.pollSV(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(declAnswerJSON(t, nil, a))}})
			rows := f.count(t, `SELECT COUNT(*) FROM provisional_decision`)
			if rows != 1 {
				t.Fatalf("provisional decisions = %d, want 1", rows)
			}
			if got := f.queryString(t, `SELECT review_class FROM provisional_decision`).String; got != string(c.want) {
				t.Errorf("review_class = %q, want %q", got, c.want)
			}
		})
	}
}

// 品質検査の待ちでない待ち（選択肢の並びが違う人あてのゲート）には、固定の規則を当てない。人あてのゲートは、結果が決まった後に、答えたときの申告で仮決めを書く。
func TestProvisionalClass_HumanGateKeepsTheDeclarationUntilTheGateIsResolved(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	var atCall int64 = -1
	f.client.onResume = func() { atCall = f.count(t, `SELECT COUNT(*) FROM provisional_decision`) }
	a := declAnswer("follow-decision", map[string]any{"review_class": "record_only", "summary": "逸脱を認めて進める", "reason": "範囲は変わらない"})
	a["basis"] = []any{map[string]any{"path": gateBasis, "locator": "節"}}
	f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(declAnswerJSON(t, map[string]any{"note": "逸脱を認めて進める"}, a))}})
	if atCall != 0 {
		t.Errorf("provisional decisions while the gate was being resolved = %d, want 0 (written after the result is known)", atCall)
	}
	got := pdAll(t, f.s)
	if len(got) != 1 {
		t.Fatalf("decisions = %+v, want 1", got)
	}
	d := got[0]
	if d.ReviewClass != ReviewClassRecordOnly || d.Summary != "逸脱を認めて進める" || d.Reason != "範囲は変わらない" || !reflect.DeepEqual(d.Alternatives, []string{"abort"}) {
		t.Errorf("decision = class %q summary %q reason %q alternatives %v, want the declaration carried over (the other option as the alternative)", d.ReviewClass, d.Summary, d.Reason, d.Alternatives)
	}
	// 対処の記録の questions の要素にも、答えたときの申告が残る。
	if got := f.queryString(t, `SELECT json_extract(questions, '$[0].review_class') FROM supervisor_action`).String; got != "record_only" {
		t.Errorf("questions[0].review_class = %q, want record_only", got)
	}
}

// 人あてのゲートで、口が断った・失敗したときは仮決めを書かない。要素に区分が無い（この変更の前に pending で書かれた）記録を executed にすると、見てほしいもの。
func TestProvisionalClass_FinishingAPendingGateAction(t *testing.T) {
	t.Parallel()
	t.Run("an element without a class is review", func(t *testing.T) {
		t.Parallel()
		f := delegatedGateFixture(t, deviationAction("REPORT"))
		f.insertAnswerAction(t, ActionPending)
		if changed, err := f.s.finishSupervisorGateAction(context.Background(), 1, ActionExecuted, ""); err != nil || !changed {
			t.Fatalf("finish = %v, %v", changed, err)
		}
		got := pdAll(t, f.s)
		if len(got) != 1 || got[0].ReviewClass != ReviewClassReview {
			t.Fatalf("decisions = %+v, want one review", got)
		}
	})
	for _, c := range []struct {
		name   string
		to     SupervisorActionResult
		reason SupervisorRejectReason
	}{{"rejected", ActionRejected, RejectStateChanged}, {"failed", ActionFailed, ""}} {
		t.Run(c.name+" writes no row", func(t *testing.T) {
			t.Parallel()
			f := delegatedGateFixture(t, deviationAction("REPORT"))
			f.insertAnswerAction(t, ActionPending)
			if _, err := f.s.finishSupervisorGateAction(context.Background(), 1, c.to, c.reason); err != nil {
				t.Fatal(err)
			}
			requireNoProvisional(t, f.s)
		})
	}
}

// split_followup・replan は、申告に関わらず見てほしいもの。要約・理由・ほかの案は、出力の最上位の申告を使う。
func TestProvisionalClass_SplitFollowupAndReplanAreAlwaysReview(t *testing.T) {
	t.Parallel()
	for _, class := range []string{"record_only", "review", ""} {
		t.Run("split_followup declared "+class, func(t *testing.T) {
			t.Parallel()
			f := newSplitFixture(t, [2]string{splitCondA, "after_release"}, [2]string{splitCondB, "after_human_action"})
			d := SVDeclaration{ReviewClass: svLenientText(class), Summary: "条件を別の課題へ回した", Reason: "範囲が広がるため", Alternatives: svLenientList{"回さずに進める"}}
			o, err := f.s.applySupervisorHand(context.Background(), supervisorHandRequest{CycleID: f.cycle(t, 300), Target: f.tg, Decl: f.agent,
				Output: SVOutput{Hand: HandSplitFollowup, Findings: "回す", Note: "別に追う", Conditions: []int{2, 1}, SVDeclaration: d}})
			if err != nil || o.Result != ActionExecuted {
				t.Fatalf("outcome = %+v, err = %v", o, err)
			}
			got := pdAll(t, f.s)
			if len(got) != 1 || got[0].ReviewClass != ReviewClassReview || got[0].Summary != "条件を別の課題へ回した" || got[0].Reason != "範囲が広がるため" ||
				!reflect.DeepEqual(got[0].Alternatives, []string{"回さずに進める"}) {
				t.Errorf("decisions = %+v, want one review with the declared display values", got)
			}
		})
		t.Run("replan declared "+class, func(t *testing.T) {
			t.Parallel()
			f := newSBFixture(t)
			tg := f.hold(t, StatusInProgress, StopKindDelegateStopped, true)
			o, err := f.s.applySupervisorHand(context.Background(), supervisorHandRequest{CycleID: f.cycle(t, 300), Target: tg, Decl: f.agent,
				Output: SVOutput{Hand: HandReplan, Findings: "FINDINGS-SB", Note: "NOTE-RP", SVDeclaration: SVDeclaration{ReviewClass: svLenientText(class)}}})
			if err != nil || o.Result != ActionExecuted {
				t.Fatalf("outcome = %+v, err = %v", o, err)
			}
			got := pdAll(t, f.s)
			if len(got) != 1 || got[0].ReviewClass != ReviewClassReview {
				t.Errorf("decisions = %+v, want one review", got)
			}
			// 申告の要約が無いときは、問い（調べた内容の 1 行目）と決めたことの 1 行目から組み立てる。理由は添え書きと調べた内容。
			if got[0].Summary != "FINDINGS-SB → 計画を作り直す（課題を分類済へ戻した）。" || got[0].Reason != "NOTE-RP\nFINDINGS-SB" || len(got[0].Alternatives) != 0 {
				t.Errorf("composed values = %q / %q / %v", got[0].Summary, got[0].Reason, got[0].Alternatives)
			}
		})
	}
}

// 下書きの問い: 答えごとの申告で行ごとに区分が決まる（null の答えを挟んでも、答えた問いの申告が対応する）。選択肢のある問いは、選ばなかった見出しがほかの案。
func TestProvisionalClass_SpecQuestionAnswersFollowTheirOwnDeclaration(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	f.sv.out = spqAnswers(
		withDeclaration(spqAnswer("a", "memory/a.md"), map[string]any{"review_class": "record_only", "summary": "a にした", "reason": "文言だけ", "alternatives": []any{"申告の案"}}),
		withDeclaration(spqAnswer("d", "memory/a.md"), nil),
	)
	f.poll(t)
	got := pdAll(t, f.s)
	if len(got) != 2 {
		t.Fatalf("decisions = %+v, want 2", got)
	}
	if got[0].ReviewClass != ReviewClassRecordOnly || got[0].Summary != "a にした" || got[0].Reason != "文言だけ" || !reflect.DeepEqual(got[0].Alternatives, []string{"b"}) {
		t.Errorf("row 1 = %q %q %q %v, want record_only with the heading not chosen as the alternative (not the declared one)", got[0].ReviewClass, got[0].Summary, got[0].Reason, got[0].Alternatives)
	}
	if got[1].ReviewClass != ReviewClassReview || got[1].Summary != "問いの二 → d" || !reflect.DeepEqual(got[1].Alternatives, []string{"c"}) {
		t.Errorf("row 2 = %q %q %v, want review composed from the question and the answer", got[1].ReviewClass, got[1].Summary, got[1].Alternatives)
	}
}

func withDeclaration(a map[string]any, extra map[string]any) map[string]any {
	for k, v := range extra {
		a[k] = v
	}
	return a
}

// 下書きの問いの番号（choice）で答えたときも、ほかの案は選ばなかった見出し。品質検査の待ちの規則は、下書きの問いの選択肢が同じ並びでも当てない。
func TestProvisionalClass_SpecQuestionChoiceByNumber(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	a1 := spqAnswer("ignored", "memory/a.md")
	a1["choice"] = 2
	f.sv.out = spqAnswers(a1, spqAnswer("c", "memory/a.md"))
	f.poll(t)
	got := pdAll(t, f.s)
	if len(got) != 2 || got[0].Decision != "b" || !reflect.DeepEqual(got[0].Alternatives, []string{"a"}) {
		t.Fatalf("decisions = %+v, want the chosen heading b and the alternative a", got)
	}
}

// proceed: 出力の最上位の申告を使う（record_only と書いたときだけ記録だけ）。申告が無ければ見てほしいもの。
func TestProvisionalClass_ProceedUsesTheTopLevelDeclaration(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		top  map[string]any
		want ReviewClass
	}{
		{"record_only", map[string]any{"review_class": "record_only", "summary": "言い回しだけ", "reason": "振る舞いは同じ", "alternatives": []any{"直してから進める"}}, ReviewClassRecordOnly},
		{"no declaration", nil, ReviewClassReview},
		{"null", map[string]any{"review_class": nil, "summary": nil}, ReviewClassReview},
		{"unknown", map[string]any{"review_class": "minor"}, ReviewClassReview},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := spqLimit(t, nil)
			f.sv.out = spqHand(t, "proceed", "言い回しだけで、振る舞いも範囲も変えない", []any{}, func(m map[string]any) {
				for k, v := range c.top {
					m[k] = v
				}
			})
			f.poll(t)
			got := pdAll(t, f.s)
			if len(got) != 1 || got[0].ReviewClass != c.want {
				t.Fatalf("decisions = %+v, want one %s", got, c.want)
			}
			if c.top["summary"] == "言い回しだけ" {
				if got[0].Summary != "言い回しだけ" || got[0].Reason != "振る舞いは同じ" || !reflect.DeepEqual(got[0].Alternatives, []string{"直してから進める"}) {
					t.Errorf("display values = %q / %q / %v, want the declared ones", got[0].Summary, got[0].Reason, got[0].Alternatives)
				}
			}
		})
	}
}

// 下書きの問いで 1 回目が不備・2 回目が通ったとき、仮決めに入る申告は 2 回目のもの。
func TestProvisionalClass_ProceedAfterARetryUsesTheSecondOutputsDeclaration(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	first := spqFlawed()
	f.sv.outs = []JudgmentLaunchOutput{first, spqHand(t, "proceed", "振る舞いも範囲も変えない", []any{}, func(m map[string]any) {
		m["review_class"], m["summary"] = "record_only", "2 回目の要約"
	})}
	f.poll(t)
	got := pdAll(t, f.s)
	if len(got) != 1 || got[0].ReviewClass != ReviewClassRecordOnly || got[0].Summary != "2 回目の要約" {
		t.Fatalf("decisions = %+v, want the second output's declaration", got)
	}
}

// 計画の承認の代行（S・M・条件つきの L）は、常に記録だけ。要約に計画の版が入り、監督役が要約を書いていても使わない。理由は根拠、ほかの案は空。
func TestProvisionalClass_ApprovePlanIsAlwaysRecordOnly(t *testing.T) {
	t.Parallel()
	f := newPlanApprovalFixture(t)
	id := f.awaiting(t, "s-plan", paSpec(nil))
	f.approve("範囲と達成条件に収まる")
	f.stage(t)
	got := pdAll(t, f.s)
	if len(got) != 1 {
		t.Fatalf("decisions = %+v, want 1", got)
	}
	d := got[0]
	if d.ChallengeID != id || d.ReviewClass != ReviewClassRecordOnly || d.Summary != "計画の第 1 版を承認した" || len(d.Alternatives) != 0 || d.Alternatives == nil {
		t.Errorf("decision = class %q summary %q alternatives %#v, want record_only with the plan version and an empty (non-nil) alternatives", d.ReviewClass, d.Summary, d.Alternatives)
	}
	if len(d.Basis) > 0 {
		if want := d.Basis[0].Path + "（" + d.Basis[0].Locator + "）"; !strings.HasPrefix(d.Reason, want) {
			t.Errorf("reason = %q, want it to start with the basis %q", d.Reason, want)
		}
	} else if d.Reason == "" {
		t.Errorf("reason is empty, want the note and findings when there is no basis")
	}
	if d.Status != ProvisionalStatusPending {
		t.Errorf("status = %q, want pending (a record_only row is not confirmed automatically)", d.Status)
	}
}

// 計画の承認は、大きさ S・M と条件つきの L のどれでも、監督役の申告（出力の最上位の区分・要約）にかかわらず記録だけのものになる。
// 要約は計画の版で、監督役が書いた要約は使わない。理由は、根拠があれば根拠（path（locator））、無ければ添え書きと調べたこと。
func TestProvisionalClass_ApprovePlanIsRecordOnlyForSMAndConditionalL(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		spec       string
		wantSize   string
		withBasis  bool
		declaredTo map[string]any
	}{
		"S":                           {spec: paSpec(nil), wantSize: "S"},
		"M":                           {spec: paSized("M", 20, 10), wantSize: "M"},
		"conditional L":               {spec: paLFileable(nil), wantSize: "L"},
		"M declared review":           {spec: paSized("M", 20, 10), wantSize: "M", declaredTo: map[string]any{"review_class": "review", "summary": "監督役が書いた要約", "reason": "監督役が書いた理由", "alternatives": []any{"別の案"}}},
		"conditional L with a basis":  {spec: paLFileable(nil), wantSize: "L", withBasis: true, declaredTo: map[string]any{"review_class": "review", "summary": "監督役が書いた要約"}},
		"S with a basis and declared": {spec: paSpec(nil), wantSize: "S", withBasis: true, declaredTo: map[string]any{"review_class": "review"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPlanApprovalFixture(t)
			id := f.awaiting(t, "plan", tc.spec)
			out := map[string]any{"hand": "approve_plan", "note": "範囲と達成条件に収まる", "findings": "計画を読んだ", "recommendation": ""}
			if tc.withBasis {
				writeWorkspaceFile(t, f.s.Workspace(), "docs/a.md", "# 節\n")
				out["basis"] = []any{map[string]any{"path": "docs/a.md", "locator": "節"}}
			}
			for k, v := range tc.declaredTo {
				out[k] = v
			}
			f.inv.result = svResult(out)
			f.stage(t)
			got := pdAll(t, f.s)
			if len(got) != 1 {
				t.Fatalf("decisions = %+v, want 1", got)
			}
			d := got[0]
			if d.ChallengeID != id || d.Kind != ProvisionalKindApprovePlan || d.ReviewClass != ReviewClassRecordOnly {
				t.Fatalf("decision = %+v, want an approve_plan decision of class record_only", d)
			}
			if d.Summary != "計画の第 1 版を承認した" || !reflect.DeepEqual(d.Questions, []string{"計画の版 1（大きさ " + tc.wantSize + "）を承認してよいか"}) {
				t.Errorf("summary = %q questions = %v, want the plan version (never the supervisor's own summary) and size %s", d.Summary, d.Questions, tc.wantSize)
			}
			if d.Alternatives == nil || len(d.Alternatives) != 0 {
				t.Errorf("alternatives = %#v, want an empty non-nil list", d.Alternatives)
			}
			if tc.withBasis {
				if want := "docs/a.md（節）"; !strings.HasPrefix(d.Reason, want) {
					t.Errorf("reason = %q, want it to start with the basis %q", d.Reason, want)
				}
			} else if !strings.Contains(d.Reason, "範囲と達成条件に収まる") {
				t.Errorf("reason = %q, want the note when there is no basis", d.Reason)
			}
			if d.Status != ProvisionalStatusPending {
				t.Errorf("status = %q, want pending", d.Status)
			}
		})
	}
}

// 一覧と件数: 既定は未確認の見てほしいものだけ、all は記録だけのものと確かめ済みを含む全部。件数（provisional_pending・対話の欄の文）も同じ数え方。
func TestProvisionalClass_DefaultListAndCountsOnlyTheUnconfirmedReview(t *testing.T) {
	t.Parallel()
	c := newLimitCase(t)
	insertProvisionalRows(t, c.s, []provisionalSeed{
		{class: "review"}, {class: "record_only"}, {class: "record_only"}, {class: "review"}, {class: "record_only"}, {class: "review", status: "confirmed"},
	})
	ctx := context.Background()
	def, err := c.s.ListProvisionalDecisions(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	all, err := c.s.ListProvisionalDecisions(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(def) != 2 || len(all) != 6 {
		t.Fatalf("default = %d rows, all = %d rows, want 2 and 6", len(def), len(all))
	}
	for _, d := range def {
		if d.ReviewClass != ReviewClassReview || d.Status != ProvisionalStatusPending {
			t.Errorf("default list has %+v, want only pending review rows", d)
		}
		if d.ChallengeStatus != StatusInProgress {
			t.Errorf("challenge_status = %q, want the challenge's current status in_progress", d.ChallengeStatus)
		}
	}
	classes := map[ReviewClass]int{}
	for _, d := range all {
		classes[d.ReviewClass]++
	}
	if classes[ReviewClassReview] != 3 || classes[ReviewClassRecordOnly] != 3 {
		t.Errorf("classes in the full list = %v, want 3 and 3", classes)
	}
	ov, err := c.s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ov.ProvisionalPending != 2 {
		t.Errorf("provisional_pending = %d, want 2", ov.ProvisionalPending)
	}
	// 記録だけのものは pending のまま。ID を指定した認める・直すは、いまどおり受ける。
	var recordOnly string
	for _, d := range all {
		if d.ReviewClass == ReviewClassRecordOnly {
			recordOnly = d.ID
			if d.Status != ProvisionalStatusPending {
				t.Errorf("%s status = %q, want pending", d.ID, d.Status)
			}
		}
	}
	if _, err := c.s.PrepareProvisionalConfirm(ctx, recordOnly); err != nil {
		t.Errorf("PrepareProvisionalConfirm(%s) = %v, want a record_only row accepted", recordOnly, err)
	}
}

// 記録だけのものだけなら、件数は 0 で既定の一覧は空の配列。見てほしいものが多くても、件数で切らない。
func TestProvisionalClass_OnlyRecordOnlyMeansZeroAndManyReviewRowsAreAllReturned(t *testing.T) {
	t.Parallel()
	c := newLimitCase(t)
	insertProvisionalRows(t, c.s, []provisionalSeed{{class: "record_only"}, {class: "record_only"}})
	def, err := c.s.ListProvisionalDecisions(context.Background(), false)
	if err != nil || def == nil || len(def) != 0 {
		t.Fatalf("default list = %#v, err = %v, want an empty non-nil slice", def, err)
	}
	if ov, err := c.s.GetOverviewFor(context.Background(), nil); err != nil || ov.ProvisionalPending != 0 {
		t.Fatalf("overview = %+v, err = %v, want provisional_pending 0", ov, err)
	}
	many := make([]provisionalSeed, 25)
	for i := range many {
		many[i] = provisionalSeed{class: "review"}
	}
	c2 := newLimitCase(t)
	insertProvisionalRows(t, c2.s, many)
	if def, err := c2.s.ListProvisionalDecisions(context.Background(), false); err != nil || len(def) != 25 {
		t.Fatalf("default list = %d rows, err = %v, want all 25 (not cut by a count)", len(def), err)
	}
}

type provisionalSeed struct {
	class  string
	status string
}

// insertProvisionalRows は、課題 C-1 の仮決めの行を、対処の記録 1 件につき 1 行で直接書く（区分を指定するため）。
func insertProvisionalRows(t *testing.T, s *Store, seeds []provisionalSeed) {
	t.Helper()
	ctx := context.Background()
	for i, seed := range seeds {
		act, err := s.recordSupervisorAction(ctx, SupervisorActionInput{CycleID: "Y-1", ChallengeID: "C-1", StopKind: StopKindChildQuestion, Hand: HandReplan, Findings: "f", Result: ActionExecuted})
		if err != nil {
			t.Fatal(err)
		}
		status := seed.status
		if status == "" {
			status = "pending"
		}
		if err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, kind, questions, decision, basis, recorded_at, status, review_class)
				VALUES (1, ?, 'replan', '[]', ?, '[]', '2026-01-01T00:00:00.000Z', ?, ?)`, act.ID, "決めたこと"+string(rune('A'+i)), status, seed.class)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}
