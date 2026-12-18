package core

import (
	"context"
	"database/sql"
	"testing"
)

// #1720: 止める指示を受けたサイクルでも、段を通したラウンドは rounds に数える。

func storedCycleRounds(t *testing.T, s *Store, cycleID string) int {
	t.Helper()
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT rounds FROM cycle WHERE id = ?`, cycleDBIDOf(cycleID)).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRunCycle_Stop_InTheSecondRoundCountsThatRound(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	f.agent.PositionFile = newAgentDeclForJ1Test(t, f.s, "担当範囲").PositionFile
	f.startOut(contractOut(ContractStateRunning, nil, nil))
	f.reads(contractOut(ContractStateRunning, nil, nil))
	f.onWait = func(context.Context, int) error {
		mustCreateChallenge(t, f.s, "second-round") // 2 回目のラウンドの分類の段が扱う
		return nil
	}
	inv := f.invoker(t)
	handle := inv.handle
	inv.handle = func(c cycleCall) JudgmentLaunchOutput {
		if c.Judgment == JudgmentJ1 {
			f.requestStop(t)
		}
		return handle(c)
	}

	res := f.runCycle(t, f.input(inv))

	if res.Cycle.EndReason != CycleEndStopped {
		t.Fatalf("end_reason = %q, want stopped", res.Cycle.EndReason)
	}
	classified := 0
	for _, p := range res.Phases {
		if p.Phase == CyclePhaseClassify {
			classified = len(p.Items)
		}
	}
	if classified != 1 {
		t.Fatalf("classify items = %d, want 1 (the premise: the second round ran the classify phase)", classified)
	}
	if got := storedCycleRounds(t, f.s, res.Cycle.ID); res.Cycle.Rounds != 2 || got != 2 {
		t.Errorf("rounds = %d (stored %d), want 2", res.Cycle.Rounds, got)
	}
}

func TestRunCycle_Stop_BeforeAnyPhaseDoesNotCountTheRound(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	in := f.input(f.invoker(t))
	in.OnBegin = func(string) { f.requestStop(t) }

	res := f.runCycle(t, in)

	if got := storedCycleRounds(t, f.s, res.Cycle.ID); res.Cycle.EndReason != CycleEndStopped || got != 0 {
		t.Errorf("end_reason = %q, rounds = %d, want stopped/0", res.Cycle.EndReason, got)
	}
}

func TestRunCycle_Retro_Stop_AfterLearnCountsTheRound(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	f.learnable(t, StatusDone)
	f.before = func(j JudgmentPoint) {
		if j == JudgmentJ6 {
			if _, err := f.s.RequestCycleStop(context.Background(), CycleSideRetro); err != nil {
				t.Error(err)
			}
		}
	}

	res := f.run(t, f.input(CycleSideRetro))

	if got := storedCycleRounds(t, f.s, res.Cycle.ID); res.Cycle.EndReason != CycleEndStopped || res.Cycle.Rounds != 1 || got != 1 {
		t.Errorf("end_reason = %q, rounds = %d (stored %d), want stopped/1", res.Cycle.EndReason, res.Cycle.Rounds, got)
	}
}

// #1720: 終わりの段の途中で、そのサイクルが見送った保留に回答が記録されたら、次のサイクルを始める
// （見送りを数えないのは、回答の無い保留だけ）。
func TestRunCycle_Continue_CalledWhenADeferredHoldIsAnsweredDuringTheEndPhases(t *testing.T) {
	t.Parallel()
	for _, from := range []Status{StatusUnclassified, StatusVerifying} {
		t.Run(string(from), func(t *testing.T) {
			t.Parallel()
			f := newRoundsFixture(t)
			f.startOut(contractOut(ContractStateRunning, nil, nil))
			f.reads(contractOut(ContractStateRunning, nil, nil), reviewWaitOut())
			f.seedLearnAndImprove(t)
			f.agent.MemoryDir, f.agent.MemoryDirDeclared = "mem", true
			f.wg.changed = true
			f.wg.onCommit = func() {
				id, err := holdViaEntrance(t, f.s, from, HoldKindHuman, HoldOptionsInput{StopKind: StopKindVerifyUncertain, SupervisorEnabled: true})
				if err != nil {
					t.Error(err)
					return
				}
				cid, _ := parseChallengeID(id)
				mexec(t, f.s, `UPDATE hold SET deferred_cycle_id = (SELECT MAX(id) FROM cycle), deferred_count = 1 WHERE challenge_id = ?`, cid)
				answerHoldForTest(t, f.s, id, "回答")
			}
			p := &continueProbe{}
			in := f.input(f.invoker(t))
			in.Continue = p.hook(f)

			res := f.runCycle(t, in)

			if res.Cycle.EndReason != CycleEndSettled {
				t.Fatalf("end_reason = %q, want settled", res.Cycle.EndReason)
			}
			if p.calls != 1 || !res.Continued {
				t.Errorf("Continue calls = %d, Continued = %v, want 1/true", p.calls, res.Continued)
			}
		})
	}
}
