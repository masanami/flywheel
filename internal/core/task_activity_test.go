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
		{"live fresh judgment run is AI work", taskActivityInput{LiveRun: true, LiveRunHeartbeat: fresh}, TaskActivityAIWorking},
		{"live fresh contract command run is machine", taskActivityInput{LiveRun: true, LiveRunMachine: true, LiveRunHeartbeat: fresh}, TaskActivityMachine},
		{"live stale run is unconfirmed", taskActivityInput{LiveRun: true, LiveRunHeartbeat: old}, TaskActivityUnconfirmed},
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

// activityViews は、同じ now で、カード（LoadCardRuns→Derive）・ツリー（ChallengeTreeNode）・課題の詳細（ApplyTaskActivities）が
// 出す課題の稼働と、タスク taskID の稼働を返す。
type activityViews struct {
	card, tree           *TaskActivity
	treeTask, detailTask *TaskActivity
}

func readActivityViews(t *testing.T, f *twoTaskFixture, taskID int64, now time.Time) activityViews {
	t.Helper()
	ctx := context.Background()
	d, err := f.s.GetChallengeWithoutReap(ctx, f.cid)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := f.s.LoadCardRuns(ctx, d.Challenge)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := f.s.ChallengeTreeNode(ctx, f.cid, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	runs.ApplyTaskActivities(d.Tasks, now)
	out := activityViews{card: runs.Derive(d.Challenge, nil, now).Activity, tree: tree.Activity}
	want := formatTaskID(taskID)
	for i := range tree.Tasks {
		if tree.Tasks[i].ID != nil && *tree.Tasks[i].ID == want {
			out.treeTask = tree.Tasks[i].Activity
		}
	}
	for i := range d.Tasks {
		if d.Tasks[i].ID == want {
			out.detailTask = d.Tasks[i].Activity
		}
	}
	return out
}

func activityKind(a *TaskActivity) string {
	if a == nil {
		return "<nil>"
	}
	return string(a.Kind)
}

// カード・ツリー・課題の詳細は、同じ材料を同じ now で導くので同じ結論を出す。読んだ時点ではなく、渡した now で確認の新しさが決まる。
func TestTaskActivity_CardTreeDetailAgreeOnNow(t *testing.T) {
	t.Parallel()
	f := newTwoTaskFixture(t)
	observed := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	if _, err := f.exec(`UPDATE task SET status = 'done' WHERE id = ?`, f.task2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE task SET status = 'in_progress' WHERE id = ?`, f.task1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE contract_run SET state = 'running', ended_at = NULL, observed_at = ? WHERE id = ?`, formatTimestamp(observed), f.run1); err != nil {
		t.Fatal(err)
	}
	stale := f.s.effectiveStaleAfter()
	for _, c := range []struct {
		name string
		now  time.Time
		live bool
	}{
		{"fresh", observed.Add(5 * time.Second), true},
		{"stale", observed.Add(stale + time.Minute), false},
	} {
		v := readActivityViews(t, f, f.task1, c.now)
		kinds := []string{activityKind(v.card), activityKind(v.tree), activityKind(v.treeTask), activityKind(v.detailTask)}
		for _, k := range kinds[1:] {
			if k != kinds[0] {
				t.Fatalf("%s: card/tree/tree task/detail task disagree: %v", c.name, kinds)
			}
		}
		live := kinds[0] == string(TaskActivityAIWorking) || kinds[0] == string(TaskActivityMachine)
		if c.live != live || (!c.live && kinds[0] != string(TaskActivityUnconfirmed)) {
			t.Fatalf("%s: got %v", c.name, kinds)
		}
		if v.card.ConfirmedAt == nil || !v.card.ConfirmedAt.Equal(observed) {
			t.Fatalf("%s: confirmed_at %+v", c.name, v.card.ConfirmedAt)
		}
	}
}

// 前の版の計画のタスクが着手済みのまま残っても、カードとツリーの集約・課題の詳細の稼働の対象に入れない（最新の計画のタスクだけ）。
func TestTaskActivity_PreviousPlanTaskIsExcluded(t *testing.T) {
	t.Parallel()
	f := newTwoTaskFixture(t)
	now := time.Date(2026, 12, 2, 10, 0, 5, 0, time.UTC)
	if _, err := f.exec(`UPDATE task SET status = 'in_progress' WHERE id IN (?, ?)`, f.task1, f.task2); err != nil {
		t.Fatal(err)
	}
	// タスク 1 は最新の版で、人の回答を待つ。タスク 2 は新しく動いているが、前の版の計画のタスクにする。
	if _, err := f.exec(`UPDATE contract_run SET state = 'waiting', requested_kind = 'question', ended_at = NULL, observed_at = ? WHERE id = ?`,
		formatTimestamp(now.Add(-time.Second)), f.run1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE contract_run SET state = 'running', ended_at = NULL, observed_at = ? WHERE id = ?`, formatTimestamp(now.Add(-time.Second)), f.run2); err != nil {
		t.Fatal(err)
	}
	var version int64
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT MAX(version) FROM task_plan WHERE challenge_id = ?`, f.cidInt).Scan(&version)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE task SET plan_version = ? WHERE id = ?`, version-1, f.task2); err != nil {
		t.Fatal(err)
	}
	v := readActivityViews(t, f, f.task1, now)
	if activityKind(v.card) != string(TaskActivityAwaitingHuman) || activityKind(v.tree) != string(TaskActivityAwaitingHuman) {
		t.Fatalf("aggregate must ignore the previous plan's task: card %s tree %s", activityKind(v.card), activityKind(v.tree))
	}
	old := readActivityViews(t, f, f.task2, now)
	if old.detailTask != nil || old.treeTask != nil {
		t.Fatalf("previous plan's task must have no activity: detail %s tree %s", activityKind(old.detailTask), activityKind(old.treeTask))
	}
}
