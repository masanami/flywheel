package core

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

// mergeClock は、試験が渡す時刻（時計に頼らない）。確認 1 回ごとに 1 分進める。
type mergeClock struct{ cur time.Time }

func (c *mergeClock) at(minute int) time.Time {
	c.cur = time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC).Add(time.Duration(minute) * time.Minute)
	return c.cur
}

func (f *contractFixture) useClock(t *testing.T) *mergeClock {
	t.Helper()
	c := &mergeClock{}
	c.at(0)
	f.s.now = func() time.Time { return c.cur }
	return c
}

type mergeRunRow struct {
	id, count, lastRun            int64
	marked                        bool
	startedAt, lastAt, endedAtStr string
}

// runRows は契約のコマンドの run（古い順）の、まとめに関わる列。
func (f *contractFixture) runRows(t *testing.T) []mergeRunRow {
	t.Helper()
	var out []mergeRunRow
	err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, observation_unchanged, observation_count, COALESCE(observation_last_run_id, 0),
			started_at, COALESCE(observation_last_started_at, ''), COALESCE(ended_at, '') FROM run WHERE kind = 'contract' ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r mergeRunRow
			if err := rows.Scan(&r.id, &r.marked, &r.count, &r.lastRun, &r.startedAt, &r.lastAt, &r.endedAtStr); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// observedTotal は、run の行の束の件数の合計（印の無い行は数えない）。
func observedTotal(rows []mergeRunRow) (n int64) {
	for _, r := range rows {
		if r.marked {
			n += r.count
		}
	}
	return n
}

func (f *contractFixture) pollAt(t *testing.T, c *mergeClock, minute int) []ContractRunReport {
	t.Helper()
	c.at(minute)
	return f.poll(t)
}

// 変化の無い確認を 10 回と 300 回くり返した後の run の行数が等しく、件数と最初・最後の時刻が確認のとおりになる（AC-837cc64c・AC-4f552c5a）。
func TestObservationMerge_RowCountDoesNotGrowWithChecks(t *testing.T) {
	t.Parallel()
	var rowCounts []int
	for _, n := range []int{10, 300} {
		t.Run(fmt.Sprintf("%d", n), func(t *testing.T) {
			f := newContractFixture(t)
			c := f.useClock(t)
			if _, err := f.start(t); err != nil {
				t.Fatal(err)
			}
			zero := 0.0
			f.client.startOut = contractOut(ContractStateRunning, &zero, nil)
			f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &zero, nil)}
			for i := 1; i <= n; i++ {
				f.pollAt(t, c, i)
			}
			rows := f.runRows(t)
			rowCounts = append(rowCounts, len(rows))
			if len(rows) != 2 {
				t.Fatalf("rows = %+v, want the start and one bundle", rows)
			}
			b := rows[1]
			if !b.marked || b.count != int64(n) || b.startedAt != formatTimestamp(c.at(1)) || b.lastAt != formatTimestamp(c.at(n)) {
				t.Fatalf("bundle = %+v, want count %d from minute 1 to minute %d", b, n, n)
			}
			c.at(n + 1)
			d, err := f.s.GetChallenge(context.Background(), f.cid)
			if err != nil {
				t.Fatal(err)
			}
			if len(d.ObservationGroups) != 1 || d.ObservationGroups[0].Count != n ||
				!d.ObservationGroups[0].FirstAt.Equal(c.at(1)) || !d.ObservationGroups[0].LastAt.Equal(c.at(n)) {
				t.Fatalf("groups = %+v, want one group of %d between minute 1 and %d", d.ObservationGroups, n, n)
			}
			if got := d.ObservationGroups[0].LastObservationRunID; got != formatRunID(b.lastRun) {
				t.Fatalf("last observation = %s, want %s", got, formatRunID(b.lastRun))
			}
		})
	}
	if len(rowCounts) != 2 || rowCounts[0] != rowCounts[1] {
		t.Fatalf("row counts for 10 and 300 checks = %v, want equal", rowCounts)
	}
}

// 要約の変化・費用の増加・失敗した確認で束が分かれる。別の契約の実行の記録・結び付かない記録（回収された確認）・判断点の実行は、
// 束を切らない（AC-a3956536）。
func TestObservationMerge_ChangesSplitBundlesButOtherRunsDoNot(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	c := f.useClock(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	zero, two := 0.0, 2.0
	minute := 0
	poll := func(out ContractLaunchOutput, n int) {
		f.client.queue = []ContractLaunchOutput{out}
		for i := 0; i < n; i++ {
			minute++
			f.pollAt(t, c, minute)
		}
	}
	running := func(mut func(st *ContractStatus)) ContractLaunchOutput {
		return contractOut(ContractStateRunning, &zero, mut)
	}
	poll(running(nil), 3) // 束 1（3 件）
	// 結び付かない確認の行（回収された確認）・判断点の実行・別の契約の実行の記録が間に入っても、束は切れない。
	other := f.insertRow(t, `INSERT INTO run (kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd)
		VALUES ('contract', 1, 1, 'x', 1, 'h', ?, ?, ?, 'interrupted', 1000000, 'impl', 0)`, formatTimestamp(c.cur), formatTimestamp(c.cur), formatTimestamp(c.cur))
	_ = other
	f.insertRow(t, `INSERT INTO run (kind, judgment, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd)
		VALUES ('judgment', 'J5', 1, 1, 'y', 1, 'h', ?, ?, ?, 'succeeded', 1000000, 'impl', 0)`, formatTimestamp(c.cur), formatTimestamp(c.cur), formatTimestamp(c.cur))
	poll(running(nil), 2)                                                 // 同じ束 1（5 件）
	poll(running(func(st *ContractStatus) { st.Summary = "changed" }), 1) // 変化のあった呼び出し（束を切る）
	poll(running(func(st *ContractStatus) { st.Summary = "changed" }), 4) // 束 2（4 件）
	poll(contractOut(ContractStateRunning, &two, func(st *ContractStatus) { st.Summary = "changed" }), 1)
	poll(contractOut(ContractStateRunning, &two, func(st *ContractStatus) { st.Summary = "changed" }), 2) // 束 3（2 件）
	f.client.queue = []ContractLaunchOutput{{Result: RunResultTimedOut, ErrorSummary: "timed out"}}
	minute++
	f.pollAt(t, c, minute)                                                                                // 失敗した確認（束を切る）
	poll(contractOut(ContractStateRunning, &two, func(st *ContractStatus) { st.Summary = "changed" }), 3) // 束 4（3 件）

	var bundles []int64
	for _, r := range f.runRows(t) {
		if r.marked {
			bundles = append(bundles, r.count)
		}
	}
	want := []int64{5, 4, 2, 3}
	if fmt.Sprint(bundles) != fmt.Sprint(want) {
		t.Fatalf("bundle counts = %v, want %v (rows=%+v)", bundles, want, f.runRows(t))
	}
	d, err := f.s.GetChallenge(context.Background(), f.cid)
	if err != nil {
		t.Fatal(err)
	}
	var total int
	for _, g := range d.ObservationGroups {
		total += g.Count
	}
	if len(d.ObservationGroups) != 4 || total != 14 {
		t.Fatalf("groups = %d total %d, want 4 groups and 14 checks", len(d.ObservationGroups), total)
	}
}

// 他の記録が指す行は、列ごとに、束の行へ寄せず残す（AC-18796131）。残った行が次の寄せる先になり、外部キーの違反は無い。
func TestObservationMerge_ReferencedRunsStayPerColumn(t *testing.T) {
	t.Parallel()
	cases := []struct {
		table, column string
		// seed は参照する記録を作る SQL（? は run の内部整数 ID。challenge は 1、契約の実行は 1）。
		seed string
	}{
		{"hold", "run_id", `INSERT INTO hold (challenge_id, question, from_status, raised_at, run_id) VALUES (1, 'q', 'in_progress', '2026-12-17T00:00:00Z', ?)`},
		{"activity", "run_id", `INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, run_id) VALUES ('2026-12-17T00:00:00Z', 'a', 'c', 'v', 'run', 'R', 'x', ?)`},
		{"slot", "run_id", `INSERT INTO slot (repo, provider, path, state, run_id) VALUES ('r', 'p', '/x', 'in_use', ?)`},
		{"run_artifact", "run_id", `INSERT INTO run_artifact (run_id, kind, ref) VALUES (?, 'pr', 'https://example.com/pull/9')`},
		{"supervisor_action", "run_id", `INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, findings, note, basis, result, created_at, run_id) VALUES (1, 1, 'k', '[]', 'n', 'b', 'executed', '2026-12-17T00:00:00Z', ?)`},
		{"contract_run", "start_run_id", `UPDATE contract_run SET start_run_id = ? WHERE id = 1`},
		{"run", "resumed_from_run_id", `UPDATE run SET resumed_from_run_id = ? WHERE id = 1`},
		{"occurrence", "run_id", `INSERT INTO occurrence (challenge_id, kind, outcome, source, created_at, run_id) VALUES (1, 'k', 'o', 's', '2026-12-17T00:00:00Z', ?)`},
		{"occurrence", "cause_run_id", `INSERT INTO hold (challenge_id, question, from_status, raised_at) VALUES (1, 'q', 'in_progress', '2026-12-17T00:00:00Z');
		INSERT INTO occurrence (challenge_id, kind, outcome, source, created_at, hold_id, cause_run_id) VALUES (1, 'k', 'o', 's', '2026-12-17T00:00:00Z', (SELECT MAX(id) FROM hold), ?)`},
		{"occurrence", "classified_run_id", `INSERT INTO hold (challenge_id, question, from_status, raised_at) VALUES (1, 'q', 'in_progress', '2026-12-17T00:00:00Z');
		INSERT INTO occurrence (challenge_id, kind, outcome, source, created_at, hold_id, classified_run_id) VALUES (1, 'k', 'o', 's', '2026-12-17T00:00:00Z', (SELECT MAX(id) FROM hold), ?)`},
		{"challenge", "reconcile_fetch_run_id", `UPDATE challenge SET reconcile_fetch_run_id = ? WHERE id = 1`},
	}
	for _, tc := range cases {
		t.Run(tc.table+"."+tc.column, func(t *testing.T) {
			f := newContractFixture(t)
			c := f.useClock(t)
			if _, err := f.start(t); err != nil {
				t.Fatal(err)
			}
			zero := 0.0
			f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &zero, nil)}
			f.pollAt(t, c, 1) // 束の行（R-2）
			// 2 回目の確認の最中に、確認の run（R-3）を指す記録ができる。
			f.client.onStatus = func() {
				for _, stmt := range strings.Split(tc.seed, ";\n") {
					args := []any{}
					if strings.Contains(stmt, "?") {
						args = append(args, 3)
					}
					if _, err := f.exec(stmt, args...); err != nil {
						t.Errorf("seed: %v", err)
					}
				}
			}
			f.pollAt(t, c, 2)
			f.client.onStatus = nil
			f.pollAt(t, c, 3) // 次の確認は、残った行へ寄る
			rows := f.runRows(t)
			if len(rows) != 3 || rows[1].count != 1 || rows[2].id != 3 || rows[2].count != 2 {
				t.Fatalf("rows = %+v, want the start, bundle R-2 (1) and the referenced R-3 which took the next check (2)", rows)
			}
			if n := f.count(t, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
				t.Fatalf("foreign key violations = %d, want 0", n)
			}
		})
	}
}

// 実物のスキーマで run を指す外部キーの列は、まとめない行の一覧（runReferenceColumns）の全部と一致する。
func TestObservationMerge_ReferenceColumnsMatchTheSchema(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	got := map[string]bool{}
	err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT m.name, p."from" FROM sqlite_master m, pragma_foreign_key_list(m.name) p WHERE m.type = 'table' AND p."table" = 'run'`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var table, col string
			if err := rows.Scan(&table, &col); err != nil {
				return err
			}
			got[table+"."+col] = true
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	got["challenge.reconcile_fetch_run_id"] = true // 外部キーの無い列
	want := map[string]bool{}
	for _, c := range runReferenceColumns {
		want[c[0]+"."+c[1]] = true
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("schema references = %v, want %v", got, want)
	}
}

func (f *contractFixture) pollErr(t *testing.T, c *mergeClock, minute int) ([]ContractRunReport, error) {
	t.Helper()
	c.at(minute)
	return f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.agent, ConnDecl: f.conn, Client: f.client, CycleID: f.cycle(t, 300), Reconcile: f.branches})
}

// 続く扱い（保留を立てる）が毎回エラーになっても、run の行は確認の回数に比例して増えず、エラーは呼び出し元へ返る
// （AC-1e7cf2ef・AC-4e7ac67c）。
func TestObservationMerge_FailingContinuationStillBundlesAndReturnsTheError(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	c := f.useClock(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`CREATE TRIGGER fail_hold BEFORE INSERT ON hold BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{waitingOut(&ContractRequestedAction{Kind: "approve", Decider: "human", Text: "どうぞ"}, nil)}
	for i := 1; i <= 10; i++ {
		if _, err := f.pollErr(t, c, i); err == nil {
			t.Fatalf("poll %d returned no error, want the continuation error", i)
		}
	}
	rows := f.runRows(t)
	if len(rows) > 3 || observedTotal(rows) < 9 {
		t.Fatalf("rows = %+v, want at most the start, the changed check and one bundle (9 or more bundled checks)", rows)
	}
}

// まとめる書き込みが失敗しても、確認の結果は成功のままで、表示される件数の合計は確認の回数と一致する（AC-4a252e86・AC-683d997d）。
func TestObservationMerge_FailingMergeKeepsRowsAndTheTotal(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	c := f.useClock(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`CREATE TRIGGER fail_merge BEFORE UPDATE OF observation_count ON run BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	zero := 0.0
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &zero, nil)}
	const n = 7
	for i := 1; i <= n; i++ {
		reps, err := f.pollErr(t, c, i)
		if err != nil || len(reps) != 1 || reps[0].Result != RunResultSucceeded {
			t.Fatalf("poll %d: reps=%+v err=%v, want one succeeded report", i, reps, err)
		}
		if got := f.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM run WHERE id = %d`, mustRunInt(t, reps[0].RunID))); got != 1 {
			t.Fatalf("the reported run %s is not in the store", reps[0].RunID)
		}
	}
	rows := f.runRows(t)
	if len(rows) != n+1 || observedTotal(rows) != n {
		t.Fatalf("rows = %d, bundled total = %d, want %d rows and a total of %d", len(rows), observedTotal(rows), n+1, n)
	}
	d, err := f.s.GetChallenge(context.Background(), f.cid)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.ObservationGroups) != 1 || d.ObservationGroups[0].Count != n {
		t.Fatalf("groups = %+v, want one group of %d", d.ObservationGroups, n)
	}
}

func mustRunInt(t *testing.T, id string) int64 {
	t.Helper()
	n, ok := parseRunID(id)
	if !ok {
		t.Fatalf("bad run id %q", id)
	}
	return n
}

// 寄せて消した確認の run の ID は、確認の報告・課題の詳細・runs の一覧に出ない（出る run の ID はすべてストアに在る。AC-f1585e0e）。
func TestObservationMerge_ReportedRunIDsExistInTheStore(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	c := f.useClock(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	observe := waitingOut(&ContractRequestedAction{Kind: "observe", Decider: "any", Text: "見ている"}, nil)
	f.client.queue = []ContractLaunchOutput{observe}
	f.client.resumeOut = observe
	exists := func(id string) {
		t.Helper()
		if got := f.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM run WHERE id = %d`, mustRunInt(t, id))); got != 1 {
			t.Fatalf("run %s is shown but not in the store", id)
		}
	}
	for i := 1; i <= 12; i++ {
		for _, rep := range f.pollAt(t, c, i) {
			exists(rep.RunID)
		}
	}
	d, err := f.s.GetChallenge(context.Background(), f.cid)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range d.ObservationGroups {
		exists(g.FirstRunID)
		exists(g.LastRunID)
		for _, id := range g.RunIDs {
			exists(id)
		}
	}
	for _, r := range d.Runs {
		exists(r.ID)
	}
	runs, err := f.s.ListRunsWithoutReap(context.Background(), RunListOptions{ChallengeID: &f.cid})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		exists(r.ID)
	}
}

// 確認の最中は終わっていない実行として見え、同じタスクの二重の起動を拒む（AC-98138aa6）。確認の最中にプロセスが止まって回収された確認は
// interrupted で閉じ、それまでの束の件数と時刻は変わらず、回収の後の確認は同じ束へ続く（AC-098ab30a・AC-55c99c9c）。
func TestObservationMerge_InFlightCheckIsOpenAndAReapedCheckKeepsTheBundle(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	c := f.useClock(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	zero := 0.0
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &zero, nil)}
	for i := 1; i <= 3; i++ {
		f.pollAt(t, c, i)
	}
	before := f.runRows(t)
	if len(before) != 2 || before[1].count != 3 {
		t.Fatalf("rows = %+v, want the start and a bundle of 3", before)
	}
	// 4 回目の確認の最中: 終わっていない実行が 1 つ見え、同じタスクの二重の起動は拒まれる（状態の確認を呼ばない）。
	statuses, oldStale := len(f.client.statuses), f.s.staleAfter
	f.client.onStatus = func() {
		if n := f.count(t, `SELECT COUNT(*) FROM run WHERE kind = 'contract' AND ended_at IS NULL AND result IS NULL`); n != 1 {
			t.Errorf("open runs during the check = %d, want 1", n)
		}
		f.client.onStatus = nil
		if _, err := f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.agent, ConnDecl: f.conn, Client: f.client, CycleID: f.cycle(t, 300), Reconcile: f.branches}); err != nil {
			t.Errorf("nested poll: %v", err)
		}
		// プロセスが止まったことにして、回収する。
		if _, err := f.exec(`UPDATE run SET pid = 0, heartbeat_at = '2020-01-01T00:00:00.000Z' WHERE kind = 'contract' AND ended_at IS NULL`); err != nil {
			t.Errorf("age: %v", err)
		}
		f.s.staleAfter = time.Nanosecond
		if err := f.s.ReapInterruptedRuns(context.Background()); err != nil {
			t.Errorf("reap: %v", err)
		}
	}
	f.pollAt(t, c, 4)
	if got := len(f.client.statuses) - statuses; got != 1 {
		t.Fatalf("status calls = %d, want 1 (the nested poll must be refused while the check is open)", got)
	}
	f.s.staleAfter = oldStale
	mid := f.runRows(t)
	if len(mid) != 3 || mid[1].count != 3 || mid[1].lastAt != before[1].lastAt {
		t.Fatalf("rows = %+v, want the bundle unchanged (3 checks, last %s) and the reaped row", mid, before[1].lastAt)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM run WHERE kind = 'contract' AND result = 'interrupted' AND contract_run_id IS NULL AND observation_unchanged = 0`); n != 1 {
		t.Fatalf("interrupted rows = %d, want 1", n)
	}
	f.pollAt(t, c, 5)
	f.pollAt(t, c, 6)
	end := f.runRows(t)
	var bundle mergeRunRow
	for _, r := range end {
		if r.marked {
			bundle = r
		}
	}
	if observedTotal(end) != 5 || bundle.id != before[1].id || bundle.count != 5 || bundle.lastAt != formatTimestamp(c.at(6)) {
		t.Fatalf("rows = %+v, want the same bundle R-%d to continue with 5 checks until minute 6", end, before[1].id)
	}
}

// 寄せる前の行（寄せない場合）と寄せた後の行で、差し戻しの指摘・添え書き・回答・戻した理由の「渡し済みか」と、実装枠の打ち切りの読みが
// 同じ答えになる（AC-309a9884・AC-b5846619・AC-abc04b33・AC-813aa51b）。渡す記録の時刻を、確認の前・確認と同じ時刻・確認の間・確認の後に動かして、
// 時刻が同じ境目も寄せない場合と比べる。
func TestObservationMerge_DeliveryAndBudgetReadsMatchTheUnmergedRows(t *testing.T) {
	t.Parallel()
	const checks = 4
	base := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	checkAt := func(i int) string { return formatTimestamp(base.Add(time.Duration(i) * time.Minute)) }
	// 記録の時刻: 0 秒〜(checks+1) 分を 30 秒刻み。
	var positions []time.Duration
	for sec := 0; sec <= (checks+1)*60; sec += 30 {
		positions = append(positions, time.Duration(sec)*time.Second)
	}
	type reads struct {
		lastID          int64
		sendBack        string
		rejection       string
		factsUnmet      string
		runOnOrAfter    bool
		implStopped     bool
		taskImplStopped bool
		j5LastRun       int64
		completionRun   int64
	}
	// 課題の単位（run.task_id が NULL）とタスクの単位（run.task_id が非 NULL）の両方で比べる。
	for _, scope := range []string{"challenge", "task"} {
		for _, withBudgetRun := range []string{"none", "before", "middle", "after"} {
			for _, pos := range positions {
				t.Run(fmt.Sprintf("%s/%s/%s", scope, withBudgetRun, pos), func(t *testing.T) {
					f := newContractFixture(t)
					at := formatTimestamp(base.Add(pos))
					if _, err := f.start(t); err != nil {
						t.Fatal(err)
					}
					if scope == "challenge" {
						f.exec2(t, `UPDATE run SET task_id = NULL`) // タスクを指さない委譲（課題の単位）にする
					}
					// start の run を過去にして、確認だけを比べの対象にする。
					f.exec2(t, `UPDATE run SET started_at = ?, ended_at = ? WHERE id = 1`, formatTimestamp(base.Add(-time.Hour)), formatTimestamp(base.Add(-time.Hour)))
					var planVersion int64
					var taskID sql.NullInt64
					if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
						return tx.QueryRow(`SELECT COALESCE(plan_version, 1), task_id FROM run WHERE id = 1`).Scan(&planVersion, &taskID)
					}); err != nil {
						t.Fatal(err)
					}
					if taskID.Valid != (scope == "task") {
						t.Fatalf("task_id of the start run valid = %v, want %v", taskID.Valid, scope == "task")
					}
					var taskPtr *int64
					if taskID.Valid {
						taskPtr = &taskID.Int64
					}
					insertCheck := func(i int) int64 {
						return f.insertRow(t, `INSERT INTO run (kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result,
						max_budget_usd, budget_bucket, cost_usd, cost_source, observation_unchanged, contract_run_id, plan_version, task_id)
						VALUES ('contract', 1, 1, ?, 1, 'h', ?, ?, ?, 'succeeded', 1000000, 'impl', 0, 'delta', 1, 1, ?, ?)`,
							fmt.Sprintf("s%d", i), checkAt(i), checkAt(i), checkAt(i), planVersion, taskID)
					}
					insertBudgetRun := func(i int) {
						f.insertRow(t, `INSERT INTO run (kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result,
						max_budget_usd, budget_bucket, cost_usd, plan_version, task_id)
						VALUES ('contract', 1, 1, 'b', 1, 'h', ?, ?, ?, 'budget_exhausted', 1000000, 'impl', 0, ?, ?)`,
							checkAt(i), checkAt(i), checkAt(i), planVersion, taskID)
					}
					var ids []int64
					for i := 1; i <= checks; i++ {
						if (withBudgetRun == "before" && i == 1) || (withBudgetRun == "middle" && i == 3) {
							insertBudgetRun(i)
						}
						ids = append(ids, insertCheck(i))
					}
					if withBudgetRun == "after" {
						insertBudgetRun(checks)
					}
					// 渡す記録（回答は最後の確認より前に答えた保留として置く）。
					cycleID := f.count(t, `SELECT MAX(id) FROM cycle`)
					f.insertRow(t, `INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, findings, note, basis, result, created_at, hand)
					VALUES (?, 1, 'k', '[]', 'NOTE', 'b', ?, ?, ?)`, cycleID, string(ActionExecuted), at, string(HandSendBack))
					if taskID.Valid {
						f.exec2(t, `UPDATE supervisor_action SET task_id = ?`, taskID.Int64)
					}
					f.insertRow(t, `INSERT INTO hold (challenge_id, question, from_status, raised_at, answer, answered_at, reason) VALUES (1, 'q', 'in_progress', ?, 'ANSWER', ?, ?)`,
						at, at, string(holdReasonFactsUnmet))
					f.insertRow(t, `INSERT INTO approval (challenge_id, kind, decision, reason, decided_at, target_version, actor, channel, verification)
					VALUES (1, 'completion', 'rejected', 'REASON', ?, 1, 'owner', 'terminal', 'tty')`, at)
					read := func(cur int64) reads {
						var r reads
						if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
							var err error
							if r.lastID, err = loadLastContractCommandID(context.Background(), tx, 1, taskPtr); err != nil {
								return err
							}
							if r.sendBack, err = loadUndeliveredSendBackNote(context.Background(), tx, 1, taskPtr); err != nil {
								return err
							}
							if r.rejection, err = loadCompletionRejectionAfterContract(context.Background(), tx, 1); err != nil {
								return err
							}
							if r.runOnOrAfter, err = runStartedOnOrAfter(context.Background(), tx, 1, "'contract'", at); err != nil {
								return err
							}
							sp, err := loadBucketSpend(context.Background(), tx, 1, planVersion)
							if err != nil {
								return err
							}
							r.implStopped = sp.ImplStopped
							if taskID.Valid {
								tsp, err := loadTaskBucketSpend(context.Background(), tx, taskID.Int64, planVersion)
								if err != nil {
									return err
								}
								r.taskImplStopped = tsp.ImplStopped
							}
							// 完了の検証が読む最後の委譲の実行（課題の単位・タスクの単位）と、引き取ったタスクの完了が成果物を付ける実行。
							lq, largs := j5LastDelegateRunQuery(1, nil)
							if err := tx.QueryRowContext(context.Background(), lq, largs...).Scan(&r.j5LastRun); err != nil {
								return err
							}
							if taskPtr != nil {
								lq, largs = j5LastDelegateRunQuery(1, taskPtr)
								if err := tx.QueryRowContext(context.Background(), lq, largs...).Scan(&r.j5LastRun); err != nil {
									return err
								}
								if r.completionRun, err = loadTakenOverTaskCompletionRunID(context.Background(), tx, 1, *taskPtr, "T"); err != nil {
									return err
								}
							}
							return nil
						}); err != nil {
							t.Fatal(err)
						}
						var err error
						if r.factsUnmet, err = f.s.undeliveredFactsUnmetAnswer(context.Background(), 1, taskPtr, formatRunID(cur)); err != nil {
							t.Fatal(err)
						}
						return r
					}
					// いまの確認は最後の行（まだ寄せていない）。それより前の確認は寄せ済みにして比べる。
					current := ids[len(ids)-1]
					unmerged := read(current)
					for _, id := range ids[:len(ids)-1] {
						if _, err := f.s.mergeObservationRun(context.Background(), id); err != nil {
							t.Fatal(err)
						}
					}
					if merged := read(current); merged != unmerged {
						t.Fatalf("reads after bundling = %+v, want the same as before %+v", merged, unmerged)
					}
					if _, err := f.s.mergeObservationRun(context.Background(), current); err != nil {
						t.Fatal(err)
					}
					// いまの確認も寄せた後（次の確認の前）。いまの確認を指す必要が無い読みだけを比べる。
					after := read(0)
					if after.lastID != unmerged.lastID || after.sendBack != unmerged.sendBack || after.rejection != unmerged.rejection ||
						after.runOnOrAfter != unmerged.runOnOrAfter || after.implStopped != unmerged.implStopped || after.taskImplStopped != unmerged.taskImplStopped ||
						after.j5LastRun != unmerged.j5LastRun || after.completionRun != unmerged.completionRun {
						t.Fatalf("reads after the last check was bundled = %+v, want the same as before %+v", after, unmerged)
					}
				})
			}
		}
	}
}

func (f *contractFixture) exec2(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := f.exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

// 複数の委譲を交互に確認しても、委譲ごとに 1 つの束になり、行数は確認の回数（10 回と 300 回）によらない（AC-837cc64c）。
func TestObservationMerge_InterleavedDelegationsKeepOneBundleEach(t *testing.T) {
	t.Parallel()
	var counts []int
	for _, n := range []int{10, 300} {
		f := newContractFixture(t)
		c := f.useClock(t)
		f.client.echoRunning = true
		f.client.uniqueRunIDs = true
		cid2 := f.newInProgress(t, "T2", "P2", planSpec(nil))
		if _, err := f.start(t); err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.StartContractDelegation(context.Background(), ContractStartInput{
			ChallengeID: cid2, ConnectorID: "tool", AgentDecl: f.agent, ConnDecl: f.conn, Client: f.client,
			CycleID: f.cycle(t, 300), MaxBudgetUSD: 5, Reconcile: f.branches,
		}); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= n; i++ {
			f.pollAt(t, c, i)
		}
		rows := f.runRows(t)
		counts = append(counts, len(rows))
		if observedTotal(rows) != int64(2*n) {
			t.Fatalf("n=%d: bundled total = %d, want %d (rows=%+v)", n, observedTotal(rows), 2*n, rows)
		}
	}
	if counts[0] != counts[1] {
		t.Fatalf("row counts for 10 and 300 checks = %v, want equal", counts)
	}
}

// 完了の検証が読む最後の委譲の実行（課題の単位・タスクの単位）と、引き取ったタスクの完了が成果物を付ける実行は、変化の無い確認を
// 束へまとめる前と後で同じ run を選ぶ。開始の行の後に確認を重ねた場合も、変化のあった行の後に確認を重ねた場合も、選ぶのは印の無い最後の行
// （束の行や確認の行ではない）。
func TestObservationMerge_LastDelegateSelectionMatchesBeforeAndAfterBundling(t *testing.T) {
	t.Parallel()
	for _, scope := range []string{"challenge", "task"} {
		for _, withChange := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/change=%v", scope, withChange), func(t *testing.T) {
				f := newContractFixture(t)
				if _, err := f.start(t); err != nil {
					t.Fatal(err)
				}
				if scope == "challenge" {
					f.exec2(t, `UPDATE run SET task_id = NULL`)
				}
				var contractRunID int64
				if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
					return tx.QueryRow(`SELECT contract_run_id FROM run WHERE id = 1`).Scan(&contractRunID)
				}); err != nil {
					t.Fatal(err)
				}
				base := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
				var checks []int64
				want := int64(1) // 開始の行
				for i := 1; i <= 5; i++ {
					if withChange && i == 3 {
						want = f.cloneContractRun(t, 1, contractRunID, false, base.Add(time.Duration(i)*time.Minute)) // 変化のあった行（印の無い）
						continue
					}
					checks = append(checks, f.cloneContractRun(t, 1, contractRunID, true, base.Add(time.Duration(i)*time.Minute)))
				}
				var taskPtr *int64
				var taskID sql.NullInt64
				if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
					return tx.QueryRow(`SELECT task_id FROM run WHERE id = 1`).Scan(&taskID)
				}); err != nil {
					t.Fatal(err)
				}
				if taskID.Valid {
					taskPtr = &taskID.Int64
				}
				read := func() (j5, complete int64) {
					if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
						q, args := j5LastDelegateRunQuery(1, taskPtr)
						if err := tx.QueryRowContext(context.Background(), q, args...).Scan(&j5); err != nil {
							return err
						}
						tid := int64(1)
						if taskPtr != nil {
							tid = *taskPtr
						}
						var err error
						complete, err = loadTakenOverTaskCompletionRunID(context.Background(), tx, 1, tid, "T")
						return err
					}); err != nil {
						t.Fatal(err)
					}
					return j5, complete
				}
				j5, complete := read()
				if j5 != want || complete != want {
					t.Fatalf("before bundling: j5 = %d, complete = %d, want both R-%d", j5, complete, want)
				}
				for _, id := range checks {
					if _, err := f.s.mergeObservationRun(context.Background(), id); err != nil {
						t.Fatal(err)
					}
				}
				if j5, complete = read(); j5 != want || complete != want {
					t.Fatalf("after bundling: j5 = %d, complete = %d, want both R-%d", j5, complete, want)
				}
			})
		}
	}
}
