package core

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// このファイルは、計画を作る判断点（J2）の出力の request_summary（依頼の要約）と request_differences（依頼と違う点）の
// 型・検査・記録・読み出しの試験を持つ（実ストア。判断点が返す形の JSON を入力にする）。

func diffs(kind, text string) map[string]any { return map[string]any{"kind": kind, "text": text} }

// requestPlanOutput は、2 つの欄を指定の値にした plan の出力。nil の値は欄を足さない（欄が無い）。
func requestPlanOutput(hasSource bool, summary, differences any) []byte {
	return j2OutputFor(hasSource, func(m map[string]any) {
		if !hasSource {
			m["tasks"] = []any{j2TestTask("t1", "harness-repo", "brief")}
		}
		m["summary"] = "方針の文"
		if summary != nil {
			m["request_summary"] = summary
		}
		if differences != nil {
			m["request_differences"] = differences
		}
	})
}

// requestAfterRun は output で計画を 1 回立て（計画の承認待ちになること）、承認の要約の値と、記録した出力の最上位を返す。
func requestAfterRun(t *testing.T, f *j2Fixture, id string, output []byte) (*ApprovalPreview, map[string]json.RawMessage) {
	t.Helper()
	res, err := f.run(t, succeededInvoker(output), idPtr(id))
	if err != nil || len(res.Items) != 1 || res.Items[0].Result != RunResultSucceeded {
		t.Fatalf("result = %+v, err = %v, want succeeded", res, err)
	}
	d := f.detail(t, id)
	if d.Status != StatusAwaitingPlanApproval {
		t.Fatalf("status = %s, want awaiting_plan_approval", d.Status)
	}
	preview, err := f.s.PrepareApprovalFor(context.Background(), id, f.agent)
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]json.RawMessage
	if err := json.Unmarshal([]byte(*d.Plans[len(d.Plans)-1].Spec), &spec); err != nil {
		t.Fatal(err)
	}
	return preview, spec
}

func schemaProps(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	return schema["properties"].(map[string]any)
}

func TestJ2OutputSchema_RequestFieldsAreOptionalNullableAndBounded(t *testing.T) {
	t.Parallel()
	var schema map[string]any
	if err := json.Unmarshal(j2OutputSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	if required := schema["required"].([]any); len(required) != 1 || required[0] != "verdict" {
		t.Errorf("required = %v, want only verdict", required)
	}
	props := schema["properties"].(map[string]any)
	sum, ok := props["request_summary"].(map[string]any)
	if !ok || !reflect.DeepEqual(sum["type"], []any{"string", "null"}) || sum["maxLength"] != float64(200) {
		t.Errorf("request_summary = %v, want a string or null of at most 200 characters", props["request_summary"])
	}
	d, ok := props["request_differences"].(map[string]any)
	if !ok || !reflect.DeepEqual(d["type"], []any{"array", "null"}) || d["maxItems"] != float64(20) {
		t.Fatalf("request_differences = %v, want an array or null of at most 20 items", props["request_differences"])
	}
	item := d["items"].(map[string]any)
	if item["additionalProperties"] != false || !reflect.DeepEqual(item["required"], []any{"kind", "text"}) {
		t.Errorf("item = %v, want a closed object with kind and text", item)
	}
	ip := item["properties"].(map[string]any)
	if got := ip["kind"].(map[string]any)["enum"]; !reflect.DeepEqual(got, []any{"missing", "added", "ai_decided", "hard_to_undo"}) {
		t.Errorf("kind enum = %v", got)
	}
	if text := ip["text"].(map[string]any); text["type"] != "string" || text["maxLength"] != float64(120) {
		t.Errorf("text = %v, want a string of at most 120 characters", text)
	}
}

// 緩めた型は、承認の本文と、依頼の要約・違う点の、字数と件数の上限だけが型と違う（型と kind の一覧は同じ）。
func TestJ2LenientOutputSchema_DropsOnlyTheBriefAndRequestLimits(t *testing.T) {
	t.Parallel()
	var strict, lenient map[string]any
	if err := json.Unmarshal(j2OutputSchema(), &strict); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(j2LenientOutputSchema(), &lenient); err != nil {
		t.Fatal(err)
	}
	props := strict["properties"].(map[string]any)
	for _, name := range []string{"what", "why"} {
		delete(props["approval_brief"].(map[string]any)["properties"].(map[string]any)[name].(map[string]any), "maxLength")
	}
	delete(props["request_summary"].(map[string]any), "maxLength")
	diff := props["request_differences"].(map[string]any)
	delete(diff, "maxItems")
	delete(diff["items"].(map[string]any)["properties"].(map[string]any)["text"].(map[string]any), "maxLength")
	delete(props["request_decision_changed"].(map[string]any), "type")
	if !reflect.DeepEqual(strict, lenient) {
		t.Errorf("lenient schema = %v, want %v", lenient, strict)
	}
	// 型と kind の一覧は元のまま（上限だけを外している）。
	lp := schemaProps(t, j2LenientOutputSchema())
	ld := lp["request_differences"].(map[string]any)
	if !reflect.DeepEqual(ld["type"], []any{"array", "null"}) {
		t.Errorf("lenient request_differences.type = %v", ld["type"])
	}
	if got := ld["items"].(map[string]any)["properties"].(map[string]any)["kind"].(map[string]any)["enum"]; !reflect.DeepEqual(got, []any{"missing", "added", "ai_decided", "hard_to_undo"}) {
		t.Errorf("lenient kind enum = %v", got)
	}
}

func TestRequestFields_UsableValuesAreRecordedAsWrittenAndRead(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	ch := f.newClassified(t, "target", "P1")
	// 上限ちょうど（200 字・120 字・20 件）は使える。前後の空白は除いて返し、中の空白は残す。
	summary := strings.Repeat("あ", 200)
	list := []any{}
	for i := 0; i < 20; i++ {
		list = append(list, diffs([]string{"missing", "added", "ai_decided", "hard_to_undo"}[i%4], strings.Repeat("い", 120)))
	}
	list[0] = diffs("missing", "  前後の空白は除く 中の空白は残す  ")
	p, spec := requestAfterRun(t, f, ch.ID, requestPlanOutput(false, "  "+summary+"\n", list))
	if p.PlanRequestSummary == nil || *p.PlanRequestSummary != summary {
		t.Errorf("summary = %v, want the trimmed written summary", p.PlanRequestSummary)
	}
	if len(p.PlanRequestDifferences) != 20 || p.PlanRequestDifferences[0] != (RequestDifference{Kind: "missing", Text: "前後の空白は除く 中の空白は残す"}) || p.PlanRequestDifferences[19].Kind != "hard_to_undo" {
		t.Errorf("differences = %+v, want the 20 written ones in order", p.PlanRequestDifferences)
	}
	if spec["request_summary"] == nil || spec["request_differences"] == nil {
		t.Error("the recorded output lacks the 2 fields")
	}
}

// 使えない値でも計画は登録して承認待ちにする。使えない欄だけを捨てて、記録にも残さない。もう片方は変わらない。
func TestRequestFields_UnusableValuesDropOnlyTheirFieldAndThePlanIsStillRegistered(t *testing.T) {
	t.Parallel()
	good := []any{diffs("added", "使える違う点")}
	const goodSummary = "困っていることと、したいこと。"
	tooMany := []any{}
	for i := 0; i < 21; i++ {
		tooMany = append(tooMany, diffs("added", "文"))
	}
	badSummaries := map[string]any{
		"null":           nil,
		"blank":          " \n　",
		"empty":          "",
		"201 characters": strings.Repeat("あ", 201),
		"newline inside": "一行目\n二行目",
		"CR inside":      "一行目\r二行目",
		"number":         3,
		"array":          []any{"文"},
	}
	for name, v := range badSummaries {
		t.Run("summary "+name, func(t *testing.T) {
			t.Parallel()
			f := newJ2Fixture(t)
			ch := f.newClassified(t, "target", "P1")
			p, spec := requestAfterRun(t, f, ch.ID, requestPlanOutput(false, v, good))
			if p.PlanRequestSummary != nil {
				t.Errorf("summary = %q, want none", *p.PlanRequestSummary)
			}
			if raw, ok := spec["request_summary"]; ok {
				t.Errorf("the record keeps the dropped summary: %s", raw)
			}
			if len(p.PlanRequestDifferences) != 1 || p.PlanRequestDifferences[0].Text != "使える違う点" || spec["request_differences"] == nil {
				t.Errorf("the usable differences were not kept: %+v", p.PlanRequestDifferences)
			}
		})
	}
	badLists := map[string]any{
		"unknown kind":      []any{diffs("added", "ok"), diffs("other", "文")},
		"empty kind":        []any{diffs("", "文")},
		"empty text":        []any{diffs("added", "ok"), diffs("missing", "")},
		"blank text":        []any{diffs("missing", " \n ")},
		"121 characters":    []any{diffs("added", "ok"), diffs("missing", strings.Repeat("い", 121))},
		"newline inside":    []any{diffs("added", "一行目\n二行目")},
		"21 items":          tooMany,
		"text not a string": []any{map[string]any{"kind": "added", "text": 1}},
		"missing text":      []any{map[string]any{"kind": "added"}},
		"item not object":   []any{"文"},
		"item null":         []any{nil},
		"unknown field":     []any{map[string]any{"kind": "added", "text": "文", "extra": true}},
		"not an array":      "違う点なし",
		"object":            map[string]any{"kind": "added", "text": "文"},
	}
	for name, v := range badLists {
		t.Run("differences "+name, func(t *testing.T) {
			t.Parallel()
			f := newJ2Fixture(t)
			ch := f.newClassified(t, "target", "P1")
			p, spec := requestAfterRun(t, f, ch.ID, requestPlanOutput(false, goodSummary, v))
			// 使えるものが混ざっていても、一覧の全体を「書かれていない」にする。
			if p.PlanRequestDifferences != nil {
				t.Errorf("differences = %+v, want none (nil)", p.PlanRequestDifferences)
			}
			if raw, ok := spec["request_differences"]; ok {
				t.Errorf("the record keeps the dropped differences: %s", raw)
			}
			if p.PlanRequestSummary == nil || *p.PlanRequestSummary != goodSummary || spec["request_summary"] == nil {
				t.Errorf("the usable summary was not kept: %v", p.PlanRequestSummary)
			}
		})
	}
}

// 欄が無い・null は「書かれていない」、空の配列は「違う点が無い」で、記録にも空の配列が残る。
func TestRequestFields_EmptyArrayIsKeptAndMissingOrNullIsNotWritten(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	ch := f.newClassified(t, "target", "P1")
	p, spec := requestAfterRun(t, f, ch.ID, requestPlanOutput(false, "要約", []any{}))
	if p.PlanRequestDifferences == nil || len(p.PlanRequestDifferences) != 0 {
		t.Errorf("differences = %#v, want an empty non-nil list", p.PlanRequestDifferences)
	}
	if string(spec["request_differences"]) != "[]" {
		t.Errorf("recorded = %s, want []", spec["request_differences"])
	}
	for name, out := range map[string][]byte{
		"missing": requestPlanOutput(false, nil, nil),
		"null": j2OutputFor(false, func(m map[string]any) {
			m["tasks"] = []any{j2TestTask("t1", "harness-repo", "brief")}
			m["request_summary"] = nil
			m["request_differences"] = nil
		}),
	} {
		g := newJ2Fixture(t)
		c := g.newClassified(t, "target", "P1")
		got, rec := requestAfterRun(t, g, c.ID, out)
		if got.PlanRequestSummary != nil || got.PlanRequestDifferences != nil {
			t.Errorf("%s: got %v / %v, want both unwritten", name, got.PlanRequestSummary, got.PlanRequestDifferences)
		}
		if _, ok := rec["request_summary"]; ok {
			t.Errorf("%s: the record has request_summary", name)
		}
		if _, ok := rec["request_differences"]; ok {
			t.Errorf("%s: the record has request_differences", name)
		}
	}
}

// 捨てたとき、記録する出力のほかの欄の並びと値は、2 つの欄を書かなかった出力と同じ。
func TestRequestFields_DroppingKeepsTheOtherFieldsOfTheRecordedOutput(t *testing.T) {
	t.Parallel()
	vc := j2TestContext(t, false)
	with, reason := validateJ2OutputReason(requestPlanOutput(false, "一行目\n二行目", []any{diffs("bad", "x")}), vc)
	if reason != "" {
		t.Fatal(reason)
	}
	without, reason := validateJ2OutputReason(requestPlanOutput(false, nil, nil), vc)
	if reason != "" {
		t.Fatal(reason)
	}
	if string(with.Spec) != string(without.Spec) {
		t.Errorf("spec after dropping =\n%s\nwant\n%s", with.Spec, without.Spec)
	}
}

// 作り直した計画では、承認を待つ新しい版の値だけが返る（前の版の値で補わない）。
func TestRequestFields_ReplanReturnsOnlyTheNewVersion(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	ctx := context.Background()
	ch := f.newClassified(t, "target", "P1")
	reject := func() {
		t.Helper()
		reason := "直す"
		prev, err := f.s.PrepareRejection(ctx, ch.ID, reason)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.s.ExecuteApproval(ctx, ApprovalRequest{ChallengeID: ch.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionRejected, Reason: &reason}, verifiedAttestationForTest(t, ch.ID)); err != nil {
			t.Fatal(err)
		}
	}
	p1, _ := requestAfterRun(t, f, ch.ID, requestPlanOutput(false, "版 1 の要約", []any{diffs("missing", "版 1 の違う点")}))
	if p1.PlanVersion != 1 || *p1.PlanRequestSummary != "版 1 の要約" || len(p1.PlanRequestDifferences) != 1 {
		t.Fatalf("v1 = %+v", p1)
	}
	reject()
	p2, _ := requestAfterRun(t, f, ch.ID, requestPlanOutput(false, "版 2 の要約", []any{}))
	if p2.PlanVersion != 2 || *p2.PlanRequestSummary != "版 2 の要約" || p2.PlanRequestDifferences == nil || len(p2.PlanRequestDifferences) != 0 {
		t.Fatalf("v2 = %v / %#v, want the new summary and an empty list", p2.PlanRequestSummary, p2.PlanRequestDifferences)
	}
	reject()
	p3, _ := requestAfterRun(t, f, ch.ID, requestPlanOutput(false, nil, nil))
	if p3.PlanVersion != 3 || p3.PlanRequestSummary != nil || p3.PlanRequestDifferences != nil {
		t.Fatalf("v3 = %v / %#v, want both unwritten (not filled from earlier versions)", p3.PlanRequestSummary, p3.PlanRequestDifferences)
	}
}

// 提案（出どころが Issue の課題）の計画でも、2 つの値を返す。
func TestRequestFields_AProposalPlanReturnsThem(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		summary, differences any
		wantSummary          string
		wantDiffs            int
	}{
		"written":   {"提案の要約", []any{diffs("ai_decided", "決めたこと")}, "提案の要約", 1},
		"no differ": {"提案の要約", []any{}, "提案の要約", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newJ2Fixture(t)
			id := f.newIssueProposal(t, 7, "P1")
			p, _ := requestAfterRun(t, f, id, requestPlanOutput(true, tc.summary, tc.differences))
			if p.PlanRequestSummary == nil || *p.PlanRequestSummary != tc.wantSummary || p.PlanRequestDifferences == nil || len(p.PlanRequestDifferences) != tc.wantDiffs {
				t.Errorf("got %v / %#v", p.PlanRequestSummary, p.PlanRequestDifferences)
			}
		})
	}
	f := newJ2Fixture(t)
	id := f.newIssueProposal(t, 8, "P1")
	p, _ := requestAfterRun(t, f, id, requestPlanOutput(true, nil, nil))
	if p.PlanRequestSummary != nil || p.PlanRequestDifferences != nil {
		t.Errorf("unwritten proposal: got %v / %#v, want both nil", p.PlanRequestSummary, p.PlanRequestDifferences)
	}
}

// plan 以外の判定は 2 つの欄を記録しない。
func TestRequestFields_OnlyThePlanVerdictRecordsThem(t *testing.T) {
	t.Parallel()
	vc := j2TestContext(t, false)
	for _, out := range []string{
		`{"verdict":"uncertain","question":"どちらですか","request_summary":"要約","request_differences":[]}`,
		`{"verdict":"parent_direct","question":"理由","done_criteria":"条件","request_summary":"要約","request_differences":[]}`,
	} {
		v, reason := validateJ2OutputReason([]byte(out), vc)
		if reason != "" {
			t.Fatal(reason)
		}
		if len(v.Spec) != 0 {
			t.Errorf("%s: spec = %s, want none", v.Verdict, v.Spec)
		}
	}
}

// 計画の呼び出しは、緩めた型を一緒に渡す。
func TestRequestFields_PlanAutoJ2PassesTheLenientSchema(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	ch := f.newClassified(t, "target", "P1")
	inv := succeededInvoker(requestPlanOutput(false, "要約", []any{}))
	var got []byte
	inv.onInvoke = func(in JudgmentLaunchInput) { got = in.LenientOutputSchema }
	if _, err := f.run(t, inv, idPtr(ch.ID)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, j2LenientOutputSchema()) {
		t.Errorf("lenient schema passed = %s", got)
	}
}

// 承認の後にタスクを足す呼び出しの型は 2 つの欄を持たず、書かれても足すタスクの記録に残らない。
func TestRequestFields_ExpandDoesNotCarryThem(t *testing.T) {
	t.Parallel()
	schema := string(j2ExpandOutputSchema())
	for _, k := range []string{"request_summary", "request_differences"} {
		if strings.Contains(schema, k) {
			t.Errorf("the expand schema has %s", k)
		}
	}
	var out map[string]any
	if err := json.Unmarshal(j2ExpandAddWithBody(t, "本文"), &out); err != nil {
		t.Fatal(err)
	}
	out["request_summary"] = "要約"
	out["request_differences"] = []any{diffs("added", "文")}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	vc := j2ExpandValidationContext{Agent: defaultAgentDeclaration(), Conn: j2TestConnectors(t), HasSource: true, Repos: []string{"flywheel"}}
	v, reason := validateJ2ExpandOutputReason(data, vc)
	if reason != "" {
		t.Fatal(reason)
	}
	if strings.Contains(v.Spec, "request_") {
		t.Errorf("the addition recorded them: %s", v.Spec)
	}
}

// ---- request_decision_changed（作り直しで要求の文書の決定を変えたか）----

// decisionChangedOutput は、request_decision_changed を指定の値にした plan の出力（nil なら欄を足さない）。
func decisionChangedOutput(v any) []byte {
	return j2OutputFor(false, func(m map[string]any) {
		m["tasks"] = []any{j2TestTask("t1", "harness-repo", "brief")}
		m["summary"] = "方針の文"
		if v != nil {
			m["request_decision_changed"] = v
		}
	})
}

// latestPlanDecisionChanged は課題の最新の計画の版の記録から、真・偽・記録なし（nil）を読む。
func latestPlanDecisionChanged(t *testing.T, f *j2Fixture, id string) *bool {
	t.Helper()
	var pv *PlanView
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		cid, ok := parseChallengeID(id)
		if !ok {
			t.Fatalf("bad challenge id %q", id)
		}
		var err error
		pv, err = loadPlanView(context.Background(), tx, cid, nil)
		return err
	}); err != nil || pv == nil {
		t.Fatalf("loadPlanView = %v, %v", pv, err)
	}
	return pv.RequestDecisionChanged
}

func TestJ2OutputSchema_RequestDecisionChangedIsOptionalNullableBoolean(t *testing.T) {
	t.Parallel()
	var schema map[string]any
	if err := json.Unmarshal(j2OutputSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	got := schema["properties"].(map[string]any)["request_decision_changed"].(map[string]any)["type"]
	if !reflect.DeepEqual(got, []any{"boolean", "null"}) {
		t.Errorf("type = %v, want boolean or null", got)
	}
	for _, r := range schema["required"].([]any) {
		if r == "request_decision_changed" {
			t.Error("request_decision_changed must not be required")
		}
	}
}

// 真・偽は、実際の検査と登録の経路（要求の文書がある課題）を通って計画の記録に残り、読み取りが真・偽として返す。
func TestRequestDecisionChanged_TrueAndFalseAreRecordedAndRead(t *testing.T) {
	t.Parallel()
	for _, want := range []bool{true, false} {
		f := newJ2Fixture(t)
		p := writeRequestFile(t, f.s.Workspace(), "r.md", "# 要求\n決めたこと")
		ch, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "withdoc", RequestFile: &p})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.ClassifyChallenge(context.Background(), ChannelCLI, ch.ID, ClassifyInput{Priority: "P1"}); err != nil {
			t.Fatal(err)
		}
		_, spec := requestAfterRun(t, f, ch.ID, decisionChangedOutput(want))
		if string(spec["request_decision_changed"]) != map[bool]string{true: "true", false: "false"}[want] {
			t.Errorf("recorded = %s, want %v", spec["request_decision_changed"], want)
		}
		if got := latestPlanDecisionChanged(t, f, ch.ID); got == nil || *got != want {
			t.Errorf("read = %v, want %v", got, want)
		}
	}
}

// 欄が無い・null・形が違う出力でも計画は登録され、記録なしと読める（形が違う値は記録から除く）。
func TestRequestDecisionChanged_AbsentNullOrWrongShapeIsNoRecord(t *testing.T) {
	t.Parallel()
	for name, v := range map[string]any{"absent": nil, "null": json.RawMessage("null"), "string": "yes", "number": 1, "array": []any{true}, "object": map[string]any{"a": true}} {
		f := newJ2Fixture(t)
		p := writeRequestFile(t, f.s.Workspace(), "r.md", "# 要求")
		ch, err := f.s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "withdoc", RequestFile: &p})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.ClassifyChallenge(context.Background(), ChannelCLI, ch.ID, ClassifyInput{Priority: "P1"}); err != nil {
			t.Fatal(err)
		}
		_, spec := requestAfterRun(t, f, ch.ID, decisionChangedOutput(v))
		if got := latestPlanDecisionChanged(t, f, ch.ID); got != nil {
			t.Errorf("%s: read = %v, want no record", name, *got)
		}
		if _, ok := spec["request_decision_changed"]; ok && name != "null" {
			t.Errorf("%s: the field stays in the recorded output: %s", name, spec["request_decision_changed"])
		}
	}
	// 型の違いで出力ごと不正にならない（検査の経路）。
	for _, v := range []any{"yes", 1, []any{true}} {
		if _, reason := validateJ2OutputReason(decisionChangedOutput(v), j2TestContext(t, false)); reason != "" {
			t.Errorf("value %v made the whole output invalid: %s", v, reason)
		}
	}
}

// 要求の文書が無い課題では、真か偽が書かれていても記録に残さず、記録なしになる。
func TestRequestDecisionChanged_NoRequestDocumentIsNoRecord(t *testing.T) {
	t.Parallel()
	for _, v := range []bool{true, false} {
		f := newJ2Fixture(t)
		ch := f.newClassified(t, "nodoc", "P1")
		_, spec := requestAfterRun(t, f, ch.ID, decisionChangedOutput(v))
		if _, ok := spec["request_decision_changed"]; ok {
			t.Errorf("%v: recorded for a challenge without a request document: %s", v, spec["request_decision_changed"])
		}
		if got := latestPlanDecisionChanged(t, f, ch.ID); got != nil {
			t.Errorf("%v: read = %v, want no record", v, *got)
		}
	}
}

// この欄を持たない前の計画の記録は、記録なしと読める。
func TestRequestDecisionChanged_RecordWithoutTheFieldIsNoRecord(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{"verdict":"plan","summary":"古い形"}`, `{"request_decision_changed":null}`} {
		var out j2RawOutput
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		if got := parseRequestDecisionChanged(out.RequestDecisionChanged); got != nil {
			t.Errorf("%s: read = %v, want no record", raw, *got)
		}
	}
	if got := parseRequestDecisionChanged(json.RawMessage("true")); got == nil || !*got {
		t.Error("true must read as true")
	}
}
