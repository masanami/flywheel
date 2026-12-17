package core

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// 始めの値 1 → 3 に変えて読ませる → 宣言を壊す、の順で、最後に読めた値（3）が残る。直せば新しい値。
func TestCurrentMaxParallelRuns_LastReadableValueSurvivesABrokenDeclaration(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	if got := s.currentMaxParallelRuns(1); got != defaultMaxParallelRuns {
		t.Fatalf("no file: got %d, want the default %d (not the cycle's start value)", got, defaultMaxParallelRuns)
	}
	// ファイルが無い読みは「読めた」に数える。壊れたときは最後に読めた値（既定値）で続く。
	writeAgentJSONAt(t, s.Workspace(), `{broken`)
	if got := s.currentMaxParallelRuns(1); got != defaultMaxParallelRuns {
		t.Fatalf("broken after default read: got %d", got)
	}
	pinMaxParallel(t, s, 3)
	if got := s.currentMaxParallelRuns(1); got != 3 {
		t.Fatalf("raised: got %d, want 3", got)
	}
	writeAgentJSONAt(t, s.Workspace(), `{"max_parallel_runs": "x"}`)
	if got := s.currentMaxParallelRuns(1); got != 3 {
		t.Fatalf("broken: got %d, want the last readable value 3 (not the start value 1 nor the default)", got)
	}
	pinMaxParallel(t, s, 5)
	if got := s.currentMaxParallelRuns(1); got != 5 {
		t.Fatalf("fixed: got %d, want 5", got)
	}
}

// 1 度も読めていない間に壊れていれば、サイクルの始めの値で続く。
func TestCurrentMaxParallelRuns_NeverReadFallsBackToTheStartValue(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	writeAgentJSONAt(t, s.Workspace(), `{broken`)
	if got := s.currentMaxParallelRuns(4); got != 4 {
		t.Fatalf("got %d, want the start value 4", got)
	}
}

// 反映の依頼の開始は、作業中の数が新しい上限より多い・同じなら断り、1 少なければ通る。始めの値とは別の値を宣言に書いて確かめる（作業中 2 件）。
func TestBeginReflectRun_ParallelLimitIsRereadAtTheWrite(t *testing.T) {
	t.Parallel()
	f := newReflFixture(t)
	other := f.secondCid(t)
	execForTest(t, f.s, `UPDATE challenge SET status = 'in_progress' WHERE id = ?`, other)
	insertOpenContractRun(t, f.s, other, "ext-other")
	third, _ := f.secondRelease(t, "o/third#6")
	execForTest(t, f.s, `UPDATE challenge SET status = 'in_progress' WHERE id = ?`, third)
	insertOpenContractRun(t, f.s, third, "ext-third") // 作業中の数 = 2
	var row *operationRow
	readForTest(t, f.s, func(tx *sql.Tx) (err error) {
		row, err = loadOperationRow(context.Background(), tx, f.opID)
		return err
	})
	const startValue = 8 // サイクルの始めの値（これで判定してはならない）
	begin := func() error {
		_, err := f.s.beginReflectRun(context.Background(), row, nil, 1_000_000, startValue)
		return err
	}
	pinMaxParallel(t, f.s, 1) // 作業中の数より少ない
	if err := begin(); !errors.Is(err, errReflectSlotFull) {
		t.Fatalf("limit < running: err = %v, want errReflectSlotFull", err)
	}
	pinMaxParallel(t, f.s, 2) // 作業中の数と同じ
	if err := begin(); !errors.Is(err, errReflectSlotFull) {
		t.Fatalf("limit = running: err = %v, want errReflectSlotFull", err)
	}
	writeAgentJSONAt(t, f.s.Workspace(), `{broken`) // 読めない間は最後に読めた値 2
	if err := begin(); !errors.Is(err, errReflectSlotFull) {
		t.Fatalf("unreadable: err = %v, want errReflectSlotFull (last readable value 2)", err)
	}
	pinMaxParallel(t, f.s, 3) // 作業中の数より 1 多い（= 1 つ空く）
	if err := begin(); err != nil {
		t.Fatalf("limit above running: err = %v, want a started run", err)
	}
}

// 契約の実行の開始も、書き込みの中で宣言を読み直した値で判定する。
func TestBeginContractRunMarked_ParallelLimitIsRereadAtTheWrite(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	cid, _ := parseChallengeID(f.cid)
	sid := func() string { id, _ := newLowercaseUUIDv4(); return id }
	pinMaxParallel(t, f.s, 3)
	// 始めの値 0 は「上限なし」の意味で判定しない呼び出しを表す。1 以上の始めの値で、宣言が優先されることを見る。
	if _, err := f.s.beginContractRunMarked(context.Background(), cid, nil, nil, sid(), 1_000_000, true, nil, nil, false, budgetBucketImpl, 1); err != nil {
		t.Fatalf("limit 3 > running 0 with start value 1: err = %v", err)
	}
}

// 枠待ちの確かめは、確かめ直すたびに宣言を読み直す（上げた値・壊れた間の最後に読めた値・直した値）。
func TestDelegationScheduler_LimitIsRereadOnEveryCheck(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	sch := newDelegationScheduler(s, DelegateInput{AgentDecl: &AgentDeclaration{MaxParallelRuns: 1}})
	pinMaxParallel(t, s, 3)
	if got := sch.limit(); got != 3 {
		t.Fatalf("raised: %d", got)
	}
	writeAgentJSONAt(t, s.Workspace(), `{broken`)
	if got := sch.limit(); got != 3 {
		t.Fatalf("broken: %d, want 3", got)
	}
	pinMaxParallel(t, s, 2)
	if got := sch.limit(); got != 2 {
		t.Fatalf("lowered: %d", got)
	}
}

// 契約の実行の開始: 作業中の数が新しい上限より多い・同じなら断り、1 少なければ実行が記録される（始めの値 8 とは別の値で判定する。作業中 2 件）。
func TestBeginContractRunMarked_ParallelLimitBoundaries(t *testing.T) {
	t.Parallel()
	f := newReflFixture(t)
	cid := f.cid
	execForTest(t, f.s, `UPDATE challenge SET status = 'in_progress' WHERE id = ?`, cid)
	other := f.secondCid(t)
	execForTest(t, f.s, `UPDATE challenge SET status = 'in_progress' WHERE id = ?`, other)
	insertOpenContractRun(t, f.s, other, "ext-other")
	third, _ := f.secondRelease(t, "o/third#6")
	execForTest(t, f.s, `UPDATE challenge SET status = 'in_progress' WHERE id = ?`, third)
	insertOpenContractRun(t, f.s, third, "ext-third") // 作業中 2 件
	runs := func() int64 {
		return countRows(t, f.s, `SELECT COUNT(*) FROM run WHERE challenge_id = ? AND kind = 'contract' AND result IS NULL`, cid)
	}
	begin := func() error {
		id, _ := newLowercaseUUIDv4()
		_, err := f.s.beginContractRunMarked(context.Background(), cid, nil, nil, id, 1_000_000, true, nil, nil, false, budgetBucketImpl, 8)
		return err
	}
	pinMaxParallel(t, f.s, 1) // 作業中の数より少ない
	if err := begin(); !errors.Is(err, ErrSlotUnavailable) {
		t.Fatalf("limit < running: err = %v, want ErrSlotUnavailable", err)
	}
	pinMaxParallel(t, f.s, 2) // 同じ
	if err := begin(); !errors.Is(err, ErrSlotUnavailable) {
		t.Fatalf("limit == running: err = %v, want ErrSlotUnavailable", err)
	}
	writeAgentJSONAt(t, f.s.Workspace(), `{broken`) // 読めない間は最後に読めた値 2
	if err := begin(); !errors.Is(err, ErrSlotUnavailable) {
		t.Fatalf("unreadable: err = %v, want ErrSlotUnavailable", err)
	}
	if n := runs(); n != 0 {
		t.Fatalf("runs recorded while refused = %d, want 0", n)
	}
	pinMaxParallel(t, f.s, 3) // 1 少ない
	if err := begin(); err != nil {
		t.Fatalf("limit above running: err = %v, want a recorded run", err)
	}
	if n := runs(); n != 1 {
		t.Fatalf("runs recorded = %d, want 1", n)
	}
}
