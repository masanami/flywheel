package core

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"
)

// insertOrphanCandidateForTest は終わっていない周を 1 件足す。pid が 0 なら pid・host を記録しない（スキーマ版 54 より前の行）。
func insertOrphanCandidateForTest(t *testing.T, s *Store, trigger string, started time.Time, pid int64, host string) int64 {
	t.Helper()
	var id int64
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		r, err := tx.Exec(`INSERT INTO cycle (trigger, started_at, budget_usd, pid, host) VALUES (?, ?, 1, ?, ?)`,
			trigger, formatTimestamp(started), nullablePID(pid), nullableHost(pid, host))
		if err != nil {
			return err
		}
		id, err = r.LastInsertId()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// cycleEndForTest は周の ended_at・result・end_reason を返す。
func cycleEndForTest(t *testing.T, s *Store, id int64) (ended bool, result, reason string) {
	t.Helper()
	var e, r, why sql.NullString
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT ended_at, result, end_reason FROM cycle WHERE id = ?`, id).Scan(&e, &r, &why)
	}); err != nil {
		t.Fatal(err)
	}
	return e.Valid, r.String, why.String
}

func TestReadCycleStatus_DoesNotCloseTheLockHoldersCycle(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	host, _ := os.Hostname()
	old := time.Now().Add(-48 * time.Hour)
	id := insertOrphanCandidateForTest(t, s, "cron", old, 0, "")
	// 保持者のプロセスは死んでいて heartbeat も古いが、保持者の回収は BeginCycle の役目なので閉じない。
	if _, err := insertLockForTest(t, s, insertLockInput{
		Name: cycleLockName, Holder: id, PID: deadPID(t), Host: host, AcquiredAt: old, HeartbeatAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadCycleStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ended, _, _ := cycleEndForTest(t, s, id); ended {
		t.Error("the lock holder's cycle was closed")
	}
}

func TestReadCycleStatus_DoesNotCloseACycleWithAnUnfinishedRun(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	host, _ := os.Hostname()
	c := createAndAdvance(t, s, StatusUnclassified)
	cid, _ := parseChallengeID(c.ID)
	// 周のプロセスは死んでいる（pid を記録した周）。run が終わっていない間は閉じない。
	id := insertOrphanCandidateForTest(t, s, "classify --auto", time.Now().Add(-48*time.Hour), deadPID(t), host)
	if _, err := insertRunForTest(t, s, cid, insertRunInput{
		CycleID: &id, Kind: runKindJudgment, Judgment: judgmentJ1, ChallengeVersion: 1,
		SessionID: "11111111-1111-1111-1111-111111111111", PID: deadPID(t), Host: host,
		HeartbeatAt: time.Now(), StartedAt: time.Now(), MaxBudgetUSD: 100_000, BudgetBucket: budgetBucketJudgment,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadCycleStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ended, _, _ := cycleEndForTest(t, s, id); ended {
		t.Error("a cycle with an unfinished run was closed")
	}
}

func TestReadCycleStatus_JudgesCyclesWithAPIDByProcessLiveness(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	host, _ := os.Hostname()
	old := time.Now().Add(-48 * time.Hour)
	// 同じホストで生きている pid の周は、どれだけ古くても閉じない。
	alive := insertOrphanCandidateForTest(t, s, "plan --auto", old, int64(os.Getpid()), host)
	// 別のホストの周は生死を確かめようがないので閉じない。
	foreign := insertOrphanCandidateForTest(t, s, "plan --auto", old, deadPID(t), host+"-other")
	// 同じホストで pid の無い周は、始めたばかりでも閉じる（経過時間を待たない）。
	dead := insertOrphanCandidateForTest(t, s, "plan --auto", time.Now().Add(-time.Minute), deadPID(t), host)

	if _, err := s.ReadCycleStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ended, _, _ := cycleEndForTest(t, s, alive); ended {
		t.Error("a cycle whose process is alive was closed")
	}
	if ended, _, _ := cycleEndForTest(t, s, foreign); ended {
		t.Error("a cycle on another host was closed")
	}
	if ended, result, reason := cycleEndForTest(t, s, dead); !ended || result != string(CycleResultInterrupted) || reason != string(CycleEndInterrupted) {
		t.Errorf("dead cycle: ended=%v result=%q reason=%q, want interrupted", ended, result, reason)
	}
}

// 閉じる対象が無ければ、ReadCycleStatus は書き込み（BEGIN IMMEDIATE）を取らない。別の書き込みが開いている間も、
// 書き込みを待たずに返ることで確かめる（書き込みを取るなら、開いている書き込みが終わるまで待つ）。
func TestReadCycleStatus_DoesNotWriteWhenNothingToClose(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	host, _ := os.Hostname()
	insertOrphanCandidateForTest(t, s, "plan --auto", time.Now().Add(-48*time.Hour), int64(os.Getpid()), host)

	// 書き込みを開くのは、同じワークスペースを別に開いたストア（別の接続）。
	other, err := OpenWorkspace(s.workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	const hold = 3 * time.Second
	locked := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- other.db.Write(context.Background(), func(tx *sql.Tx) error {
			close(locked)
			time.Sleep(hold)
			return nil
		})
	}()
	<-locked
	start := time.Now()
	if _, err := s.ReadCycleStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed >= hold/2 {
		t.Errorf("ReadCycleStatus waited %v for the open write; it should not take the write lock when nothing is to be closed", elapsed)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestBeginCycle_ClosesOrphanCyclesAndRecordsItsOwnProcess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStoreForTest(t)
	host, _ := os.Hostname()
	legacy := insertOrphanCandidateForTest(t, s, "op exec", time.Now().Add(-48*time.Hour), 0, "")
	dead := insertOrphanCandidateForTest(t, s, "improve", time.Now().Add(-time.Minute), deadPID(t), host)

	cyc, err := s.BeginCycle(ctx, BeginCycleInput{Trigger: "learn", BudgetUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{legacy, dead} {
		if ended, result, _ := cycleEndForTest(t, s, id); !ended || result != string(CycleResultInterrupted) {
			t.Errorf("cycle %d: ended=%v result=%q, want interrupted", id, ended, result)
		}
	}
	newID, _ := parseCycleID(cyc.ID)
	var pid sql.NullInt64
	var gotHost sql.NullString
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT pid, host FROM cycle WHERE id = ?`, newID).Scan(&pid, &gotHost)
	}); err != nil {
		t.Fatal(err)
	}
	if pid.Int64 != int64(os.Getpid()) || gotHost.String != host {
		t.Errorf("new cycle pid=%v host=%v, want this process", pid, gotHost)
	}
	// 自分の周は、次の周を始めても閉じない（プロセスが生きている）。
	if _, err := s.BeginCycle(ctx, BeginCycleInput{Trigger: "learn", BudgetUSD: 1}); err != nil {
		t.Fatal(err)
	}
	if ended, _, _ := cycleEndForTest(t, s, newID); ended {
		t.Error("a cycle of a live process was closed by the next BeginCycle")
	}
}
