package core

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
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
	if n := f.count(t, `SELECT COUNT(*) FROM run WHERE kind = 'contract' AND contract_run_id IS NULL`); n != 0 {
		t.Fatalf("contract runs without the delegation = %d, want 0", n)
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
	// 作業ログの出来事は、結び付くタスク・状態・費用の差を持つ（画面が表示する）。
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_cost_increase' AND json_extract("after", '$.task_id') LIKE 'T-%'
		AND json_extract("after", '$.state') = 'running' AND json_extract("after", '$.cost_delta_usd') = 2.5`); n != 1 {
		t.Fatalf("cost increase activity lacks task/state/cost delta (n=%d)", n)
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

// cloneContractRun は src の run の行を写して、委譲・印・始まりの時刻だけを変えた契約のコマンドの run を足す。
func (f *contractFixture) cloneContractRun(t *testing.T, src, contractRunID int64, marked bool, startedAt time.Time) int64 {
	t.Helper()
	var cols []string
	for _, c := range pragmaTableInfoColumnsForTest(t, f.s, "run") {
		switch c {
		case "id", "contract_run_id", "observation_unchanged", "started_at", "output":
			continue
		}
		cols = append(cols, c)
	}
	list := strings.Join(cols, ", ")
	q := fmt.Sprintf(`INSERT INTO run (%s, contract_run_id, observation_unchanged, started_at) SELECT %s, ?, ?, ? FROM run WHERE id = ?`, list, list)
	return f.insertRow(t, q, contractRunID, marked, formatTimestamp(startedAt), src)
}

// 実運用の規模（1 周で同じ 4 件の委譲に約 460 回ずつの確認が交互に並ぶ）でも、課題の詳細の run の一覧（上限 100 件）は印付きの確認に
// 押し出されず、確認は委譲ごとに束ねられ、束の件数の合計は印付きの行の実数と一致する。同じ委譲の変化のあった run で束は切れる。
func TestGetChallenge_ObservationGroupsPerDelegationAtProductionScale(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	startRun := f.count(t, `SELECT start_run_id FROM contract_run`)
	cr := []int64{f.count(t, `SELECT id FROM contract_run`)}
	if got := f.count(t, fmt.Sprintf(`SELECT contract_run_id FROM run WHERE id = %d`, startRun)); got != cr[0] {
		t.Fatalf("start run contract_run_id = %d, want %d", got, cr[0])
	}
	for i := 2; i <= 4; i++ {
		cr = append(cr, f.insertRow(t, `INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd,
			started_at, observed_at, ended_at, task_id) SELECT challenge_id, connector_id, ?, start_run_id, 'succeeded', summary, 0, max_budget_usd, started_at, observed_at, observed_at, task_id
			FROM contract_run WHERE id = ?`, fmt.Sprintf("ext-%d", i), cr[0]))
	}
	const rounds = 460
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var changeRun int64
	for i := 0; i < rounds; i++ {
		for j, id := range cr {
			at := base.Add(time.Duration(i*4+j) * time.Second)
			if i == 200 && j == 1 {
				changeRun = f.cloneContractRun(t, startRun, id, false, at) // 2 件目の委譲だけ、途中で状態が変わった
				continue
			}
			f.cloneContractRun(t, startRun, id, true, at)
		}
	}
	d, err := f.s.GetChallenge(context.Background(), f.cid)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, r := range d.Runs {
		if r.ObservationUnchanged {
			t.Fatalf("run %s is marked but listed in runs", r.ID)
		}
		ids[r.ID] = true
	}
	if !ids[formatRunID(startRun)] || !ids[formatRunID(changeRun)] {
		t.Fatalf("runs = %d rows, want the start %s and the state change %s kept", len(d.Runs), formatRunID(startRun), formatRunID(changeRun))
	}
	marked := f.count(t, `SELECT COUNT(*) FROM run WHERE observation_unchanged = 1`)
	per := map[int64][]int{}
	total := 0
	for _, g := range d.ObservationGroups {
		if g.ContractRunID == nil {
			t.Fatalf("group without contract run: %+v", g)
		}
		per[*g.ContractRunID] = append(per[*g.ContractRunID], g.Count)
		total += g.Count
		if g.LastAt.Before(g.FirstAt) {
			t.Fatalf("group times reversed: %+v", g)
		}
	}
	if int64(total) != marked || marked != 4*rounds-1 {
		t.Fatalf("grouped = %d, marked rows = %d, want both %d", total, marked, 4*rounds-1)
	}
	if len(d.ObservationGroups) != 5 {
		t.Fatalf("groups = %d, want 5 (one per delegation, the second split by its change): %v", len(d.ObservationGroups), per)
	}
	if got := per[cr[1]]; len(got) != 2 || got[0]+got[1] != rounds-1 || (got[0] != 200 && got[1] != 200) {
		t.Fatalf("second delegation groups = %v, want 200 before and 259 after the change", got)
	}
	for _, id := range []int64{cr[0], cr[2], cr[3]} {
		if got := per[id]; len(got) != 1 || got[0] != rounds {
			t.Fatalf("delegation %d groups = %v, want one of %d", id, got, rounds)
		}
	}
}
