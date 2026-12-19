package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// #1793: 状態の確認で保存する run.output を、状態・要約・要求・成果物・識別・費用と今のステップだけに絞る。

func rawStep(seq int, ended *string) map[string]any {
	return map[string]any{
		"seq": seq, "step": "s", "kind": "agent", "attempt": 1, "state": "running", "outcome": nil,
		"started_at": "2026-01-01T00:00:00Z", "ended_at": ended, "cost_usd": nil, "cost_unknown": false, "model": nil, "models_used": []string{},
	}
}

// observationRaw は、契約の出力の生の JSON（全ステップの履歴と図つき）を組み立てる。
func observationRaw(t *testing.T, steps []map[string]any) []byte {
	t.Helper()
	raw := map[string]any{
		"contract_version": 1, "run_id": "ext-1", "state": "running", "summary": "changed summary",
		"requested_action": nil, "artifacts": []map[string]any{{"kind": "pr", "ref": "https://example.test/pr/1"}},
		"cost_usd": 1.5, "facts": map[string]string{"a": "b"}, "flow": "ticket",
		"definition": map[string]string{"source": "builtin", "sha256": "abc"},
		"graph":      sampleGraph(),
	}
	if steps != nil {
		raw["steps"] = steps
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func contractStepsOf(seqs []int, endedFrom int) []ContractStep {
	var out []ContractStep
	for i, seq := range seqs {
		i := i
		out = append(out, stepOf(seq, "finished", func(s *ContractStep) {
			if i < endedFrom {
				s.EndedAt = strPtr("2026-01-01T00:01:00Z")
			} else {
				s.State = "running"
			}
		}))
	}
	return out
}

// pollRaw は、変化ありの確認 1 回（raw を標準出力、status を正規化した結果として渡す）を回し、その run の output を返す。
func (f *contractFixture) pollRaw(t *testing.T, raw []byte, steps []ContractStep) string {
	t.Helper()
	c := 1.5
	out := contractOut(ContractStateRunning, &c, func(st *ContractStatus) {
		st.Summary = "changed summary"
		st.Graph = sampleGraph()
		st.Flow = strPtr("ticket")
		st.Steps = steps
	})
	out.RawOutput = raw
	f.client.queue = []ContractLaunchOutput{out}
	f.poll(t)
	rows := f.contractRunRows(t)
	last := rows[len(rows)-1]
	if last.unchanged != 0 {
		t.Fatalf("the observation must be a change: %+v", last)
	}
	return last.output.String
}

func decodeOutput(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("output is not a JSON object: %q: %v", s, err)
	}
	return m
}

func outputStepSeqs(t *testing.T, m map[string]json.RawMessage) []int {
	t.Helper()
	var steps []struct {
		Seq int `json:"seq"`
	}
	if err := json.Unmarshal(m["steps"], &steps); err != nil {
		t.Fatalf("steps: %v", err)
	}
	var seqs []int
	for _, s := range steps {
		seqs = append(seqs, s.Seq)
	}
	return seqs
}

func TestPollContractRuns_ChangedObservationKeepsOnlyTheFieldsAndRunningSteps(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	done := strPtr("2026-01-01T00:01:00Z")
	raw := observationRaw(t, []map[string]any{rawStep(1, done), rawStep(2, done), rawStep(3, nil)})
	out := f.pollRaw(t, raw, contractStepsOf([]int{1, 2, 3}, 2))

	m := decodeOutput(t, out)
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	want := map[string]bool{"contract_version": true, "run_id": true, "state": true, "summary": true, "requested_action": true, "artifacts": true, "cost_usd": true, "steps": true}
	if len(m) != len(want) {
		t.Fatalf("output keys = %v, want exactly %v", keys, want)
	}
	for k := range want {
		if _, ok := m[k]; !ok {
			t.Fatalf("output lacks %q: %s", k, out)
		}
	}
	if got := outputStepSeqs(t, m); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("steps seqs = %v, want only the running one [3]", got)
	}
	var summary string
	if err := json.Unmarshal(m["summary"], &summary); err != nil || summary != "changed summary" {
		t.Fatalf("summary = %q (%v)", summary, err)
	}
	if strings.Contains(out, "graph") || strings.Contains(out, "definition") {
		t.Fatalf("output must not carry graph/definition: %s", out)
	}

	// 全ステップと図は、別の表に今どおり保存される。
	if n := f.count(t, `SELECT COUNT(*) FROM contract_run_step`); n != 3 {
		t.Fatalf("contract_run_step rows = %d, want 3 (all steps)", n)
	}
	if g := f.delegateGraph(t); g == nil || !reflect.DeepEqual(*g, *sampleGraph()) {
		t.Fatalf("definition_graph = %+v, want the sample graph", g)
	}
}

func TestPollContractRuns_ChangedObservationKeepsEveryRunningStep(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	done := strPtr("2026-01-01T00:01:00Z")
	raw := observationRaw(t, []map[string]any{rawStep(1, done), rawStep(2, nil), rawStep(3, nil)})
	out := f.pollRaw(t, raw, contractStepsOf([]int{1, 2, 3}, 1))
	if got := outputStepSeqs(t, decodeOutput(t, out)); !reflect.DeepEqual(got, []int{2, 3}) {
		t.Fatalf("steps seqs = %v, want all unfinished [2 3]", got)
	}
}

func TestPollContractRuns_ChangedObservationKeepsOnlyTheLastStepWhenAllFinished(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	done := strPtr("2026-01-01T00:01:00Z")
	// 配列の順と seq の大小を一致させない（seq が最大のものを残す）。
	raw := observationRaw(t, []map[string]any{rawStep(2, done), rawStep(3, done), rawStep(1, done)})
	out := f.pollRaw(t, raw, contractStepsOf([]int{2, 3, 1}, 3))
	if got := outputStepSeqs(t, decodeOutput(t, out)); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("steps seqs = %v, want only the max seq [3]", got)
	}
}

func TestPollContractRuns_ChangedObservationWithoutStepsCreatesNoStepsField(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	out := f.pollRaw(t, observationRaw(t, nil), nil)
	m := decodeOutput(t, out)
	if _, ok := m["steps"]; ok {
		t.Fatalf("steps field must not be created: %s", out)
	}
	if _, ok := m["summary"]; !ok {
		t.Fatalf("summary is missing: %s", out)
	}
}

func TestPollContractRuns_SlimOutputStillGivesTheSummaryToJ5(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	done := strPtr("2026-01-01T00:01:00Z")
	f.pollRaw(t, observationRaw(t, []map[string]any{rawStep(1, done), rawStep(2, nil)}), contractStepsOf([]int{1, 2}, 1))
	rows := f.contractRunRows(t)
	last := rows[len(rows)-1].id
	var run *runRow
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		id, ok := parseRunID(last)
		if !ok {
			t.Fatalf("bad run id %q", last)
		}
		var err error
		run, err = loadRunByID(context.Background(), tx, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	section := formatDelegationReportSection(&j5Context{LastDelegate: run})
	if !strings.Contains(section, "changed summary") || strings.Contains(section, "要約（summary）も読めなかった") {
		t.Fatalf("J5 section must read the summary from the slim output: %q", section)
	}
}

func TestPollContractRuns_UnreadableOutputIsStoredRaw(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	// 成功で status があっても、生の出力が JSON のオブジェクトとして読めなければ生のまま。
	garbage := []byte("not json {")
	out := contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.Summary = "changed" })
	out.RawOutput = garbage
	f.client.queue = []ContractLaunchOutput{out}
	f.poll(t)
	// malformed・errored の結果（status 無し）も生のまま。
	for _, res := range []RunResult{RunResultMalformed, RunResultErrored} {
		f.client.queue = []ContractLaunchOutput{{Result: res, RawOutput: []byte(`{"graph":{"steps":[]},"state":"running"}`), ErrorSummary: "bad"}}
		f.poll(t)
	}
	rows := f.contractRunRows(t)
	got := rows[len(rows)-3:]
	if got[0].output.String != string(garbage) {
		t.Fatalf("unreadable output = %q, want raw", got[0].output.String)
	}
	for _, r := range got[1:] {
		if r.output.String != `{"graph":{"steps":[]},"state":"running"}` {
			t.Fatalf("failed call output = %q, want raw", r.output.String)
		}
	}
}

// slimmedOutputOK は、保存された run.output が図と終わったステップを持たず、動いているステップだけを残していることを確かめる。
func slimmedOutputOK(t *testing.T, what, out string, wantSeqs []int) {
	t.Helper()
	m := decodeOutput(t, out)
	if strings.Contains(out, "graph") || strings.Contains(out, "definition") || strings.Contains(out, `"facts"`) {
		t.Fatalf("%s: output must not carry the graph: %s", what, out)
	}
	if got := outputStepSeqs(t, m); !reflect.DeepEqual(got, wantSeqs) {
		t.Fatalf("%s: steps seqs = %v, want %v", what, got, wantSeqs)
	}
	if _, ok := m["summary"]; !ok {
		t.Fatalf("%s: summary is missing: %s", what, out)
	}
}

func TestStartContractDelegation_OutputIsSlimmedAndTheRecordsKeepTheGraphAndSteps(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	done := strPtr("2026-01-01T00:01:00Z")
	raw := observationRaw(t, []map[string]any{rawStep(1, done), rawStep(2, done), rawStep(3, nil)})
	start := contractOut(ContractStateRunning, nil, func(st *ContractStatus) {
		st.Graph = sampleGraph()
		st.Steps = contractStepsOf([]int{1, 2, 3}, 2)
	})
	start.RawOutput = raw
	f.client.startOut = start
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	rows := f.contractRunRows(t)
	slimmedOutputOK(t, "start", rows[0].output.String, []int{3})
	// 図と全ステップは、開始 1 回だけで終わる場合も契約の実行の記録から読める。
	if n := f.count(t, `SELECT COUNT(*) FROM contract_run_step`); n != 3 {
		t.Fatalf("contract_run_step rows = %d, want 3", n)
	}
	if g := f.delegateGraph(t); g == nil || !reflect.DeepEqual(*g, *sampleGraph()) {
		t.Fatalf("definition_graph = %+v, want the sample graph", g)
	}
}

func TestCancelOpenContractRuns_OutputIsSlimmed(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	done := strPtr("2026-01-01T00:01:00Z")
	raw := observationRaw(t, []map[string]any{rawStep(1, done), rawStep(2, done), rawStep(3, nil)})
	c := contractOut(ContractStateCancelled, nil, func(st *ContractStatus) { st.Graph = sampleGraph() })
	c.RawOutput = raw
	f.client.cancelOut = c
	if _, err := f.s.CancelOpenContractRuns(context.Background(), ContractCancelInput{
		ChallengeID: f.cid, AgentDecl: f.agent, ConnDecl: f.conn, Client: f.client,
	}); err != nil {
		t.Fatal(err)
	}
	rows := f.contractRunRows(t)
	slimmedOutputOK(t, "cancel", rows[len(rows)-1].output.String, []int{3})
}

// 別のプロセスが先に契約の実行を終えていても、読めた出力は絞る。契約の実行の記録（状態・要約）は変えない。
func TestPollContractRuns_AlreadyFinishedRunStillSlimsTheOutputAndKeepsTheRecord(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.onStatus = func() {
		if _, err := f.exec(`UPDATE contract_run SET state = 'succeeded', summary = 'finished elsewhere', ended_at = ?`, formatTimestamp(f.s.currentTime())); err != nil {
			t.Error(err)
		}
	}
	done := strPtr("2026-01-01T00:01:00Z")
	raw := observationRaw(t, []map[string]any{rawStep(1, done), rawStep(2, nil)})
	out := contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.Summary = "changed summary" })
	out.RawOutput = raw
	f.client.queue = []ContractLaunchOutput{out}
	f.poll(t)
	rows := f.contractRunRows(t)
	slimmedOutputOK(t, "finished elsewhere", rows[len(rows)-1].output.String, []int{2})
	state, summary, _, _ := f.contractRow(t)
	if state != "succeeded" || summary != "finished elsewhere" {
		t.Fatalf("contract_run = %q %q, want it unchanged by the late call", state, summary)
	}
}

// 値の検査を通らなかった出力（版・run_id の違い）と失敗した呼び出しは、バイト単位で生のまま残す。
func TestPollContractRuns_InvalidAndFailedOutputsAreStoredByteForByte(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	var want []string
	push := func(o ContractLaunchOutput, raw string) {
		o.RawOutput = []byte(raw)
		want = append(want, raw)
		f.client.queue = []ContractLaunchOutput{o}
		f.poll(t)
	}
	badVersion := contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.ContractVersion = 99 })
	push(badVersion, "{\"contract_version\":99,\"graph\":{\"steps\":[]},\"state\":\"running\"}\n")
	otherRun := contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.RunID = "other" })
	push(otherRun, "{ \"run_id\": \"other\", \"graph\": {}, \"state\": \"running\" }")
	for _, res := range []RunResult{RunResultTimedOut, RunResultErrored, RunResultMalformed} {
		push(ContractLaunchOutput{Result: res, ErrorSummary: "bad"}, "{\"graph\":{},\"x\":\" \"}\n")
	}
	rows := f.contractRunRows(t)
	got := rows[len(rows)-len(want):]
	for i, w := range want {
		if got[i].output.String != w {
			t.Fatalf("output[%d] = %q, want byte-for-byte %q", i, got[i].output.String, w)
		}
	}
}

func TestSlimObservationOutput_Rules(t *testing.T) {
	t.Parallel()
	if _, ok := slimObservationOutput([]byte(`[1]`)); ok {
		t.Fatal("a non-object must not be slimmed")
	}
	if _, ok := slimObservationOutput([]byte(`null`)); ok {
		t.Fatal("null must not be slimmed")
	}
	// steps が配列でなければ steps の欄は作らない。
	got, ok := slimObservationOutput([]byte(`{"state":"running","steps":"x","graph":{}}`))
	if !ok || got != `{"state":"running"}` {
		t.Fatalf("got %q ok=%v", got, ok)
	}
	// steps が空の配列なら、空のまま。
	got, ok = slimObservationOutput([]byte(`{"state":"running","steps":[]}`))
	if !ok || got != `{"state":"running","steps":[]}` {
		t.Fatalf("got %q ok=%v", got, ok)
	}
}

// richOut は、図と終わったステップ 2 つ・動いているステップ 1 つを持つ契約の出力（生の JSON と正規化した結果）を返す。
func richOut(t *testing.T, state ContractState, mut func(st *ContractStatus)) ContractLaunchOutput {
	t.Helper()
	done := strPtr("2026-01-01T00:01:00Z")
	steps := []map[string]any{rawStep(1, done), rawStep(2, done), rawStep(3, nil)}
	if state == ContractStateSucceeded {
		steps[2] = rawStep(3, done)
	}
	out := contractOut(state, nil, func(st *ContractStatus) {
		st.Graph = sampleGraph()
		st.Steps = contractStepsOf([]int{1, 2, 3}, 2)
		if mut != nil {
			mut(st)
		}
	})
	raw := map[string]any{}
	if err := json.Unmarshal(observationRaw(t, steps), &raw); err != nil {
		t.Fatal(err)
	}
	raw["state"] = string(state)
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	out.RawOutput = b
	return out
}

// lastContractRunOutput は、flywheel の契約の run のうち最後のものの保存された出力を返す。
func lastContractRunOutput(t *testing.T, s *Store) string {
	t.Helper()
	var out sql.NullString
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT output FROM run WHERE kind = 'contract' ORDER BY id DESC LIMIT 1`).Scan(&out)
	}); err != nil {
		t.Fatal(err)
	}
	return out.String
}

func TestContractResume_OutputIsSlimmed(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	f.client.startOut = contractOut(ContractStateRunning, nil, nil)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
		st.RequestedAction = &ContractRequestedAction{Kind: "answer", Decider: "parent", Text: "どうする"}
	})}
	f.poll(t)
	f.answerHold(t, "進めて")
	f.client.resumeOut = richOut(t, ContractStateRunning, nil)
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateWaiting, nil, nil)}
	f.poll(t)
	if len(f.client.resumes) != 1 {
		t.Fatalf("resumes = %v, want 1", f.client.resumes)
	}
	var found bool
	for _, r := range f.contractRunRows(t) {
		if strings.Contains(r.output.String, `"steps"`) && !strings.Contains(r.output.String, "graph") {
			if got := outputStepSeqs(t, decodeOutput(t, r.output.String)); reflect.DeepEqual(got, []int{3}) {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("no slimmed resume output among %+v", f.contractRunRows(t))
	}
	if n := f.count(t, `SELECT COUNT(*) FROM contract_run_step`); n != 3 {
		t.Fatalf("contract_run_step rows = %d, want 3", n)
	}
}

// 開始の応答だけで契約の実行が終わり、後の状態の確認が 1 回も無くても、図と全ステップは契約の実行の記録に残る。
func TestStartContractDelegation_TerminalStartOutputIsSlimmedAndRecordsKeepTheHistory(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	f.client.startOut = richOut(t, ContractStateSucceeded, nil)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	if len(f.client.statuses) != 0 {
		t.Fatalf("statuses = %v, want none", f.client.statuses)
	}
	out := lastContractRunOutput(t, f.s)
	if strings.Contains(out, "graph") {
		t.Fatalf("output carries the graph: %s", out)
	}
	if got := outputStepSeqs(t, decodeOutput(t, out)); !reflect.DeepEqual(got, []int{3}) {
		t.Fatalf("steps seqs = %v, want only the latest [3]", got)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM contract_run_step`); n != 3 {
		t.Fatalf("contract_run_step rows = %d, want 3", n)
	}
	if g := f.delegateGraph(t); g == nil || !reflect.DeepEqual(*g, *sampleGraph()) {
		t.Fatalf("definition_graph = %+v, want the sample graph", g)
	}
}

func TestReflectRequest_StartAndStageReadOutputsAreSlimmed(t *testing.T) {
	t.Parallel()
	f, _ := newUpFixture(t, upConnectorsJSON())
	f.client.startOut = richOut(t, ContractStateRunning, nil)
	f.runDelegationStage(t, nil)
	if len(f.reflectStarts()) != 1 {
		t.Fatalf("reflect starts = %v, want 1", f.client.starts)
	}
	out := lastContractRunOutput(t, f.s)
	if strings.Contains(out, "graph") || !reflect.DeepEqual(outputStepSeqs(t, decodeOutput(t, out)), []int{3}) {
		t.Fatalf("reflect start output not slimmed: %s", out)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM contract_run_step`); n != 3 {
		t.Fatalf("contract_run_step rows = %d, want 3", n)
	}

	// 反映の段が読む状態の確認。
	f.client.echoRunning = false
	before := len(f.contractRunRows(t))
	f.readWith(t, richOut(t, ContractStateRunning, func(st *ContractStatus) { st.Summary = "changed" }))
	if len(f.contractRunRows(t)) != before+1 {
		t.Fatalf("the stage read recorded no new contract run")
	}
	out = lastContractRunOutput(t, f.s)
	if strings.Contains(out, "graph") || !reflect.DeepEqual(outputStepSeqs(t, decodeOutput(t, out)), []int{3}) {
		t.Fatalf("reflect stage read output not slimmed: %s", out)
	}
}

func TestStartSpecDraft_OutputIsSlimmed(t *testing.T) {
	t.Parallel()
	f := newSDSFixture(t)
	f.client.startOut = richOut(t, ContractStateRunning, nil)
	f.record(t, "a", SpecDraft{})
	f.delegate(t, 100)
	if len(f.client.starts) != 1 {
		t.Fatalf("starts = %v, want 1", f.client.starts)
	}
	out := lastContractRunOutput(t, f.s)
	if strings.Contains(out, "graph") || !reflect.DeepEqual(outputStepSeqs(t, decodeOutput(t, out)), []int{3}) {
		t.Fatalf("spec draft start output not slimmed: %s", out)
	}
}
