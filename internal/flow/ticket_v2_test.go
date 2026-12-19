package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// 組み込みの ticket-v2（重い実装の Claude 版）を、偽の claude の応答で確かめる。
// 呼び出しの順は、分析・（設計）・実装・（E2E）・レビュー・コミット。応答は呼び出しの番号で並べる。

const v2Branch = "feature/issue-42-add-widget"

func analyzeV2(designNeeded, e2eTarget string) string {
	return claudeStructured(map[string]any{"outcome": "ok", "e2e_target": e2eTarget, "e2e_reason": "r", "design_needed": designNeeded,
		"design_reason": "r", "branch": v2Branch, "critical_design": ""}, 0.3)
}

func designOKV2(design string) string {
	return claudeStructured(map[string]any{"outcome": "ok", "design": design, "deviation_report": ""}, 0.5)
}

func criteriaV2() []map[string]any {
	return []map[string]any{
		{"criterion": "widget が足される", "method": "test", "tests": []string{"widget_test.go:TestWidget"}, "reason": ""},
		{"criterion": "用語集に widget が載る", "method": "manual", "tests": []string{}, "reason": "文書の中身を述べる基準（docs/glossary.md:3）"},
	}
}

func implementResultV2(criteria any) map[string]any {
	return map[string]any{"outcome": "pass", "pr_title": "feat: add the widget", "summary": "Adds the widget.",
		"behaviors": []map[string]string{{"kind": "test", "name": "TestWidget", "guarantees": "widget が足される"}}, "criteria_tests": criteria,
		"tests_run": []map[string]string{{"command": "go test ./...", "result": "pass"}}, "unverified": []string{}, "cross_repo_attestation": "", "deviation_report": ""}
}

func implementOKV2() string { return claudeStructured(implementResultV2(criteriaV2()), 2.0) }

func e2ePassV2() string {
	return claudeStructured(map[string]any{"outcome": "pass", "failure_summary": "", "scenarios": []string{"s1"}, "traceability": "| c | s1 |"}, 0.5)
}

// newV2Fixture は応答を 1 番から並べ直す（残りの応答は消す。想定より多く呼ばれると、応答が無くて失敗する）。
func newV2Fixture(t *testing.T, responses ...string) *fixture {
	t.Helper()
	f := newFixture(t, "5.3.0")
	// ticket-v2 の CI 待ち（pr-ci-wait）は、偽の gh の gh pr checks を読む。チェックはすべて成功。
	f.ghFile("checks", ciPass)
	for n := 1; n <= 10 || n <= len(responses); n++ {
		if n <= len(responses) {
			f.respond(n, responses[n-1])
		} else {
			_ = os.Remove(filepath.Join(f.fdir, "responses", fmt.Sprint(n)))
		}
	}
	return f
}

func (f *fixture) startV2(extra ...string) string { return f.startV2Named("impl-heavy", extra...) }

// startV2Named は name（ticket-v2 の写しの名前でもよい）で始める。
func (f *fixture) startV2Named(name string, extra ...string) string {
	f.t.Helper()
	env, out, errb := f.env()
	code := Start(env, StartOptions{Name: name, Inputs: append([]string{"issue=42"}, extra...), PermissionMode: "auto", DelegatedRun: "R-start"})
	d := decodeDoc(f.t, out.String())
	if code != ExitOK || d.RunID == nil || *d.RunID == "" {
		f.t.Fatalf("start exit %d\n%s", code, errb.String())
	}
	return *d.RunID
}

func (f *fixture) calls() int {
	b, _ := os.ReadFile(filepath.Join(f.fdir, "count"))
	var n int
	_, _ = fmt.Sscan(strings.TrimSpace(string(b)), &n)
	return n
}

func mustContainAll(t *testing.T, joined string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(joined, w) {
			t.Errorf("transitions lack %q: %s", w, joined)
		}
	}
}

// AC-bf252863・AC-40c4ceca・AC-f40a06ce: 組み込みの ticket-v2 は flow check を通り、description は印を持たない。
// ほかの組み込みの定義も、この変更の後に flow check を通る。
func TestTicketV2BuiltinPassesCheck(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	env, out, errb := f.env()
	if code := Check(env, CheckOptions{Names: []string{"impl-heavy"}, JSON: true}); code != ExitOK {
		t.Fatalf("check ticket-v2 exit %d\n%s\n%s", code, out, errb)
	}
	var doc checkDoc
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Definitions) != 1 || !doc.Definitions[0].OK || doc.Definitions[0].Source != runstate.DefinitionBuiltin {
		t.Fatalf("ticket-v2 is not a passing builtin: %+v", doc.Definitions)
	}
	names := embeddedNames()
	if !slices.Contains(names, "impl-heavy") {
		t.Fatalf("ticket-v2 is not among the builtin names %v", names)
	}
	for _, name := range names {
		env, out, errb = f.env()
		if code := Check(env, CheckOptions{Names: []string{name}}); code != ExitOK {
			t.Errorf("check %s exit %d\n%s\n%s", name, code, out, errb)
		}
	}
}

// AC-f3e6de61: 重い実装の両方の版の定義の description に「開発中」の語が無い。
func TestImplHeavyDescriptionsHaveNoInDevelopmentMark(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	for _, name := range []string{"impl-heavy", "impl-heavy-codex"} {
		env, out, errb := f.env()
		if code := Check(env, CheckOptions{Names: []string{name}, JSON: true}); code != ExitOK {
			t.Fatalf("check %s exit %d\n%s\n%s", name, code, out, errb)
		}
		var doc checkDoc
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Definitions) != 1 || doc.Definitions[0].Description == "" {
			t.Fatalf("%s: unexpected definitions %+v", name, doc.Definitions)
		}
		if strings.Contains(doc.Definitions[0].Description, "開発中") {
			t.Errorf("%s: description %q still carries the 開発中 mark", name, doc.Definitions[0].Description)
		}
	}
}

// AC-5fc57200・AC-d71fd682: implement と e2e は ticket-v2 の指示文を指す。implement・fix・self-review-fix は agent を書かず、
// model・effort・pin_effort で起動する。design だけが read_only。
func TestTicketV2DefinitionShape(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	env, _, _ := f.env()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	d, err := resolveDefinition(f.ws, "impl-heavy", layout.WorkflowDir, filepath.Join(f.plugin, "scripts"), t.TempDir())
	if err != nil || !d.ok() {
		t.Fatalf("definition %v, %v", d, err)
	}
	defer d.cleanup()
	for step, prompt := range map[string]string{"implement": "prompts/ticket-v2-implement.md", "e2e": "prompts/ticket-v2-e2e.md", "analyze": "prompts/ticket-v2-analyze.md",
		"design": "prompts/ticket-v2-design.md", "self-review": "prompts/ticket-v2-self-review.md", "fix": "prompts/ticket-v2-fix.md", "self-review-fix": "prompts/ticket-v2-self-review-fix.md"} {
		if got := d.WF.Step(step).Prompt; got != prompt {
			t.Errorf("%s prompt = %q, want %q", step, got, prompt)
		}
	}
	for _, step := range []string{"implement", "fix", "self-review-fix"} {
		s := d.WF.Step(step)
		if s.Agent != "" || s.Model != "implementer" || s.Effort != "implementer" || !s.PinEffort || s.ReadOnly {
			t.Errorf("%s: agent %q model %q effort %q pin_effort %v read_only %v", step, s.Agent, s.Model, s.Effort, s.PinEffort, s.ReadOnly)
		}
	}
	for _, s := range d.WF.Steps {
		if s.ReadOnly != (s.ID == "design") {
			t.Errorf("%s: read_only = %v", s.ID, s.ReadOnly)
		}
	}
}

// AC-ab6b7534・AC-47112e08・AC-cbb581ba・AC-27e1634b・AC-9f397920・AC-52e7738b・AC-e0364aaa・AC-434bf04f:
// design_needed が yes なら design を実行してから implement へ進み、design の note は空文字・implement の design は設計の本文。design が ok なら人の判断を待たない。
// implement の pass は e2e_target が no なら self-review へ進み、self-review の入力に implement の criteria_tests が渡る。直すべき指摘なしなら
// commit → sync → quality → publish → ci → linux-ci → review の順に進み、レビュー待ちで止まる。PR の本文には「受入基準と試験の対応」の節が「振る舞いの一覧」の前にできる。
// implement・fix・self-review-fix の起動に --agent は無く、model は sonnet・effort は high。
func TestTicketV2DesignYesRunsDesignThenImplementToReview(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("yes", "no"), designOKV2("## 設計\n関数 A を足す"), implementOKV2(), claudeStructured(reviewResult("clean"), 0.5), commitOK())
	id := f.startV2()
	w := waitEnd(f, id)
	if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "review" {
		t.Fatalf("state %s (%s), want waiting at review", w.State, w.Summary)
	}
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "design-route:yes→design", "design:ok→implement", "implement:pass→e2e-route", "e2e-route:no→self-review",
		"self-review:clean→commit", "commit:committed→check-where", "check-route:local→quality", "quality:pass→publish", "publish:opened→ci-decide", "ci:green→ci-head", "linux-ci:not_needed→review")
	if got := l.transitions["sync"]; got != "current→check-route" && got != "synced→check-route" {
		t.Errorf("sync: %s", got)
	}
	for _, s := range []string{"e2e", "self-review-fix"} {
		if slices.Contains(l.started, s) {
			t.Errorf("%s was started: %v", s, l.started)
		}
	}
	if i, j := slices.Index(l.started, "design"), slices.Index(l.started, "implement"); i < 0 || j < 0 || i > j {
		t.Errorf("design must run before implement: %v", l.started)
	}
	if n := f.calls(); n != 5 {
		t.Errorf("claude was started %d times, want 5 (analyze, design, implement, self-review, commit)", n)
	}
	if got := f.callStdin(2); !strings.Contains(got, `"note": ""`) {
		t.Errorf("the first design call was not given an empty note:\n%s", got)
	}
	if got := f.callStdin(3); !strings.Contains(got, "関数 A を足す") || !strings.Contains(got, `"design"`) {
		t.Errorf("implement was not given the design:\n%s", got)
	}
	if got := f.callStdin(3); !strings.Contains(got, `"e2e_target": "no"`) {
		t.Errorf("implement was not given e2e_target:\n%s", got)
	}
	// AC-e0364aaa: レビューのステップの入力に implement の criteria_tests が渡る。
	if got := f.callStdin(4); !strings.Contains(got, `"criteria_tests"`) || !strings.Contains(got, "widget が足される") || !strings.Contains(got, "文書の中身を述べる基準") {
		t.Errorf("self-review was not given the criteria_tests:\n%s", got)
	}
	// 実装・直すステップは --agent を渡さず、model sonnet・effort high で起動する。
	for _, n := range []int{3} {
		argv := f.claudeArgv(n)
		if slices.Contains(argv, "--agent") || !hasPair(argv, "--model", "sonnet") || !hasPair(argv, "--effort", "high") {
			t.Errorf("Claude call %d: argv %v, want no --agent, --model sonnet and --effort high", n, argv)
		}
		if got := f.claudeEffortEnv(n); got != "high" {
			t.Errorf("Claude call %d: CLAUDE_CODE_EFFORT_LEVEL = %q, want high", n, got)
		}
	}
	// AC-434bf04f: PR の本文の「受入基準と試験の対応」の節は「振る舞いの一覧」の前にあり、1 基準 1 行。
	body := f.prBody()
	i, j := strings.Index(body, "受入基準と試験の対応"), strings.Index(body, "振る舞いの一覧")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("the PR body lacks the criteria section before the behaviors section:\n%s", body)
	}
	for _, want := range []string{"widget が足される", "widget_test.go:TestWidget", "人が確かめる", "文書の中身を述べる基準"} {
		if !strings.Contains(body, want) {
			t.Errorf("the PR body lacks %q:\n%s", want, body)
		}
	}
}

// AC-63473aba: design_needed が no なら design を実行せずに implement へ進み、implement の design の入力は空文字になる。
func TestTicketV2DesignNoSkipsDesign(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), claudeStructured(reviewResult("clean"), 0.5), commitOK())
	id := f.startV2()
	w := waitEnd(f, id)
	if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "review" {
		t.Fatalf("state %s (%s), want waiting at review", w.State, w.Summary)
	}
	l := f.lightEvents(id)
	if got := l.transitions["design-route"]; got != "no→implement" {
		t.Errorf("design-route: %s", got)
	}
	if slices.Contains(l.started, "design") {
		t.Errorf("design was started: %v", l.started)
	}
	if got := f.callStdin(2); !strings.Contains(got, `"design": ""`) {
		t.Errorf("implement was not given an empty design:\n%s", got)
	}
}

// AC-8beec7f3・AC-33a73983・AC-674ab4f9: design が deviation を返すと設計用の人の判断待ち（design-decision）で止まる。
// 添え書きを付けて follow-decision で続けると design をやり直し、その note は渡した添え書きと同じ。abort は失敗で終わる。
func TestTicketV2DesignDeviationWaitsAndFollowsOrAborts(t *testing.T) {
	t.Parallel()
	deviation := claudeStructured(map[string]any{"outcome": "deviation", "design": "", "deviation_report": "認可の決定と食い違う"}, 0.5)
	waitDecision := func(f *fixture) string {
		id := f.startV2()
		w := waitEnd(f, id)
		if w.State != "waiting" || w.RequestedAction == nil || !strings.Contains(w.RequestedAction.Text, "認可の決定と食い違う") {
			t.Fatalf("state %s (%s) action %+v, want waiting with the deviation report", w.State, w.Summary, w.RequestedAction)
		}
		if st := f.load(id); st.Units[0].CurrentStep != "design-decision" {
			t.Fatalf("waiting at %s, want design-decision", st.Units[0].CurrentStep)
		}
		return id
	}
	t.Run("follow-decision", func(t *testing.T) {
		f := newV2Fixture(t, analyzeV2("yes", "no"), deviation, designOKV2("## 設計 B"), implementOKV2(), claudeStructured(reviewResult("clean"), 0.5), commitOK())
		id := waitDecision(f)
		env, _, errb := f.env()
		code, err := Approve(env, ApproveOptions{ID: id, Unit: "main", Input: "follow-decision", HasInput: true, Note: "案 B で進める", HasNote: true, Confirm: confirmAs("owner")})
		if err != nil || code != ExitOK {
			t.Fatalf("approve code %d err %v\n%s", code, err, errb)
		}
		w := waitEnd(f, id)
		if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "review" {
			t.Fatalf("state %s (%s), want waiting at review", w.State, w.Summary)
		}
		mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "design:deviation→design-decision", "design-decision:follow-decision→design", "design:ok→implement")
		if got := f.callStdin(3); !strings.Contains(got, `"note": "案 B で進める"`) {
			t.Errorf("the second design call was not given the note:\n%s", got)
		}
		if got := f.callStdin(4); !strings.Contains(got, "設計 B") {
			t.Errorf("implement was not given the redone design:\n%s", got)
		}
	})
	t.Run("abort", func(t *testing.T) {
		f := newV2Fixture(t, analyzeV2("yes", "no"), deviation)
		id := waitDecision(f)
		env, _, errb := f.env()
		code, err := Approve(env, ApproveOptions{ID: id, Unit: "main", Input: "abort", HasInput: true, Confirm: confirmAs("owner")})
		if err != nil || code != ExitOK {
			t.Fatalf("approve code %d err %v\n%s", code, err, errb)
		}
		w := waitEnd(f, id)
		if w.State != "failed" || !strings.Contains(w.Summary, "aborted_by_human") {
			raw, _ := json.Marshal(w)
			t.Fatalf("state %s, want failed with aborted_by_human: %s", w.State, raw)
		}
		if n := f.calls(); n != 2 {
			t.Errorf("claude was started %d times, want 2 (analyze, design)", n)
		}
	})
}

// AC-44a9be6f・AC-64af68e8: design のステップの終わりに作業ツリーにステップの始まりからの差分（変更・追跡していないファイル・ステージした変更）が
// あると、出力が ok でもステップは失敗になり implement へ進まない。差分が無ければ失敗にならない（上の試験が通る）。
func TestTicketV2DesignThatChangesTheWorktreeFails(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ script, path string }{
		"untracked": {"echo hi > design-notes.txt\n", "design-notes.txt"},
		"modified":  {"echo changed >> README.md\n", "README.md"},
		"staged":    {"echo staged > staged.txt\ngit add staged.txt\n", "staged.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newV2Fixture(t, analyzeV2("yes", "no"), designOKV2("## 設計"))
			writeFile(t, filepath.Join(f.fdir, "responses", "2.run"), tc.script, 0o644)
			id := f.startV2()
			w := waitEnd(f, id)
			if w.State != "failed" || !strings.Contains(w.Summary, "step_error") {
				t.Fatalf("state %s (%s), want failed with step_error", w.State, w.Summary)
			}
			// 失敗の理由は、変わったパスを含めて実行の記録に残る。
			if events, _ := os.ReadFile(filepath.Join(runsDir(f.ws), id, runstate.EventsFile)); !strings.Contains(string(events), tc.path) {
				t.Errorf("the run record does not name the changed path %s", tc.path)
			}
			l := f.lightEvents(id)
			if slices.Contains(l.started, "implement") || strings.Contains(strings.Join(l.all, " "), "design:ok") {
				t.Errorf("the run went past design: %v %v", l.started, l.all)
			}
			if n := f.calls(); n != 2 {
				t.Errorf("claude was started %d times, want 2 (analyze, design)", n)
			}
		})
	}
}

// AC-27e1634b・AC-7b721693: implement の pass は e2e_target が yes なら e2e へ進み、e2e の pass は self-review へ進む。
func TestTicketV2E2ETargetRoutesThroughE2E(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "yes"), implementOKV2(), e2ePassV2(), claudeStructured(reviewResult("clean"), 0.5), commitOK())
	id := f.startV2()
	w := waitEnd(f, id)
	if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "review" {
		t.Fatalf("state %s (%s), want waiting at review", w.State, w.Summary)
	}
	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "implement:pass→e2e-route", "e2e-route:yes→e2e", "e2e:pass→self-review", "self-review:clean→commit")
	if got := f.callStdin(3); !strings.Contains(got, "ticket-v2: E2E") {
		t.Errorf("the third call is not the ticket-v2 e2e step:\n%s", got)
	}
}

// AC-5cc101e7・AC-d18440dc: self-review が直すべき指摘ありを返すと self-review-fix へ進み、pass で self-review へ戻る。
// quality が失敗すると待ち（quality-failed）で止まり、fix を渡すと fix へ進む。fix の pass は commit へ直接進まず e2e-route から self-review を通る。
func TestTicketV2ReviewFindingsAndQualityFailGoBackThroughReview(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), claudeStructured(reviewResult("findings"), 0.5), fixPass(),
		claudeStructured(reviewResult("clean"), 0.5), commitOK(), fixPass(), claudeStructured(reviewResult("clean"), 0.5), commitOK())
	f.qualityFails(false)
	id := f.startV2()
	f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
	f.reviewWait(id)
	joined := strings.Join(f.lightEvents(id).all, " ")
	mustContainAll(t, joined, "self-review:findings→self-review-fix", "self-review-fix:pass→self-review", "self-review:clean→commit",
		"quality:fail→quality-failed", "quality-failed:fix→fix", "fix:pass→e2e-route", "e2e-route:no→self-review", "quality:pass→publish")
	if strings.Contains(joined, "fix:pass→commit") {
		t.Errorf("fix went to commit directly: %s", joined)
	}
	for _, n := range []int{4, 7} { // self-review-fix と fix は --agent なし・sonnet・high
		argv := f.claudeArgv(n)
		if slices.Contains(argv, "--agent") || !hasPair(argv, "--model", "sonnet") || !hasPair(argv, "--effort", "high") {
			t.Errorf("Claude call %d: argv %v, want no --agent, --model sonnet and --effort high", n, argv)
		}
	}
}

// AC-cac9af07・AC-c67af855・AC-07800837・AC-6612b40c・AC-d80f566c: implement の criteria_tests の method は test・e2e・manual のどれかで、
// test は tests が 1 件以上、manual は reason が空でないこと、全体は 1 要素以上であること。合わない出力はステップの失敗になり、e2e で tests が空の要素は失敗にならない。
func TestTicketV2CriteriaTestsOutputType(t *testing.T) {
	t.Parallel()
	row := func(method string, tests []string, reason string) map[string]any {
		return map[string]any{"criterion": "c", "method": method, "tests": tests, "reason": reason}
	}
	for _, tc := range []struct {
		name     string
		criteria any
		valid    bool
	}{
		{"method が test・e2e・manual 以外", []any{row("unit", []string{"a_test.go:T"}, "")}, false},
		{"test なのに tests が空", []any{row("test", []string{}, "")}, false},
		{"e2e で tests が空", []any{row("e2e", []string{}, "")}, true},
		{"manual なのに reason が空", []any{row("manual", []string{}, "")}, false},
		{"criteria_tests が空の配列", []any{}, false},
		{"manual で reason があり tests が空", []any{row("manual", []string{}, "文書の中身")}, true},
		{"test で tests と空の reason", []any{row("test", []string{"a_test.go:T"}, "")}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newV2Fixture(t, analyzeV2("no", "no"), claudeStructured(implementResultV2(tc.criteria), 1.0), claudeStructured(reviewResult("clean"), 0.5), commitOK())
			id := f.startV2()
			w := waitEnd(f, id)
			l := f.lightEvents(id)
			if tc.valid {
				if w.State != "waiting" || l.transitions["implement"] != "pass→e2e-route" {
					raw, _ := json.Marshal(w)
					t.Fatalf("a valid table was rejected: state %s %v: %s", w.State, l.transitions["implement"], raw)
				}
				return
			}
			if w.State != "failed" || !strings.Contains(w.Summary, "invalid_output") {
				raw, _ := json.Marshal(w)
				t.Fatalf("state %s, want failed with invalid_output: %s", w.State, raw)
			}
			if strings.Contains(strings.Join(l.all, " "), "implement:pass") {
				t.Errorf("the run followed the invalid output: %v", l.all)
			}
		})
	}
}

// AC-72548628・AC-c40596c9・AC-4c3c4ae9・AC-7506c211・AC-cb5e14ca・AC-e79488a4: e2e のステップは agent を書かず、
// 種類・session・with・出力の型・遷移が S6 の前のまま。
func TestTicketV2E2EStepShapeIsUnchanged(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	env, _, _ := f.env()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	d, err := resolveDefinition(f.ws, "impl-heavy", layout.WorkflowDir, filepath.Join(f.plugin, "scripts"), t.TempDir())
	if err != nil || !d.ok() {
		t.Fatalf("definition %v, %v", d, err)
	}
	defer d.cleanup()
	s := d.WF.Step("e2e")
	if s.Agent != "" || strings.Contains(s.Agent, "claude-harness:") {
		t.Errorf("e2e agent = %q", s.Agent)
	}
	if s.Kind != "llm" || s.Session != "continue" || s.SessionFrom != "implement" || s.Output != "schemas/e2e-result.json" {
		t.Errorf("e2e kind %q session %q from %q output %q", s.Kind, s.Session, s.SessionFrom, s.Output)
	}
	if len(s.With) != 1 || s.With[0].Name != "task_file" {
		t.Errorf("e2e with = %v", s.With)
	}
	got := map[string]string{}
	for _, o := range s.On {
		got[o.Outcome] = string(o.T.Kind) + ":" + o.T.Target
	}
	if len(got) != 2 || got["pass"] != "step:self-review" || got["fail"] != "goto:fix" {
		t.Errorf("e2e transitions = %v", got)
	}
}
