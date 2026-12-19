package core

// docs/features/plan-flow-selection.md（S1）: 選択（宣言の plan: false）を変えても、承認済みの計画・承認待ちの計画・回答待ちのタスクの追加・
// 動いている作業は、計画のときのフローのまま進むこと。個別の付け替えと、壊れたフローの保留も同じ前提で確かめる。実ストア・偽の契約のコマンドで行う。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// planFlowTwoOps は、操作 impl（ticket）と light（ticket-light）を持つ form: flow の宣言の JSON。planImpl・planLight は各操作の plan のキー
// （例: `, "plan": false`。空なら省略）。
func planFlowTwoOps(planImpl, planLight string) string {
	js := strings.Replace(flowOneRepoConnectorsJSON(""),
		`"operations": [{"id": "impl", "flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr"}`,
		`"operations": [{"id": "impl", "flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr"`+planImpl+`}, `+
			`{"id": "light", "flow": "ticket-light", "interactive": false, "child_may_decide": true, "artifacts": "pr"`+planLight+`}`, 1)
	return js
}

func (f *contractFixture) replaceDeclaration(t *testing.T, js string) {
	t.Helper()
	d, err := parseConnectorsDeclaration([]byte(js))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := d.validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	f.conn = d
}

func lastArg(cmd []string) string { return cmd[len(cmd)-1] }

// 承認済みの計画の未着手のタスクは、そのフローを選択から外した後も、計画のときのフローで始まる（承認済みの計画の検査し直しは plan を見ない）。
func TestPlanFlow_ApprovedPlanStartsWithThePlannedFlowAfterItLeftTheSelection(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, planFlowTwoOps("", ""))
	if _, err := f.exec(`UPDATE task SET planned_flow = 'ticket'`); err != nil {
		t.Fatal(err)
	}
	f.replaceDeclaration(t, planFlowTwoOps(`, "plan": false`, "")) // impl（ticket）を選択から外す
	if _, err := f.start(t); err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(f.client.starts) != 1 || lastArg(f.client.starts[0]) != "ticket" {
		t.Fatalf("starts = %q, want one start with the planned flow ticket", f.client.starts)
	}
}

// 動いている作業は、選択を変えた後も始めたときのフローのまま進む（確認・状態の取得で別のフローに替わらず、始め直さない）。
func TestPlanFlow_RunningWorkKeepsItsFlowWhenTheSelectionChanges(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, planFlowTwoOps("", ""))
	if _, err := f.exec(`UPDATE task SET planned_flow = 'ticket'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.start(t); err != nil {
		t.Fatalf("start: %v", err)
	}
	f.replaceDeclaration(t, planFlowTwoOps(`, "plan": false`, ""))
	f.poll(t)
	f.poll(t)
	if len(f.client.starts) != 1 {
		t.Errorf("starts = %q, want still one (no restart)", f.client.starts)
	}
	if got := f.queryString(t, `SELECT planned_flow || '/' || operation || '/' || status FROM task`).String; got != "ticket/impl/in_progress" {
		t.Errorf("task = %s, want ticket/impl/in_progress", got)
	}
}

// 選択を 1 つに固定していても（impl は plan: false）、未着手のタスク 1 件を、宣言に操作が残っている外したフローへ付け替えられ、
// そのタスクは付け替えたフローで始まる。宣言（ファイルと読んだ値）とほかのタスクは変わらない。
func TestPlanFlow_SetFlowToAnOperationOutsideTheSelectionStartsWithThatFlow(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, planFlowTwoOps(`, "plan": false`, ""))
	if _, err := f.exec(`UPDATE task SET planned_flow = 'ticket-light', operation = 'light'`); err != nil {
		t.Fatal(err)
	}
	// ほかの課題のタスク（付け替えない側）。
	other := f.newInProgress(t, "U", "P2", planSpec(func(m map[string]any) { m["tasks"] = []any{j2TestTask("a", "main-repo", "light")} }))
	otherCID, _ := parseChallengeID(other)
	otherBefore := taskRows(t, f.s, otherCID)[0]
	declFile := filepath.Join(f.s.Workspace(), ".flywheel", "connectors.json")
	if err := os.WriteFile(declFile, []byte(planFlowTwoOps(`, "plan": false`, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	fileBefore, _ := os.ReadFile(declFile)
	declBefore := declSnapshot(f.conn)
	fixedActor(t, "alice")
	id := f.soleTaskID(t)
	got, err := f.changeTaskFlow(t, "impl", "危ない作業なので重い実装にする", ttyAttestationForTest(t, id))
	if err != nil {
		t.Fatalf("ChangeTaskFlow to a plan:false operation: %v", err)
	}
	if got.Operation != "impl" || got.PlannedFlow != "ticket" {
		t.Fatalf("task = %+v, want operation impl / flow ticket", got)
	}
	if f.taskFlowLogs(t) != 1 {
		t.Errorf("task_flow logs = %d, want 1", f.taskFlowLogs(t))
	}
	if after := declSnapshot(f.conn); after != declBefore {
		t.Errorf("the declaration changed:\n%s\n->\n%s", declBefore, after)
	}
	if fileAfter, _ := os.ReadFile(declFile); string(fileAfter) != string(fileBefore) {
		t.Error("connectors.json changed")
	}
	otherAfter := taskRows(t, f.s, otherCID)[0]
	if otherAfter.Operation != otherBefore.Operation || otherAfter.PlannedFlow != otherBefore.PlannedFlow || otherAfter.Status != otherBefore.Status {
		t.Errorf("the other task changed: %+v -> %+v", otherBefore, otherAfter)
	}
	if _, err := f.start(t); err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(f.client.starts) != 1 || lastArg(f.client.starts[0]) != "ticket" {
		t.Fatalf("starts = %q, want one start with the flow ticket", f.client.starts)
	}
}

// declSnapshot は宣言の操作（ID・フロー・plan の値）を文字列にする（参照を共有しない比較用）。
func declSnapshot(d *ConnectorsDeclaration) string {
	var b strings.Builder
	for _, c := range d.Connectors {
		for _, op := range c.Operations {
			fmt.Fprintf(&b, "%s/%s/%s/plan=%v\n", c.ID, op.ID, op.Flow, op.IsPlanCandidate())
		}
	}
	return b.String()
}

// 唯一の候補の自作フロー（mine）の定義が壊れたときは、別のフローで始まらず保留（flow_definition_invalid）になり、直すと次のサイクルで保留が閉じて始まる。
// 消えたとき（確かめが通らない）も同じ。選択（宣言）は変わらない。
func TestPlanFlow_BrokenSoleCandidateHoldsAndStartsAfterTheFix(t *testing.T) {
	t.Parallel()
	for name, broken := range map[string]*FlowCheckOutput{
		"broken": failingFlowCheck("mine"),
		"gone": {Result: RunResultSucceeded, Definitions: []FlowCheckDefinition{{
			Name: "mine", Source: FlowDefinitionSourceWorkspace, Kind: "new", Path: "/ws/.flywheel/flows/mine.yaml", OK: false,
			Problems: []FlowCheckProblem{{File: "/ws/.flywheel/flows/mine.yaml", Message: "no such definition"}},
		}}},
	} {
		broken := broken
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			js := strings.Replace(flowOneRepoConnectorsJSON(""), `"flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr"}`,
				`"flow": "mine", "interactive": false, "child_may_decide": true, "artifacts": "pr"}, `+
					`{"id": "other", "flow": "impl-heavy", "interactive": false, "child_may_decide": true, "artifacts": "pr", "plan": false}`, 1)
			f := newContractFixtureWith(t, js)
			if _, err := f.exec(`UPDATE task SET planned_flow = 'mine'`); err != nil {
				t.Fatal(err)
			}
			f.client.checkFor = map[string]*FlowCheckOutput{"mine": broken}
			f.runDelegationStage(t, nil)
			if len(f.client.starts) != 0 {
				t.Fatalf("starts = %q, want none (no other flow takes over)", f.client.starts)
			}
			if f.openFlowHolds(t, f.cid) != 1 || f.statusOf(t, f.cid) != StatusAwaitingHuman {
				t.Fatalf("want one flow_definition_invalid hold and awaiting_human")
			}
			f.client.checkFor = nil // 直った
			f.runDelegationStage(t, nil)
			if f.openFlowHolds(t, f.cid) != 0 || len(f.client.starts) != 1 || lastArg(f.client.starts[0]) != "mine" {
				t.Fatalf("after the fix: holds = %d, starts = %q, want 0 holds and one start with mine", f.openFlowHolds(t, f.cid), f.client.starts)
			}
			if got := f.statusOf(t, f.cid); got != StatusInProgress {
				t.Errorf("status = %s, want in_progress", got)
			}
		})
	}
}

// 承認待ちの計画は、選択を変えても内容が変わらず、そのまま承認でき、承認した作業は計画のときのフローで始まる。
func TestPlanFlow_PendingPlanIsUnchangedAndStartsWithThePlannedFlowAfterTheSelectionChanged(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, planFlowTwoOps("", ""))
	ctx := context.Background()
	fixedActor(t, "alice")
	ch, err := f.s.CreateChallenge(ctx, ChannelCLI, CreateInput{Title: "pf", Description: "d", DoneCriteria: "dc"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ClassifyChallenge(ctx, ChannelCLI, ch.ID, ClassifyInput{Priority: "P1"}); err != nil {
		t.Fatal(err)
	}
	planAgent := newAgentDeclForJ1Test(t, f.s, "PF-POSITION")
	pinModeFile(f.s.Workspace(), planAgent)
	out := j2OutputFor(false, func(m map[string]any) {
		task := j2TestTask("a", "main-repo", "impl")
		task["flow_reason"] = "戻せないものに触る"
		m["tasks"] = []any{task}
	})
	res, err := f.s.PlanAutoJ2(ctx, J2AutoInput{ChallengeID: &ch.ID, AgentDecl: planAgent, ConnDecl: f.conn, Invoker: succeededInvoker(out), Upstream: f.upstream, CycleID: f.cycle(t, 300)})
	if err != nil || len(res.Items) != 1 || res.Items[0].Outcome != "plan" {
		t.Fatalf("plan: %v %+v", err, res)
	}
	before := f.detail(t, ch.ID)
	f.replaceDeclaration(t, planFlowTwoOps(`, "plan": false`, "")) // impl（ticket）を選択から外す
	after := f.detail(t, ch.ID)
	if before.Status != StatusAwaitingPlanApproval || after.Status != StatusAwaitingPlanApproval || before.Version != after.Version ||
		len(before.Plans) != 1 || !reflect.DeepEqual(before.Plans, after.Plans) {
		t.Fatalf("the pending plan changed: %s v%d %+v -> %s v%d %+v", before.Status, before.Version, before.Plans, after.Status, after.Version, after.Plans)
	}
	if err := approvePlanForTest(t, f.s, ch.ID, ttyAtt(t, ch.ID)); err != nil {
		t.Fatalf("approve: %v", err)
	}
	f.runDelegationStage(t, &ch.ID)
	if len(f.client.starts) != 1 || lastArg(f.client.starts[0]) != "ticket" {
		t.Fatalf("starts = %q, want one start with the planned flow ticket", f.client.starts)
	}
}

// 回答待ちのタスクの追加は、提案したときに候補だった操作（重い実装）を選択から外した後に「足す」と答えても、出したときのフローで足し、
// そのフローで始まる（始めるフローは taskStartFlow が、足したタスクの planned_flow から決める）。
func TestPlanFlow_HeldTaskAdditionIsAddedWithTheFlowFromWhenItWasProposed(t *testing.T) {
	t.Parallel()
	j := newJ2Fixture(t)
	j.conn = parsePlanFlowDecl(t, fmt.Sprintf(planFlowHarnessDecl, ""))
	f := newLimitFixtureOn(t, j, func(m map[string]any) {
		m["budget_limit_usd"] = 14.0
		m["budget_limit_reason"] = "続きを足す分"
		for _, tk := range m["tasks"].([]any) {
			tk.(map[string]any)["flow_reason"] = "理由"
		}
	})
	if err := f.approve(t, ttyAtt(t, f.id)); err != nil {
		t.Fatalf("approve: %v", err)
	}
	f.setTaskStatus(t, "a", TaskStatusDone)
	f.expand(t, &expandRecorder{out: []byte(expandAddOutput(func(ts []map[string]any) {
		ts[0]["budget_impl_usd"], ts[0]["budget_review_usd"] = 3.0, 2.0
		ts[0]["flow_reason"] = "理由"
	}))})
	if st := f.detail(t, f.id).Status; st != StatusAwaitingHuman {
		t.Fatalf("status = %s, want awaiting_human (the addition is held)", st)
	}
	f.conn = parsePlanFlowDecl(t, fmt.Sprintf(planFlowHarnessDecl, `, "plan": false`)) // 提案の後で重い実装を外す
	if _, err := f.answerHold(t, taskAddOptionAdd); err != nil {
		t.Fatalf("answer add: %v", err)
	}
	tk := f.taskByKey(t, "c")
	if tk == nil || tk.Operation != "brief" || tk.PlannedFlow != "impl-heavy" {
		t.Fatalf("task c = %+v, want operation brief / flow impl-heavy from the saved proposal", tk)
	}
	if got := taskStartFlow(&f.conn.Connectors[0], *tk); got != "impl-heavy" {
		t.Errorf("start flow = %q, want impl-heavy", got)
	}
}

// 保留から再開する作業は、選択を変えた後も計画のときのフローで始まる（定義が壊れて保留になり、保留の間に選択が変わり、直すと再開する）。
func TestPlanFlow_WorkResumedFromAHoldKeepsItsFlowWhenTheSelectionChanged(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, planFlowTwoOps("", ""))
	if _, err := f.exec(`UPDATE task SET planned_flow = 'ticket'`); err != nil {
		t.Fatal(err)
	}
	f.client.checkFor = map[string]*FlowCheckOutput{"ticket": failingFlowCheck("ticket")}
	f.runDelegationStage(t, nil)
	if f.openFlowHolds(t, f.cid) != 1 || len(f.client.starts) != 0 {
		t.Fatalf("want one hold and no start (holds %d, starts %q)", f.openFlowHolds(t, f.cid), f.client.starts)
	}
	f.replaceDeclaration(t, planFlowTwoOps(`, "plan": false`, "")) // 保留の間に impl（ticket）を選択から外す
	f.client.checkFor = nil
	f.runDelegationStage(t, nil)
	if f.openFlowHolds(t, f.cid) != 0 || len(f.client.starts) != 1 || lastArg(f.client.starts[0]) != "ticket" {
		t.Fatalf("after resuming: holds = %d, starts = %q, want 0 holds and one start with ticket", f.openFlowHolds(t, f.cid), f.client.starts)
	}
}

// 新しい計画の出力が、plan: false の操作を書くと不正になる（J2 の出力の確定が PlanOnly を立てる）。候補の操作なら通る。
func TestPlanFlow_NewPlanWithAnOperationOutsideTheSelectionIsInvalidOutput(t *testing.T) {
	t.Parallel()
	out := func(op string) []byte {
		return j2OutputFor(false, func(m map[string]any) {
			task := j2TestTask("a", "flow-repo", op)
			task["flow_reason"] = "理由"
			m["tasks"] = []any{task}
			m["repo"], m["operation"] = "flow-repo", op
		})
	}
	f := newJ2Fixture(t)
	f.conn = parsePlanFlowDecl(t, planFlowConnectors("", `, "plan": false`, `, "plan": false`))
	ch := f.newClassified(t, "pf-invalid", "P1")
	res, err := f.run(t, succeededInvoker(out("impl-heavy")), idPtr(ch.ID))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Result != RunResultInvalidOutput {
		t.Fatalf("plan:false operation: item = %+v, want invalid_output", res.Items)
	}
	if got := f.detail(t, ch.ID).Status; got != StatusClassified {
		t.Errorf("status = %s, want classified", got)
	}
	res, err = f.run(t, succeededInvoker(out("impl")), idPtr(ch.ID))
	if err != nil || len(res.Items) != 1 || res.Items[0].Outcome != "plan" {
		t.Fatalf("candidate operation: %v %+v, want a plan", err, res)
	}
}

// planFlowHarnessDecl は harness-repo を form: flow の委譲先 tool（操作 brief＝impl-heavy・std＝impl。brief の plan は %s で差し込む）へ向ける宣言。
const planFlowHarnessDecl = `{"version": 1, "human_question_kinds": [],
  "connectors": [{"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [
    {"id": "brief", "flow": "impl-heavy", "interactive": false, "child_may_decide": true, "artifacts": "pr"%s},
    {"id": "std", "flow": "impl", "interactive": false, "child_may_decide": true, "artifacts": "pr"}]}],
  "repos": [{"name": "harness-repo", "remote": "o/h", "default_branch": "main", "connector": "tool", "slots": {"provider": "clone", "paths": ["slot1"]}}]}`

// planFlowNewShapeTest は、承認済みの計画（a が済み・b が進行中）の後に、重い実装の操作 brief を選択から外した宣言で、
// 作り直し・タスクの追加の J2 を実際の出力の確定まで通す。入力に外した操作が出ず、外した操作を書いた出力は不正で、候補の操作は通る。
func TestPlanFlow_ReplanInputAndOutputUseOnlyThePlanCandidates(t *testing.T) {
	t.Parallel()
	f := newReplanJ2Fixture(t, nil)
	f.conn = parsePlanFlowDecl(t, fmt.Sprintf(planFlowHarnessDecl, `, "plan": false`))
	out := func(op string) []byte {
		var m map[string]any
		if err := json.Unmarshal(paPlanOut(2, true), &m); err != nil {
			t.Fatal(err)
		}
		for _, tk := range m["tasks"].([]any) {
			tm := tk.(map[string]any)
			tm["operation"], tm["flow_reason"] = op, "理由"
		}
		b, _ := json.Marshal(m)
		return b
	}
	in, res := f.j2Input(t, out("brief"))
	decl, _ := j2SectionText(in, "対象リポジトリと操作の宣言")
	if strings.Contains(decl, "- id: brief") || !strings.Contains(decl, "- id: std") {
		t.Errorf("replan input declaration:\n%s", decl)
	}
	if len(res.Items) != 1 || res.Items[0].Result != RunResultInvalidOutput {
		t.Fatalf("replan with the removed operation: item = %+v, want invalid_output", res.Items)
	}
	if _, res := f.j2Input(t, out("std")); len(res.Items) != 1 || res.Items[0].Outcome != "plan" {
		t.Fatalf("replan with a candidate: item = %+v, want a plan", res.Items)
	}
}

func TestPlanFlow_TaskAdditionInputAndOutputUseOnlyThePlanCandidates(t *testing.T) {
	t.Parallel()
	j := newJ2Fixture(t)
	j.conn = parsePlanFlowDecl(t, fmt.Sprintf(planFlowHarnessDecl, ""))
	f := newLimitFixtureOn(t, j, func(m map[string]any) {
		m["budget_limit_usd"] = 14.0
		m["budget_limit_reason"] = "続きを足す分"
		for _, tk := range m["tasks"].([]any) {
			tk.(map[string]any)["flow_reason"] = "理由"
		}
	})
	if err := f.approve(t, ttyAtt(t, f.id)); err != nil {
		t.Fatal(err)
	}
	f.setTaskStatus(t, "a", TaskStatusDone)
	f.conn = parsePlanFlowDecl(t, fmt.Sprintf(planFlowHarnessDecl, `, "plan": false`))
	add := func(op string) []byte {
		return []byte(expandAddOutput(func(ts []map[string]any) { ts[0]["operation"], ts[0]["flow_reason"] = op, "理由" }))
	}
	bad := &expandRecorder{out: add("brief")}
	f.expand(t, bad)
	decl := allSectionsText(bad.calls[0].Sections)
	if strings.Contains(decl, "- id: brief") || !strings.Contains(decl, "- id: std") {
		t.Errorf("addition input declaration:\n%s", decl)
	}
	if f.taskByKey(t, "c") != nil {
		t.Fatal("a task with the removed operation was added")
	}
	f.expand(t, &expandRecorder{out: add("std")})
	if tk := f.taskByKey(t, "c"); tk == nil || tk.Operation != "std" || tk.PlannedFlow != "impl" {
		t.Fatalf("task c = %+v, want operation std / flow impl", tk)
	}
}
