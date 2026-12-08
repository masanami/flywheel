package core

import (
	"context"
	"database/sql"
	"testing"
)

// タスクが対応する取り込み元の子が上流で閉じた・無くなったとき、状況（GetOverviewFor の Discrepancies）に、課題とタスクと
// 種類（source_child_closed・source_child_missing）が出ることの試験（#800）。起動しない規則（taskUpstreamExclusion）と同じ判定。

func sourceChildDiscrepancies(t *testing.T, f *delegateFixture) []Discrepancy {
	t.Helper()
	ov, err := f.s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatalf("GetOverviewFor: %v", err)
	}
	var out []Discrepancy
	for _, d := range ov.Discrepancies {
		if d.TaskID != "" {
			out = append(out, d)
		}
	}
	return out
}

func TestGetOverview_SourceChildClosed_PendingTaskIsListed(t *testing.T) { // #800
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newSourceChallenge(t, "closed")
	f.addSourceChild(t, id, srcChildKey, "closed")
	f.pointTasksAt(t, id, srcChildKey, TaskStatusPending)

	got := sourceChildDiscrepancies(t, f)
	want := firstTaskID(t, f.s, id)
	if len(got) != 1 || got[0].ChallengeID != id || got[0].TaskID != want || got[0].SourceKey != srcChildKey ||
		len(got[0].Kinds) != 1 || got[0].Kinds[0] != DiscrepancyKindSourceChildClosed {
		t.Fatalf("discrepancies = %+v, want %s %s source_child_closed %s", got, id, want, srcChildKey)
	}
	if got[0].NotificationOnly() || got[0].CycleOnly() {
		t.Errorf("a closed child must wait for the owner (not a notification): %+v", got[0])
	}
}

func TestGetOverview_SourceChildMissing_PendingTaskIsListed(t *testing.T) { // #800
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newSourceChallenge(t, "missing")
	f.addSourceChild(t, id, srcChildKey, "missing")
	f.pointTasksAt(t, id, srcChildKey, TaskStatusPending)

	got := sourceChildDiscrepancies(t, f)
	if len(got) != 1 || got[0].Kinds[0] != DiscrepancyKindSourceChildMissing {
		t.Fatalf("discrepancies = %+v, want source_child_missing", got)
	}
}

func TestGetOverview_SourceChildRecordGone_IsListedAsMissing(t *testing.T) { // #800
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newSourceChallenge(t, "gone")
	f.pointTasksAt(t, id, "o/r#404", TaskStatusInProgress) // 子の記録が無い（作業中でも起動しない）

	got := sourceChildDiscrepancies(t, f)
	if len(got) != 1 || got[0].Kinds[0] != DiscrepancyKindSourceChildMissing || got[0].SourceKey != "o/r#404" {
		t.Fatalf("discrepancies = %+v, want source_child_missing for o/r#404", got)
	}
}

func TestGetOverview_SourceChild_NotListedWhenTheTaskStillLaunches(t *testing.T) { // #800
	t.Parallel()
	cases := []struct {
		name   string
		state  string
		status TaskStatus
	}{
		{"open child", "open", TaskStatusPending},
		{"in_progress task of a closed child (resumed)", "closed", TaskStatusInProgress},
		{"done task", "closed", TaskStatusDone},
		{"cancelled task", "closed", TaskStatusCancelled},
	}
	for _, c := range cases {
		f := newDelegateFixture(t)
		id := f.newSourceChallenge(t, c.name)
		f.addSourceChild(t, id, srcChildKey, c.state)
		f.pointTasksAt(t, id, srcChildKey, c.status)
		if got := sourceChildDiscrepancies(t, f); len(got) != 0 {
			t.Errorf("%s: discrepancies = %+v, want none", c.name, got)
		}
	}
}

func TestGetOverview_SourceChild_NotListedForAFinishedChallenge(t *testing.T) { // #800
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newSourceChallenge(t, "withdrawn")
	f.addSourceChild(t, id, srcChildKey, "closed")
	f.pointTasksAt(t, id, srcChildKey, TaskStatusPending)
	cid, _ := parseChallengeID(id)
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE challenge SET status = ? WHERE id = ?`, string(StatusDone), cid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := sourceChildDiscrepancies(t, f); len(got) != 0 {
		t.Errorf("discrepancies = %+v, want none for a finished challenge", got)
	}
}
