package core

// このファイルは、区切り S3e（flywheel#1851）の「統合先へ入れる手前の待ちの理由（land_wait）」を、実ストアと、
// judgment_j5_fix_task_hold_test.go の「実例の形」の足場で固定する。

import (
	"context"
	"testing"
)

// landWaitDetail は課題の詳細を読み、タスク task の詳細を返す。
func (f *heldSiblingFixture) landWaitDetail(t *testing.T, task int64) TaskDetail {
	t.Helper()
	d, err := f.s.GetChallenge(context.Background(), f.cid)
	if err != nil {
		t.Fatalf("GetChallenge: %v", err)
	}
	for i := range d.Tasks {
		if taskIntID(&d.Tasks[i]) == task {
			return d.Tasks[i].Detail
		}
	}
	t.Fatalf("task %d is not in the challenge detail", task)
	return TaskDetail{}
}

// wantLandWait はタスク X の land_wait を確かめる。holdID・ref の空文字は null を表す。
func (f *heldSiblingFixture) wantLandWait(t *testing.T, reason LandWaitReason, holdID, ref string) {
	t.Helper()
	got := f.landWaitDetail(t, f.taskA).LandWait
	if got == nil {
		t.Fatalf("land_wait = null, want reason %s", reason)
	}
	deref := func(p *string) string {
		if p == nil {
			return "null"
		}
		return *p
	}
	orNull := func(s string) string {
		if s == "" {
			return "null"
		}
		return s
	}
	if got.Reason != reason || deref(got.HoldID) != orNull(holdID) || deref(got.Ref) != orNull(ref) {
		t.Fatalf("land_wait = {reason %s, hold_id %s, ref %s}, want {reason %s, hold_id %s, ref %s}",
			got.Reason, deref(got.HoldID), deref(got.Ref), reason, orNull(holdID), orNull(ref))
	}
}

func (f *heldSiblingFixture) wantNoLandWait(t *testing.T) {
	t.Helper()
	if got := f.landWaitDetail(t, f.taskA).LandWait; got != nil {
		t.Fatalf("land_wait = %+v, want null", *got)
	}
}

// openHoldID は開いている保留のうち、条件 cond に当たる 1 件の表示用の ID。
func (f *heldSiblingFixture) openHoldID(t *testing.T, cond string) string {
	t.Helper()
	return formatHoldID(f.count(t, `SELECT id FROM hold WHERE answer IS NULL AND closed_at IS NULL AND `+cond))
}

// insertOpenHold は番号を指定して開いている保留の行を直接足し、課題を対応待ちにする。task が 0 なら課題を止める保留。
// 本物の経路は課題を止める保留を重ねないので、複数の保留が開いている形はここで作る。
func (f *heldSiblingFixture) insertOpenHold(t *testing.T, id, task int64) {
	t.Helper()
	var taskID, scope any
	if task != 0 {
		taskID, scope = task, string(HoldScopeTask)
	}
	f.sql(t, `INSERT INTO hold (id, challenge_id, question, from_status, raised_at, task_id, scope)
		SELECT ?, challenge_id, 'q', 'in_progress', '2026-01-01T00:00:00.000Z', ?, ? FROM task WHERE id = ?`, id, taskID, scope, f.taskA)
	f.sql(t, `UPDATE challenge SET status = 'awaiting_human'`)
}

// 実例の形で確かめの前は、別のタスクの保留が開いていても、X は確かめ待ち（中身 B）。
func TestTaskLandWait_FixCheckBeforeTheCheck(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.wantLandWait(t, LandWaitFixCheck, "", fixPending)
}

// 課題を止める保留が開いていれば challenge_hold とその保留の ID。中身は出さない。
func TestTaskLandWait_ChallengeHold(t *testing.T) {
	t.Parallel()
	f := newPendingWithoutHoldFixture(t)
	f.holdChallenge(t)
	f.wantLandWait(t, LandWaitChallengeHold, f.openHoldID(t, `scope IS NULL`), "")
}

// X 自身を止める保留が開いていれば task_hold とその保留の ID。中身は出さない。
func TestTaskLandWait_OwnTaskHold(t *testing.T) {
	t.Parallel()
	f := newPendingWithoutHoldFixture(t)
	f.holdTask(t, f.taskA)
	f.wantLandWait(t, LandWaitTaskHold, f.openHoldID(t, `task_id = `+strconvI(f.taskA)), "")
}

// 課題を止める保留と X 自身を止める保留が両方開いていれば、X の保留のほうが古くても challenge_hold。
func TestTaskLandWait_ChallengeHoldWinsOverTaskHold(t *testing.T) {
	t.Parallel()
	f := newPendingWithoutHoldFixture(t)
	f.insertOpenHold(t, 9, f.taskA)
	f.insertOpenHold(t, 10, 0)
	f.wantLandWait(t, LandWaitChallengeHold, "H-10", "")
}

// 当たる保留が 2 件開いていれば、番号を数として比べて小さいほう（H-9 は H-10 より小さい）。閉じた保留・答えた保留は数えない。
// いまのストアは同じ範囲の開いた保留を一意索引で 1 件に限るので、この形はこの試験のストアだけ索引を外して作る。
func TestTaskLandWait_OldestOfTwoHoldsByNumber(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		ofTask bool
		reason LandWaitReason
	}{
		{"challenge_hold", false, LandWaitChallengeHold},
		{"task_hold", true, LandWaitTaskHold},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newPendingWithoutHoldFixture(t)
			f.sql(t, `DROP INDEX idx_hold_open_scope`)
			var task int64
			if c.ofTask {
				task = f.taskA
			}
			for _, id := range []int64{10, 9, 7, 8} {
				f.insertOpenHold(t, id, task)
			}
			f.sql(t, `UPDATE hold SET closed_at = '2026-01-02T00:00:00.000Z' WHERE id = 7`)
			f.sql(t, `UPDATE hold SET answer = 'a' WHERE id = 8`)
			f.wantLandWait(t, c.reason, "H-9", "")
		})
	}
}

// 確かめを通した後、「入れてよい」を返す前は land_pending（中身 B）。別のタスクの保留は理由にしない。
func TestTaskLandWait_LandPendingAfterTheCheck(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.verifyStage(t, nil)
	f.wantLandWait(t, LandWaitLandPending, "", fixPending)
}

// 「入れてよい」を返した後（landing が sent）は null。
func TestTaskLandWait_NullAfterLandIsSent(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.verifyStage(t, nil)
	f.pollExample(t)
	f.wantOneLandOfB(t)
	if l := f.landWaitDetail(t, f.taskA).Landing; l == nil || *l != TaskLandingSent {
		t.Fatalf("precondition: landing = %v, want sent", l)
	}
	f.wantNoLandWait(t)
}

// 値を持たない形は null。どれも「実例の形」（land_wait がある形）から 1 点だけを変える。
func TestTaskLandWait_NullOutsideTheWaitingShape(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, change string }{
		{"done task", `UPDATE task SET status = 'done' WHERE key <> 'second'`},
		{"task not verifying", `UPDATE task SET status = 'in_progress' WHERE key <> 'second'`},
		{"no verified content", `UPDATE contract_run SET verified_ref = NULL WHERE external_run_id = '` + extA + `'`},
		{"challenge without integration", `UPDATE challenge SET uses_integration = 0`},
		{"integration undecided", `UPDATE challenge SET uses_integration = NULL`},
		{"latest run ended", `UPDATE contract_run SET ended_at = '2026-01-02T00:00:00.000Z' WHERE external_run_id = '` + extA + `'`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newHeldSiblingFixture(t)
			f.wantLandWait(t, LandWaitFixCheck, "", fixPending)
			f.sql(t, c.change)
			f.wantNoLandWait(t)
		})
	}
}

// 課題の詳細を組み立てる間は、上流のチェックの口と比較の口を呼ばない（4 つの理由のどれでも）。
func TestTaskLandWait_DetailDoesNotReadTheUpstream(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	read := func(reason LandWaitReason) {
		t.Helper()
		checks, compares := len(f.checks.calls), len(f.compare.calls)
		got := f.landWaitDetail(t, f.taskA).LandWait
		if got == nil || got.Reason != reason {
			t.Fatalf("land_wait = %+v, want reason %s", got, reason)
		}
		if n := len(f.checks.calls) - checks; n != 0 {
			t.Errorf("%s: commit checks calls = %d, want 0", reason, n)
		}
		if n := len(f.compare.calls) - compares; n != 0 {
			t.Errorf("%s: compare calls = %d, want 0", reason, n)
		}
	}
	read(LandWaitFixCheck)
	f.verifyStage(t, nil)
	read(LandWaitLandPending)
	f.insertOpenHold(t, 90, f.taskA)
	read(LandWaitTaskHold)
	f.insertOpenHold(t, 91, 0)
	read(LandWaitChallengeHold)
}
