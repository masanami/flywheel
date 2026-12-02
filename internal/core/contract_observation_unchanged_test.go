package core

import (
	"context"
	"database/sql"
	"os"
	"testing"
)

type pollRunRow struct {
	id        string
	unchanged int64
	output    sql.NullString
	cost      sql.NullInt64
	source    sql.NullString
}

func (f *contractFixture) contractRunRows(t *testing.T) []pollRunRow {
	t.Helper()
	var out []pollRunRow
	err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, observation_unchanged, output, cost_usd, cost_source FROM run WHERE kind = 'contract' ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r pollRunRow
			var id int64
			if err := rows.Scan(&id, &r.unchanged, &r.output, &r.cost, &r.source); err != nil {
				return err
			}
			r.id = formatRunID(id)
			out = append(out, r)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPollContractRuns_UnchangedStatusIsMarkedAndKeepsNoOutputNorActivity(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	zero := 0.0
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &zero, nil), contractOut(ContractStateRunning, &zero, nil), contractOut(ContractStateRunning, &zero, nil)}
	f.poll(t) // 状態が変わった（start の直後も running なら変化なし）
	f.poll(t)
	f.poll(t)
	rows := f.contractRunRows(t)
	var marked int
	for _, r := range rows[2:] { // 先頭は start の行、次は最初の確認（指紋が無いので変化あり）
		if r.unchanged == 1 {
			marked++
			if r.output.Valid {
				t.Fatalf("run %s output = %q, want NULL for an unchanged observation", r.id, r.output.String)
			}
			if !r.cost.Valid || r.cost.Int64 != 0 {
				t.Fatalf("run %s cost = %v, want a recorded 0 (not unknown)", r.id, r.cost)
			}
		}
	}
	if marked != 2 {
		t.Fatalf("marked rows = %d, want 2 (rows=%+v)", marked, rows)
	}
	if rows[0].unchanged != 0 || !rows[0].output.Valid {
		t.Fatalf("start row must stay unmarked and keep its output: %+v", rows[0])
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE entity = 'run' AND action LIKE 'contract\_%' ESCAPE '\'`); n != 2 {
		t.Fatalf("contract activities = %d, want 2 (start and the first read)", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM contract_run`); n != 1 {
		t.Fatalf("contract_run rows = %d, want 1 (the contract row is kept)", n)
	}
}

func TestPollContractRuns_ChangedOrCostlyStatusIsNotMarkedAndLeavesAnActivity(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	c2 := 2.5
	f.client.queue = []ContractLaunchOutput{
		contractOut(ContractStateRunning, nil, func(st *ContractStatus) { st.Summary = "changed" }),
		contractOut(ContractStateRunning, &c2, func(st *ContractStatus) { st.Summary = "changed" }),
	}
	f.poll(t)
	f.poll(t)
	for _, r := range f.contractRunRows(t) {
		if r.unchanged != 0 || !r.output.Valid {
			t.Fatalf("run %s must not be marked: %+v", r.id, r)
		}
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_state_change'`); n != 1 {
		t.Fatalf("state change activities = %d, want 1", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_cost_increase'`); n != 1 {
		t.Fatalf("cost increase activities = %d, want 1", n)
	}
}

func TestPollContractRuns_FailedStatusLeavesAnActivityEvenWithZeroCost(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{{Result: RunResultTimedOut, ErrorSummary: "timed out"}}
	f.poll(t)
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_command_failed'`); n != 1 {
		t.Fatalf("failed activities = %d, want 1", n)
	}
	for _, r := range f.contractRunRows(t) {
		if r.unchanged != 0 {
			t.Fatalf("a failed status must not be marked: %+v", r)
		}
	}
}

func TestPollContractRuns_RepeatedSameArtifactsStillCountAsUnchangedAndRunDirIsRemoved(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	arts := func(st *ContractStatus) { st.Artifacts = []ContractArtifact{{Kind: "branch", Ref: "feat/x"}} }
	zero := 0.0
	f.client.queue = []ContractLaunchOutput{
		contractOut(ContractStateRunning, &zero, arts), contractOut(ContractStateRunning, &zero, arts), contractOut(ContractStateRunning, &zero, arts),
	}
	f.poll(t) // 初めて成果物を読む: 変化あり
	f.poll(t)
	f.poll(t)
	rows := f.contractRunRows(t)
	if len(rows) != 4 || rows[1].unchanged != 0 || rows[2].unchanged != 1 || rows[3].unchanged != 1 {
		t.Fatalf("rows = %+v, want [start, changed, unchanged, unchanged]", rows)
	}
	for _, r := range rows[2:] {
		if _, err := os.Stat(runDirPath(f.s.workspace, r.id)); !os.IsNotExist(err) {
			t.Fatalf("run dir of %s still exists (err=%v)", r.id, err)
		}
	}
}
