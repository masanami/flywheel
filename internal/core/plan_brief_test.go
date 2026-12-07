package core

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// このファイルは、計画の承認の本文（J2 の出力の approval_brief。flywheel#1577）の型・検査・記録・読み出しの試験を持つ。

func TestJ2OutputSchema_ApprovalBriefIsANullableClosedObject(t *testing.T) {
	t.Parallel()
	var schema map[string]any
	if err := json.Unmarshal(j2OutputSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"allOf", "anyOf", "oneOf", "if", "then"} {
		if _, ok := schema[k]; ok {
			t.Errorf("the top level of the schema has %s", k)
		}
	}
	if required := schema["required"].([]any); len(required) != 1 || required[0] != "verdict" {
		t.Errorf("required = %v, want only verdict", required)
	}
	brief, ok := schema["properties"].(map[string]any)["approval_brief"].(map[string]any)
	if !ok {
		t.Fatal("the schema has no approval_brief")
	}
	if types, ok := brief["type"].([]any); !ok || len(types) != 2 || types[0] != "object" || types[1] != "null" {
		t.Errorf("approval_brief.type = %v, want object or null", brief["type"])
	}
	if brief["additionalProperties"] != false {
		t.Errorf("approval_brief.additionalProperties = %v, want false", brief["additionalProperties"])
	}
	props := brief["properties"].(map[string]any)
	if len(props) != 2 {
		t.Errorf("approval_brief.properties = %v, want what and why only", props)
	}
	for _, name := range []string{"what", "why"} {
		p, ok := props[name].(map[string]any)
		if !ok || p["type"] != "string" || p["maxLength"] != float64(400) {
			t.Errorf("approval_brief.%s = %v, want a string of at most 400 characters", name, props[name])
		}
	}
}

func briefPlanOutput(brief any) []byte {
	return j2OutputFor(false, func(m map[string]any) {
		m["tasks"] = []any{j2TestTask("t1", "harness-repo", "brief")}
		m["summary"] = "方針の文"
		m["approval_brief"] = brief
	})
}

// planBriefAfterRun は output で計画を 1 回立て、読み出した本文と、記録した計画の出力の JSON の最上位を返す。
func planBriefAfterRun(t *testing.T, f *j2Fixture, id string, output []byte) (*PlanBrief, map[string]json.RawMessage) {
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
	return preview.PlanBrief, spec
}

func TestPlanBrief_UsableBriefIsRecordedAsWrittenAndRead(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	ch := f.newClassified(t, "target", "P1")
	// 上限ちょうど（400 字）は使える。
	what := strings.Repeat("あ", 400)
	brief, spec := planBriefAfterRun(t, f, ch.ID, briefPlanOutput(map[string]any{"what": what, "why": "いま要る"}))
	if brief == nil || brief.What != what || brief.Why != "いま要る" {
		t.Fatalf("brief = %+v, want the written what and why", brief)
	}
	if _, ok := spec["approval_brief"]; !ok {
		t.Error("the recorded output has no approval_brief")
	}
}

// 本文が使えないときは、本文だけを捨てて計画はそのまま登録し、記録の JSON にも残さない。
func TestPlanBrief_UnusableBriefIsDroppedAndThePlanIsStillRegistered(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("あ", 401)
	for name, brief := range map[string]any{
		"null":            nil,
		"empty object":    map[string]any{},
		"missing why":     map[string]any{"what": "何を"},
		"missing what":    map[string]any{"why": "なぜ"},
		"blank what":      map[string]any{"what": " \n　", "why": "なぜ"},
		"blank why":       map[string]any{"what": "何を", "why": ""},
		"too long what":   map[string]any{"what": long, "why": "なぜ"},
		"too long why":    map[string]any{"what": "何を", "why": long},
		"not an object":   "文だけ",
		"not a string":    map[string]any{"what": 1, "why": "なぜ"},
		"null inside":     map[string]any{"what": "何を", "why": nil},
		"array":           []any{"何を"},
		"boolean":         true,
		"number as a why": map[string]any{"what": "何を", "why": 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newJ2Fixture(t)
			ch := f.newClassified(t, "target", "P1")
			got, spec := planBriefAfterRun(t, f, ch.ID, briefPlanOutput(brief))
			if got != nil {
				t.Errorf("brief = %+v, want none", got)
			}
			if raw, ok := spec["approval_brief"]; ok {
				t.Errorf("the recorded output keeps the dropped brief: %s", raw)
			}
			if string(spec["summary"]) != `"方針の文"` || spec["tasks"] == nil || spec["verdict"] == nil {
				t.Errorf("the rest of the output was not kept: %v", spec)
			}
		})
	}
}

// 記録の JSON から本文を除くとき、ほかの欄と、core が足す欄は変わらない。
func TestPlanBrief_DroppingKeepsTheOtherFieldsOfTheRecordedOutput(t *testing.T) {
	t.Parallel()
	vc := j2TestContext(t, false)
	with, reason := validateJ2OutputReason(briefPlanOutput(map[string]any{"what": "", "why": ""}), vc)
	if reason != "" {
		t.Fatal(reason)
	}
	without, reason := validateJ2OutputReason(j2OutputFor(false, func(m map[string]any) {
		m["tasks"] = []any{j2TestTask("t1", "harness-repo", "brief")}
		m["summary"] = "方針の文"
	}), vc)
	if reason != "" {
		t.Fatal(reason)
	}
	if string(with.Spec) != string(without.Spec) {
		t.Errorf("spec after dropping =\n%s\nwant\n%s", with.Spec, without.Spec)
	}
}

// 作り直した計画では、新しい版の本文に置き換わる（本文の無い版に作り直せば、前の版の本文は出ない）。ストアの版は変わらない。
func TestPlanBrief_ReplanReplacesTheBriefWithTheNewVersion(t *testing.T) {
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
	first, _ := planBriefAfterRun(t, f, ch.ID, briefPlanOutput(map[string]any{"what": "版 1", "why": "理由 1"}))
	if first == nil || first.What != "版 1" {
		t.Fatalf("first brief = %+v", first)
	}
	reject()
	second, _ := planBriefAfterRun(t, f, ch.ID, briefPlanOutput(map[string]any{"what": "版 2", "why": "前から変わった点。理由 2"}))
	if second == nil || second.What != "版 2" || second.Why != "前から変わった点。理由 2" {
		t.Fatalf("second brief = %+v", second)
	}
	reject()
	third, _ := planBriefAfterRun(t, f, ch.ID, briefPlanOutput(nil))
	if third != nil {
		t.Fatalf("third brief = %+v, want none", third)
	}
	version, err := f.s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := LatestSchemaVersion()
	if err != nil || version != latest {
		t.Errorf("schema version = %d, latest = %d, %v", version, latest, err)
	}
}

// 本文を持つ出力でも、plan 以外の判定は記録する出力（Spec）を持たず、本文はどこへも渡らない。
func TestPlanBrief_OnlyThePlanVerdictRecordsIt(t *testing.T) {
	t.Parallel()
	vc := j2TestContext(t, false)
	for _, out := range []string{
		`{"verdict":"uncertain","question":"どちらですか","approval_brief":{"what":"何を","why":"なぜ"}}`,
		`{"verdict":"parent_direct","question":"理由","done_criteria":"条件","approval_brief":{"what":"何を","why":"なぜ"}}`,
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

// 緩めた型は、承認の本文の字数の上限だけが型と違う。
func TestJ2LenientOutputSchema_DropsOnlyTheBriefLimits(t *testing.T) {
	t.Parallel()
	var strict, lenient map[string]any
	if err := json.Unmarshal(j2OutputSchema(), &strict); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(j2LenientOutputSchema(), &lenient); err != nil {
		t.Fatal(err)
	}
	fields := strict["properties"].(map[string]any)["approval_brief"].(map[string]any)["properties"].(map[string]any)
	for _, name := range []string{"what", "why"} {
		delete(fields[name].(map[string]any), "maxLength")
	}
	if !reflect.DeepEqual(strict, lenient) {
		t.Errorf("lenient schema = %v, want %v", lenient, strict)
	}
}

// 計画の呼び出しは、緩めた型を一緒に渡す。
func TestPlanAutoJ2_PassesTheLenientSchema(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	ch := f.newClassified(t, "target", "P1")
	inv := succeededInvoker(briefPlanOutput(nil))
	var got []byte
	inv.onInvoke = func(in JudgmentLaunchInput) { got = in.LenientOutputSchema }
	if _, err := f.run(t, inv, idPtr(ch.ID)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, j2LenientOutputSchema()) {
		t.Errorf("lenient schema passed = %s", got)
	}
}

// 承認の後にタスクを足す呼び出しの型は本文を持たず、書かれても足すタスクの記録に残らない。
func TestPlanBrief_ExpandDoesNotCarryIt(t *testing.T) {
	t.Parallel()
	if strings.Contains(string(j2ExpandOutputSchema()), "approval_brief") {
		t.Error("the expand schema has approval_brief")
	}
	var out map[string]any
	if err := json.Unmarshal(j2ExpandAddWithBody(t, "本文"), &out); err != nil {
		t.Fatal(err)
	}
	out["approval_brief"] = map[string]any{"what": "何を", "why": "なぜ"}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	vc := j2ExpandValidationContext{Agent: defaultAgentDeclaration(), Conn: j2TestConnectors(t), HasSource: true, Repos: []string{"flywheel"}}
	v, reason := validateJ2ExpandOutputReason(data, vc)
	if reason != "" {
		t.Fatal(reason)
	}
	if strings.Contains(v.Spec, "approval_brief") {
		t.Errorf("the addition recorded the brief: %s", v.Spec)
	}
}
