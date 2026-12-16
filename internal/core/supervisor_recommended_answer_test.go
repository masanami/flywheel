package core

// C-162 S2（docs/features/delegate-mode-recommended-choice.md の機能要件 7）: 任せるモードで、推奨と同じ答えに限り、子の問い・下書きの問いの
// 根拠の件数の検査を外し、推奨による仮決めの印（provisional_decision.by_recommendation）を記録する。実ストアで確かめる。
// コメントの AC-… は仕様の文書の「## 受入基準」の識別（空白を正規化した文の sha256 の先頭 4 バイト）。

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

const recAnswer = "RECOMMENDED-ANSWER"

// recQuestion は、種類 minor（人に聞く種類に当たらない）の委譲の報告の問い 1 件。rec が nil なら推奨なし。
func recQuestion(text string, options []string, rec *string) map[string]any {
	var r any
	if rec != nil {
		r = *rec
	}
	if options == nil {
		options = []string{}
	}
	return map[string]any{"kind": "minor", "text": text, "options": options, "recommendation": r}
}

// recReportOut は、問い qs を持つ委譲の報告（結末 questions）。
func recReportOut(qs ...map[string]any) JudgmentLaunchOutput {
	return JudgmentLaunchOutput{Result: RunResultSucceeded, ReportedTotalCostUSD: float64Ptr(1), StructuredOutput: reportJSON(func(m map[string]any) {
		m["outcome"] = "questions"
		m["branch"] = "feat/x"
		list := make([]any, len(qs))
		for i, q := range qs {
			list[i] = q
		}
		m["questions"] = list
	})}
}

// recChildRun は、モード m で、報告 report に SV が svAnswer（"答え|根拠" の並び）で答える委譲を回す。答えが通れば委譲先が再開される（2 回目の起動）。
func recChildRun(t *testing.T, m AutonomyMode, report JudgmentLaunchOutput, svAnswer ...string) (*delegateFixture, *svRouter) {
	t.Helper()
	f := childReportFixture(t)
	f.agent.Autonomy = m
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.deleg.queue = []JudgmentLaunchOutput{report, {Result: RunResultSucceeded, StructuredOutput: reportJSON(nil), ReportedTotalCostUSD: float64Ptr(1)}}
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON(svAnswer...))}}
	f.runWithSV(t, r, id)
	return f, r
}

// requireAnswerReturned は、SV の答えが通り、保留なしで委譲先が再開され、対処の記録が executed の 1 件であることを確かめる。
// questionHolds は、報告の問い（本文に QUESTION- を含む）についてのオーナーの保留の数。委譲先が再開して完了したあとの保留（別の理由）は数えない。
func questionHolds(t *testing.T, f *delegateFixture) int {
	t.Helper()
	return f.countRows(t, `SELECT COUNT(*) FROM hold WHERE question LIKE '%QUESTION-%'`)
}

func requireAnswerReturned(t *testing.T, f *delegateFixture) {
	t.Helper()
	if n := len(f.deleg.launched()); n != 2 {
		t.Fatalf("launches = %d, want 2 (the answer is returned and the child resumes)", n)
	}
	if n := questionHolds(t, f); n != 0 {
		t.Errorf("holds about the questions = %d, want 0", n)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM supervisor_action WHERE hand = 'answer' AND result = 'executed' AND stop_kind = 'child_question'`); n != 1 {
		t.Errorf("executed answer actions = %d, want 1", n)
	}
}

// requireAnswerRejected は、SV の答えが不正な出力になり、委譲先へ答えが返らず、結果 failed の対処の記録と保留が 1 件ずつ残り、仮決めが無いことを確かめる。
func requireAnswerRejected(t *testing.T, f *delegateFixture) {
	t.Helper()
	if n := len(f.deleg.launched()); n != 1 {
		t.Errorf("launches = %d, want 1 (no answer is returned)", n)
	}
	if n := questionHolds(t, f); n != 1 {
		t.Errorf("holds about the questions = %d, want 1", n)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM supervisor_action WHERE result = 'failed' AND stop_kind = 'child_question'`); n != 1 {
		t.Errorf("failed actions = %d, want 1", n)
	}
	requireNoProvisional(t, f.s)
}

// AC-6d702d45: 任せるモードで、答えが推奨と同じで根拠が 0 件なら、答えが委譲先へ返り、by_recommendation が真の仮決めが 1 件記録される。
func TestRecommendedAnswer_ChildQuestion_DelegatedSameAnswerWithoutBasisIsAccepted(t *testing.T) {
	t.Parallel()
	f, _ := recChildRun(t, AutonomyDelegated, recReportOut(recQuestion("QUESTION-ONE", nil, strPtr(recAnswer))), recAnswer)
	requireAnswerReturned(t, f)
	got := pdAll(t, f.s)
	if len(got) != 1 || got[0].Kind != ProvisionalKindAnswer || got[0].Decision != recAnswer || !got[0].ByRecommendation || len(got[0].Basis) != 0 {
		t.Fatalf("decisions = %+v, want one answer decision by recommendation with no basis", got)
	}
	if !strings.Contains(f.deleg.launched()[1].ResumeAnswer, recAnswer) {
		t.Errorf("ResumeAnswer = %q, want the recommended answer returned to the child", f.deleg.launched()[1].ResumeAnswer)
	}
}

// AC-6110c143: 推奨と前後の空白だけが違う答えも、推奨と同じ答えとして扱う（答え側・推奨側のどちらの空白も）。
func TestRecommendedAnswer_ChildQuestion_SurroundingWhitespaceStillMatches(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ rec, answer string }{
		"答えの前後に空白と改行": {recAnswer, "  " + recAnswer + " \n"},
		"推奨の前後に空白":    {"\t" + recAnswer + "  ", recAnswer},
		"全角の空白":       {recAnswer, "　" + recAnswer + "　"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := recChildRun(t, AutonomyDelegated, recReportOut(recQuestion("QUESTION-ONE", nil, strPtr(c.rec))), c.answer)
			requireAnswerReturned(t, f)
			if got := pdAll(t, f.s); len(got) != 1 || !got[0].ByRecommendation {
				t.Fatalf("decisions = %+v, want one decision by recommendation", got)
			}
		})
	}
}

// AC-13735b64: 推奨と違う答え（大文字・小文字・中の空白・句読点の違いを含む）で根拠が 0 件なら、いまどおり不正な出力になる。
func TestRecommendedAnswer_ChildQuestion_DelegatedDifferentAnswerWithoutBasisIsRejected(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]string{
		"大文字・小文字だけ違う": strings.ToLower(recAnswer),
		"中の空白だけ違う":    "RECOMMENDED- ANSWER",
		"句読点だけ違う":     recAnswer + "。",
		"まったく違う":      "OTHER-ANSWER",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := recChildRun(t, AutonomyDelegated, recReportOut(recQuestion("QUESTION-ONE", nil, strPtr(recAnswer))), answer)
			requireAnswerRejected(t, f)
		})
	}
}

// AC-9e3f690f: 推奨が null か空の問いは、答えが空でも・推奨の語を含んでも、根拠が 0 件ならいまどおり不正な出力になる。
func TestRecommendedAnswer_ChildQuestion_NoRecommendationStillNeedsBasis(t *testing.T) {
	t.Parallel()
	for name, rec := range map[string]*string{"null": nil, "空文字": strPtr(""), "空白だけ": strPtr(" \n ")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := recChildRun(t, AutonomyDelegated, recReportOut(recQuestion("QUESTION-ONE", nil, rec)), recAnswer)
			requireAnswerRejected(t, f)
		})
	}
}

// AC-3cdadaf4: 標準のモードでは、答えが推奨と同じでも根拠が 0 件なら、いまどおり不正な出力になる（区画「自走のモード」も渡さない）。
func TestRecommendedAnswer_ChildQuestion_StandardStillNeedsBasis(t *testing.T) {
	t.Parallel()
	f, r := recChildRun(t, AutonomyStandard, recReportOut(recQuestion("QUESTION-ONE", nil, strPtr(recAnswer))), recAnswer)
	requireAnswerRejected(t, f)
	if len(r.svSeen) != 1 {
		t.Fatalf("SV calls = %d, want 1", len(r.svSeen))
	}
	if sec, ok := sectionByLabel(r.svSeen[0].Sections, autonomyModeSectionLabel); ok {
		t.Errorf("section %q = %q, want none in standard mode", sec.Label, sec.Content)
	}
}

// 任せるモードのときだけ、判断点の入力に区画「自走のモード」（中身は「任せる」）が付く。
func TestRecommendedAnswer_ChildQuestion_DelegatedInputCarriesTheModeSection(t *testing.T) {
	t.Parallel()
	_, r := recChildRun(t, AutonomyDelegated, recReportOut(recQuestion("QUESTION-ONE", nil, strPtr(recAnswer))), recAnswer)
	if len(r.svSeen) != 1 {
		t.Fatalf("SV calls = %d, want 1", len(r.svSeen))
	}
	sec, ok := sectionByLabel(r.svSeen[0].Sections, autonomyModeSectionLabel)
	if !ok || strings.TrimSpace(sec.Content) != autonomyModeSectionDelegated {
		t.Errorf("mode section = %+v (found %v), want %q", sec, ok, autonomyModeSectionDelegated)
	}
}

// AC-3dccf420: 2 問のうち、推奨と同じ答え（根拠なし）の仮決めは真、推奨と違うが根拠のある答えの仮決めは偽。推奨と同じで根拠もある答えは真。
func TestRecommendedAnswer_ChildQuestion_MarkFollowsEachQuestion(t *testing.T) {
	t.Parallel()
	t.Run("推奨と同じ（根拠なし）と、推奨と違う（根拠あり）", func(t *testing.T) {
		t.Parallel()
		f, _ := recChildRun(t, AutonomyDelegated,
			recReportOut(recQuestion("QUESTION-ONE", nil, strPtr(recAnswer)), recQuestion("QUESTION-TWO", nil, strPtr("OTHER-REC"))),
			recAnswer, "DIFFERENT|docs/a.md")
		requireAnswerReturned(t, f)
		got := pdAll(t, f.s)
		if len(got) != 2 || !got[0].ByRecommendation || got[1].ByRecommendation || got[0].Decision != recAnswer || got[1].Decision != "DIFFERENT" {
			t.Fatalf("decisions = %+v, want [by recommendation, not]", got)
		}
	})
	t.Run("推奨と同じで根拠もある", func(t *testing.T) {
		t.Parallel()
		f, _ := recChildRun(t, AutonomyDelegated, recReportOut(recQuestion("QUESTION-ONE", nil, strPtr(recAnswer))), recAnswer+"|docs/a.md")
		requireAnswerReturned(t, f)
		got := pdAll(t, f.s)
		if len(got) != 1 || !got[0].ByRecommendation || len(got[0].Basis) != 1 {
			t.Fatalf("decisions = %+v, want one by recommendation that keeps its basis", got)
		}
	})
	t.Run("標準のモードで推奨と同じ（根拠あり）は偽", func(t *testing.T) {
		t.Parallel()
		f, _ := recChildRun(t, AutonomyStandard, recReportOut(recQuestion("QUESTION-ONE", nil, strPtr(recAnswer))), recAnswer+"|docs/a.md")
		requireAnswerReturned(t, f)
		if got := pdAll(t, f.s); len(got) != 1 || got[0].ByRecommendation {
			t.Fatalf("decisions = %+v, want one decision that is not by recommendation", got)
		}
	})
	t.Run("任せるモードで推奨と違う（根拠あり）は偽", func(t *testing.T) {
		t.Parallel()
		f, _ := recChildRun(t, AutonomyDelegated, recReportOut(recQuestion("QUESTION-ONE", nil, strPtr(recAnswer))), "DIFFERENT|docs/a.md")
		requireAnswerReturned(t, f)
		if got := pdAll(t, f.s); len(got) != 1 || got[0].ByRecommendation {
			t.Fatalf("decisions = %+v, want one decision that is not by recommendation", got)
		}
	})
}

// 選択肢のある問いでは、推奨と同じ答えでも、選択肢の見出しに無ければ不正な出力のまま（選択肢の検査は残る）。
func TestRecommendedAnswer_ChildQuestion_OptionCheckRemains(t *testing.T) {
	t.Parallel()
	f, _ := recChildRun(t, AutonomyDelegated, recReportOut(recQuestion("QUESTION-ONE", []string{"A", "B"}, strPtr("C"))), "C")
	requireAnswerRejected(t, f)
	f2, _ := recChildRun(t, AutonomyDelegated, recReportOut(recQuestion("QUESTION-ONE", []string{"A", "B"}, strPtr("B"))), "B")
	requireAnswerReturned(t, f2)
	if got := pdAll(t, f2.s); len(got) != 1 || !got[0].ByRecommendation {
		t.Fatalf("decisions = %+v, want one by recommendation", got)
	}
}

// AC-b5bb1f21: 任せるモードでも、種類が scope の問いは、SV を呼ばずにオーナーの保留になる。
func TestRecommendedAnswer_ChildQuestion_ScopeStillSkipsTheSupervisor(t *testing.T) {
	t.Parallel()
	q := recQuestion("QUESTION-ONE", nil, strPtr(recAnswer))
	q["kind"] = "scope"
	f, r := recChildRun(t, AutonomyDelegated, recReportOut(q), recAnswer)
	if len(r.svSeen) != 0 {
		t.Errorf("SV calls = %d, want 0", len(r.svSeen))
	}
	if n := f.holdCount(t); n != 1 {
		t.Errorf("holds = %d, want 1", n)
	}
	requireNoProvisional(t, f.s)
}

// AC-650d6a2a: 任せるモードでも、review-continue の待ちへの答えは、根拠が 0 件なら不正な出力になる（推奨の欄が無い待ちの道は変わらない）。
func TestRecommendedAnswer_ReviewContinueStillNeedsBasisInDelegatedMode(t *testing.T) {
	t.Parallel()
	f := continueFixture(t, continueWaitAction())
	f.agent.Autonomy = AutonomyDelegated
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(answerJSON("respond"))}}
	f.pollSV(t, r)
	if len(f.client.resumes) != 0 {
		t.Fatalf("resumes = %v, want none for an answer without a basis", f.client.resumes)
	}
	if holds, failed := f.count(t, `SELECT COUNT(*) FROM hold`), f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE result = 'failed' AND stop_kind = 'child_question'`); holds != 1 || failed != 1 {
		t.Errorf("holds = %d failed actions = %d, want 1 and 1", holds, failed)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM provisional_decision`); n != 0 {
		t.Errorf("provisional decisions = %d, want 0", n)
	}
}

// 検査の単体: 推奨と同じ答えの判定と、delegated が偽のときに検査が変わらないこと。
func TestRecommendedAnswer_CheckChildAnswers(t *testing.T) {
	t.Parallel()
	root := childWorkspace(t)
	rec := func(s string) *string { return &s }
	cases := []struct {
		name      string
		q         ChildQuestion
		answer    string
		delegated bool
		ok        bool
	}{
		{"任せる・同じ答え・根拠なし", ChildQuestion{Question: "q", Recommendation: rec("X")}, "X", true, true},
		{"任せる・前後の空白だけ違う", ChildQuestion{Question: "q", Recommendation: rec(" X ")}, "\nX\t", true, true},
		{"任せる・大文字小文字が違う", ChildQuestion{Question: "q", Recommendation: rec("Xy")}, "xy", true, false},
		{"任せる・中の空白が違う", ChildQuestion{Question: "q", Recommendation: rec("X y")}, "X  y", true, false},
		{"任せる・推奨なし", ChildQuestion{Question: "q"}, "X", true, false},
		{"任せる・推奨が空で答えも空", ChildQuestion{Question: "q", Recommendation: rec(" ")}, "", true, false},
		{"標準・同じ答え・根拠なし", ChildQuestion{Question: "q", Recommendation: rec("X")}, "X", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out, flaw := inspectChildQuestionOutputIn(svRun(answerJSON(c.answer)), childOffered, []ChildQuestion{c.q}, root, childBasisPlaces{}, c.delegated)
			if c.ok != (flaw == nil && out != nil) {
				t.Fatalf("flaw = %+v, want ok = %v", flaw, c.ok)
			}
		})
	}
	t.Run("2 問のうち 1 問目だけ推奨と同じ。2 問目は根拠が無く不正", func(t *testing.T) {
		t.Parallel()
		qs := []ChildQuestion{{Question: "q1", Recommendation: rec("X")}, {Question: "q2", Recommendation: rec("Y")}}
		if _, flaw := inspectChildQuestionOutputIn(svRun(answerJSON("X", "Z")), childOffered, qs, root, childBasisPlaces{}, true); flaw == nil {
			t.Fatal("want a flaw for the second question")
		}
	})
	t.Run("件数が合わない答えは推奨と同じでも不正", func(t *testing.T) {
		t.Parallel()
		qs := []ChildQuestion{{Question: "q1", Recommendation: rec("X")}, {Question: "q2", Recommendation: rec("Y")}}
		if _, flaw := inspectChildQuestionOutputIn(svRun(answerJSON("X")), childOffered, qs, root, childBasisPlaces{}, true); flaw == nil {
			t.Fatal("want a flaw for the answer count")
		}
	})
}

// 下書きの問いの単体: 番号の決め方（番号つき・見出しの完全一致・どちらも無い）と推奨との照合。
func TestRecommendedAnswer_SpecAnswerMatchesRecommendation(t *testing.T) {
	t.Parallel()
	q := SpecDraftQuestion{Question: "q", Options: []SpecDraftOption{{Label: "a"}, {Label: "b"}, {Label: "c"}}, Recommended: 2}
	n := func(v int) *int { return &v }
	cases := []struct {
		name string
		a    *SVAnswer
		want bool
	}{
		{"番号が推奨と同じ", &SVAnswer{Answer: "x", Choice: n(2)}, true},
		{"番号が推奨と違う（答えの文は推奨の見出し）", &SVAnswer{Answer: "b", Choice: n(1)}, false},
		{"番号なしで見出しが推奨の選択肢", &SVAnswer{Answer: "b"}, true},
		{"番号なしで見出しが別の選択肢", &SVAnswer{Answer: "c"}, false},
		{"番号なしで見出しにも当たらない", &SVAnswer{Answer: "zzz"}, false},
		{"答えが null", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := specAnswerMatchesRecommendation(q, c.a); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
	if specAnswerMatchesRecommendation(SpecDraftQuestion{Options: q.Options, Recommended: 0}, &SVAnswer{Answer: "x", Choice: n(1)}) {
		t.Error("a question without a recommendation (0) must not match")
	}
}

func specDelegatedFixture(t *testing.T, m AutonomyMode) *spqFixture {
	t.Helper()
	f := newSPQFixture(t)
	f.agent.Autonomy = m
	return f
}

// AC-3a64d051: 任せるモードで、下書きの問いの答えの番号が推奨と同じなら、根拠が 0 件でも通り、by_recommendation が真の仮決めが記録される。
func TestRecommendedAnswer_SpecQuestion_DelegatedSameChoiceWithoutBasisIsAccepted(t *testing.T) {
	t.Parallel()
	f := specDelegatedFixture(t, AutonomyDelegated)
	// Q1 の推奨は 2、Q2 の推奨は 1（spqQuestions）。
	f.sv.out = spqAnswers(chAnswer(2, "b"), chAnswer(1, "c"))
	f.poll(t)
	f.requireCalls(t, 1)
	if sd := f.record(t); sd.State != SpecDraftStatePending || len(sd.Answers) != 2 {
		t.Fatalf("record = %+v, want requeued with 2 answers", sd)
	}
	got := pdAll(t, f.s)
	if len(got) != 2 || !got[0].ByRecommendation || !got[1].ByRecommendation || got[0].Decision != "b" || got[1].Decision != "c" {
		t.Fatalf("decisions = %+v, want 2 by recommendation", got)
	}
}

// 番号を持たず、見出しの完全一致で答えた答えが推奨の選択肢なら、同じく通る。
func TestRecommendedAnswer_SpecQuestion_HeadingOfTheRecommendedOptionIsAccepted(t *testing.T) {
	t.Parallel()
	f := specDelegatedFixture(t, AutonomyDelegated)
	f.sv.out = spqAnswers(spqAnswer("b"), nil)
	f.poll(t)
	f.requireCalls(t, 1)
	f.requireQuestionHold(t, 1)
	if got := pdAll(t, f.s); len(got) != 1 || !got[0].ByRecommendation || got[0].Decision != "b" {
		t.Fatalf("decisions = %+v, want one by recommendation", got)
	}
}

// 一部の問いにだけ答えたとき、印は答えた問いの並びに合う（null の問いを飛ばして詰める）。
func TestRecommendedAnswer_SpecQuestion_PartialAnswerKeepsTheMarkAligned(t *testing.T) {
	t.Parallel()
	f := specDelegatedFixture(t, AutonomyDelegated)
	f.sv.out = spqAnswers(nil, chAnswer(1, "c"))
	f.poll(t)
	f.requireCalls(t, 1)
	f.requireQuestionHold(t, 1)
	got := pdAll(t, f.s)
	if len(got) != 1 || !got[0].ByRecommendation || got[0].Decision != "c" || got[0].QuestionIndex == nil || *got[0].QuestionIndex != 0 {
		t.Fatalf("decisions = %+v, want the answered Q2 only, by recommendation", got)
	}
}

// 2 問のうち、推奨と同じ（根拠なし）と推奨と違う（根拠あり）の混在は、問いごとに印が付く。
func TestRecommendedAnswer_SpecQuestion_MarkFollowsEachAnswer(t *testing.T) {
	t.Parallel()
	f := specDelegatedFixture(t, AutonomyDelegated)
	f.sv.out = spqAnswers(chAnswer(1, "a", chBasis), chAnswer(1, "c"))
	f.poll(t)
	f.requireCalls(t, 1)
	got := pdAll(t, f.s)
	if len(got) != 2 || got[0].ByRecommendation || !got[1].ByRecommendation {
		t.Fatalf("decisions = %+v, want [not by recommendation, by recommendation]", got)
	}
}

// AC-0906d8aa: 任せるモードで、答えの番号が推奨と違い根拠が 0 件なら、いまどおり不正な出力になる（呼び直しの後、全部の問いの保留）。
func TestRecommendedAnswer_SpecQuestion_DelegatedDifferentChoiceWithoutBasisIsRejected(t *testing.T) {
	t.Parallel()
	f := specDelegatedFixture(t, AutonomyDelegated)
	f.sv.out = spqAnswers(chAnswer(1, "a"), chAnswer(1, "c"))
	f.poll(t)
	f.requireInvalidHold(t)
	requireNoProvisional(t, f.s)
}

// AC-3cdadaf4: 標準のモードでは、番号が推奨と同じでも根拠が 0 件なら、いまどおり不正な出力になる。区画「自走のモード」も渡さない。
func TestRecommendedAnswer_SpecQuestion_StandardStillNeedsBasis(t *testing.T) {
	t.Parallel()
	f := specDelegatedFixture(t, AutonomyStandard)
	f.sv.out = spqAnswers(chAnswer(2, "b"), chAnswer(1, "c"))
	f.poll(t)
	f.requireInvalidHold(t)
	requireNoProvisional(t, f.s)
	for i, c := range f.sv.calls {
		if _, ok := sectionByLabel(c.Sections, autonomyModeSectionLabel); ok {
			t.Errorf("call %d carries the mode section in standard mode", i)
		}
	}
}

// 任せるモードのときだけ、下書きの問いの判断点の入力に区画「自走のモード」が付く。
func TestRecommendedAnswer_SpecQuestion_DelegatedInputCarriesTheModeSection(t *testing.T) {
	t.Parallel()
	f := specDelegatedFixture(t, AutonomyDelegated)
	f.sv.out = spqAnswers(chAnswer(2, "b"), chAnswer(1, "c"))
	f.poll(t)
	f.requireCalls(t, 1)
	if got := strings.TrimSpace(spqSection(f.sv.calls[0].Sections, autonomyModeSectionLabel)); got != autonomyModeSectionDelegated {
		t.Errorf("mode section = %q, want %q", got, autonomyModeSectionDelegated)
	}
}

// 下書きの問いを任せるモードの SV へ渡すとき、課題が要求の文書を持てば区画「要求の文書」を渡す（sv.md が、課題の文面の範囲を変えない推奨かを
// SV に確かめさせるため）。標準のモードの入力には足さず、要求の文書が無い課題には区画を作らない。
func TestRecommendedAnswer_SpecQuestion_RequestDocumentSectionIsGivenOnlyInDelegatedMode(t *testing.T) {
	t.Parallel()
	const body = "# 要求\n\nREQUEST-DOC-MARKER: 通知は 1 日 1 通にまとめる。\n"
	for name, c := range map[string]struct {
		mode    AutonomyMode
		withDoc bool
		want    bool
	}{
		"任せる・要求の文書あり":  {AutonomyDelegated, true, true},
		"任せる・要求の文書なし":  {AutonomyDelegated, false, false},
		"標準・要求の文書あり":   {AutonomyStandard, true, false},
		"控えめ以外の標準でも同じ": {AutonomyStandard, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// 要求の文書は、下書きづくりを始める前に置く（始めた後に変わると、確かめられなかった扱いになる）。
			f := spqBase(t, spqRepoBase, spqOtherBase)
			f.agent.Autonomy = c.mode
			f.spqCreate(t, SpecDraft{})
			if c.withDoc {
				f.write(t, func(ctx context.Context, tx *sql.Tx) error {
					return insertRequestDocument(ctx, tx, time.Now().UTC(), f.cid, 0, &requestDocumentBody{body: body, fingerprint: requestDocumentFingerprint(body)})
				})
			}
			f.start(t)
			f.sv.out = spqAnswers(chAnswer(2, "b"), chAnswer(1, "c"))
			f.poll(t)
			if len(f.sv.calls) == 0 {
				t.Fatal("the supervisor was not called")
			}
			got, ok := sectionByLabel(f.sv.calls[0].Sections, requestDocumentSectionLabel)
			if ok != c.want {
				t.Fatalf("section %q present = %v, want %v", requestDocumentSectionLabel, ok, c.want)
			}
			if c.want && !strings.Contains(got.Content, "REQUEST-DOC-MARKER") {
				t.Errorf("section = %q, want the request document body", got.Content)
			}
		})
	}
}
