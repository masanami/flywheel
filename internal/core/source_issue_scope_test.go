package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
)

// 計画の欄「取り込み元の範囲」（source_issue_scope。docs/features/partial-source-issue-scope.md）の、出力の検査・型・
// 承認での列への記録を確かめる。上流は偽、ストアは実物。各試験の名前に対応する受入基準の識別（AC-<8 桁>）を書く。

// scopeColumn は課題の challenge.source_issue_scope の列の値（NULL は nil）。
func scopeColumn(t *testing.T, s *Store, id string) *string {
	t.Helper()
	cid, ok := parseChallengeID(id)
	if !ok {
		t.Fatalf("bad challenge id %q", id)
	}
	var out *string
	readForTest(t, s, func(tx *sql.Tx) error {
		var err error
		out, err = challengeSourceIssueScope(context.Background(), tx, cid)
		return err
	})
	return out
}

func wantScope(t *testing.T, got *string, want string) {
	t.Helper()
	switch {
	case want == "" && got != nil:
		t.Errorf("source_issue_scope = %q, want NULL", *got)
	case want != "" && (got == nil || *got != want):
		t.Errorf("source_issue_scope = %v, want %q", got, want)
	}
}

// forSource は、取り込み元の対応が無い課題の出力（起動できる操作へ向ける）にする mut。
func forSource(hasSource bool, mut func(m map[string]any)) func(m map[string]any) {
	return func(m map[string]any) {
		if !hasSource {
			m["repo"], m["operation"] = "harness-repo", "brief"
		}
		mut(m)
	}
}

// 欄の値を plan の出力へ書く mut。value が nil のときは null を書き、omit のときは書かない。
func withScope(value any, omit bool) func(m map[string]any) {
	return func(m map[string]any) {
		if !omit {
			m["source_issue_scope"] = value
		}
	}
}

// AC-f6ce569a: 欄は whole・partial・null・省略を受け付け、ほかの値（"some"・true など）は出力の全体を不正にする。
func TestValidateJ2Output_SourceIssueScopeAcceptsOnlyTheClosedValues(t *testing.T) {
	t.Parallel()
	for _, hasSource := range []bool{true, false} {
		for _, tc := range []struct {
			name    string
			mut     func(m map[string]any)
			invalid bool
		}{
			{"whole", withScope("whole", false), false},
			{"partial", withScope("partial", false), false},
			{"null", withScope(nil, false), false},
			{"省略", withScope(nil, true), false},
			{"some", withScope("some", false), true},
			{"大文字", withScope("Partial", false), true},
			{"空文字", withScope("", false), true},
			{"true", withScope(true, false), true},
			{"数", withScope(1, false), true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				vc := j2TestContext(t, hasSource)
				_, reason := validateJ2OutputReason(j2PlanOutput(forSource(hasSource, tc.mut)), vc)
				if tc.invalid && reason == "" {
					t.Fatalf("source_issue_scope %s was accepted, want the whole output invalid", tc.name)
				}
				if !tc.invalid && reason != "" {
					t.Fatalf("source_issue_scope %s: reason = %q, want valid", tc.name, reason)
				}
			})
		}
	}
}

// AC-f6ce569a: 出力の型（OutputSchemas）にも、欄が whole・partial・null の閉集合で載る。
func TestJ2OutputSchema_SourceIssueScopeIsAClosedSet(t *testing.T) {
	t.Parallel()
	var schema struct {
		Properties map[string]struct {
			Type json.RawMessage `json:"type"`
			Enum []any           `json:"enum"`
		} `json:"properties"`
	}
	var found bool
	for _, named := range OutputSchemas() {
		if named.Name != "J2" {
			continue
		}
		found = true
		if err := json.Unmarshal(named.Schema, &schema); err != nil {
			t.Fatal(err)
		}
	}
	if !found {
		t.Fatal("OutputSchemas has no J2")
	}
	p, ok := schema.Properties["source_issue_scope"]
	if !ok {
		t.Fatal("the J2 output schema lacks source_issue_scope")
	}
	if got := string(p.Type); got != `["string","null"]` {
		t.Errorf("type = %s, want string and null", got)
	}
	var enum []string
	for _, v := range p.Enum {
		s, _ := v.(string)
		enum = append(enum, s)
	}
	if strings.Join(enum, ",") != "whole,partial," || len(p.Enum) != 3 || p.Enum[2] != nil {
		t.Errorf("enum = %v, want [whole partial null]", p.Enum)
	}
}

// deferredScopePlan は受け持たない基準が 1 件ある計画の出力に欄 scope を足した mut。
func deferredScopePlan(scope func(m map[string]any)) func(m map[string]any) {
	return func(m map[string]any) {
		covPlan([]any{covDeferred(covIDA, "後の段に回す")}, []string{covID80, covID81})(m)
		scope(m)
		if m["source_issue_scope"] == "partial" {
			m["question"] = "この計画は最初の区切りだけを扱います。残りは区切り 2「後の段」です。"
		}
	}
}

// AC-dff6f536: 取り込み元の対応がある課題で、deferred_criteria が 1 件以上あり欄が whole・null・省略の計画は不正になり、
// 理由の文に受け持たない基準があることが書かれる。partial なら通る。
func TestValidateJ2Output_DeferredCriteriaNeedPartialWhenTheChallengeHasASource(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		scope func(m map[string]any)
		valid bool
	}{
		{"whole", withScope("whole", false), false},
		{"null", withScope(nil, false), false},
		{"省略", withScope(nil, true), false},
		{"partial", withScope("partial", false), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vc := j2TestContext(t, true)
			vc.CheckCriteria, vc.Criteria = true, covCriteria()
			_, reason := validateJ2OutputReason(j2PlanOutput(deferredScopePlan(tc.scope)), vc)
			switch {
			case tc.valid && reason != "":
				t.Fatalf("reason = %q, want valid", reason)
			case !tc.valid && (!strings.Contains(reason, "deferred_criteria") || !strings.Contains(reason, "does not cover")):
				t.Fatalf("reason = %q, want it to say that the plan has deferred_criteria (acceptance criteria it does not cover)", reason)
			}
		})
	}
}

// AC-dff6f536 の補足: 受け持たない基準が無い計画は、欄が省略でも不正にならない。
func TestValidateJ2Output_NoDeferredCriteriaNeedsNoScope(t *testing.T) {
	t.Parallel()
	vc := j2TestContext(t, true)
	vc.CheckCriteria, vc.Criteria = true, covCriteria()
	out := j2PlanOutput(func(m map[string]any) {
		covPlan(nil, []string{covIDA, covID80, covID81})(m)
	})
	if _, reason := validateJ2OutputReason(out, vc); reason != "" {
		t.Fatalf("reason = %q, want valid", reason)
	}
}

// AC-b5f510ee: 取り込み元の対応が無い課題では、deferred_criteria が 1 件以上あっても欄が省略の計画は、この検査で不正にならない。
func TestValidateJ2Output_DeferredCriteriaWithoutASourceDoesNotNeedPartial(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		scope func(m map[string]any)
	}{
		{"省略", withScope(nil, true)},
		{"null", withScope(nil, false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vc := j2TestContext(t, false)
			vc.CheckCriteria, vc.Criteria = true, covCriteria()
			if _, reason := validateJ2OutputReason(j2PlanOutput(deferredScopePlan(tc.scope)), vc); reason != "" {
				t.Fatalf("reason = %q, want valid", reason)
			}
		})
	}
}

// 承認済みの計画を読み直す検査（CheckCriteria が偽）は、この検査をしない（欄を足す前に承認した計画は欄を持たない）。
func TestValidateJ2Output_TheScopeCheckIsNotMadeWhenReadingAnApprovedPlanAgain(t *testing.T) {
	t.Parallel()
	vc := j2TestContext(t, true)
	if _, reason := validateJ2OutputReason(j2PlanOutput(deferredScopePlan(withScope(nil, true))), vc); reason != "" {
		t.Fatalf("reason = %q, want valid", reason)
	}
}

// scopeFix は、取り込み元（o/r#7）に対応し、計画を 1 回作った課題。
func newScopeFix(t *testing.T, scope func(m map[string]any)) *childPlanFix {
	t.Helper()
	f := newChildPlanFix(t)
	f.planWithScope(t, scope)
	return f
}

func (f *childPlanFix) planWithScope(t *testing.T, scope func(m map[string]any)) {
	t.Helper()
	// S3 の後、取り込み元の Issue がある課題の partial の計画は登録されない（分けるかを聞く）。partial の計画は、S3 より前から承認待ちだった計画として、
	// whole で作った計画の記録を書き換えて用意する。
	probe := map[string]any{}
	scope(probe)
	partial := probe["source_issue_scope"] == "partial"
	_, item := f.plan(t, func(m map[string]any) {
		srcTasks(m, "")
		if partial {
			withScope(nil, true)(m)
			return
		}
		scope(m)
	})
	if item.Outcome != "plan" {
		t.Fatalf("outcome = %q, want plan (%+v)", item.Outcome, item)
	}
	if partial {
		cid, _ := parseChallengeID(f.ch.ID)
		writeForTest(t, f.s, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE task_plan SET spec = json_set(spec, '$.source_issue_scope', 'partial') WHERE challenge_id = ? AND version = (SELECT MAX(version) FROM task_plan WHERE challenge_id = ?)`, cid, cid)
			return err
		})
	}
}

// 計画を差し戻して分類済みへ戻す（計画の作り直し）。
func rejectPlanForTest(t *testing.T, s *Store, id string) {
	t.Helper()
	reason := "範囲を直す"
	prev, err := s.PrepareRejection(context.Background(), id, reason)
	if err != nil {
		t.Fatalf("PrepareRejection: %v", err)
	}
	if _, _, err := s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: id, ExpectedVersion: prev.Version,
		Decision: ApprovalDecisionRejected, Reason: &reason}, verifiedAttestationForTest(t, id)); err != nil {
		t.Fatalf("reject: %v", err)
	}
}

// AC-f3c40aeb: 取り込み元の対応がある課題で、計画の承認の前は、列は NULL のまま（計画を作っても、差し戻しても）。
func TestPlanApproval_SourceIssueScopeIsNullBeforeTheApproval(t *testing.T) {
	t.Parallel()
	f := newScopeFix(t, withScope("partial", false))
	wantScope(t, scopeColumn(t, f.s, f.ch.ID), "")
	rejectPlanForTest(t, f.s, f.ch.ID)
	wantScope(t, scopeColumn(t, f.s, f.ch.ID), "")
}

// AC-2eb6a7b9: 取り込み元の対応がある課題で、欄が partial の計画を承認すると、列は 'partial' になる。
func TestPlanApproval_PartialIsRecorded(t *testing.T) {
	t.Parallel()
	f := newScopeFix(t, withScope("partial", false))
	if err := approvePlanForTest(t, f.s, f.ch.ID, ttyAtt(t, f.ch.ID)); err != nil {
		t.Fatalf("approve: %v", err)
	}
	wantScope(t, scopeColumn(t, f.s, f.ch.ID), "partial")
}

// AC-a8449b08: 取り込み元の対応がある課題で、欄が whole・null・省略の計画を承認すると、列は 'whole' になる。
func TestPlanApproval_WholeNullAndOmittedAreRecordedAsWhole(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		scope func(m map[string]any)
	}{
		{"whole", withScope("whole", false)},
		{"null", withScope(nil, false)},
		{"省略", withScope(nil, true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newScopeFix(t, tc.scope)
			if err := approvePlanForTest(t, f.s, f.ch.ID, ttyAtt(t, f.ch.ID)); err != nil {
				t.Fatalf("approve: %v", err)
			}
			wantScope(t, scopeColumn(t, f.s, f.ch.ID), "whole")
		})
	}
}

// AC-2cb60ba1: 取り込み元の対応が無い課題の計画を承認しても、列は NULL のまま（欄が partial でも）。
func TestPlanApproval_WithoutASourceTheColumnStaysNull(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		scope func(m map[string]any)
	}{
		{"省略", withScope(nil, true)},
		{"whole", withScope("whole", false)},
		{"partial", withScope("partial", false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newJ2Fixture(t)
			ch := f.newClassified(t, "no source", "P1")
			res, err := f.run(t, succeededInvoker(j2OutputFor(false, tc.scope)), idPtr(ch.ID))
			if err != nil || len(res.Items) != 1 || res.Items[0].Outcome != "plan" {
				t.Fatalf("plan: %v %+v", err, res)
			}
			if err := approvePlanForTest(t, f.s, ch.ID, ttyAtt(t, ch.ID)); err != nil {
				t.Fatalf("approve: %v", err)
			}
			wantScope(t, scopeColumn(t, f.s, ch.ID), "")
		})
	}
}

// AC-dc4c966c: 計画を作り直して承認すると、列は新しい計画の値で上書きされる（whole → partial と partial → whole の両方）。
func TestPlanApproval_AReplanOverwritesTheColumn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		first, next func(m map[string]any)
		wantFirst   string
		wantNext    string
	}{
		{"whole から partial", withScope("whole", false), withScope("partial", false), "whole", "partial"},
		{"partial から whole", withScope("partial", false), withScope(nil, true), "partial", "whole"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newScopeFix(t, tc.first)
			if err := approvePlanForTest(t, f.s, f.ch.ID, ttyAtt(t, f.ch.ID)); err != nil {
				t.Fatalf("approve: %v", err)
			}
			wantScope(t, scopeColumn(t, f.s, f.ch.ID), tc.wantFirst)
			f.replan(t, tc.next)
			if err := approvePlanForTest(t, f.s, f.ch.ID, ttyAtt(t, f.ch.ID)); err != nil {
				t.Fatalf("approve again: %v", err)
			}
			wantScope(t, scopeColumn(t, f.s, f.ch.ID), tc.wantNext)
		})
	}
}

// replan は承認した計画を作り直す（課題を分類済みへ戻して計画を作り直す）。承認の後に状態を戻すので、SQL で戻す。
func (f *childPlanFix) replan(t *testing.T, scope func(m map[string]any)) {
	t.Helper()
	cid, _ := parseChallengeID(f.ch.ID)
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET status = ? WHERE id = ?`, string(StatusClassified), cid)
		return err
	})
	f.planWithScope(t, scope)
}

// AC-380da673: 列が 'partial' のとき、続きのタスクを足しても（承認を伴わない足す処理）、列は 'partial' のまま。
func TestExpandApply_TheColumnStaysPartialWhenTasksAreAdded(t *testing.T) {
	t.Parallel()
	f := expandDoneFixture(t)
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET source_issue_scope = 'partial' WHERE id = ?`, f.cid())
		return err
	})
	f.expand(t, &expandRecorder{out: []byte(expandAddOutput(nil))})
	if adds := f.additions(t); len(adds) != 1 || adds[0].State != TaskAdditionApplied {
		t.Fatalf("additions = %+v, want one applied", adds)
	}
	wantScope(t, scopeColumn(t, f.s, f.id), "partial")
}

// AC-380da673: 列が 'partial' のとき、上限を超える足す依頼を人が add と答えて続きのタスクが入っても（回答の経路）、列は 'partial' のまま。
func TestHoldAnswerTaskAddition_TheColumnStaysPartialWhenTheOwnerAnswersAdd(t *testing.T) {
	t.Parallel()
	f := overLimitHeld(t)
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET source_issue_scope = 'partial' WHERE id = ?`, f.cid())
		return err
	})
	if _, err := f.answerHold(t, taskAddOptionAdd); err != nil {
		t.Fatalf("answer add: %v", err)
	}
	if f.taskByKey(t, "c") == nil {
		t.Fatal("the added task c does not exist, want the add answer to have applied the addition")
	}
	wantScope(t, scopeColumn(t, f.s, f.id), "partial")
}

// 承認の後に取り込み元の対応を外した課題の計画を作り直して承認すると、前の承認の値は残らず、列は NULL になる。
func TestPlanApproval_ARedoAfterUnbindingClearsTheColumn(t *testing.T) {
	t.Parallel()
	f := newScopeFix(t, withScope("partial", false))
	if err := approvePlanForTest(t, f.s, f.ch.ID, ttyAtt(t, f.ch.ID)); err != nil {
		t.Fatalf("approve: %v", err)
	}
	wantScope(t, scopeColumn(t, f.s, f.ch.ID), "partial")
	if _, err := f.s.UnbindChallenge(context.Background(), ChannelCLI, f.ch.ID); err != nil {
		t.Fatalf("unbind: %v", err)
	}
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		cid, _ := parseChallengeID(f.ch.ID)
		_, err := tx.Exec(`UPDATE challenge SET status = ? WHERE id = ?`, string(StatusClassified), cid)
		return err
	})
	// 対応を外した課題の計画は、取り込み元の子を持たない形（起動できる操作）で出す。
	res, err := f.run(t, succeededInvoker(j2OutputFor(false, withScope("partial", false))), idPtr(f.ch.ID))
	if err != nil || len(res.Items) != 1 || res.Items[0].Outcome != "plan" {
		t.Fatalf("replan: %v %+v", err, res)
	}
	if err := approvePlanForTest(t, f.s, f.ch.ID, ttyAtt(t, f.ch.ID)); err != nil {
		t.Fatalf("approve again: %v", err)
	}
	wantScope(t, scopeColumn(t, f.s, f.ch.ID), "")
}
