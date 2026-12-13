package flow

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// 組み込みの ticket で、レビュー対応（respond）の continue_only が続ける待ち（review-continue）で止まる道を、
// 偽の claude に決めた出力を返させて通す。review → respond は resume の添え書きつき、review-continue → respond は添え書きなし。

// respondReport は respond が返す human_question（番号つき。往復を見分ける）。
func respondReport(n int) string {
	return fmt.Sprintf("## 対象の課題\nC-%d\n\n## 見つかった問題\n検査が負荷で 1 件落ちた（make gate-pr が終了コード 1）\n\n## 承認した計画との違い\nなし\n\n## 選べる操作ごとの結果\n- respond: 検査をやり直す（推奨）\n- abort: 中止する", n)
}

func continueOnly(n int) string {
	return claudeStructured(map[string]any{"outcome": "continue_only", "summary": "途中で返した", "human_question": respondReport(n)}, 0.5)
}

// resumeAs は待っているゲートを input で解く（添え書きは付けない）。
func (f *fixture) resumeAs(id, input string) {
	f.t.Helper()
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: input, HasInput: true, PermissionMode: "auto", DelegatedRun: "R-resume"}); code != ExitOK {
		f.t.Fatalf("resume %s exit %d\n%s", input, code, errOut)
	}
}

// toReviewContinue は ticket をレビュー待ちまで進め、respond が continue_only を返して review-continue で止まるところまで進める。
func toReviewContinue(t *testing.T) (f *fixture, id string) {
	t.Helper()
	f = newFixture(t, "5.4.0")
	id = f.runToReview()
	f.respond(5, continueOnly(1))
	f.respondByResume(id) // review の respond（添え書きつき）
	f.waitGate(id, "review-continue")
	return f, id
}

// 遷移の記録から、from が最後に出した遷移が次の段へ渡した値（$edge）を返す。
func (f *fixture) lastEdge(id, from string) map[string]string {
	f.t.Helper()
	events, _, err := runstate.ReadEvents(filepath.Join(runsDir(f.ws), id, runstate.EventsFile))
	if err != nil {
		f.t.Fatal(err)
	}
	var last *runstate.Transition
	for _, ev := range events {
		if ev.Type == runstate.EvTransition && ev.Transition.From == from {
			last = ev.Transition
		}
	}
	if last == nil {
		f.t.Fatalf("no transition from %s", from)
	}
	out := map[string]string{}
	for k, v := range last.Edge {
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			f.t.Fatalf("edge %s = %s: %v", k, v, err)
		}
		out[k] = s
	}
	return out
}

// AC-3b12f92c・AC-eaeb043c・AC-089d3d94・AC-7905dfce・AC-c000690c:
// respond が continue_only を返すと、実行は review-continue で止まり、detail に返した human_question が載る。
// 待ちは契約で kind: answer・resolvable_by なし・run_record_basis: true で出る。
func TestContinueOnlyStopsAtReviewContinueAsAnAnswerWithRunRecordBasis(t *testing.T) {
	t.Parallel()
	f, id := toReviewContinue(t)
	f.assertPath(id, "respond:continue_only→review-continue")

	if got := f.load(id).Unit(mainUnit).Gate.Detail; got != respondReport(1) {
		t.Errorf("gate detail = %q, want the human_question respond returned", got)
	}
	a := f.status(id).RequestedAction
	if a == nil {
		t.Fatal("no requested_action")
	}
	if a.Kind != "answer" || a.ResolvableBy != "" || a.Decider != "parent" || !slices.Equal(a.Options, []string{"respond", "abort"}) {
		t.Errorf("requested_action = %+v, want kind answer / decider parent / no resolvable_by / options respond,abort", a)
	}
	if !a.RunRecordBasis {
		t.Errorf("requested_action.run_record_basis = false, want true")
	}
	if !strings.Contains(a.Text, respondReport(1)) {
		t.Errorf("text does not carry the human_question: %q", a.Text)
	}
	// 欄は JSON の上でも出る（真のときだけ）。resolvable_by は欄ごと出ない。
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"run_record_basis":true`) || strings.Contains(string(raw), "resolvable_by") {
		t.Errorf("requested_action JSON = %s", raw)
	}
}

// AC-e354924e・AC-99c9198b: review-continue で respond を渡して再開すると、respond は添え書きに直前の human_question を、
// 出どころの印 continue（review ではない）を受けて走る。--note は要らない（ゲートの添え書きは使わない）。
func TestReviewContinueRespondReturnsToRespondWithTheReportAsContinueNote(t *testing.T) {
	t.Parallel()
	f, id := toReviewContinue(t)
	f.respond(6, claudeStructured(map[string]any{"outcome": "needs_human", "summary": "続きの途中で判断が要る", "human_question": decisionReport}, 0.5))
	f.resumeAs(id, "respond")
	f.waitGate(id, "review-human")

	edge := f.lastEdge(id, "review-continue")
	if edge["note"] != respondReport(1) || edge["note_source"] != "continue" {
		t.Errorf("edge = %v, want note = the previous human_question and note_source = continue", edge)
	}
	stdin := f.callStdin(6)
	if !strings.Contains(stdin, `"note_source": "continue"`) || strings.Contains(stdin, `"note_source": "review"`) {
		t.Errorf("respond did not receive note_source continue:\n%s", stdin)
	}
	if !strings.Contains(stdin, "検査が負荷で 1 件落ちた") {
		t.Errorf("respond did not receive the previous human_question as note:\n%s", stdin)
	}
}

// AC-02f32051: レビュー待ち（review）から respond へ進む既存の経路は、今までどおり note_source が review（continue にならない）。
func TestReviewToRespondKeepsNoteSourceReview(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.4.0")
	id := f.runToReview()
	f.respond(5, claudeStructured(map[string]any{"outcome": "needs_human", "summary": "判断待ち", "human_question": decisionReport}, 0.5))
	f.respondByResume(id)
	f.waitGate(id, "review-human")

	if edge := f.lastEdge(id, "review"); edge["note_source"] != "review" {
		t.Errorf("edge from review = %v, want note_source review", edge)
	}
	if stdin := f.callStdin(5); !strings.Contains(stdin, `"note_source": "review"`) || strings.Contains(stdin, `"note_source": "continue"`) {
		t.Errorf("respond did not receive note_source review:\n%s", stdin)
	}
}

// AC-df12495c: review-continue から respond へ戻るのが 3 回目になるときは、respond へ戻らず review-human で止まる
// （detail は直前の human_question）。戻れるのは 2 回まで。
func TestReviewContinueReturnsToRespondTwiceThenStopsAtReviewHuman(t *testing.T) {
	t.Parallel()
	f, id := toReviewContinue(t)
	for n := 2; n <= 3; n++ {
		f.respond(4+n, continueOnly(n))
		f.resumeAs(id, "respond")
		if detail := f.waitGate(id, "review-continue"); detail != respondReport(n) {
			t.Fatalf("round %d: detail = %q, want the new human_question", n, detail)
		}
	}
	if got := f.load(id).Unit(mainUnit).Attempts("respond"); got != 3 {
		t.Fatalf("respond ran %d times, want 3", got)
	}

	f.resumeAs(id, "respond") // 3 回目の戻り
	if detail := f.waitGate(id, "review-human"); detail != respondReport(3) {
		t.Errorf("review-human detail = %q, want the last human_question", detail)
	}
	if got := f.load(id).Unit(mainUnit).Attempts("respond"); got != 3 {
		t.Errorf("respond ran %d times, want 3 (the third return must not reach respond)", got)
	}
	// 止まった先は人あて: 端末の本人確認が要る approve で、run_record_basis を出さない。
	a := f.status(id).RequestedAction
	if a == nil || a.Kind != "approve" || a.Decider != "human" || a.ResolvableBy != "terminal" {
		t.Errorf("review-human requested_action = %+v", a)
	}
}

// AC-d0a7651e: review-continue で abort を渡して再開すると、実行は失敗の値 aborted_by_caller で終わる（aborted_by_human ではない）。
func TestReviewContinueAbortFailsWithAbortedByCaller(t *testing.T) {
	t.Parallel()
	f, id := toReviewContinue(t)
	f.resumeAs(id, "abort")
	f.waitState(id, "failed")
	f.waitRunnerExit(id)
	if got := f.load(id).Reason; got != "aborted_by_caller" {
		t.Errorf("failure reason = %q, want aborted_by_caller", got)
	}
}

// AC-7f7d440d・AC-8a33730f: respond が needs_human を返すと、今までどおり review-human で止まる。
// 人あて（approve・terminal）のままで、requested_action に run_record_basis を出さない（review-continue へは行かない）。
func TestNeedsHumanStillStopsAtReviewHumanWithoutRunRecordBasis(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.4.0")
	id := f.runToReview()
	f.respond(5, claudeStructured(map[string]any{"outcome": "needs_human", "summary": "判断待ち", "human_question": decisionReport}, 1))
	f.respondByResume(id)
	if detail := f.waitGate(id, "review-human"); detail != decisionReport {
		t.Errorf("detail = %q, want the human_question", detail)
	}
	f.assertPath(id, "respond:needs_human→review-human")
	a := f.status(id).RequestedAction
	assertDecisionAction(t, a, decisionReport, []string{"respond", "abort"})
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "run_record_basis") {
		t.Errorf("review-human requested_action carries run_record_basis: %s", raw)
	}
}

// AC-8a33730f: 人あてでない待ちでも、定義が印を書かないゲート（ci-pending）は run_record_basis を出さない（欄ごと出ない）。
func TestCIPendingDoesNotEmitRunRecordBasis(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.4.0")
	writeFile(t, filepath.Join(f.plugin, "scripts", "ci-wait.sh"),
		"#!/bin/bash\nprintf '%s\\n' '{\"ci\":\"red_no_log\",\"failed_checks\":[],\"failure_log_excerpt\":\"\",\"pr_url\":\"https://github.com/o/r/pull/7\",\"pr_number\":7,\"pr_exists\":true}'\n", 0o755)
	d, errOut, code := f.start()
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d\n%s", code, errOut)
	}
	id := *d.RunID
	f.waitGate(id, "ci-pending")
	a := f.status(id).RequestedAction
	if a == nil || a.Kind != "answer" || a.Decider != "parent" {
		t.Fatalf("ci-pending requested_action = %+v, want an answer for the parent", a)
	}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "run_record_basis") {
		t.Errorf("ci-pending requested_action carries run_record_basis: %s", raw)
	}
}
