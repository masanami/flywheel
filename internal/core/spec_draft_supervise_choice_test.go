package core

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// このファイルは、下書きの問いの答えを選択肢の番号（choice）で返せること（区切り S2b-5。docs/features/request-to-plan-s2b.md「受入基準」）を、
// 実ストアと偽の判断の IF で確かめる。サブテストの名前の先頭の AC-… は受入基準の識別。
// 足場: Q1 の選択肢は 3 個（見出しは順に「実行中にも効かせる」「待ちの処理だけ」「効かせない」）、Q2 の選択肢は 2 個。根拠は数えられる通常のファイル。

const (
	chQ1Opt1 = "実行中にも効かせる"
	chQ1Opt2 = "待ちの処理だけ"
	chQ1Opt3 = "効かせない"
	chQ1Head = "待ちの処理"
	chBasis  = spqRepoBase + "/docs/a.md"
	// chNewlineLabel は改行を含む見出し。
	chNewlineLabel = "待ちの処理だけ\n（実行中は変えない）"
)

// newChoiceFixture は、Q1（選択肢 3 個）・Q2（選択肢 2 個）が残った、実行 1 回の終わりの足場。q1Opt2 は Q1 の選択肢 2 の見出し。
func newChoiceFixture(t *testing.T, q1Opt2 string) *spqFixture {
	t.Helper()
	f := spqBase(t, spqRepoBase, spqOtherBase)
	f.spqCreate(t, SpecDraft{Attempts: 1})
	f.start(t)
	f.client.last = sfOut(ContractStateSucceeded, sfList(
		sfQuestion("問い一", []string{chQ1Opt1, q1Opt2, chQ1Opt3}, 2, "理由の一"),
		sfQuestion("問い二", []string{"c", "d"}, 1, "理由の二")))
	return f
}

// chAnswer は、番号 choice（nil なら null）と答えの文 answer を持つ答え。
func chAnswer(choice any, answer string, paths ...string) map[string]any {
	m := spqAnswer(answer, paths...)
	m["choice"] = choice
	return m
}

// requireInvalidHold は、検査に落ちて（呼び直しも同じ出力で落ちて）全部の問い（2 件）の保留になり、答えが記録へ増えないことを確かめる。
func (f *spqFixture) requireInvalidHold(t *testing.T) {
	t.Helper()
	f.requireQuestionHold(t, 2)
	f.requireCalls(t, 2)
	if n := f.invalidRuns(t); n != 2 {
		t.Errorf("invalid_output SV runs = %d, want 2", n)
	}
	if sd := f.record(t); len(sd.Answers) != 0 {
		t.Errorf("answers = %+v, want none", sd.Answers)
	}
}

// requireAnsweredQ1 は、Q1 だけに答えて 1 回の呼び出しで済み、保留の問いが Q2 の 1 件になり、記録の答えと対処の記録の答えが want であることを確かめる。
func (f *spqFixture) requireAnsweredQ1(t *testing.T, want string) {
	t.Helper()
	f.requireCalls(t, 1)
	f.requireQuestionHold(t, 1)
	sd := f.record(t)
	if sd.Questions[0].Question != "問い二" || len(sd.Answers) != 1 || sd.Answers[0].Question != "問い一" || sd.Answers[0].Answer != want {
		t.Fatalf("record = %+v, want one answer %q to Q1", sd, want)
	}
	if a := f.actions(t); len(a) != 1 || len(a[0].Questions) != 1 || a[0].Questions[0].Question != "問い一" || a[0].Questions[0].Answer != want {
		t.Fatalf("actions = %+v, want the answer %q", a, want)
	}
}

func TestSpecSuperviseChoice_AnsweredByNumber(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		answer map[string]any
		want   string
	}{
		// AC-fec8c7cf・AC-ca95bae5・AC-4910896e: 番号 2・答えの文は見出しの頭だけ。記録へは選択肢 2 の見出しの全文が入る。
		{"AC-fec8c7cf AC-ca95bae5 AC-4910896e 番号 2 と見出しの頭", chAnswer(2, chQ1Head, chBasis), chQ1Opt2},
		// AC-c1b2275e・AC-901993cb: 答えの文がほかの選択肢の見出しでも通り、記録へは番号の選択肢の見出しが入る。
		{"AC-c1b2275e AC-901993cb 答えの文が選択肢 1 の見出し", chAnswer(2, chQ1Opt1, chBasis), chQ1Opt2},
		// AC-02eda4f8: 見出しの頭だけでも通る。
		{"AC-02eda4f8 見出しの頭だけ", chAnswer(2, chQ1Head, chBasis), chQ1Opt2},
		// AC-fff19d1a: 番号を持たない答えは、いまのまま完全一致で通る。
		{"AC-fff19d1a 番号なしの完全一致", spqAnswer(chQ1Opt2, chBasis), chQ1Opt2},
		// AC-c44fecf3: 番号が null の答えは、番号を持たない答えと同じ。
		{"AC-c44fecf3 番号が null の完全一致", chAnswer(nil, chQ1Opt2, chBasis), chQ1Opt2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newChoiceFixture(t, chQ1Opt2)
			f.sv.out = spqAnswers(tc.answer, nil)
			f.poll(t)
			f.requireAnsweredQ1(t, tc.want)
		})
	}
}

func TestSpecSuperviseChoice_Flawed(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		answers []any
		reason  string // 呼び直しの入力の区画「前の出力の不備」に入る、どの検査が落としたかを示す語。
	}{
		// AC-598dff84: 番号を持つ答えでも、答えの文が空白だけなのは不備。
		{"AC-598dff84 番号つきで答えの文が空白だけ", []any{chAnswer(2, " \n\t", chBasis), nil}, "answer 1 is empty"},
		// AC-fd92ff58: 番号 4 が、選択肢の数 3 を超える。
		{"AC-fd92ff58 番号 4（選択肢は 3 個）", []any{chAnswer(4, chQ1Opt2, chBasis), nil}, "問い 1 の選択肢の番号 4 が、選択肢の数 3 を超える"},
		// AC-0d5cc034: Q1 は通っても、Q2 の番号 3（選択肢は 2 個）が落ちる。
		{"AC-0d5cc034 Q2 の番号 3（選択肢は 2 個）", []any{chAnswer(2, chQ1Opt2, chBasis), chAnswer(3, "d", chBasis)}, "問い 2 の選択肢の番号 3 が、選択肢の数 2 を超える"},
		// AC-9f972cf3: 番号を持たない答えの、見出しの頭だけは、いまのまま不備。
		{"AC-9f972cf3 番号なしの見出しの頭だけ", []any{spqAnswer(chQ1Head, chBasis), nil}, "問い 1 の答え"},
		// 1 より小さい番号は、出力の型の不備（選択肢の数を超えるという理由にならない）。
		{"番号 0（出力の型の不備）", []any{chAnswer(0, chQ1Opt2, chBasis), nil}, "choice of answer 1 must be 1 or more, got 0"},
		// AC-a02cb64d: 根拠が下書きのファイルだけなら、番号を持っていても不備（根拠の検査は変わらない）。
		{"AC-a02cb64d 番号つきで根拠が下書きだけ", []any{chAnswer(2, chQ1Opt2, "DRAFT"), nil}, "問い 1 に、根拠として数えられる場所がない"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newChoiceFixture(t, chQ1Opt2)
			for _, a := range tc.answers {
				if m, ok := a.(map[string]any); ok {
					for _, b := range m["basis"].([]any) {
						if p := b.(map[string]any); p["path"] == "DRAFT" {
							p["path"] = f.draft
						}
					}
				}
			}
			f.sv.out = spqAnswers(tc.answers...)
			f.poll(t)
			f.requireInvalidHold(t)
			// どの検査が落としたかを、呼び直しの入力の区画「前の出力の不備」で確かめる。
			if flaw := spqSection(f.sv.calls[1].Sections, spqFlawLabel); !strings.Contains(flaw, tc.reason) {
				t.Errorf("flaw section = %q, want it to contain %q", flaw, tc.reason)
			}
		})
	}
}

// AC-840da9fc: 番号が範囲の外の出力を返した判断点の実行の結果は invalid_output になる（実行の記録の結果）。
func TestSpecSuperviseChoice_OutOfRangeRunIsInvalidOutput(t *testing.T) {
	t.Parallel()
	f := newChoiceFixture(t, chQ1Opt2)
	f.sv.out = spqAnswers(chAnswer(4, chQ1Opt2, chBasis), nil)
	f.poll(t)
	if n := f.count(t, `SELECT COUNT(*) FROM run WHERE judgment = 'SV' AND result = 'invalid_output'`); n < 1 {
		t.Errorf("invalid_output SV runs = %d, want at least 1", n)
	}
	for _, a := range f.actions(t) {
		if a.Result != ActionFailed {
			t.Errorf("action = %+v, want failed", a)
		}
	}
}

// AC-c787e7cf: 1 回目が Q1 の番号 4 の出力、2 回目が正しい出力のとき、2 回目の入力の区画「前の出力の不備」に、問いの番号 1 と選択肢の番号 4 が入る。
func TestSpecSuperviseChoice_RetryInputNamesTheQuestionAndTheNumber(t *testing.T) {
	t.Parallel()
	f := newChoiceFixture(t, chQ1Opt2)
	f.sv.outs = []JudgmentLaunchOutput{
		spqAnswers(chAnswer(4, chQ1Opt2, chBasis), nil),
		spqAnswers(chAnswer(2, chQ1Opt2, chBasis), spqAnswer("d", chBasis)),
	}
	f.poll(t)
	f.requireCalls(t, 2)
	if slices.Contains(f.callLabels(0), spqFlawLabel) {
		t.Errorf("the first input has the flaw section: %v", f.callLabels(0))
	}
	flaw := spqSection(f.sv.calls[1].Sections, spqFlawLabel)
	if !strings.Contains(flaw, "問い 1 の選択肢の番号 4 が、選択肢の数 3 を超える") {
		t.Errorf("flaw section = %q, want the question number 1 and the choice number 4", flaw)
	}
	if f.openHold(t) != nil || len(f.record(t).Answers) != 2 {
		t.Errorf("record = %+v, want both answered after the retry", f.record(t))
	}
}

// AC-6ae5017b: 1 件でも落ちたら全部捨てる（Q1 は通っても、記録の答えの一覧は増えない）。呼び直しの後も落ちたときの扱いは S2b-6 で改める。
func TestSpecSuperviseChoice_OneFailureDiscardsEveryAnswer(t *testing.T) {
	t.Parallel()
	f := newChoiceFixture(t, chQ1Opt2)
	f.sv.out = spqAnswers(chAnswer(2, chQ1Opt2, chBasis), chAnswer(3, "d", chBasis))
	f.poll(t)
	f.requireInvalidHold(t)
	if a := f.actions(t); len(a) != 2 || a[0].Questions != nil || a[1].Questions != nil {
		t.Errorf("actions = %+v, want two failed actions without answers", a)
	}
}

// AC-b5e58167・AC-2bb59f35: 見出しが改行を含む記録で、番号 2 の答えは通り、記録の答えは改行を含むその見出しと同じ文字列。
func TestSpecSuperviseChoice_HeadingWithANewlineIsWrittenAsItIs(t *testing.T) {
	t.Parallel()
	f := newChoiceFixture(t, chNewlineLabel)
	f.sv.out = spqAnswers(chAnswer(2, "待ちの処理だけ（実行中は変えない）", chBasis), nil)
	f.poll(t)
	f.requireAnsweredQ1(t, chNewlineLabel)
	if got := f.record(t).Answers[0].Answer; !strings.Contains(got, "\n") || got != chNewlineLabel {
		t.Errorf("answer = %q, want %q", got, chNewlineLabel)
	}
}

// AC-fc880ed2・AC-3a78290c・AC-9bb24bf0: 番号を足した後も、区画「残った問い」は、選択肢を番号つきで出し、改行を含む見出しを 1 行に整え、推奨の印を付けない。
func TestSpecSuperviseChoice_QuestionsSectionIsUnchanged(t *testing.T) {
	t.Parallel()
	f := newChoiceFixture(t, chNewlineLabel)
	f.sv.out = spqAnswers(chAnswer(2, chQ1Head, chBasis), nil)
	f.poll(t)
	got := spqSection(f.sv.calls[0].Sections, "残った問い")
	want := "Q1. 問い一\n選択肢:\n1. " + chQ1Opt1 + "\n2. 待ちの処理だけ （実行中は変えない）\n3. " + chQ1Opt3 + "\n推奨: 2\n推奨の理由: 理由の一\n\n" +
		"Q2. 問い二\n選択肢:\n1. c\n2. d\n推奨: 1\n推奨の理由: 理由の二"
	if got != want { // AC-fc880ed2（番号つき）・AC-3a78290c（1 行に整える）・AC-9bb24bf0（選択肢の行に推奨の印が無い）
		t.Errorf("questions section = %q, want %q", got, want)
	}
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "1. ") || strings.HasPrefix(line, "2. ") || strings.HasPrefix(line, "3. ") {
			if strings.Contains(line, "推奨") {
				t.Errorf("option line %q carries a recommendation mark", line)
			}
		}
	}
}

// AC-0ea48292: 止まり方 spec_attempt_limit で、answers に番号を持つ要素が 1 件ある出力は不備になる（answers は空のまま）。
func TestSpecAttemptLimit_AnswerWithAChoiceIsFlawed(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	f.sv.out = spqHand(t, "escalate", "", []any{chAnswer(2, chQ1Opt2, chBasis), nil})
	f.poll(t)
	f.requireCalls(t, 2)
	if n := f.invalidRuns(t); n != 2 {
		t.Errorf("invalid_output SV runs = %d, want 2", n)
	}
	f.requireHold(t, SpecDraftHoldAttemptLimit, 2)
	f.requireActions(t, StopKindSpecAttemptLimit, ActionFailed, ActionFailed)
}

// AC-bfb51135・AC-10432b27: 委譲先の問い（child_question）は番号を読まない。番号を足した出力は、番号の無い同じ出力と同じ検査の結果になり、
// 通ったとき委譲先へ返る答えの文は出力の answer の文。
func TestChildQuestion_ChoiceIsNotRead(t *testing.T) {
	t.Parallel()
	root := childWorkspace(t)
	qs := []ChildQuestion{{Question: "どれ", Options: []string{"A 案", "B 案"}}}
	build := func(answer string, choice any) string {
		a := spqAnswer(answer, "docs/a.md")
		if choice != nil {
			a["choice"] = choice
		}
		return spqJSON(t, map[string]any{"hand": "answer", "findings": "調べた", "note": "", "basis": []any{}, "recommendation": "",
			"options": []any{}, "conditions": []any{}, "answers": []any{a}})
	}
	for name, tc := range map[string]struct {
		answer string
		ok     bool
	}{
		"AC-bfb51135 選択肢の見出しの答えは通る": {"B 案", true},
		"AC-bfb51135 選択肢に無い答えは落ちる":  {"C 案", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plain, plainFlaw := inspectChildQuestionOutput(svRun(build(tc.answer, nil)), childOffered, qs, root)
			withChoice, flaw := inspectChildQuestionOutput(svRun(build(tc.answer, 1)), childOffered, qs, root)
			if (plainFlaw == nil) != tc.ok || (flaw == nil) != tc.ok {
				t.Fatalf("plain flaw = %+v, with choice flaw = %+v, want accepted=%v for both", plainFlaw, flaw, tc.ok)
			}
			if !tc.ok {
				if flaw.BadOutput != plainFlaw.BadOutput || flaw.Reason != plainFlaw.Reason {
					t.Errorf("flaw with choice = %+v, want the same as %+v", flaw, plainFlaw)
				}
				return
			}
			if plain.Hand != withChoice.Hand {
				t.Errorf("hand = %s, want %s", withChoice.Hand, plain.Hand)
			}
			// AC-10432b27: 委譲先へ返る答えの文は、番号でなく出力の answer の文。
			returned, err := allAnswered(withChoice.Answers)
			if err != nil || len(returned) != 1 || returned[0].Answer != tc.answer {
				t.Errorf("returned = %+v err = %v, want the answer text %q", returned, err, tc.answer)
			}
		})
	}
}

// AC-10432b27: 委譲先へ返る答えは、番号でなく出力の answer の文。番号 1（選択肢 A）と答えの文 B を持つ出力で、委譲先の再開に渡る答えが B になる。
func TestChildQuestion_ChoiceIsNotDeliveredToTheChild(t *testing.T) {
	t.Parallel()
	f := childReportFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.deleg.queue = []JudgmentLaunchOutput{minorQuestionsOut(), {Result: RunResultSucceeded, StructuredOutput: reportJSON(nil), ReportedTotalCostUSD: float64Ptr(1)}}
	sv := answerJSON("B|docs/a.md", "ANSWER-TWO|docs/a.md")
	var m map[string]any
	if err := json.Unmarshal([]byte(sv), &m); err != nil {
		t.Fatal(err)
	}
	m["answers"].([]any)[0].(map[string]any)["choice"] = 1 // 選択肢 1 の見出しは「A」。答えの文は「B」。
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(string(b))}}
	f.runWithSV(t, r, id)

	launches := f.deleg.launched()
	if len(launches) != 2 {
		t.Fatalf("launches = %d, want 2", len(launches))
	}
	got := launches[1].ResumeAnswer
	if !strings.Contains(got, "問い 1 の回答:\nB") || strings.Contains(got, "問い 1 の回答:\nA") {
		t.Errorf("ResumeAnswer = %q, want the answer text B, not the numbered heading A", got)
	}
}
