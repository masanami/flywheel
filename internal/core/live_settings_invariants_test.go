package core

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// ctxWatchDelegator は fakeDelegator を包み、起動の入力と、起動が返った時点の実行のコンテキストの状態（中止されていれば非 nil）を記録する。
type ctxWatchDelegator struct {
	inner *fakeDelegator
	mu    sync.Mutex
	errs  []error
}

func (w *ctxWatchDelegator) InvokeDelegation(ctx context.Context, in DelegateLaunchInput) (JudgmentLaunchOutput, error) {
	out, err := w.inner.InvokeDelegation(ctx, in)
	w.mu.Lock()
	w.errs = append(w.errs, ctx.Err())
	w.mu.Unlock()
	return out, err
}

// 5 つの設定をすべて、動いている実行の最中に変えても、その実行は中止されず終わりまで進んで結果が記録され、
// 渡した上限額・承認のときの計画の本文と枠・済んだ判断の記録は変わらない
// （docs/features/settings-apply-to-running-cycle.md §共通の決まり。AC-d6072b1e・AC-bbf8e4a2・AC-84928227・AC-594e2d37）。
// 中止が送られないことは、偽の委譲先が受けた呼び出しが起動の 1 件だけ（起動の入力は中止の経路を持たない）で、
// 起動が返った後に run が成功で記録されていることで示す。
func TestLiveSettings_ChangingAllFiveWhileARunIsInFlightLeavesTheRunAndTheRecordsAlone(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	id := f.newInProgress(t, "t", "P2", planWithTasks(taskWithImpl("t1", ptrUSD(40))))
	pinAgentKeys(t, f.s.Workspace(), map[string]any{
		"autonomy": "standard", "auto_cycle": true, "cycle_budget_usd": 300.0, "max_run_budget_usd": 100.0,
		"size_budgets_usd": map[string]any{"S": map[string]any{"impl": 20.0, "review": 10.0}, "M": map[string]any{"impl": 50.0, "review": 30.0}, "L": map[string]any{"impl": 100.0, "review": 40.0}},
	})
	cid, _ := parseChallengeID(id)
	// 済んだ判断（終わった判断の run）を 1 件用意し、その中身を変更の前後で比べる。
	now := time.Now()
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		rid, err := insertRun(context.Background(), tx, cid, insertRunInput{Kind: runKindJudgment, Judgment: JudgmentJ5, ChallengeVersion: 1, SessionID: "11111111-1111-4111-8111-111111111111",
			PID: 1, Host: "h", HeartbeatAt: now, StartedAt: now, MaxBudgetUSD: 1, BudgetBucket: budgetBucketJudgment})
		if err != nil {
			return err
		}
		n, ok := parseRunID(rid.ID)
		if !ok {
			return fmt.Errorf("bad run id %q", rid.ID)
		}
		_, err = tx.Exec(`UPDATE run SET result = 'succeeded', ended_at = ?, cost_usd = 1000000 WHERE id = ?`, now.UTC().Format("2006-01-02T15:04:05.000Z"), n)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	snapshot := func() (plan string, impl, review int64, judgments string) {
		t.Helper()
		if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
			if err := tx.QueryRow(`SELECT body FROM task_plan WHERE challenge_id = ? AND version = 1`, cid).Scan(&plan); err != nil {
				return err
			}
			if err := tx.QueryRow(`SELECT COALESCE(budget_impl_micros, -1), COALESCE(budget_review_micros, -1) FROM task WHERE challenge_id = ?`, cid).Scan(&impl, &review); err != nil {
				return err
			}
			rows, err := tx.Query(`SELECT id, result, ended_at, cost_usd, max_budget_usd FROM run WHERE kind = 'judgment' ORDER BY id`)
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var id, res, ended, cost, maxb sql.NullString
				if err := rows.Scan(&id, &res, &ended, &cost, &maxb); err != nil {
					return err
				}
				judgments += fmt.Sprintf("%v|%v|%v|%v|%v;", id.String, res.String, ended.String, cost.String, maxb.String)
			}
			return rows.Err()
		}); err != nil {
			t.Fatal(err)
		}
		return
	}
	plan0, impl0, review0, judg0 := snapshot()

	changed := false
	f.deleg.onInvoke = func(DelegateLaunchInput) {
		on, mode := false, AutonomyCautious
		cyc, run := 30.0, 20.0
		if _, err := f.s.UpdateSettings(context.Background(), nil, SettingsUpdate{
			AutoCycle: &on, CycleBudgetUSD: &cyc, MaxRunBudgetUSD: &run, Autonomy: &mode,
			SizeBudgets: []SizeBudgetEdit{{Size: "M", Kind: "impl", USD: 5}},
		}, settingsAtt(t)); err != nil {
			t.Errorf("UpdateSettings: %v", err)
			return
		}
		changed = true
	}
	watch := &ctxWatchDelegator{inner: f.deleg}
	in := f.input(f.cycle(t, 300), &id)
	in.Delegate = watch
	res, err := f.s.RunDelegation(context.Background(), in)
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("run: res = %+v err = %v, want one started item", res, err)
	}
	if !changed {
		t.Fatal("the settings were not changed while the run was in flight")
	}
	if judg0 == "" {
		t.Fatal("no judgment run was seeded")
	}
	if len(watch.errs) != 1 || watch.errs[0] != nil {
		t.Errorf("context state when the launch returned = %v, want one nil (the run was never cancelled)", watch.errs)
	}
	launched := f.deleg.launched()
	if len(launched) != 1 {
		t.Fatalf("delegate calls = %d, want exactly the one launch (no cancel)", len(launched))
	}
	if launched[0].MaxBudgetUSD != 40 {
		t.Errorf("limit handed to the run = %v, want the frame's 40 (not the lowered run limit)", launched[0].MaxBudgetUSD)
	}
	runs := f.delegateRuns(t)
	if len(runs) != 1 || runs[0].Result != f.deleg.result.Result {
		t.Fatalf("delegate runs = %+v, want one run recorded with the result the run returned", runs)
	}
	plan1, impl1, review1, judg1 := snapshot()
	if !reflect.DeepEqual([]any{plan0, impl0, review0, judg0}, []any{plan1, impl1, review1, judg1}) {
		t.Errorf("records changed: plan %q→%q impl %d→%d review %d→%d judgments %q→%q", plan0, plan1, impl0, impl1, review0, review1, judg0, judg1)
	}
}

// 宣言を壊したときは最後に読めた値で、直したときは直した値で、同じサイクルの次の起動が動く
// （1 回の実行の上限。AC-6010cac7・AC-ea29c560。ほかの設定と 3 通りの壊し方は TestLiveDeclaration_FiveFieldsFourWays が見る）。
func TestLiveSettings_BreakingAndRepairingTheDeclarationDrivesTheNextLaunchesOfTheSameCycle(t *testing.T) {
	t.Parallel()
	breakages := map[string]string{"truncated json": `{"cycle_budget_usd": `, "zero cycle budget": `{"cycle_budget_usd": 0}`, "unknown key": `{"no_such_key": 1}`}
	for name, broken := range breakages {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDelegateFixture(t)
			f.agent.MaxRunBudgetUSD = 15 // サイクルの始めの値（枠 100 には足りない）
			plan := planWithTasks(taskWithImpl("t1", ptrUSD(100)))
			a, b, c := f.newInProgress(t, "a", "P2", plan), f.newInProgress(t, "b", "P2", plan), f.newInProgress(t, "c", "P2", plan)
			cycle := f.cycle(t, 300)
			launch := func(id string) (*DelegateResult, error) {
				return f.s.RunDelegation(context.Background(), f.input(cycle, &id))
			}
			pinRunLimit(t, f.s, 120) // 読める値 A
			if res, err := launch(a); err != nil || len(res.Items) != 1 {
				t.Fatalf("with 120: res = %+v err = %v, want it to start", res, err)
			}
			writeAgentJSONAt(t, f.s.Workspace(), broken) // 壊す: 始めの値 15 でも既定値でもなく、最後に読めた 120 で続く
			if res, err := launch(b); err != nil || len(res.Items) != 1 {
				t.Fatalf("broken: res = %+v err = %v, want it to start with the last readable 120", res, err)
			}
			writeAgentJSONAt(t, f.s.Workspace(), `{"max_run_budget_usd": 80}`) // 別の値 B で直す
			// 課題を指定した起動は、始めずに理由つきの誤りで返る（直した値 80 が効いている）。
			if res, err := launch(c); err == nil || !strings.Contains(err.Error(), "いまの 1 回の実行の上限 80 USD") {
				t.Fatalf("repaired to 80: res = %+v err = %v, want the refusal naming the limit 80", res, err)
			}
			if got := len(f.delegateRuns(t)); got != 2 {
				t.Errorf("delegate runs = %d, want 2 within one cycle", got)
			}
		})
	}
}
