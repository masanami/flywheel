package core

import (
	"context"
	"database/sql"
	"testing"
)

// tidyClosedPRForTest は、反映の操作 OP-1 を承認待ちにし、課題の状態を status にして、PR が閉じられた状態で反映の段を 1 回回す。
// 片付けの結果を返す。
func tidyClosedPRForTest(t *testing.T, f *landFixture, status Status) []ReleaseTidyItem {
	t.Helper()
	f.cancelsWith()
	writeForTest(t, f.s, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE operation SET state = 'pending' WHERE id = 1`); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE challenge SET status = ?`, string(status))
		return err
	})
	f.fake.pr.State = "closed"
	f.queueReview()
	res, err := f.s.ExecuteReleases(context.Background(), nil, ReleaseExecOptions{
		Checks: f.fake, Connectors: f.conn, Agent: &AgentDeclaration{FailureLimit: 3}, Contract: f.client, Trigger: ReleaseExecTriggerOpExec,
	})
	if err != nil || len(res.Tidied) != 1 || res.Tidied[0].Action != ReleaseTidyClosed || res.Tidied[0].ClosedReason != ClosedReasonPRClosed {
		t.Fatalf("ExecuteReleases = %+v err %v, want one release closed as pr_closed", res, err)
	}
	return res.Tidied
}

// 片付けで閉じた反映の操作に対応する委譲先の実行は、課題が完了でなければ取り消さない（委譲先が PR を作り直す途中・直しの作業中を止めない。
// 決定 2026-12-08 オーナー。#1719）。
func TestTidy_DoesNotCancelTheRunOfAChallengeThatIsNotDone(t *testing.T) {
	t.Parallel()
	for _, st := range []Status{StatusInProgress, StatusVerifying} {
		t.Run(string(st), func(t *testing.T) {
			t.Parallel()
			f := newLandFixture(t)
			tidied := tidyClosedPRForTest(t, f, st)
			if len(f.client.cancels) != 0 || tidied[0].CancelNote != "" {
				t.Fatalf("cancels = %v note %q, want no cancel for a %s challenge", f.client.cancels, tidied[0].CancelNote, st)
			}
		})
	}
}

// 課題が完了なら、片付けで閉じた反映の操作に対応する委譲先の実行を取り消す。
func TestTidy_CancelsTheRunOfADoneChallenge(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	tidyClosedPRForTest(t, f, StatusDone)
	if len(f.client.cancels) != 1 {
		t.Fatalf("cancels = %v, want one cancel for a done challenge", f.client.cancels)
	}
}
