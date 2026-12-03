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
		{"waiting without a request while a newer plan version exists is awaiting human", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateWaiting, ObservedAt: fresh, NewerPlanPending: true}, TaskActivityAwaitingHuman},
		{"working delegate while a newer plan version exists is still AI work", taskActivityInput{HasRun: true, RunOpen: true, RunState: ContractStateRunning, ObservedAt: fresh, NewerPlanPending: true}, TaskActivityAIWorking},
		{"ended run and no live run is awaiting resume", taskActivityInput{HasRun: true, RunState: ContractStateFailed, ObservedAt: old}, TaskActivityAwaitingResume},
		{"no run on a human-waiting challenge is awaiting human", taskActivityInput{WaitsHuman: true}, TaskActivityAwaitingHuman},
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
	// 前の版のタスクはツリーのタスクに入らない（loadPlanView）ので、課題の詳細のタスクだけで確かめる。
	if old := readActivityViews(t, f, f.task2, now); old.detailTask != nil {
		t.Fatalf("previous plan's task must have no activity: detail %s", activityKind(old.detailTask))
	}
}

// insertNextPlanVersion は、タスク key を 1 つだけ持つ次の計画の版を足し、課題を status にする（その版の番号を返す）。
func insertNextPlanVersion(t *testing.T, f *twoTaskFixture, key string, status Status) int64 {
	t.Helper()
	version := f.count(t, `SELECT MAX(version) FROM task_plan`) + 1
	spec := `{"size":"M","uses_integration":true,"tasks":[{"key":"` + key + `","title":"新しいタスク","depends_on":[]}]}`
	if _, err := f.exec(`INSERT INTO task_plan (challenge_id, version, body, created_at, spec) VALUES (?, ?, 'next', ?, ?)`,
		f.cidInt, version, formatTimestamp(time.Now()), spec); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE challenge SET status = ? WHERE id = ?`, string(status), f.cidInt); err != nil {
		t.Fatal(err)
	}
	return version
}

func treeNodeAt(t *testing.T, f *twoTaskFixture, now time.Time) *TreeChallenge {
	t.Helper()
	n, err := f.s.ChallengeTreeNode(context.Background(), f.cid, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// 計画の作り直しの承認待ちの間は、ツリーも稼働の集約も承認済みの版のタスクが対象。承認した後は新しい版のタスクだけになる。
func TestTaskActivity_ReplanAwaitingApprovalKeepsApprovedTasks(t *testing.T) {
	t.Parallel()
	f := newTwoTaskFixture(t)
	now := time.Date(2026, 12, 2, 10, 0, 5, 0, time.UTC)
	if _, err := f.exec(`UPDATE task SET status = 'in_progress' WHERE id = ?`, f.task1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE task SET status = 'done' WHERE id = ?`, f.task2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE contract_run SET state = 'running', ended_at = NULL, observed_at = ? WHERE id = ?`,
		formatTimestamp(now.Add(-time.Second)), f.run1); err != nil {
		t.Fatal(err)
	}
	before := treeNodeAt(t, f, now)
	version := insertNextPlanVersion(t, f, "next-task", StatusAwaitingPlanApproval)

	v := readActivityViews(t, f, f.task1, now)
	for name, a := range map[string]*TaskActivity{"card": v.card, "tree": v.tree, "tree task": v.treeTask, "detail task": v.detailTask} {
		if activityKind(a) != string(TaskActivityAIWorking) {
			t.Errorf("awaiting approval: %s = %s, want ai_working", name, activityKind(a))
		}
	}
	pending := treeNodeAt(t, f, now)
	if len(pending.Tasks) != len(before.Tasks) || pending.TasksTotal != before.TasksTotal {
		t.Fatalf("awaiting approval: tree must show the approved version's tasks: %+v", pending.Tasks)
	}
	for i, task := range pending.Tasks {
		if task.ID == nil || task.Key != before.Tasks[i].Key {
			t.Fatalf("awaiting approval: task %d = %+v", i, task)
		}
	}
	if (pending.UsesIntegration == nil) != (before.UsesIntegration == nil) ||
		(pending.UsesIntegration != nil && *pending.UsesIntegration != *before.UsesIntegration) {
		t.Fatalf("awaiting approval: uses_integration must stay the approved value")
	}

	// 承認（新しい版を承認し、前の版の未完のタスクを取りやめ、新しい版のタスクを作る）。前の版の実行の記録は残る。
	if _, err := f.exec(`INSERT INTO approval (challenge_id, kind, decision, actor, channel, target_version, verification, decided_at, plan_version)
		SELECT challenge_id, kind, decision, actor, channel, target_version, verification, decided_at, ? FROM approval WHERE challenge_id = ? AND kind = 'plan' ORDER BY id DESC LIMIT 1`,
		version, f.cidInt); err != nil {
		t.Fatal(err)
	}
	// task1 は in_progress のまま残す（版の切り替えだけで稼働の対象から外れることを確かめる）。
	newTask := f.insertRow(t, `INSERT INTO task (challenge_id, plan_version, key, title, body, done_criteria, repo, operation, status, created_at, updated_at)
		SELECT challenge_id, ?, 'next-task', title, body, done_criteria, repo, operation, 'pending', created_at, updated_at FROM task WHERE id = ?`, version, f.task1)
	if _, err := f.exec(`UPDATE challenge SET status = 'in_progress' WHERE id = ?`, f.cidInt); err != nil {
		t.Fatal(err)
	}
	after := treeNodeAt(t, f, now)
	if len(after.Tasks) != 1 || after.Tasks[0].ID == nil || *after.Tasks[0].ID != formatTaskID(newTask) {
		t.Fatalf("approved: tree must show only the new version's tasks: %+v", after.Tasks)
	}
	if got := readActivityViews(t, f, f.task1, now); got.card != nil || got.tree != nil || got.detailTask != nil {
		t.Fatalf("approved: the previous version's task must have no activity: card %s tree %s detail %s",
			activityKind(got.card), activityKind(got.tree), activityKind(got.detailTask))
	}
}

// idleApprovedTaskFixture は、承認済みの版の task1 が着手済みのまま動いていない（最後の実行は終わった）課題を作る。
func idleApprovedTaskFixture(t *testing.T, now time.Time) *twoTaskFixture {
	t.Helper()
	f := newTwoTaskFixture(t)
	if _, err := f.exec(`UPDATE task SET status = 'in_progress' WHERE id = ?`, f.task1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE task SET status = 'done' WHERE id = ?`, f.task2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE contract_run SET state = 'failed', ended_at = ?, observed_at = ? WHERE id IN (?, ?)`,
		formatTimestamp(now), formatTimestamp(now), f.run1, f.run2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`UPDATE run SET ended_at = ?, result = 'failed' WHERE ended_at IS NULL`, formatTimestamp(now)); err != nil {
		t.Fatal(err)
	}
	return f
}

func assertTaskActivityEverywhere(t *testing.T, f *twoTaskFixture, now time.Time, want TaskActivityKind, scene string) {
	t.Helper()
	v := readActivityViews(t, f, f.task1, now)
	for name, a := range map[string]*TaskActivity{"card": v.card, "tree task": v.treeTask, "detail task": v.detailTask} {
		if activityKind(a) != string(want) {
			t.Errorf("%s: %s = %s, want %s", scene, name, activityKind(a), want)
		}
	}
}

// 動いていない承認済みの版のタスクは、新しい計画の版が無ければ再開待ち（サイクルが動けば続く）。計画の作り直しの承認待ちの間は、
// 承認するまで続かず、承認すれば取りやめになるので、人の判断待ち。
func TestTaskActivity_IdleTaskDuringPlanApprovalAwaitsHuman(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 2, 10, 0, 5, 0, time.UTC)
	f := idleApprovedTaskFixture(t, now)
	assertTaskActivityEverywhere(t, f, now, TaskActivityAwaitingResume, "no newer plan version")
	insertNextPlanVersion(t, f, "next-task", StatusAwaitingPlanApproval)
	assertTaskActivityEverywhere(t, f, now, TaskActivityAwaitingHuman, "awaiting plan approval")
}

// 作り直しの計画を差し戻した後（課題は分類済みへ戻る）も、新しい版が残る間は前の版の動いていないタスクは続かない
// （委譲は着手中の課題だけを進める）ので、再開待ちではなく人の判断待ち。
func TestTaskActivity_IdleTaskAfterReplanRejectedAwaitsHuman(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 2, 10, 0, 5, 0, time.UTC)
	f := idleApprovedTaskFixture(t, now)
	insertNextPlanVersion(t, f, "next-task", StatusClassified)
	assertTaskActivityEverywhere(t, f, now, TaskActivityAwaitingHuman, "replan rejected")
}

// 計画の作り直しの承認待ちの間に課題を取り下げると、前の版の着手済みのタスクは稼働を持たない（再開待ちと出さない）。
func TestTaskActivity_WithdrawnDuringPlanApprovalHasNoActivity(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 2, 10, 0, 5, 0, time.UTC)
	f := idleApprovedTaskFixture(t, now)
	insertNextPlanVersion(t, f, "next-task", StatusAwaitingPlanApproval)
	ch, err := withdrawForTest(t, f.s, f.cid, "r")
	if err != nil || ch.Status != StatusWithdrawn {
		t.Fatalf("withdraw: %+v, %v", ch, err)
	}
	v := readActivityViews(t, f, f.task1, now)
	for name, a := range map[string]*TaskActivity{"card": v.card, "tree task": v.treeTask, "detail task": v.detailTask} {
		if a != nil {
			t.Errorf("withdrawn: %s = %s, want no activity", name, activityKind(a))
		}
	}
}
