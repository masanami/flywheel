package core

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestDeriveTaskActivity(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	stale := 300 * time.Second
	fresh := now.Add(-10 * time.Second)
	old := now.Add(-time.Hour)
	cases := []struct {
		name string
		in   taskActivityInput
		want TaskActivityKind
	}{
		{"fresh llm step is AI work", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateRunning, ObservedAt: fresh, Steps: 3, RunningStepKind: "llm"}, TaskActivityAIWorking},
		{"fresh non-llm step is machine", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateRunning, ObservedAt: fresh, Steps: 3, RunningStepKind: "command"}, TaskActivityMachine},
		{"between steps is machine", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateRunning, ObservedAt: fresh, Steps: 3}, TaskActivityMachine},
		{"running without step records is AI work", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateRunning, ObservedAt: fresh}, TaskActivityAIWorking},
		{"old observation is unconfirmed even with cycle running", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateRunning, ObservedAt: old, Steps: 1, RunningStepKind: "llm", CycleRunning: true}, TaskActivityUnconfirmed},
		{"delegate keeps working after the cycle stopped while observation is fresh", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateRunning, ObservedAt: fresh, Steps: 1, RunningStepKind: "llm", CycleRunning: false}, TaskActivityAIWorking},
		{"waiting with a request is awaiting human", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateWaiting, RequestedKind: "question", ObservedAt: fresh}, TaskActivityAwaitingHuman},
		{"waiting without a request is awaiting resume", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateWaiting, ObservedAt: fresh}, TaskActivityAwaitingResume},
		{"ended run and no live run is awaiting resume", taskActivityInput{HasRun: true, RunState: ContractStateFailed, ObservedAt: old}, TaskActivityAwaitingResume},
		{"no run on a human-waiting challenge is awaiting human", taskActivityInput{ChallengeWaitsHuman: true}, TaskActivityAwaitingHuman},
		{"live fresh judgment run is AI work", taskActivityInput{LiveRun: true}, TaskActivityAIWorking},
		{"live fresh contract command run is machine", taskActivityInput{LiveRun: true, LiveRunMachine: true}, TaskActivityMachine},
		{"live stale run is unconfirmed", taskActivityInput{LiveRun: true, LiveRunStale: true}, TaskActivityUnconfirmed},
		{"cycle running alone does not make AI work", taskActivityInput{CycleRunning: true}, TaskActivityAwaitingResume},
	}
	for _, c := range cases {
		if got := deriveTaskActivity(c.in, now, stale).Kind; got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestAggregateActivity(t *testing.T) {
	t.Parallel()
	if aggregateActivity(nil) != nil {
		t.Fatal("no tasks must give nil")
	}
	got := aggregateActivity([]TaskActivity{{Kind: TaskActivityAwaitingResume}, {Kind: TaskActivityUnconfirmed}, {Kind: TaskActivityAIWorking}})
	if got.Kind != TaskActivityAIWorking {
		t.Fatalf("got %s", got.Kind)
	}
	got = aggregateActivity([]TaskActivity{{Kind: TaskActivityAwaitingResume}, {Kind: TaskActivityAwaitingHuman}})
	if got.Kind != TaskActivityAwaitingHuman {
		t.Fatalf("got %s", got.Kind)
	}
}

// 実ストアで、開いた running の契約の実行の最後の確認が古いと unconfirmed、新しいと動いている区分になり、確認の時刻が載る。
func TestLoadTaskActivities_Store(t *testing.T) {
	t.Parallel()
	s, _ := filledStore(t) // 課題 1 に、種類 reflect・状態 running の契約の実行が 1 件ある
	ctx := context.Background()
	now := s.currentTime()
	var tid int64
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE contract_run SET kind = 'task', state = 'running', ended_at = NULL`); err != nil {
			return err
		}
		return tx.QueryRow(`SELECT id FROM task WHERE challenge_id = 1 LIMIT 1`).Scan(&tid)
	}); err != nil || tid == 0 {
		t.Skipf("fixture has no task: %v", err)
	}
	set := func(observed time.Time) {
		if err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE task SET status = 'in_progress' WHERE id = ?`, tid)
			if err == nil {
				_, err = tx.Exec(`UPDATE contract_run SET task_id = ?, observed_at = ?`, tid, formatTimestamp(observed))
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	read := func() map[int64]TaskActivity {
		var m map[int64]TaskActivity
		if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
			m, err = s.loadTaskActivities(ctx, tx, 1, StatusInProgress, now)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return m
	}
	set(now.Add(-time.Hour))
	if a := read()[tid]; a.Kind != TaskActivityUnconfirmed || a.ConfirmedAt == nil {
		t.Fatalf("old observation: %+v", a)
	}
	set(now.Add(-5 * time.Second))
	if a := read()[tid]; a.Kind != TaskActivityAIWorking && a.Kind != TaskActivityMachine {
		t.Fatalf("fresh observation: %+v", a)
	}
}
