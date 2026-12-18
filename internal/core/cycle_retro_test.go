package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// このファイルは振り返りの側（docs/features/reflection-side.md の受入基準）を、実ストアと、決めた結果を返す
// 判断の呼び出しで検証する。

type retroFixture struct {
	*j6Fixture
	mu     sync.Mutex
	calls  map[JudgmentPoint]int
	before func(j JudgmentPoint)
	// override が非 nil で ok を返せば、その結果を使う。
	override func(j JudgmentPoint) (JudgmentLaunchOutput, bool)
	memory   []any
	followup []any
	invoker  *cycleFakeInvoker
}

func newRetroFixture(t *testing.T) *retroFixture {
	t.Helper()
	f := &retroFixture{j6Fixture: newJ6Fixture(t), calls: map[JudgmentPoint]int{}}
	f.invoker = &cycleFakeInvoker{handle: func(c cycleCall) JudgmentLaunchOutput {
		f.mu.Lock()
		f.calls[c.Judgment]++
		f.mu.Unlock()
		if f.before != nil {
			f.before(c.Judgment)
		}
		if f.override != nil {
			if out, ok := f.override(c.Judgment); ok {
				return out
			}
		}
		switch c.Judgment {
		case JudgmentJ6:
			// 走っている学びの課題の未分類の発生を、すべて分類する。
			var cls []any
			for _, id := range f.openJ6Occurrences(t) {
				cls = append(cls, j6Cls(id, "none", "prompt"))
			}
			return j6Out(cls, nil, f.memory, f.followup)
		case JudgmentJ8:
			return succeeded([]byte(`{"proposals":[]}`))
		}
		return JudgmentLaunchOutput{Result: RunResultErrored}
	}}
	return f
}

func (f *retroFixture) openJ6Occurrences(t *testing.T) []string {
	var out []string
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rs, err := tx.Query(`SELECT o.id FROM occurrence o JOIN run r ON r.challenge_id = o.challenge_id
			WHERE r.judgment = 'J6' AND r.ended_at IS NULL AND o.cause IS NULL ORDER BY o.id`)
		if err != nil {
			return err
		}
		defer func() { _ = rs.Close() }()
		for rs.Next() {
			var id int64
			if err := rs.Scan(&id); err != nil {
				return err
			}
			out = append(out, formatOccurrenceID(id))
		}
		return rs.Err()
	}); err != nil {
		t.Error(err)
	}
	return out
}

func (f *retroFixture) called(j JudgmentPoint) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[j]
}

func (f *retroFixture) input(side CycleSide) CycleRunInput {
	return CycleRunInput{
		Side: side, Trigger: "manual", AgentDecl: f.pinned(), Invoker: f.invoker, WorkspaceGit: &fakeWorkspaceGit{},
		Wait: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}
}

func (f *retroFixture) run(t *testing.T, in CycleRunInput) *CycleRunResult {
	t.Helper()
	res, err := f.s.RunCycle(context.Background(), in)
	if err != nil {
		t.Fatalf("RunCycle(%s): %v", in.Side, err)
	}
	return res
}

// learnable は状態 status の、未分類の発生を 1 件持つ課題を作る。
func (f *retroFixture) learnable(t *testing.T, status Status) string {
	t.Helper()
	c := f.challenge(t, status)
	f.occ(t, c, "plan_rejected", "bad", nil)
	return c
}

func (f *retroFixture) release(t *testing.T, challenge string, state OperationState) int64 {
	t.Helper()
	cid, _ := parseChallengeID(challenge)
	return f.exec(t, `INSERT INTO operation (challenge_id, kind, summary, state, created_at) VALUES (?, 'release', 's', ?, ?)`,
		cid, string(state), formatTimestamp(time.Now()))
}

func (f *retroFixture) brokenConflictFix(t *testing.T, challenge string) {
	t.Helper()
	op := f.release(t, challenge, OperationStateExecuted)
	f.exec(t, `INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, after) VALUES (?, 'a', 'cli', 'none', 'operation', ?, ?, '{broken')`,
		formatTimestamp(time.Now()), op, ActivityActionConflictFixPassed)
}

func (f *retroFixture) startReason(t *testing.T, side CycleSide) CycleStartReason {
	t.Helper()
	r, err := f.s.CheckCycleStart(context.Background(), f.agent, side)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *retroFixture) begin(t *testing.T, side CycleSide) *Cycle {
	t.Helper()
	c, err := f.s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: "manual", BudgetUSD: f.agent.CycleBudgetUSD, Exclusive: true, Side: side})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// 受入基準 1・5: 実行の側が走っている間に課題が反映先へ入ったら、その終わりを待たずに学び、記憶がコミットされる。
// 未実行の反映の操作がある間は対象に入らない。
func TestRetro_StartsWhileTheExecSideIsRunningAndCommitsTheMemory(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.memory = []any{j6Mem("create", "tacit", "retro-note")}
	// 書き出しが記憶をコミットの対象にするのは、宣言した記憶の置き場だけ。
	f.agent.MemoryDir, f.agent.MemoryDirDeclared = "memory/harness", true
	c := f.learnable(t, StatusDone)
	op := f.release(t, c, OperationStateApproved)
	for _, state := range []OperationState{OperationStatePending, OperationStateApproved} {
		f.exec(t, `UPDATE operation SET state = ? WHERE id = ?`, string(state), op)
		if got := f.startReason(t, CycleSideRetro); got != CycleStartNoWork {
			t.Fatalf("with a %s release: %s, want no_work", state, got)
		}
		f.run(t, f.input(CycleSideRetro))
	}
	if f.called(JudgmentJ6) != 0 {
		t.Fatalf("learned before the release was executed: %d", f.called(JudgmentJ6))
	}
	f.exec(t, `UPDATE operation SET state = 'executed' WHERE id = ?`, op)

	git := &fakeWorkspaceGit{changed: true, sha: "abc"}
	var memoryAtCommit []string
	git.onCommit = func() {
		_ = filepath.WalkDir(f.memRoot, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.Contains(d.Name(), "retro-note") {
				memoryAtCommit = append(memoryAtCommit, path)
			}
			return nil
		})
	}
	var retro *CycleRunResult
	exec := f.input(CycleSideExec)
	exec.StartSide = func(_ context.Context, side CycleSide) error {
		if side != CycleSideRetro || retro != nil {
			t.Errorf("unexpected start of %s", side)
			return nil
		}
		if f.count(t, `SELECT COUNT(*) FROM cycle WHERE side = 'exec' AND ended_at IS NULL`) != 1 {
			t.Error("the exec cycle was already over when the retro side started")
		}
		in := f.input(CycleSideRetro)
		in.WorkspaceGit = git
		retro = f.run(t, in)
		return nil
	}
	f.run(t, exec)
	if retro == nil || f.called(JudgmentJ6) != 1 || retro.Cycle.EndReason != CycleEndSettled {
		t.Fatalf("retro = %+v, J6 = %d", retro, f.called(JudgmentJ6))
	}
	if git.commitMsg != "chore(flywheel): backup "+retro.Cycle.ID || f.unclassified(t) != 0 {
		t.Errorf("commit = %q, unclassified = %d", git.commitMsg, f.unclassified(t))
	}
	if len(memoryAtCommit) != 1 {
		t.Fatalf("memory files at the commit = %v, want the learned one", memoryAtCommit)
	}
	if !slices.ContainsFunc(git.commitPath, func(p string) bool {
		if !filepath.IsAbs(p) {
			p = filepath.Join(f.s.workspace, p)
		}
		rel, err := filepath.Rel(p, memoryAtCommit[0])
		return err == nil && !strings.HasPrefix(rel, "..")
	}) {
		t.Errorf("committed paths %v do not cover %s", git.commitPath, memoryAtCommit[0])
	}
}

// 受入基準 2: 計画・実行の側が止める指示・利用上限・中断で終わっても、振り返りの側が始まり学ぶ。
func TestRetro_LearnsAfterTheOtherSideEndsAbnormally(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"stopped", "rate_limited", "error"} {
		t.Run(how, func(t *testing.T) {
			f := newRetroFixture(t)
			f.agent.PositionFile = newAgentDeclForJ1Test(t, f.s, "担当範囲").PositionFile
			f.learnable(t, StatusDone)
			newSideUnclassified(t, f.s, "to classify")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.override = func(j JudgmentPoint) (JudgmentLaunchOutput, bool) {
				if j != JudgmentJ1 {
					return JudgmentLaunchOutput{}, false
				}
				switch how {
				case "stopped":
					if _, err := f.s.RequestCycleStop(context.Background(), CycleSidePlan); err != nil {
						t.Error(err)
					}
				case "rate_limited":
					return JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}, true
				case "error":
					cancel()
				}
				return JudgmentLaunchOutput{Result: RunResultErrored}, true
			}
			plan := f.input(CycleSidePlan)
			plan.StartSide = func(_ context.Context, side CycleSide) error {
				if side == CycleSideRetro {
					f.run(t, f.input(CycleSideRetro))
				}
				return nil
			}
			res, err := f.s.RunCycle(ctx, plan)
			if (err != nil) != (how == "error") {
				t.Fatalf("plan: %v", err)
			}
			if how != "error" && string(res.Cycle.EndReason) != how {
				t.Fatalf("plan end reason = %s", res.Cycle.EndReason)
			}
			if f.called(JudgmentJ6) != 1 {
				t.Errorf("J6 = %d, want 1", f.called(JudgmentJ6))
			}
		})
	}
}

// 受入基準 3: 計画の側と実行の側は、学びも改修の提案も呼ばない。
func TestRetro_PlanAndExecSidesDoNotLearnOrImprove(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.agent.ImproveThreshold = 1
	f.learnable(t, StatusDone)
	f.occ(t, f.challenge(t, StatusDone), "plan_rejected", "bad", "context")
	for _, side := range []CycleSide{CycleSidePlan, CycleSideExec} {
		res := f.run(t, f.input(side))
		if slices.Contains(phaseNames(res), CyclePhaseLearn) || slices.Contains(phaseNames(res), CyclePhaseImprove) {
			t.Errorf("%s phases = %v", side, phaseNames(res))
		}
		work, err := f.s.CountCycleWorkForSide(context.Background(), f.agent, nil, side)
		if err != nil || work.Stages.Learn+work.Stages.Improve != 0 {
			t.Errorf("%s work = %+v, %v", side, work, err)
		}
	}
	if f.called(JudgmentJ6)+f.called(JudgmentJ8) != 0 {
		t.Errorf("calls = %v", f.calls)
	}
}

// 受入基準 4: 改修の提案は、しきい値に達したときだけ 1 回。見送った出来事が残っても、呼び直さず始め直しもしない。
func TestRetro_ImproveIsCalledOnceAtTheThreshold(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.agent.ImproveThreshold = 2
	c := f.challenge(t, StatusDone)
	f.occ(t, c, "plan_rejected", "bad", "context")
	f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ8) != 0 {
		t.Fatalf("J8 below the threshold: %d", f.called(JudgmentJ8))
	}
	f.occ(t, c, "plan_rejected", "bad", "context")
	if got := f.startReason(t, CycleSideRetro); got != CycleStartStarted {
		t.Fatalf("start = %s", got)
	}
	res := f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ8) != 1 || res.Cycle.EndReason != CycleEndSettled {
		t.Fatalf("J8 = %d, end = %s", f.called(JudgmentJ8), res.Cycle.EndReason)
	}
	if got := f.startReason(t, CycleSideRetro); got != CycleStartNoWork {
		t.Errorf("start after an empty proposal = %s, want no_work", got)
	}
	f.learnable(t, StatusDone)
	f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ6) != 1 || f.called(JudgmentJ8) != 1 {
		t.Errorf("J6 = %d, J8 = %d, want the empty proposal not to be asked again", f.called(JudgmentJ6), f.called(JudgmentJ8))
	}
}

// 受入基準 6: 対応待ちの課題は自動では学ばない。完了すると 1 回でまとめて学ぶ。ID を指定すれば学ぶ。
func TestRetro_HeldChallengesAreLearnedWhenFinished(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	held := f.learnable(t, StatusAwaitingHuman)
	f.occ(t, held, "plan_rejected", "bad", nil)
	f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ6) != 0 {
		t.Fatal("learned a held challenge automatically")
	}
	f.setStatus(t, held, StatusDone)
	f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ6) != 1 || f.unclassified(t) != 0 {
		t.Fatalf("J6 = %d, unclassified = %d", f.called(JudgmentJ6), f.unclassified(t))
	}

	other := f.learnable(t, StatusAwaitingHuman)
	cyc, err := f.s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: "learn", BudgetUSD: f.agent.CycleBudgetUSD, Side: CycleSideRetro})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.s.LearnJ6(context.Background(), J6AutoInput{ChallengeID: &other, AgentDecl: f.pinned(), Invoker: f.invoker, CycleID: cyc.ID})
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("individual learn = %+v, %v", res, err)
	}
}

// 受入基準 7: 呼んだ後に判断点 1 回分の余りが残らなければ呼ばず、止まりの印を書かない。実行の側は起動できる。
func TestRetro_YieldsTheSharedBudget(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	call := f.agent.JudgmentBudgetFor(JudgmentJ6)
	f.agent.CycleBudgetUSD = call*2 - 0.01
	f.learnable(t, StatusDone)
	execCycle := f.begin(t, CycleSideExec)
	res := f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ6) != 0 || res.Cycle.EndReason != CycleEndBudget {
		t.Fatalf("J6 = %d, end = %s", f.called(JudgmentJ6), res.Cycle.EndReason)
	}
	if f.count(t, `SELECT COUNT(*) FROM cycle WHERE halt_reason IS NOT NULL`) != 0 {
		t.Error("a halt mark was written")
	}
	if err := f.s.checkCycleBudget(context.Background(), execCycle.ID, call); err != nil {
		t.Errorf("the exec side cannot launch: %v", err)
	}
	// ラウンドの終わりの自動の開始も、余りが無い間は始めない。
	in := f.input(CycleSideExec)
	in.StartSide = func(context.Context, CycleSide) error { t.Error("started without a margin"); return nil }
	if err := f.s.startRetroIfDue(context.Background(), in, true); err != nil {
		t.Fatal(err)
	}
	// 呼ばない判断点（改修の提案）の上限額が小さくても、呼ぶ学びの余りが無ければ始めない。
	f.agent.JudgmentBudgetUSD.J8 = call / 2
	if err := f.s.startRetroIfDue(context.Background(), in, false); err != nil {
		t.Fatal(err)
	}
	// ちょうど 1 回分の余りが残るなら呼ぶ。
	f.agent.CycleBudgetUSD = call * 2
	pinCycleBudget(t, f.s, f.agent.CycleBudgetUSD)
	f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ6) != 1 {
		t.Errorf("J6 with an exact margin = %d, want 1", f.called(JudgmentJ6))
	}
}

// 受入基準 8: ほかの側の止まりの印で呼ばず、振り返りの側の利用上限はほかの側を止める。
func TestRetro_HaltMarksCrossAllSides(t *testing.T) {
	t.Parallel()
	for name, reason := range map[string]CycleEndReason{"budget": CycleEndBudget, "rate_limited": CycleEndRateLimited} {
		t.Run("exec halts with "+name, func(t *testing.T) {
			f := newRetroFixture(t)
			f.learnable(t, StatusDone)
			f.learnable(t, StatusDone)
			execCycle := f.begin(t, CycleSideExec)
			cyid, _ := parseCycleID(execCycle.ID)
			f.before = func(JudgmentPoint) {
				time.Sleep(2 * time.Millisecond)
				if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
					return f.s.haltCycleTx(context.Background(), tx, cyid, reason)
				}); err != nil {
					t.Error(err)
				}
			}
			res := f.run(t, f.input(CycleSideRetro))
			if f.called(JudgmentJ6) != 1 || res.Cycle.EndReason != reason {
				t.Errorf("J6 = %d, end = %s, want 1 and %s", f.called(JudgmentJ6), res.Cycle.EndReason, reason)
			}
		})
	}
	t.Run("retro hits the usage limit", func(t *testing.T) {
		f := newRetroFixture(t)
		f.learnable(t, StatusDone)
		plan, execCycle := f.begin(t, CycleSidePlan), f.begin(t, CycleSideExec)
		time.Sleep(2 * time.Millisecond)
		f.override = func(JudgmentPoint) (JudgmentLaunchOutput, bool) {
			return JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}, true
		}
		in := f.input(CycleSideRetro)
		in.Continue = func(context.Context) error { t.Error("restarted after a usage limit"); return nil }
		if res := f.run(t, in); res.Cycle.EndReason != CycleEndRateLimited {
			t.Fatalf("end = %s", res.Cycle.EndReason)
		}
		for _, c := range []*Cycle{plan, execCycle} {
			if err := f.s.checkCycleBudget(context.Background(), c.ID, 0.01); !errors.Is(err, errHaltedByOtherSideRateLimit) {
				t.Errorf("%s: %v, want the halt of the retro side", c.Side, err)
			}
		}
	})
}

// 受入基準 9: 読めない記録の課題は見送り、ほかの学びと改修の提案を続ける。それだけが残れば始め直さない。
func TestRetro_SkipsAChallengeWithAnUnreadableRecord(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.agent.ImproveThreshold = 1
	broken := f.learnable(t, StatusDone)
	f.brokenConflictFix(t, broken)
	f.learnable(t, StatusDone)
	f.occ(t, f.challenge(t, StatusDone), "plan_rejected", "bad", "context")
	in := f.input(CycleSideRetro)
	in.Continue = func(context.Context) error { t.Error("restarted for a skipped challenge"); return nil }
	res := f.run(t, in)
	if res.Cycle.EndReason != CycleEndSettled || f.called(JudgmentJ6) != 1 || f.called(JudgmentJ8) != 1 {
		t.Fatalf("end = %s, calls = %v", res.Cycle.EndReason, f.calls)
	}
	learn := phaseOfResult(t, res, CyclePhaseLearn)
	if len(learn.NotStarted) != 1 || learn.NotStarted[0].ChallengeID != broken || learn.NotStarted[0].Reason != NotStartedInputUnreadable || learn.NotStarted[0].Detail == "" {
		t.Errorf("not started = %+v", learn.NotStarted)
	}
	if got := f.startReason(t, CycleSideRetro); got != CycleStartNoWork {
		t.Errorf("start = %s, want no_work", got)
	}
}

// 失敗が続く課題は、連続の失敗の上限まで呼んで外し、終わる。
func TestRetro_FailuresAreRetriedByTheNextCycleUpToTheLimit(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.learnable(t, StatusDone)
	f.override = func(JudgmentPoint) (JudgmentLaunchOutput, bool) {
		return JudgmentLaunchOutput{Result: RunResultErrored}, true
	}
	for i := 1; i <= judgmentFailureLimit(f.agent); i++ {
		in := f.input(CycleSideRetro)
		in.Continue = func(context.Context) error { t.Error("restarted for a failed learning"); return nil }
		res := f.run(t, in)
		if res.Cycle.EndReason != CycleEndSettled || f.called(JudgmentJ6) != i {
			t.Fatalf("cycle %d: end = %s, J6 = %d", i, res.Cycle.EndReason, f.called(JudgmentJ6))
		}
	}
	if got := f.startReason(t, CycleSideRetro); got != CycleStartNoWork {
		t.Errorf("start at the failure limit = %s, want no_work", got)
	}
}

// flywheel#1925: 学びが同じ入力のまま上限額に当たり続けたら、振り返りの側は、その課題のために始まらなくなり、
// 始めても学びを呼ばない。学びの上限額を上げると、また始まる。
func TestRetro_RepeatedBudgetExhaustionStopsRestartingForTheChallenge(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	c := f.learnable(t, StatusDone)
	f.override = func(JudgmentPoint) (JudgmentLaunchOutput, bool) {
		return JudgmentLaunchOutput{Result: RunResultBudgetExhausted}, true
	}
	for i := 1; i <= judgmentBudgetRepeatLimit; i++ {
		if got := f.startReason(t, CycleSideRetro); got != CycleStartStarted {
			t.Fatalf("cycle %d: start = %s", i, got)
		}
		in := f.input(CycleSideRetro)
		in.Continue = func(context.Context) error { t.Error("restarted for a budget-exhausted learning"); return nil }
		res := f.run(t, in)
		if res.Cycle.EndReason != CycleEndSettled || f.called(JudgmentJ6) != i {
			t.Fatalf("cycle %d: end = %s, J6 = %d", i, res.Cycle.EndReason, f.called(JudgmentJ6))
		}
	}
	if got := f.startReason(t, CycleSideRetro); got != CycleStartNoWork {
		t.Errorf("start at the limit = %s, want no_work", got)
	}
	res := f.run(t, f.input(CycleSideRetro)) // 人が手で始めても、学びは呼ばない
	if f.called(JudgmentJ6) != judgmentBudgetRepeatLimit {
		t.Fatalf("J6 = %d after the limit", f.called(JudgmentJ6))
	}
	var shown bool
	for _, p := range res.Phases {
		for _, ns := range p.NotStarted {
			shown = shown || (ns.ChallengeID == c && ns.Reason == NotStartedFailureLimit)
		}
	}
	if !shown {
		t.Errorf("the skipped challenge is not in not_started: %+v", res.Phases)
	}

	f.agent.JudgmentBudgetUSD.J6++
	f.override = nil
	if got := f.startReason(t, CycleSideRetro); got != CycleStartStarted {
		t.Fatalf("start after raising the budget = %s", got)
	}
	f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ6) != judgmentBudgetRepeatLimit+1 || f.unclassified(t) != 0 {
		t.Errorf("J6 = %d, unclassified = %d", f.called(JudgmentJ6), f.unclassified(t))
	}
}

// 記憶の置き場の環境の失敗は次の周へ回す。ほかの側のラウンドの終わりと自分の終わりでは始め直さず、
// サイクルの終わりや利用者の操作の後は始め、置き場が直れば学べる。
func TestRetro_MemoryEnvironmentFailureIsRetriedByLaterTriggers(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("permission errors cannot be produced as root")
	}
	f := newRetroFixture(t)
	f.memory = []any{j6Mem("create", "tacit", "retro-note")}
	f.learnable(t, StatusDone)
	if err := os.MkdirAll(f.memRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.memRoot, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(f.memRoot, 0o755) }()
	in := f.input(CycleSideRetro)
	in.Continue = func(context.Context) error { t.Error("restarted for an unwritten learning"); return nil }
	f.run(t, in)
	if f.called(JudgmentJ6) != 1 || f.unclassified(t) != 1 {
		t.Fatalf("J6 = %d, unclassified = %d", f.called(JudgmentJ6), f.unclassified(t))
	}
	started := 0
	exec := f.input(CycleSideExec)
	exec.StartSide = func(context.Context, CycleSide) error { started++; return nil }
	if err := f.s.startRetroIfDue(context.Background(), exec, true); err != nil || started != 0 {
		t.Fatalf("round end: started = %d, %v", started, err)
	}
	if err := f.s.startRetroIfDue(context.Background(), exec, false); err != nil || started != 1 {
		t.Fatalf("cycle end: started = %d, %v", started, err)
	}
	if err := os.Chmod(f.memRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ6) != 2 || f.unclassified(t) != 0 {
		t.Errorf("after the repair: J6 = %d, unclassified = %d", f.called(JudgmentJ6), f.unclassified(t))
	}
}

// 利用者の操作の後に始めるのは、承認と取り下げだけ。
func TestRetro_StartsAfterApprovalAndWithdrawalOnly(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.learnable(t, StatusDone)
	for _, trig := range CycleTriggerValues() {
		due, err := f.s.RetroDueAfterOperation(context.Background(), f.agent, trig)
		if err != nil {
			t.Fatal(err)
		}
		if want := trig == CycleTriggerApprove || trig == CycleTriggerWithdraw; due != want {
			t.Errorf("after %s: due = %v, want %v", trig, due, want)
		}
	}
}

// 振り返りの側の周は、課題の区分の導出（走っているか・予算で止まったか）に入れない。
func TestRetro_DoesNotAffectTheProgressOfImplementation(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	read := func() *OverviewCycle {
		var out *OverviewCycle
		if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
			var err error
			out, err = f.s.readOverviewCycle(context.Background(), tx, f.agent)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	exec := f.begin(t, CycleSideExec)
	if _, err := f.s.EndCycleWithReason(context.Background(), exec.ID, CycleResultCompleted, CycleEndSettled); err != nil {
		t.Fatal(err)
	}
	retro := f.begin(t, CycleSideRetro)
	if read().Running {
		t.Error("a running retro cycle counts as implementation work")
	}
	if _, err := f.s.EndCycleWithReason(context.Background(), retro.ID, CycleResultCompleted, CycleEndBudget); err != nil {
		t.Fatal(err)
	}
	if got := read().LastEndReason; got == nil || *got != CycleEndSettled {
		t.Errorf("last end reason = %v, want the exec side's", got)
	}
}

// 終わり際に学べる課題が残っていれば、振り返りの側を始め直す。起票した課題があれば計画の側を始める。
func TestRetro_RestartsItselfAndStartsThePlanSide(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.agent.MemoryDir, f.agent.MemoryDirDeclared = "mem", true
	f.followup = []any{map[string]any{"title": "続き", "description": "残った項目"}}
	f.learnable(t, StatusDone)
	// 計画の側に進めるもの（未分類の課題）がある。
	newSideUnclassified(t, f.s, "to classify")
	in := f.input(CycleSideRetro)
	var once sync.Once
	in.WorkspaceGit = &fakeWorkspaceGit{changed: true, sha: "abc", onCommit: func() {
		once.Do(func() { f.learnable(t, StatusDone) })
	}}
	restarted := 0
	var started []CycleSide
	in.Continue = func(context.Context) error { restarted++; return nil }
	in.StartSide = func(_ context.Context, side CycleSide) error { started = append(started, side); return nil }
	f.run(t, in)
	if restarted != 1 {
		t.Errorf("restarted = %d, want 1", restarted)
	}
	if !slices.Equal(started, []CycleSide{CycleSidePlan}) {
		t.Errorf("started = %v, want the plan side", started)
	}
}

// 起票が無ければ、計画の側に進めるものがあっても始めない。
func TestRetro_DoesNotStartThePlanSideWithoutFiling(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.learnable(t, StatusDone)
	newSideUnclassified(t, f.s, "to classify")
	if got := f.startReason(t, CycleSidePlan); got != CycleStartStarted {
		t.Fatalf("precondition: plan = %s", got)
	}
	in := f.input(CycleSideRetro)
	in.StartSide = func(_ context.Context, side CycleSide) error { t.Errorf("started %s", side); return nil }
	f.run(t, in)
	if f.called(JudgmentJ6) != 1 {
		t.Errorf("J6 = %d", f.called(JudgmentJ6))
	}
}

// 受入基準 10: 振り返りの側は 2 つ走らず、分ける前の排他が生きていれば始めない。同じ課題の学びを同時に呼ばない。
func TestRetro_IsExclusive(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	c := f.learnable(t, StatusDone)
	f.before = func(JudgmentPoint) {
		f.before = nil
		if _, err := f.s.RunCycle(context.Background(), f.input(CycleSideRetro)); !errors.Is(err, ErrLocked) {
			t.Errorf("second retro cycle: %v, want ErrLocked", err)
		}
		if got := f.startReason(t, CycleSideRetro); got != CycleStartAlreadyRunning {
			t.Errorf("start = %s", got)
		}
		own, err := f.s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: "learn", BudgetUSD: f.agent.CycleBudgetUSD, Side: CycleSideRetro})
		if err != nil {
			t.Error(err)
			return
		}
		if _, err := f.s.LearnJ6(context.Background(), J6AutoInput{ChallengeID: &c, AgentDecl: f.pinned(), Invoker: f.invoker, CycleID: own.ID}); !errors.Is(err, ErrRunInProgress) {
			t.Errorf("concurrent learn: %v, want ErrRunInProgress", err)
		}
	}
	f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ6) != 1 {
		t.Errorf("J6 = %d", f.called(JudgmentJ6))
	}
	legacy := f.begin(t, CycleSideNone)
	if _, err := f.s.RunCycle(context.Background(), f.input(CycleSideRetro)); !errors.Is(err, ErrLocked) {
		t.Errorf("with the legacy lock %s: %v", legacy.ID, err)
	}
}

// 受入基準 11: 3 つの側の書き出しは重ならない。
func TestRetro_BackupsOfThreeSidesDoNotOverlap(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.agent.MemoryDir, f.agent.MemoryDirDeclared = "mem", true
	var mu sync.Mutex
	inFlight, maxInFlight, commits := 0, 0, 0
	onCommit := func() {
		mu.Lock()
		inFlight++
		commits++
		maxInFlight = max(maxInFlight, inFlight)
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
	}
	var wg sync.WaitGroup
	for _, side := range []CycleSide{CycleSidePlan, CycleSideExec, CycleSideRetro} {
		in := f.input(side)
		in.WorkspaceGit = &fakeWorkspaceGit{changed: true, sha: "abc", onCommit: onCommit}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.s.RunCycle(context.Background(), in); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if commits != 3 || maxInFlight != 1 {
		t.Errorf("commits = %d, max in flight = %d", commits, maxInFlight)
	}
}

// 受入基準 12: auto_cycle が偽なら自動では始めず、「サイクルを回す」の数えには入る。
func TestRetro_AutoCycleOff(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.agent.AutoCycle = false
	f.learnable(t, StatusDone)
	exec := f.input(CycleSideExec)
	exec.StartSide = func(context.Context, CycleSide) error { t.Error("started with auto_cycle off"); return nil }
	f.run(t, exec)
	if got := f.startReason(t, CycleSideRetro); got != CycleStartDisabled {
		t.Errorf("start = %s", got)
	}
	ready, err := f.s.ReadCycleSideReadiness(context.Background(), f.agent, nil)
	if err != nil || len(ready) != 3 || ready[2] != (CycleSideReadiness{Side: CycleSideRetro, HasWork: true}) {
		t.Fatalf("readiness = %+v, %v", ready, err)
	}
	f.run(t, f.input(CycleSideRetro))
	if f.called(JudgmentJ6) != 1 {
		t.Errorf("J6 = %d", f.called(JudgmentJ6))
	}
}

// 受入基準 13（core の分）: 状況の側の要素と、側ごと・全部の止める指示。
func TestRetro_StatusAndStop(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	execCycle, retro := f.begin(t, CycleSideExec), f.begin(t, CycleSideRetro)
	st, err := f.s.ReadCycleStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Sides) != 3 || st.Sides[2].Side != CycleSideRetro || st.Sides[2].State != CycleStateRunning {
		t.Fatalf("sides = %+v", st.Sides)
	}
	only, err := f.s.RequestCycleStop(context.Background(), CycleSideRetro)
	if err != nil || !slices.Equal(only.CycleIDs, []string{retro.ID}) {
		t.Fatalf("stop retro = %+v, %v", only, err)
	}
	all, err := f.s.RequestCycleStop(context.Background(), CycleSideNone)
	if err != nil || !slices.Equal(all.CycleIDs, []string{execCycle.ID, retro.ID}) {
		t.Fatalf("stop all = %+v, %v", all, err)
	}
}

// 受入基準 15: 書き出しと読み込みで、振り返りの側のサイクルが戻る。
func TestRetro_ExportAndImportKeepTheSide(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.learnable(t, StatusDone)
	res := f.run(t, f.input(CycleSideRetro))
	data, _, err := f.s.Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dst := newStoreForTest(t)
	if _, err := dst.Import(context.Background(), data); err != nil {
		t.Fatal(err)
	}
	side, err := dst.sideOfCycle(context.Background(), res.Cycle.ID)
	if err != nil || side != CycleSideRetro {
		t.Errorf("side = %q, %v", side, err)
	}
}

// 個別の learn・improve は余りを残す決まりを当てないが、上限を超えて断っても止まりの印を書かない（ほかの側を止めない）。
func TestRetro_IndividualOperationOverBudgetDoesNotHaltTheOtherSides(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	call := f.agent.JudgmentBudgetFor(JudgmentJ6)
	execCycle := f.begin(t, CycleSideExec)
	c := f.learnable(t, StatusDone)
	own, err := f.s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: "learn", BudgetUSD: call / 2, Side: CycleSideRetro})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.LearnJ6(context.Background(), J6AutoInput{ChallengeID: &c, AgentDecl: f.pinned(), Invoker: f.invoker, CycleID: own.ID})
	if !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("learn over budget: %v", err)
	}
	if f.count(t, `SELECT COUNT(*) FROM cycle WHERE halt_reason IS NOT NULL`) != 0 {
		t.Error("a halt mark was written")
	}
	// 上限は宣言の 1 つだけなので、個別の操作の周が小さい額で始まった後は、宣言の額へ戻してから実行の側を確かめる。
	pinCycleBudget(t, f.s, f.agent.CycleBudgetUSD)
	if err := f.s.checkCycleBudget(context.Background(), execCycle.ID, call); err != nil {
		t.Errorf("the exec side cannot launch: %v", err)
	}
}

// 受入基準 2（実行の側）: 実行の側のサイクルが止める指示・利用上限・誤りで終わっても、振り返りの側が始まり、
// 完了した課題の学びを 1 回呼ぶ。利用上限のときは、止まりの印の後に始まった振り返りの側のサイクルで学ぶ。
func TestRetro_LearnsAfterTheExecSideEndsAbnormally(t *testing.T) {
	t.Parallel()
	for _, how := range []CycleEndReason{CycleEndStopped, CycleEndRateLimited, CycleEndError} {
		t.Run(string(how), func(t *testing.T) {
			f := newRoundsFixture(t)
			j6 := newJ6FixtureOn(t, f.s)
			// 課題は、実行の側が異常で終わる直前に完了する（それより前のラウンドの終わりの振り返りでは学べない）。
			done := j6.challenge(t, StatusAwaitingHuman)
			j6.occ(t, done, "plan_rejected", "bad", nil)
			var finishOnce sync.Once
			finish := func() { finishOnce.Do(func() { j6.setStatus(t, done, StatusDone) }) }

			var mu sync.Mutex
			j6Calls := 0
			base := f.invoker(t)
			inv := &cycleFakeInvoker{handle: func(c cycleCall) JudgmentLaunchOutput {
				switch c.Judgment {
				case JudgmentJ6:
					mu.Lock()
					j6Calls++
					mu.Unlock()
					occ := j6.firstUnclassified(t)
					return j6Out([]any{j6Cls(occ, "none", "prompt")}, nil, nil, nil)
				case JudgmentJ5:
					// 利用上限: 実行の側が呼ぶ完了の検証が利用上限に当たり、実行の側が止まりの印を書く。
					if how == CycleEndRateLimited {
						finish()
						return JudgmentLaunchOutput{Result: RunResultErrored, RateLimited: true}
					}
				}
				return base.handle(c)
			}}
			if how == CycleEndRateLimited {
				f.toVerifying(t)
				f.client.queue, f.client.last = nil, reviewWaitOut()
			} else {
				f.startOut(contractOut(ContractStateRunning, nil, nil))
				f.reads(contractOut(ContractStateRunning, nil, nil))
			}
			boom := errors.New("boom")
			f.onWait = func(_ context.Context, n int) error {
				if n > 20 {
					t.Error("the exec side did not end")
					return errors.New("the exec side did not end")
				}
				finish()
				switch how {
				case CycleEndStopped:
					f.requestStop(t)
				case CycleEndError:
					return boom
				}
				return nil
			}

			type retroRun struct {
				res      *CycleRunResult
				learned  int
				execOpen bool
			}
			var retros []retroRun
			exec := f.sideInput(CycleSideExec, inv)
			exec.Wait = f.wait
			exec.StartSide = func(_ context.Context, side CycleSide) error {
				if side != CycleSideRetro {
					t.Errorf("unexpected start of %s", side)
					return nil
				}
				mu.Lock()
				before := j6Calls
				mu.Unlock()
				open := countRows(t, f.s, `SELECT COUNT(*) FROM cycle WHERE side = 'exec' AND ended_at IS NULL`) == 1
				res, err := f.s.RunCycle(context.Background(), CycleRunInput{
					Side: CycleSideRetro, Trigger: "manual", AgentDecl: f.pinned(), Invoker: inv, WorkspaceGit: &fakeWorkspaceGit{},
					Wait: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
				})
				if err != nil {
					t.Errorf("retro: %v", err)
					return nil
				}
				mu.Lock()
				retros = append(retros, retroRun{res: res, learned: j6Calls - before, execOpen: open})
				mu.Unlock()
				return nil
			}
			res, err := f.s.RunCycle(context.Background(), exec)
			if how == CycleEndError {
				if !errors.Is(err, boom) {
					t.Fatalf("exec err = %v, want boom", err)
				}
			} else if err != nil {
				t.Fatalf("exec: %v", err)
			}
			execCycle := f.lastExecCycle(t)
			if execCycle.EndReason != how {
				t.Fatalf("exec end reason = %s, want %s (result %+v)", execCycle.EndReason, how, res)
			}
			if j6Calls != 1 || j6.unclassified(t) != 0 {
				t.Fatalf("J6 = %d, unclassified = %d, want 1 and 0 (retros %d)", j6Calls, j6.unclassified(t), len(retros))
			}
			learnedBy := slices.IndexFunc(retros, func(r retroRun) bool { return r.learned == 1 })
			if learnedBy < 0 || retros[learnedBy].res.Cycle.Side != CycleSideRetro {
				t.Fatalf("no retro cycle learned: %+v", retros)
			}
			if how == CycleEndRateLimited {
				if got := haltReasonOf(t, f.s, execCycle.ID); got != "rate_limited" {
					t.Fatalf("exec halt_reason = %q, want rate_limited", got)
				}
				var haltedAt string
				cyid, _ := parseCycleID(execCycle.ID)
				if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
					return tx.QueryRow(`SELECT halted_at FROM cycle WHERE id = ?`, cyid).Scan(&haltedAt)
				}); err != nil {
					t.Fatal(err)
				}
				halted, err := parseTimestamp(haltedAt)
				if err != nil {
					t.Fatal(err)
				}
				if r := retros[learnedBy]; r.res.Cycle.StartedAt.Before(halted) {
					t.Errorf("the retro cycle that learned started at %v, before the halt mark at %v", r.res.Cycle.StartedAt, halted)
				}
			}
		})
	}
}

func (f *roundsFixture) lastExecCycle(t *testing.T) *Cycle {
	t.Helper()
	var c *Cycle
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRow(`SELECT MAX(id) FROM cycle WHERE side = 'exec'`).Scan(&id); err != nil {
			return err
		}
		row, err := loadCycleByID(context.Background(), tx, id)
		if err != nil {
			return err
		}
		c = toPublicCycle(row)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return c
}

// 受入基準 15 の前半: 上げる前からある周（側を持たない周と実行の側の周。学び・改修の提案の判断を含む）は、
// いまの読み取りの口と書き出し・読み込みを通しても、行の側と値が変わらず読める。
func TestRetro_LegacyCyclesWithLearnAndImproveAreReadUnchanged(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.agent.ImproveThreshold = 1
	ctx := context.Background()
	legacy := func(side CycleSide) *Cycle {
		c, err := f.s.beginCyclePinned(ctx, BeginCycleInput{Trigger: "manual", BudgetUSD: 300, Exclusive: true, Side: side})
		if err != nil {
			t.Fatal(err)
		}
		ch := f.learnable(t, StatusDone)
		if _, err := f.s.LearnJ6(ctx, J6AutoInput{ChallengeID: &ch, AgentDecl: f.pinned(), Invoker: f.invoker, CycleID: c.ID}); err != nil {
			t.Fatalf("learn in the %q cycle: %v", side, err)
		}
		f.occ(t, ch, "plan_rejected", "bad", "context")
		if _, err := f.s.ImproveJ8(ctx, ImproveJ8Input{AgentDecl: f.pinned(), Invoker: f.invoker, CycleID: c.ID}); err != nil {
			t.Fatalf("improve in the %q cycle: %v", side, err)
		}
		ended, err := f.s.EndCycleWithReason(ctx, c.ID, CycleResultCompleted, CycleEndSettled)
		if err != nil {
			t.Fatal(err)
		}
		return ended
	}
	none, exec := legacy(CycleSideNone), legacy(CycleSideExec)
	if f.called(JudgmentJ6) != 2 || f.called(JudgmentJ8) != 2 {
		t.Fatalf("J6 = %d, J8 = %d, want 2 each", f.called(JudgmentJ6), f.called(JudgmentJ8))
	}
	snapshot := func(s *Store) string {
		t.Helper()
		var b strings.Builder
		for _, q := range []string{
			`SELECT id, trigger, started_at, ended_at, result, budget_usd, spent_usd, end_reason, rounds, side, halt_reason, halted_at FROM cycle ORDER BY id`,
			`SELECT id, cycle_id, kind, judgment, challenge_id, result, cost_usd FROM run WHERE cycle_id IS NOT NULL ORDER BY id`,
		} {
			if err := s.db.Read(ctx, func(tx *sql.Tx) error {
				rs, err := tx.Query(q)
				if err != nil {
					return err
				}
				defer func() { _ = rs.Close() }()
				cols, err := rs.Columns()
				if err != nil {
					return err
				}
				for rs.Next() {
					vals := make([]any, len(cols))
					ptrs := make([]any, len(cols))
					for i := range vals {
						ptrs[i] = &vals[i]
					}
					if err := rs.Scan(ptrs...); err != nil {
						return err
					}
					for i, v := range vals {
						if bs, ok := v.([]byte); ok {
							v = string(bs)
						}
						fmt.Fprintf(&b, "%s=%v ", cols[i], v)
					}
					b.WriteString("\n")
				}
				return rs.Err()
			}); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		return b.String()
	}
	before := snapshot(f.s)
	if !strings.Contains(before, "judgment=J6") || !strings.Contains(before, "judgment=J8") {
		t.Fatalf("the legacy cycles have no learn/improve runs:\n%s", before)
	}

	st, err := f.s.ReadCycleStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.LastResult == nil || *st.LastResult != CycleResultCompleted || st.LastEndReason == nil || *st.LastEndReason != CycleEndSettled {
		t.Errorf("top = %+v", st.CycleLastValues)
	}
	sides := map[CycleSide]CycleSideStatus{}
	for _, sd := range st.Sides {
		sides[sd.Side] = sd
	}
	if e := sides[CycleSideExec]; e.LastStartedAt == nil || !e.LastStartedAt.Equal(exec.StartedAt) || e.LastSpentUSD != exec.SpentUSD ||
		e.LastEndReason == nil || *e.LastEndReason != CycleEndSettled {
		t.Errorf("exec side = %+v, want the legacy exec cycle %+v", e.CycleLastValues, exec)
	}
	if r := sides[CycleSideRetro]; r.LastStartedAt != nil || r.LastSpentUSD != 0 {
		t.Errorf("retro side = %+v, want no cycle (the legacy cycles must not be read as retro)", r.CycleLastValues)
	}
	if _, err := f.s.CountCycleWorkForSide(ctx, f.agent, nil, CycleSideRetro); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{none.ID, exec.ID} {
		want := map[string]CycleSide{none.ID: CycleSideNone, exec.ID: CycleSideExec}[id]
		if side, err := f.s.sideOfCycle(ctx, id); err != nil || side != want {
			t.Errorf("%s side = %q, %v, want %q", id, side, err, want)
		}
	}
	if after := snapshot(f.s); after != before {
		t.Errorf("the reads changed the rows:\nbefore\n%s\nafter\n%s", before, after)
	}

	data, _, err := f.s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst := newStoreForTest(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(dst); got != before {
		t.Errorf("export and import changed the rows:\nbefore\n%s\nimported\n%s", before, got)
	}
}
