package core

import (
	"context"
	"database/sql"
	"testing"
)

// 終わった課題（done・withdrawn）に開いたまま残った実行（委譲の run・契約の contract_run）は、作業中の一覧にも件数にも出ない。
// 動いている課題・保留・検証中の課題の行と件数は従来どおり。
func TestCycleStatus_TerminalChallengeRunsAreNotWatchedNorCounted(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil { // 契約の contract_run（終わっていない）
		t.Fatal(err)
	}
	sideCycle(t, f.s, CycleSideExec, "manual")
	contractID := f.cid
	delegateID := createChallengeForJudgmentTest(t, f.s)
	did, _ := parseChallengeID(delegateID)
	now := formatTimestamp(f.s.currentTime())
	execForTest(t, f.s, `INSERT INTO run (challenge_id, kind, challenge_version, session_id, pid, host, heartbeat_at, started_at, max_budget_usd, budget_bucket)
		VALUES (?, 'delegate', 1, 's-term', 1, 'other-host', ?, ?, 0, ?)`, did, now, now, string(budgetBucketImpl))
	cidInt, _ := parseChallengeID(contractID)

	cases := []struct {
		status string
		want   bool // 一覧に出るか
		count  int  // 同時に走らせる数（修正前と同じ値）
	}{
		{"done", false, 0}, {"withdrawn", false, 0},
		{"awaiting_human", true, 2}, {"awaiting_completion_approval", true, 2}, {"verifying", true, 2}, {"in_progress", true, 2},
	}
	for _, c := range cases {
		execForTest(t, f.s, `UPDATE challenge SET status = ? WHERE id IN (?, ?)`, c.status, cidInt, did)
		cs, err := f.s.ReadCycleStatus(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, w := range cs.Running.Watching {
			got[w.ChallengeID] = true
		}
		if got[contractID] != c.want || got[delegateID] != c.want {
			t.Errorf("status %s: watching = %v, want listed=%v", c.status, got, c.want)
		}
		var n int
		if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
			n, err = activeDelegationCount(context.Background(), tx)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if n != c.count || cs.Running.ActiveRuns != c.count {
			t.Errorf("status %s: count = %d, active_runs = %d, want %d", c.status, n, cs.Running.ActiveRuns, c.count)
		}
	}
}

func readWatchingAndCount(t *testing.T, s *Store) (map[string]bool, int, int) {
	t.Helper()
	cs, err := s.ReadCycleStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, w := range cs.Running.Watching {
		got[w.ChallengeID] = true
	}
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		n, err = activeDelegationCount(context.Background(), tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return got, n, cs.Running.ActiveRuns
}

// 終わった課題（done・withdrawn の両方）と作業中の課題が同時にあるとき、同じ読み取りの中で、
// 終わった課題の実行（委譲の run・契約の contract_run）だけが一覧にも件数にも入らない。
func TestCycleStatus_TerminalAndActiveChallengesTogether(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	sideCycle(t, f.s, CycleSideExec, "manual")
	now := formatTimestamp(f.s.currentTime())
	newDelegate := func(status string) string {
		id := createChallengeForJudgmentTest(t, f.s)
		n, _ := parseChallengeID(id)
		execForTest(t, f.s, `INSERT INTO run (challenge_id, kind, challenge_version, session_id, pid, host, heartbeat_at, started_at, max_budget_usd, budget_bucket)
			VALUES (?, 'delegate', 1, 's-mix', 1, 'other-host', ?, ?, 0, ?)`, n, now, now, string(budgetBucketImpl))
		execForTest(t, f.s, `UPDATE challenge SET status = ? WHERE id = ?`, status, n)
		return id
	}
	doneDelegate, withdrawnDelegate, activeDelegate := newDelegate("done"), newDelegate("withdrawn"), newDelegate("in_progress")
	contractID := f.cid
	cidInt, _ := parseChallengeID(contractID)
	execForTest(t, f.s, `UPDATE challenge SET status = 'in_progress' WHERE id = ?`, cidInt)
	// 契約の contract_run を持つ終わった課題（done・withdrawn）を、契約の実行を複製して作る。
	cloneContract := func(status string) string {
		id := createChallengeForJudgmentTest(t, f.s)
		n, _ := parseChallengeID(id)
		execForTest(t, f.s, `INSERT INTO contract_run (challenge_id, kind, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd, started_at, observed_at)
			SELECT ?, kind, connector_id, external_run_id || '-' || ?, start_run_id, state, summary, cost_usd, max_budget_usd, started_at, observed_at FROM contract_run WHERE challenge_id = ?`, n, n, cidInt)
		execForTest(t, f.s, `UPDATE challenge SET status = ? WHERE id = ?`, status, n)
		return id
	}
	doneContract, withdrawnContract := cloneContract("done"), cloneContract("withdrawn")

	got, n, active := readWatchingAndCount(t, f.s)
	for _, id := range []string{doneDelegate, withdrawnDelegate, doneContract, withdrawnContract} {
		if got[id] {
			t.Errorf("terminal challenge %s is listed: %v", id, got)
		}
	}
	for _, id := range []string{contractID, activeDelegate} {
		if !got[id] {
			t.Errorf("active challenge %s is not listed: %v", id, got)
		}
	}
	if n != 2 || active != 2 {
		t.Errorf("count = %d, active_runs = %d, want 2 (active contract + active delegate only)", n, active)
	}
}

// 完了（done）の課題の反映の依頼（kind が reflect の contract_run）は、完了の後に正しく動く実行なので、外さない。
func TestCycleStatus_DoneChallengeReflectRunIsKept(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	sideCycle(t, f.s, CycleSideExec, "manual")
	cidInt, _ := parseChallengeID(f.cid)
	execForTest(t, f.s, `UPDATE contract_run SET kind = 'reflect' WHERE challenge_id = ?`, cidInt)
	execForTest(t, f.s, `UPDATE challenge SET status = 'done' WHERE id = ?`, cidInt)
	got, n, active := readWatchingAndCount(t, f.s)
	if !got[f.cid] || n != 1 || active != 1 {
		t.Errorf("done challenge's reflect run: listed = %v, count = %d, active_runs = %d, want listed and 1", got, n, active)
	}
	execForTest(t, f.s, `UPDATE challenge SET status = 'withdrawn' WHERE id = ?`, cidInt)
	got, n, active = readWatchingAndCount(t, f.s)
	if got[f.cid] || n != 0 || active != 0 {
		t.Errorf("withdrawn challenge's reflect run: listed = %v, count = %d, active_runs = %d, want not listed and 0", got, n, active)
	}
}
