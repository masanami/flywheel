package core

import (
	"context"
	"database/sql"
	"os"
	"strconv"
	"testing"
	"time"
)

// 回収（interrupted への閉じ）で、契約の start 以外のコマンド（status・resume・approve・cancel）の run の費用を 0 にする。
// 2 つの経路（ReapInterruptedRuns・closeDeadHolderRuns）の両方で、start の途中・契約以外の run は上限額のまま。

// reapedRunCase は、回収の前に開いた run を 1 つ作り、回収後に期待する費用と出所を返す。
type reapedRunCase struct {
	name string
	// open は challenge cid（整数 ID）に、回収の対象になる開いた run を 1 つ作る（cycleInt はその run の周）。
	// status は f.cid（C-1）の契約の run を要るので、cid が f.cid のときだけ使う。
	open       func(t *testing.T, f *contractFixture, cid, cycleInt int64) int64
	wantCost   int64
	wantSource string
}

const reapedMaxUSD = 5

func reapedRunCases() []reapedRunCase {
	return []reapedRunCase{
		{
			// status・resume・approve・cancel の run は、記録の前では見分けが付かない（どれも既存の契約の run があるときに開く
			// 契約の run で、contract_run_id は終わりの記録で入れる）ので、1 つの形で固定する。
			name: "contract command other than start (status/resume/cancel)",
			open: func(t *testing.T, f *contractFixture, cid, cycleInt int64) int64 {
				t.Helper()
				if _, err := f.start(t); err != nil {
					t.Fatal(err)
				}
				sid, _ := newLowercaseUUIDv4()
				// 既存の契約の run へのコマンドの run は、その契約の run のタスクに結び付けて開く（contract_delegate_after.go）。
				var taskID sql.NullInt64
				if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
					return tx.QueryRow(`SELECT task_id FROM contract_run WHERE challenge_id = ?`, cid).Scan(&taskID)
				}); err != nil {
					t.Fatal(err)
				}
				var taskPtr *int64
				if taskID.Valid {
					taskPtr = &taskID.Int64
				}
				id, err := f.s.beginContractRunForTask(context.Background(), cid, &cycleInt, nil, sid, usdToMicros(reapedMaxUSD), false, taskPtr, nil)
				if err != nil {
					t.Fatal(err)
				}
				return id
			},
			wantCost: 0, wantSource: "delta",
		},
		{
			name: "contract start interrupted before its contract_run exists",
			open: func(t *testing.T, f *contractFixture, cid, cycleInt int64) int64 {
				t.Helper()
				return openContractStartRun(t, f, cid, cycleInt)
			},
			wantCost: usdToMicros(reapedMaxUSD), wantSource: "unknown",
		},
		{
			// 再委譲の start: 先の契約の run は終わっている（開始の時点で開いていた契約の run が無い）ので、start として上限額。
			name: "contract start after the earlier contract_run has ended",
			open: func(t *testing.T, f *contractFixture, cid, cycleInt int64) int64 {
				t.Helper()
				if _, err := f.start(t); err != nil {
					t.Fatal(err)
				}
				endContractRunsForTest(t, f, cid)
				return openContractStartRun(t, f, cid, cycleInt)
			},
			wantCost: usdToMicros(reapedMaxUSD), wantSource: "unknown",
		},
		{
			// 開いた契約の run がある課題でも、契約以外の run（判断の呼び出し）は上限額。
			name: "non-contract run beside an open contract run",
			open: func(t *testing.T, f *contractFixture, cid, cycleInt int64) int64 {
				t.Helper()
				if _, err := f.start(t); err != nil {
					t.Fatal(err)
				}
				return openJudgmentRunBesideContract(t, f, cid, cycleInt)
			},
			wantCost: usdToMicros(reapedMaxUSD), wantSource: "unknown",
		},
		{
			// 同じタスクの契約の run が開いている（レビュー待ちなど）間の判断の run（J5）。タスクが同じでも kind が契約でなければ上限額。
			name: "non-contract run of the same task beside an open contract run",
			open: func(t *testing.T, f *contractFixture, cid, cycleInt int64) int64 {
				t.Helper()
				if _, err := f.start(t); err != nil {
					t.Fatal(err)
				}
				task := taskIntOfChallenge(t, f, cid)
				return insertOpenJudgmentRun(t, f, cid, cycleInt, &task, judgmentJ5, "44444444-4444-4444-4444-444444444444")
			},
			wantCost: usdToMicros(reapedMaxUSD), wantSource: "unknown",
		},
	}
}

// taskIntOfChallenge は課題 cid の（唯一の）タスクの整数 ID。
func taskIntOfChallenge(t *testing.T, f *contractFixture, cid int64) int64 {
	t.Helper()
	var id int64
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT id FROM task WHERE challenge_id = ? ORDER BY id LIMIT 1`, cid).Scan(&id)
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

// openContractStartRun は、実際の start と同じく、課題のタスクに結び付けて契約の start の run を開く（契約の run はまだ無い）。
func openContractStartRun(t *testing.T, f *contractFixture, cid, cycleInt int64) int64 {
	t.Helper()
	task := taskIntOfChallenge(t, f, cid)
	sid, _ := newLowercaseUUIDv4()
	id, err := f.s.beginContractRunForTask(context.Background(), cid, &cycleInt, nil, sid, usdToMicros(reapedMaxUSD), true, &task, nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// endContractRunsForTest は課題 cid の契約の run を、いまより前に終わった記録にする。
func endContractRunsForTest(t *testing.T, f *contractFixture, cid int64) {
	t.Helper()
	if _, err := f.exec(`UPDATE contract_run SET ended_at = '2020-01-01T00:00:00.000Z' WHERE challenge_id = ?`, cid); err != nil {
		t.Fatal(err)
	}
}

// reapPath は、止まった run を閉じる 2 つの経路。kill は開いた run を「回収の対象」にして回収を 1 回実行する。
type reapPath struct {
	name string
	kill func(t *testing.T, f *contractFixture, cycleInt int64)
}

func reapPaths() []reapPath {
	return []reapPath{
		{
			name: "ReapInterruptedRuns",
			kill: func(t *testing.T, f *contractFixture, _ int64) {
				t.Helper()
				// このホストの pid 0（生きていない）で、心拍が古い run を回収の対象にする。
				if _, err := f.exec(`UPDATE run SET pid = 0, heartbeat_at = '2020-01-01T00:00:00.000Z' WHERE result IS NULL`); err != nil {
					t.Fatal(err)
				}
				f.s.staleAfter = time.Nanosecond
				defer func() { f.s.staleAfter = 0 }()
				if err := f.s.ReapInterruptedRuns(context.Background()); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "closeDeadHolderRuns",
			kill: func(t *testing.T, f *contractFixture, cycleInt int64) {
				t.Helper()
				if _, err := f.exec(`UPDATE run SET pid = 4242, host = 'dead-host' WHERE result IS NULL`); err != nil {
					t.Fatal(err)
				}
				if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
					return f.s.closeDeadHolderRuns(context.Background(), tx, cycleInt, 4242, "dead-host", f.s.currentTime())
				}); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
}

type reapedRunRow struct {
	result string
	cost   sql.NullInt64
	source sql.NullString
}

func (f *contractFixture) reapedRun(t *testing.T, runID int64) reapedRunRow {
	t.Helper()
	var r reapedRunRow
	err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COALESCE(result, ''), cost_usd, cost_source FROM run WHERE id = ?`, runID).Scan(&r.result, &r.cost, &r.source)
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func assertReapedRun(t *testing.T, f *contractFixture, runID int64, wantCost int64, wantSource string) {
	t.Helper()
	got := f.reapedRun(t, runID)
	if got.result != string(RunResultInterrupted) {
		t.Errorf("run %d result = %q, want interrupted", runID, got.result)
	}
	if !got.cost.Valid || got.cost.Int64 != wantCost {
		t.Errorf("run %d cost_usd = %v, want %d", runID, got.cost, wantCost)
	}
	if !got.source.Valid || got.source.String != wantSource {
		t.Errorf("run %d cost_source = %v, want %q", runID, got.source, wantSource)
	}
}

func cycleIntForTest(t *testing.T, f *contractFixture) int64 {
	t.Helper()
	n, ok := parseCycleID(f.cycle(t, 300))
	if !ok {
		t.Fatal("parseCycleID")
	}
	return n
}

// 契約の start 以外の run は費用 0、start の途中の run と契約以外の run は上限額（出所 unknown）。2 つの経路のそれぞれで固定する。
func TestReapedRunCost_ContractNonStartIsZeroOthersKeepTheMaxBudget(t *testing.T) {
	t.Parallel()
	for _, p := range reapPaths() {
		for _, c := range reapedRunCases() {
			t.Run(p.name+"/"+c.name, func(t *testing.T) {
				f := newContractFixture(t)
				cycleInt := cycleIntForTest(t, f)
				cid, _ := parseChallengeID(f.cid)
				runID := c.open(t, f, cid, cycleInt)
				p.kill(t, f, cycleInt)
				assertReapedRun(t, f, runID, c.wantCost, c.wantSource)
			})
		}
	}
}

// 1 回の回収で複数の run を閉じるときは、1 件ずつ見分ける（status の run だけが 0 になり、同じ回収の start の途中・契約以外の run は上限額）。
func TestReapedRunCost_EachRunInOneReapIsJudgedSeparately(t *testing.T) {
	t.Parallel()
	for _, p := range reapPaths() {
		t.Run(p.name, func(t *testing.T) {
			f := newContractFixture(t)
			cycleInt := cycleIntForTest(t, f)
			cases := reapedRunCases()
			c1, _ := parseChallengeID(f.cid)
			c2, _ := parseChallengeID(f.newInProgress(t, "T2", "P2", planSpec(nil)))
			c3, _ := parseChallengeID(f.newInProgress(t, "T3", "P2", planSpec(nil)))
			ids := []int64{
				cases[0].open(t, f, c1, cycleInt),                 // C-1: start 済みの契約の run と、その status の run
				cases[1].open(t, f, c2, cycleInt),                 // C-2: start の途中の run
				openJudgmentRunBesideContract(t, f, c3, cycleInt), // C-3: 契約以外の run
			}
			p.kill(t, f, cycleInt)
			wants := []reapedRunCase{cases[0], cases[1], {wantCost: usdToMicros(reapedMaxUSD), wantSource: "unknown"}}
			for i, c := range wants {
				assertReapedRun(t, f, ids[i], c.wantCost, c.wantSource)
			}
		})
	}
}

// 同じ課題の別のタスク（T1）の契約の run が開いている間に開いた、T2 の start の run は、start として上限額（出所 unknown）。
// 先に始まった開いた契約の run を、同じタスクのものだけで数えること、終わった契約の run を数えないことを固定する。
func TestReapedRunCost_StartOfAnotherTaskBesideAnOpenContractRunKeepsTheMaxBudget(t *testing.T) {
	t.Parallel()
	for _, p := range reapPaths() {
		t.Run(p.name, func(t *testing.T) {
			f := newMultiFixture(t, 2)
			id := f.newMulti(t, "two tasks", "P1", true, multiTask{key: "a"}, multiTask{key: "b"})
			cid, _ := parseChallengeID(id)
			f.runDelegationStage(t, nil) // a・b の契約の run を開く
			a, b := f.taskIDInt(t, id, "a"), f.taskIDInt(t, id, "b")
			if _, err := f.exec(`UPDATE contract_run SET ended_at = '2020-01-01T00:00:00.000Z' WHERE task_id = ?`, b); err != nil {
				t.Fatal(err)
			}
			if n := f.count(t, `SELECT COUNT(*) FROM contract_run WHERE task_id = `+strconv.FormatInt(a, 10)+` AND ended_at IS NULL`); n != 1 {
				t.Fatalf("open contract runs of task a = %d, want 1", n)
			}
			// 開いている run（a・b の start の run）は、先に終えてから b の start を開く。
			if _, err := f.exec(`UPDATE run SET ended_at = '2020-01-01T00:00:00.000Z', result = 'succeeded', cost_usd = 0, cost_source = 'delta' WHERE result IS NULL`); err != nil {
				t.Fatal(err)
			}
			cycleInt := cycleIntForTest(t, f)
			sid, _ := newLowercaseUUIDv4()
			runID, err := f.s.beginContractRunForTask(context.Background(), cid, &cycleInt, nil, sid, usdToMicros(reapedMaxUSD), true, &b, nil)
			if err != nil {
				t.Fatal(err)
			}
			p.kill(t, f, cycleInt)
			assertReapedRun(t, f, runID, usdToMicros(reapedMaxUSD), "unknown")
		})
	}
}

func openJudgmentRunBesideContract(t *testing.T, f *contractFixture, cid, cycleInt int64) int64 {
	t.Helper()
	return insertOpenJudgmentRun(t, f, cid, cycleInt, nil, judgmentJ1, "33333333-3333-3333-3333-333333333333")
}

// insertOpenJudgmentRun は終わっていない判断の run を 1 つ作る（taskID が非 nil ならそのタスクに結び付ける）。
func insertOpenJudgmentRun(t *testing.T, f *contractFixture, cid, cycleInt int64, taskID *int64, point judgmentPoint, sessionID string) int64 {
	t.Helper()
	host, _ := os.Hostname()
	now := f.s.currentTime()
	row, err := insertRunForTest(t, f.s, cid, insertRunInput{
		CycleID: &cycleInt, Kind: runKindJudgment, Judgment: point, ChallengeVersion: 1,
		SessionID: sessionID, PID: 1, Host: host, TaskID: taskID,
		HeartbeatAt: now, StartedAt: now, MaxBudgetUSD: usdToMicros(reapedMaxUSD), BudgetBucket: budgetBucketJudgment,
	})
	if err != nil {
		t.Fatal(err)
	}
	id, ok := parseRunID(row.ID)
	if !ok {
		t.Fatalf("parseRunID(%q)", row.ID)
	}
	return id
}

// 費用 0 で閉じた status の run の後に、次の状態の確認が累計を差分として取り込む。二重に数えず、契約の run の累計と run の費用の合計が一致する。
func TestReapedRunCost_NextStatusPicksUpTheCumulativeCostOnceAfterAReapedStatusRun(t *testing.T) {
	t.Parallel()
	for _, p := range reapPaths() {
		t.Run(p.name, func(t *testing.T) {
			f := newContractFixture(t)
			cycleInt := cycleIntForTest(t, f)
			cid, _ := parseChallengeID(f.cid)
			runID := reapedRunCases()[0].open(t, f, cid, cycleInt)
			p.kill(t, f, cycleInt)
			assertReapedRun(t, f, runID, 0, "delta")

			cost := 0.7
			f.client.queue = []ContractLaunchOutput{contractOut(ContractStateRunning, &cost, nil)}
			f.poll(t)

			if _, _, got, _ := f.contractRow(t); got != usdToMicros(cost) {
				t.Fatalf("contract_run cost_usd = %d, want %d", got, usdToMicros(cost))
			}
			if got := f.count(t, `SELECT COALESCE(SUM(cost_usd), 0) FROM run WHERE kind = 'contract'`); got != usdToMicros(cost) {
				t.Fatalf("sum of contract run costs = %d, want %d (counted once; the reaped status run adds 0)", got, usdToMicros(cost))
			}
		})
	}
}
