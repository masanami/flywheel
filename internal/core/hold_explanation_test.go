package core

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは、問いの説明（hold.explanation。docs/features/readable-waiting-question.md の要件 3〜5・9・11・12）のうち、
// 答える者を限らない関門の待ちから作る用意した文の保存・対象外の問い・答えの値・照合・書き出しを、実ストア・偽の接続ツールで確かめる。

var gateOwnerText = &ContractOwnerText{
	Situation: "main に入れる前の検査が落ちたため、取り込みを止めています。",
	Options: map[string]ContractOwnerOption{
		"fix":   {Label: "試験を直す", Effect: "直してから検査をやり直す"},
		"rerun": {Label: "もう一度検査する", Effect: "直さずに回し直す", Exhausted: "fail"},
		"abort": {Label: "やめる", Effect: "main に入れるのを中止する", Exhausted: "gate"},
	},
}

func gateWait(ra func(a *ContractRequestedAction)) ContractLaunchOutput {
	return contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
		a := &ContractRequestedAction{Kind: "answer", Decider: "any", Text: "検査が落ちた", Options: []string{"fix", "rerun", "abort"}}
		if ra != nil {
			ra(a)
		}
		st.RequestedAction = a
	})
}

func newGateWaitFixture(t *testing.T, wait ContractLaunchOutput) *contractFixture {
	t.Helper()
	f := newContractFixtureWith(t, splitConnectorsJSON)
	f.client.startOut = contractOut(ContractStateRunning, nil, nil)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{wait}
	f.poll(t)
	return f
}

func (f *contractFixture) openExplanation(t *testing.T) *HoldExplanation {
	t.Helper()
	d := f.detail(t, f.cid)
	for _, h := range d.Holds {
		if h.Open() {
			return h.Explanation
		}
	}
	t.Fatalf("no open hold: %+v", d.Holds)
	return nil
}

func (f *contractFixture) addTasks(t *testing.T, statuses ...string) {
	t.Helper()
	for i, st := range statuses {
		f.insertRow(t, `INSERT INTO task (challenge_id, plan_version, key, title, body, done_criteria, repo, operation, status, created_at, updated_at)
			SELECT challenge_id, plan_version, ?, title, body, done_criteria, repo, operation, ?, created_at, updated_at FROM task LIMIT 1`, "extra"+string(rune('a'+i)), st)
	}
}

// 用意した文: 進み → 止まった所の文 → 前に試したこと。見立てとおすすめは空。選択肢は表示名と効果。使い切った選択肢は決まった文。
func TestHoldExplanation_PreparedSentenceForAnyGate(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, splitConnectorsJSON)
	f.client.startOut = contractOut(ContractStateRunning, nil, nil)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.addTasks(t, "done", "done", "done", "done", "cancelled") // 起動したタスク 1 件 + 4 件（取り消しは数えない）= 5 件のうち 4 件
	f.client.queue = []ContractLaunchOutput{gateWait(func(a *ContractRequestedAction) {
		a.OwnerText, a.PriorAnswers = gateOwnerText, map[string]int{"rerun": 1, "fix": 2, "ghost": 3}
	})}
	f.poll(t)
	ex := f.openExplanation(t)
	if ex == nil {
		t.Fatal("explanation = nil")
	}
	wantHappened := "この課題の作業 5 件のうち 4 件は終わっています。main に入れる前の検査が落ちたため、取り込みを止めています。" +
		"「試験を直す」を 2 回、「もう一度検査する」を 1 回試しましたが、同じ所で止まりました。"
	if ex.Happened != wantHappened || ex.Source != HoldExplanationSourcePrepared || ex.Version != 1 {
		t.Fatalf("explanation = %+v, want happened %q", ex, wantHappened)
	}
	if ex.Assessment != "" || ex.Recommendation != nil || ex.PreparedReason == "" || ex.Title == "" {
		t.Fatalf("見立てとおすすめは空で、理由と題名が入る: %+v", ex)
	}
	want := []HoldExplanationOption{
		{ID: "o1", Label: "試験を直す", Effect: "直してから検査をやり直す"},
		{ID: "o2", Label: "もう一度検査する", Effect: exhaustedFailEffect},
		{ID: "o3", Label: "やめる", Effect: exhaustedGateEffect},
	}
	if !reflect.DeepEqual(ex.Options, want) {
		t.Fatalf("options = %+v, want %+v", ex.Options, want)
	}
	// 問いと選択肢の保存のしかたは変えない（label は渡す値のまま）。
	d := f.detail(t, f.cid)
	var h Hold
	for _, x := range d.Holds {
		if x.Open() {
			h = x
		}
	}
	if len(h.Options) != 3 || h.Options[0].Label != "fix" || h.Options[0].Description != "" || !strings.Contains(h.Question, "選択肢:") {
		t.Fatalf("options/question changed: %+v", h)
	}
	// 一覧にも同じ説明が載る。
	qs, err := f.s.ListUnansweredHolds(context.Background())
	if err != nil || len(qs) != 1 || !reflect.DeepEqual(qs[0].Explanation, ex) {
		t.Fatalf("unanswered = %+v: %v", qs, err)
	}
}

// 前に試したこと: 0 回・1 回・2 回・2 種類・欄が無い。表示名の無い関門は渡す値で書く。
func TestPriorAnswersSentence(t *testing.T) {
	t.Parallel()
	opts := []HoldOption{{ID: "o1", Label: "fix"}, {ID: "o2", Label: "rerun"}, {ID: "o3", Label: "abort"}}
	names := func(v string) string { return explanationOptionName(gateOwnerText, v) }
	for _, c := range []struct {
		name  string
		prior map[string]int
		names func(string) string
		want  string
	}{
		{"none", nil, names, ""},
		{"zero", map[string]int{"rerun": 0}, names, ""},
		{"one", map[string]int{"rerun": 1}, names, "「もう一度検査する」を 1 回試しましたが、同じ所で止まりました。"},
		{"two", map[string]int{"rerun": 2}, names, "「もう一度検査する」を 2 回試しましたが、同じ所で止まりました。"},
		{"two kinds in option order", map[string]int{"rerun": 1, "fix": 2}, names, "「試験を直す」を 2 回、「もう一度検査する」を 1 回試しましたが、同じ所で止まりました。"},
		{"unknown key dropped", map[string]int{"ghost": 4}, names, ""},
		{"raw values without owner_text", map[string]int{"fix": 1}, nil, "「fix」を 1 回試しましたが、同じ所で止まりました。"},
	} {
		if got := PriorAnswersSentence(opts, c.prior, c.names); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// owner_text が無い関門: 表示名は元の値、効果は「説明はありません」、止まった所は決まった文。組み込みと同じ語でも組み込みの表示名を当てない。
func TestHoldExplanation_NoOwnerTextKeepsRawValues(t *testing.T) {
	t.Parallel()
	f := newGateWaitFixture(t, gateWait(nil))
	ex := f.openExplanation(t)
	if ex == nil {
		t.Fatal("explanation = nil")
	}
	if !strings.HasSuffix(ex.Happened, "作業の途中で、答えを待って止まっています。") || strings.Contains(ex.Happened, "試しましたが") {
		t.Fatalf("happened = %q", ex.Happened)
	}
	want := []HoldExplanationOption{
		{ID: "o1", Label: "fix", Effect: "説明はありません"}, {ID: "o2", Label: "rerun", Effect: "説明はありません"}, {ID: "o3", Label: "abort", Effect: "説明はありません"},
	}
	if !reflect.DeepEqual(ex.Options, want) || ex.Assessment != "" || ex.Recommendation != nil {
		t.Fatalf("explanation = %+v", ex)
	}
}

// 前に試した回数が受け取れないとき（欄が無い）も問いは 1 件作られ、前に試したことの文は出ない。選択肢が作れない待ちでも問いは作られ、説明の選択肢は空。
func TestHoldExplanation_MissingFieldsStillCreateOneQuestion(t *testing.T) {
	t.Parallel()
	t.Run("no prior_answers and no owner_text", func(t *testing.T) {
		f := newGateWaitFixture(t, gateWait(nil))
		if n := f.holdCount(t); n != 1 {
			t.Fatalf("holds = %d", n)
		}
		if ex := f.openExplanation(t); ex == nil || strings.Contains(ex.Happened, "試しましたが") {
			t.Fatalf("explanation = %+v", ex)
		}
	})
	t.Run("options that cannot be buttons", func(t *testing.T) {
		f := newGateWaitFixture(t, gateWait(func(a *ContractRequestedAction) {
			a.Options = []string{"fix", "二行\n目"}
			a.OwnerText = gateOwnerText
		}))
		if n := f.holdCount(t); n != 1 {
			t.Fatalf("holds = %d", n)
		}
		ex := f.openExplanation(t)
		if ex == nil || len(ex.Options) != 0 || !strings.Contains(ex.Happened, "取り込みを止めています。") {
			t.Fatalf("explanation = %+v", ex)
		}
	})
}

// S1 の対象外の問いには説明を作らない: 人あての関門（decider が any でない）・予算の関門・端末で解く待ち・承認の待ち。
func TestHoldExplanation_OutOfScopeWaitsHaveNone(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		ra   func(a *ContractRequestedAction)
	}{
		{"human gate", func(a *ContractRequestedAction) { a.Decider, a.OwnerText = "human", gateOwnerText }},
		{"parent", func(a *ContractRequestedAction) { a.Decider = "parent" }},
		{"terminal", func(a *ContractRequestedAction) { a.ResolvableBy = "terminal" }},
		{"approve", func(a *ContractRequestedAction) { a.Kind, a.Decider = "approve", "human" }},
		{"budget", func(a *ContractRequestedAction) {
			a.Budget = &ContractBudgetStop{Step: "implement", LimitUSD: 1, SuggestedUSD: 2}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGateWaitFixture(t, gateWait(c.ra))
			if n := f.holdCount(t); n != 1 {
				t.Fatalf("holds = %d, want 1", n)
			}
			if n := f.count(t, `SELECT COUNT(*) FROM hold WHERE explanation IS NOT NULL`); n != 0 {
				t.Fatalf("explanation was saved for an out-of-scope wait")
			}
		})
	}
}

// 答えた値は変わらない: 記録される値（answer・answer_option）と、接続ツールの再開の引数。説明（表示名）の有無で同じ。
func TestHoldExplanation_AnswerValuesAreUnchanged(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		withTxt bool
		option  string
		wantIn  string
		wantAns string
	}{
		{"fix with owner_text", true, "o1", "fix", "fix"},
		{"rerun with owner_text", true, "o2", "rerun", "rerun"},
		{"abort with owner_text", true, "o3", "abort", "abort"},
		{"fix without owner_text", false, "o1", "fix", "fix"},
		{"rerun without owner_text", false, "o2", "rerun", "rerun"},
		{"abort without owner_text", false, "o3", "abort", "abort"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGateWaitFixture(t, gateWait(func(a *ContractRequestedAction) {
				if c.withTxt {
					a.OwnerText = gateOwnerText
				}
			}))
			f.answerChosenOption(t, c.option, "")
			var ans, opt string
			if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
				return tx.QueryRow(`SELECT answer, answer_option FROM hold`).Scan(&ans, &opt)
			}); err != nil {
				t.Fatal(err)
			}
			if ans != c.wantAns || opt != c.option {
				t.Fatalf("answer = %q (%q), want %q (%q)", ans, opt, c.wantAns, c.option)
			}
			f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
			f.client.queue = []ContractLaunchOutput{gateWait(nil)}
			f.poll(t)
			if got, want := lastResume(t, f), "tool resume --input "+c.wantIn+" --note  ext-1"; got != want {
				t.Fatalf("resume = %q, want %q", got, want)
			}
		})
	}
}

// 照合の値は、説明の有無・中身で変わらない。同じ問いと選択肢なら同じ値。
func TestHoldExplanation_CheckValueIgnoresTheExplanation(t *testing.T) {
	t.Parallel()
	with := newGateWaitFixture(t, gateWait(func(a *ContractRequestedAction) {
		a.OwnerText, a.PriorAnswers = gateOwnerText, map[string]int{"fix": 1}
	}))
	without := newGateWaitFixture(t, gateWait(nil))
	a, err := with.s.ListUnansweredHolds(context.Background())
	if err != nil || len(a) != 1 {
		t.Fatalf("%v %v", a, err)
	}
	b, err := without.s.ListUnansweredHolds(context.Background())
	if err != nil || len(b) != 1 {
		t.Fatalf("%v %v", b, err)
	}
	if a[0].Explanation == nil || b[0].Explanation == nil || reflect.DeepEqual(a[0].Explanation, b[0].Explanation) {
		t.Fatal("explanations should exist and differ")
	}
	if a[0].Check == "" || a[0].Check != holdCheckValue(a[0].Question, a[0].Options, false) {
		t.Fatalf("check = %q", a[0].Check)
	}
	// 同じ問いの文・選択肢（接続ツールの run の識別だけが同じ）で、説明だけが違う 2 つの値が同じ。
	if a[0].Question != b[0].Question || a[0].Check != b[0].Check {
		t.Fatalf("check differs: %q vs %q", a[0].Check, b[0].Check)
	}
}

// 書き出して読み込んでも説明は変わらない。
func TestHoldExplanation_ExportImportKeepsIt(t *testing.T) {
	ctx := context.Background()
	f := newGateWaitFixture(t, gateWait(func(a *ContractRequestedAction) {
		a.OwnerText, a.PriorAnswers = gateOwnerText, map[string]int{"fix": 1}
	}))
	want := f.openExplanation(t)
	data := mustExport(t, f.s)
	dst, dir := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	qs, err := reopened.ListUnansweredHolds(ctx)
	if err != nil || len(qs) != 1 || !reflect.DeepEqual(qs[0].Explanation, want) {
		t.Fatalf("restored = %+v want %+v: %v", qs, want, err)
	}
	// 説明の欄が無い前の版の書き出しは、読み込むと説明が空になる（TestQuestionTitleLegacyCompatibility が版 65〜79 で確かめる）。
	if exportedHolds(t, data)[0]["explanation"] == nil {
		t.Fatal("explanation should be exported")
	}
}

// 課題のタスクの進み: 取り消しは総数に入れない。終わりが 0 件・全件でも同じ形。タスクが 0 件なら出さない。
func TestTaskProgressSentence(t *testing.T) {
	t.Parallel()
	s, ws := newWorkspaceStore(t)
	for i, c := range []struct {
		name     string
		statuses []string
		want     string
	}{
		{"no tasks", nil, ""},
		{"only cancelled", []string{"cancelled"}, ""},
		{"none done", []string{"pending", "in_progress"}, "この課題の作業 2 件のうち 0 件は終わっています。"},
		{"some done, cancelled excluded", []string{"done", "done", "pending", "cancelled"}, "この課題の作業 3 件のうち 2 件は終わっています。"},
		{"all done", []string{"done", "done"}, "この課題の作業 2 件のうち 2 件は終わっています。"},
	} {
		coretest.InsertChallenge(t, ws, c.name)
		cid := int64(i + 1)
		if len(c.statuses) > 0 {
			if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
				if _, err := tx.Exec(`INSERT INTO task_plan (challenge_id, version, body, created_at) VALUES (?, 1, 'p', '2026-09-25T00:00:00.000Z')`, cid); err != nil {
					return err
				}
				for j, st := range c.statuses {
					if _, err := tx.Exec(`INSERT INTO task (challenge_id, plan_version, key, title, body, done_criteria, repo, operation, status, created_at, updated_at)
						VALUES (?, 1, ?, 't', 'b', 'd', 'o/r', 'pull_request', ?, '2026-11-01T00:00:00.000Z', '2026-11-01T00:00:00.000Z')`, cid, string(rune('a'+j)), st); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		var got string
		if err := s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
			got, err = taskProgressSentence(context.Background(), tx, cid)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// 委譲の報告の問い（questions）から作る保留も、止まり方が同じ child_question でも説明を持たない（S1 の対象外）。
func TestHoldExplanation_DelegationReportQuestionHasNone(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.deleg.result = JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: reportJSON(func(m map[string]any) {
		m["outcome"] = "questions"
		m["questions"] = []any{map[string]any{"kind": "scope", "text": "QUESTION-ONE", "options": []string{"A", "B"}, "recommendation": nil}}
	})}
	f.runDelegation(t, id)
	if n := f.count0(t, `SELECT COUNT(*) FROM hold`); n != 1 {
		t.Fatalf("holds = %d, want 1", n)
	}
	if n := f.count0(t, `SELECT COUNT(*) FROM hold WHERE explanation IS NOT NULL`); n != 0 {
		t.Fatalf("explanation was saved for a delegation report question")
	}
	if h := f.detail(t, id).Holds[0]; h.Explanation != nil {
		t.Fatalf("explanation = %+v, want nil", h.Explanation)
	}
}

// 説明のあり・なしで照合の値は同じ: 同じ問いの行の explanation を NULL にして読み直しても Check は変わらない。
func TestHoldExplanation_CheckValueSameWithAndWithoutExplanation(t *testing.T) {
	t.Parallel()
	f := newGateWaitFixture(t, gateWait(func(a *ContractRequestedAction) {
		a.OwnerText, a.PriorAnswers = gateOwnerText, map[string]int{"fix": 1}
	}))
	before, err := f.s.ListUnansweredHolds(context.Background())
	if err != nil || len(before) != 1 || before[0].Explanation == nil {
		t.Fatalf("before = %+v: %v", before, err)
	}
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE hold SET explanation = NULL`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	after, err := f.s.ListUnansweredHolds(context.Background())
	if err != nil || len(after) != 1 {
		t.Fatalf("after = %+v: %v", after, err)
	}
	if after[0].Explanation != nil {
		t.Fatalf("explanation = %+v, want nil", after[0].Explanation)
	}
	if before[0].Check == "" || before[0].Check != after[0].Check {
		t.Fatalf("check differs: %q vs %q", before[0].Check, after[0].Check)
	}
}

// 添えた文ありで答えても、記録される値と再開の引数は、説明の有無（owner_text の有無）で変わらない。
func TestHoldExplanation_AnswerValuesWithNoteAreUnchanged(t *testing.T) {
	t.Parallel()
	var resumes, answers [2]string
	for i, withTxt := range []bool{true, false} {
		f := newGateWaitFixture(t, gateWait(func(a *ContractRequestedAction) {
			if withTxt {
				a.OwnerText = gateOwnerText
			}
		}))
		f.answerChosenOption(t, "o1", "fix。落ちたのは lint")
		var ans, opt string
		if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
			return tx.QueryRow(`SELECT answer, answer_option FROM hold`).Scan(&ans, &opt)
		}); err != nil {
			t.Fatal(err)
		}
		if opt != "o1" || !strings.Contains(ans, "fix。落ちたのは lint") {
			t.Fatalf("withTxt=%v: answer = %q (%q)", withTxt, ans, opt)
		}
		answers[i] = ans
		f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
		f.client.queue = []ContractLaunchOutput{gateWait(nil)}
		f.poll(t)
		resumes[i] = lastResume(t, f)
	}
	if answers[0] != answers[1] {
		t.Fatalf("answers differ: %q vs %q", answers[0], answers[1])
	}
	if resumes[0] != resumes[1] || !strings.Contains(resumes[0], "--input fix --note fix。落ちたのは lint") {
		t.Fatalf("resume args differ: %q vs %q", resumes[0], resumes[1])
	}
}
