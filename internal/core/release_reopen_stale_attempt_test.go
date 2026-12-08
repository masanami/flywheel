package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"
)

// insertLiveAttemptForTest は、反映の操作 opID に、このプロセス・このホストが今始めた（止まっていない）終わっていない試行を足す。
func insertLiveAttemptForTest(t *testing.T, s *Store, opID int64, head string) {
	t.Helper()
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	writeForTest(t, s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO operation_execution (operation_id, started_at, approved_head, pid, host) VALUES (?, ?, ?, ?, ?)`,
			opID, formatTimestamp(s.currentTime()), head, os.Getpid(), host)
		return err
	})
}

// insertStaleAttemptOnClosedReleaseForTest は、反映の操作 OP-1 の課題に、置き換えで閉じた反映の操作を足し、その操作に開始から 1 時間たった
// 終わっていない試行（止まった試行）を足す。試行の内部 ID を返す。
func insertStaleAttemptOnClosedReleaseForTest(t *testing.T, s *Store, head string) int64 {
	t.Helper()
	var attemptID int64
	writeForTest(t, s, func(tx *sql.Tx) error {
		started := formatTimestamp(s.currentTime().Add(-time.Hour))
		res, err := tx.Exec(`INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at, closed_reason, closed_at) SELECT challenge_id, ?, 'old', NULL, ?, 2, ?, ?, ? FROM operation WHERE id = 1`,
			string(OperationKindRelease), string(OperationStateClosed), started, string(ClosedReasonSuperseded), started)
		if err != nil {
			return err
		}
		opID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		res, err = tx.Exec(`INSERT INTO operation_execution (operation_id, started_at, approved_head, pid, host) VALUES (?, ?, ?, 1, 'otherhost')`, opID, started, head)
		if err != nil {
			return err
		}
		attemptID, err = res.LastInsertId()
		return err
	})
	return attemptID
}

func attemptForTest(t *testing.T, s *Store, id int64) *operationExecutionRow {
	t.Helper()
	var a *operationExecutionRow
	readForTest(t, s, func(tx *sql.Tx) (err error) {
		a, err = getOperationExecution(context.Background(), tx, id)
		return err
	})
	return a
}

// 置き換えで閉じて二度と実行されない反映の操作に、止まった試行が残っていても、同じ課題を完了から戻せる。
// 止まった試行は、戻す書き込みの中で interrupted として閉じる（反映の段の再実行・取り下げと同じ扱い）。
func TestReopen_AStaleAttemptOfAClosedReleaseDoesNotBlockTheReopen(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	cmp := f.contentChangedCompare()
	attemptID := insertStaleAttemptOnClosedReleaseForTest(t, f.s, f.head)
	f.queueReview()
	res, err := f.s.ReopenChallengeForRelease(context.Background(), ChannelCLI, f.reopenInput(cmp))
	if err != nil || res == nil || !res.Reopened {
		t.Fatalf("reopen = %+v err %v, want reopened", res, err)
	}
	if got := f.status(t, f.cid); got != StatusVerifying {
		t.Errorf("status = %s, want verifying", got)
	}
	a := attemptForTest(t, f.s, attemptID)
	if a.open() || a.Result != ExecutionResultInterrupted {
		t.Errorf("stale attempt: open=%v result=%s, want closed as interrupted", a.open(), a.Result)
	}
}

// 読みの時点で止まっていた試行が、読みから書き込みまでの間に別の経路で閉じられていたら（「入れてよい」が届いたかもしれない）、
// 何も書かず競合で終わる。
func TestReopen_AStaleAttemptClosedBetweenTheReadAndTheWriteBlocksTheReopen(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	cmp := f.contentChangedCompare()
	attemptID := insertStaleAttemptOnClosedReleaseForTest(t, f.s, f.head)
	f.s.reopenReadDone = func() {
		writeForTest(t, f.s, func(tx *sql.Tx) error {
			return closeOperationExecution(context.Background(), tx, attemptID, closeOperationExecutionInput{EndedAt: f.s.currentTime(), Result: ExecutionResultInterrupted})
		})
	}
	f.queueReview()
	_, err := f.s.ReopenChallengeForRelease(context.Background(), ChannelCLI, f.reopenInput(cmp))
	if !errors.Is(err, errReopenBlockedByRun) {
		t.Fatalf("err = %v, want errReopenBlockedByRun", err)
	}
	if got := f.status(t, f.cid); got != StatusDone {
		t.Errorf("status = %s, want done", got)
	}
	var reopens int
	readForTest(t, f.s, func(tx *sql.Tx) error { return tx.QueryRow(`SELECT COUNT(*) FROM challenge_reopen`).Scan(&reopens) })
	if reopens != 0 {
		t.Errorf("challenge_reopen = %d, want 0", reopens)
	}
}

// 戻す前に終わっていないタスクの実行を読む口が、宣言を読めずに渡らなかったときは、競合ではなく宣言を読めなかった誤りで終わる。
func TestReopen_UnreadableDeclarationsReportTheLoadErrorInsteadOfAConflict(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	in := f.reopenInput(f.contentChangedCompare())
	in.ContractSources = ReopenContractSources{LoadErr: errors.Join(ErrConfigInvalid, errors.New("broken connectors.json"))}
	_, err := f.s.ReopenChallengeForRelease(context.Background(), ChannelCLI, in)
	if !errors.Is(err, ErrConfigInvalid) || errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConfigInvalid (not ErrConflict)", err)
	}
	if got := f.status(t, f.cid); got != StatusDone {
		t.Errorf("status = %s, want done", got)
	}
}

// 取り消す反映の依頼がある課題でも同じ（取り消しの口が無いのは宣言を読めなかったから）。
func TestReopen_UnreadableDeclarationsWithAReflectRequestReportTheLoadError(t *testing.T) {
	t.Parallel()
	f := newReflectReopenFixture(t)
	in := f.reopenInput(f.contentChangedCompare())
	in.ContractSources = ReopenContractSources{LoadErr: errors.Join(ErrConfigNotFound, errors.New("no connectors.json"))}
	_, err := f.s.ReopenChallengeForRelease(context.Background(), ChannelCLI, in)
	if !errors.Is(err, ErrConfigNotFound) || errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConfigNotFound (not ErrConflict)", err)
	}
}
