package core

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func wantSourceTitle(t *testing.T, s *Store, want string) UnansweredHold {
	t.Helper()
	hs, err := s.ListUnansweredHolds(context.Background())
	if err != nil || len(hs) != 1 || hs[0].QuestionTitle == nil {
		t.Fatalf("holds=%+v err=%v", hs, err)
	}
	if got := *hs[0].QuestionTitle; got != want {
		t.Errorf("title=%q want %q", got, want)
	}
	return hs[0]
}

func checkTitleSchema(t *testing.T, schema, output []byte) {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("schema.json", doc); err != nil {
		t.Fatal(err)
	}
	sc, err := c.Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(output))
	if err != nil {
		t.Fatal(err)
	}
	if err := sc.Validate(value); err != nil {
		t.Error(err)
	}
}

// AC-07ba04ca、AC-5c7b3fe5、AC-aac5c123、AC-664b517a、AC-6c361f5c、AC-277f5383
// AC-a9ae92c6、AC-ee88d06d、AC-c6bd5417、AC-f4ed2c90、AC-9f8dc284、AC-e9c92c04
// AC-88fc64f2、AC-9a6675ef、AC-2bfa3bb6、AC-018d4723、AC-72bc02d4、AC-af1128a1
// AC-3ae2fe5f、AC-2ddcf132、AC-1d4975d3、AC-c2ef0367、AC-d6e1b176、AC-13cfb8cd
// AC-ab5bd0b8、AC-01f5840c、AC-745fd9ea、AC-22269d8a、AC-da5818f0、AC-1809eefe
// AC-78e8e265、AC-46b140a1、AC-a5559807、AC-cc9e121b、AC-131925c7、AC-87c5875c
func TestQuestionTitleSources(t *testing.T) {
	for _, src := range []struct {
		name, title, fallback string
		schema                []byte
	}{
		{"J1", "この課題は経理の担当か", "この課題を担当するか", j1OutputSchema()},
		{"J2", "どちらの画面を先に直すか", "どの方針で計画を立てるか", j2LenientOutputSchema()},
		{"ask", "移行試験を追加するか", "タスクを追加するか", j2ExpandOutputSchema()},
		{"J5", "実機の結果を合格とするか", "完了条件を満たしたと判断してよいか", j5OutputSchema()},
		{"report", "履歴を保存するか", "委譲先の問いにどう答えるか", delegationReportSchema(nil)},
		{"contract", "作業を再開するか", "委譲先の問いにどう答えるか", nil},
	} {
		t.Run(src.name, func(t *testing.T) {
			saved := map[string]UnansweredHold{}
			cases := map[string]any{"valid": " " + src.title + " ", "missing": nil, "null": nil, "empty": "", "space": "　 ", "newline": "表示を\n続けるか", "long": strings.Repeat("あ", 61), "copy": "　表示時間を決めてください　", "number": 123, "array": []string{"案"}, "collision": nil}
			if src.name == "contract" {
				cases["beforeGuide"] = "　作業を再開するか　"
			}
			for name, title := range cases {
				t.Run(name, func(t *testing.T) {
					body, want := "表示時間を決めてください", src.fallback
					if name == "valid" {
						want = src.title
					}
					if name == "collision" {
						body = " " + src.fallback + " "
						want = "課題の進め方を決める"
						if src.name == "J5" || src.name == "report" || src.name == "contract" {
							want = "タスクの進め方を決める"
						}
					}
					if name == "beforeGuide" {
						body = "作業を再開するか"
					}
					m := map[string]any{"question": body, "verdict": "uncertain"}
					if src.name == "J1" || src.name == "J5" {
						m["reason"] = "r"
					}
					labels := []string{"保存する", "保存しない"}
					switch src.name {
					case "ask":
						m["verdict"] = "ask"
						m["options"] = labels
					case "report":
						m = map[string]any{"kind": "minor", "text": body, "options": labels, "recommendation": "保存する"}
					}
					if name != "missing" && name != "collision" {
						m["question_title"] = title
					}
					b, err := json.Marshal(m)
					if err != nil {
						t.Fatal(err)
					}
					if src.name == "report" {
						b = reportJSON(func(r map[string]any) { r["outcome"] = "questions"; r["questions"] = []any{m}; r["branch"] = "feat/x" })
					}
					if src.schema != nil {
						checkTitleSchema(t, src.schema, b)
					}
					var s *Store
					inv := succeededInvoker(b)
					calls := 0
					inv.onInvoke = func(JudgmentLaunchInput) { calls++ }
					switch src.name {
					case "J1":
						s = newStoreForTest(t)
						id := newUnclassified(t, s)
						decl := newAgentDeclForJ1Test(t, s, "pos")
						decl.Supervisor = false
						_, err = s.ClassifyAutoJ1(context.Background(), J1AutoInput{ChallengeID: &id, AgentDecl: decl, Invoker: inv, CycleID: beginJ1Cycle(t, s, 300)})
					case "J2":
						f := newJ2Fixture(t)
						f.agent.Supervisor = false
						s = f.s
						ch := f.newClassified(t, "unsure", "P1")
						f.bind(t, ch, 7, simpleThread("b", "c1"))
						_, err = f.run(t, inv, idPtr(ch.ID))
					case "ask":
						f := expandDoneFixture(t)
						f.agent.Supervisor = false
						s = f.s
						r := &expandRecorder{out: b}
						f.expand(t, r)
						calls = r.count()
					case "J5":
						f := newJ5Fixture(t, "impl")
						f.agent.Supervisor = false
						s = f.s
						f.delegateToVerifying(t, "C-1")
						f.j5.result = j5Out("uncertain", nil, body)
						f.j5.result.StructuredOutput = b
						_, err = f.verify(t, nil)
						calls = len(f.j5Inputs)
					case "report":
						f := newResumeFixture(t)
						f.agent.Supervisor = false
						s = f.s
						id := f.newInProgress(t, "t", "P1", planSpec(nil))
						f.deleg.result = questionsOut("feat/x")
						f.deleg.result.StructuredOutput = b
						f.runDelegation(t, id)
						calls = len(f.deleg.launched())
					case "contract":
						f := newContractFixture(t)
						f.agent.Supervisor = false
						s = f.s
						a := &ContractRequestedAction{Kind: "answer", Decider: "parent"}
						a.Text = body
						a.Options = labels
						a.QuestionTitle, _ = title.(string)
						f.client.startOut = waitingOut(a, nil)
						_, err = f.start(t)
					}
					if err != nil {
						t.Fatal(err)
					}
					if src.name != "contract" && calls != 1 {
						t.Errorf("calls=%d", calls)
					}
					h := wantSourceTitle(t, s, want)
					saved[name] = h
					if !strings.Contains(h.Question, strings.TrimSpace(body)) {
						t.Errorf("body=%q", h.Question)
					}
					if src.name == "ask" || src.name == "report" || src.name == "contract" {
						if len(h.Options) != 2 || h.Options[0].Label != labels[0] || h.Options[1].Label != labels[1] {
							t.Errorf("options=%+v", h.Options)
						}
					}
				})
			}
			for _, name := range []string{"number", "array"} {
				got, want := saved[name], saved["missing"]
				if got.Question != want.Question || !slices.Equal(got.Options, want.Options) {
					t.Errorf("%s: body/options differ from missing title: %q %+v vs %q %+v", name, got.Question, got.Options, want.Question, want.Options)
				}
			}
		})
	}
}

// AC-60f73fd6、AC-a1f29859、AC-0be2de74、AC-7bd346ff、AC-50eb434b、AC-55b39fd5
// AC-057bdf9f、AC-4c5f5072、AC-0e714b08、AC-7ff6761e、AC-e8c650a7
func TestReportQuestionTitleCount(t *testing.T) {
	type reportCase struct {
		first, second any
		count         int
		want          string
	}
	cases := []reportCase{
		{"履歴を保存するか", nil, 3, "履歴を保存するか（ほか2問）"},
		{strings.Repeat("あ", 54), nil, 2, strings.Repeat("あ", 54) + "（ほか1問）"},
		{123, "後続", 2, "委譲先の問いにどう答えるか（ほか1問）"},
		{nil, "後続", 2, "委譲先の問いにどう答えるか（ほか1問）"},
		{[]string{"案"}, "後続", 2, "委譲先の問いにどう答えるか（ほか1問）"},
		{"　 ", "後続", 2, "委譲先の問いにどう答えるか（ほか1問）"},
		{"表示を\n続けるか", "後続", 2, "委譲先の問いにどう答えるか（ほか1問）"},
		{"　表示時間を決めてください　", "後続", 2, "委譲先の問いにどう答えるか（ほか1問）"},
		{strings.Repeat("あ", 61), "後続", 2, "委譲先の問いにどう答えるか（ほか1問）"},
		{"表示時間を決めるか", 123, 2, "表示時間を決めるか（ほか1問）"},
		{"表示時間を決めるか", []string{"案"}, 2, "表示時間を決めるか（ほか1問）"},
	}
	for n := 55; n <= 60; n++ {
		cases = append(cases, reportCase{strings.Repeat("あ", n), nil, 2, "委譲先の問いにどう答えるか（ほか1問）"})
	}
	for _, tc := range cases {
		f := newResumeFixture(t)
		f.agent.Supervisor = false
		id := f.newInProgress(t, "t", "P1", planSpec(nil))
		f.deleg.result = questionsOut("feat/x")
		f.deleg.result.StructuredOutput = reportJSON(func(m map[string]any) {
			m["outcome"] = "questions"
			m["summary"] = "表示と保存の判断が必要"
			m["branch"] = "feat/x"
			m["questions"] = []any{
				map[string]any{"kind": "scope", "text": "表示時間を決めてください", "question_title": tc.first, "options": []string{"数秒表示する", "表示しない"}, "recommendation": "数秒表示する。すぐ気付けるため"},
				map[string]any{"kind": "minor", "text": "履歴の扱いを決めてください", "question_title": tc.second, "options": []string{"履歴を残す", "破棄する"}, "recommendation": "履歴を残す。翌日も確認できるため"},
				map[string]any{"kind": "minor", "text": "追加", "options": []string{}, "recommendation": nil},
			}[:tc.count]
			if tc.first == nil {
				delete(m["questions"].([]any)[0].(map[string]any), "question_title")
			}
		})
		f.runDelegation(t, id)
		h := wantSourceTitle(t, f.s, tc.want)
		if len(h.Options) != 0 {
			t.Fatal(h.Options)
		}
		rest := h.Question
		for _, part := range []string{"表示と保存の判断が必要", "1. [scope] 表示時間を決めてください", "数秒表示する / 表示しない", "数秒表示する。すぐ気付けるため", "2. [minor] 履歴の扱いを決めてください", "履歴を残す / 破棄する", "履歴を残す。翌日も確認できるため"} {
			var found bool
			_, rest, found = strings.Cut(rest, part)
			if !found || strings.Count(h.Question, part) != 1 {
				t.Fatal(h.Question)
			}
		}
	}
}

// AC-a3e66784、AC-19d8cc4a、AC-3223c2d0
func TestQuestionTitlePreservesRequiredFields(t *testing.T) {
	b := []byte(`{"verdict":"uncertain","reason":"r","question_title":123}`)
	_, j1 := validateJ1Output(b)
	_, j2 := validateJ2Output(b, j2ValidationContext{})
	_, j5 := validateJ5Output(b)
	_, ask := validateJ2ExpandOutput([]byte(`{"verdict":"ask","question_title":123}`), j2ExpandValidationContext{})
	if j1 || j2 || j5 || ask {
		t.Fatal("accepted missing question")
	}
	for _, key := range []string{"extra", "kind", "text", "options", "recommendation"} {
		b := reportJSON(func(m map[string]any) {
			q := map[string]any{"kind": "minor", "text": "本文", "options": []string{}, "recommendation": nil, "question_title": "判断"}
			if key == "extra" {
				q[key] = true
			} else {
				delete(q, key)
			}
			m["outcome"] = "questions"
			m["questions"] = []any{q}
		})
		if _, ok := validateDelegationReport(b, nil); ok {
			t.Error(key)
		}
	}
}

// AC-8f0d5bf2、AC-603a46bf、AC-20108c85
func TestQuestionTitleSupervisor(t *testing.T) {
	t.Run("J5", func(t *testing.T) {
		f := newJ5Fixture(t, "impl")
		f.delegateToVerifying(t, "C-1")
		f.j5.result = j5Out("uncertain", nil, "実機を確認したい")
		f.j5.result.StructuredOutput = []byte(`{"verdict":"uncertain","reason":"確認","question":"実機を確認したい","question_title":"実機の結果を合格とするか"}`)
		if _, err := f.verify(t, nil); err != nil {
			t.Fatal(err)
		}
		wantLastHoldStop(t, f.s, "verify_uncertain/pending")
		before := wantSourceTitle(t, f.s, "実機の結果を合格とするか")
		_, err := f.s.superviseStage(t.Context(), CycleRunInput{AgentDecl: f.pinned(), Invoker: &fakeJudgmentInvoker{result: svResult(nil)}}, f.cycle(t, 300), nil)
		if err != nil {
			t.Fatal(err)
		}
		wantLastHoldStop(t, f.s, "verify_uncertain/escalated")
		after := wantSourceTitle(t, f.s, "実機の結果を合格とするか")
		if after.HoldID != before.HoldID {
			t.Fatal(after)
		}
	})
	t.Run("report", func(t *testing.T) {
		f := childReportFixture(t)
		id := f.newInProgress(t, "t", "P1", planSpec(nil))
		f.deleg.result = minorQuestionsOut()
		f.deleg.result.StructuredOutput = reportJSON(func(m map[string]any) {
			m["outcome"] = "questions"
			m["branch"] = "feat/x"
			m["questions"] = []any{map[string]any{"kind": "minor", "text": "履歴の扱い", "options": []string{"保存する", "保存しない"}, "recommendation": "保存する", "question_title": "履歴を保存するか"}}
		})
		f.runWithSV(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}, id)
		wantSourceTitle(t, f.s, "履歴を保存するか")
		if got := f.queryString(t, "SELECT supervisor_findings FROM hold"); got != "FINDINGS-MARKER" {
			t.Fatal(got)
		}
	})
}

// AC-9e504d7b、AC-1317cfd8、AC-72a318db、AC-433f26ae
func TestGateQuestionTitleStored(t *testing.T) {
	for _, a := range []*ContractRequestedAction{
		{Kind: "answer", Decider: "parent", Text: "品質検査が失敗した", Options: []string{"fix", "rerun", "abort"}, QuestionTitle: "品質検査の失敗を直すか、再実行するか"},
		{Kind: "answer", Decider: "parent", Text: "独自の検査", Options: []string{"a", "b"}, QuestionTitle: "独自検査を続けるか"},
		{Kind: "approve", Decider: "human", ResolvableBy: "terminal", Text: "レビューの判断", Options: []string{"respond", "abort"}, QuestionTitle: "レビューへの対応をどう進めるか"},
		{Kind: "answer", Decider: "parent", Text: "処理が中断した", Options: []string{"rerun", "abort"}, QuestionTitle: "中断した処理を再実行するか"},
	} {
		f := newContractFixture(t)
		f.agent.Supervisor = false
		f.client.startOut = waitingOut(a, nil)
		if rep, err := f.start(t); err != nil || !rep.Held {
			t.Fatal(rep, err)
		}
		h := wantSourceTitle(t, f.s, a.QuestionTitle)
		if len(h.Options) != len(a.Options) {
			t.Fatal(h.Options)
		}
		for i, o := range h.Options {
			if o.Label != a.Options[i] {
				t.Fatal(h.Options)
			}
		}
	}
}

// AC-ee7ff911
func TestTaskQuestionTitleWithoutKind(t *testing.T) {
	f := newMultiFixture(t, 2)
	id := f.newMulti(t, "進め方", "P1", true, multiTask{key: "a"}, multiTask{key: "b"}, multiTask{key: "c"}, multiTask{key: "d"}, multiTask{key: "e"}, multiTask{key: "f"}, multiTask{key: "g"})
	task := mustTaskInt(f.taskID(t, id, "g"))
	_, err := f.s.transition(t.Context(), ChannelCLI, id, OpHold, func(ctx context.Context, tc *transitionCtx) error {
		_, err := insertHoldWithOptions(ctx, tc, "作業の進め方を相談したい", HoldKindHuman, tc.current.Status, &task, HoldOptionsInput{})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	h := wantSourceTitle(t, f.s, "このタスクをどう進めるか")
	if h.TaskID == nil || *h.TaskID != "T-7" {
		t.Fatal(h)
	}
}
