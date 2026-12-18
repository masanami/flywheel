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
	f.poll(t) // start の直後も running で、成果物のハッシュも start が書いているので、最初の確認から変化なし
	f.poll(t)
	f.poll(t)
	rows := f.contractRunRows(t)
	var marked int
	for _, r := range rows[1:] { // 先頭は start の行
		if r.unchanged == 1 {
			marked++ // 束の行 1 つ（3 回の確認は 1 行へ寄る。件数は下で確かめる）
			if r.output.Valid {
				t.Fatalf("run %s output = %q, want NULL for an unchanged observation", r.id, r.output.String)
			}
			if !r.cost.Valid || r.cost.Int64 != 0 {
				t.Fatalf("run %s cost = %v, want a recorded 0 (not unknown)", r.id, r.cost)
			}
		}
	}
	if marked != 1 || len(rows) != 2 {
		t.Fatalf("marked rows = %d of %d rows, want one bundle row after the start (rows=%+v)", marked, len(rows), rows)
	}
	if n := f.count(t, `SELECT SUM(observation_count) FROM run WHERE observation_unchanged = 1`); n != 3 {
		t.Fatalf("bundled checks = %d, want 3", n)
	}
	if rows[0].unchanged != 0 || !rows[0].output.Valid {
		t.Fatalf("start row must stay unmarked and keep its output: %+v", rows[0])
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE entity = 'run' AND action LIKE 'contract\_%' ESCAPE '\'`); n != 1 {
		t.Fatalf("contract activities = %d, want 1 (the start only)", n)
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
	// 状態は running のままで、要約だけが変わった: 状態の変化とは記録しない。
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_state_change'`); n != 0 {
		t.Fatalf("state change activities = %d, want 0 (the state did not change)", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_update'`); n != 1 {
		t.Fatalf("update activities = %d, want 1 (the summary changed)", n)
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
	if len(rows) != 3 || rows[1].unchanged != 0 || rows[2].unchanged != 1 {
		t.Fatalf("rows = %+v, want [start, changed, one bundle of the two unchanged checks]", rows)
	}
	if n := f.count(t, `SELECT observation_count FROM run WHERE observation_unchanged = 1`); n != 2 {
		t.Fatalf("bundled checks = %d, want 2", n)
	}
	for _, id := range []string{"R-3", "R-4"} { // 寄せて消した確認の記録のディレクトリも、変化の無い確認として消えている
		if _, err := os.Stat(runDirPath(f.s.workspace, id)); !os.IsNotExist(err) {
			t.Fatalf("run dir of %s still exists (err=%v)", id, err)
		}
	}
}

// 移行前からの委譲（成果物のハッシュが NULL）の最初の確認は、成果物があれば増えた可能性があるので変化ありとして全文を残し、
// 成果物が無ければ変化なしとして印を付ける。
func TestPollContractRuns_LegacyNullFingerprintFirstCheck(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		withArtifacts bool
		wantUnchanged int64
	}{
		{"artifacts present", true, 0},
		{"no artifacts", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newContractFixture(t)
			if _, err := f.start(t); err != nil {
				t.Fatal(err)
			}
			if _, err := f.exec(`UPDATE contract_run SET artifact_fp = NULL`); err != nil {
				t.Fatal(err)
			}
			zero := 0.0
			mod := func(st *ContractStatus) {
				if tc.withArtifacts {
					st.Artifacts = []ContractArtifact{{Kind: "pr", Ref: "https://example.com/pull/1"}}
				}
			}
			f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &zero, mod)}
			f.poll(t)
			rows := f.contractRunRows(t)
			if len(rows) != 2 || rows[1].unchanged != tc.wantUnchanged {
				t.Fatalf("rows = %+v, want second row unchanged=%d", rows, tc.wantUnchanged)
			}
			if tc.wantUnchanged == 0 && (!rows[1].output.Valid || rows[1].output.String == "") {
				t.Fatalf("output of changed first check was dropped: %+v", rows[1])
			}
		})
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

// 状態が実際に変わったときだけ contract_state_change を残し、変化の無い確認は何も残さない。
func TestPollContractRuns_StateChangeIsRecordedOnlyWhenTheStateChanges(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	f.client.queue = []ContractLaunchOutput{
		contractOut(ContractStateRunning, nil, nil), contractOut(ContractStateWaiting, nil, func(st *ContractStatus) {
			st.RequestedAction = &ContractRequestedAction{Kind: "observe", Decider: "any", Text: "見ている"}
		}),
	}
	f.poll(t)
	f.poll(t)
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_state_change' AND json_extract("after", '$.state_before') = 'running' AND json_extract("after", '$.state') = 'waiting'`); n != 1 {
		t.Fatalf("state change activities running->waiting = %d, want 1", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_state_change'`); n != 1 {
		t.Fatalf("state change activities = %d, want 1", n)
	}
}

// 観測の待ちで status と答え無しの resume が数百回交互に続いても、変化の無い呼び出しは出力・作業ログを残さず、委譲ごとに 1 つの束になる。
// 人の回答で呼ぶ resume は従来どおり出来事として残る（autoObservation を持たない）。
func TestPollContractRuns_ObserveWaitStatusAndResumeLoopIsMarkedAndGrouped(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	observe := waitingOut(&ContractRequestedAction{Kind: "observe", Decider: "any", Text: "見ている"}, nil)
	f.client.queue = []ContractLaunchOutput{observe}
	f.client.resumeOut = observe
	f.poll(t) // 初めて observe を読む（running -> waiting。出来事が 1 件）
	const rounds = 300
	for i := 0; i < rounds; i++ {
		f.poll(t)
	}
	if got := len(f.client.resumes); got != rounds {
		t.Fatalf("resumes = %d, want %d", got, rounds)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_resume'`); n != 0 {
		t.Fatalf("contract_resume activities = %d, want 0 for resumes without an answer that changed nothing", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_state_change'`); n != 1 {
		t.Fatalf("state change activities = %d, want 1", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM run WHERE kind = 'contract' AND observation_unchanged = 1`); n != 1 {
		t.Fatalf("marked rows = %d, want 1 (every status and resume check is bundled into one row)", n)
	}
	if n := f.count(t, `SELECT SUM(observation_count) FROM run WHERE kind = 'contract' AND observation_unchanged = 1`); n != 2*rounds {
		t.Fatalf("bundled checks = %d, want %d (status and resume of every round)", n, 2*rounds)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM run WHERE observation_unchanged = 1 AND output IS NOT NULL`); n != 0 {
		t.Fatalf("marked runs keeping their output = %d, want 0", n)
	}
	d, err := f.s.GetChallenge(context.Background(), f.cid)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.ObservationGroups) != 1 || d.ObservationGroups[0].Count != 2*rounds {
		t.Fatalf("groups = %+v, want one group of %d", d.ObservationGroups, 2*rounds)
	}
}

// 引き取ったタスクの完了が PR の成果物を付ける run は、印付きの確認の行（課題の詳細から束に隠れ、出力が空）ではなく、印の無い最後の run にする。
func TestCompleteTakenOverTask_PRArtifactGoesToAnUnmarkedRun(t *testing.T) {
	t.Parallel()
	f, _ := failedFlowRun(t)
	f.answerOption(t, "takeover", "")
	startRun := f.count(t, `SELECT start_run_id FROM contract_run`)
	cr := f.count(t, `SELECT id FROM contract_run`)
	marked := f.cloneContractRun(t, startRun, cr, true, time.Now().Add(time.Hour))
	if _, err := f.s.CompleteTakenOverTask(context.Background(), ChannelCLI, "T-1", testPRURL, nil); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM run_artifact WHERE kind = 'pr' AND run_id = %d`, marked)); n != 0 {
		t.Fatalf("PR artifacts on the marked run = %d, want 0", n)
	}
	if n := f.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM run_artifact WHERE kind = 'pr' AND run_id = %d`, startRun)); n != 1 {
		t.Fatalf("PR artifacts on the unmarked last run = %d, want 1", n)
	}
}

// 契約の run の記録が失敗しても、run は errored で閉じ、失敗の出来事（contract_command_failed）が作業ログに残る。
func TestPollContractRuns_RecordFailureStillLeavesAFailureEvent(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	if _, err := f.exec(`CREATE TRIGGER fail_contract_update BEFORE UPDATE ON contract_run BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	zero := 0.0
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &zero, func(st *ContractStatus) { st.Summary = "changed" })}
	_, _ = f.s.PollContractRuns(context.Background(), ContractPollInput{AgentDecl: f.pinned(), ConnDecl: f.conn, Client: f.client, CycleID: f.cycle(t, 300), Reconcile: f.branches})
	if n := f.count(t, `SELECT COUNT(*) FROM run WHERE kind = 'contract' AND result = 'errored' AND error LIKE 'contract record failed%'`); n != 1 {
		t.Fatalf("errored runs = %d, want 1", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM activity WHERE action = 'contract_command_failed' AND json_extract("after", '$.error') LIKE 'contract record failed%'`); n != 1 {
		t.Fatalf("failure events = %d, want 1", n)
	}
}

// 束を開く問い合わせ（ObservationGroup）は、その束に束ねた印付きの確認だけを、件数どおりに返す。
func TestListRuns_ObservationGroupReturnsExactlyTheBundledChecks(t *testing.T) {
	t.Parallel()
	f := newContractFixture(t)
	if _, err := f.start(t); err != nil {
		t.Fatal(err)
	}
	zero := 0.0
	f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &zero, nil)}
	for i := 0; i < 5; i++ {
		f.poll(t)
	}
	d, err := f.s.GetChallenge(context.Background(), f.cid)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.ObservationGroups) != 1 {
		t.Fatalf("groups = %+v, want 1", d.ObservationGroups)
	}
	g := d.ObservationGroups[0]
	runs, err := f.s.ListRunsWithoutReap(context.Background(), RunListOptions{ChallengeID: &f.cid,
		ObservationGroup: &RunObservationRange{FirstRunID: g.FirstRunID, LastRunID: g.LastRunID, ContractRunID: g.ContractRunID, TaskID: g.TaskID}})
	if err != nil {
		t.Fatal(err)
	}
	// 5 回の確認は束の行 1 つへ寄るので、開くと束の行 1 つが返り、その件数が束の件数になる。
	var opened int
	for _, r := range runs {
		opened += r.ObservationCount
	}
	if len(runs) != 1 || opened != g.Count || g.Count != 5 {
		t.Fatalf("opened runs = %d (checks %d), group count = %d, want one row of 5 checks", len(runs), opened, g.Count)
	}
	for _, r := range runs {
		if !r.ObservationUnchanged || r.CostUSD == nil {
			t.Fatalf("opened run %+v, want a marked run with a recorded cost", r)
		}
	}
}
