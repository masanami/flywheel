package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"
)

// このファイルは、下書きづくりの回数の上限に達した後の保留（選択肢 answer・skip）への回答を確かめる。
// 答えると、下書きは書き直さず記録を済みにし、答えは計画を作る判断点の入力へ渡す。

// slQuestions は読む文（選択肢の名前と結果）を持つ問い 2 件。
func slQuestions() []SpecDraftQuestion {
	qs := shTitled("取り消しの範囲", "記録の扱い")
	for i := range qs {
		qs[i].OwnerText = &SpecOwnerText{Why: "決める理由", Now: "いまの状態", RecommendedReason: "おすすめの理由", Options: []SpecOwnerTextOption{
			{Name: "名前A" + string(rune('1'+i)), Effect: "結果A" + string(rune('1'+i))},
			{Name: "名前B" + string(rune('1'+i)), Effect: "結果B" + string(rune('1'+i))},
		}}
	}
	return qs
}

// slLimitFixture は、上限（SpecDraftMaxAttempts 回）に達して問いが残った保留を持つ課題を作る。前の回（2 回目）のオーナーの答えを持つ。
// draft が空でなければ、下書きの場所へその内容を置く。
func slLimitFixture(t *testing.T, draft string) (*j2Fixture, string, Hold) {
	t.Helper()
	f, id, runID := shDrafting(t, SpecDraftStateRunning, SpecDraftMaxAttempts)
	cid, _ := parseChallengeID(id)
	old := SpecDraftAnswer{Kind: SpecDraftAnswerKindAnswer, Attempt: 2, Question: "OLD-QUESTION", Answer: "OLD-ANSWER", By: specDraftAnsweredByOwner, Basis: []SpecDraftBasis{}}
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		return updateSpecDraft(context.Background(), tx, cid, specDraftUpdate{State: SpecDraftStateRunning, Attempts: SpecDraftMaxAttempts, Answers: []SpecDraftAnswer{old}}, time.Now())
	}); err != nil {
		t.Fatal(err)
	}
	hold, d := shRaise(t, f, runID, id, specDraftHold{Reason: SpecDraftHoldAttemptLimit, Questions: slQuestions()})
	if draft != "" {
		saWriteDraft(t, f, d.SpecDraft.Path, draft)
	}
	return f, id, hold
}

func TestSpecAttemptLimit_NewHoldOffersAnswerAndSkip(t *testing.T) {
	t.Parallel()
	f, _, _ := slLimitFixture(t, saDraftWithCriterion)
	hs := wantSourceTitle(t, f.s, "取り消しの範囲（ほか1問）")
	if got := shOptionIDs(Hold{Options: hs.Options}); len(got) != 2 || got[0] != "answer" || got[1] != "skip" {
		t.Errorf("options = %v", got)
	}
	if hs.Options[0].Label != "問いに答える" {
		t.Errorf("label = %q", hs.Options[0].Label)
	}
	// 画面の照合の値へ問いを含める（問いごとに選んで送れる）。前からある上限の保留と失敗の保留は含めない。
	opts := hs.Options
	qs, err := specQuestionsForCheck(sql.NullString{String: string(SpecDraftHoldAttemptLimit), Valid: true}, sql.NullString{String: `[]`, Valid: true}, opts)
	if err != nil || qs == nil {
		t.Errorf("new limit hold: questions = %v, %v", qs, err)
	}
	legacy := []HoldOption{{ID: "proceed"}, {ID: "skip"}}
	if qs, err := specQuestionsForCheck(sql.NullString{String: string(SpecDraftHoldAttemptLimit), Valid: true}, sql.NullString{String: `[]`, Valid: true}, legacy); err != nil || qs != nil {
		t.Errorf("legacy limit hold: questions = %v, %v", qs, err)
	}
	if hs.Check != holdCheckValueWithQuestions(hs.Question, hs.Options, true, hs.SpecDraftQuestionList) {
		t.Error("the check value does not include the questions")
	}
}

func TestSpecAttemptLimit_AnswerFinishesTheDraftWithoutRewriting(t *testing.T) {
	t.Parallel()
	f, id, hold := slLimitFixture(t, saDraftWithCriterion)
	runsBefore := f.runResults(t, id)
	requestedBefore := len(saLogs(t, f.s, id, "spec_draft_requested"))
	// Q1 は選択肢の番号で、Q2 は文で答える。添え書きも付ける。
	if _, err := saAnswerWithNote(t, f, id, "NOTE-TEXT", saChoice(1, 2), saText(2, "TEXT-ANSWER")); err != nil {
		t.Fatal(err)
	}
	d := f.detail(t, id)
	if d.Status != StatusClassified || d.SpecDraft.State != SpecDraftStateDone || d.SpecDraft.Attempts != SpecDraftMaxAttempts {
		t.Fatalf("status = %s, record = %+v", d.Status, d.SpecDraft)
	}
	if d.SpecPath == nil || *d.SpecPath != d.SpecDraft.Path {
		t.Errorf("spec_path = %v, want %s", d.SpecPath, d.SpecDraft.Path)
	}
	if logs := saLogs(t, f.s, id, "spec_draft_done"); len(logs) != 1 || logs[0]["detail"] != "owner" {
		t.Errorf("spec_draft_done = %v", logs)
	}
	if got := len(saLogs(t, f.s, id, "spec_draft_requested")); got != requestedBefore {
		t.Errorf("a draft run was requested: %d -> %d", requestedBefore, got)
	}
	if got := f.runResults(t, id); len(got) != len(runsBefore) {
		t.Errorf("runs = %v, want %v", got, runsBefore)
	}
	var a1, a2, note *SpecDraftAnswer
	for i, a := range d.SpecDraft.Answers {
		switch {
		case a.Kind == SpecDraftAnswerKindNote:
			note = &d.SpecDraft.Answers[i]
		case a.Attempt == SpecDraftMaxAttempts && strings.HasPrefix(a.Question, "問い あ?"):
			a1 = &d.SpecDraft.Answers[i]
		case a.Attempt == SpecDraftMaxAttempts && strings.HasPrefix(a.Question, "問い ああ?"):
			a2 = &d.SpecDraft.Answers[i]
		}
	}
	if a1 == nil || a1.Answer != "案 B" || a1.ChoiceName != "名前B1" || a2 == nil || a2.Answer != "TEXT-ANSWER" || note == nil || note.Answer != "NOTE-TEXT" {
		t.Fatalf("answers = %+v", d.SpecDraft.Answers)
	}
	// 保留は答え済みで、問いごとの答えの見出しが回答の文になる。
	for _, h := range d.Holds {
		if h.HoldID == hold.HoldID && (h.Answer == nil || h.AnswerOption == nil || *h.AnswerOption != "answer") {
			t.Errorf("hold = %+v", h)
		}
	}

	// 次の計画づくりの判断点の入力に、問いの全文・答え・読んだ選択肢の名前と結果・下書きに未反映である旨が入る。前の回の答えは足さない。
	inv := newCapturingInvoker(j2OutputFor(true, nil))
	_, _ = f.run(t, inv, idPtr(id))
	var record string
	for _, s := range inv.sections() {
		if s.Label == labelHoldRecord {
			record = s.Content
		}
	}
	for _, want := range []string{specDraftLimitAnswersNotReflected,
		"問い あ?", "案 B", "名前B1", "結果B1", // 選択肢の番号の答え
		"問い ああ?", "TEXT-ANSWER", // 文の答え
		"NOTE-TEXT"} {
		if !strings.Contains(record, want) {
			t.Errorf("hold record does not contain %q:\n%s", want, record)
		}
	}
	if strings.Contains(record, "OLD-ANSWER") || strings.Contains(record, "OLD-QUESTION") {
		t.Errorf("an answer before the limit was added:\n%s", record)
	}
}

func TestSpecAttemptLimit_AnswerIsRefusedWithoutAReadableDraft(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{"下書きが無い": "", "受入基準が 0 件": saDraftWithoutCriterion} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, id, hold := slLimitFixture(t, body)
			before := f.detail(t, id)
			logsBefore := len(activitiesFor(t, f.s, id))
			if _, err := f.s.PrepareAnswerWithItems(context.Background(), id, "", "", "answer", false, []PlanAnswerItem{saChoice(1, 1)}); !errors.Is(err, ErrValidation) {
				t.Errorf("prepare = %v, want ErrValidation", err)
			}
			if err := saExecute(t, f, id, "answer"); !errors.Is(err, ErrValidation) {
				t.Errorf("execute = %v, want ErrValidation", err)
			}
			after := f.detail(t, id)
			if after.Version != before.Version || after.Status != StatusAwaitingHuman || after.SpecDraft.State != SpecDraftStateAwaitingOwner ||
				len(after.SpecDraft.Answers) != 1 || after.SpecDraft.HoldID == nil || *after.SpecDraft.HoldID != hold.HoldID || after.SpecPath != nil {
				t.Errorf("changed: %+v %+v", after.SpecDraft, after.Status)
			}
			if got := len(activitiesFor(t, f.s, id)); got != logsBefore {
				t.Errorf("activity %d -> %d", logsBefore, got)
			}
		})
	}
}

func TestSpecAttemptLimit_SkipTakesNoAnswersAndUsesNoDraft(t *testing.T) {
	t.Parallel()
	f, id, _ := slLimitFixture(t, saDraftWithCriterion)
	if _, err := f.s.PrepareAnswerWithItems(context.Background(), id, "", "", "skip", false, []PlanAnswerItem{saChoice(1, 1)}); !errors.Is(err, ErrValidation) {
		t.Errorf("skip with items = %v, want ErrValidation", err)
	}
	if _, err := saAnswer(t, f, id, "skip"); err != nil {
		t.Fatal(err)
	}
	d := f.detail(t, id)
	if d.SpecDraft.State != SpecDraftStateSkipped || d.SpecPath != nil || d.Status != StatusClassified {
		t.Errorf("status = %s, record = %+v, spec_path = %v", d.Status, d.SpecDraft, d.SpecPath)
	}
}

func TestSpecAttemptLimit_LegacyHoldStillOffersProceedAndRefusesAnswers(t *testing.T) {
	t.Parallel()
	f, id, hold := saLegacyLimitFixture(t)
	if got := shOptionIDs(hold); len(got) != 2 || got[0] != "proceed" || got[1] != "skip" {
		t.Errorf("options = %v", got)
	}
	if hold.Explanation != nil {
		t.Errorf("explanation = %+v", hold.Explanation)
	}
	if _, err := f.s.PrepareAnswerWithItems(context.Background(), id, "", "", "proceed", false, []PlanAnswerItem{saChoice(1, 1)}); !errors.Is(err, ErrSpecAnswersNotAccepted) {
		t.Errorf("proceed with items = %v, want ErrSpecAnswersNotAccepted", err)
	}
	if _, err := f.s.PrepareAnswerWithItems(context.Background(), id, "", "", "answer", false, nil); !errors.Is(err, ErrValidation) {
		t.Errorf("answer on a legacy hold = %v, want ErrValidation", err)
	}
}

// saAnswerWithNote は添え書き note つきで確かめと回答を続けて行う。
func saAnswerWithNote(t *testing.T, f *j2Fixture, id, note string, items ...PlanAnswerItem) (*Challenge, error) {
	t.Helper()
	ctx := context.Background()
	prev, err := f.s.PrepareAnswerWithItems(ctx, id, "", note, "answer", false, items)
	if err != nil {
		return nil, err
	}
	c, _, err := f.s.ExecuteAnswer(ctx, AnswerRequest{
		ChallengeID: id, ExpectedVersion: prev.Version, Option: "answer", Answer: note, Items: items,
		HoldID: prev.HoldID, HoldQuestion: prev.Question, HoldOptions: prev.Options, HoldOptionRequired: prev.OptionRequired,
	}, verifiedAttestationForTest(t, id))
	return c, err
}

// 画面（経路 ui）は、上限の後の保留へも、問いごとの選択肢の番号を 1 回で送って答えられる。前からある上限の保留へは問いごとの答えを送れない。
func TestSpecAttemptLimit_UIAnswersPerQuestionInOneSend(t *testing.T) {
	t.Parallel()
	f, id, hold := slLimitFixture(t, saDraftWithCriterion)
	check := holdCheckOf(t, f, id)
	if _, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: id, Option: "answer", HoldID: hold.HoldID, HoldCheck: check,
		Items: []PlanAnswerItem{saChoice(1, 2), saChoice(2, 1)}}, uiAttestationForTest(t, id)); err != nil {
		t.Fatal(err)
	}
	d := f.detail(t, id)
	if d.SpecDraft.State != SpecDraftStateDone || d.SpecDraft.Attempts != SpecDraftMaxAttempts || d.SpecPath == nil {
		t.Fatalf("record = %+v, spec_path = %v", d.SpecDraft, d.SpecPath)
	}
	var texts []string
	for _, a := range d.SpecDraft.Answers {
		if a.Attempt == SpecDraftMaxAttempts {
			texts = append(texts, a.Answer)
		}
	}
	if len(texts) != 2 || texts[0] != "案 B" || texts[1] != "案 A" {
		t.Errorf("answers = %v", texts)
	}

	lf, lid, lhold := saLegacyLimitFixture(t)
	_, _, err := lf.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: lid, Option: "proceed", HoldID: lhold.HoldID, HoldCheck: holdCheckOf(t, lf, lid),
		Items: []PlanAnswerItem{saChoice(1, 1)}}, uiAttestationForTest(t, lid))
	if !errors.Is(err, ErrValidation) {
		t.Errorf("legacy hold with items: err = %v, want ErrValidation", err)
	}
	saRequireUntouched(t, lf, lid, lhold)
}

// 置き換える元の版を確かめられないとき（Codex の下書きで元の文書を読めない）、上限の後の answer も断られ、保留・答え・作業ログが変わらない。
func TestSpecAttemptLimit_AnswerIsRefusedWhenTheBaseVersionCannotBeChecked(t *testing.T) {
	t.Parallel()
	f, id, hold := slLimitFixture(t, saDraftWithCriterion)
	cid, _ := parseChallengeID(id)
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE spec_draft SET base_path = 'docs/missing.md' WHERE challenge_id = ?`, cid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	before := f.detail(t, id)
	logsBefore := len(activitiesFor(t, f.s, id))
	_, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{
		ChallengeID: id, ExpectedVersion: before.Version, Option: "answer",
		Agent: &AgentDeclaration{PrimaryEngine: "codex"}, Conn: &ConnectorsDeclaration{},
	}, verifiedAttestationForTest(t, id))
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("execute = %v, want ErrValidation", err)
	}
	after := f.detail(t, id)
	if after.Version != before.Version || after.Status != StatusAwaitingHuman || after.SpecDraft.State != SpecDraftStateAwaitingOwner ||
		len(after.SpecDraft.Answers) != 1 || after.SpecDraft.HoldID == nil || *after.SpecDraft.HoldID != hold.HoldID || after.SpecPath != nil {
		t.Errorf("changed: %+v", after.SpecDraft)
	}
	if got := len(activitiesFor(t, f.s, id)); got != logsBefore {
		t.Errorf("activity %d -> %d", logsBefore, got)
	}
}

// 計画の作り直し（計画を差し戻した後の再度の計画づくり）でも、上限の後の答えが同じ中身で渡る。
func TestSpecAttemptLimit_AnswersAreGivenAgainWhenThePlanIsRedone(t *testing.T) {
	t.Parallel()
	f, id, _ := slLimitFixture(t, saDraftWithCriterion)
	if _, err := saAnswerWithNote(t, f, id, "NOTE-TEXT", saChoice(1, 2), saText(2, "TEXT-ANSWER")); err != nil {
		t.Fatal(err)
	}
	f.rejectPlanForTest(t, id, "やり直し", time.Now(), func(t *testing.T, id string) Attestation { return verifiedAttestationForTest(t, id) })
	inv := newCapturingInvoker(j2OutputFor(true, nil))
	_, _ = f.run(t, inv, idPtr(id))
	var record string
	for _, s := range inv.sections() {
		if s.Label == labelHoldRecord {
			record = s.Content
		}
	}
	for _, want := range []string{specDraftLimitAnswersNotReflected, "問い あ?", "名前B1", "結果B1", "問い ああ?", "TEXT-ANSWER", "NOTE-TEXT"} {
		if !strings.Contains(record, want) {
			t.Errorf("hold record does not contain %q:\n%s", want, record)
		}
	}
	if strings.Contains(record, "OLD-ANSWER") {
		t.Errorf("an answer before the limit was added:\n%s", record)
	}
}

// 上限の保留に answer で答えた後は、ID を指定しない対象選び（サイクルが使う）が計画づくりの対象にその課題を選び、
// 下書きづくりを始める側（specDraftWork）は選ばない。答える前は、計画づくりの対象にならない。
func TestSpecAttemptLimit_AnswerMakesTheChallengeAPlanTargetOfTheCycle(t *testing.T) {
	t.Parallel()
	f, id, _ := slLimitFixture(t, saDraftWithCriterion)
	cid, _ := parseChallengeID(id)
	draftStartable := func() bool {
		var startable bool
		if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
			startable, _, err = specDraftWork(context.Background(), tx, cid)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return startable
	}
	contains := func() bool {
		for _, got := range f.autoTargets(t) {
			if got == id {
				return true
			}
		}
		return false
	}
	if contains() {
		t.Fatalf("%s is a plan target before the answer: %v", id, f.autoTargets(t))
	}
	if _, err := saAnswer(t, f, id, "answer", saChoice(1, 1), saChoice(2, 2)); err != nil {
		t.Fatal(err)
	}
	if !contains() {
		t.Errorf("%s is not a plan target of the cycle after the answer: %v", id, f.autoTargets(t))
	}
	if draftStartable() {
		t.Errorf("%s is a target of starting a draft run after the answer", id)
	}
}
