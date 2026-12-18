package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 新しい並びの標準（ticket-v2）の、失敗の待ち（flywheel#1901）と続ける待ち（review-continue。flywheel#1862）。
// 振る舞いは ticket と同じ: ステップが落ちた・時間切れになったとき、実行を失敗で終わらせず、答える者を問わない待ちで止める。

// 品質ゲートが落ちると待ち（quality-failed）で止まり、落ちた出力が詳細に載る。待ちは、答える者を問わない（契約では answer・parent）。
// rerun を渡すと、直すステップも前のステップも通らずに、品質ゲートだけを回し直してレビュー待ちへ進む。
// AC-55f5dd80
func TestTicketV2QualityFailWaitsAndRerunRunsOnlyTheQualityGate(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	f.qualityFails(false)
	id := f.startV2()
	f.waitGate(id, "quality-failed")
	a := f.status(id).RequestedAction
	checkGateTitle(t, f, id, a, "品質検査の失敗を直すか、再実行するか")
	if a == nil || a.Kind != "answer" || a.Decider != "parent" || a.ResolvableBy != "" || !slices.Equal(a.Options, []string{"fix", "rerun", "abort"}) {
		t.Fatalf("requested_action = %+v, want an answer anyone may give with options fix, rerun, abort", a)
	}
	f.resumeAs(id, "rerun")
	f.reviewWait(id)
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "quality:fail→quality-failed", "quality-failed:rerun→quality", "quality:pass→publish")
	if slices.Contains(l.started, "fix") {
		t.Errorf("fix was started: %v", l.started)
	}
	if n := f.qualityRuns(id); n != 2 {
		t.Errorf("quality ran %d times, want 2", n)
	}
	if n := f.calls(); n != 4 {
		t.Errorf("claude was started %d times, want 4 (the rerun must not go back through the earlier steps)", n)
	}
}

// 回し直しは上限 quality_rerun（2）まで。尽きた後の rerun は、品質ゲートを回さずに実行を失敗（quality_gate_rerun_exhausted）で終える。
// PR は作らない。
func TestTicketV2QualityRerunIsLimitedAndThenFails(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	f.qualityFails(true)
	id := f.startV2()
	for i := 0; i < 2; i++ {
		f.waitGate(id, "quality-failed")
		f.resumeAs(id, "rerun")
	}
	f.waitGate(id, "quality-failed")
	f.resumeAs(id, "rerun") // 3 回目
	f.waitState(id, "failed")
	f.waitRunnerExit(id)
	if got := f.load(id).Reason; got != "quality_gate_rerun_exhausted" {
		t.Errorf("failure reason = %q, want quality_gate_rerun_exhausted", got)
	}
	if n := f.qualityRuns(id); n != 3 {
		t.Errorf("quality ran %d times, want 3 (the first run and two reruns)", n)
	}
	if l := f.lightEvents(id); slices.Contains(l.started, "publish") || slices.Contains(l.started, "fix") {
		t.Errorf("the run went on past the quality gate: %v", l.started)
	}
}

// 品質ゲートが落ちた待ちで abort を渡すと、実行は失敗（quality_gate_red）で終わる。
func TestTicketV2QualityFailedAbortFailsWithQualityGateRed(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	f.qualityFails(true)
	id := f.startV2()
	f.waitGate(id, "quality-failed")
	f.resumeAs(id, "abort")
	f.waitState(id, "failed")
	f.waitRunnerExit(id)
	if got := f.load(id).Reason; got != "quality_gate_red" {
		t.Errorf("failure reason = %q, want quality_gate_red", got)
	}
}

// shortTimeoutCopy は ticket-v2 を写し、step の時間の上限だけを 5 秒にした定義の名前を返す（時間切れを起こすため。ほかは組み込みのまま）。
func (f *fixture) shortTimeoutCopy(stepTail string) string {
	f.t.Helper()
	name, _ := f.editCopy(func(y string) string {
		i := strings.LastIndex(stepTail, "timeout: ")
		return replaceOnce(f.t, y, stepTail, stepTail[:i]+"timeout: 5s")
	})
	f.checkPasses(name)
	return name
}

// sleepAt は n 回目の claude の起動を、応答を返さずに眠らせる（時間の上限で止められる）。
func (f *fixture) sleepAt(n int) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.fdir, "responses", fmt.Sprintf("%d.sleep", n)), "", 0o644)
}

// 実装（implement）が時間切れになると、実行は失敗で終わらず、待ち（implement-stalled）で止まる。continue を渡すと、分析・設計を通り直さずに
// 実装へ戻り、時間切れになった実行の会話を引き継ぐ（--resume）。指示文の先頭は続きの実行の断り書きで、design は空で渡る
// （もとの設計は、引き継いだ会話の中に残っている）。その後はレビュー待ちまで進む。
func TestTicketV2ImplementTimeoutWaitsAndContinuesTheSameSession(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("yes", "no"), designOKV2("## 設計\n関数 A を足す"), "unused", implementOKV2(), reviewCleanV2(), commitOK())
	if err := os.Remove(filepath.Join(f.fdir, "responses", "3")); err != nil {
		t.Fatal(err)
	}
	f.sleepAt(3)
	name := f.shortTimeoutCopy("    output: schemas/ticket-v2-implement-result.json\n    budget_usd: 15\n    timeout: 150m")
	id := f.startV2Named(name)
	f.waitGate(id, "implement-stalled")
	f.assertPath(id, "implement:step_timeout→implement-stalled")
	a := f.status(id).RequestedAction
	if a == nil || a.Kind != "answer" || a.Decider != "parent" || !slices.Equal(a.Options, []string{"continue", "abort"}) {
		t.Fatalf("requested_action = %+v, want an answer anyone may give with options continue, abort", a)
	}

	f.resumeAs(id, "continue")
	f.reviewWait(id)
	f.assertPath(id, "implement-stalled:continue→implement", "implement:pass→e2e-route", "quality:pass→publish")
	if n := f.calls(); n != 6 {
		t.Errorf("claude was started %d times, want 6 (analyze, design, implement twice, self-review, commit)", n)
	}
	sid := flagValue(f.claudeArgv(3), "--session-id")
	if sid == "" {
		t.Fatal("the first implement did not start a new session")
	}
	if got := flagValue(f.claudeArgv(4), "--resume"); got != sid {
		t.Errorf("the continued implement resumed %q, want the timed-out session %q", got, sid)
	}
	if got := f.callStdin(3); !strings.Contains(got, "関数 A を足す") || strings.HasPrefix(got, "【続きの実行】") {
		t.Errorf("the first implement was not given the design, or carries the continuation note:\n%.300s", got)
	}
	stdin := f.callStdin(4)
	if !strings.HasPrefix(stdin, "【続きの実行】") {
		t.Errorf("the continued implement does not start with the continuation note:\n%.300s", stdin)
	}
	if !strings.Contains(stdin, `"design": ""`) {
		t.Errorf("the continued implement was not given an empty design:\n%s", stdin)
	}
}

// レビュー対応（respond）が時間切れになると、待ち（respond-stalled）で止まる。continue を渡すと、同じ会話の続きからレビュー対応へ戻る
// （添え書きは空・出どころは review）。続きのレビュー対応が人の判断を求めると、人あての待ち（review-human）で止まる。
func TestTicketV2RespondTimeoutWaitsContinuesAndCanStillGoToAHuman(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	name := f.shortTimeoutCopy("    output: schemas/respond-result-continue.json\n    budget_usd: 8\n    timeout: 60m")
	id := f.startV2Named(name)
	f.reviewWait(id)
	f.sleepAt(5)
	f.respond(6, claudeStructured(map[string]any{"outcome": "needs_human", "summary": "判断待ち", "human_question": decisionReport}, 0.5))
	f.respondByResume(id)
	f.waitGate(id, "respond-stalled")
	f.assertPath(id, "respond:step_timeout→respond-stalled")

	f.resumeAs(id, "continue")
	if detail := f.waitGate(id, "review-human"); detail != decisionReport {
		t.Errorf("review-human detail = %q, want the human_question", detail)
	}
	f.assertPath(id, "respond-stalled:continue→respond", "respond:needs_human→review-human")
	if sid := flagValue(f.claudeArgv(5), "--session-id"); sid == "" || flagValue(f.claudeArgv(6), "--resume") != sid {
		t.Errorf("the continued respond did not resume the timed-out session %q: %v", sid, f.claudeArgv(6))
	}
	if edge := f.lastEdge(id, "respond-stalled"); edge["note"] != "" || edge["note_source"] != "review" {
		t.Errorf("edge from respond-stalled = %v, want an empty note and note_source review", edge)
	}
	if a := f.status(id).RequestedAction; a == nil || a.Kind != "approve" || a.Decider != "human" {
		t.Errorf("review-human requested_action = %+v, want a human approval", a)
	}
}

// レビュー対応が continue_only を返すと、人あての待ちではなく、続ける待ち（review-continue。答える者を問わない・実行の記録を根拠にできる）で止まる。
// respond を渡すと、直前の報告を添え書き（出どころは continue）にしてレビュー対応へ戻る。戻れるのは 2 回までで、3 回目は人あての待ち
// （review-human）で止まる。
func TestTicketV2ContinueOnlyStopsAtReviewContinueAndGoesToAHumanWhenExhausted(t *testing.T) {
	t.Parallel()
	f, id := v2ToReview(t)
	f.respond(5, continueOnly(1))
	f.respondByResume(id)
	if detail := f.waitGate(id, "review-continue"); detail != respondReport(1) {
		t.Errorf("review-continue detail = %q, want the human_question respond returned", detail)
	}
	f.assertPath(id, "respond:continue_only→review-continue")
	a := f.status(id).RequestedAction
	if a == nil || a.Kind != "answer" || a.Decider != "parent" || a.ResolvableBy != "" || !a.RunRecordBasis || !slices.Equal(a.Options, []string{"respond", "abort"}) {
		t.Fatalf("requested_action = %+v, want an answer anyone may give, with run_record_basis and options respond, abort", a)
	}
	for n := 2; n <= 3; n++ {
		f.respond(4+n, continueOnly(n))
		f.resumeAs(id, "respond")
		if detail := f.waitGate(id, "review-continue"); detail != respondReport(n) {
			t.Fatalf("round %d: detail = %q, want the new human_question", n, detail)
		}
	}
	if edge := f.lastEdge(id, "review-continue"); edge["note"] != respondReport(2) || edge["note_source"] != "continue" {
		t.Errorf("edge from review-continue = %v, want the previous human_question and note_source continue", edge)
	}
	f.resumeAs(id, "respond") // 3 回目の戻り
	if detail := f.waitGate(id, "review-human"); detail != respondReport(3) {
		t.Errorf("review-human detail = %q, want the last human_question", detail)
	}
	if got := f.load(id).Unit(mainUnit).Attempts("respond"); got != 3 {
		t.Errorf("respond ran %d times, want 3 (the third return must not reach respond)", got)
	}
	if a := f.status(id).RequestedAction; a == nil || a.Kind != "approve" || a.Decider != "human" || a.ResolvableBy != "terminal" {
		t.Errorf("review-human requested_action = %+v, want a human approval at the terminal", a)
	}
}

// 続ける待ちで abort を渡すと、実行は失敗（aborted_by_caller）で終わる。
func TestTicketV2ReviewContinueAbortFailsWithAbortedByCaller(t *testing.T) {
	t.Parallel()
	f, id := v2ToReview(t)
	f.respond(5, continueOnly(1))
	f.respondByResume(id)
	f.waitGate(id, "review-continue")
	f.resumeAs(id, "abort")
	f.waitState(id, "failed")
	f.waitRunnerExit(id)
	if got := f.load(id).Reason; got != "aborted_by_caller" {
		t.Errorf("failure reason = %q, want aborted_by_caller", got)
	}
}

// quality-failed の rerun に添え書きが付いても、断らずに品質ゲートを回し直す（flywheel#1954）。契約の出力は note_delivered: false で、
// 添えた文がどのステップにも届かなかったことを知らせる。添え書きの無い resume の出力には note_delivered が無い。
func TestTicketV2QualityFailedNoteOnRerunIsAcceptedAndReportedUndelivered(t *testing.T) {
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	f.qualityFails(false)
	id := f.startV2()
	f.waitGate(id, "quality-failed")
	doc, errOut, code := f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "rerun", HasInput: true, Note: "ただの理由", HasNote: true, PermissionMode: "auto", DelegatedRun: "R-resume"})
	if code != ExitOK {
		t.Fatalf("resume exit %d\n%s", code, errOut)
	}
	if doc.NoteDelivered == nil || *doc.NoteDelivered {
		t.Fatalf("note_delivered = %v, want false (rerun takes no note)", doc.NoteDelivered)
	}
	f.reviewWait(id)
	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "quality-failed:rerun→quality", "quality:pass→publish")
}

func TestTicketV2QualityFailedNoteOnFixIsReportedDelivered(t *testing.T) {
	// 5 回目の claude 呼び出しが fix（analyze・implement・self-review・commit の次）。fix は deviation で止めて、入力だけを見る。
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK(), fixDeviationV2("stop"))
	f.qualityFails(false)
	id := f.startV2()
	f.waitGate(id, "quality-failed")
	doc, errOut, code := f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "fix", HasInput: true, Note: "lint を直して", HasNote: true, PermissionMode: "auto", DelegatedRun: "R-resume"})
	if code != ExitOK {
		t.Fatalf("resume exit %d\n%s", code, errOut)
	}
	if doc.NoteDelivered == nil || !*doc.NoteDelivered {
		t.Fatalf("note_delivered = %v, want true (fix takes the note)", doc.NoteDelivered)
	}
	f.waitGate(id, "design-deviation")
	// 直すステップの入力に、落ちた出力（failure。偽の品質ゲートが出す目印の行）と添えた文（note）の両方が入る。
	got := f.callStdin(5)
	if !strings.Contains(got, `"note": "lint を直して"`) || !strings.Contains(got, "FAILED-GATE-OUTPUT-MARKER") {
		t.Errorf("the fix step was not given the failed output and the note:\n%s", got)
	}
}

// AC-820c727e: 品質ゲートが落ちて quality-failed で止まると、待ちは契約の requested_action に run_record_basis: true を出す（欄は JSON の上でも出る）。
// 答える者（parent）・選択肢は印を足す前のまま。
func TestQualityFailedWaitEmitsRunRecordBasis(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	f.qualityFails(true)
	id := f.startV2()
	f.waitGate(id, "quality-failed")
	a := f.status(id).RequestedAction
	if a == nil || a.Kind != "answer" || a.Decider != "parent" || !slices.Equal(a.Options, []string{"fix", "rerun", "abort"}) {
		t.Fatalf("requested_action = %+v, want an answer for the parent with options fix, rerun, abort", a)
	}
	if !a.RunRecordBasis {
		t.Errorf("requested_action.run_record_basis = false, want true")
	}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"run_record_basis":true`) {
		t.Errorf("requested_action JSON = %s", raw)
	}
}

// AC-71800752: 品質ゲートが結果を返さずに止まって（step_error。未コミットの変更が残っている）quality-stalled で止まると、
// 待ちは契約の requested_action に run_record_basis: true を出す。時間切れ（step_timeout）が同じ待ちへ入ることは、定義の遷移の試験（TestTicketFlowsStopAtAWaitWhenTheQualityGateDoesNotPass）が見る。
func TestQualityStalledWaitEmitsRunRecordBasis(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "yes"), implementOKV2(), e2ePassV2(), reviewCleanV2(), commitOK())
	writeFile(t, filepath.Join(f.fdir, "responses", "3.run"), "mkdir -p e2e && echo test > e2e/widget.spec.txt\n", 0o644)
	id := f.startV2()
	f.waitGate(id, "quality-stalled")
	f.assertPath(id, "quality:step_error→quality-stalled")
	a := f.status(id).RequestedAction
	if a == nil || a.Kind != "answer" || a.Decider != "parent" || !slices.Equal(a.Options, []string{"rerun", "abort"}) {
		t.Fatalf("requested_action = %+v, want an answer for the parent with options rerun, abort", a)
	}
	if !a.RunRecordBasis {
		t.Errorf("requested_action.run_record_basis = false, want true")
	}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"run_record_basis":true`) {
		t.Errorf("requested_action JSON = %s", raw)
	}
}
