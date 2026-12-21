package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// 下書きの問いの保留の、画面の回答（経路 ui）での問いごとの答えと、照合の値。docs/features/spec-draft-questions.md の要件 4・「データと API」。

// shReplaceQuestions は課題 cid の下書きの記録の問いを、mutate で書き換えた値にする（保留は変えない）。
func shReplaceQuestions(t *testing.T, f *j2Fixture, cid int64, mutate func([]SpecDraftQuestion)) {
	t.Helper()
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		d, err := loadSpecDraft(context.Background(), tx, cid)
		if err != nil {
			return err
		}
		mutate(d.Questions)
		b, err := json.Marshal(d.Questions)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE spec_draft SET questions = ? WHERE challenge_id = ?`, string(b), cid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func shOwnerText(n int) *SpecOwnerText {
	return &SpecOwnerText{Why: "なぜ", Now: "いま", RecommendedReason: "おすすめの理由", Options: []SpecOwnerTextOption{
		{Name: "短い名前 A", Effect: "結果 A"}, {Name: "短い名前 B", Effect: "結果 B"}, {Name: "短い名前 C", Effect: "結果 C"}}[:n]}
}

func holdCheckOf(t *testing.T, f *j2Fixture, id string) string {
	t.Helper()
	d := f.detail(t, id)
	for _, h := range d.Holds {
		if h.Answer == nil && h.ClosedAt == nil {
			return h.Check
		}
	}
	t.Fatal("no open hold")
	return ""
}

// 照合の値は、問いの文・選択肢・おすすめ・題名・読む文のどれか 1 つだけが変わっても変わり、
// 4 か所（未回答の一覧・課題の詳細・対応待ちの一覧・回答の検査）で同じ値になる。
func TestSpecDraftCheck_ChangesWithEachQuestionPart(t *testing.T) {
	t.Parallel()
	f, id, hold := saFixture(t, SpecDraftHoldQuestion, 1)
	base := hold.Check
	if base == "" {
		t.Fatal("no check on the hold")
	}
	if got := holdCheckOf(t, f, id); got != base {
		t.Fatalf("detail check %q != raised %q", got, base)
	}
	unanswered, err := f.s.ListUnansweredHolds(context.Background())
	if err != nil || len(unanswered) != 1 || unanswered[0].Check != base {
		t.Fatalf("unanswered = %+v, err = %v; want check %q", unanswered, err, base)
	}
	var open map[string][]OpenHold
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) { open, err = listOpenHolds(context.Background(), tx); return }); err != nil {
		t.Fatal(err)
	}
	if hs := open[id]; len(hs) != 1 || hs[0].Check != base {
		t.Fatalf("open holds = %+v; want check %q", hs, base)
	}
	cid := int64(1)
	if n, ok := parseChallengeID(id); ok {
		cid = n
	}
	for _, tc := range []struct {
		name   string
		mutate func(q []SpecDraftQuestion)
	}{
		{"問いの文", func(q []SpecDraftQuestion) { q[0].Question += "!" }},
		{"選択肢の見出し", func(q []SpecDraftQuestion) { q[1].Options[0].Label += "!" }},
		{"おすすめ", func(q []SpecDraftQuestion) { q[0].Recommended = 2 }},
		{"おすすめの理由", func(q []SpecDraftQuestion) { q[1].Reason += "!" }},
		{"題名", func(q []SpecDraftQuestion) { q[0].Title = "題名" }},
		{"読む文", func(q []SpecDraftQuestion) { q[0].OwnerText = shOwnerText(2) }},
	} {
		shReplaceQuestions(t, f, cid, func(q []SpecDraftQuestion) { tc.mutate(q) })
		got := holdCheckOf(t, f, id)
		if got == base {
			t.Errorf("%s: the check did not change", tc.name)
		}
		// 古い値での回答は断る（何も記録しない）。
		_, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: id, Option: "answer", HoldID: hold.HoldID, HoldCheck: base,
			Items: []PlanAnswerItem{saChoice(1, 1)}}, uiAttestationForTest(t, id))
		if !errors.Is(err, ErrConflict) {
			t.Errorf("%s: stale answer = %v, want ErrConflict", tc.name, err)
		}
		saRequireUntouched(t, f, id, hold)
		// 元へ戻すと元の値に戻る。
		shReplaceQuestions(t, f, cid, func(q []SpecDraftQuestion) {
			copy(q, shQuestions())
		})
		if got := holdCheckOf(t, f, id); got != base {
			t.Errorf("%s: after restoring the check = %q, want %q", tc.name, got, base)
		}
	}
}

// 下書きの問いの保留でない保留の照合の値は、問いを含める前と同じ作り方のまま。
func TestHoldCheckValue_OtherHoldsAreUnchanged(t *testing.T) {
	t.Parallel()
	opts := []HoldOption{{ID: "a", Label: "案 A", Description: "説明"}, {ID: "b", Label: "案 B"}}
	legacy, _ := json.Marshal(struct {
		Question string       `json:"q"`
		Options  []HoldOption `json:"o"`
		Required bool         `json:"r"`
	}{"どちらにする？", opts, true})
	sum := sha256.Sum256(legacy)
	if got := holdCheckValue("どちらにする？", opts, true); got != hex.EncodeToString(sum[:]) {
		t.Errorf("holdCheckValue = %s, want %s", got, hex.EncodeToString(sum[:]))
	}
	qs := []SpecDraftQuestion{{Question: "q", Options: []SpecDraftOption{{Label: "x"}}, Recommended: 1}}
	if holdCheckValueWithQuestions("どちらにする？", opts, true, qs) == holdCheckValue("どちらにする？", opts, true) {
		t.Error("the questions are not part of the check")
	}
	// 失敗・回数の上限の保留は、問いを含めない。
	for _, reason := range []SpecDraftHoldReason{SpecDraftHoldFailed, SpecDraftHoldAttemptLimit} {
		got, err := specQuestionsForCheck(sql.NullString{String: string(reason), Valid: true}, sql.NullString{String: `[]`, Valid: true}, nil)
		if err != nil || got != nil {
			t.Errorf("%s: questions for the check = %v, %v; want nil", reason, got, err)
		}
	}
}

// 画面の回答で、問いごとの番号どおりに記録される。答えの記録に題名と、答えた選択肢の短い名前・結果が残り、
// 全文で出した問いは見出しだけ（題名は付く）。書き直しの文面に、読んだ選択肢の名前と結果が 1 組ずつ入る。
func TestSpecDraftAnswer_UIItemsRecordTheOwnerWords(t *testing.T) {
	t.Parallel()
	f, id, hold := saFixture(t, SpecDraftHoldQuestion, 1)
	shReplaceQuestions(t, f, 1, func(q []SpecDraftQuestion) {
		q[0].Title, q[0].OwnerText = "取り消しの範囲", shOwnerText(2)
		q[1].Title = "記録の扱い" // 読む文なし（全文で出す問い）
	})
	d := f.detail(t, id)
	check := d.Holds[len(d.Holds)-1].Check
	if _, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: id, Option: "answer", HoldID: hold.HoldID, HoldCheck: check,
		Items: []PlanAnswerItem{saChoice(1, 2), saChoice(2, 3)}}, uiAttestationForTest(t, id)); err != nil {
		t.Fatal(err)
	}
	ans := f.detail(t, id).SpecDraft.Answers
	if len(ans) != 2 {
		t.Fatalf("answers = %+v", ans)
	}
	if a := ans[0]; a.Title != "取り消しの範囲" || a.ChoiceName != "短い名前 B" || a.ChoiceEffect != "結果 B" || a.Answer != "待ちの処理だけ" {
		t.Errorf("answer 1 = %+v", a)
	}
	if a := ans[1]; a.Title != "記録の扱い" || a.ChoiceName != "" || a.ChoiceEffect != "" || a.Answer != "選べるようにする" {
		t.Errorf("answer 2 = %+v", a)
	}
	brief := formatSpecBrief("題名", "", nil, SpecDraft{Reason: "理由", Answers: ans}, nil)
	for _, want := range []string{
		"- 問い: 取り消しは実行中の処理にも効かせるか", "- 答え: 待ちの処理だけ",
		"- 選んだ選択肢の短い名前: 短い名前 B", "- 選んだ結果: 結果 B",
		"- 問い: 記録は残すか", "- 答え: 選べるようにする",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, brief)
		}
	}
	if strings.Count(brief, "選んだ選択肢の短い名前") != 1 {
		t.Errorf("a full-text question must not carry a short name:\n%s", brief)
	}
}

// 画面の回答は、文の答え・選択肢が無い答え・空の items を断る（検査は core で、何も書かない）。
func TestSpecDraftAnswer_UIItemsRejectNonNumbers(t *testing.T) {
	t.Parallel()
	f, id, hold := saFixture(t, SpecDraftHoldQuestion, 1)
	d := f.detail(t, id)
	check := d.Holds[len(d.Holds)-1].Check
	for name, items := range map[string][]PlanAnswerItem{
		"空":    {},
		"文の答え": {saText(1, "自由")},
		"重複":   {saChoice(1, 1), saChoice(1, 2)},
		"範囲外":  {saChoice(1, 9)},
	} {
		_, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: id, Option: "answer", HoldID: hold.HoldID, HoldCheck: check, Items: items},
			uiAttestationForTest(t, id))
		if !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", name, err)
		}
	}
	_, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: id, Option: "skip", HoldID: hold.HoldID, HoldCheck: check, Items: []PlanAnswerItem{saChoice(1, 1)}},
		uiAttestationForTest(t, id))
	if !errors.Is(err, ErrValidation) {
		t.Errorf("skip with items: err = %v, want ErrValidation", err)
	}
	saRequireUntouched(t, f, id, hold)
}
