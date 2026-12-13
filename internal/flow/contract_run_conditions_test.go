package flow

import (
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

func runConditionsState() *runstate.State {
	return &runstate.State{
		CreatedAt: "2026-01-02T03:00:00Z", PluginVersion: "5.3.0", StopBeforePullRequest: true,
		Status: runstate.StatusRunning,
		Units: []*runstate.Unit{
			{LimitsUsed: map[string]int{"self_review": 2, "quality": 1},
				Rounds: []*runstate.Round{{Steps: []*runstate.StepExecution{{FinishedAt: "2026-01-02T03:00:40Z"}}}}},
			{LimitsUsed: map[string]int{"self_review": 3},
				Rounds: []*runstate.Round{{Steps: []*runstate.StepExecution{{FinishedAt: "2026-01-02T03:01:30.5Z"}, {}}}}},
		},
	}
}

func TestRunConditionsOf_SumsTheReworkOfEveryUnitAndLimit(t *testing.T) {
	t.Parallel()
	c := runConditionsOf(runConditionsState())
	if c == nil || c.ReworkCount != 6 || c.PluginVersion != "5.3.0" || c.Interrupted {
		t.Fatalf("run conditions = %+v", c)
	}
	if c.ElapsedMS == nil || *c.ElapsedMS != 90_500 {
		t.Errorf("elapsed = %v, want the time to the last finished step", c.ElapsedMS)
	}
}

func TestRunConditionsOf_AnOpenGateEndsTheElapsedTimeAndAnInterruptionIsMarked(t *testing.T) {
	t.Parallel()
	for gate, interrupted := range map[string]bool{workflow.InterruptedGate: true, "plan": false} {
		st := runConditionsState()
		st.Units[0].Gate = &runstate.Gate{GateOpened: runstate.GateOpened{Gate: gate}, OpenedAt: "2026-01-02T03:02:00Z"}
		c := runConditionsOf(st)
		if c.Interrupted != interrupted || c.ElapsedMS == nil || *c.ElapsedMS != 120_000 {
			t.Errorf("gate %s: run conditions = %+v", gate, c)
		}
	}
}

func TestRunConditionsOf_IsAbsentWithoutStopBeforePullRequest(t *testing.T) {
	t.Parallel()
	st := runConditionsState()
	st.StopBeforePullRequest = false
	if c := runConditionsOf(st); c != nil {
		t.Errorf("run conditions = %+v, want none", c)
	}
}
