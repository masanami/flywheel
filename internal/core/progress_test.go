package core

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func progressCat(p *Progress) string {
	switch {
	case p == nil:
		return "<nil>"
	case p.Category != nil:
		return string(*p.Category)
	case p.Planning:
		return "planning"
	case p.AIBlocked:
		return "ai_blocked"
	}
	return "none"
}

// 判定表の各行と、行が重なる組み合わせ。上から順に最初に当てはまった行を採る。
func TestDeriveProgress_DecisionTable(t *testing.T) {
	t.Parallel()
	rl, bud := CycleEndRateLimited, CycleEndBudget
	stoppedCycle := func(r *CycleEndReason) *OverviewCycle { return &OverviewCycle{LastEndReason: r} }
	unfinished := &progressSource{total: 2, unfinished: 2}
	p3, p4 := PriorityP3, PriorityP4
	for _, c := range []struct {
		name     string
		status   Status
		card     Card
		ov       Overview
		src      *progressSource
		priority *Priority
		want     string
		check    func(t *testing.T, p *Progress)
	}{
		{name: "done has no category", status: StatusDone, want: "none"},
		{name: "withdrawn has no category", status: StatusWithdrawn, want: "none"},
		{name: "row1 unresponsive beats needs human", status: StatusAwaitingHuman,
			card: Card{Modifiers: []CardModifier{CardModifierRunning, CardModifierUnresponsive}}, ov: Overview{NeedsHumanChallenges: []Challenge{{ID: "C-1"}}}, want: "unknown"},
		{name: "row1 unconfirmed activity", status: StatusInProgress, card: Card{Activity: &TaskActivity{Kind: TaskActivityUnconfirmed}}, want: "unknown"},
		{name: "row2 plan approval", status: StatusAwaitingPlanApproval, ov: Overview{NeedsHumanChallenges: []Challenge{{ID: "C-1"}}}, want: "awaiting_human"},
		{name: "row2 budget increase while task running", status: StatusInProgress,
			card: Card{Modifiers: []CardModifier{CardModifierRunning, CardModifierBudgetExhausted}, NextHumanActions: []CardAction{CardActionIncreaseBudget}, Activity: &TaskActivity{Kind: TaskActivityAIWorking}},
			want: "awaiting_human"},
		{name: "row2 beats stopped", status: StatusInProgress, card: Card{NextHumanActions: []CardAction{CardActionTriage}},
			ov: Overview{Cycle: stoppedCycle(&rl)}, src: unfinished, want: "awaiting_human"},
		{name: "row2 not for non approvable operation / cycle-only", status: StatusInProgress,
			card: Card{NextHumanActions: []CardAction{}}, want: "in_progress"},
		{name: "row3 parent agent", status: StatusAwaitingHuman, ov: Overview{ParentAgentChallenges: []Challenge{{ID: "C-1"}}}, want: "in_progress",
			check: func(t *testing.T, p *Progress) {
				if !p.AIHandling {
					t.Error("ai_handling = false")
				}
			}},
		{name: "row3 supervisor checking", status: StatusAwaitingHuman, ov: Overview{SupervisorCheckingChallenges: []Challenge{{ID: "C-1"}}}, want: "in_progress",
			check: func(t *testing.T, p *Progress) {
				if !p.AIHandling {
					t.Error("ai_handling = false")
				}
			}},
		{name: "row4 rate limited", status: StatusInProgress, ov: Overview{Cycle: stoppedCycle(&rl)}, src: unfinished, want: "stopped",
			check: func(t *testing.T, p *Progress) {
				if p.StopReason == nil || *p.StopReason != CycleEndRateLimited || p.ResumeAt != nil {
					t.Errorf("stop = %v resume = %v", p.StopReason, p.ResumeAt)
				}
			}},
		{name: "row4 budget", status: StatusInProgress, ov: Overview{Cycle: stoppedCycle(&bud)}, src: unfinished, want: "stopped"},
		{name: "row4 not when no unfinished task", status: StatusInProgress, ov: Overview{Cycle: stoppedCycle(&rl)}, src: &progressSource{total: 2, done: 2}, want: "in_progress"},
		{name: "row4 not when cycle running", status: StatusInProgress, ov: Overview{Cycle: &OverviewCycle{Running: true, LastEndReason: &rl, MaxParallelRuns: 2}}, src: unfinished, want: "in_progress"},
		{name: "row4 not for settled", status: StatusInProgress, ov: Overview{Cycle: stoppedCycle(ptrReason(CycleEndSettled))}, src: unfinished, want: "in_progress"},
		{name: "row4 beats running task", status: StatusInProgress, card: Card{Modifiers: []CardModifier{CardModifierRunning}}, ov: Overview{Cycle: stoppedCycle(&rl)}, src: unfinished, want: "stopped"},
		{name: "row5 running task", status: StatusInProgress, card: Card{Modifiers: []CardModifier{CardModifierRunning}, Activity: &TaskActivity{Kind: TaskActivityMachine}}, want: "in_progress"},
		{name: "row5 waiting ci", status: StatusVerifying, card: Card{Modifiers: []CardModifier{CardModifierWaitingCI}}, want: "in_progress"},
		{name: "row5 verifying", status: StatusVerifying, want: "in_progress"},
		{name: "row5 beats unmet dependencies", status: StatusInProgress, card: Card{Modifiers: []CardModifier{CardModifierRunning}},
			ov: Overview{UnmetDependencies: map[string][]DependencyView{"C-1": {{}}}}, want: "in_progress"},
		{name: "row6 unclassified", status: StatusUnclassified, want: "planning"},
		{name: "row6 classified beats unmet dependencies", status: StatusClassified, ov: Overview{UnmetDependencies: map[string][]DependencyView{"C-1": {{}}}}, want: "planning"},
		{name: "row7 unmet dependencies", status: StatusInProgress, ov: Overview{UnmetDependencies: map[string][]DependencyView{"C-1": {{}}}}, want: "queued",
			check: func(t *testing.T, p *Progress) {
				if p.QueuedReason == nil || *p.QueuedReason != QueuedUnmetDependencies {
					t.Errorf("reason = %v", p.QueuedReason)
				}
			}},
		{name: "row7 slots full", status: StatusInProgress, ov: Overview{Cycle: &OverviewCycle{Running: true, ActiveRuns: 2, MaxParallelRuns: 2}}, want: "queued",
			check: func(t *testing.T, p *Progress) {
				if p.QueuedReason == nil || *p.QueuedReason != QueuedSlotsFull {
					t.Errorf("reason = %v", p.QueuedReason)
				}
			}},
		{name: "row7 slots not full", status: StatusInProgress, ov: Overview{Cycle: &OverviewCycle{Running: true, ActiveRuns: 1, MaxParallelRuns: 2}}, want: "in_progress"},
		{name: "rate limited and unmet dependencies: stopped wins", status: StatusInProgress,
			ov: Overview{Cycle: stoppedCycle(&rl), UnmetDependencies: map[string][]DependencyView{"C-1": {{}}}}, src: unfinished, want: "stopped"},
		{name: "running task with step and counts", status: StatusInProgress, card: Card{Modifiers: []CardModifier{CardModifierRunning}, Activity: &TaskActivity{Kind: TaskActivityAIWorking}},
			src: &progressSource{total: 3, done: 1, unfinished: 2, runningTasks: 2, step: &ProgressStep{ID: "quality", Attempt: 3, OtherRunningTasks: 1}}, want: "in_progress",
			check: func(t *testing.T, p *Progress) {
				if !p.HasTasks || p.TasksDone != 1 || p.TasksTotal != 3 || p.Step == nil || p.Step.ID != "quality" || p.Step.Attempt != 3 || p.Step.OtherRunningTasks != 1 {
					t.Errorf("progress = %+v step = %+v", p, p.Step)
				}
			}},
		{name: "row8 P4 is not queued and not planning", status: StatusInProgress, priority: &p4,
			ov: Overview{UnmetDependencies: map[string][]DependencyView{"C-1": {{}}}}, want: "ai_blocked"},
		{name: "row8 P4 unclassified-like classified is not planning", status: StatusClassified, priority: &p4, want: "ai_blocked"},
		{name: "row8 P4 still running task stays in progress", status: StatusInProgress, priority: &p4,
			card: Card{Modifiers: []CardModifier{CardModifierRunning}, Activity: &TaskActivity{Kind: TaskActivityAIWorking}}, want: "in_progress"},
		{name: "row8 P4 beats nothing above: needs human stays awaiting", status: StatusAwaitingPlanApproval, priority: &p4,
			ov: Overview{NeedsHumanChallenges: []Challenge{{ID: "C-1"}}}, want: "awaiting_human"},
		{name: "row8 P3 is queued like any other", status: StatusInProgress, priority: &p3,
			ov: Overview{UnmetDependencies: map[string][]DependencyView{"C-1": {{}}}}, want: "queued"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			card := c.card
			if card.Modifiers == nil {
				card.Modifiers = []CardModifier{}
			}
			p := deriveProgress(Challenge{ID: "C-1", Status: c.status, Priority: c.priority}, &card, &c.ov, c.src)
			if got := progressCat(p); got != c.want {
				t.Fatalf("category = %s, want %s", got, c.want)
			}
			if c.check != nil {
				c.check(t, p)
			}
		})
	}
}

func ptrReason(r CycleEndReason) *CycleEndReason { return &r }

// 区分「あなた待ち」は、横断の待ち（Overview の needs_human の各一覧）に出る課題と一致する。
func TestDeriveProgress_AwaitingHumanMatchesNeedsHuman(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	var chs []Challenge
	for _, st := range []Status{StatusClassified, StatusAwaitingPlanApproval, StatusInProgress, StatusAwaitingCompletionApproval, StatusAwaitingHuman, StatusVerifying} {
		chs = append(chs, cardChallenge(t, s, st))
	}
	ov, err := s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	needs := map[string]bool{}
	for _, c := range ov.NeedsHumanChallenges {
		needs[c.ID] = true
	}
	now := time.Now()
	for _, c := range chs {
		runs, err := s.LoadCardRuns(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		p := runs.Derive(c, ov, now).Progress
		if got := p.Category != nil && *p.Category == ProgressAwaitingHuman; got != needs[c.ID] {
			t.Errorf("%s (%s): awaiting_human = %v, needs_human = %v", c.ID, c.Status, got, needs[c.ID])
		}
	}
	if len(needs) != 3 {
		t.Errorf("needs_human = %v, want 3 challenges", needs)
	}
}

// 走っているタスクの今のステップは、いちばん最近始まったステップ。ほかに走っているタスクの数と、タスクの済んだ数・全数を添える。
func TestProgress_StepAndTaskCountsFromStore(t *testing.T) {
	t.Parallel()
	f := newTwoTaskFixture(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	ts := formatTimestamp(now)
	if _, err := f.exec(`UPDATE task SET status = 'in_progress' WHERE id IN (?, ?)`, f.task1, f.task2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE contract_run SET state = 'running', ended_at = NULL, observed_at = ? WHERE id IN (?, ?)`, ts, f.run1, f.run2); err != nil {
		t.Fatal(err)
	}
	step := func(run int64, seq int, name string, attempt int, state string, at time.Time) {
		t.Helper()
		f.insertRow(t, `INSERT INTO contract_run_step (contract_run_id, seq, step, kind, attempt, state, started_at) VALUES (?, ?, ?, 'command', ?, ?, ?)`,
			run, seq, name, attempt, state, formatTimestamp(at))
	}
	step(f.run1, 1, "implement", 1, "finished", now.Add(-10*time.Minute))
	step(f.run1, 2, "quality", 3, "running", now.Add(-2*time.Minute))
	step(f.run2, 1, "review", 1, "running", now.Add(-5*time.Minute))
	d, err := f.s.GetChallengeWithoutReap(context.Background(), f.cid)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := f.s.LoadCardRuns(context.Background(), d.Challenge)
	if err != nil {
		t.Fatal(err)
	}
	p := runs.Derive(d.Challenge, nil, now.Add(5*time.Second)).Progress
	if progressCat(p) != "in_progress" || p.Step == nil || p.Step.ID != "quality" || p.Step.Attempt != 3 || p.Step.OtherRunningTasks != 1 {
		t.Fatalf("progress = %+v step = %+v", p, p.Step)
	}
	// 1 つが済めば、済んだ数が増え、走っているタスクは 1 つになる。
	if _, err := f.exec(`UPDATE task SET status = 'done' WHERE id = ?`, f.task2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE contract_run SET ended_at = ? WHERE id = ?`, ts, f.run2); err != nil {
		t.Fatal(err)
	}
	runs, err = f.s.LoadCardRuns(context.Background(), d.Challenge)
	if err != nil {
		t.Fatal(err)
	}
	p = runs.Derive(d.Challenge, nil, now.Add(5*time.Second)).Progress
	if !p.HasTasks || p.TasksDone != 1 || p.TasksTotal != 2 || p.Step == nil || p.Step.OtherRunningTasks != 0 {
		t.Fatalf("progress = %+v step = %+v", p, p.Step)
	}
}

// Overview.Cycle は、ロックの新しさ・走っている実行の数と上限・最後に終わった周の理由を読む。個別の操作の周は数えない。
func TestGetOverviewFor_Cycle(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	ov, err := s.GetOverviewFor(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ov.Cycle == nil || ov.Cycle.Running || ov.Cycle.LastEndReason != nil {
		t.Fatalf("empty = %+v", ov.Cycle)
	}
	end := func(trigger string, at time.Time, reason CycleEndReason) int64 {
		id := seedCycleTrigger(t, s, trigger, at, nil, "")
		if err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := updateCycleEnd(ctx, tx, id, updateCycleEndInput{EndedAt: at.Add(time.Minute), Result: cycleResult("completed"), EndReason: reason})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	end("manual", statusBase, CycleEndRateLimited)
	end("run", statusBase.Add(time.Hour), CycleEndSettled) // 個別の操作の周は数えない
	if ov, err = s.GetOverviewFor(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if ov.Cycle.LastEndReason == nil || *ov.Cycle.LastEndReason != CycleEndRateLimited || ov.Cycle.Running {
		t.Fatalf("after end = %+v", ov.Cycle)
	}
	id := seedCycleTrigger(t, s, "manual", statusBase.Add(2*time.Hour), nil, "")
	seedLock(t, s, id, statusBase.Add(2*time.Hour))
	s.now = func() time.Time { return statusBase.Add(2*time.Hour + time.Second) }
	if ov, err = s.GetOverviewFor(ctx, &AgentDeclaration{MaxParallelRuns: 3}); err != nil {
		t.Fatal(err)
	}
	if !ov.Cycle.Running || ov.Cycle.MaxParallelRuns != 3 {
		t.Fatalf("running = %+v", ov.Cycle)
	}
	s.now = func() time.Time { return statusBase.Add(4 * time.Hour) }
	if ov, err = s.GetOverviewFor(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if ov.Cycle.Running {
		t.Fatalf("stale lock must not count as running: %+v", ov.Cycle)
	}
}
