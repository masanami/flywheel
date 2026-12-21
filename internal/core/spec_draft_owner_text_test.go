package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// 下書きの問いの題名と読む文の検査（docs/features/spec-draft-questions.md の要件 1・2・6）。

// flowFacts は、埋め込んだフロー spec-draft の試験（internal/flow の TestSpecDraftSpecQuestionsFactCarriesTitleAndOwnerText）が
// 実際に書き出した spec_questions の値と同じ文字列（キーは辞書順・空白なし。フローが出力のとおりに JSON の文字列にする）。
const flowFactsQuestions = `[{"options":[{"label":"A"},{"label":"B"}],"owner_text":{"now":"いまは待ちの処理だけ止められる","options":[{"decision_change":"いまは待ちだけ止める決まりを、実行中も止める決まりに変える","effect":"実行中の処理もすぐ止まる","name":"実行中も止める"},{"decision_change":null,"effect":"待ちの処理だけ止まる","name":"待ちだけ止める"}],"recommended_reason":"すぐ止めたいという要望のため","why":"取り消しの効く範囲が決まっていない"},"question":"どうするか","reason":"理由","recommended":1,"title":"取り消しの効く範囲"}]`

func specFacts(q string) map[string]string { return map[string]string{specQuestionsFact: q} }

func TestParseSpecQuestions_FlowFactsKeepTitleAndOwnerText(t *testing.T) {
	t.Parallel()
	qs, err := parseSpecQuestions(specFacts(flowFactsQuestions))
	if err != nil || len(qs) != 1 {
		t.Fatalf("qs = %+v err = %v", qs, err)
	}
	q := qs[0]
	if q.Title != "取り消しの効く範囲" || q.OwnerText == nil || q.OwnerTextUnusedReason != "" {
		t.Fatalf("question = %+v", q)
	}
	o := q.OwnerText
	if o.Why != "取り消しの効く範囲が決まっていない" || o.Now == "" || o.RecommendedReason == "" || len(o.Options) != 2 ||
		o.Options[0].Name != "実行中も止める" || o.Options[0].DecisionChange == nil || o.Options[1].DecisionChange != nil {
		t.Fatalf("owner_text = %+v", o)
	}
	// 全文は変えずに残る。
	if q.Question != "どうするか" || q.Options[0].Label != "A" || q.Recommended != 1 || q.Reason != "理由" {
		t.Fatalf("full text changed: %+v", q)
	}
}

// goodQuestion は、題名・読む文が決まりに合う問い 1 件の JSON。mut で map を直してから直列化する。
func goodQuestion(mut func(q map[string]any)) string {
	q := map[string]any{
		"question": "取り消しは、実行中にも効かせるか", "options": []any{map[string]any{"label": "実行中にも"}, map[string]any{"label": "待ちだけ"}},
		"recommended": 1, "reason": "全文の理由", "title": "取り消しの範囲",
		"owner_text": map[string]any{
			"why": "範囲が決まっていない", "now": "いまは待ちだけ", "recommended_reason": "要望のため",
			"options": []any{
				map[string]any{"name": "実行中も", "effect": "すぐ止まる", "decision_change": "待ちだけの決まりを実行中もに変える"},
				map[string]any{"name": "待ちだけ", "effect": "待ちだけ止まる", "decision_change": nil},
			},
		},
	}
	if mut != nil {
		mut(q)
	}
	b, _ := json.Marshal(q)
	return "[" + string(b) + "]"
}

func ot(q map[string]any) map[string]any { return q["owner_text"].(map[string]any) }
func otOpt(q map[string]any, i int) map[string]any {
	return ot(q)["options"].([]any)[i].(map[string]any)
}

func parseOne(t *testing.T, s string) SpecDraftQuestion {
	t.Helper()
	qs, err := parseSpecQuestions(specFacts(s))
	if err != nil || len(qs) != 1 {
		t.Fatalf("parse failed: qs = %d err = %v (下書きづくりは失敗にしない)", len(qs), err)
	}
	return qs[0]
}

func TestParseSpecQuestions_OwnerTextBoundaries(t *testing.T) {
	t.Parallel()
	rep := func(n int) string { return strings.Repeat("あ", n) }
	type fieldCase struct {
		name string
		max  int
		set  func(q map[string]any, v string)
	}
	fields := []fieldCase{
		{"why", 200, func(q map[string]any, v string) { ot(q)["why"] = v }},
		{"now", 200, func(q map[string]any, v string) { ot(q)["now"] = v }},
		{"recommended_reason", 200, func(q map[string]any, v string) { ot(q)["recommended_reason"] = v }},
		{"option name", 40, func(q map[string]any, v string) { otOpt(q, 1)["name"] = v }},
		{"option effect", 120, func(q map[string]any, v string) { otOpt(q, 1)["effect"] = v }},
		{"decision_change", 120, func(q map[string]any, v string) { otOpt(q, 0)["decision_change"] = v }},
	}
	for _, f := range fields {
		t.Run(f.name+" 上限ちょうど", func(t *testing.T) {
			t.Parallel()
			q := parseOne(t, goodQuestion(func(m map[string]any) { f.set(m, " "+rep(f.max)+" ") })) // 前後の空白は数えない
			if q.OwnerText == nil || q.OwnerTextUnusedReason != "" {
				t.Fatalf("question = %+v", q)
			}
		})
		t.Run(f.name+" 1 字超過", func(t *testing.T) {
			t.Parallel()
			q := parseOne(t, goodQuestion(func(m map[string]any) { f.set(m, rep(f.max+1)) }))
			if q.OwnerText != nil || q.OwnerTextUnusedReason == "" || q.Title == "" {
				t.Fatalf("question = %+v", q)
			}
		})
		for name, v := range map[string]string{"空": "", "空白だけ": "  ", "改行": "一行目\n二行目", "前の改行": "\n一行目"} {
			t.Run(f.name+" "+name, func(t *testing.T) {
				t.Parallel()
				q := parseOne(t, goodQuestion(func(m map[string]any) { f.set(m, v) }))
				if q.OwnerText != nil || q.OwnerTextUnusedReason == "" || q.Title != "取り消しの範囲" {
					t.Fatalf("question = %+v", q)
				}
			})
		}
	}
	t.Run("コードポイントで数える（結合した絵文字も 1 字ずつ）", func(t *testing.T) {
		t.Parallel()
		q := parseOne(t, goodQuestion(func(m map[string]any) { ot(m)["why"] = strings.Repeat("😀", 200) }))
		if q.OwnerText == nil {
			t.Fatalf("question = %+v", q)
		}
	})
}

func TestParseSpecQuestions_BrokenOwnerTextNeverFailsTheList(t *testing.T) {
	t.Parallel()
	for name, mut := range map[string]func(q map[string]any){
		"owner_text が無い":       func(q map[string]any) { delete(q, "owner_text") },
		"owner_text が null":    func(q map[string]any) { q["owner_text"] = nil },
		"owner_text が配列":       func(q map[string]any) { q["owner_text"] = []any{1} },
		"owner_text が文字列":      func(q map[string]any) { q["owner_text"] = "x" },
		"why が数値":              func(q map[string]any) { ot(q)["why"] = 1 },
		"why が無い":              func(q map[string]any) { delete(ot(q), "why") },
		"options が文字列":         func(q map[string]any) { ot(q)["options"] = "x" },
		"選択肢の件数が少ない":           func(q map[string]any) { ot(q)["options"] = ot(q)["options"].([]any)[:1] },
		"選択肢の件数が多い":            func(q map[string]any) { ot(q)["options"] = append(ot(q)["options"].([]any), otOpt(q, 0)) },
		"name が無い":             func(q map[string]any) { delete(otOpt(q, 0), "name") },
		"decision_change が数値":  func(q map[string]any) { otOpt(q, 0)["decision_change"] = 5 },
		"decision_change が空文字": func(q map[string]any) { otOpt(q, 0)["decision_change"] = "" },
		"選択肢の要素が null":         func(q map[string]any) { ot(q)["options"] = []any{nil, nil} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			q := parseOne(t, goodQuestion(mut))
			if q.OwnerText != nil || q.OwnerTextUnusedReason == "" {
				t.Fatalf("question = %+v", q)
			}
			if q.Title != "取り消しの範囲" || q.Question == "" || len(q.Options) != 2 || q.Recommended != 1 || q.Reason == "" {
				t.Fatalf("独立した項目が巻き込まれた: %+v", q)
			}
		})
	}
	t.Run("題名が数値でも一覧は読め、読む文は使える", func(t *testing.T) {
		t.Parallel()
		q := parseOne(t, goodQuestion(func(q map[string]any) { q["title"] = 3 }))
		if q.Title != "" || q.OwnerText == nil {
			t.Fatalf("question = %+v", q)
		}
	})
	t.Run("題名が配列・null・欠け", func(t *testing.T) {
		t.Parallel()
		for _, mut := range []func(map[string]any){
			func(q map[string]any) { q["title"] = []any{"a"} },
			func(q map[string]any) { q["title"] = nil },
			func(q map[string]any) { delete(q, "title") },
		} {
			if q := parseOne(t, goodQuestion(mut)); q.Title != "" || q.OwnerText == nil {
				t.Fatalf("question = %+v", q)
			}
		}
	})
	t.Run("問い 10 件の中の 1 件の不備はほかの問いに及ばない", func(t *testing.T) {
		t.Parallel()
		var parts []string
		for i := 0; i < 10; i++ {
			parts = append(parts, strings.Trim(goodQuestion(func(q map[string]any) {
				q["question"] = fmt.Sprintf("問い%d", i)
				if i == 4 {
					ot(q)["why"] = 7
				}
			}), "[]"))
		}
		qs, err := parseSpecQuestions(specFacts("[" + strings.Join(parts, ",") + "]"))
		if err != nil || len(qs) != 10 {
			t.Fatalf("err = %v n = %d", err, len(qs))
		}
		for i, q := range qs {
			if (q.OwnerText == nil) != (i == 4) {
				t.Fatalf("question %d: %+v", i, q)
			}
		}
	})
	t.Run("既存の項目の検査は変わらない（選択肢 1 個は誤り）", func(t *testing.T) {
		t.Parallel()
		_, err := parseSpecQuestions(specFacts(goodQuestion(func(q map[string]any) { q["options"] = []any{map[string]any{"label": "a"}} })))
		if err == nil {
			t.Fatal("want error")
		}
	})
}

func TestParseSpecQuestions_TitleRules(t *testing.T) {
	t.Parallel()
	rep := func(n int) string { return strings.Repeat("あ", n) }
	for name, tc := range map[string]struct {
		title     string
		want      string
		ownerKept bool
	}{
		"60 字ちょうど":    {rep(60), rep(60), true},
		"61 字":        {rep(61), "", true},
		"空":           {" ", "", true},
		"改行":          {"一\n二", "", true},
		"全文と同じ":       {" 取り消しは、実行中にも効かせるか ", "", true},
		"番号を含む":       {"決定 15 の扱い", "", true},
		"前後の空白は除いて残す": {"  範囲  ", "範囲", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			q := parseOne(t, goodQuestion(func(m map[string]any) { m["title"] = tc.title }))
			if q.Title != tc.want || (q.OwnerText != nil) != tc.ownerKept {
				t.Fatalf("question = %+v", q)
			}
		})
	}
	t.Run("読む文だけの不備では題名は残る", func(t *testing.T) {
		t.Parallel()
		q := parseOne(t, goodQuestion(func(m map[string]any) { ot(m)["now"] = "my_value です" }))
		if q.Title == "" || q.OwnerText != nil || !strings.Contains(q.OwnerTextUnusedReason, "下線") {
			t.Fatalf("question = %+v", q)
		}
	})
}

func TestSpecTextFlaw_FiveForms(t *testing.T) {
	t.Parallel()
	found := []string{
		"決定 15", "決定15", "決定　3 を変える", "AC-12", "AC-3f903706", "(AC-9)", "browse.go", "agent.json", "x.js", "a.tsx", "a.ts", "a.yaml", "a.yml", "Node.js",
		"foo.test.ts", "spec_question", "a_b", "holdOptions()", "f()",
	}
	notFound := []string{
		"決定を変える", "決定した 3 件", "AC 電源", "MAC-10", "Markdown", "GitHub", "3.5 倍", "a.mdx", "spec", "下書き（3 件）", "案 (A)", "ふつうの English word",
		"a.jsx", "a.goo", "ファイル名（拡張子なし）", "決定。15", "AC-", "()",
	}
	for _, s := range found {
		if specTextFlaw(s) == "" {
			t.Errorf("%q を見つけない", s)
		}
	}
	for _, s := range notFound {
		if f := specTextFlaw(s); f != "" {
			t.Errorf("%q を見つけた（%s）", s, f)
		}
	}
	// 既存の svTextFlaw が見つけるものは、そのまま見つける。
	for _, s := range []string{"C-12 のこと", "https://example.com", "`code`", "src/a/b.go"} {
		if specTextFlaw(s) == "" {
			t.Errorf("%q を見つけない", s)
		}
	}
}

// ほかの「あなた待ち」の説明の検査（svTextFlaw）は、足した形では変わらない。
func TestSvTextFlaw_UnchangedByDraftForms(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"決定 15", "AC-12", "browse.go", "spec_question", "holdOptions()"} {
		if f := svTextFlaw(s, nil); f != "" {
			t.Errorf("svTextFlaw(%q) = %q", s, f)
		}
	}
}

func TestParseSpecQuestions_OwnerTextAndFlawsForAllFiveForms(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"決定 15 を変える", "AC-3f903706", "browse.go", "spec_question", "holdOptions()"} {
		q := parseOne(t, goodQuestion(func(m map[string]any) { otOpt(m, 0)["effect"] = s }))
		if q.OwnerText != nil || q.OwnerTextUnusedReason == "" {
			t.Errorf("%q: %+v", s, q)
		}
		q = parseOne(t, goodQuestion(func(m map[string]any) { m["title"] = s }))
		if q.Title != "" || q.OwnerText == nil {
			t.Errorf("title %q: %+v", s, q)
		}
	}
	for _, s := range []string{"全角（かっこ）と Markdown と GitHub", "案 (A) を選ぶ", "Node 以外"} {
		q := parseOne(t, goodQuestion(func(m map[string]any) { ot(m)["why"] = s; m["title"] = s }))
		if q.OwnerText == nil || q.Title != s {
			t.Errorf("%q: %+v", s, q)
		}
	}
}

// 変更の前の形の記録（題名も読む文も無い）は読め、読むだけでは書き換わらない（新しい項目は出ない）。
func TestSpecDraftQuestion_OldRecordRoundTripsUnchanged(t *testing.T) {
	t.Parallel()
	const old = `[{"question":"q","options":[{"label":"a"},{"label":"b"}],"recommended":1,"reason":"r"}]`
	var qs []SpecDraftQuestion
	if err := json.Unmarshal([]byte(old), &qs); err != nil || len(qs) != 1 {
		t.Fatalf("err = %v", err)
	}
	if qs[0].Title != "" || qs[0].OwnerText != nil || qs[0].OwnerTextUnusedReason != "" {
		t.Fatalf("question = %+v", qs[0])
	}
	b, err := json.Marshal(qs)
	if err != nil || string(b) != old {
		t.Fatalf("re-marshal = %s err = %v", b, err)
	}
}

// 題名・読む文が下書きづくりの終わりの処理を通って記録に残り、不備があっても失敗にならず保留ができ、AI の呼び出しは増えない。
func TestFinishSpecDraft_OwnerTextIsRecordedAndFlawsCostNothing(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, questions string) (*ChallengeDetail, int) {
		f := sfStart(t, SpecDraft{})
		before := len(f.client.starts) + len(f.client.resumes) + f.j3Calls()
		d := f.finish(t, sfOut(ContractStateSucceeded, questions))
		if d.Status != StatusAwaitingHuman || d.SpecDraft.HoldReason == nil || *d.SpecDraft.HoldReason != SpecDraftHoldQuestion || f.openRuns(t) != 0 {
			t.Fatalf("status = %s spec_draft = %+v", d.Status, d.SpecDraft)
		}
		return d, len(f.client.starts) + len(f.client.resumes) + f.j3Calls() - before
	}
	good, goodCalls := run(t, flowFactsQuestions)
	q := good.SpecDraft.Questions[0]
	if q.Title != "取り消しの効く範囲" || q.OwnerText == nil || len(q.OwnerText.Options) != 2 || q.OwnerTextUnusedReason != "" {
		t.Fatalf("question = %+v", q)
	}
	bad, badCalls := run(t, goodQuestion(func(m map[string]any) { ot(m)["why"] = "browse.go を読む" }))
	bq := bad.SpecDraft.Questions[0]
	if bq.OwnerText != nil || bq.OwnerTextUnusedReason == "" || bq.Title == "" || len(bq.Options) != 2 {
		t.Fatalf("question = %+v", bq)
	}
	if goodCalls != badCalls {
		t.Fatalf("AI の呼び出しが増えた: good %d bad %d", goodCalls, badCalls)
	}
}

// 答えの記録に題名が写る（題名の無い問いは空）。
func TestSpecDraftAnswers_CarryTheTitle(t *testing.T) {
	t.Parallel()
	d := SpecDraft{Attempts: 1, Questions: []SpecDraftQuestion{
		{Question: "q1", Title: "題名1", Options: []SpecDraftOption{{Label: "a"}, {Label: "b"}}, Recommended: 1, Reason: "r"},
		{Question: "q2", Options: []SpecDraftOption{{Label: "a"}, {Label: "b"}}, Recommended: 2, Reason: "r"},
	}}
	answers, _, err := ownerSpecDraftAnswers(&d, nil)
	if err != nil {
		t.Fatal(err)
	}
	if answers[0].Title != "題名1" || answers[1].Title != "" {
		t.Fatalf("answers = %+v", answers)
	}
}

// AI（スーパーバイザー）が答えた分の答えの記録にも、題名が写る（題名の無い問いは空）。
func TestSpecSupervise_AnswersCarryTheTitle(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	titled := strings.Replace(sfQuestion("問いの一", []string{"a", "b"}, 2, "理由の一"), `"reason"`, `"title":"一つめの題名","reason"`, 1)
	f.client.last = sfOut(ContractStateSucceeded, sfList(titled, sfQuestion("問いの二", []string{"c", "d"}, 1, "理由の二")))
	f.poll(t)
	got := map[string]string{}
	for _, a := range f.detail(t, f.id).SpecDraft.Answers {
		if a.By == supervisorActorName {
			got[a.Question] = a.Title
		}
	}
	if len(got) == 0 || got["問いの一"] != "一つめの題名" || got["問いの二"] != "" {
		t.Fatalf("titles of supervisor answers = %v", got)
	}
}

// スーパーバイザーの手の値（内部の値）は、題名にも読む文にも書かせない。
func TestParseSpecQuestions_InternalValueRejected(t *testing.T) {
	t.Parallel()
	q := parseOne(t, goodQuestion(func(m map[string]any) { m["title"] = "retry の扱い"; ot(m)["now"] = "escalate します" }))
	if q.Title != "" || q.OwnerText != nil || !strings.Contains(q.OwnerTextUnusedReason, "内部の値") {
		t.Fatalf("question = %+v", q)
	}
}

// decision_change の項目が欠けた選択肢は、null と同じに扱わず読む文を使わない。
func TestParseSpecQuestions_DecisionChangeMissing(t *testing.T) {
	t.Parallel()
	q := parseOne(t, goodQuestion(func(m map[string]any) { delete(otOpt(m, 1), "decision_change") }))
	if q.OwnerText != nil || !strings.Contains(q.OwnerTextUnusedReason, "決定の変わり方") {
		t.Fatalf("question = %+v", q)
	}
}

// 選んだ選択肢の読む文の短い名前と結果は、答えの記録に写る。
func TestSpecDraftQuestionOwnerChoice(t *testing.T) {
	t.Parallel()
	q := parseOne(t, goodQuestion(nil))
	if n, e := q.ownerChoice(2); n != "待ちだけ" || e != "待ちだけ止まる" {
		t.Fatalf("got %q %q", n, e)
	}
	if n, e := q.ownerChoice(3); n != "" || e != "" {
		t.Fatalf("out of range: %q %q", n, e)
	}
}
