package core

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func agentWaitOverview(t *testing.T, s *Store, agent *AgentDeclaration, now time.Time) *Overview {
	t.Helper()
	s.now = func() time.Time { return now }
	ov, err := s.GetOverviewFor(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	return ov
}

func TestAgentWaitBoundary(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"parent", "supervisor", "plan"} {
		t.Run(route, func(t *testing.T) {
			f := newPlanApprovalFixture(t)
			fixedActor(t, "alice")
			start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			f.s.now = func() time.Time { return start }
			var id string
			switch route {
			case "parent":
				id = holdAsParentDirect(t, f.s, StatusClassified).ID
			case "supervisor":
				id = f.pendingHold(t, StopKindVerifyUncertain)
			case "plan":
				id = f.awaiting(t, "plan", paSpec(nil))
			}
			cid, _ := parseChallengeID(id)
			if route == "plan" {
				// updated_at と異なる、最後に計画の承認待ちへ入った時刻を使う。
				for range 2 {
					start = start.Add(time.Hour)
					f.exec(t, `INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, after)
                    VALUES (?, 'alice', 'cli', 'none', 'challenge', ?, 'plan', '{"status":"awaiting_plan_approval"}')`, formatTimestamp(start), cid)
				}
			} else {
				// 保留の起点と課題の遷移の時刻をずらす。
				f.exec(t, "UPDATE hold SET raised_at=? WHERE challenge_id=?", formatTimestamp(start.Add(time.Hour)), cid)
				start = start.Add(time.Hour)
			}
			d, err := f.s.GetChallenge(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			check := func(age time.Duration, human bool) {
				t.Helper()
				now := start.Add(age)
				ov := agentWaitOverview(t, f.s, f.agent, now)
				has := func(cs []Challenge) bool {
					return slices.ContainsFunc(cs, func(c Challenge) bool { return c.ID == id })
				}
				if has(ov.NeedsHumanChallenges) != human || has(ov.ParentAgentChallenges) != (!human && route == "parent") || has(ov.SupervisorCheckingChallenges) != (!human && route != "parent") {
					t.Fatalf("%s at %s: human=%v parent=%v checking=%v", id, age, has(ov.NeedsHumanChallenges), has(ov.ParentAgentChallenges), has(ov.SupervisorCheckingChallenges))
				}
				w, ok := ov.Waiting.Challenges[id]
				if ok != human || human && (w.Since == nil || !w.Since.Equal(start) || w.Stalled != (age >= 24*time.Hour)) {
					t.Fatalf("age=%v wait=%+v", age, w)
				}
				if route == "parent" {
					card, err := deriveCardViaRuns(context.Background(), f.s, d.Challenge, ov, now)
					if err != nil || slices.Contains(card.NextHumanActions, CardActionAnswerQuestion) != human {
						t.Fatalf("card=%+v err=%v", card, err)
					}
				}
			}
			check(2*time.Hour-time.Millisecond, false)
			check(2*time.Hour, true)
			check(24*time.Hour-time.Millisecond, true)
			check(24*time.Hour, true)
			if route == "parent" {
				for _, mode := range append([]AutonomyMode{""}, AutonomyModes...) {
					for _, enabled := range []bool{false, true} {
						f.agent.Autonomy = mode
						f.agent.SupervisorDeclared = true
						f.agent.Supervisor = enabled
						check(time.Hour, false)
						check(2*time.Hour, true)
					}
				}
				qs, err := f.s.ListUnansweredHolds(context.Background())
				if err != nil || len(qs) != 0 {
					t.Fatalf("questions=%v err=%v", qs, err)
				}
			}
			f.exec(t, "UPDATE challenge SET priority='P4' WHERE id=?", cid)
			check(25*time.Hour, false)
			if route == "supervisor" {
				f.agent.Autonomy = AutonomyCautious
				ov := agentWaitOverview(t, f.s, f.agent, start.Add(25*time.Hour))
				if len(ov.NeedsHumanChallenges) != 1 || ov.NeedsHumanChallenges[0].ID != id {
					t.Fatal("P4 must not hide an owner question")
				}
				f.agent.Autonomy = AutonomyDelegated
			}
			if route == "plan" {
				return
			}
			f.exec(t, "UPDATE challenge SET priority='P1' WHERE id=?", cid)
			check(25*time.Hour, true)
			c, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{ChallengeID: id, ExpectedVersion: d.Version, Answer: "再開"}, verifiedAttestationForTest(t, id))
			if err != nil || c.Status != d.Holds[0].FromStatus {
				t.Fatalf("answer=%+v err=%v", c, err)
			}
		})
	}
}

func TestAgentWaitOldestPending(t *testing.T) {
	t.Parallel()
	f := newTwoHoldsFixture(t, HoldOptionsInput{})
	f.agent.Supervisor = true
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, id := range []int64{1, 2} {
		f.svPending(t, id, StopKindDelegateStopped)
		f.mustExec(t, "UPDATE hold SET raised_at=? WHERE id=?", formatTimestamp(start.Add(time.Duration(2-id)*time.Hour)), id)
	}
	f.s.now = func() time.Time { return start.Add(-time.Hour) }
	insertUnansweredHold(t, f.s, f.cid, StatusInProgress, "closed")
	f.mustExec(t, "UPDATE hold SET closed_at=raised_at WHERE question='closed'")
	insertUnansweredHold(t, f.s, f.cid, StatusInProgress, "answered")
	f.mustExec(t, "UPDATE hold SET answer='done',answered_by='alice',answered_at=raised_at WHERE question='answered'")
	if ov := agentWaitOverview(t, f.s, f.agent, start.Add(2*time.Hour-time.Millisecond)); len(ov.SupervisorCheckingChallenges) != 1 || len(ov.NeedsHumanChallenges) != 0 {
		t.Fatal("expected checking before threshold")
	}
	ov := agentWaitOverview(t, f.s, f.agent, start.Add(2*time.Hour))
	if w := ov.Waiting.Challenges[f.id]; len(ov.NeedsHumanChallenges) != 1 || w.Since == nil || !w.Since.Equal(start) {
		t.Fatalf("wait=%+v", w)
	}
	if _, err := f.answerHold(t, "H-2", "続けて", ""); err != nil {
		t.Fatal(err)
	}
	if ov := agentWaitOverview(t, f.s, f.agent, start.Add(2*time.Hour)); len(ov.SupervisorCheckingChallenges) != 1 || f.openHolds(t) != "1" {
		t.Fatal("remaining hold should still be checking")
	}
}

func TestAgentWaitAnswerRace(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"owner", "supervisor"} {
		t.Run(first, func(t *testing.T) {
			ctx := context.Background()
			f := newHoldScopeFixture(t)
			fixedActor(t, "alice")
			f.agent.Supervisor = true
			f.waitHold(t, f.runA)
			f.svPending(t, 1, StopKindDelegateStopped)
			d, err := f.s.GetChallenge(ctx, f.id)
			if err != nil {
				t.Fatal(err)
			}
			ov := agentWaitOverview(t, f.s, f.agent, d.Holds[0].RaisedAt.Add(2*time.Hour))
			if len(ov.NeedsHumanChallenges) != 1 {
				t.Fatal("not waiting for owner")
			}
			target, err := f.s.reloadSupervisorTarget(ctx, 1)
			if err != nil || target == nil {
				t.Fatalf("target=%v err=%v", target, err)
			}
			p, err := f.s.PrepareAnswerHold(ctx, f.id, "H-1", "人の回答", "", false)
			if err != nil {
				t.Fatal(err)
			}
			owner := func() error {
				_, _, err := f.s.ExecuteAnswer(ctx, AnswerRequest{ChallengeID: f.id, ExpectedVersion: p.Version, Answer: "人の回答", HoldID: p.HoldID, HoldQuestion: p.Question, HoldOptions: p.Options, HoldOptionRequired: p.OptionRequired}, verifiedAttestationForTest(t, f.id))
				return err
			}
			sv := func() supervisorHandOutcome {
				return f.svHand(t, target.HoldID, target.StopKind, target.TaskID, SVOutput{Hand: HandRetry, Findings: "再試行"})
			}
			answer, by, action := "人の回答", "alice", "answer"
			if first == "owner" {
				if err := owner(); err != nil {
					t.Fatal(err)
				}
				if o := sv(); o.Result != ActionRejected || o.Reject != RejectOwnerAnswered {
					t.Fatalf("late supervisor=%+v", o)
				}
			} else {
				if o := sv(); o.Result != ActionExecuted {
					t.Fatalf("supervisor=%+v", o)
				}
				if err := owner(); !errors.Is(err, ErrConflict) && !errors.Is(err, ErrInvalidTransition) {
					t.Fatalf("late owner=%v", err)
				}
				answer, by, action = supervisorAnswerText(HandRetry, "再試行", ""), "supervisor", "supervisor_resolve"
			}
			if got := f.q(t, "SELECT answer || '/' || answered_by FROM hold WHERE id=1"); got != answer+"/"+by {
				t.Fatalf("answer=%q", got)
			}
			if f.challengeStatus(t) != string(StatusInProgress) || f.q(t, "SELECT count(*) FROM activity WHERE action IN ('answer','supervisor_resolve')") != "1" || f.q(t, "SELECT count(*) FROM activity WHERE action=?", action) != "1" {
				t.Fatal("expected only the first transition")
			}
		})
	}
}

func TestAgentWaitMixedHoldsStayHuman(t *testing.T) {
	t.Parallel()
	f := newTwoHoldsFixture(t, HoldOptionsInput{})
	f.agent.Autonomy = AutonomyStandard
	f.svPending(t, 1, StopKindDelegateStopped)
	now := f.s.currentTime()
	f.mustExec(t, "UPDATE hold SET raised_at=?", formatTimestamp(now))
	f.mustExec(t, "UPDATE challenge SET priority='P4' WHERE id=?", f.cid)
	for _, state := range []any{nil, "escalated"} {
		f.mustExec(t, "UPDATE hold SET supervisor_state=? WHERE id=2", state)
		ov := agentWaitOverview(t, f.s, f.agent, now)
		if len(ov.NeedsHumanChallenges) != 1 || ov.NeedsHumanChallenges[0].ID != f.id || len(ov.SupervisorCheckingChallenges) != 0 {
			t.Fatalf("mixed holds with state %v should stay human", state)
		}
	}
}
