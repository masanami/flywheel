package core

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

func (f *relFixture) holdCount(t *testing.T) int {
	t.Helper()
	var n int
	readForTest(t, f.s, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM hold`).Scan(&n)
	})
	return n
}

func (f *relFixture) pendingOperations(t *testing.T) []IrreversibleOperation {
	t.Helper()
	ov, err := f.s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return ov.NeedsHumanOperations
}

func (f *relFixture) failTwiceToTheLimit(t *testing.T) *ReleaseExecItem {
	t.Helper()
	f.limit = 2
	f.fake.pr.Checks = []UpstreamCheck{{ID: 7, Name: "e2e-real", Status: "completed", Conclusion: "failure"}}
	f.run(t)
	return f.run(t)
}

// 上限で取り消すとき、試行の詳細は本来の結果で始まり、操作の ID と本来の詳細を持つ。保留は立てず、課題は完了のまま、承認待ちの一覧に 1 件出る。
func TestRelease_LimitReachedKeepsTheReasonVisibleInThePendingList(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	item := f.failTwiceToTheLimit(t)
	if item.Result != ExecutionResultLimitReached {
		t.Fatalf("item = %+v, want limit_reached", item)
	}
	at := f.attempts(t)
	want := "checks_failed (" + formatOperationID(f.opID) + "); failed checks: e2e-real (failure)"
	if got := at[len(at)-1].Detail; got != want {
		t.Errorf("detail = %q, want %q", got, want)
	}
	if st := f.state(t); st.opState != "pending" || st.chStatus != string(StatusDone) {
		t.Errorf("state = %+v, want pending operation and the challenge still done", st)
	}
	if n := f.holdCount(t); n != 0 {
		t.Errorf("holds = %d, want 0 (a done challenge cannot hold)", n)
	}
	if occ := f.occurrences(t); len(occ) != 1 || occ[0].kind != string(OccurrenceKindReleaseWithdrawn) {
		t.Errorf("occurrences = %+v, want exactly one release_withdrawn", occ)
	}
	ops := f.pendingOperations(t)
	if len(ops) != 1 || ops[0].LastExecutionResult == nil || *ops[0].LastExecutionResult != ExecutionResultLimitReached ||
		ops[0].LastExecutionDetail == nil || *ops[0].LastExecutionDetail != want {
		t.Fatalf("NeedsHumanOperations = %+v, want one limit_reached operation with the reason", ops)
	}
}

// 取り消した後にもう一度回しても、試行・発生・一覧の行は増えない。
func TestRelease_LimitReachedIsNotRepeatedByTheNextRun(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	f.failTwiceToTheLimit(t)
	attempts, occ := len(f.attempts(t)), len(f.occurrences(t))
	res, err := f.s.ExecuteReleases(context.Background(), []string{formatOperationID(f.opID)}, f.opts())
	if err != nil {
		t.Fatalf("ExecuteReleases() error = %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("Items = %+v, want the withdrawn operation not run again", res.Items)
	}
	if len(f.attempts(t)) != attempts || len(f.occurrences(t)) != occ || len(f.pendingOperations(t)) != 1 || f.holdCount(t) != 0 {
		t.Errorf("attempts/occurrences/pending/holds changed after the second run")
	}
}

// 同じ周で複数の操作が上限に達したら、操作ごとに自分の ID の理由が 1 件ずつ出る。
func TestRelease_TwoOperationsReachingTheLimitInOneRunEachKeepTheirOwnReason(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	f.limit = 1
	f.fake.pr.Checks = []UpstreamCheck{{ID: 7, Name: "e2e-real", Status: "completed", Conclusion: "failure"}}
	c2 := createAndAdvance(t, f.s, StatusDone)
	op2 := insertApprovedReleaseFor(t, f.s, mustParseChallengeID(t, c2.ID), "https://github.com/o/r/pull/2")
	ids := []string{formatOperationID(f.opID), formatOperationID(op2)}
	res, err := f.s.ExecuteReleases(context.Background(), ids, f.opts())
	if err != nil || len(res.Items) != 2 {
		t.Fatalf("res = %+v err = %v, want 2 items", res, err)
	}
	for _, it := range res.Items {
		if it.Result != ExecutionResultLimitReached {
			t.Errorf("item = %+v, want limit_reached", it)
		}
	}
	ops := f.pendingOperations(t)
	if len(ops) != 2 {
		t.Fatalf("NeedsHumanOperations = %+v, want 2", ops)
	}
	for _, o := range ops {
		if o.LastExecutionDetail == nil || !strings.Contains(*o.LastExecutionDetail, "("+o.ID+")") {
			t.Errorf("operation %s detail = %v, want its own operation ID", o.ID, o.LastExecutionDetail)
		}
	}
	if n := f.holdCount(t); n != 0 {
		t.Errorf("holds = %d, want 0", n)
	}
}

// insertApprovedReleaseFor は別の課題の承認済みの release を、relFixture と同じ承認した head で足す。
func insertApprovedReleaseFor(t *testing.T, s *Store, challengeID int64, ref string) int64 {
	t.Helper()
	return coretest.InsertApprovedRelease(t, s.workspace, int(challengeID), ref, relHead, execTS(0))
}
