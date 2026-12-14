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
	}{
		{"done", false}, {"withdrawn", false},
		{"awaiting_human", true}, {"awaiting_completion_approval", true}, {"verifying", true}, {"in_progress", true},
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
		if !c.want && (n != 0 || cs.Running.ActiveRuns != 0) {
			t.Errorf("status %s: count = %d, active_runs = %d, want 0", c.status, n, cs.Running.ActiveRuns)
		}
		if c.status == "in_progress" && (n != 2 || cs.Running.ActiveRuns != 2) {
			t.Errorf("status in_progress: count = %d, active_runs = %d, want 2", n, cs.Running.ActiveRuns)
		}
	}
}
