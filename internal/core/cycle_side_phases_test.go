package core

// このファイルは、側ごとのサイクル（計画の側・実行の側）の段の並びと、2 つを並べて回すことを、実ストア・偽の委譲先・偽の判断の
// 呼び出しで確かめる（docs/features/core-redesign.md §側と、課題の受け持ち・受入基準「並べて回す」）。

import (
	"context"
	"database/sql"
	"fmt"
	"os/user"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var (
	planPhases = []CyclePhase{CyclePhaseIngest, CyclePhaseClassify, CyclePhasePlan, CyclePhaseSupervise, CyclePhaseBackup}
	execPhases = []CyclePhase{CyclePhaseRelease, CyclePhaseSettle, CyclePhaseRun, CyclePhaseVerify, CyclePhaseSupervise, CyclePhaseBackup}
)

func assertPhases(t *testing.T, res *CycleRunResult, side CycleSide, want []CyclePhase) {
	t.Helper()
	if res.Cycle.Side != side {
		t.Errorf("cycle side = %q, want %q", res.Cycle.Side, side)
	}
	if got := phaseNames(res); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s phases = %v, want %v", side, got, want)
	}
}

// gate は、判断点や待ちの差し替えの中で、もう片方の側の進みを待ち合わせる。最初の 1 回だけ止まる。
type gate struct {
	entered, release chan struct{}
	once             sync.Once
	timedOut         atomic.Bool
}

func newGate() *gate { return &gate{entered: make(chan struct{}), release: make(chan struct{})} }

func (g *gate) pass() {
	g.once.Do(func() {
		close(g.entered)
		select {
		case <-g.release:
		case <-time.After(60 * time.Second): // 待ち合わせが壊れても止まり続けない（finish が失敗にする）
			g.timedOut.Store(true)
		}
	})
}

type cycleOutcome struct {
	res *CycleRunResult
	err error
}

// startSide は側のサイクルを別の goroutine で始め、g に入るまで待つ。返す関数は、サイクルがまだ g で止まっている（呼び出し元が
// 先に行ったことは重なって動いた）ことを確かめてから g を開けて、サイクルの終わりを待つ。
func startSide(t *testing.T, s *Store, in CycleRunInput, g *gate) (finish func() *CycleRunResult) {
	t.Helper()
	done := make(chan cycleOutcome, 1)
	go func() {
		res, err := s.RunCycle(context.Background(), in)
		done <- cycleOutcome{res, err}
	}()
	select {
	case <-g.entered:
	case o := <-done:
		t.Fatalf("the %s cycle ended before reaching the gate: %+v %v", in.Side, o.res, o.err)
	case <-time.After(60 * time.Second):
		t.Fatalf("the %s cycle did not reach the gate", in.Side)
	}
	return func() *CycleRunResult {
		t.Helper()
		if g.timedOut.Load() || len(done) != 0 {
			t.Errorf("the %s cycle was no longer held at the gate", in.Side)
		}
		close(g.release)
		select {
		case o := <-done:
			if o.err != nil {
				t.Fatalf("%s RunCycle: %v", in.Side, o.err)
			}
			return o.res
		case <-time.After(60 * time.Second):
			t.Fatalf("the %s cycle did not finish", in.Side)
			return nil
		}
	}
}

// sidesInvoker は、分類・計画（宛先は契約の委譲先）・ブリーフ・検証の判断を返し、呼ばれた判断点を f.judged に残す。
// before が非 nil なら、判断点を返す前に呼ぶ。
func sidesInvoker(t *testing.T, f *roundsFixture, before func(j JudgmentPoint)) *cycleFakeInvoker {
	t.Helper()
	f.agent.PositionFile = newAgentDeclForJ1Test(t, f.s, "担当範囲").PositionFile
	base := f.invoker(t)
	mine := j1MineP(t, "P1")
	plan := j2OutputFor(true, func(m map[string]any) { m["repo"], m["operation"] = "main-repo", "impl" })
	return &cycleFakeInvoker{handle: func(c cycleCall) JudgmentLaunchOutput {
		if before != nil {
			before(c.Judgment)
		}
		switch c.Judgment {
		case JudgmentJ1, JudgmentJ2:
			f.mu.Lock()
			f.judged = append(f.judged, c.Judgment)
			f.mu.Unlock()
			if c.Judgment == JudgmentJ1 {
				return succeeded(mine)
			}
			return succeeded(plan)
		}
		return base.handle(c)
	}}
}

func (f *roundsFixture) sideInput(side CycleSide, inv JudgmentInvoker) CycleRunInput {
	in := f.input(inv)
	in.Side = side
	in.WorkspaceGit = &fakeWorkspaceGit{}
	in.Wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return in
}

func newSideUnclassified(t *testing.T, s *Store, title string) string {
	t.Helper()
	ch, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: title, Description: "DESC-" + title})
	if err != nil {
		t.Fatalf("CreateChallenge: %v", err)
	}
	return ch.ID
}

// assertNoDoubleOpenRuns は、どの課題・タスクにも、終わっていない委譲の実行が 2 つ以上できていないことを確かめる。
func assertNoDoubleOpenRuns(t *testing.T, s *Store) {
	t.Helper()
	for _, q := range []string{
		`SELECT COUNT(*) FROM (SELECT 1 FROM contract_run WHERE ended_at IS NULL GROUP BY challenge_id, COALESCE(task_id, 0) HAVING COUNT(*) > 1)`,
		`SELECT COUNT(*) FROM (SELECT 1 FROM run WHERE result IS NULL AND kind <> 'judgment' GROUP BY challenge_id, COALESCE(task_id, 0) HAVING COUNT(*) > 1)`,
	} {
		if n := countRows(t, s, q); n != 0 {
			t.Errorf("%d challenge/task pairs have two unfinished delegations (%s)", n, q)
		}
	}
}

// AC-ad01fb43・AC-86d241a6・AC-89b26f76・AC-2b63232e: 実装が作業中のまま返らない間に、計画の側が別の課題を計画の承認待ちまで進める。
func TestCycleSides_PlanningProceedsWhileTheImplementationIsRunning(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	f.startOut(contractOut(ContractStateRunning, nil, nil))
	f.reads(contractOut(ContractStateRunning, nil, nil))
	inv := sidesInvoker(t, f, nil)

	g := newGate()
	execIn := f.sideInput(CycleSideExec, inv)
	execIn.Wait = func(ctx context.Context, _ time.Duration) error { g.pass(); return ctx.Err() }
	finishExec := startSide(t, f.s, execIn, g)

	b := newSideUnclassified(t, f.s, "b")
	startsBefore := len(f.client.starts)
	statusesBefore := len(f.client.statuses)
	planRes := f.runCycle(t, f.sideInput(CycleSidePlan, inv))

	assertPhases(t, planRes, CycleSidePlan, planPhases)
	if got := f.status(t, b); got != StatusAwaitingPlanApproval {
		t.Errorf("B = %s, want awaiting_plan_approval", got)
	}
	if len(f.client.starts) != startsBefore || len(f.client.statuses) != statusesBefore {
		t.Errorf("the plan side touched the delegation: starts %d→%d statuses %d→%d",
			startsBefore, len(f.client.starts), statusesBefore, len(f.client.statuses))
	}
	if planRes.Cycle.EndReason != CycleEndSettled {
		t.Errorf("plan end reason = %q, want settled", planRes.Cycle.EndReason)
	}

	f.client.mu.Lock()
	f.client.queue = []ContractLaunchOutput{reviewWaitOut()}
	f.client.mu.Unlock()
	execRes := finishExec()
	assertPhases(t, execRes, CycleSideExec, execPhases)
	if got := f.status(t, f.cid); got != StatusDone {
		t.Errorf("A = %s, want done（人の承認を待たずに完了へ進む。flywheel#1975）", got)
	}
	if len(f.client.starts) != 1 {
		t.Errorf("starts = %d, want 1", len(f.client.starts))
	}
	assertNoDoubleOpenRuns(t, f.s)
}

// AC-c5ba49b9・AC-37df2a3d・AC-ed12898e・AC-de4cba37・AC-fccee6ab・AC-3819d3e1・AC-a132cd4b: 計画の判断点が返らない間に、実行の側が
// 完了の検証を通す。計画の側は完了の検証を通さず、実行の側は分類と計画を通さない。
func TestCycleSides_VerificationProceedsWhileThePlanJudgmentIsRunning(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	f.toVerifying(t)
	f.client.queue, f.client.last = nil, reviewWaitOut()
	b := newSideUnclassified(t, f.s, "b")
	g := newGate()
	inv := sidesInvoker(t, f, func(j JudgmentPoint) {
		if j == JudgmentJ2 {
			g.pass()
		}
	})
	finishPlan := startSide(t, f.s, f.sideInput(CycleSidePlan, inv), g)
	if n := f.judgedCount(JudgmentJ5); n != 0 {
		t.Fatalf("the plan side called J5 %d times", n)
	}
	if n := f.judgedCount(JudgmentJ1); n != 1 {
		t.Fatalf("J1 calls = %d, want 1 (by the plan side)", n)
	}
	late := newSideUnclassified(t, f.s, "late")

	execRes := f.runCycle(t, f.sideInput(CycleSideExec, inv))

	if got := f.status(t, f.cid); got != StatusDone {
		t.Errorf("A = %s, want done（人の承認を待たずに完了へ進む。flywheel#1975）", got)
	}
	if f.judgedCount(JudgmentJ1) != 1 || f.judgedCount(JudgmentJ2) != 0 {
		t.Errorf("the exec side classified or planned: judged %v", f.judged)
	}
	if got := f.status(t, late); got != StatusUnclassified {
		t.Errorf("late = %s, want unclassified (the exec side must not classify)", got)
	}
	assertPhases(t, execRes, CycleSideExec, execPhases)

	finishPlan()
	if got := f.status(t, b); got != StatusAwaitingPlanApproval {
		t.Errorf("B = %s, want awaiting_plan_approval", got)
	}
}

// AC-ed12898e: 検証中の課題があっても、計画の側は完了の検証を通さない。
func TestCycleSides_PlanSideDoesNotVerify(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	f.toVerifying(t)
	res := f.runCycle(t, f.sideInput(CycleSidePlan, sidesInvoker(t, f, nil)))
	assertPhases(t, res, CycleSidePlan, planPhases)
	if n := f.judgedCount(JudgmentJ5); n != 0 {
		t.Errorf("J5 calls = %d, want 0", n)
	}
	if got := f.status(t, f.cid); got != StatusVerifying {
		t.Errorf("status = %s, want verifying", got)
	}
}

// AC-31c7dbf5・AC-10885056・AC-f034aa26: 承認済みの反映は、計画の側は実行せず、計画の判断点が返らない間でも実行の側が実行する。
func TestCycleSides_ReleaseIsExecutedByTheExecSideOnly(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	f.queueReview()
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	b := newSideUnclassified(t, f.s, "b")
	j1 := j1MineP(t, "P1")
	f.agent.PositionFile = newAgentDeclForJ1Test(t, f.s, "担当範囲").PositionFile
	g := newGate()
	inv := &cycleFakeInvoker{handle: func(c cycleCall) JudgmentLaunchOutput {
		switch c.Judgment {
		case JudgmentJ1:
			return succeeded(j1)
		case JudgmentJ2:
			g.pass()
		}
		return JudgmentLaunchOutput{Result: RunResultErrored}
	}}
	input := func(side CycleSide) CycleRunInput {
		return CycleRunInput{
			Trigger: "manual", Side: side, AgentDecl: f.pinned(), ConnDecl: f.conn, Invoker: inv, Upstream: f.upstream, Delegate: f.deleg,
			Git: f.git, Reconcile: f.branches, Checks: f.fake, Diffs: &fakeDiffs{}, HeadGit: &noHeadGit{}, Contract: f.client,
			WorkspaceGit: &fakeWorkspaceGit{},
			Wait: func(ctx context.Context, _ time.Duration) error {
				// 反映は「入れてよい」を返した後も実行の側が待つので、実行の側は 1 回の待ちで打ち切る。
				if side == CycleSideExec {
					return context.Canceled
				}
				return ctx.Err()
			},
		}
	}
	finishPlan := startSide(t, f.s, input(CycleSidePlan), g)
	if len(f.client.resumes) != 0 || f.opState(t) != "approved" {
		t.Fatalf("the plan side executed the release: resumes %v op %s", f.client.resumes, f.opState(t))
	}
	work, err := f.s.CountRoundWorkForSide(context.Background(), f.agent, f.conn, CycleSideExec)
	if err != nil || work.Stages.Release != 1 {
		t.Fatalf("exec work = %+v %v, want the approved release counted", work, err)
	}
	if plan, err := f.s.CountRoundWorkForSide(context.Background(), f.agent, f.conn, CycleSidePlan); err != nil || plan.Stages.Release != 0 || plan.Active != 0 {
		t.Fatalf("plan work = %+v %v, want no release", plan, err)
	}

	_, _ = f.s.RunCycle(context.Background(), input(CycleSideExec))

	if len(f.client.resumes) != 1 || !strings.Contains(strings.Join(f.client.resumes[0], " "), "--choice land") {
		t.Errorf("resumes = %v, want one land", f.client.resumes)
	}
	finishPlan()
	if got := f.status(t, b); got == StatusUnclassified {
		t.Errorf("B was not classified by the plan side")
	}
}

// AC-c8ec6652・AC-9a5451ec: 片付けの段は実行の側だけが通す。
func TestCycleSides_SettleRunsOnlyOnTheExecSide(t *testing.T) {
	t.Parallel()
	c := newSettleCase(t, StatusDone)
	run := func(side CycleSide) {
		in := c.f.input(mineThenPlanInvoker(t))
		in.Side, in.ConnDecl, in.Upstream = side, nil, nil
		c.f.run(t, in)
	}
	run(CycleSidePlan)
	if resolvedAt(t, c.f.s) {
		t.Fatal("the plan side wrote resolved_at")
	}
	run(CycleSideExec)
	if !resolvedAt(t, c.f.s) {
		t.Error("the exec side did not write resolved_at")
	}
}

// AC-b8061bda: 実行の側は取り込みの段を通さない。
func TestCycleSides_IngestRunsOnlyOnThePlanSide(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{}}
	run := func(side CycleSide) *CycleRunResult {
		in := f.input(mineThenPlanInvoker(t))
		in.Side = side
		in.Ingest = &CycleIngestInput{Sources: []SourceEntry{selfOnlySource("src", []string{"o/r"}, []string{"masanami"})}, Upstream: up, Channel: ChannelCLI}
		return f.run(t, in)
	}
	if res := run(CycleSidePlan); phaseOfResult(t, res, CyclePhaseIngest).Ingest == nil {
		t.Error("the plan side did not ingest")
	}
	for _, p := range run(CycleSideExec).Phases {
		if p.Phase == CyclePhaseIngest {
			t.Errorf("the exec side has an ingest phase: %+v", p)
		}
	}
}

// AC-873d2141・AC-9a60f589・AC-d4e2c711・AC-4736e797: 学びと改修の提案は振り返りの側だけ。書き出しはどの側も。
func TestCycleSides_LearnAndImproveRunOnlyOnTheRetroSide(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	f.startOut(contractOut(ContractStateRunning, nil, nil))
	f.reads(reviewWaitOut())
	f.seedLearnAndImprove(t)
	inv := sidesInvoker(t, f, nil)

	planIn := f.sideInput(CycleSidePlan, inv)
	planGit := &fakeWorkspaceGit{}
	planIn.WorkspaceGit = planGit
	plan := f.runCycle(t, planIn)
	if plan.Cycle.EndReason != CycleEndSettled {
		t.Fatalf("plan end reason = %q, want settled", plan.Cycle.EndReason)
	}
	if f.judgedCount(JudgmentJ6) != 0 || f.judgedCount(JudgmentJ8) != 0 {
		t.Errorf("the plan side learned or improved: %v", f.judged)
	}
	assertPhases(t, plan, CycleSidePlan, planPhases)
	if countCalls(planGit.calls, "IsWorkTree") != 1 {
		t.Errorf("plan backup calls = %v", planGit.calls)
	}

	exec := f.runCycle(t, f.sideInput(CycleSideExec, inv))
	if exec.Cycle.EndReason != CycleEndSettled {
		t.Fatalf("exec end reason = %q, want settled", exec.Cycle.EndReason)
	}
	if f.judgedCount(JudgmentJ6) != 0 || f.judgedCount(JudgmentJ8) != 0 {
		t.Errorf("the exec side learned or improved: %v", f.judged)
	}

	retro := f.runCycle(t, f.sideInput(CycleSideRetro, inv))
	assertPhases(t, retro, CycleSideRetro, []CyclePhase{CyclePhaseLearn, CyclePhaseImprove, CyclePhaseBackup})
	if f.judgedCount(JudgmentJ6) == 0 || f.judgedCount(JudgmentJ8) == 0 {
		t.Errorf("J6 = %d J8 = %d, want the retro side to call both", f.judgedCount(JudgmentJ6), f.judgedCount(JudgmentJ8))
	}
}

// AC-f9545622・AC-95733102: 仕様の下書きは、計画の側が始め、終わりを読む。実行の側は始めも読みもしない。
func TestCycleSides_SpecDraftBelongsToThePlanSide(t *testing.T) {
	t.Parallel()
	f := newSDSFixture(t)
	f.record(t, "needs spec", SpecDraft{})
	inv := &cycleFakeInvoker{handle: func(cycleCall) JudgmentLaunchOutput { return JudgmentLaunchOutput{Result: RunResultErrored} }}
	input := func(side CycleSide, wait func(context.Context, time.Duration) error) CycleRunInput {
		return CycleRunInput{
			Trigger: "manual", Side: side, AgentDecl: f.pinned(), ConnDecl: f.conn, Invoker: inv, Upstream: f.upstream, Delegate: f.deleg,
			Git: f.git, Reconcile: f.branches, Checks: newFakeChecks(), Diffs: &fakeDiffs{}, HeadGit: &noHeadGit{}, Contract: f.client,
			WorkspaceGit: &fakeWorkspaceGit{}, Wait: wait,
		}
	}
	stop := func(context.Context, time.Duration) error { return context.Canceled }
	count := func(side CycleSide) RoundWork {
		w, err := f.s.CountRoundWorkForSide(context.Background(), f.agent, f.conn, side)
		if err != nil {
			t.Fatal(err)
		}
		return *w
	}
	if p, e := count(CycleSidePlan), count(CycleSideExec); p.Startable != 1 || e.Startable != 0 {
		t.Fatalf("startable plan = %+v exec = %+v", p, e)
	}

	if _, err := f.s.RunCycle(context.Background(), input(CycleSideExec, stop)); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if len(f.client.starts) != 0 {
		t.Fatalf("the exec side started a spec draft: %v", f.client.starts)
	}
	_, _ = f.s.RunCycle(context.Background(), input(CycleSidePlan, stop)) // 作業中を待つところで打ち切る
	if len(f.client.starts) != 1 {
		t.Fatalf("starts = %v, want one by the plan side", f.client.starts)
	}
	if p, e := count(CycleSidePlan), count(CycleSideExec); p.Active != 1 || e.Active != 0 {
		t.Fatalf("active plan = %+v exec = %+v", p, e)
	}

	f.client.last = contractOut(ContractStateSucceeded, nil, nil)
	statuses := len(f.client.statuses)
	if _, err := f.s.RunCycle(context.Background(), input(CycleSideExec, stop)); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if len(f.client.statuses) != statuses {
		t.Fatalf("the exec side read the spec draft run: %v", f.client.statuses[statuses:])
	}
	_, _ = f.s.RunCycle(context.Background(), input(CycleSidePlan, stop))
	if len(f.client.statuses) == statuses {
		t.Error("the plan side did not read the end of the spec draft run")
	}
	if n := countRows(t, f.s, `SELECT COUNT(*) FROM contract_run WHERE kind = 'spec' AND ended_at IS NULL`); n != 0 {
		t.Errorf("unfinished spec runs = %d, want 0", n)
	}
}

// AC-6111ad96: 計画の後にタスクを足すことは、実行の側が行う。
func TestCycleSides_TaskAdditionBelongsToTheExecSide(t *testing.T) {
	t.Parallel()
	f := newExpandCLIFixture(t)
	f.setTaskStatus(t, "a", TaskStatusDone)
	inv := &expandByJudgment{expandRecorder{out: []byte(expandAddOutput(func(ts []map[string]any) {
		ts[0]["depends_on"] = []string{"a"}
		ts[0]["repo"], ts[0]["operation"] = "cli-repo", "cli-op"
	}))}}
	in := expandCycleInput(f, inv, &fakeDelegator{})
	in.Side = CycleSidePlan
	if _, err := f.s.RunCycle(context.Background(), in); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if adds := f.additions(t); len(adds) != 0 || f.taskByKey(t, "c") != nil {
		t.Fatalf("the plan side added tasks: %+v", adds)
	}
	in = expandCycleInput(f, inv, &fakeDelegator{})
	in.Side = CycleSideExec
	res, err := f.s.RunCycle(context.Background(), in)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if adds := f.additions(t); len(adds) != 1 || adds[0].State != TaskAdditionApplied || f.taskByKey(t, "c") == nil {
		t.Errorf("additions = %+v, want one applied by the exec side", adds)
	}
	if len(res.AddedTasks) != 1 {
		t.Errorf("added tasks = %+v", res.AddedTasks)
	}
}

// replannedWithRunningRun は、タスク a の実行が作業中で b が未起動の課題を、作り直しの回答で分類済へ戻す。回答は作業中の実行が
// あると断られるので、回答の間だけレビュー待ちにする。
func replannedWithRunningRun(t *testing.T) (*contractFixture, string, CycleRunInput) {
	t.Helper()
	f := newMultiFixture(t, 1)
	id := f.newMulti(t, "replan", "P1", true, multiTask{key: "a"}, multiTask{key: "b"})
	f.runDelegationStage(t, nil)
	f.sqlExec(t, `UPDATE contract_run SET state = 'waiting', requested_kind = 'review', requested_decider = 'any'`)
	if _, err := f.s.HoldChallenge(context.Background(), ChannelCLI, id, HoldInput{Question: "範囲"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.answer(t, id, "新しい範囲", true); err != nil {
		t.Fatalf("replan answer: %v", err)
	}
	f.sqlExec(t, `UPDATE contract_run SET state = 'running', requested_kind = NULL, requested_decider = NULL`)
	f.agent.MaxParallelRuns = 2 // 枠は空いている（b が起動しないのは、作り直しの間だから）
	pinMaxParallel(t, f.s, 2)
	f.agent.PositionFile = newAgentDeclForJ1Test(t, f.s, "担当範囲").PositionFile
	in := CycleRunInput{
		Trigger: "manual", AgentDecl: f.pinned(), ConnDecl: f.conn, Invoker: &cycleFakeInvoker{handle: func(cycleCall) JudgmentLaunchOutput {
			return JudgmentLaunchOutput{Result: RunResultErrored}
		}},
		Upstream: f.upstream, Delegate: f.deleg, Git: f.git, Reconcile: f.branches, Checks: newFakeChecks(), Diffs: &fakeDiffs{},
		HeadGit: &noHeadGit{}, Contract: f.client, WorkspaceGit: &fakeWorkspaceGit{},
		Wait: func(context.Context, time.Duration) error { return context.Canceled },
	}
	return f, id, in
}

// AC-bb4bd82f・AC-5c99d017: 作り直しの間の課題の前の版の実行は、実行の側が読んで数え、新しいタスクは起動しない。
func TestCycleSides_ReplannedChallengeKeepsItsRunOnTheExecSide(t *testing.T) {
	t.Parallel()
	f, id, in := replannedWithRunningRun(t)
	ctx := context.Background()
	assertSide(t, f.s, id, CycleSidePlan)
	for side, want := range map[CycleSide]int{CycleSideExec: 1, CycleSidePlan: 0} {
		w, err := f.s.CountRoundWorkForSide(ctx, f.agent, f.conn, side)
		if err != nil || w.Active != want {
			t.Errorf("%s active = %+v %v, want %d", side, w, err, want)
		}
	}
	starts, statuses := len(f.client.starts), len(f.client.statuses)
	in.Side = CycleSideExec
	_, _ = f.s.RunCycle(ctx, in)
	if len(f.client.statuses) == statuses {
		t.Error("the exec side did not read the run of the previous plan version")
	}
	if len(f.client.starts) != starts {
		t.Errorf("starts = %d, want %d (no new task while replanning)", len(f.client.starts), starts)
	}
}

// 作り直しの間の課題の前の版の実行を実行の側が読んでいる間、計画の側は settled で終わらずに待ち、実行が終わった後の回りで計画する。
// 実行の側が走っていなければ待たない。
func TestCycleSides_PlanSideWaitsForThePreviousRunWhileTheExecSideRuns(t *testing.T) {
	t.Parallel()
	for _, execRunning := range []bool{true, false} {
		f, id, in := replannedWithRunningRun(t)
		f.agent.CyclePollIntervalSec = 1
		in.Side = CycleSidePlan
		plan := j2OutputFor(true, func(m map[string]any) { m["repo"], m["operation"] = "main-repo", "impl" })
		inv := &cycleFakeInvoker{handle: func(cycleCall) JudgmentLaunchOutput { return succeeded(plan) }}
		in.Invoker = inv
		if execRunning {
			holdLockForTest(t, f.s, "cycle_exec", false)
		}
		waits := 0
		in.Wait = func(ctx context.Context, _ time.Duration) error {
			if waits++; waits > 5 {
				return context.Canceled
			}
			f.sqlExec(t, `UPDATE contract_run SET state = 'waiting', requested_kind = 'review', requested_decider = 'any'`)
			return ctx.Err()
		}
		res, err := f.s.RunCycle(context.Background(), in)
		if err != nil {
			t.Fatalf("execRunning=%v: %v", execRunning, err)
		}
		planned := len(inv.judgments()) > 0
		if planned != execRunning || (waits > 0) != execRunning || res.Cycle.EndReason != CycleEndSettled {
			t.Errorf("execRunning=%v: planned=%v waits=%d end=%q challenge=%s", execRunning, planned, waits, res.Cycle.EndReason, f.statusOf(t, id))
		}
	}
}

// 個別の委譲（flywheel run。実行の側の周）は、ID を省くと下書きづくりを始めない。
func TestCycleSides_IndividualDelegationLeavesSpecDraftsToThePlanSide(t *testing.T) {
	t.Parallel()
	f := newSDSFixture(t)
	f.record(t, "needs spec", SpecDraft{})
	cyc, err := beginSideForTest(f.s, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RunDelegation(context.Background(), DelegateInput{
		AgentDecl: f.pinned(), ConnDecl: f.conn, Judgment: &fakeJudgmentInvoker{}, Delegate: f.deleg, Contract: f.client,
		Upstream: f.upstream, Git: f.git, Reconcile: f.branches, CycleID: cyc.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.client.starts) != 0 {
		t.Errorf("starts = %v, want none", f.client.starts)
	}
}

// 個別の委譲は、下書きのほかは絞らない（承認に計画の版が無い課題は、起動しなかった理由に出る）。
func TestCycleSides_IndividualDelegationStillReportsUnstartableChallenges(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	f.sqlExec(t, `UPDATE approval SET plan_version = NULL`)
	cyc, err := beginSideForTest(f.s, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.s.RunDelegation(context.Background(), DelegateInput{
		AgentDecl: f.pinned(), ConnDecl: f.conn, Judgment: &fakeJudgmentInvoker{}, Delegate: f.deleg, Contract: f.client,
		Upstream: f.upstream, Git: f.git, Reconcile: f.branches, CycleID: cyc.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NotStarted) != 1 || res.NotStarted[0].Reason != NotStartedPlanUnavailable {
		t.Errorf("not started = %+v, want plan_unavailable", res.NotStarted)
	}
}

// AC-8f39d3b7: 完了・取り下げの課題は、どちらの側の「いま始められるもの」にも数えない。
func TestCycleSides_DoneAndWithdrawnAreCountedByNeitherSide(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	other := newSideUnclassified(t, f.s, "w")
	want := func(n int) {
		t.Helper()
		for _, side := range []CycleSide{CycleSidePlan, CycleSideExec} {
			w, err := f.s.CountRoundWorkForSide(context.Background(), f.agent, f.conn, side)
			if err != nil || w.Startable != n {
				t.Errorf("%s work = %+v %v, want %d startable", side, w, err, n)
			}
		}
	}
	want(1) // 終わる前は、計画の側は未分類の課題を、実行の側は承認済みの課題を数える
	setStatusForSettle(t, f.s, f.cid, StatusDone)
	setStatusForSettle(t, f.s, other, StatusWithdrawn)
	want(0)
}

// 保留のスーパーバイザーは、保留の課題がいる側が受け持つ。
func TestCycleSides_SupervisorHoldFollowsTheSideOfTheChallenge(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	f.agent.Supervisor = true
	unplanned := newSideUnclassified(t, f.s, "unplanned")
	for _, id := range []string{f.cid, unplanned} {
		if _, err := f.s.HoldChallenge(context.Background(), ChannelCLI, id, HoldInput{Question: "Q"}); err != nil {
			t.Fatal(err)
		}
	}
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE hold SET supervisor_state = 'pending'`)
		return err
	})
	for side, want := range map[CycleSide]int64{CycleSidePlan: mustChallengeInt(t, unplanned), CycleSideExec: f.intID(t)} {
		var got []supervisorTarget
		readForTest(t, f.s, func(tx *sql.Tx) (err error) {
			got, err = selectSupervisorTargets(withCycleSide(context.Background(), side), tx, 0)
			return err
		})
		if len(got) != 1 || got[0].ChallengeID != want {
			t.Errorf("%s targets = %+v, want challenge %d", side, got, want)
		}
	}
}

// AC-b53344a6: 計画を写す間にもう片方が同じ課題を書き換え続けて版の食い違い（ErrConflict）になっても、周はエラーで終わらず、
// 同じ段のほかの課題は進み、次の回りでその課題を読み直して計画する。
func TestCycleSides_VersionConflictIsRetriedInTheNextRound(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	a := f.classified(t, "t-a", "P1")
	b := f.classified(t, "t-b", "P1")
	aID := mustChallengeInt(t, a.ID)

	// 写しは「課題を読む → 操作者を解決する → 書く」の順なので、操作者の解決のたびに予想を書き換えると、読んだ判定が毎回古くなる。
	var armed atomic.Bool
	f.s.actor = &actorSourceFuncs{
		getenv: fakeGetenv(map[string]string{}),
		userCurrent: func() (*user.User, error) {
			if armed.Load() {
				writeForTest(t, f.s, func(tx *sql.Tx) error {
					_, err := tx.Exec(`UPDATE challenge SET expected = CASE WHEN expected IS NULL THEN '[{"kind":"behavior","scene":"s","before":"b","after":"a"}]' ELSE NULL END WHERE id = ?`, aID)
					return err
				})
			}
			return &user.User{Username: "alice"}, nil
		},
	}
	big := j2OutputFor(false, func(m map[string]any) { m["size"] = "M"; delete(m, "expected") })
	f.agent.CyclePollIntervalSec = 1
	small := j2OutputFor(false, nil)
	var calls []string
	inv := &cycleFakeInvoker{handle: func(c cycleCall) JudgmentLaunchOutput {
		if c.Judgment != JudgmentJ2 {
			return JudgmentLaunchOutput{Result: RunResultErrored}
		}
		if strings.Contains(c.Text, "タイトル: t-b") {
			armed.Store(false)
			calls = append(calls, "b")
			return succeeded(small)
		}
		calls = append(calls, "a")
		if len(calls) == 1 {
			armed.Store(true)
			return succeeded(big)
		}
		return succeeded(small)
	}}
	in := f.input(inv)
	in.Side = CycleSidePlan
	in.Wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	res := f.run(t, in)

	if res.Cycle.EndReason != CycleEndSettled || res.Cycle.Result != CycleResultCompleted {
		t.Errorf("end = %q/%q, want settled/completed", res.Cycle.EndReason, res.Cycle.Result)
	}
	if fmt.Sprint(calls) != "[a b a]" {
		t.Errorf("J2 calls = %v, want a (conflict), b in the same stage, a again in the next round", calls)
	}
	for _, id := range []string{a.ID, b.ID} {
		if got := f.status(t, id); got != StatusAwaitingPlanApproval {
			t.Errorf("%s = %s, want awaiting_plan_approval", id, got)
		}
	}
}

// intervalRecorder は、同期と書き出しの始まりと終わりの時刻を側ごとに控える。最初の呼び出しで少し止まり、重なりを作れるようにする。
type intervalRecorder struct {
	*fakeWorkspaceGit
	mu          sync.Mutex
	syncs       [][2]time.Time
	backupStart time.Time
	backupEnd   time.Time
	calls       int
}

func (r *intervalRecorder) FetchOrigin(context.Context, string) error {
	start := time.Now()
	time.Sleep(200 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.syncs = append(r.syncs, [2]time.Time{start, time.Now()})
	return nil
}
func (r *intervalRecorder) CountBehind(context.Context, string, string) (int, error) { return 0, nil }
func (r *intervalRecorder) FastForward(context.Context, string, string) error        { return nil }

// IsWorkTree は書き出しの最初の git の呼び出し。ここで止まる長さは、同期の順番待ちで後の側の到着がずれる長さ（同期 1 回分）より
// 長くする（短いと、書き出しの排他が無くても重ならない）。
func (r *intervalRecorder) IsWorkTree(ctx context.Context, dir string) (bool, error) {
	start := time.Now()
	time.Sleep(time.Second)
	r.mu.Lock()
	r.backupStart, r.backupEnd = start, time.Now()
	r.calls++
	r.mu.Unlock()
	return r.fakeWorkspaceGit.IsWorkTree(ctx, dir)
}

func overlaps(a, b [2]time.Time) bool { return a[0].Before(b[1]) && b[0].Before(a[1]) }

// AC-dfefce84・AC-8a475d68・AC-9166eff8・AC-d2d5ad11・AC-3e12fe51・AC-14209403: 両側が同時に始めても、同期どうし・書き出しどうしは
// 重ならず、どちらの側も飛ばされない。
func TestCycleSides_SyncAndBackupTakeTurns(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	f.s.namedLockPoll = 5 * time.Millisecond
	conn, err := parseConnectorsDeclaration([]byte(`{"version":1,"connectors":[{"id":"direct","form":"brief","permission_mode":"auto","operations":[{"id":"brief","interactive":false,"child_may_decide":true,"artifacts":"pr"}]}],
	"repos":[{"name":"r","remote":"o/r","default_branch":"main","connector":"direct","slots":{"provider":"worktree","base":"repos/r","count":1}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	git := newFakeSlotGit()
	git.states[f.s.Workspace()+"/repos/r"] = SlotTreeState{Exists: true, PointerOK: true, Branch: "main", OriginURL: "https://github.com/o/r.git"}

	recs := map[CycleSide]*intervalRecorder{}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, side := range []CycleSide{CycleSidePlan, CycleSideExec} {
		rec := &intervalRecorder{fakeWorkspaceGit: &fakeWorkspaceGit{}}
		recs[side] = rec
		in := f.input(mineThenPlanInvoker(t))
		in.Side, in.ConnDecl, in.Git, in.BaseSync, in.WorkspaceGit = side, conn, git, rec, rec
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := f.s.RunCycle(context.Background(), in); err != nil {
				t.Errorf("%s: %v", side, err)
			}
		}()
	}
	close(start)
	wg.Wait()

	plan, exec := recs[CycleSidePlan], recs[CycleSideExec]
	if len(plan.syncs) != 1 || len(exec.syncs) != 1 {
		t.Fatalf("syncs plan = %d exec = %d, want 1 each", len(plan.syncs), len(exec.syncs))
	}
	if overlaps(plan.syncs[0], exec.syncs[0]) {
		t.Errorf("the two syncs overlap: %v %v", plan.syncs[0], exec.syncs[0])
	}
	if plan.calls == 0 || exec.calls == 0 {
		t.Fatalf("backup calls plan = %d exec = %d, want both", plan.calls, exec.calls)
	}
	if overlaps([2]time.Time{plan.backupStart, plan.backupEnd}, [2]time.Time{exec.backupStart, exec.backupEnd}) {
		t.Errorf("the two backups overlap")
	}
}
