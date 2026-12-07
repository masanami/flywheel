package core

// #1576: 完了確認の本文（J5 の出力の completion_brief）の型・検査・記録を固定する。

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func briefValue(mut func(m map[string]any)) map[string]any {
	m := map[string]any{
		"changes": "CHANGES", "verification": "VERIFICATION", "remaining": "REMAINING",
		"recommendation": "approve", "recommendation_reason": "RECOMMEND-REASON",
	}
	if mut != nil {
		mut(m)
	}
	return m
}

// j5OutBrief は completion_brief を持つ J5 の出力。brief が nil なら null。
func j5OutBrief(verdict string, feedback, question, brief any) JudgmentLaunchOutput {
	b, _ := json.Marshal(map[string]any{
		"verdict": verdict, "reason": "REASON-" + verdict, "feedback": feedback, "question": question, "completion_brief": brief,
	})
	return JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: b, ReportedTotalCostUSD: float64Ptr(0.5)}
}

func TestJ5OutputSchema_CompletionBriefIsANullableClosedObjectWithTheLimits(t *testing.T) {
	t.Parallel()
	type node struct {
		Type                 any             `json:"type"`
		Enum                 []string        `json:"enum"`
		MaxLength            int             `json:"maxLength"`
		Required             []string        `json:"required"`
		AdditionalProperties any             `json:"additionalProperties"`
		Properties           map[string]node `json:"properties"`
	}
	var raw struct {
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(j5OutputSchema(), &raw); err != nil {
		t.Fatal(err)
	}
	// 印が無いと、値の制約がプロバイダへ届き、本文の不備で出力の全体が拒まれる。
	if raw.Properties["completion_brief"][AdvisorySchemaKey] != true {
		t.Error("completion_brief lacks the advisory mark")
	}
	var schema node
	if err := json.Unmarshal(j5OutputSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	b, ok := schema.Properties["completion_brief"]
	if !ok {
		t.Fatal("schema lacks completion_brief")
	}
	if !reflect.DeepEqual(b.Type, []any{"object", "null"}) || b.AdditionalProperties != false {
		t.Errorf("type = %v, additionalProperties = %v", b.Type, b.AdditionalProperties)
	}
	if len(b.Properties) != 5 {
		t.Errorf("properties = %v, want 5", b.Properties)
	}
	for name, limit := range map[string]int{"changes": 400, "verification": 400, "remaining": 400, "recommendation_reason": 300} {
		if got := b.Properties[name].MaxLength; got != limit {
			t.Errorf("%s maxLength = %d, want %d", name, got, limit)
		}
	}
	if !reflect.DeepEqual(b.Properties["remaining"].Type, []any{"string", "null"}) {
		t.Errorf("remaining type = %v", b.Properties["remaining"].Type)
	}
	if want := []string{"approve", "check"}; !reflect.DeepEqual(b.Properties["recommendation"].Enum, want) {
		t.Errorf("recommendation enum = %v, want %v", b.Properties["recommendation"].Enum, want)
	}
	for _, r := range schema.Required {
		if r == "completion_brief" {
			t.Error("completion_brief must stay optional")
		}
	}
}

// 最上位の合成の語は claude へ渡す前に外すので、本文のために足さない（これまでの allOf と、実物を使う課題の if・then だけ）。
func TestJ5OutputSchema_AddsNoTopLevelComposition(t *testing.T) {
	t.Parallel()
	for expected, want := range map[int][]string{0: {"allOf"}, 2: {"allOf", "if", "then"}} {
		var top map[string]json.RawMessage
		if err := json.Unmarshal(j5OutputSchemaForExpected(expected), &top); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, k := range []string{"allOf", "anyOf", "oneOf", "if", "then"} {
			if _, ok := top[k]; ok {
				got = append(got, k)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("expected=%d: composition keys = %v, want %v", expected, got, want)
		}
		if strings.Contains(string(top["allOf"]), "completion_brief") || strings.Contains(string(top["then"]), "completion_brief") {
			t.Errorf("expected=%d: completion_brief appears in a composition", expected)
		}
	}
}

func TestAllJudgmentOutputClosedValues_IncludesTheCompletionRecommendations(t *testing.T) {
	t.Parallel()
	all := map[string]bool{}
	for _, v := range AllJudgmentOutputClosedValues() {
		all[v] = true
	}
	for _, v := range CompletionRecommendationValues {
		if !all[string(v)] {
			t.Errorf("AllJudgmentOutputClosedValues lacks %q", v)
		}
	}
}

func (f *j5Fixture) metWithBrief(t *testing.T, brief any) *JudgmentAutoResult {
	t.Helper()
	f.j5.result = j5OutBrief("met", nil, nil, brief)
	res, err := f.verify(t, nil)
	if err != nil || len(res.Items) != 1 {
		t.Fatal(res, err)
	}
	return res
}

func (f *j5Fixture) briefDiscards(t *testing.T) string {
	t.Helper()
	return f.queryString(t, `SELECT COUNT(*) FROM activity WHERE entity = 'challenge' AND entity_id = 1 AND action = 'completion_brief_discarded'`)
}

func TestVerifyAutoJ5_MetWithABrief_TheApprovalSummaryHasIt(t *testing.T) {
	t.Parallel()
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.metWithBrief(t, briefValue(func(m map[string]any) { m["changes"] = "  CHANGES  " }))
	got := f.approvalPreview(t, "C-1").CompletionBrief
	remaining := "REMAINING"
	want := &CompletionBrief{Changes: "CHANGES", Verification: "VERIFICATION", Remaining: &remaining,
		Recommendation: CompletionRecommendApprove, RecommendationReason: "RECOMMEND-REASON"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CompletionBrief = %+v, want %+v", got, want)
	}
	if n := f.briefDiscards(t); n != "0" {
		t.Errorf("discards = %s", n)
	}
	// 作業ログの最新は、完了確認待ちへ進んだ遷移のまま。
	if action, _, _ := f.lastActivity(t, "C-1"); action != "verify_met" {
		t.Errorf("last activity = %s", action)
	}
}

func TestVerifyAutoJ5_BriefAtTheLimitsAndWithoutRemainingIsKept(t *testing.T) {
	t.Parallel()
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.metWithBrief(t, briefValue(func(m map[string]any) {
		m["changes"] = strings.Repeat("あ", 400)
		m["verification"] = strings.Repeat("い", 400)
		m["remaining"] = nil
		m["recommendation"] = "check"
		m["recommendation_reason"] = strings.Repeat("う", 300)
	}))
	got := f.approvalPreview(t, "C-1").CompletionBrief
	if got == nil || got.Remaining != nil || got.Recommendation != CompletionRecommendCheck {
		t.Errorf("CompletionBrief = %+v", got)
	}
}

func TestVerifyAutoJ5_UnusableBrief_OnlyTheBriefIsDroppedAndTheVerdictStands(t *testing.T) {
	t.Parallel()
	set := func(k string, v any) any { return briefValue(func(m map[string]any) { m[k] = v }) }
	for name, brief := range map[string]any{
		"null":                       nil,
		"not an object":              "TEXT",
		"blank changes":              set("changes", " \n "),
		"blank verification":         set("verification", ""),
		"blank remaining":            set("remaining", "  "),
		"blank reason":               set("recommendation_reason", " "),
		"long changes":               set("changes", strings.Repeat("あ", 401)),
		"long verification":          set("verification", strings.Repeat("あ", 401)),
		"long remaining":             set("remaining", strings.Repeat("あ", 401)),
		"long reason":                set("recommendation_reason", strings.Repeat("あ", 301)),
		"recommendation outside set": set("recommendation", "send_back"),
		"wrong type":                 set("changes", 1),
		"unknown key":                set("extra", "x"),
		"missing field":              briefValue(func(m map[string]any) { delete(m, "verification") }),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newJ5Fixture(t, "impl")
			f.delegateToVerifying(t, "C-1")
			res := f.metWithBrief(t, brief)
			if it := res.Items[0]; it.Result != RunResultSucceeded || it.Outcome != "met" {
				t.Errorf("item = %+v", it)
			}
			if got := f.detail(t, "C-1").Status; got != StatusAwaitingCompletionApproval {
				t.Errorf("status = %s", got)
			}
			if runs := f.j5Runs(t); len(runs) != 1 || runs[0].Result != RunResultSucceeded {
				t.Errorf("J5 runs = %+v, want one succeeded run (no corrective output)", runs)
			}
			if got := f.approvalPreview(t, "C-1").CompletionBrief; got != nil {
				t.Errorf("CompletionBrief = %+v, want nil", got)
			}
			if n := f.briefDiscards(t); n != "1" {
				t.Errorf("discards = %s, want 1", n)
			}
		})
	}
}

func TestVerifyAutoJ5_NotMetOrUncertain_DoesNotRecordTheBrief(t *testing.T) {
	t.Parallel()
	for verdict, out := range map[string]JudgmentLaunchOutput{
		"not_met":   j5OutBrief("not_met", "FEEDBACK", nil, briefValue(nil)),
		"uncertain": j5OutBrief("uncertain", nil, "QUESTION", briefValue(nil)),
	} {
		t.Run(verdict, func(t *testing.T) {
			t.Parallel()
			f := newJ5Fixture(t, "impl")
			f.delegateToVerifying(t, "C-1")
			f.j5.result = out
			if _, err := f.verify(t, nil); err != nil {
				t.Fatal(err)
			}
			n := f.queryString(t, `SELECT COUNT(*) FROM activity WHERE after LIKE '%completion_brief%' OR action = 'completion_brief_discarded'`)
			if n != "0" {
				t.Errorf("activity rows about the brief = %s, want 0", n)
			}
		})
	}
}

func TestJ5TaskVerification_DoesNotRecordTheBrief(t *testing.T) {
	t.Parallel()
	f := newTaskVerifyFixture(t)
	f.j5.j5.result = j5OutBrief("met", nil, nil, briefValue(nil))
	res, err := f.verifyTasks(t, nil)
	if err != nil || len(res.Items) != 1 || res.Items[0].Outcome != "met" {
		t.Fatal(res, err)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE after LIKE '%completion_brief%' OR action = 'completion_brief_discarded'`); n != 0 {
		t.Errorf("activity rows about the brief = %d, want 0", n)
	}
}

func TestChallengeCheck_MetRecordsTheBrief(t *testing.T) {
	t.Parallel()
	f := newChkFixture(t)
	f.j5.j5.result = j5OutBrief("met", nil, nil, briefValue(nil))
	f.verify(t)
	p, err := f.s.PrepareApproval(context.Background(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	if p.CompletionBrief == nil || p.CompletionBrief.Changes != "CHANGES" {
		t.Errorf("CompletionBrief = %+v", p.CompletionBrief)
	}
}

func TestVerifyAutoJ5_ReverifyReplacesTheBrief(t *testing.T) {
	t.Parallel()
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.metWithBrief(t, briefValue(nil))
	for _, step := range []struct {
		brief any
		want  string
	}{
		{briefValue(func(m map[string]any) { m["changes"] = "SECOND" }), "SECOND"},
		{nil, ""}, // 新しい検証が本文を書けなければ、前の本文を出さない。
	} {
		if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE challenge SET status = ? WHERE id = 1`, string(StatusVerifying))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		f.metWithBrief(t, step.brief)
		got := f.approvalPreview(t, "C-1").CompletionBrief
		if step.want == "" {
			if got != nil {
				t.Errorf("CompletionBrief = %+v, want nil", got)
			}
		} else if got == nil || got.Changes != step.want {
			t.Errorf("CompletionBrief = %+v, want changes %q", got, step.want)
		}
	}
}

func TestPrepareApproval_UnreadableCompletionBriefIsIgnored(t *testing.T) {
	t.Parallel()
	f := newJ5Fixture(t, "impl")
	f.delegateToVerifying(t, "C-1")
	f.metWithBrief(t, briefValue(nil))
	for _, after := range []string{`{"completion_brief":"x"}`, `{"completion_brief":{"changes":""}}`, `not json`} {
		if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE activity SET after = ? WHERE action = 'verify_met'`, after)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if got := f.approvalPreview(t, "C-1").CompletionBrief; got != nil {
			t.Errorf("after=%s: CompletionBrief = %+v, want nil", after, got)
		}
	}
}
