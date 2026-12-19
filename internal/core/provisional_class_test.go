package core

// 仮決めの区分・要約・理由・ほかの案の規則（docs/features/supervisor-provisional-decisions.md の §8。S5）の単体の確認。
// ストアを使わない純粋関数と、監督役の出力の読み取りだけを見る（記録は provisional_review_class_test.go）。

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func decl(class string, alternatives ...string) SVDeclaration {
	return SVDeclaration{ReviewClass: svLenientText(class), Alternatives: svLenientList(alternatives)}
}

// 品質検査の待ち（選択肢が fix・rerun・abort か rerun・abort）に fix・rerun で答えたものは、申告に関わらず記録だけ。abort と、並びが違う待ちは申告に従う。
func TestAnswerReviewClass_QualityGateRuleAndTheDeclaration(t *testing.T) {
	t.Parallel()
	failed := []string{"fix", "rerun", "abort"}
	stalled := []string{"rerun", "abort"}
	for _, c := range []struct {
		name     string
		options  []string
		answer   string
		declared SVDeclaration
		want     ReviewClass
	}{
		{"fix on the failed gate, declared review", failed, "fix", decl("review"), ReviewClassRecordOnly},
		{"fix on the failed gate, no declaration", failed, "fix", SVDeclaration{}, ReviewClassRecordOnly},
		{"rerun on the failed gate, declared review", failed, "rerun", decl("review"), ReviewClassRecordOnly},
		{"rerun on the stalled gate, declared review", stalled, "rerun", decl("review"), ReviewClassRecordOnly},
		{"abort on the failed gate follows a record_only declaration", failed, "abort", decl("record_only"), ReviewClassRecordOnly},
		{"abort on the failed gate without a declaration is review", failed, "abort", SVDeclaration{}, ReviewClassReview},
		{"abort on the stalled gate declared review", stalled, "abort", decl("review"), ReviewClassReview},
		{"respond/abort is not a quality gate", []string{"respond", "abort"}, "respond", decl("review"), ReviewClassReview},
		{"follow-decision/abort is not a quality gate", []string{"follow-decision", "abort"}, "follow-decision", SVDeclaration{}, ReviewClassReview},
		{"the same labels in another order are not a quality gate", []string{"rerun", "fix", "abort"}, "fix", SVDeclaration{}, ReviewClassReview},
		{"a different set of labels is not a quality gate", []string{"fix", "abort"}, "fix", SVDeclaration{}, ReviewClassReview},
		{"a question without options follows a record_only declaration", nil, "fix", decl("record_only"), ReviewClassRecordOnly},
		{"a question without options and without a declaration is review", nil, "fix", SVDeclaration{}, ReviewClassReview},
		{"an unknown declaration is review", nil, "x", decl("unknown"), ReviewClassReview},
		{"the declaration is exact: upper case is review", nil, "x", decl("RECORD_ONLY"), ReviewClassReview},
		{"the declaration is exact: surrounding spaces are review", nil, "x", decl(" record_only"), ReviewClassReview},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := answerReviewClass(c.options, c.answer, c.declared); got != c.want {
				t.Errorf("answerReviewClass(%v, %q, %q) = %q, want %q", c.options, c.answer, c.declared.ReviewClass, got, c.want)
			}
		})
	}
}

// ほかの案: 選択肢のある問いは選ばなかった選択肢の見出し（申告のほかの案より優先）、無い問いは申告のほかの案。
func TestAnswerAlternatives(t *testing.T) {
	t.Parallel()
	opts := []string{"案 A", "案 B", "案 C"}
	if got := answerAlternatives(opts, "案 B", decl("review", "申告の案")); !reflect.DeepEqual(got, []string{"案 A", "案 C"}) {
		t.Errorf("with options = %v, want the two headings not chosen", got)
	}
	if got := answerAlternatives(opts, " 案 B ", SVDeclaration{}); !reflect.DeepEqual(got, []string{"案 A", "案 C"}) {
		t.Errorf("with surrounding spaces in the answer = %v, want the two headings not chosen", got)
	}
	if got := answerAlternatives(nil, "x", decl("review", "  申告の案 ", "", "  ")); !reflect.DeepEqual(got, []string{"申告の案"}) {
		t.Errorf("without options = %v, want the declared alternative only", got)
	}
	if got := answerAlternatives(nil, "x", SVDeclaration{}); len(got) != 0 {
		t.Errorf("without options and without a declaration = %v, want none", got)
	}
}

func declOutputJSON(t *testing.T, hand string, top map[string]any, answers []any) []byte {
	t.Helper()
	m := map[string]any{"hand": hand, "findings": "調べた", "note": "進める訳", "basis": []any{}, "recommendation": "",
		"options": []any{}, "conditions": []any{}, "answers": answers}
	for k, v := range top {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// 4 つの欄は、無い・null・型が違う・配列に文字列でない要素、のどれでも出力全体を不正にしない（最上位と answers の要素の両方）。
func TestParseSVOutput_DeclarationFieldsNeverMakeTheOutputInvalid(t *testing.T) {
	t.Parallel()
	bad := []any{nil, 5, true, []any{"a"}, map[string]any{"k": "v"}, "unknown"}
	for i, v := range bad {
		for _, key := range []string{"review_class", "summary", "reason", "alternatives"} {
			top := declOutputJSON(t, "proceed", map[string]any{key: v}, []any{})
			out, err := ParseSVOutput(top, SupervisorHandsFor(StopKindSpecAttemptLimit))
			if err != nil {
				t.Errorf("case %d: top-level %s = %v: err = %v, want the output accepted", i, key, v, err)
				continue
			}
			if got := out.declaredReviewClass(); got != ReviewClassReview && key == "review_class" {
				t.Errorf("case %d: top-level review_class = %v read as %q, want review", i, v, got)
			}
			ans := declOutputJSON(t, "answer", nil, []any{map[string]any{"answer": "a", "basis": []any{}, key: v}})
			if _, err := ParseSVOutput(ans, childOffered); err != nil {
				t.Errorf("case %d: answer %s = %v: err = %v, want the output accepted", i, key, v, err)
			}
		}
	}
	t.Run("the fields absent", func(t *testing.T) {
		out, err := ParseSVOutput(declOutputJSON(t, "answer", nil, []any{map[string]any{"answer": "a", "basis": []any{}}}), childOffered)
		if err != nil || out.Answers[0].declaredReviewClass() != ReviewClassReview {
			t.Fatalf("out = %+v, err = %v, want an accepted output read as review", out, err)
		}
	})
	t.Run("an array keeps only its non-blank strings", func(t *testing.T) {
		out, err := ParseSVOutput(declOutputJSON(t, "proceed", map[string]any{"alternatives": []any{"案 A", 3, nil, " ", "案 B"}}, []any{}), SupervisorHandsFor(StopKindSpecAttemptLimit))
		if err != nil || !reflect.DeepEqual(out.normalizedAlternatives(), []string{"案 A", "案 B"}) {
			t.Fatalf("alternatives = %v, err = %v", out.normalizedAlternatives(), err)
		}
	})
	t.Run("a record_only declaration is read as record_only", func(t *testing.T) {
		out, err := ParseSVOutput(declOutputJSON(t, "answer", nil, []any{map[string]any{"answer": "a", "basis": []any{}, "review_class": "record_only"}}), childOffered)
		if err != nil || out.Answers[0].declaredReviewClass() != ReviewClassRecordOnly {
			t.Fatalf("out = %+v, err = %v", out, err)
		}
	})
}

// 4 つ以外の未知のキーは、いまどおり不正。区分の申告があっても、根拠の無い答え・空の note・空の答えは、いまどおり不備になる。
func TestParseSVOutput_DeclarationDoesNotLoosenTheOtherChecks(t *testing.T) {
	t.Parallel()
	if _, err := ParseSVOutput(declOutputJSON(t, "proceed", map[string]any{"review_class": "record_only", "surprise": 1}, []any{}), SupervisorHandsFor(StopKindSpecAttemptLimit)); err == nil {
		t.Error("an unknown key next to the declaration: want an invalid output")
	}
	if _, err := ParseSVOutput(declOutputJSON(t, "answer", nil, []any{map[string]any{"answer": "a", "basis": []any{}, "surprise": 1}}), childOffered); err == nil {
		t.Error("an unknown key inside an answer: want an invalid output")
	}
	if _, err := ParseSVOutput(declOutputJSON(t, "proceed", map[string]any{"review_class": "record_only", "note": " "}, []any{}), SupervisorHandsFor(StopKindSpecAttemptLimit)); err == nil {
		t.Error("an empty note with a declaration: want an invalid output")
	}
	if _, err := ParseSVOutput(declOutputJSON(t, "answer", nil, []any{map[string]any{"answer": " ", "basis": []any{}, "review_class": "record_only"}}), childOffered); err == nil {
		t.Error("an empty answer with a declaration: want an invalid output")
	}
	// 区分の申告は、根拠の検査（checkChildAnswers）の結果を変えない: 根拠の無い答えは、record_only と申告しても同じ不備になる。
	root := childWorkspace(t)
	qs := []ChildQuestion{{Question: "q"}}
	_, flawWith := inspectChildQuestionOutput(svRun(string(declOutputJSON(t, "answer", nil, []any{map[string]any{"answer": "a", "basis": []any{}, "review_class": "record_only"}}))), childOffered, qs, root)
	_, flawWithout := inspectChildQuestionOutput(svRun(string(declOutputJSON(t, "answer", nil, []any{map[string]any{"answer": "a", "basis": []any{}}}))), childOffered, qs, root)
	if flawWith == nil || flawWithout == nil || flawWith.Reason != flawWithout.Reason {
		t.Errorf("flaws = %+v / %+v, want the same flaw with and without the declaration", flawWith, flawWithout)
	}
}

// 出力の型: 4 つの欄は最上位と answers の要素の両方にあり、required に入らず、review_class に enum を置かない（知らない値で出力全体が不正にならない）。
func TestSVOutputSchema_DeclarationFieldsAreOptionalAndOpen(t *testing.T) {
	t.Parallel()
	var schema map[string]any
	if err := json.Unmarshal(SVOutputSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	props := schema["properties"].(map[string]any)
	answerProps := props["answers"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	for where, p := range map[string]map[string]any{"top level": props, "answers": answerProps} {
		for _, key := range []string{"review_class", "summary", "reason", "alternatives"} {
			f, ok := p[key].(map[string]any)
			if !ok {
				t.Errorf("%s lacks %s", where, key)
				continue
			}
			if _, has := f["enum"]; has {
				t.Errorf("%s.%s has an enum; a value the engine does not know would make the whole output invalid", where, key)
			}
		}
	}
	for _, req := range [][]any{schema["required"].([]any), props["answers"].(map[string]any)["items"].(map[string]any)["required"].([]any)} {
		for _, r := range req {
			switch r {
			case "review_class", "summary", "reason", "alternatives":
				t.Errorf("%v is required; the declaration must stay optional", r)
			}
		}
	}
	if !strings.Contains(string(SVOutputSchema()), "record_only") {
		t.Error("the schema description should tell the two values")
	}
}

// 無いときの要約・理由・ほかの案の組み立て（§8）。
func TestComposeProvisionalDisplay(t *testing.T) {
	t.Parallel()
	answer := &ProvisionalDecision{Kind: ProvisionalKindAnswer, Questions: []string{"どちらにするか\n補足の行"}, Decision: "案 A\n詳しい説明"}
	t.Run("stored values are used as they are", func(t *testing.T) {
		got := composeProvisionalDisplay(answer, provisionalDisplay{Summary: "要約", Reason: "理由", Alternatives: []string{"案 B"}}, "note", "findings", nil)
		if !reflect.DeepEqual(got, provisionalDisplay{Summary: "要約", Reason: "理由", Alternatives: []string{"案 B"}}) {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("without stored values: first lines, note and findings, no alternatives", func(t *testing.T) {
		got := composeProvisionalDisplay(answer, provisionalDisplay{}, "添え書き", "調べた内容", nil)
		want := provisionalDisplay{Summary: "どちらにするか → 案 A", Reason: "添え書き\n調べた内容", Alternatives: []string{}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("the reason is the note alone, the findings alone, or empty", func(t *testing.T) {
		if got := composeProvisionalDisplay(answer, provisionalDisplay{}, "添え書き", " ", nil).Reason; got != "添え書き" {
			t.Errorf("note only: %q", got)
		}
		if got := composeProvisionalDisplay(answer, provisionalDisplay{}, "", "調べた内容", nil).Reason; got != "調べた内容" {
			t.Errorf("findings only: %q", got)
		}
		if got := composeProvisionalDisplay(answer, provisionalDisplay{}, "", "  ", nil).Reason; got != "" {
			t.Errorf("neither: %q, want empty", got)
		}
	})
	t.Run("a decision without a question is the summary alone", func(t *testing.T) {
		got := composeProvisionalDisplay(&ProvisionalDecision{Kind: ProvisionalKindReplan, Decision: "計画を作り直す。"}, provisionalDisplay{}, "", "", nil)
		if got.Summary != "計画を作り直す。" {
			t.Errorf("summary = %q", got.Summary)
		}
	})
	t.Run("approve_plan ignores stored values and states the version; the reason is the basis", func(t *testing.T) {
		v := int64(3)
		d := &ProvisionalDecision{Kind: ProvisionalKindApprovePlan, Decision: "計画の版 3 を承認した。", Basis: []SupervisorBasis{{Path: "docs/a.md", Locator: "節 1"}, {Path: "docs/b.md", Locator: "節 2"}}}
		got := composeProvisionalDisplay(d, provisionalDisplay{Summary: "別の要約", Reason: "別の理由", Alternatives: []string{"x"}}, "n", "f", &v)
		want := provisionalDisplay{Summary: "計画の第 3 版を承認した", Reason: "docs/a.md（節 1）\ndocs/b.md（節 2）", Alternatives: []string{}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
		d.Basis = nil
		if got := composeProvisionalDisplay(d, provisionalDisplay{}, "承認の訳", "調べた", &v).Reason; got != "承認の訳\n調べた" {
			t.Errorf("without a basis the reason = %q, want the note and findings", got)
		}
	})
}

// applyDeclaration: 申告の要約は 1 行にし、前後の空白を除く。下書きの問い（規則を当てない）は品質検査の並びでも申告に従う。
func TestApplyDeclaration(t *testing.T) {
	t.Parallel()
	d := SVDeclaration{ReviewClass: "review", Summary: "  一行目\n二行目  ", Reason: "  訳  "}
	q := applyDeclaration(SupervisorQuestion{Question: "q", Answer: "fix"}, []string{"fix", "rerun", "abort"}, d, true)
	if q.ReviewClass != "record_only" || q.Summary != "一行目 二行目" || q.Reason != "訳" || !reflect.DeepEqual(q.Alternatives, []string{"rerun", "abort"}) {
		t.Errorf("with the rule: %+v", q)
	}
	q = applyDeclaration(SupervisorQuestion{Question: "q", Answer: "fix"}, []string{"fix", "rerun", "abort"}, d, false)
	if q.ReviewClass != "review" {
		t.Errorf("without the rule the declaration decides: %+v", q)
	}
}
