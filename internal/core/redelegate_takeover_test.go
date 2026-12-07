package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// このファイルは、委譲の止まりの保留に「引き取る」と答えられることの試験（flywheel#1615）。

// escalateWithFreeOptions は、スーパーバイザーに、自由な選択肢を付けて開いている保留をオーナーへ上げさせる。
func escalateWithFreeOptions(t *testing.T, s *Store, decl *AgentDeclaration, cycleID string) {
	t.Helper()
	inv := &fakeJudgmentInvoker{result: svResult(map[string]any{
		"hand": "escalate", "findings": "FINDINGS", "recommendation": "RECOMMENDATION",
		"options": []map[string]any{
			{"label": "親が作業ツリーを引き取る", "description": "DESC-A"},
			{"label": "もう一度走らせる"},
		},
	})}
	res, err := s.superviseStage(context.Background(), CycleRunInput{AgentDecl: decl, Invoker: inv}, cycleID, nil)
	if err != nil {
		t.Fatalf("superviseStage: %v", err)
	}
	if res.SuperviseHands[HandEscalate] != 1 {
		t.Fatalf("hands = %v, want escalate:1", res.SuperviseHands)
	}
}

func holdOptionIDs(h Hold) []string {
	var ids []string
	for _, o := range h.Options {
		ids = append(ids, o.ID)
	}
	return ids
}

var delegationStopOptionIDs = []string{"redelegate", "replan", "takeover", "stop"}

// 判断点が自由な選択肢を書いて上げても、失敗の保留の選択肢は決まった 4 つのままで、判断点の案は推奨の文に残る。
// 「引き取る」で答えると委譲は始まらず、PR で完了の検証へ進む。
func TestSupervisorEscalate_FailedDelegationKeepsTakeoverOption(t *testing.T) {
	t.Parallel()
	f, _ := failedFlowRun(t)
	escalateWithFreeOptions(t, f.s, f.agent, f.cycle(t, 300))
	h := f.detail(t, f.cid).Holds[0]
	if got := holdOptionIDs(h); !slices.Equal(got, delegationStopOptionIDs) {
		t.Fatalf("options = %v, want %v", got, delegationStopOptionIDs)
	}
	rec := f.queryString(t, `SELECT supervisor_recommendation FROM hold WHERE challenge_id = 1`).String
	for _, want := range []string{"RECOMMENDATION", "親が作業ツリーを引き取る", "DESC-A", "もう一度走らせる"} {
		if !strings.Contains(rec, want) {
			t.Errorf("recommendation = %q, want it to contain %q", rec, want)
		}
	}

	f.answerOption(t, "takeover", "手で仕上げた")
	f.poll(t)
	if _, err := f.start(t); !errors.Is(err, ErrValidation) {
		t.Errorf("start of a taken over task: err = %v, want ErrValidation", err)
	}
	if len(f.client.starts) != 1 {
		t.Errorf("starts = %d, want 1", len(f.client.starts))
	}
	if _, err := f.s.CompleteTakenOverTask(context.Background(), ChannelCLI, "T-1", testPRURL, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, f.cid); got != StatusVerifying {
		t.Errorf("status = %s, want verifying", got)
	}
}

// failureLimitHeld は、委譲の連続失敗の上限の保留が開いた課題を作る。
func failureLimitHeld(t *testing.T) (*delegateFixture, string, Hold) {
	t.Helper()
	f := newResumeFixture(t)
	id := f.newInProgress(t, "t", "P1", planSpec(nil))
	f.deleg.queue = []JudgmentLaunchOutput{failOut(RunResultErrored), failOut(RunResultErrored)}
	for range 2 {
		f.topUpImplBudget(t, id)
		f.runDelegation(t, id)
	}
	f.topUpImplBudget(t, id)
	f.runDelegation(t, id) // 上限: 起動せず保留
	wantLastHoldStop(t, f.s, "delegate_stopped/pending")
	d := f.detail(t, id)
	return f, id, d.Holds[len(d.Holds)-1]
}

func (f *delegateFixture) answerHoldOption(t *testing.T, id, option string) {
	t.Helper()
	if _, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{
		ChallengeID: id, Option: option, ExpectedVersion: f.detail(t, id).Version,
	}, f.relayedAttestation(t, id)); err != nil {
		t.Fatalf("answer %s: %v", option, err)
	}
}

func TestFailureLimitHold_TakeoverStopsDelegationAndPRGoesToVerification(t *testing.T) {
	t.Parallel()
	f, id, h := failureLimitHeld(t)
	if got := holdOptionIDs(h); !slices.Equal(got, delegationStopOptionIDs) || h.OptionRequired {
		t.Fatalf("options = %v required=%v, want %v and free text allowed", got, h.OptionRequired, delegationStopOptionIDs)
	}
	// 画面のボタンでは、ほかの失敗の保留と同じく「計画を作り直す」だけを選べない（問いの一覧と課題の詳細の両方）。
	wantButtons := []bool{true, false, true, true}
	if !slices.Equal(h.OptionButtons, wantButtons) {
		t.Errorf("buttons = %v, want %v", h.OptionButtons, wantButtons)
	}
	open, err := f.s.ListUnansweredHolds(context.Background())
	if err != nil || len(open) != 1 || !slices.Equal(open[0].OptionButtons, wantButtons) {
		t.Errorf("unanswered holds = %+v (err %v), want buttons %v", open, err, wantButtons)
	}

	escalateWithFreeOptions(t, f.s, f.agent, f.cycle(t, 300))
	d := f.detail(t, id)
	if got := holdOptionIDs(d.Holds[len(d.Holds)-1]); !slices.Equal(got, delegationStopOptionIDs) {
		t.Fatalf("options after escalate = %v, want %v", got, delegationStopOptionIDs)
	}

	f.answerHoldOption(t, id, "takeover")
	if d := f.detail(t, id); !d.Tasks[0].TakenOver {
		t.Fatalf("task = %+v, want taken over", d.Tasks[0])
	}
	n := len(f.deleg.launched())
	f.topUpImplBudget(t, id)
	f.runDelegation(t, id)
	if len(f.deleg.launched()) != n {
		t.Errorf("launched = %d, want %d (a taken over task is not delegated)", len(f.deleg.launched()), n)
	}
	task := f.detail(t, id).Tasks[0]
	if _, err := f.s.CompleteTakenOverTask(context.Background(), ChannelCLI, task.ID, testPRURL, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.detail(t, id).Status; got != StatusVerifying {
		t.Errorf("status = %s, want verifying", got)
	}
}

func TestFailureLimitHold_ReplanAndStopOptionsTakeEffect(t *testing.T) {
	t.Parallel()
	t.Run("replan", func(t *testing.T) {
		t.Parallel()
		f, id, _ := failureLimitHeld(t)
		f.answerHoldOption(t, id, "replan")
		if got := f.detail(t, id).Status; got != StatusClassified {
			t.Errorf("status = %s, want classified", got)
		}
	})
	t.Run("stop", func(t *testing.T) {
		t.Parallel()
		f, id, _ := failureLimitHeld(t)
		f.answerHoldOption(t, id, "stop")
		if got := f.detail(t, id).Tasks[0].Status; got != TaskStatusCancelled {
			t.Errorf("task status = %s, want cancelled", got)
		}
	})
}
