package core

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

// AC-cc08c4c2: 統合先へ入れる作業（統合先を使う課題のタスクの検証）の PR に未完了のチェックがあっても、flywheel はその終わりを待たずに
// 完了の検証（J5）を始める（waiting_external にしない）。J5 の入力のチェックの区画には、未完了のまま載る。
// 統合先を使わない課題の検証は、これまでどおり未完了なら待つ（judgment_j5_test.go の既存の試験）。
func TestVerifyAutoJ5_IntegrationTaskDoesNotWaitForPendingChecks(t *testing.T) {
	t.Parallel()
	f := newTaskVerifyFixture(t)
	// 検証するタスクの最後の委譲の実行の成果物に、統合先宛ての PR を足す。
	runID := f.count(t, `SELECT id FROM run WHERE kind = 'contract' ORDER BY id DESC LIMIT 1`)
	verified := time.Now()
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		_, err := insertRunArtifact(context.Background(), tx, runID, insertRunArtifactInput{Kind: artifactKindPR, Ref: reviewPRURL, VerifiedAt: &verified})
		return err
	})
	f.j5.checks.prs["o/r#1"] = prChecks("open", checkDone, checkRunning)
	f.setVerdict("met")

	res, err := f.verifyTasks(t, nil)
	if err != nil {
		t.Fatalf("VerifyAutoJ5: %v", err)
	}
	for _, ns := range res.NotStarted {
		if ns.Reason == NotStartedWaitingExternal {
			t.Fatalf("the task verification waited for the pending check: %+v", res.NotStarted)
		}
	}
	if len(res.Items) != 1 || len(f.j5.j5Inputs) != 1 {
		t.Fatalf("items = %+v, J5 inputs = %d, want J5 to run once", res.Items, len(f.j5.j5Inputs))
	}
	if in := f.j5.stdin(t); !strings.Contains(in, checkRunning.Name) {
		t.Errorf("the J5 input does not show the pending check %q:\n%s", checkRunning.Name, in)
	}
}
