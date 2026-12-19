package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

// このファイルは、下書きの経路（止まり方 spec_question・spec_attempt_limit）の、スーパーバイザーの出力の不備のときの 1 回だけの呼び直しと、
// 回数の上限でのスーパーバイザーの呼び出し・手 proceed（区切り S2b-3。docs/features/request-to-plan-s2b.md「受入基準」）を、
// 実ストアと偽の判断の IF で確かめる。「形の誤りの出力」は、手 escalate で answers に [null, null] を入れた出力（H-53 と同じ誤り）。

const (
	spqFlawLabel   = "前の出力の不備"
	spqHandsLabel  = "選べる手の一覧"
	spqCycleBudget = "サイクルの費用の上限のため、スーパーバイザーを呼べなかった。"
)

// spqFlawed は形の誤りの出力。
func spqFlawed() JudgmentLaunchOutput { return spqOutput("escalate", []any{nil, nil}) }

// spqGood は Q1 と Q2 に答える正しい出力。
func spqGood() JudgmentLaunchOutput {
	return spqAnswers(spqAnswer("a", "memory/a.md"), spqAnswer("c", "memory/a.md"))
}

// spqHand は手 hand・添える文 note・調べたこと FINDINGS の出力（問いごとの答えは answers）。
func spqHand(t *testing.T, hand, note string, answers []any, mut ...func(map[string]any)) JudgmentLaunchOutput {
	t.Helper()
	m := map[string]any{"hand": hand, "findings": "FINDINGS", "note": note, "basis": []any{},
		"recommendation": "RECOMMEND", "options": []any{}, "conditions": []any{}, "answers": answers}
	for _, f := range mut {
		f(m)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return svJSON(string(b))
}

// spqLimit は、実行の回数が 3（上限）の終わりで問いが 2 件残る足場。base を置き換える元にできる（nil なら無し）。
func spqLimit(t *testing.T, base *string) *spqFixture {
	t.Helper()
	f := spqBase(t, spqRepoBase, spqOtherBase)
	f.spqCreate(t, SpecDraft{Attempts: 2, BasePath: base})
	f.start(t)
	return f
}

func (f *spqFixture) callLabels(n int) []string { return spqLabels(f.sv.calls[n].Sections) }

// requireHold は、問い n 件を持つ理由 reason の保留になったことを確かめる。
func (f *spqFixture) requireHold(t *testing.T, reason SpecDraftHoldReason, n int) *Hold {
	t.Helper()
	d := f.detail(t, f.id)
	sd := d.SpecDraft
	if d.Status != StatusAwaitingHuman || sd.State != SpecDraftStateAwaitingOwner || sd.HoldReason == nil || *sd.HoldReason != reason || len(sd.Questions) != n {
		t.Fatalf("status = %s record = %+v, want a %s hold with %d questions", d.Status, sd, reason, n)
	}
	if k := f.count(t, `SELECT COUNT(*) FROM contract_run WHERE kind = 'spec' AND ended_at IS NULL`); k != 0 {
		t.Fatalf("open spec runs = %d", k)
	}
	return f.openHold(t)
}

// requireActions は対処の記録の結果が results の順（ID の昇順）で、止まり方が kind であることを確かめる。
func (f *spqFixture) requireActions(t *testing.T, kind StopKind, results ...SupervisorActionResult) []SupervisorAction {
	t.Helper()
	got := f.actions(t)
	if len(got) != len(results) {
		t.Fatalf("actions = %+v, want %v", got, results)
	}
	for i, a := range got {
		if a.Result != results[i] || a.StopKind != kind || (i > 0 && got[i-1].ID >= a.ID) {
			t.Fatalf("actions = %+v, want %v of %s in the order of the IDs", got, results, kind)
		}
	}
	return got
}

// requireLogs は作業ログ supervise の after の answered・escalated が want（{answered, escalated} の並び）に一致することを確かめる。
func (f *spqFixture) requireLogs(t *testing.T, want ...[2]float64) {
	t.Helper()
	logs := saLogs(t, f.s, f.id, ActivityActionSupervise)
	if len(logs) != len(want) {
		t.Fatalf("supervise logs = %+v, want %v", logs, want)
	}
	for i, w := range want {
		if logs[i]["answered"] != w[0] || logs[i]["escalated"] != w[1] {
			t.Fatalf("supervise logs = %+v, want %v", logs, want)
		}
	}
}

func (f *spqFixture) invalidRuns(t *testing.T) int {
	t.Helper()
	return f.count(t, `SELECT COUNT(*) FROM run WHERE judgment = 'SV' AND result = 'invalid_output'`)
}

// ---- 出力の不備のとき、1 回だけ呼び直す（止まり方 spec_question）

// AC-90cee194〜AC-9c9bc1e5: 形の誤りの後に、正しい出力が返れば、保留を作らない。
func TestSpecSuperviseRetry_FlawedThenAnswered(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	f.sv.outs = []JudgmentLaunchOutput{spqFlawed(), spqGood()}
	c := f.poll(t)
	f.requireCalls(t, 2)
	if f.openHold(t) != nil {
		t.Fatal("a hold was raised")
	}
	sd := f.record(t)
	if sd.State != SpecDraftStatePending || len(sd.Answers) != 2 || sd.Answers[0].By != "supervisor" || sd.Answers[1].By != "supervisor" {
		t.Fatalf("record = %+v", sd)
	}
	if n := f.invalidRuns(t); n != 1 {
		t.Errorf("invalid_output SV runs = %d, want 1", n)
	}
	a := f.requireActions(t, StopKindSpecQuestion, ActionFailed, ActionExecuted)
	if a[1].Hand == nil || *a[1].Hand != HandAnswer {
		t.Errorf("second action = %+v", a[1])
	}
	f.requireLogs(t, [2]float64{0, 0}, [2]float64{2, 0})
	d := f.detail(t, f.id)
	if len(d.SupervisorHandsTaken) != 1 || d.SupervisorHandsTaken[HandAnswer] != 1 {
		t.Errorf("hands taken = %v", d.SupervisorHandsTaken)
	}
	phases := []CyclePhaseResult{{Phase: CyclePhaseSupervise}}
	if err := f.s.addChildQuestionSuperviseCounts(context.Background(), c, phases); err != nil {
		t.Fatal(err)
	}
	if phases[0].SuperviseProcessed != 2 || len(phases[0].SuperviseHands) != 1 || phases[0].SuperviseHands[HandAnswer] != 1 {
		t.Errorf("supervise phase = %+v", phases[0])
	}
	// 入力: 1 回目に区画「前の出力の不備」は無く、2 回目は区画「選べる手の一覧」の直前にあり、中身は 1 件目の記録の不備の理由の文。
	if slices.Contains(f.callLabels(0), spqFlawLabel) {
		t.Errorf("the first input has the flaw section: %v", f.callLabels(0))
	}
	labels := f.callLabels(1)
	if i := slices.Index(labels, spqFlawLabel); i < 0 || labels[i+1] != spqHandsLabel {
		t.Fatalf("labels of the second input = %v", labels)
	}
	flaw := spqSection(f.sv.calls[1].Sections, spqFlawLabel)
	if flaw != a[0].Findings || !strings.Contains(flaw, "answers are only for answer") {
		t.Errorf("flaw section = %q, failed action findings = %q", flaw, a[0].Findings)
	}
}

// AC-982b4dfb: 答えの検査に落ちた出力（根拠が下書きのファイルだけ）も、1 回だけ呼び直す。
func TestSpecSuperviseRetry_FlawedAnswerThenAnswered(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	f.sv.outs = []JudgmentLaunchOutput{spqAnswers(spqAnswer("a", f.draft), spqAnswer("c", "memory/a.md")), spqGood()}
	f.poll(t)
	f.requireCalls(t, 2)
	if f.openHold(t) != nil || f.record(t).State != SpecDraftStatePending {
		t.Fatalf("record = %+v", f.record(t))
	}
	f.requireActions(t, StopKindSpecQuestion, ActionFailed, ActionExecuted)
}

// AC-12148676 ほか: 2 回とも不備なら、3 回目は呼ばず、全部の問いを今どおり上げる。
func TestSpecSuperviseRetry_FlawedTwice(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	f.sv.outs = []JudgmentLaunchOutput{spqFlawed(), spqFlawed()}
	f.poll(t)
	f.requireCalls(t, 2)
	f.requireQuestionHold(t, 2)
	f.requireActions(t, StopKindSpecQuestion, ActionFailed, ActionFailed)
	f.requireLogs(t, [2]float64{0, 0}, [2]float64{0, 2})
}

// AC-61848362・AC-1e3105c3・AC-3c7c12f5: 1 回目の実行が成功で終わらなかったときは、呼び直さない。
func TestSpecSuperviseRetry_NotRetriedAfterAFailedRun(t *testing.T) {
	t.Parallel()
	for _, result := range []RunResult{RunResultTimedOut, RunResultErrored, RunResultMalformed} {
		t.Run(string(result), func(t *testing.T) {
			t.Parallel()
			f := newSPQFixture(t)
			f.sv.outs = []JudgmentLaunchOutput{{Result: result}, spqGood()}
			f.poll(t)
			f.requireCalls(t, 1)
			f.requireQuestionHold(t, 2)
			f.requireActions(t, StopKindSpecQuestion, ActionFailed)
			f.requireLogs(t, [2]float64{0, 2})
		})
	}
}

// AC-e53be67b〜AC-aad39c8f: 呼び直しの実行が成功で終わらなかったときも、対処の記録は 2 件（どちらも failed）。
func TestSpecSuperviseRetry_RetryRunFails(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	f.sv.outs = []JudgmentLaunchOutput{spqFlawed(), {Result: RunResultTimedOut}}
	f.poll(t)
	f.requireCalls(t, 2)
	f.requireQuestionHold(t, 2)
	f.requireActions(t, StopKindSpecQuestion, ActionFailed, ActionFailed)
	f.requireLogs(t, [2]float64{0, 0}, [2]float64{0, 2})
}

// AC-1e590c7b〜AC-3ff4c5ef: 呼び直しを呼べなかったとき（サイクルの費用の上限）は、1 回目の記録だけを残して、全部の問いを上げる。
func TestSpecSuperviseRetry_RetryNotStarted(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	c := f.cycle(t, 100)
	in := f.pollInput(c)
	in.Cycle = NewJudgmentCycle(c)
	f.sv.outs = []JudgmentLaunchOutput{spqFlawed()}
	f.sv.onCall = func(int) { in.Cycle.rateLimited.Store(true) } // 1 回目の後に、このサイクルは利用上限に当たる
	if _, err := f.s.PollContractRuns(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	f.requireCalls(t, 1)
	h := f.requireQuestionHold(t, 2)
	if !strings.Contains(h.Question, "利用上限のため、スーパーバイザーを呼べなかった。") {
		t.Errorf("question = %q", h.Question)
	}
	f.requireActions(t, StopKindSpecQuestion, ActionFailed)
	f.requireLogs(t, [2]float64{0, 2})
}

// AC-1e590c7b: 呼び直しがサイクルの費用の上限で呼べなかったとき（1 回目の費用 0.5 USD を使った後は、1 回の上限額を足すと周の上限を超える）。
func TestSpecSuperviseRetry_RetryNotStartedByCycleBudget(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	c := f.cycle(t, f.agent.JudgmentBudgetFor(JudgmentSV)+0.1)
	f.sv.outs = []JudgmentLaunchOutput{spqFlawed()}
	if _, err := f.s.PollContractRuns(context.Background(), f.pollInput(c)); err != nil {
		t.Fatal(err)
	}
	f.requireCalls(t, 1)
	if h := f.requireQuestionHold(t, 2); !strings.Contains(h.Question, spqCycleBudget) {
		t.Errorf("question = %q", h.Question)
	}
	f.requireActions(t, StopKindSpecQuestion, ActionFailed)
	f.requireLogs(t, [2]float64{0, 2})
}

// AC-1445bb26〜AC-95a3ba7e: 呼び直しの実行が中断で終わったとき、何も書かず、次の状態の確認は 1 回目から呼ぶ。
func TestSpecSuperviseRetry_RetryInterrupted(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.sv.outs = []JudgmentLaunchOutput{spqFlawed(), {Result: RunResultInterrupted}}
	f.sv.onCall = func(n int) {
		if n == 2 {
			cancel()
		}
	}
	if _, err := f.s.PollContractRuns(ctx, f.pollInput(f.cycle(t, 100))); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("PollContractRuns: %v", err)
	}
	f.requireCalls(t, 2)
	if sd := f.record(t); sd.State != SpecDraftStateRunning || f.openHold(t) != nil {
		t.Fatalf("record = %+v", sd)
	}
	f.requireNoSuperviseTrace(t)
	if n := f.invalidRuns(t); n != 1 {
		t.Errorf("invalid_output SV runs = %d, want 1 (the first run stays rewritten)", n)
	}
	f.sv.outs, f.sv.onCall = []JudgmentLaunchOutput{spqGood()}, nil
	f.poll(t)
	f.requireCalls(t, 3)
	if slices.Contains(f.callLabels(2), spqFlawLabel) {
		t.Errorf("the handled-again input has the flaw section: %v", f.callLabels(2))
	}
	if f.openHold(t) != nil || f.record(t).State != SpecDraftStatePending {
		t.Fatalf("record = %+v", f.record(t))
	}
	f.requireActions(t, StopKindSpecQuestion, ActionExecuted)
}

// AC-465d095a・AC-d4ebc543: 最後の書き込みが途中で失敗したとき、対処の記録は 1 件も増えない。
// 1 件目（failed）を書いた後の 2 件目（executed）の挿入だけを失敗させる（1 回目の記録を別の書き込みで確定していれば、1 件残って落ちる）。
func TestSpecSuperviseRetry_FinalWriteFailureChangesNothing(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	f.write(t, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TRIGGER fail_second_action BEFORE INSERT ON supervisor_action WHEN NEW.result = 'executed'
			BEGIN SELECT RAISE(ABORT, 'injected failure'); END`)
		return err
	})
	f.sv.outs = []JudgmentLaunchOutput{spqFlawed(), spqGood()}
	if _, err := f.s.PollContractRuns(context.Background(), f.pollInput(f.cycle(t, 100))); err == nil {
		t.Fatal("PollContractRuns succeeded, want the action write to fail")
	}
	f.requireCalls(t, 2)
	if sd := f.record(t); sd.State != SpecDraftStateRunning || len(sd.Answers) != 0 || f.openHold(t) != nil {
		t.Fatalf("record = %+v", sd)
	}
	f.requireNoSuperviseTrace(t)
}

// 呼び直しの直前に判断点を起動できなくなったとき（起動できない）も、1 回目の failed の記録を残して、全部の問いを上げる。
func TestSpecSuperviseRetry_RetryUnavailable(t *testing.T) {
	t.Parallel()
	for name, f := range map[string]*spqFixture{"spec_question": newSPQFixture(t), "spec_attempt_limit": spqLimit(t, nil)} {
		f.sv.outs = []JudgmentLaunchOutput{spqFlawed()}
		f.sv.onCall = func(int) { f.sv.mu.Lock(); f.sv.unavailable = errors.New("claude not found"); f.sv.mu.Unlock() }
		f.poll(t)
		f.requireCalls(t, 1)
		if name == "spec_question" {
			f.requireQuestionHold(t, 2)
			f.requireActions(t, StopKindSpecQuestion, ActionFailed)
		} else {
			f.requireHold(t, SpecDraftHoldAttemptLimit, 2)
			f.requireActions(t, StopKindSpecAttemptLimit, ActionFailed)
		}
		f.requireLogs(t, [2]float64{0, 2})
	}
}

// AC-af9d305a・AC-4161c3e4: 呼び直しの間に状態が変わったとき、呼び直しの前の記録（failed）を残してから、断りの記録（rejected）を書く。
func TestSpecSuperviseRetry_StateChangedDuringTheRetry(t *testing.T) {
	t.Parallel()
	f := newSPQFixture(t)
	f.sv.outs = []JudgmentLaunchOutput{spqFlawed(), spqGood()}
	spec := "docs/spec.md"
	f.sv.onCall = func(n int) {
		if n != 2 {
			return
		}
		if _, err := f.s.EditChallenge(context.Background(), ChannelCLI, f.id, EditInput{Spec: &spec,
			SpecDraftCancel: func() (ContractCancelInput, error) {
				return ContractCancelInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client}, nil
			}}); err != nil {
			t.Errorf("edit --spec: %v", err)
		}
	}
	f.poll(t)
	f.requireCalls(t, 2)
	if f.openHold(t) != nil || len(f.record(t).Answers) != 0 {
		t.Fatalf("record = %+v", f.record(t))
	}
	a := f.requireActions(t, StopKindSpecQuestion, ActionFailed, ActionRejected)
	if a[1].RejectReason == nil || *a[1].RejectReason != RejectStateChanged {
		t.Errorf("second action = %+v", a[1])
	}
}

// AC-d78fba1e: 委譲先の問い（止まり方 child_question）は、形の誤りの出力でも呼び直さない。
func TestSpecSuperviseRetry_ChildQuestionIsNotRetried(t *testing.T) {
	t.Parallel()
	f := contractSVFixture(t, contractConnectorsJSON)
	f.waitFor(t, ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "SV-Q"})
	r := &svRouter{svOut: []JudgmentLaunchOutput{spqFlawed()}}
	f.pollSV(t, r)
	if len(r.svSeen) != 1 || !strings.Contains(sectionsText(r.svSeen[0].Sections), "child_question") {
		t.Fatalf("SV calls = %d, want 1 for the child_question stop kind", len(r.svSeen))
	}
}

// AC-742c6425: サイクルのスーパーバイザーの段は、形の誤りの出力（findings が空）でも呼び直さない。
func TestSpecSuperviseRetry_SuperviseStageIsNotRetried(t *testing.T) {
	t.Parallel()
	f := newSVFixture(t)
	id := f.pendingHold(t, StopKindFactsUnmet)
	f.inv.result = svResult(map[string]any{"findings": ""})
	f.stage(t)
	n := 0
	for _, in := range f.inputs {
		if in.Judgment == JudgmentSV {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("SV calls = %d, want 1", n)
	}
	if as := f.actions(t, id); len(as) != 1 || as[0].Result != ActionFailed {
		t.Fatalf("actions = %+v", as)
	}
}

// ---- 回数の上限に達したときも、スーパーバイザーを呼ぶ（止まり方 spec_attempt_limit）

// AC-ba0df779〜AC-22b47c87: 入力の区画の止まり方・選べる手・見出しの並び。
func TestSpecAttemptLimit_Input(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	f.sv.out = spqHand(t, "escalate", "", []any{})
	f.poll(t)
	f.requireCalls(t, 1)
	sections := f.sv.calls[0].Sections
	if got, want := spqLabels(sections), []string{"止まり方", "課題", "下書き", "残った問い", "選べる手の一覧"}; !slices.Equal(got, want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
	if got := spqSection(sections, "止まり方"); got != "spec_attempt_limit" {
		t.Errorf("stop kind section = %q", got)
	}
	hands := strings.Split(spqSection(sections, spqHandsLabel), "\n")
	if len(hands) != 2 || !strings.HasPrefix(hands[0], "- proceed: 残った問いのどれもが、作る物の振る舞いも範囲も変えないとき、いまの下書きのまま計画へ進む") ||
		!strings.HasPrefix(hands[1], "- escalate: ") {
		t.Errorf("hands = %q", hands)
	}
}

// AC-964c73f7・AC-2997d262・AC-c61a41e7: 呼ばない場合。
func TestSpecAttemptLimit_NotCalled(t *testing.T) {
	t.Parallel()
	t.Run("受入基準が 0 件", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		writeWorkspaceFile(t, f.s.workspace, f.draft, "# 下書き\n\n受入基準の無い本文\n")
		f.poll(t)
		f.requireCalls(t, 0)
		f.requireNoSuperviseTrace(t)
		f.requireHold(t, SpecDraftHoldAttemptLimit, 2)
	})
	t.Run("supervisor が偽", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		f.agent.Supervisor = false
		f.poll(t)
		f.requireCalls(t, 0)
		f.requireNoSuperviseTrace(t)
		f.requireHold(t, SpecDraftHoldAttemptLimit, 2)
	})
	t.Run("実行が失敗", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		f.client.last = sfOut(ContractStateFailed, spqQuestions())
		f.poll(t)
		f.requireCalls(t, 0)
		f.requireNoSuperviseTrace(t)
		f.requireSpecFailed(t, f.id, 3)
	})
}

// AC-8b6fa9b1〜AC-576b70cf・AC-37716210・AC-b52a800f・AC-03b3be2d・AC-3da607dc・AC-5320f445・AC-43c10e43: 手 proceed。
func TestSpecAttemptLimit_Proceed(t *testing.T) {
	t.Parallel()
	base := "docs/features/example.md"
	f := spqLimit(t, &base)
	f.sv.out = spqHand(t, "proceed", "Q1・Q2 は言い回しだけで、振る舞いも範囲も変えない", []any{})
	before := f.detail(t, f.id)
	c := f.cycle(t, 100)
	reps, err := f.s.PollContractRuns(context.Background(), f.pollInput(c))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reps {
		if r.Held {
			t.Errorf("a report is held (the owner would be notified): %+v", r)
		}
	}
	f.requireCalls(t, 1)
	d := f.detail(t, f.id)
	sd := d.SpecDraft
	if f.openHold(t) != nil || sd.State != SpecDraftStateDone || d.Status != StatusClassified {
		t.Fatalf("status = %s record = %+v", d.Status, sd)
	}
	if d.SpecPath == nil || *d.SpecPath != f.draft || d.SpecBasePath == nil || *d.SpecBasePath != base {
		t.Errorf("spec_path = %v spec_base_path = %v", d.SpecPath, d.SpecBasePath)
	}
	if len(sd.Questions) != 2 || len(sd.Answers) != 0 {
		t.Errorf("questions = %d answers = %d", len(sd.Questions), len(sd.Answers))
	}
	if d.Version != before.Version+1 {
		t.Errorf("version = %d, want %d", d.Version, before.Version+1)
	}
	if d.SpecCostUSD != before.SpecCostUSD {
		t.Errorf("spec_cost_usd = %v, want %v", d.SpecCostUSD, before.SpecCostUSD)
	}
	done := saLogs(t, f.s, f.id, ActivityActionSpecDraftDone)
	if len(done) != 1 || done[0]["detail"] != "supervisor" || done[0][specBaseSHA256Fact] != nil {
		t.Errorf("spec_draft_done logs = %+v", done)
	}
	a := f.requireActions(t, StopKindSpecAttemptLimit, ActionExecuted)
	if a[0].Hand == nil || *a[0].Hand != HandProceed || a[0].Note == "" || a[0].Questions != nil {
		t.Errorf("action = %+v", a[0])
	}
	f.requireLogs(t, [2]float64{0, 0})
	if d.SupervisorHandsTaken[HandProceed] != 1 || len(d.SupervisorHandsTaken) != 1 {
		t.Errorf("hands taken = %v", d.SupervisorHandsTaken)
	}
	if len(d.SupervisorActions) != 1 || len(d.SupervisorQuestions) != 0 {
		t.Errorf("supervisor actions = %d questions = %d", len(d.SupervisorActions), len(d.SupervisorQuestions))
	}
	phases := []CyclePhaseResult{{Phase: CyclePhaseSupervise}}
	if err := f.s.addChildQuestionSuperviseCounts(context.Background(), c, phases); err != nil {
		t.Fatal(err)
	}
	if phases[0].SuperviseProcessed != 1 || phases[0].SuperviseHands[HandProceed] != 1 {
		t.Errorf("supervise phase = %+v", phases[0])
	}
	// 次のラウンドで、計画を作る判断点の入力に、下書きの受入基準が入る。
	j := newJ2Fixture(t)
	j.s, j.conn = f.s, f.conn
	j.agent = newAgentDeclForJ1Test(t, f.s, "担当範囲")
	if content, ok := j2SectionText(planInput(t, j, f.id), AcceptanceCriteriaSectionLabel); !ok || !strings.Contains(content, "下書きの基準") {
		t.Fatalf("section = %q %v", content, ok)
	}
}

// AC-829fea63: codex のフローで、置き換える元のある記録が proceed で done になると、実行が返した置き換える元の版を写す。
func TestSpecAttemptLimit_ProceedWritesTheCodexBaseVersion(t *testing.T) {
	t.Parallel()
	f := spqBase(t, spqRepoBase, spqOtherBase)
	base := testVersionBase
	f.spqCreate(t, SpecDraft{Attempts: 2, BasePath: &base})
	writeWorkspaceFile(t, f.repoDir, base, "# 元の文書\n")
	f.agent.PrimaryEngine = "codex"
	f.delegate(t, 100)
	writeWorkspaceFile(t, f.s.workspace, f.draft, spqDraftDoc)
	b, err := specContentSHA256(f.repoDir, base)
	if err != nil {
		t.Fatal(err)
	}
	d, err := specContentSHA256(f.s.workspace, f.draft)
	if err != nil {
		t.Fatal(err)
	}
	f.client.last = sfOut(ContractStateSucceeded, spqQuestions(), versionFacts(b, d))
	f.sv.out = spqHand(t, "proceed", "振る舞いも範囲も変えない", []any{})
	f.poll(t)
	f.requireCalls(t, 1)
	f.requireRecord(t, f.id, SpecDraftStateDone, 3)
	logs := saLogs(t, f.s, f.id, ActivityActionSpecDraftDone)
	if len(logs) != 1 || logs[0]["detail"] != "supervisor" || logs[0][specBaseSHA256Fact] != b {
		t.Fatalf("spec_draft_done logs = %+v, want the base version %s", logs, b)
	}
}

// AC-61a2193c: 置き換える元の無い記録が proceed で done になると、codex のフローが空の元の版を返しても、spec_draft_done の after に spec_base_sha256 を書かない。
func TestSpecAttemptLimit_ProceedWithoutBaseWritesNoBaseVersion(t *testing.T) {
	t.Parallel()
	f := spqBase(t, spqRepoBase, spqOtherBase)
	f.spqCreate(t, SpecDraft{Attempts: 2})
	f.agent.PrimaryEngine = "codex"
	f.delegate(t, 100)
	writeWorkspaceFile(t, f.s.workspace, f.draft, spqDraftDoc)
	d, err := specContentSHA256(f.s.workspace, f.draft)
	if err != nil {
		t.Fatal(err)
	}
	f.client.last = sfOut(ContractStateSucceeded, spqQuestions(), versionFacts("", d))
	f.sv.out = spqHand(t, "proceed", "振る舞いも範囲も変えない", []any{})
	f.poll(t)
	f.requireCalls(t, 1)
	f.requireRecord(t, f.id, SpecDraftStateDone, 3)
	logs := saLogs(t, f.s, f.id, ActivityActionSpecDraftDone)
	if len(logs) != 1 || logs[0]["detail"] != "supervisor" {
		t.Fatalf("spec_draft_done logs = %+v", logs)
	}
	if v, ok := logs[0][specBaseSHA256Fact]; ok {
		t.Errorf("spec_draft_done has %s = %v for a record without a base document", specBaseSHA256Fact, v)
	}
}

// AC-02d1238c〜AC-4035c5da: 手 escalate は、理由 spec_attempt_limit の保留（選択肢 proceed・skip）にする。
func TestSpecAttemptLimit_Escalate(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	f.sv.out = spqHand(t, "escalate", "", []any{})
	f.poll(t)
	f.requireCalls(t, 1)
	h := f.requireHold(t, SpecDraftHoldAttemptLimit, 2)
	var ids []string
	for _, o := range h.Options {
		ids = append(ids, o.ID)
	}
	if !slices.Equal(ids, []string{"proceed", "skip"}) {
		t.Errorf("options = %v", ids)
	}
	f.requireActions(t, StopKindSpecAttemptLimit, ActionExecuted)
	f.requireLogs(t, [2]float64{0, 2})
}

// AC-af0c06cd・AC-150475e4: 形の誤りの後の呼び直し。
func TestSpecAttemptLimit_Retry(t *testing.T) {
	t.Parallel()
	t.Run("呼び直しが proceed", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		f.sv.outs = []JudgmentLaunchOutput{spqFlawed(), spqHand(t, "proceed", "振る舞いも範囲も変えない", []any{})}
		f.poll(t)
		f.requireCalls(t, 2)
		if f.openHold(t) != nil {
			t.Fatal("a hold was raised")
		}
		f.requireRecord(t, f.id, SpecDraftStateDone, 3)
		f.requireActions(t, StopKindSpecAttemptLimit, ActionFailed, ActionExecuted)
		f.requireLogs(t, [2]float64{0, 0}, [2]float64{0, 0})
		if !slices.Contains(f.callLabels(1), spqFlawLabel) {
			t.Errorf("labels = %v", f.callLabels(1))
		}
	})
	t.Run("2 回とも形の誤り", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		f.sv.outs = []JudgmentLaunchOutput{spqFlawed(), spqFlawed()}
		f.poll(t)
		f.requireCalls(t, 2)
		f.requireHold(t, SpecDraftHoldAttemptLimit, 2)
		f.requireActions(t, StopKindSpecAttemptLimit, ActionFailed, ActionFailed)
	})
	t.Run("手 answer は選べない手の不備", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		f.sv.outs = []JudgmentLaunchOutput{spqGood(), spqHand(t, "proceed", "振る舞いも範囲も変えない", []any{})}
		f.poll(t)
		f.requireCalls(t, 2)
		f.requireRecord(t, f.id, SpecDraftStateDone, 3)
		if a := f.actions(t); !strings.Contains(a[0].Findings, "not among the offered hands") {
			t.Errorf("first action = %+v", a[0])
		}
	})
	t.Run("1 回目の実行が成功で終わらなかった", func(t *testing.T) {
		t.Parallel()
		for _, result := range []RunResult{RunResultTimedOut, RunResultErrored, RunResultMalformed} {
			f := spqLimit(t, nil)
			f.sv.outs = []JudgmentLaunchOutput{{Result: result}, spqHand(t, "proceed", "振る舞いも範囲も変えない", []any{})}
			f.poll(t)
			f.requireCalls(t, 1)
			f.requireHold(t, SpecDraftHoldAttemptLimit, 2)
		}
	})
	t.Run("呼び直しの実行が時間切れ", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		f.sv.outs = []JudgmentLaunchOutput{spqFlawed(), {Result: RunResultTimedOut}}
		f.poll(t)
		f.requireCalls(t, 2)
		f.requireHold(t, SpecDraftHoldAttemptLimit, 2)
		f.requireActions(t, StopKindSpecAttemptLimit, ActionFailed, ActionFailed)
		f.requireLogs(t, [2]float64{0, 0}, [2]float64{0, 2})
	})
}

// AC-86ba38d2・AC-3fcf36ff・AC-f11f78ff・AC-847a5aaa: 呼べなかったとき。
func TestSpecAttemptLimit_NotStarted(t *testing.T) {
	t.Parallel()
	t.Run("サイクルの費用の上限", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		in := f.pollInput(f.cycle(t, 0.001))
		if _, err := f.s.PollContractRuns(context.Background(), in); err != nil {
			t.Fatal(err)
		}
		f.requireCalls(t, 0)
		f.requireNoSuperviseTrace(t)
		if h := f.requireHold(t, SpecDraftHoldAttemptLimit, 2); !strings.Contains(h.Question, spqCycleBudget) {
			t.Errorf("question = %q", h.Question)
		}
	})
	t.Run("利用上限", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		f.sv.out = JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}
		f.poll(t)
		f.requireCalls(t, 1)
		f.requireNoSuperviseTrace(t)
		if h := f.requireHold(t, SpecDraftHoldAttemptLimit, 2); !strings.Contains(h.Question, "利用上限のため、スーパーバイザーを呼べなかった。") {
			t.Errorf("question = %q", h.Question)
		}
	})
	t.Run("呼び直しを呼べなかった", func(t *testing.T) {
		t.Parallel()
		f := spqLimit(t, nil)
		c := f.cycle(t, f.agent.JudgmentBudgetFor(JudgmentSV)+0.1)
		f.sv.outs = []JudgmentLaunchOutput{spqFlawed()}
		if _, err := f.s.PollContractRuns(context.Background(), f.pollInput(c)); err != nil {
			t.Fatal(err)
		}
		f.requireCalls(t, 1)
		if h := f.requireHold(t, SpecDraftHoldAttemptLimit, 2); !strings.Contains(h.Question, spqCycleBudget) {
			t.Errorf("question = %q", h.Question)
		}
		f.requireActions(t, StopKindSpecAttemptLimit, ActionFailed)
		f.requireLogs(t, [2]float64{0, 2})
	})
}

// AC-239897f7・AC-ef6f78ea: 1 回目の実行が中断で終わったとき、記録は running のままで、保留は作られない。
func TestSpecAttemptLimit_Interrupted(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.sv.out = JudgmentLaunchOutput{Result: RunResultInterrupted}
	f.sv.during = cancel
	if _, err := f.s.PollContractRuns(ctx, f.pollInput(f.cycle(t, 100))); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("PollContractRuns: %v", err)
	}
	if sd := f.record(t); sd.State != SpecDraftStateRunning || f.openHold(t) != nil {
		t.Fatalf("record = %+v", sd)
	}
	f.requireNoSuperviseTrace(t)
}

// AC-1a27295c・AC-124a4918: 判断の間にオーナーが課題を取り下げたとき、記録は running から変わらず、断りの記録（rejected）だけを残す。
func TestSpecAttemptLimit_WithdrawnDuringTheCall(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	f.sv.out = spqHand(t, "proceed", "振る舞いも範囲も変えない", []any{})
	f.sv.during = func() {
		if _, err := f.s.CancelOpenContractRuns(context.Background(), ContractCancelInput{ChallengeID: f.id, AgentDecl: f.pinned(),
			ConnDecl: f.conn, Client: f.client}); err != nil {
			t.Errorf("cancel: %v", err)
		}
		if _, err := withdrawForTest(t, f.s, f.id, "やめる"); err != nil {
			t.Errorf("withdraw: %v", err)
		}
	}
	f.poll(t)
	f.requireCalls(t, 1)
	if f.openHold(t) != nil || f.record(t).State != SpecDraftStateRunning {
		t.Fatalf("record = %+v", f.record(t))
	}
	a := f.requireActions(t, StopKindSpecAttemptLimit, ActionRejected)
	if a[0].RejectReason == nil || *a[0].RejectReason != RejectStateChanged {
		t.Errorf("action = %+v", a[0])
	}
	if logs := saLogs(t, f.s, f.id, ActivityActionSpecDraftDone); len(logs) != 0 {
		t.Errorf("spec_draft_done logs = %+v", logs)
	}
}

// AC-7406e2c1: proceed で done にする書き込みが途中で失敗したとき、記録は running のままで、何も残らない。
func TestSpecAttemptLimit_ProceedWriteFailureChangesNothing(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	f.sv.outs = []JudgmentLaunchOutput{{Result: RunResultInterrupted}}
	f.poll(t)
	var rowID, startRun int64
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT id, start_run_id FROM contract_run WHERE ended_at IS NULL`).Scan(&rowID, &startRun)
	}); err != nil {
		t.Fatal(err)
	}
	before := f.detail(t, f.id)
	f.sv.outs = []JudgmentLaunchOutput{spqHand(t, "proceed", "振る舞いも範囲も変えない", []any{})}
	in := f.pollInput("Y-999")
	in.Cycle = NewJudgmentCycle(f.cycle(t, 100))
	if _, _, err := f.s.finishSpecDraftRun(context.Background(), in, formatRunID(startRun), rowID, ""); err == nil {
		t.Fatal("finishSpecDraftRun succeeded, want the write to fail")
	}
	d := f.detail(t, f.id)
	if d.SpecDraft.State != SpecDraftStateRunning || d.SpecPath != nil || d.Version != before.Version || f.openHold(t) != nil {
		t.Fatalf("record = %+v spec_path = %v version = %d", d.SpecDraft, d.SpecPath, d.Version)
	}
	f.requireNoSuperviseTrace(t)
	if logs := saLogs(t, f.s, f.id, ActivityActionSpecDraftDone); len(logs) != 0 {
		t.Errorf("spec_draft_done logs = %+v", logs)
	}
}

// AC-bb6b3a13: 受入基準が 0 件の下書きの、理由 spec_attempt_limit の保留へのオーナーの proceed は断られる。
func TestSpecAttemptLimit_OwnerProceedIsRefusedWithoutCriteria(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	writeWorkspaceFile(t, f.s.workspace, f.draft, "# 下書き\n\n受入基準の無い本文\n")
	f.poll(t)
	f.requireHold(t, SpecDraftHoldAttemptLimit, 2)
	_, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{
		ChallengeID: f.id, ExpectedVersion: f.detail(t, f.id).Version, Option: specDraftOptionProceed, Conn: f.conn, Agent: f.agent,
	}, verifiedAttestationForTest(t, f.id))
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
}

// AC-4ef5db20・AC-15495640: 止まり方 spec_attempt_limit の対処の記録は、答えによる再開の上限にも「スーパーバイザーが答えた子の問い」にも数えない。
func TestSpecAttemptLimit_ActionsAreNotChildQuestionCounts(t *testing.T) {
	t.Parallel()
	f := spqLimit(t, nil)
	c := f.cycle(t, 100)
	for range supervisorAnswerLimit {
		if _, err := f.s.recordSupervisorAction(context.Background(), SupervisorActionInput{CycleID: c, ChallengeID: f.id,
			StopKind: StopKindSpecAttemptLimit, Hand: HandAnswer, Findings: "f", Result: ActionExecuted,
			Questions: []SupervisorQuestion{{Question: "q", Answer: "a", Basis: []SupervisorBasis{}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.s.EndCycle(context.Background(), c, CycleResultCompleted); err != nil {
		t.Fatal(err)
	}
	if reached, err := f.s.answerLimitReached(context.Background(), f.cid); err != nil || reached {
		t.Fatalf("answer limit reached = %v %v, want false", reached, err)
	}
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		qs, err := executedSupervisorQuestions(context.Background(), tx, f.cid)
		if len(qs) != 0 {
			t.Errorf("supervisor questions = %+v", qs)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// ---- 出力の検査（手 proceed）

func TestParseSVOutput_Proceed(t *testing.T) {
	t.Parallel()
	offered := []SupervisorHand{HandProceed, HandEscalate}
	parse := func(mut func(map[string]any)) error {
		m := map[string]any{"hand": "proceed", "findings": "f", "note": "訳", "basis": []any{}, "recommendation": "",
			"options": []any{}, "conditions": []any{}, "answers": []any{}}
		mut(m)
		b, _ := json.Marshal(m)
		_, err := ParseSVOutput(b, offered)
		return err
	}
	for name, c := range map[string]struct {
		mut func(map[string]any)
		ok  bool
	}{
		"AC-61888666 note が空":       {func(m map[string]any) { m["note"] = " " }, false},
		"AC-ab49d9c4 answers が 1 件": {func(m map[string]any) { m["answers"] = []any{nil} }, false},
		"AC-13286518 basis が空":      {func(map[string]any) {}, true},
		"AC-66b98f84 options が 2 件": {func(m map[string]any) {
			m["options"] = []any{map[string]any{"label": "a", "description": "d"}, map[string]any{"label": "b", "description": "d"}}
		}, false},
		"AC-9673117b conditions が [1]": {func(m map[string]any) { m["conditions"] = []any{1} }, false},
		"basis があっても数えも検査もしない":         {func(m map[string]any) { m["basis"] = []any{map[string]any{"path": "none", "locator": "x"}} }, true},
		"選べる手の外（answer）": {func(m map[string]any) {
			m["hand"] = "answer"
			m["answers"] = []any{map[string]any{"answer": "a", "basis": []any{}}}
		}, false},
	} {
		if err := parse(c.mut); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok = %v", name, err, c.ok)
		}
	}
	if _, err := ParseSVOutput([]byte(`{"hand":"proceed","findings":"f","note":"n","basis":[],"recommendation":"","options":[],"conditions":[],"answers":[]}`),
		[]SupervisorHand{HandEscalate}); err == nil {
		t.Error("proceed outside the offered hands was accepted")
	}
}

// 止まり方 spec_attempt_limit は、保留を作る入口が断る（保留には渡さない）。
func TestSpecAttemptLimit_HoldEntranceRefusesTheStopKind(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	_, err := holdViaEntrance(t, s, StatusVerifying, HoldKindHuman, HoldOptionsInput{StopKind: StopKindSpecAttemptLimit, SupervisorEnabled: true})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
}
