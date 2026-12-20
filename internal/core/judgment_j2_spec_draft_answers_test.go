package core

import (
	"strings"
	"testing"
)

// planSectionLabels は課題の計画を作る判断点の入力の区画の見出しを、並んだ順に返す。
func planSectionLabels(t *testing.T, f *j2Fixture, id string) []string {
	t.Helper()
	var labels []string
	for _, s := range planInput(t, f, id).Sections {
		labels = append(labels, s.Label)
	}
	return labels
}

func hasLabel(labels []string, want string) bool {
	for _, l := range labels {
		if l == want {
			return true
		}
	}
	return false
}

// AC-1118a7f7: 下書きづくりで答えた問いと添え書きがある課題の入力に、問い・答え・答えた者（オーナーかスーパーバイザーか）と
// オーナーの添え書きが、記録された順に全部入る。記録は、答える側・添え書きを書く側（specDraftNote と、答えを書く 2 か所）が書く形。
func TestPlanAutoJ2_SpecDraftAnswersSectionHasQuestionAnswerAndWhoAnswered(t *testing.T) {
	t.Parallel()
	f, id := newDraftFixture(t)
	d := &SpecDraft{Attempts: 2}
	note, err := specDraftNote(d, "画面の言葉は短くしたい")
	if err != nil || note == nil {
		t.Fatalf("specDraftNote = %v, %v", note, err)
	}
	putSpecDraft(t, f.s, id, specDraftUpdate{State: SpecDraftStateDone, Attempts: 2, Answers: []SpecDraftAnswer{
		{Kind: SpecDraftAnswerKindAnswer, Attempt: 1, Question: "一覧は何件まで出すか", Answer: "全件出す", By: specDraftAnsweredByOwner, Basis: []SpecDraftBasis{}},
		{Kind: SpecDraftAnswerKindAnswer, Attempt: 1, Question: "色は何色か", Answer: "目立つ色", By: supervisorActorName, Basis: []SpecDraftBasis{}},
		*note,
		{Kind: SpecDraftAnswerKindAnswer, Attempt: 2, Question: "古い版の扱い", Answer: "残す", By: "someone-else", Basis: []SpecDraftBasis{}},
	}})
	got, ok := j2SectionText(planInput(t, f, id), SpecDraftAnswersSectionLabel)
	if !ok {
		t.Fatalf("no section %s in %v", SpecDraftAnswersSectionLabel, planSectionLabels(t, f, id))
	}
	want := "- 問い: 一覧は何件まで出すか\n  答え: 全件出す\n  答えた者: オーナー\n" +
		"- 問い: 色は何色か\n  答え: 目立つ色\n  答えた者: スーパーバイザー\n" +
		"- オーナーの添え書き: 画面の言葉は短くしたい\n" +
		"- 問い: 古い版の扱い\n  答え: 残す\n  答えた者: someone-else"
	if got != want {
		t.Errorf("section =\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(got, "オーナー\n- 問い: 古い") {
		t.Errorf("an unknown answerer was written as the owner:\n%s", got)
	}
}

// 添え書きだけの課題でも区画が入る。
func TestPlanAutoJ2_SpecDraftAnswersSectionWithOnlyANote(t *testing.T) {
	t.Parallel()
	f, id := newDraftFixture(t)
	note, _ := specDraftNote(&SpecDraft{Attempts: 1}, "急がない")
	putSpecDraft(t, f.s, id, specDraftUpdate{State: SpecDraftStateDone, Attempts: 1, Answers: []SpecDraftAnswer{*note}})
	got, ok := j2SectionText(planInput(t, f, id), SpecDraftAnswersSectionLabel)
	if !ok || got != "- オーナーの添え書き: 急がない" {
		t.Errorf("section = %q (found %v)", got, ok)
	}
}

// 答えも添え書きも無い課題と、下書きづくりの記録が無い課題には、区画を作らない。
func TestPlanAutoJ2_NoSpecDraftAnswersSectionWithoutAnswersOrRecord(t *testing.T) {
	t.Parallel()
	t.Run("no record", func(t *testing.T) {
		t.Parallel()
		f, id := newDraftFixture(t)
		if hasLabel(planSectionLabels(t, f, id), SpecDraftAnswersSectionLabel) {
			t.Error("the section exists for a challenge without a spec draft record")
		}
	})
	t.Run("record without answers", func(t *testing.T) {
		t.Parallel()
		f, id := newDraftFixture(t)
		putSpecDraft(t, f.s, id, specDraftUpdate{State: SpecDraftStateDone, Attempts: 1})
		if hasLabel(planSectionLabels(t, f, id), SpecDraftAnswersSectionLabel) {
			t.Error("the section exists for a record without answers or notes")
		}
	})
}
