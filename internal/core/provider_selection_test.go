package core

import (
	"context"
	"testing"
)

type providerJudgment struct {
	engine string
	call   func(JudgmentLaunchInput) JudgmentLaunchOutput
}

func (p providerJudgment) Engine() string                  { return p.engine }
func (p providerJudgment) Available(context.Context) error { return nil }
func (p providerJudgment) InvokeJudgment(_ context.Context, in JudgmentLaunchInput) (JudgmentLaunchOutput, error) {
	return p.call(in), nil
}

func TestCodexJudgmentRecordsProviderAndResumesOriginalEngine(t *testing.T) {
	s := newStoreForTest(t)
	id := createChallengeForJudgmentTest(t, s)
	ctx := context.Background()
	cost := 0.23
	run, err := s.RunJudgment(ctx, RunJudgmentInput{
		ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 2,
		Invoker: providerJudgment{engine: "codex", call: func(in JudgmentLaunchInput) JudgmentLaunchOutput {
			if in.Engine != "codex" || in.SessionID != "" {
				t.Fatalf("unexpected start %+v", in)
			}
			if err := in.OnProviderSession("provider-thread"); err != nil {
				t.Fatal(err)
			}
			runs, err := s.ListRuns(ctx, RunListOptions{ChallengeID: &id, OpenOnly: true})
			if err != nil || len(runs) != 1 || runs[0].SessionID != "provider-thread" {
				t.Fatalf("thread was not persisted before inference: %+v, %v", runs, err)
			}
			return JudgmentLaunchOutput{Result: RunResultSucceeded, SessionIDReturned: "provider-thread", EstimatedCostUSD: &cost, ProviderUsage: `{"test":"usage"}`}
		}},
	})
	if err != nil || run.CostSource != CostSourceEstimated || run.CostUSD != cost || run.SessionIDMismatch {
		t.Fatalf("run %+v, %v", run, err)
	}
	resume, err := s.RunJudgment(ctx, RunJudgmentInput{ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 2, ResumeFromRunID: &run.RunID,
		Invoker: providerJudgment{engine: "claude", call: func(in JudgmentLaunchInput) JudgmentLaunchOutput {
			if in.Engine != "codex" || in.SessionID != "provider-thread" || !in.IsResume || in.PreviousProviderUsage == "" {
				t.Fatalf("resume changed provider: %+v", in)
			}
			return JudgmentLaunchOutput{Result: RunResultSucceeded, SessionIDReturned: in.SessionID, EstimatedCostUSD: &cost}
		}},
	})
	if err != nil || resume.CostUSD != cost || resume.CostSource != CostSourceEstimated {
		t.Fatalf("resume %+v, %v", resume, err)
	}
}

func TestChatProviderIsFixedUntilNewConversation(t *testing.T) {
	s, _ := newWorkspaceStore(t)
	ctx := context.Background()
	turn, err := s.PostChatMessageWithEngine(ctx, "first", nil, nil, "codex")
	if err != nil || turn.Engine != "codex" {
		t.Fatalf("turn %+v %v", turn, err)
	}
	if err := s.FinishChatReplyWithUsage(ctx, turn.ReplyMessageID, ChatStateDone, nil, nil); err != nil {
		t.Fatal(err)
	}
	chat, err := s.ReadChat(ctx)
	if err != nil || chat.Session.Engine != "codex" || !chat.Session.CostUnknown {
		t.Fatalf("chat %+v %v", chat, err)
	}
	next, err := s.PostChatMessageWithEngine(ctx, "next", nil, nil, "claude")
	if err != nil || next.Engine != "codex" || next.EngineSession != turn.EngineSession {
		t.Fatalf("switched existing chat %+v %v", next, err)
	}
	cost := 0.003
	if err := s.FinishChatReplyWithUsage(ctx, next.ReplyMessageID, ChatStateDone, &cost, nil); err != nil {
		t.Fatal(err)
	}
	chat, err = s.ReadChat(ctx)
	if err != nil || !chat.Session.CostUnknown || chat.Messages[len(chat.Messages)-1].CostUSD != cost {
		t.Fatalf("known charge after unknown: %+v %v", chat, err)
	}
}

func TestCodexJudgmentInterruptedCostIsConservative(t *testing.T) {
	for _, result := range []RunResult{RunResultTimedOut, RunResultInterrupted} {
		t.Run(string(result), func(t *testing.T) {
			s := newStoreForTest(t)
			id := createChallengeForJudgmentTest(t, s)
			cost := 0.003
			run, err := s.RunJudgment(context.Background(), RunJudgmentInput{ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 2, Invoker: providerJudgment{engine: "codex", call: func(JudgmentLaunchInput) JudgmentLaunchOutput {
				return JudgmentLaunchOutput{Result: result, EstimatedCostUSD: &cost}
			}}})
			if err != nil || run.CostSource != CostSourceUnknown || run.CostUSD != 2 {
				t.Fatalf("run %+v %v", run, err)
			}
		})
	}
}
