package core

// このファイルは、任せるモードで、人あてのゲートのうち定義が delegate_inputs で印した待ち（逸脱の待ち）を、オーナーの保留を作る前に
// SV が先に受ける道を、実ストア・偽の ContractClient・偽の判断の呼び出しで確かめる（internal/core は internal/flow を import しない。
// つながるのは契約の JSON の欄名 requested_action.delegate_inputs と gate_resolved だけで、ここでは契約の応答の写しを直接渡す）。
// 受入基準の識別は、各試験のコメントに書く。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// deviationAction は逸脱の待ち（design-deviation・implement-deviation）の契約の求め: 人あて・端末で解く・選択肢が follow-decision・abort・
// delegate_inputs が follow-decision。
func deviationAction(text string) ContractRequestedAction {
	return ContractRequestedAction{Kind: "approve", Decider: "human", ResolvableBy: "terminal", Text: text + " [gate design-deviation, unit main]",
		Options: []string{"follow-decision", "abort"}, DelegateInputs: []string{"follow-decision"}}
}

// gateAnswerJSON は手 answer の出力（答えは 1 件。basis が空なら根拠なし）。
func gateAnswerJSON(answer, note, basis string) string {
	arg := answer
	if basis != "" {
		arg += "|" + basis
	}
	b, _ := json.Marshal(map[string]any{"hand": "answer", "findings": "調べた", "note": note, "basis": []any{}, "recommendation": "",
		"options": []any{}, "conditions": []any{}, "answers": answers2any([]string{arg})})
	return string(b)
}

// gateResolvedOut は flow approve --supervisor-action の応答の写し（gate_resolved つき）。
func gateResolvedOut(state ContractState, resolved bool, ra *ContractRequestedAction) ContractLaunchOutput {
	return contractOut(state, nil, func(st *ContractStatus) { st.RequestedAction = ra; st.GateResolved = &resolved })
}

// delegatedGateFixture は、モードが delegated で、flow 形式の契約の実行（外部の run の ID は ext-1）が ra で待つ状態。
func delegatedGateFixture(t *testing.T, ra ContractRequestedAction) *contractFixture {
	t.Helper()
	f := contractSVFixture(t, flowOneRepoConnectorsJSON(""))
	f.writeFile(t, ".flywheel/flow/runs/ext-1/events.jsonl", `{"type":"step"}`)
	f.agent.Autonomy = AutonomyDelegated
	f.waitFor(t, ra)
	f.client.resumeFn = func([]string) ContractLaunchOutput { return gateResolvedOut(ContractStateRunning, true, nil) }
	return f
}

func (f *contractFixture) pollGate(t *testing.T, j JudgmentInvoker) []ContractRunReport {
	t.Helper()
	reps, err := f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client,
		CycleID: f.cycle(t, 300), Reconcile: f.branches, Judgment: j})
	if err != nil {
		t.Fatalf("PollContractRuns: %v", err)
	}
	return reps
}

func (f *contractFixture) actionCount(t *testing.T, where string) int64 {
	t.Helper()
	return f.count(t, `SELECT COUNT(*) FROM supervisor_action WHERE `+where)
}

const gateBasis = ".flywheel/flow/runs/ext-1/events.jsonl"

// AC-575bf786・855c9d56: モードが delegated のとき、逸脱の待ちは、オーナーの保留を作る前に SV の判断点が呼ばれる。
func TestDelegatedGate_SupervisorIsCalledBeforeAnyOwnerHold(t *testing.T) {
	t.Parallel()
	for _, gate := range []string{"design-deviation", "implement-deviation"} {
		t.Run(gate, func(t *testing.T) {
			ra := deviationAction("REPORT")
			ra.Text = strings.Replace(ra.Text, "design-deviation", gate, 1)
			f := delegatedGateFixture(t, ra)
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
			holdsAtCall := int64(-1)
			f.pollGate(t, &callbackJudgment{inner: r, onSV: func() { holdsAtCall = f.count(t, `SELECT COUNT(*) FROM hold`) }})
			if len(r.svSeen) != 1 || holdsAtCall != 0 {
				t.Fatalf("SV calls = %d, holds at the call = %d, want 1 call before any hold", len(r.svSeen), holdsAtCall)
			}
			if _, ok := sectionByLabel(r.svSeen[0].Sections, "その待ちの実行の記録の場所"); !ok {
				t.Errorf("the run record location section is not passed to the supervisor")
			}
		})
	}
}

// AC-9cdd8d33・92dc6e8e・c8e80fe5・a5c45ca3・6cc5b9d0・66b7e555・69c6cc81: モードごとの振り分け。delegated（autonomy が優先）以外は、
// SV を呼ばずに、flow approve の案内つきのオーナーの保留になる。
func TestDelegatedGate_OnlyTheDelegatedModeCallsTheSupervisor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		autonomy   AutonomyMode
		supervisor bool
		wantCall   bool
	}{
		{"standard", AutonomyStandard, true, false},
		{"cautious", AutonomyCautious, false, false},
		{"no autonomy and supervisor false", "", false, false},
		{"autonomy delegated and supervisor false", AutonomyDelegated, false, true},
		{"delegated", AutonomyDelegated, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := delegatedGateFixture(t, deviationAction("REPORT"))
			f.agent.Autonomy, f.agent.Supervisor = c.autonomy, c.supervisor
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
			f.pollGate(t, r)
			if (len(r.svSeen) == 1) != c.wantCall {
				t.Fatalf("SV calls = %d, want called = %v", len(r.svSeen), c.wantCall)
			}
			if c.wantCall {
				return
			}
			if f.count(t, `SELECT COUNT(*) FROM hold`) != 1 || !strings.Contains(f.lastQuestion(t), "flywheel flow approve") {
				t.Errorf("want one owner hold with the flow approve guide, got %q", f.lastQuestion(t))
			}
			if len(f.client.resumes) != 0 {
				t.Errorf("approve commands = %v, want none", f.client.resumes)
			}
		})
	}
}

// AC-4900768e・fc0070d9: delegate_inputs の印の無い人あてのゲート（review-human）は、モードが delegated でも SV を呼ばず、オーナーの保留。
func TestDelegatedGate_AGateWithoutTheMarkStaysWithTheOwner(t *testing.T) {
	t.Parallel()
	ra := humanReviewAction()
	f := delegatedGateFixture(t, ra)
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
	f.pollGate(t, r)
	if len(r.svSeen) != 0 || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
		t.Fatalf("SV calls = %d holds = %d, want the owner hold without the supervisor", len(r.svSeen), f.count(t, `SELECT COUNT(*) FROM hold`))
	}
}

// AC-08d70c2e・f25b2e35・2a6689d6・171a52ef・41baffba・b7659888・672d1c23・6a777b7e: SV が follow-decision と note で答えると、
// 関門を解くコマンド（--supervisor-action <対処の記録の ID>。入力・添え書きは引数に載せない）を呼ぶ。呼ぶ時点で記録は pending で仮決めは無く、
// 解けたら executed になり、仮決め 1 件（answer・pending）が残り、保留は作られない。
func TestDelegatedGate_AnswerResolvesTheGateAndLeavesAProvisionalDecision(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	var pendingAtCall, provisionalAtCall int64 = -1, -1
	f.client.onResume = func() {
		pendingAtCall = f.actionCount(t, `result = 'pending' AND hand = 'answer' AND stop_kind = 'child_question'`)
		provisionalAtCall = f.count(t, `SELECT COUNT(*) FROM provisional_decision`)
	}
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "案 A で進める。範囲は変えない", gateBasis))}}
	reps := f.pollGate(t, r)
	if len(f.client.resumes) != 1 {
		t.Fatalf("approve commands = %v, want one", f.client.resumes)
	}
	cmd := f.client.resumes[0]
	id := f.queryString(t, `SELECT CAST(id AS TEXT) FROM supervisor_action`).String
	if !containsPair(cmd, "--supervisor-action", id) || cmd[len(cmd)-1] != "ext-1" || !reflect.DeepEqual(cmd[1:3], []string{"flow", "approve"}) {
		t.Errorf("command = %q, want flow approve --supervisor-action %s ext-1", cmd, id)
	}
	for _, a := range cmd {
		if a == "--input" || a == "--note" || a == "--owner-hold" {
			t.Errorf("command = %q, want no %s (the command reads the answer from the record)", cmd, a)
		}
	}
	if pendingAtCall != 1 || provisionalAtCall != 0 {
		t.Errorf("at the call: pending actions = %d provisional decisions = %d, want 1 and 0", pendingAtCall, provisionalAtCall)
	}
	if n := f.actionCount(t, `result = 'executed' AND hand = 'answer' AND stop_kind = 'child_question' AND note = '案 A で進める。範囲は変えない'`); n != 1 {
		t.Errorf("executed answer records = %d, want 1", n)
	}
	if got := f.queryString(t, `SELECT json_extract(questions, '$[0].answer') FROM supervisor_action`).String; got != "follow-decision" {
		t.Errorf("recorded answer = %q", got)
	}
	if f.count(t, `SELECT COUNT(*) FROM hold`) != 0 || f.status(t, f.cid) != StatusInProgress || len(reps) != 1 || reps[0].Held {
		t.Errorf("holds = %d status = %s reports = %+v, want no hold and still in progress", f.count(t, `SELECT COUNT(*) FROM hold`), f.status(t, f.cid), reps)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM provisional_decision WHERE kind = 'answer' AND status = 'pending' AND decision = 'follow-decision' AND by_recommendation = 0 AND supervisor_action_id = `+id); n != 1 { // AC-3dccf420: 逸脱の待ちへの答えの仮決めは、推奨による印が偽
		t.Errorf("provisional decisions pointing at the action = %d, want 1", n)
	}
	if got := f.count(t, `SELECT COUNT(*) FROM provisional_decision`); got != 1 {
		t.Errorf("provisional decisions = %d, want 1", got)
	}
}

// 承認（flow approve）の呼び出しの出力も、図とステップの全件を持たず、動いているステップだけに絞って保存される。
func TestDelegatedGate_ApproveOutputIsSlimmed(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	f.client.resumeFn = func([]string) ContractLaunchOutput {
		return richOut(t, ContractStateRunning, func(st *ContractStatus) { resolved := true; st.GateResolved = &resolved })
	}
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "案 A で進める", gateBasis))}}
	f.pollGate(t, r)
	if len(f.client.resumes) != 1 {
		t.Fatalf("approve commands = %v, want one", f.client.resumes)
	}
	var found bool
	for _, row := range f.contractRunRows(t) {
		out := row.output.String
		if strings.Contains(out, `"steps"`) && !strings.Contains(out, "graph") &&
			reflect.DeepEqual(outputStepSeqs(t, decodeOutput(t, out)), []int{3}) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no slimmed approve output (no graph, only the running step) among %+v", f.contractRunRows(t))
	}
}

// AC-48251a6c: 対処の記録の結果の閉集合。pending は理由を持たない。
func TestSupervisorActionResults_ContainPending(t *testing.T) {
	t.Parallel()
	want := []SupervisorActionResult{ActionExecuted, ActionFailed, ActionRejected, ActionPending}
	if got := SupervisorActionResultValues(); !reflect.DeepEqual(got, want) {
		t.Errorf("SupervisorActionResultValues() = %v, want %v", got, want)
	}
}

// AC-5892ee51・2cbb6266・f855b04f・84f24c43・cfb9dd48・bc6ebfe3・5bbf1189・1d770d34: 不正な出力（abort・空の note・根拠なし・答えの件数が合わない）は、
// 関門を解かず、結果 failed の記録が残り、オーナーの保留になる。
func TestDelegatedGate_InvalidOutputIsFailedAndHeld(t *testing.T) {
	t.Parallel()
	two, _ := json.Marshal(map[string]any{"hand": "answer", "findings": "x", "note": "n", "basis": []any{}, "recommendation": "", "options": []any{}, "conditions": []any{},
		"answers": answers2any([]string{"follow-decision|" + gateBasis, "follow-decision|" + gateBasis})})
	none, _ := json.Marshal(map[string]any{"hand": "answer", "findings": "x", "note": "n", "basis": []any{}, "recommendation": "", "options": []any{}, "conditions": []any{}, "answers": []any{}})
	cases := map[string]string{
		"abort":        gateAnswerJSON("abort", "止める", gateBasis),
		"empty note":   gateAnswerJSON("follow-decision", "", gateBasis),
		"blank note":   gateAnswerJSON("follow-decision", "  \n", gateBasis),
		"no basis":     gateAnswerJSON("follow-decision", "進める", ""),
		"two answers":  string(two),
		"zero answers": string(none),
	}
	for name, out := range cases {
		t.Run(name, func(t *testing.T) {
			f := delegatedGateFixture(t, deviationAction("REPORT"))
			f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(out)}})
			if len(f.client.resumes) != 0 {
				t.Fatalf("approve commands = %v, want the gate not resolved", f.client.resumes)
			}
			if n := f.actionCount(t, `result = 'failed' AND stop_kind = 'child_question'`); n != 1 {
				t.Errorf("failed records = %d, want 1", n)
			}
			if f.count(t, `SELECT COUNT(*) FROM hold`) != 1 || f.hold(t, "stop_kind") != "child_question" {
				t.Errorf("want one child_question hold, got stop_kind %q", f.hold(t, "stop_kind"))
			}
			if first := strings.SplitN(f.hold(t, "question"), "\n", 2)[0]; first != supervisorFailedQuestionHead {
				t.Errorf("first line = %q, want the fixed failure line", first)
			}
		})
	}
}

// AC-691141c4・918d0849: 根拠が、その待ちの実行の記録の場所の下の通常のファイルだけでも、数えられて関門が解ける（印のある待ちだけの扱い）。
func TestDelegatedGate_RunRecordFilesCountAsBasis(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}})
	if len(f.client.resumes) != 1 || f.actionCount(t, `result = 'executed'`) != 1 {
		t.Errorf("approve commands = %v executed = %d, want the gate resolved", f.client.resumes, f.actionCount(t, `result = 'executed'`))
	}
}

// contractWaitRunRecordDir は、run_record_basis か delegate_inputs の印のある待ちで場所を組み立てる（予算の関門・印の無い待ちには作らない）。
func TestContractWaitRunRecordDir_DelegateInputsAlsoMarkTheLocation(t *testing.T) {
	t.Parallel()
	flow := &Connector{Form: ConnectorFormFlow}
	dev := deviationAction("X")
	if got := contractWaitRunRecordDir(flow, &dev, "ext-1"); got != ".flywheel/flow/runs/ext-1/" {
		t.Errorf("got %q", got)
	}
	human := humanReviewAction()
	if got := contractWaitRunRecordDir(flow, &human, "ext-1"); got != "" {
		t.Errorf("a gate without any mark: got %q, want none", got)
	}
	dev.Budget = &ContractBudgetStop{Step: "s"}
	if got := contractWaitRunRecordDir(flow, &dev, "ext-1"); got != "" {
		t.Errorf("a budget gate: got %q, want none", got)
	}
}

// AC-c0aa6586・31f0131e・e20f4c15: 判断点が失敗した待ちは、関門を解かず、問いの先頭に失敗の固定の 1 行が付いたオーナーの保留になる。
// AC-fcbfc40c・1850e86d: 利用上限で判断できなかった待ちも、解かず保留になる（理由が先頭に付く）。
// AC-f4a2b185・fc3def4c・0b288ff6: サイクルの費用の上限で起動できなかった待ちも、解かず、理由つきの保留になる。
func TestDelegatedGate_SupervisorCannotJudge_HoldsWithTheReason(t *testing.T) {
	t.Parallel()
	t.Run("failed run", func(t *testing.T) {
		f := delegatedGateFixture(t, deviationAction("REPORT"))
		f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{{Result: RunResultErrored}}})
		if len(f.client.resumes) != 0 || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
			t.Fatalf("approve = %v holds = %d, want one hold and no approve", f.client.resumes, f.count(t, `SELECT COUNT(*) FROM hold`))
		}
		if first := strings.SplitN(f.hold(t, "question"), "\n", 2)[0]; first != supervisorFailedQuestionHead {
			t.Errorf("first line = %q", first)
		}
	})
	t.Run("rate limited", func(t *testing.T) {
		f := delegatedGateFixture(t, deviationAction("REPORT"))
		f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{{Result: RunResultErrored, RateLimited: true}}})
		if len(f.client.resumes) != 0 || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 || f.status(t, f.cid) != StatusAwaitingHuman {
			t.Fatalf("approve = %v holds = %d status = %s", f.client.resumes, f.count(t, `SELECT COUNT(*) FROM hold`), f.status(t, f.cid))
		}
		if first := strings.SplitN(f.hold(t, "question"), "\n", 2)[0]; first != supervisorNotCalledText(NotStartedRateLimited) {
			t.Errorf("first line = %q, want the rate limit reason", first)
		}
	})
	t.Run("cycle budget", func(t *testing.T) {
		f := delegatedGateFixture(t, deviationAction("REPORT"))
		r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}}
		reps, err := f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client,
			CycleID: f.cycle(t, 0.01), Reconcile: f.branches, Judgment: r})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.svSeen) != 0 || len(f.client.resumes) != 0 || len(reps) != 1 || !reps[0].Held || f.status(t, f.cid) != StatusAwaitingHuman {
			t.Fatalf("SV calls = %d approve = %v reports = %+v status = %s, want a hold without the supervisor", len(r.svSeen), f.client.resumes, reps, f.status(t, f.cid))
		}
		if first := strings.SplitN(f.hold(t, "question"), "\n", 2)[0]; first != supervisorNotCalledText(NotStartedCycleBudget) {
			t.Errorf("first line = %q, want the cycle budget reason", first)
		}
	})
}

// AC-6895e09c・74adef32・f0b297b4・eca10fb2・25dd1627・ec83dd41: escalate は、関門を解かず、止まり方 child_question・印 escalated の保留（flow approve の案内つき。
// 選択肢は follow-decision・abort）になり、保留の間は SV を呼ばず、オーナーが follow-decision と答えると、次の周で --owner-hold の承認のコマンドが呼ばれる。
func TestDelegatedGate_EscalateHoldsAndTheOwnerResolves(t *testing.T) {
	fixedActor(t, "alice")
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
	f.pollGate(t, r)
	if len(f.client.resumes) != 0 || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
		t.Fatalf("approve = %v holds = %d, want one hold and the gate not resolved", f.client.resumes, f.count(t, `SELECT COUNT(*) FROM hold`))
	}
	if f.hold(t, "stop_kind") != "child_question" || f.hold(t, "supervisor_state") != "escalated" {
		t.Errorf("stop_kind = %q supervisor_state = %q", f.hold(t, "stop_kind"), f.hold(t, "supervisor_state"))
	}
	if q := f.hold(t, "question"); !strings.Contains(q, "flywheel flow approve") || !strings.Contains(q, "選択肢を選んで回答") {
		t.Errorf("question lacks the flow approve guide:\n%s", q)
	}
	opts := f.hold(t, "options")
	if strings.Count(opts, `"label"`) != 2 || !strings.Contains(opts, "follow-decision") || !strings.Contains(opts, "abort") {
		t.Errorf("options = %s, want follow-decision and abort", opts)
	}
	f.pollGate(t, r) // 保留が残る間は呼ばない
	if len(r.svSeen) != 1 {
		t.Errorf("SV calls = %d, want 1 (not called again while the hold stays)", len(r.svSeen))
	}
	f.client.queue = []ContractLaunchOutput{waitingOut(func() *ContractRequestedAction { a := deviationAction("REPORT"); return &a }(), nil)}
	if _, _, err := answerWith(t, f.s, f.cid, "案 A で進める", "o1", false); err != nil {
		t.Fatal(err)
	}
	f.pollGate(t, r)
	if len(f.client.resumes) != 1 || !containsPair(f.client.resumes[0], "--owner-hold", f.openHoldID(t)) {
		t.Errorf("approve commands = %v, want one with --owner-hold %s", f.client.resumes, f.openHoldID(t))
	}
	if len(r.svSeen) != 1 {
		t.Errorf("SV calls = %d after the owner's answer, want still 1", len(r.svSeen))
	}
}

// AC-4a01cd40 の core 側・c6f41600・819f9961: 口が関門を解かず（モードが変わった等）、まだ人あての関門で待っているとき、記録は rejected・state_changed になり、
// 口の要約を先頭に付けたオーナーの保留ができ、仮決めは残らない。
// AC-4092c284: 断られた答えからは仮決めを記録しない。
func TestDelegatedGate_RefusedByTheCommandHoldsWithTheSummary(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	still := deviationAction("REPORT")
	f.client.resumeFn = func([]string) ContractLaunchOutput {
		out := gateResolvedOut(ContractStateWaiting, false, &still)
		out.Status.Summary = "the supervisor's answer was not applied: the autonomy mode is no longer delegated"
		return out
	}
	reps := f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}})
	if n := f.actionCount(t, `result = 'rejected' AND reject_reason = 'state_changed'`); n != 1 {
		t.Errorf("rejected records = %d, want 1", n)
	}
	if len(reps) != 1 || !reps[0].Held || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
		t.Fatalf("reports = %+v, want one owner hold", reps)
	}
	if first := strings.SplitN(f.hold(t, "question"), "\n", 2)[0]; !strings.Contains(first, "no longer delegated") {
		t.Errorf("first line = %q, want the command's summary", first)
	}
	if !strings.Contains(f.hold(t, "question"), "flywheel flow approve") {
		t.Errorf("the hold lacks the flow approve guide")
	}
	if f.count(t, `SELECT COUNT(*) FROM provisional_decision`) != 0 {
		t.Errorf("provisional decisions = %d, want none", f.count(t, `SELECT COUNT(*) FROM provisional_decision`))
	}
}

// AC-5c1feb2c・8ab966ae: 関門が別の口で先に解かれて run が進んでいたとき（gate_resolved が偽で running）、記録は rejected・state_changed、保留は作られない。
func TestDelegatedGate_ResolvedElsewhereFirstMakesNoHold(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	f.client.resumeFn = func([]string) ContractLaunchOutput { return gateResolvedOut(ContractStateRunning, false, nil) }
	f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}})
	if n := f.actionCount(t, `result = 'rejected' AND reject_reason = 'state_changed'`); n != 1 {
		t.Errorf("rejected records = %d, want 1", n)
	}
	if f.count(t, `SELECT COUNT(*) FROM hold`) != 0 || f.status(t, f.cid) != StatusInProgress {
		t.Errorf("holds = %d status = %s, want no hold", f.count(t, `SELECT COUNT(*) FROM hold`), f.status(t, f.cid))
	}
	if f.count(t, `SELECT COUNT(*) FROM provisional_decision`) != 0 {
		t.Errorf("provisional decisions = %d, want none", f.count(t, `SELECT COUNT(*) FROM provisional_decision`))
	}
}

// AC-d30f2129・a258f2f6・a9a3d893: 契約のコマンドの実行が失敗すると、記録は failed で、オーナーの保留ができ、仮決めは残らない（gate_resolved の無い出力も同じに扱う）。
func TestDelegatedGate_CommandFailureIsFailedAndHeld(t *testing.T) {
	t.Parallel()
	for name, out := range map[string]ContractLaunchOutput{
		"command failed":      {Result: RunResultErrored, ErrorSummary: "boom"},
		"no gate_resolved":    contractOut(ContractStateRunning, nil, nil),
		"malformed":           {Result: RunResultMalformed, ErrorSummary: "bad json"},
		"timed out the whole": {Result: RunResultTimedOut},
	} {
		t.Run(name, func(t *testing.T) {
			f := delegatedGateFixture(t, deviationAction("REPORT"))
			f.client.resumeFn = func([]string) ContractLaunchOutput { return out }
			f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}})
			if n := f.actionCount(t, `result = 'failed' AND hand = 'answer'`); n != 1 {
				t.Errorf("failed records = %d, want 1", n)
			}
			if f.count(t, `SELECT COUNT(*) FROM hold`) != 1 || f.count(t, `SELECT COUNT(*) FROM provisional_decision`) != 0 {
				t.Errorf("holds = %d provisional = %d, want one hold and no provisional decision", f.count(t, `SELECT COUNT(*) FROM hold`), f.count(t, `SELECT COUNT(*) FROM provisional_decision`))
			}
		})
	}
}

// AC-1458af12・a4bde4ac: その課題の SV の答えによる再開がすでに 3 回あるとき、SV を呼ばず、問いの先頭に再開の上限の 1 行を付けたオーナーの保留ができる。
// 3 回の答えが逸脱の待ちへのものでも数える。
func TestDelegatedGate_ThirdAnswerThenTheOwnerWithoutCalling(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	next := deviationAction("NEXT")
	f.client.resumeFn = func([]string) ContractLaunchOutput { return gateResolvedOut(ContractStateWaiting, true, &next) }
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}}
	for i := 0; i < 4; i++ {
		f.pollGate(t, r)
	}
	if n := f.actionCount(t, `result = 'executed' AND hand = 'answer'`); n != 3 {
		t.Fatalf("executed answers = %d, want 3", n)
	}
	if len(r.svSeen) != 3 || len(f.client.resumes) != 3 {
		t.Fatalf("SV calls = %d approve commands = %d, want 3 and 3", len(r.svSeen), len(f.client.resumes))
	}
	if f.status(t, f.cid) != StatusAwaitingHuman || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
		t.Errorf("status = %s holds = %d, want the owner hold", f.status(t, f.cid), f.count(t, `SELECT COUNT(*) FROM hold`))
	}
	if first := strings.SplitN(f.hold(t, "question"), "\n", 2)[0]; first != "スーパーバイザーが答えて再開できる回数の上限（3 回）に達した。" {
		t.Errorf("first line = %q", first)
	}
}

// insertAnswerAction は、課題 cid に、手 answer・止まり方 child_question の対処の記録を結果 result で直接書く（再開の数えの前提を作る）。
func (f *contractFixture) insertAnswerAction(t *testing.T, result SupervisorActionResult) {
	t.Helper()
	if _, err := f.s.recordSupervisorAction(context.Background(), SupervisorActionInput{CycleID: f.cycle(t, 300), ChallengeID: f.cid, StopKind: StopKindChildQuestion,
		Hand: HandAnswer, Findings: "前の答え", Result: result,
		Questions: []SupervisorQuestion{{Question: "q", Answer: "a", Basis: []SupervisorBasis{{Path: "docs/a.md", Locator: "節"}}}}}); err != nil {
		t.Fatal(err)
	}
}

// AC-2edeae2c・678260a6: 子の問いへの答えで再開が 2 回済んだ課題で、逸脱の待ちに答えて関門を解くと、次の待ちでは判断点を呼ばず、上限の 1 行つきの保留になる。
func TestDelegatedGate_CountsTheChildQuestionAnswersToo(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	f.insertAnswerAction(t, ActionExecuted)
	f.insertAnswerAction(t, ActionExecuted)
	next := deviationAction("NEXT")
	f.client.resumeFn = func([]string) ContractLaunchOutput { return gateResolvedOut(ContractStateWaiting, true, &next) }
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}}
	f.pollGate(t, r)
	f.pollGate(t, r)
	if len(r.svSeen) != 1 || len(f.client.resumes) != 1 {
		t.Fatalf("SV calls = %d approve = %d, want 1 and 1", len(r.svSeen), len(f.client.resumes))
	}
	if first := strings.SplitN(f.hold(t, "question"), "\n", 2)[0]; first != "スーパーバイザーが答えて再開できる回数の上限（3 回）に達した。" || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 {
		t.Errorf("first line = %q holds = %d, want the limit hold", first, f.count(t, `SELECT COUNT(*) FROM hold`))
	}
}

// AC-9c1839ea: 結果が pending のまま残った対処の記録は、答えによる再開の上限の数えに入らない。
func TestDelegatedGate_PendingRecordsDoNotCountTowardTheLimit(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	for i := 0; i < 3; i++ {
		f.insertAnswerAction(t, ActionPending)
	}
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
	f.pollGate(t, r)
	if len(r.svSeen) != 1 {
		t.Errorf("SV calls = %d, want 1 (three pending records are not counted)", len(r.svSeen))
	}
}

// finishSupervisorGateAction は、結果がまだ pending の行だけを書き換える。executed に書き換えたときだけ仮決めを書く。
func TestFinishSupervisorGateAction(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name       string
		to         SupervisorActionResult
		reason     SupervisorRejectReason
		wantResult string
		wantProv   int64
	}{
		{"executed", ActionExecuted, "", "executed", 1},
		{"rejected", ActionRejected, RejectStateChanged, "rejected", 0},
		{"failed", ActionFailed, "", "failed", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := delegatedGateFixture(t, deviationAction("REPORT"))
			f.insertAnswerAction(t, ActionPending)
			changed, err := f.s.finishSupervisorGateAction(context.Background(), 1, c.to, c.reason)
			if err != nil || !changed {
				t.Fatalf("finish = %v, %v, want changed", changed, err)
			}
			if got := f.queryString(t, `SELECT result FROM supervisor_action WHERE id = 1`).String; got != c.wantResult {
				t.Errorf("result = %q, want %q", got, c.wantResult)
			}
			if n := f.count(t, `SELECT COUNT(*) FROM provisional_decision`); n != c.wantProv {
				t.Errorf("provisional decisions = %d, want %d", n, c.wantProv)
			}
			// 2 回目は、もう pending でないので何も変えない。
			if changed, err := f.s.finishSupervisorGateAction(context.Background(), 1, ActionFailed, ""); err != nil || changed {
				t.Errorf("second finish = %v, %v, want unchanged", changed, err)
			}
			if got := f.queryString(t, `SELECT result FROM supervisor_action WHERE id = 1`).String; got != c.wantResult {
				t.Errorf("result after the second finish = %q, want %q", got, c.wantResult)
			}
		})
	}
	t.Run("invalid targets", func(t *testing.T) {
		f := delegatedGateFixture(t, deviationAction("REPORT"))
		for _, c := range []struct {
			to     SupervisorActionResult
			reason SupervisorRejectReason
		}{{ActionPending, ""}, {ActionRejected, ""}, {ActionExecuted, RejectStateChanged}, {"bogus", ""}} {
			if _, err := f.s.finishSupervisorGateAction(context.Background(), 1, c.to, c.reason); !errors.Is(err, ErrValidation) {
				t.Errorf("finish(%q, %q) = %v, want a validation error", c.to, c.reason, err)
			}
		}
	})
}

// pendingGateAnswer は、ext-1 の逸脱の待ちへの SV の答えを pending で書いた状態（LoadSupervisorGateAnswer の試験の前提）。
func pendingGateAnswer(t *testing.T) (*contractFixture, string) {
	t.Helper()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	if err := os.WriteFile(agentFilePath(f.s.Workspace()), []byte(`{"version":1,"autonomy":"delegated"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.client.resumeFn = func([]string) ContractLaunchOutput {
		return gateResolvedOut(ContractStateWaiting, false, func() *ContractRequestedAction { a := deviationAction("REPORT"); return &a }())
	}
	// 答えを pending で書いたまま、口が呼ばれた時点で読めるかを確かめるため、口の中で LoadSupervisorGateAnswer を呼べるように id を返す。
	f.client.onResume = func() {}
	f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}})
	// 口が断ったので記録は rejected で、保留ができている。保留の無い（口を呼ぶ前の）状態へ戻して、読み取りを確かめる。
	f.setActionResult(t, "pending", "")
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET status = 'in_progress'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return f, f.queryString(t, `SELECT CAST(id AS TEXT) FROM supervisor_action`).String
}

func (f *contractFixture) setActionResult(t *testing.T, result, reason string) {
	t.Helper()
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		var r any
		if reason != "" {
			r = reason
		}
		_, err := tx.Exec(`UPDATE supervisor_action SET result = ?, reject_reason = ?`, result, r)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// LoadSupervisorGateAnswer: 答えの読み取り（AC-6934e158・211efe24・5f259b56・6b514036・4a01cd40 の読み取り側）。
func TestLoadSupervisorGateAnswer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("a pending answer is read", func(t *testing.T) {
		f, id := pendingGateAnswer(t)
		ans, err := f.s.LoadSupervisorGateAnswer(ctx, id, "ext-1")
		if err != nil || ans == nil || ans.Input != "follow-decision" || ans.Note != "進める" || ans.ActionID != id || ans.RecordedAt.IsZero() {
			t.Fatalf("answer = %+v, %v", ans, err)
		}
	})
	t.Run("an unknown or malformed id", func(t *testing.T) {
		f, _ := pendingGateAnswer(t)
		for _, id := range []string{"999", "0", "-1", "x", "", "01", "1.5"} {
			if _, err := f.s.LoadSupervisorGateAnswer(ctx, id, "ext-1"); !errors.Is(err, ErrNotFound) {
				t.Errorf("id %q: err = %v, want not found", id, err)
			}
		}
	})
	t.Run("another run", func(t *testing.T) {
		f, id := pendingGateAnswer(t)
		if _, err := f.s.LoadSupervisorGateAnswer(ctx, id, "ext-2"); !errors.Is(err, ErrNotFound) {
			t.Errorf("err = %v, want not found", err)
		}
	})
	t.Run("not pending", func(t *testing.T) {
		for _, result := range []string{"executed", "failed"} {
			f, id := pendingGateAnswer(t)
			f.setActionResult(t, result, "")
			if _, err := f.s.LoadSupervisorGateAnswer(ctx, id, "ext-1"); !errors.Is(err, ErrVerificationRejected) {
				t.Errorf("%s: err = %v, want rejected", result, err)
			}
		}
		f, id := pendingGateAnswer(t)
		f.setActionResult(t, "rejected", "state_changed")
		if _, err := f.s.LoadSupervisorGateAnswer(ctx, id, "ext-1"); !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("rejected: err = %v, want rejected", err)
		}
	})
	t.Run("the hand is not answer", func(t *testing.T) {
		f, id := pendingGateAnswer(t)
		if err := f.s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE supervisor_action SET hand = 'escalate'`)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.LoadSupervisorGateAnswer(ctx, id, "ext-1"); !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("err = %v, want rejected", err)
		}
	})
	t.Run("the mode is no longer delegated", func(t *testing.T) {
		f, id := pendingGateAnswer(t)
		if err := os.WriteFile(agentFilePath(f.s.Workspace()), []byte(`{"version":1,"autonomy":"standard"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.LoadSupervisorGateAnswer(ctx, id, "ext-1"); !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("err = %v, want rejected", err)
		}
	})
	t.Run("the run no longer waits", func(t *testing.T) {
		f, id := pendingGateAnswer(t)
		if err := f.s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE contract_run SET state = 'running'`)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.LoadSupervisorGateAnswer(ctx, id, "ext-1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("err = %v, want not found", err)
		}
	})
}

// delegatesGateToSupervisor は、ゲートの名前を読まず、印（delegate_inputs）とモードだけで決める。
func TestDelegatesGateToSupervisor(t *testing.T) {
	t.Parallel()
	flow := &Connector{Form: ConnectorFormFlow}
	j := &svRouter{}
	delegated := &AgentDeclaration{Autonomy: AutonomyDelegated, Supervisor: true}
	dev, human := deviationAction("X"), humanReviewAction()
	if !delegatesGateToSupervisor(flow, &dev, j, delegated) {
		t.Error("a marked human gate in delegated mode must be delegated")
	}
	if delegatesGateToSupervisor(flow, &human, j, delegated) {
		t.Error("an unmarked human gate must not be delegated")
	}
	if delegatesGateToSupervisor(flow, &dev, nil, delegated) {
		t.Error("without a judgment invoker the gate must not be delegated")
	}
	for _, d := range []*AgentDeclaration{{Autonomy: AutonomyStandard, Supervisor: true}, {Autonomy: AutonomyCautious}, {Supervisor: false}, nil} {
		if delegatesGateToSupervisor(flow, &dev, j, d) {
			t.Errorf("decl %+v: must not be delegated", d)
		}
	}
	if delegatesGateToSupervisor(&Connector{Form: ConnectorFormCLI}, &dev, j, delegated) {
		t.Error("a cli connector must not delegate")
	}
	budget := dev
	budget.Budget = &ContractBudgetStop{Step: "s"}
	if delegatesGateToSupervisor(flow, &budget, j, delegated) {
		t.Error("a budget gate must not be delegated")
	}
}

// レビュー指摘への修正: 関門を解くコマンドの失敗は、flow approve の案内つき・失敗の理由が先頭のオーナーの保留で、判断した待ちに結び付く
// （オーナーの回答で --owner-hold が解ける）。止まり方は付けず、SV には渡さない。
func TestDelegatedGate_CommandFailureHoldIsTheOwnersWithTheGuide(t *testing.T) {
	t.Parallel()
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	f.client.resumeFn = func([]string) ContractLaunchOutput {
		return ContractLaunchOutput{Result: RunResultErrored, ErrorSummary: "boom"}
	}
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}}
	f.pollGate(t, r)
	q := f.hold(t, "question")
	if first := strings.SplitN(q, "\n", 2)[0]; !strings.Contains(first, "flow approve --supervisor-action") || !strings.Contains(first, "boom") {
		t.Errorf("first line = %q, want the failure reason first", first)
	}
	if !strings.Contains(q, "flywheel flow approve --workspace") || !strings.Contains(q, "選択肢を選んで回答") {
		t.Errorf("the hold lacks the flow approve guide:\n%s", q)
	}
	if strings.Contains(q, "保留への答えを返す resume が失敗した") {
		t.Errorf("the hold uses the resume-failed text:\n%s", q)
	}
	if f.hold(t, "stop_kind") != "" {
		t.Errorf("stop_kind = %q, want none (an owner hold the supervisor does not take)", f.hold(t, "stop_kind"))
	}
	if linked := f.queryString(t, `SELECT wait_hold_id FROM contract_run`); !linked.Valid {
		t.Errorf("the hold is not tied to the gate wait (wait_hold_id is NULL)")
	}
	f.pollGate(t, r)
	if len(r.svSeen) != 1 {
		t.Errorf("SV calls = %d, want 1 (not called again while the hold stays)", len(r.svSeen))
	}
}

// 関門を解くコマンドへは、SV が見た関門が開いた時刻（requested_action.gate_opened_at）を渡す。
func TestDelegatedGate_PassesTheOpenedAtOfTheGateTheSupervisorSaw(t *testing.T) {
	t.Parallel()
	ra := deviationAction("REPORT")
	ra.GateOpenedAt = "2026-12-15T01:02:03.456Z"
	f := delegatedGateFixture(t, ra)
	f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}})
	if len(f.client.resumes) != 1 || !containsPair(f.client.resumes[0], "--gate-opened-at", "2026-12-15T01:02:03.456Z") {
		t.Errorf("approve commands = %v, want --gate-opened-at with the opened time", f.client.resumes)
	}
}

// 断られた後に読んだ待ちが、判断した関門と別の関門（別の逸脱の待ち・同じ関門の開き直し）に替わっているときは、その関門を保留にしない
// （任せる入力を持つ関門は、次の周で SV が受ける）。
func TestDelegatedGate_RefusedAndNowAtAnotherGateMakesNoHold(t *testing.T) {
	t.Parallel()
	for name, other := range map[string]ContractRequestedAction{
		"another deviation gate": deviationAction("OTHER"),
		"the same gate reopened": func() ContractRequestedAction {
			a := deviationAction("REPORT")
			a.GateOpenedAt = "2026-12-15T09:00:00.000Z"
			return a
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			ra := deviationAction("REPORT")
			ra.GateOpenedAt = "2026-12-15T01:00:00.000Z"
			f := delegatedGateFixture(t, ra)
			f.client.resumeFn = func([]string) ContractLaunchOutput { return gateResolvedOut(ContractStateWaiting, false, &other) }
			f.pollGate(t, &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis))}})
			if n := f.actionCount(t, `result = 'rejected' AND reject_reason = 'state_changed'`); n != 1 {
				t.Errorf("rejected records = %d, want 1", n)
			}
			if f.count(t, `SELECT COUNT(*) FROM hold`) != 0 || f.status(t, f.cid) != StatusInProgress {
				t.Errorf("holds = %d status = %s, want no hold", f.count(t, `SELECT COUNT(*) FROM hold`), f.status(t, f.cid))
			}
		})
	}
}

// SV が上げた保留に、選択肢でない自由な文で答えて関門が解けなかったとき、同じ関門の待ちを SV へ渡し直さず、オーナーの保留を立て直す。
func TestDelegatedGate_UnusableOwnerAnswerRaisesTheOwnerHoldAgainNotTheSupervisor(t *testing.T) {
	fixedActor(t, "alice")
	f := delegatedGateFixture(t, deviationAction("REPORT"))
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(gateAnswerJSON("follow-decision", "進める", gateBasis)), svJSON(svEscalateJSON())}} // 尽きるまで末尾から返す
	f.pollGate(t, r)
	if f.count(t, `SELECT COUNT(*) FROM hold`) != 1 || len(r.svSeen) != 1 {
		t.Fatalf("holds = %d SV calls = %d, want the escalated hold after one call", f.count(t, `SELECT COUNT(*) FROM hold`), len(r.svSeen))
	}
	f.client.queue = []ContractLaunchOutput{waitingOut(func() *ContractRequestedAction { a := deviationAction("REPORT"); return &a }(), nil)}
	if _, _, err := answerWith(t, f.s, f.cid, "ターミナルで解いた", "", false); err != nil {
		t.Fatal(err)
	}
	reps := f.pollGate(t, r)
	if len(r.svSeen) != 1 || len(f.client.resumes) != 0 {
		t.Errorf("SV calls = %d approve commands = %v, want 1 and none", len(r.svSeen), f.client.resumes)
	}
	if len(reps) != 1 || !reps[0].Held || f.count(t, `SELECT COUNT(*) FROM hold`) != 2 {
		t.Fatalf("reports = %+v holds = %d, want a second (owner) hold", reps, f.count(t, `SELECT COUNT(*) FROM hold`))
	}
	if q := f.hold(t, "question"); !strings.Contains(q, "flywheel flow approve --workspace") {
		t.Errorf("the new hold lacks the flow approve guide:\n%s", q)
	}
	f.pollGate(t, r)
	if len(r.svSeen) != 1 {
		t.Errorf("SV calls = %d, want 1 (the owner hold stays)", len(r.svSeen))
	}
}

// startGate は開始応答そのものに待ちを載せる。次の状態確認でも既定では同じ待ちを返す。
func (f *contractFixture) startGate(t *testing.T, ra ContractRequestedAction, j JudgmentInvoker) *ContractRunReport {
	t.Helper()
	f.client.startOut = waitingOut(&ra, nil)
	rep, err := f.s.StartContractDelegation(context.Background(), ContractStartInput{
		ChallengeID: f.cid, ConnectorID: "tool", AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client,
		CycleID: f.cycle(t, 300), MaxBudgetUSD: 5, Reconcile: f.branches, Judgment: j,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.State != ContractStateWaiting || rep.ExternalRunID != "ext-1" || len(f.client.statuses) != 0 {
		t.Fatalf("start = %+v, status calls = %v", rep, f.client.statuses)
	}
	f.client.queue = []ContractLaunchOutput{waitingOut(&ra, nil)}
	return rep
}

func startDeviation(t *testing.T, gate string, previous int, output string) (*contractFixture, *svRouter) {
	t.Helper()
	f := contractSVFixture(t, flowOneRepoConnectorsJSON(""))
	f.agent.Autonomy = AutonomyDelegated
	f.writeFile(t, gateBasis, `{"type":"step"}`)
	for range previous {
		f.insertAnswerAction(t, ActionExecuted)
	}
	ra := deviationAction("REPORT")
	ra.Text = strings.Replace(ra.Text, "design-deviation", gate, 1)
	r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(output)}}
	rep := f.startGate(t, ra, r)
	if holds := f.count(t, `SELECT COUNT(*) FROM hold`); rep.Held || holds != 0 || f.status(t, f.cid) != StatusInProgress {
		t.Fatalf("start: Held = %v, holds = %d, status = %s, want false, 0, in_progress", rep.Held, holds, f.status(t, f.cid))
	}
	if len(r.svSeen) != 0 || len(f.client.resumes) != 0 || f.count(t, `SELECT COUNT(*) FROM supervisor_action`) != int64(previous) ||
		f.count(t, `SELECT COUNT(*) FROM provisional_decision`) != 0 {
		t.Fatal("start must not invoke SV, approve, record an action or create a provisional decision")
	}
	f.client.resumeOut = gateResolvedOut(ContractStateRunning, true, nil)
	return f, r
}

// AC-575bf786・855c9d56・08d70c2e・3dccf420: 開始時の保留を見送り、次の状態確認で SV が先に判断する。
func TestDelegatedGate_StartWaitResolvesOnNextPoll(t *testing.T) {
	t.Parallel()
	for _, gate := range []string{"design-deviation", "implement-deviation"} {
		t.Run(gate, func(t *testing.T) {
			f, r := startDeviation(t, gate, 0, gateAnswerJSON("follow-decision", "範囲を変えず案 A で進める", gateBasis))
			f.client.onResume = func() {
				if f.actionCount(t, `hand = 'answer' AND result = 'pending'`) != 1 || f.count(t, `SELECT COUNT(*) FROM provisional_decision`) != 0 {
					t.Error("approve must see one pending answer and no provisional decision")
				}
			}
			f.pollGate(t, &callbackJudgment{inner: r, onSV: func() {
				if len(f.client.statuses) != 1 || f.count(t, `SELECT COUNT(*) FROM hold`) != 0 {
					t.Error("SV must run after status and before any hold")
				}
			}})
			if len(r.svSeen) != 1 || len(f.client.resumes) != 1 || !containsPair(f.client.resumes[0], "flow", "approve") {
				t.Fatalf("SV calls = %d, approve = %v", len(r.svSeen), f.client.resumes)
			}
			if f.count(t, `SELECT COUNT(*) FROM hold`) != 0 || f.count(t, `SELECT COUNT(*) FROM provisional_decision`) != 1 ||
				f.count(t, `SELECT COUNT(*) FROM provisional_decision p JOIN supervisor_action a ON a.id = p.supervisor_action_id
					WHERE a.result = 'executed' AND a.hand = 'answer' AND p.decision = 'follow-decision' AND p.by_recommendation = 0`) != 1 {
				t.Error("want one provisional decision for the executed answer, without recommendation or hold")
			}
		})
	}
}

func TestDelegatedGate_StartWaitEscalatesOnlyOnce(t *testing.T) {
	t.Parallel()
	for _, gate := range []string{"design-deviation", "implement-deviation"} {
		t.Run(gate, func(t *testing.T) {
			f, r := startDeviation(t, gate, 0, svEscalateJSON())
			f.pollGate(t, &callbackJudgment{inner: r, onSV: func() {
				if f.count(t, `SELECT COUNT(*) FROM hold`) != 0 {
					t.Error("owner hold before SV escalation")
				}
			}})
			if len(r.svSeen) != 1 || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 || !strings.Contains(f.lastQuestion(t), "flywheel flow approve") {
				t.Fatal("want one guided owner hold after SV escalation")
			}
			f.pollGate(t, r)
			if len(r.svSeen) != 1 || f.count(t, `SELECT COUNT(*) FROM hold`) != 1 || len(f.client.resumes) != 0 || f.count(t, `SELECT COUNT(*) FROM provisional_decision`) != 0 {
				t.Error("must keep the same hold without retry or approval")
			}
		})
	}
}

func TestDelegatedGate_StartWaitUsesCurrentStatusAndMode(t *testing.T) {
	t.Parallel()
	review := humanReviewAction()
	for _, tc := range []struct {
		name       string
		mode       AutonomyMode
		noJudgment bool
		next       ContractLaunchOutput
		wantHold   bool
	}{
		{"resolved", AutonomyDelegated, false, contractOut(ContractStateRunning, nil, nil), false},
		{"review-human", AutonomyDelegated, false, waitingOut(&review, nil), true},
		{"standard", AutonomyStandard, false, ContractLaunchOutput{}, true},
		{"cautious", AutonomyCautious, false, ContractLaunchOutput{}, true},
		{"no judgment", AutonomyDelegated, true, ContractLaunchOutput{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, r := startDeviation(t, "design-deviation", 0, svEscalateJSON())
			f.agent.Autonomy = tc.mode
			var j JudgmentInvoker = r
			if tc.noJudgment {
				j = nil
			}
			if tc.next.Status != nil {
				f.client.queue = []ContractLaunchOutput{tc.next}
			}
			reps := f.pollGate(t, j)
			if len(reps) != 1 || reps[0].Held != tc.wantHold || len(r.svSeen) != 0 || len(f.client.resumes) != 0 || f.count(t, `SELECT COUNT(*) FROM provisional_decision`) != 0 {
				t.Fatalf("poll = %+v, SV calls = %d, resumes = %v", reps, len(r.svSeen), f.client.resumes)
			}
			if tc.next.Status != nil && tc.wantHold && !strings.Contains(f.lastQuestion(t), review.Text) {
				t.Error("hold must describe the current review gate")
			}
		})
	}
}

// AC-9cdd8d33・69c6cc81・4900768e: 開始応答でも、委譲できない待ちは直ちに人へ回す。
func TestDelegatedGate_StartWaitRouting(t *testing.T) {
	t.Parallel()
	flow := flowOneRepoConnectorsJSON("")
	marked := deviationAction("REPORT")
	unmarked, empty := marked, marked
	unmarked.DelegateInputs = nil
	empty.DelegateInputs = []string{}
	for _, tc := range []struct {
		name       string
		mode       AutonomyMode
		supervisor bool
		noJudgment bool
		connectors string
		action     ContractRequestedAction
		wantSV     bool
	}{
		{"standard", AutonomyStandard, true, false, flow, marked, false},
		{"cautious", AutonomyCautious, true, false, flow, marked, false},
		{"implicit cautious", "", false, false, flow, marked, false},
		{"no judgment", AutonomyDelegated, true, true, flow, marked, false},
		{"unmarked", AutonomyDelegated, true, false, flow, unmarked, false},
		{"empty", AutonomyDelegated, true, false, flow, empty, false},
		{"review-human", AutonomyDelegated, true, false, flow, humanReviewAction(), false},
		{"cli", AutonomyDelegated, true, false, contractConnectorsJSON, marked, false},
		{"explicit delegated", AutonomyDelegated, false, false, flow, marked, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := contractSVFixture(t, tc.connectors)
			f.agent.Autonomy, f.agent.Supervisor = tc.mode, tc.supervisor
			r := &svRouter{svOut: []JudgmentLaunchOutput{svJSON(svEscalateJSON())}}
			var j JudgmentInvoker = r
			if tc.noJudgment {
				j = nil
			}
			rep := f.startGate(t, tc.action, j)
			holds := f.count(t, `SELECT COUNT(*) FROM hold`)
			if len(r.svSeen) != 0 || len(f.client.resumes) != 0 || f.count(t, `SELECT COUNT(*) FROM provisional_decision`) != 0 {
				t.Fatal("unexpected SV call, approval or provisional decision at start")
			}
			if tc.wantSV {
				if rep.Held || holds != 0 {
					t.Fatal("explicit delegated mode must take precedence over supervisor=false")
				}
				f.pollGate(t, r)
				if len(r.svSeen) != 1 {
					t.Errorf("SV calls = %d, want 1", len(r.svSeen))
				}
				return
			}
			if !rep.Held || holds != 1 || f.status(t, f.cid) != StatusAwaitingHuman {
				t.Fatalf("start: Held = %v, holds = %d, want owner hold", rep.Held, holds)
			}
			if tc.connectors == flow && !strings.Contains(f.lastQuestion(t), "flywheel flow approve") {
				t.Error("missing flow approve guide")
			}
		})
	}
}

// AC-2edeae2c・678260a6: 開始応答の受信は課題の再開回数に含めない。
func TestDelegatedGate_StartWaitDoesNotConsumeAnswerLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		previous  int
		wantCalls int
		wantHolds int64
	}{
		{previous: 2, wantCalls: 1, wantHolds: 0},
		{previous: 3, wantCalls: 0, wantHolds: 1},
	} {
		f, r := startDeviation(t, "implement-deviation", tc.previous, gateAnswerJSON("follow-decision", "案 A で進める", gateBasis))
		f.pollGate(t, r)
		if f.actionCount(t, `result = 'executed' AND hand = 'answer'`) != 3 || len(r.svSeen) != tc.wantCalls || len(f.client.resumes) != tc.wantCalls {
			t.Fatalf("after %d answers: SV calls = %d, approvals = %d, want 3 executed answers in total", tc.previous, len(r.svSeen), len(f.client.resumes))
		}
		if holds := f.count(t, `SELECT COUNT(*) FROM hold`); holds != tc.wantHolds || (tc.wantHolds == 1 && !strings.HasPrefix(f.lastQuestion(t), supervisorAnswerLimitNotice)) {
			t.Errorf("after %d answers: holds = %d, want limit notice only after 3 answers", tc.previous, holds)
		}
	}
}
