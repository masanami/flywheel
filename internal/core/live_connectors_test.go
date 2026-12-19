package core

// docs/features/plan-flow-selection.md §動いているサイクルでの読み直し:
// 動いているサイクルの途中で宣言（connectors.json）の form: flow の操作の並びを変えても、その後に始まる計画づくり・委譲から効き、
// 動いている呼び出しは始めたときの選択で終わる。宣言のファイルを試験の中で書き換えて途中の変更を作る（時計の時間には頼らない）。

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeLiveConnectors(t *testing.T, s *Store, js string) {
	t.Helper()
	if err := os.WriteFile(connectorsFilePath(s.Workspace()), []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
}

func opIDs(c *ConnectorsDeclaration) string {
	var ids []string
	for _, conn := range c.Connectors {
		for _, op := range conn.Operations {
			s := conn.ID + "/" + op.ID
			if !op.IsPlanCandidate() {
				s += "(plan:false)"
			}
			ids = append(ids, s)
		}
	}
	return strings.Join(ids, ",")
}

// planPhaseInput は計画の段を通す入力（計画の側）。
func (f *cycleFixture) planPhaseInput(inv JudgmentInvoker) CycleRunInput {
	in := f.input(inv)
	in.Side = CycleSidePlan
	return in
}

func (f *cycleFixture) runPhase(t *testing.T, p CyclePhase, in CycleRunInput) CyclePhaseResult {
	t.Helper()
	c, err := f.s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: "manual", BudgetUSD: 300, Exclusive: false})
	if err != nil {
		t.Fatal(err)
	}
	var executed []ReleaseExecItem
	res, err := f.s.runAdvancePhase(context.Background(), p, in, c.ID, nil, &executed)
	if err != nil {
		t.Fatalf("runAdvancePhase(%s): %v", p, err)
	}
	return res
}

func heavyPlanOutput() []byte {
	return j2OutputFor(false, func(m map[string]any) {
		task := j2TestTask("a", "flow-repo", "impl-heavy")
		task["flow_reason"] = "理由"
		m["tasks"] = []any{task}
		m["repo"], m["operation"] = "flow-repo", "impl-heavy"
	})
}

func declSection(in JudgmentLaunchInput) string {
	sec, _ := j2SectionText(in, "対象リポジトリと操作の宣言")
	return sec
}

// AC1・AC2: 途中で plan を変えると、その後に始まる計画づくりの候補が変わる。変更の時点で動いていた計画づくりは、始めたときの選択で
// 出力が検査され（外した操作を書いても不正にならない）、次の計画づくりから新しい選択になる（外した操作を書くと不正）。
func TestLiveConnectors_PlanChangeAppliesFromTheNextPlanning(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	f.conn = parsePlanFlowDecl(t, planFlowConnectors("", "", ""))
	writeLiveConnectors(t, f.s, planFlowConnectors("", "", ""))
	f.classified(t, "first", "P1")
	var inputs []string
	inv := &fakeJudgmentInvoker{}
	inv.onInvoke = func(in JudgmentLaunchInput) {
		inputs = append(inputs, declSection(in))
		if len(inputs) == 1 {
			// 動いている計画づくりの間に、重い実装を選択から外す。
			writeLiveConnectors(t, f.s, planFlowConnectors("", `, "plan": false`, ""))
		}
		inv.result = JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: heavyPlanOutput()}
	}
	res := f.runPhase(t, CyclePhasePlan, f.planPhaseInput(inv))
	if len(inputs) != 1 || !strings.Contains(inputs[0], "- id: impl-heavy") {
		t.Fatalf("first planning inputs = %q, want one with the candidate impl-heavy", inputs)
	}
	if len(res.Items) != 1 || res.Items[0].Outcome != "plan" {
		t.Fatalf("the planning in flight when the selection changed: items = %+v, want a plan (checked with the selection it started with)", res.Items)
	}
	// 次の計画づくりから、新しい選択になる。
	f.classified(t, "second", "P1")
	res = f.runPhase(t, CyclePhasePlan, f.planPhaseInput(inv))
	if len(inputs) != 2 || strings.Contains(inputs[1], "- id: impl-heavy") || !strings.Contains(inputs[1], "- id: impl") {
		t.Fatalf("second planning inputs = %q, want impl-heavy removed", inputs)
	}
	if len(res.Items) != 1 || res.Items[0].Result != RunResultInvalidOutput {
		t.Fatalf("the next planning with the removed operation: items = %+v, want invalid_output", res.Items)
	}
}

// 同じ段の中で、先行する計画づくりが動いている間に変えた選択は、同じ段の次の課題の計画づくりから効く。
func TestLiveConnectors_PlanChangeAppliesToTheNextTargetInTheSamePhase(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	f.conn = parsePlanFlowDecl(t, planFlowConnectors("", "", ""))
	writeLiveConnectors(t, f.s, planFlowConnectors("", "", ""))
	f.classified(t, "first", "P1")
	f.classified(t, "second", "P2")
	var inputs []string
	inv := &fakeJudgmentInvoker{}
	inv.onInvoke = func(in JudgmentLaunchInput) {
		inputs = append(inputs, declSection(in))
		if len(inputs) == 1 {
			writeLiveConnectors(t, f.s, planFlowConnectors("", `, "plan": false`, ""))
		}
		inv.result = JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: heavyPlanOutput()}
	}
	res := f.runPhase(t, CyclePhasePlan, f.planPhaseInput(inv))
	if len(inputs) != 2 || !strings.Contains(inputs[0], "- id: impl-heavy") || strings.Contains(inputs[1], "- id: impl-heavy") {
		t.Fatalf("inputs = %q, want the removed operation only in the first", inputs)
	}
	if len(res.Items) != 2 || res.Items[0].Outcome != "plan" || res.Items[1].Result != RunResultInvalidOutput {
		t.Fatalf("items = %+v, want a plan then invalid_output", res.Items)
	}
}

// AC4: 途中で宣言が壊れたら最後に読めた値で続く。1 度も読めていなければサイクルの始めの値で続く。
func TestLiveConnectors_BrokenDeclarationKeepsTheLastReadValue(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	start := parsePlanFlowDecl(t, planFlowConnectors("", "", ""))
	writeLiveConnectors(t, f.s, `{broken`)
	if got := f.s.liveConnectors(start); opIDs(got) != opIDs(start) {
		t.Errorf("never read: %s, want the start value %s", opIDs(got), opIDs(start))
	}
	writeLiveConnectors(t, f.s, planFlowConnectors("", `, "plan": false`, ""))
	if got := opIDs(f.s.liveConnectors(start)); !strings.Contains(got, "tool/impl-heavy(plan:false)") {
		t.Fatalf("read: %s", got)
	}
	for name, broken := range map[string]string{
		"JSON ではない":  `{broken`,
		"検査を通らない":    strings.Replace(planFlowConnectors("", "", ""), `"form": "flow"`, `"form": "nonsense"`, 1),
		"ファイルが無くなった": "",
	} {
		if broken == "" {
			if err := os.Remove(connectorsFilePath(f.s.Workspace())); err != nil {
				t.Fatal(err)
			}
		} else {
			writeLiveConnectors(t, f.s, broken)
		}
		if got := opIDs(f.s.liveConnectors(start)); !strings.Contains(got, "tool/impl-heavy(plan:false)") {
			t.Errorf("%s: %s, want the last read value", name, got)
		}
	}
}

// AC5: 操作の並びのほか（委譲先の許可・リポジトリ・スロット）は、途中で変えてもそのサイクルでは使われない。呼び出し元の宣言も変わらない。
func TestLiveConnectors_OnlyTheOperationsAreReread(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	start := parsePlanFlowDecl(t, planFlowConnectors("", "", ""))
	before := fmt.Sprintf("%+v", *start)
	changed := strings.NewReplacer(`"permission_mode": "auto"`, `"permission_mode": "acceptEdits"`, `"remote": "o/flow"`, `"remote": "o/other"`,
		`"paths": ["slot1"]`, `"paths": ["slot9"]`, `"default_branch": "main"`, `"default_branch": "dev"`, `"id": "tool"`, `"id": "tool"`).
		Replace(planFlowConnectors("", `, "plan": false`, ""))
	writeLiveConnectors(t, f.s, changed)
	got := f.s.liveConnectors(start)
	if !strings.Contains(opIDs(got), "tool/impl-heavy(plan:false)") {
		t.Fatalf("operations were not reread: %s", opIDs(got))
	}
	if got.Connectors[0].PermissionMode != start.Connectors[0].PermissionMode || got.Repos[0].Remote != "o/flow" ||
		got.Repos[0].DefaultBranch != "main" || got.Repos[0].Slots.Paths[0] != "slot1" {
		t.Errorf("a value other than the operations was reread: %+v / %+v", got.Connectors[0], got.Repos[0])
	}
	if fmt.Sprintf("%+v", *start) != before {
		t.Error("the declaration of the cycle start was changed")
	}
}

// AC6（計画づくり）: 印の無い宣言で RunCycle を最後まで回しても connectors.json のバイト列は変わらない。
// 計画づくり（判断点 J2）が実際に 1 件以上動いたことも確かめる（対象 0 件の空振りでは落ちる）。
func TestLiveConnectors_RereadDoesNotWriteTheFile_PlanningCycle(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	js := planFlowConnectors("", "", "")
	f.conn = parsePlanFlowDecl(t, js)
	writeLiveConnectors(t, f.s, js)
	f.classified(t, "first", "P1")
	inv := &cycleFakeInvoker{handle: func(cycleCall) JudgmentLaunchOutput { return succeeded(heavyPlanOutput()) }}
	f.run(t, f.input(inv))
	if n := len(inv.titlesFor(JudgmentJ2)); n < 1 {
		t.Fatalf("planning (J2) calls = %d (judgments %v), want at least 1", n, inv.judgments())
	}
	if data, err := os.ReadFile(connectorsFilePath(f.s.Workspace())); err != nil || string(data) != js {
		t.Errorf("connectors.json changed (err %v):\n%s", err, data)
	}
}

// AC6（委譲）: 印の無い宣言で RunCycle を最後まで回しても connectors.json のバイト列は変わらない。委譲の start が 1 件以上起きたことも確かめる。
func TestLiveConnectors_RereadDoesNotWriteTheFile_DelegationCycle(t *testing.T) {
	t.Parallel()
	js := flowOneRepoConnectorsJSON("")
	f := newContractFixtureWith(t, js)
	writeLiveConnectors(t, f.s, js)
	f.client.startOut = ContractLaunchOutput{Result: RunResultLaunchFailed}
	in := CycleRunInput{
		Trigger: "manual", AgentDecl: f.pinned(), ConnDecl: f.conn, Invoker: f.j3, Upstream: f.upstream, Contract: f.client,
		Delegate: f.deleg, Git: f.git, Reconcile: f.branches, Checks: newFakeChecks(), Diffs: &fakeDiffs{}, HeadGit: &noHeadGit{},
		WorkspaceGit: &fakeWorkspaceGit{},
		Wait:         func(context.Context, time.Duration) error { return nil },
	}
	if _, err := f.s.RunCycle(context.Background(), in); err != nil {
		t.Fatalf("RunCycle: %v", err)
	}
	if len(f.client.starts) < 1 {
		t.Fatalf("delegation starts = %d, want at least 1", len(f.client.starts))
	}
	if data, err := os.ReadFile(connectorsFilePath(f.s.Workspace())); err != nil || string(data) != js {
		t.Errorf("connectors.json changed (err %v):\n%s", err, data)
	}
}

// AC3: 途中で足された操作のタスクは、同じサイクルの中の委譲の段で始まる。始めの宣言だけでは、その操作を宣言に無いものとして始めない。
func TestLiveConnectors_TaskOfAnOperationAddedMidwayStartsInTheSameCycle(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, flowOneRepoConnectorsJSON(""))
	if _, err := f.exec(`UPDATE task SET planned_flow = 'ticket-light', operation = 'light'`); err != nil {
		t.Fatal(err)
	}
	// 途中で、操作 light が足される（サイクルの始めの宣言には無い）。
	writeLiveConnectors(t, f.s, planFlowTwoOps("", ""))
	in := CycleRunInput{
		Trigger: "manual", AgentDecl: f.pinned(), ConnDecl: f.conn, Invoker: f.j3, Upstream: f.upstream, Contract: f.client,
		Delegate: f.deleg, Git: f.git, Reconcile: f.branches, Checks: newFakeChecks(), Diffs: &fakeDiffs{}, HeadGit: &noHeadGit{},
		Side: CycleSidePlan,
	}
	c, err := f.s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: "run", BudgetUSD: 300, Exclusive: false})
	if err != nil {
		t.Fatal(err)
	}
	var executed []ReleaseExecItem
	if _, err := f.s.runAdvancePhase(context.Background(), CyclePhaseRun, in, c.ID, nil, &executed); err != nil {
		t.Fatalf("runAdvancePhase: %v", err)
	}
	if len(f.client.starts) != 1 || lastArg(f.client.starts[0]) != "ticket-light" {
		t.Fatalf("starts = %q, want one start with ticket-light", f.client.starts)
	}
}

// midwayAddClient は、最初の start の中で操作 light を足した宣言を書く（途中の変更）。
type midwayAddClient struct {
	*fakeContractClient
	t    *testing.T
	s    *Store
	once sync.Once
}

func (c *midwayAddClient) Start(ctx context.Context, in ContractLaunchInput) (ContractLaunchOutput, error) {
	c.once.Do(func() { writeLiveConnectors(c.t, c.s, planFlowTwoOps("", "")) })
	return c.fakeContractClient.Start(ctx, in)
}

// AC3: 最初の委譲の段が終わった後に足された操作のタスクは、ほかに始められるものも作業中の実行も無くても、サイクルを終えずに
// 次の回りで始まる（回りの終わりの数えが、読み直した操作の並びで見る）。
func TestLiveConnectors_CycleContinuesToTaskOfAnOperationAddedMidway(t *testing.T) {
	t.Parallel()
	f := newContractFixtureWith(t, flowOneRepoConnectorsJSON(""))
	// 先の課題（番号が小さく、先に見る）は、始めの宣言に無い操作 light の計画。最初の回りの委譲の段は、これを始められない。
	if _, err := f.exec(`UPDATE task SET planned_flow = 'ticket-light', operation = 'light'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE task_plan SET spec = ?`, planSpec(func(m map[string]any) { m["operation"] = "light" })); err != nil {
		t.Fatal(err)
	}
	// 後の課題は、始めの宣言にある操作 impl。その start の中で light が足される。start は起動の失敗で終わり、後に残る仕事を作らない。
	f.newInProgress(t, "T2", "P2", planSpec(nil))
	f.client.startOut = ContractLaunchOutput{Result: RunResultLaunchFailed}
	in := CycleRunInput{
		Trigger: "manual", AgentDecl: f.pinned(), ConnDecl: f.conn, Invoker: f.j3, Upstream: f.upstream,
		Contract: &midwayAddClient{fakeContractClient: f.client, t: t, s: f.s},
		Delegate: f.deleg, Git: f.git, Reconcile: f.branches, Checks: newFakeChecks(), Diffs: &fakeDiffs{}, HeadGit: &noHeadGit{},
		WorkspaceGit: &fakeWorkspaceGit{},
		Wait:         func(context.Context, time.Duration) error { return nil },
	}
	if _, err := f.s.RunCycle(context.Background(), in); err != nil {
		t.Fatalf("RunCycle: %v", err)
	}
	var flows []string
	for _, c := range f.client.starts {
		flows = append(flows, lastArg(c))
	}
	if !slices.Contains(flows, "ticket-light") {
		t.Fatalf("starts = %q, want a start with ticket-light", flows)
	}
}
