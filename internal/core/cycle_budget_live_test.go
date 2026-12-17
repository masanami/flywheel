package core

// このファイルは、動いているサイクルの途中でサイクル 1 回の上限を変えたときの判定と表示を、実ストアと一時の置き場の宣言で確かめる
// （docs/features/settings-apply-to-running-cycle.md §サイクル 1 回の上限・§表示と判定をそろえる）。
// 途中の変更は、起動の合間に宣言の額を書き換えて作る（時計の待ちには頼らない）。

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// openCycleBudget は周 cycleID の記録の上限額（USD）。
func openCycleBudget(t *testing.T, s *Store, cycleID string) float64 {
	t.Helper()
	cyid, _ := parseCycleID(cycleID)
	var micros int64
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT budget_usd FROM cycle WHERE id = ?`, cyid).Scan(&micros)
	}); err != nil {
		t.Fatal(err)
	}
	return microsToUSD(micros)
}

// 上げる・下げる: 使った額と予約額の合計 60・次の起動の額 10。69 では断られ、70（ちょうど同じ）なら始まる。
// 前の上限 65 では断られる状態から、サイクルを止め直さずに 70 へ上げると始まる。断った判定の額が周の記録に残る。
func TestCycleBudgetLive_RaiseAndLowerWithTheSameCycle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		limits    []float64 // 順に宣言へ書く（最後が起動の判定に使う額）
		wantStart bool
	}{
		{name: "lowered to 69 is refused", limits: []float64{69}, wantStart: false},
		{name: "lowered to exactly the sum plus the launch starts", limits: []float64{70}, wantStart: true},
		{name: "raised from 65 to 70 starts", limits: []float64{65, 70}, wantStart: true},
		{name: "raised from 70 to 200 starts", limits: []float64{70, 200}, wantStart: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			exec := sideCycle(t, s, CycleSideExec, "manual") // 周の記録は始めの 10 USD
			reserve(t, s, exec, 60)
			for _, l := range tc.limits {
				pinCycleBudget(t, s, l)
			}
			last := tc.limits[len(tc.limits)-1]

			reason, invoked := callJudgment(t, s, exec, 10, 0, false)

			if invoked != tc.wantStart {
				t.Fatalf("invoked = %v (reason %q), want %v", invoked, reason, tc.wantStart)
			}
			if !tc.wantStart && reason != NotStartedCycleBudget {
				t.Errorf("reason = %q, want cycle_budget", reason)
			}
			wantHalt := ""
			if !tc.wantStart {
				wantHalt = "budget"
			}
			if got := haltReasonOf(t, s, exec); got != wantHalt {
				t.Errorf("halt_reason = %q, want %q", got, wantHalt)
			}
			// 断ったときも、始めたときも、周の記録の額は判定に使った額と同じになる。
			if got := openCycleBudget(t, s, exec); got != last {
				t.Errorf("cycle.budget_usd = %v, want %v", got, last)
			}
		})
	}
}

// 使った額より下げても、動いている実行は取り消さず、下げただけでは止まりの印も書かない（次に始めるものが無ければ、サイクルは
// いまと同じ理由で終わる）。次に始めようとしたものが断られると、いま上限に達したときと同じく止まりの印（理由 budget）が書かれる。
func TestCycleBudgetLive_LoweringBelowUsedKeepsRunsAndOnlyTheNextLaunchIsRefused(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	exec := sideCycle(t, s, CycleSideExec, "manual")
	reserve(t, s, exec, 60)
	pinCycleBudget(t, s, 50)

	if got := haltReasonOf(t, s, exec); got != "" {
		t.Fatalf("halt mark after only lowering = %q, want none", got)
	}
	st := readStatusForTest(t, s)
	if st.State != CycleStateRunning || st.Running == nil {
		t.Fatalf("status = %+v, want the cycle still running", st)
	}
	if reason, invoked := callJudgment(t, s, exec, 10, 0, false); invoked || reason != NotStartedCycleBudget {
		t.Fatalf("launch = %q invoked %v, want a cycle_budget refusal", reason, invoked)
	}
	if got := haltReasonOf(t, s, exec); got != "budget" {
		t.Errorf("halt_reason = %q, want budget", got)
	}
	rateLimited, budget, err := s.cycleHalt(context.Background(), exec)
	if err != nil || rateLimited || !budget {
		t.Errorf("cycleHalt = rate %v budget %v, %v; want the cycle to end with budget", rateLimited, budget, err)
	}
	// 動いている実行（予約）は、取り消されずにそのまま残る。
	cyid, _ := parseCycleID(exec)
	var open int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM run WHERE cycle_id = ? AND ended_at IS NULL`, cyid).Scan(&open)
	}); err != nil || open != 1 {
		t.Errorf("open runs = %d, %v; want the running run left alone", open, err)
	}
}

// 側が並ぶ: 計画・実行・振り返りの周を開き、途中で上限を変える。どの側から始めても、開いているすべての側の合計を同じ新しい額と
// 比べる（周の記録の額は、側ごとに違う始めの値のまま）。振り返りの側は、呼んだ後の 1 回分の余りも残るときだけ始める。
func TestCycleBudgetLive_EverySideComparesTheSameNewLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		launcher CycleSide
		yields   bool
	}{
		{name: "plan", launcher: CycleSidePlan}, {name: "exec", launcher: CycleSideExec}, {name: "retro", launcher: CycleSideRetro, yields: true},
	} {
		for _, boundary := range []struct {
			name      string
			margin    float64 // 判定に使う額（必要額）から引く
			wantStart bool
		}{{name: "one USD short", margin: 1, wantStart: false}, {name: "exact", margin: 0, wantStart: true}} {
			t.Run(tc.name+"/"+boundary.name, func(t *testing.T) {
				t.Parallel()
				s := newStoreForTest(t)
				ids := map[CycleSide]string{}
				// 側ごとに周の記録の始めの額を変える（どれも、宣言の新しい額とは違う）。
				for i, side := range []CycleSide{CycleSidePlan, CycleSideExec, CycleSideRetro} {
					c, err := s.BeginCycle(context.Background(), BeginCycleInput{Trigger: "manual", BudgetUSD: float64(10 + i), Exclusive: true, Side: side})
					if err != nil {
						t.Fatal(err)
					}
					ids[side] = c.ID
				}
				reserve(t, s, ids[CycleSidePlan], 20)
				reserve(t, s, ids[CycleSideExec], 40) // 開いているすべての側の合計 60
				need := 10.0
				if tc.yields {
					need *= 2
				}
				pinCycleBudget(t, s, 60+need-boundary.margin)

				reason, invoked := callJudgment(t, s, ids[tc.launcher], 10, 0, false)

				if invoked != boundary.wantStart {
					t.Fatalf("invoked = %v (%q), want %v", invoked, reason, boundary.wantStart)
				}
				wantHalt := ""
				if !boundary.wantStart && !tc.yields {
					wantHalt = "budget" // 振り返りの側は、足りなくても止まりの印を書かない（ほかの側は続く）
				}
				if got := haltReasonOf(t, s, ids[tc.launcher]); got != wantHalt {
					t.Errorf("halt_reason = %q, want %q", got, wantHalt)
				}
				for _, side := range []CycleSide{CycleSidePlan, CycleSideExec} {
					if side != tc.launcher && haltReasonOf(t, s, ids[side]) != "" {
						t.Errorf("the %s side got a halt mark", side)
					}
				}
				if got := openCycleBudget(t, s, ids[tc.launcher]); got != 60+need-boundary.margin {
					t.Errorf("cycle.budget_usd = %v, want the limit used", got)
				}
			})
		}
	}
}

// 止まりの印が付いた後に上限を上げても、そのサイクルは続けない（ほかの側も印で止まり、終わる理由は budget のまま）。
// 次に始めるサイクルは、新しい額で判定される。
func TestCycleBudgetLive_RaisingAfterTheHaltMarkDoesNotResumeTheCycle(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	clock := time.Now()
	s.now = func() time.Time { return clock }
	plan := sideCycle(t, s, CycleSidePlan, "manual")
	exec := sideCycle(t, s, CycleSideExec, "manual")
	reserve(t, s, exec, 60)
	pinCycleBudget(t, s, 50)
	clock = clock.Add(time.Second)
	if reason, invoked := callJudgment(t, s, plan, 10, 0, false); invoked || reason != NotStartedCycleBudget {
		t.Fatalf("the launch over the lowered limit: %q invoked %v", reason, invoked)
	}
	if got := haltReasonOf(t, s, plan); got != "budget" {
		t.Fatalf("plan halt = %q", got)
	}

	pinCycleBudget(t, s, 500)
	if reason, invoked := callJudgment(t, s, exec, 10, 0, false); invoked || reason != NotStartedCycleBudget {
		t.Errorf("after raising: the other side launched = %v (%q), want it still stopped by the halt mark", invoked, reason)
	}
	if _, budget, err := s.cycleHalt(context.Background(), plan); err != nil || !budget {
		t.Errorf("cycleHalt(plan) budget = %v, %v; want the cycle to still end with budget", budget, err)
	}

	// 次に始めるサイクルは、新しい額で判定される。
	for _, id := range []string{plan, exec} {
		if _, err := s.EndCycle(context.Background(), id, CycleResultCompleted); err != nil {
			t.Fatal(err)
		}
	}
	clock = clock.Add(time.Second)
	next := sideCycleWith(t, s, CycleSideExec, "manual", 500)
	if reason, invoked := callJudgment(t, s, next, 10, 0, false); !invoked {
		t.Errorf("the next cycle was refused: %q", reason)
	}
}

// 表示: 変更の直後（次の起動の前）と次の起動の後の両方で、走っている間の running.budget_usd（全体と側ごと）と
// shared_budget.limit_usd は宣言の額（次の起動の判定に使う額）と同じ。宣言を読めない間は額を出さない。
func TestCycleBudgetLive_StatusShowsTheDeclaredLimitBeforeAndAfterTheNextLaunch(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	exec := sideCycle(t, s, CycleSideExec, "manual") // 周の記録は 10 USD
	check := func(when string, want float64) {
		t.Helper()
		st := readStatusForTest(t, s)
		if st.SharedBudget.LimitUSD == nil || *st.SharedBudget.LimitUSD != want {
			t.Errorf("%s: shared_budget.limit_usd = %v, want %v", when, st.SharedBudget.LimitUSD, want)
		}
		if st.Running == nil || st.Running.BudgetUSD == nil || *st.Running.BudgetUSD != want {
			t.Errorf("%s: running.budget_usd = %v, want %v", when, st.Running, want)
		}
		for _, side := range st.Sides {
			if side.Side == CycleSideExec && (side.Running == nil || side.Running.BudgetUSD == nil || *side.Running.BudgetUSD != want) {
				t.Errorf("%s: exec side running.budget_usd = %+v, want %v", when, side.Running, want)
			}
		}
	}
	pinCycleBudget(t, s, 33)
	check("right after the change", 33)
	if reason, invoked := callJudgment(t, s, exec, 1, 0, false); !invoked {
		t.Fatalf("launch refused: %q", reason)
	}
	check("after the next launch", 33)
	if got := openCycleBudget(t, s, exec); got != 33 {
		t.Errorf("cycle.budget_usd = %v, want 33", got)
	}

	// 宣言を読めない間は、額をどこにも出さない（読めない理由は settings_error）。
	writeAgentJSONAt(t, s.Workspace(), `{"cycle_budget_usd": `)
	st := readStatusForTest(t, s)
	if st.SharedBudget.LimitUSD != nil {
		t.Errorf("shared_budget.limit_usd = %v, want nil", *st.SharedBudget.LimitUSD)
	}
	if st.Running == nil || st.Running.BudgetUSD != nil || st.Running.SettingsError == "" {
		t.Errorf("running = %+v, want no budget and a settings error", st.Running)
	}
	for _, side := range st.Sides {
		if side.Running != nil && side.Running.BudgetUSD != nil {
			t.Errorf("%s side shows a budget while the declaration is unreadable", side.Side)
		}
	}
}

// 宣言を読めない間も、起動は最後に読めた額で判定される（周の記録の額でも、既定値でもない）。直れば直した額になる。
func TestCycleBudgetLive_UnreadableDeclarationKeepsTheLastReadableLimit(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	exec := sideCycle(t, s, CycleSideExec, "manual")
	reserve(t, s, exec, 60)
	pinCycleBudget(t, s, 70)
	if reason, invoked := callJudgment(t, s, exec, 1, 0, false); !invoked {
		t.Fatalf("launch refused: %q", reason) // この起動で、最後に読めた額 70 を覚える
	}
	writeAgentJSONAt(t, s.Workspace(), `{"cycle_budget_usd": 0}`)
	if reason, invoked := callJudgment(t, s, exec, 10, 0, false); !invoked {
		t.Fatalf("launch within the last readable limit refused: %q", reason)
	}
	if reason, invoked := callJudgment(t, s, exec, 11, 0, false); invoked || reason != NotStartedCycleBudget {
		t.Fatalf("launch over the last readable limit (not the default 300): %q invoked %v", reason, invoked)
	}
	if got := openCycleBudget(t, s, exec); got != 70 {
		t.Errorf("cycle.budget_usd = %v, want 70", got)
	}
}

// 振り返りの側を始める番かの判定の額も、読み直した宣言の額（渡された宣言の額ではない）。
func TestRetro_StartDueUsesTheRereadCycleBudget(t *testing.T) {
	t.Parallel()
	f := newRetroFixture(t)
	call := f.agent.JudgmentBudgetFor(JudgmentJ6)
	f.agent.CycleBudgetUSD = 1000 // サイクルの始めの値は十分に大きい
	f.learnable(t, StatusDone)
	ctx := context.Background()
	for _, tc := range []struct {
		limit float64
		want  bool
	}{{call*2 - 0.01, false}, {call * 2, true}} {
		pinCycleBudget(t, f.s, tc.limit)
		got, err := f.s.retroStartDue(ctx, f.agent, false)
		if err != nil || got != tc.want {
			t.Errorf("limit %v: retroStartDue = %v, %v; want %v", fmt.Sprint(tc.limit), got, err, tc.want)
		}
	}
}

// 上限到達の印を書いた側自身も、上限を上げて同じ周で新しい起動をしない（AC-cd3a9c21）。次のサイクルは新しい額で始まる。
func TestCycleBudgetLive_OwnHaltMarkBlocksTheSameSideAfterRaising(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	exec := sideCycle(t, s, CycleSideExec, "manual")
	reserve(t, s, exec, 60)
	pinCycleBudget(t, s, 50)
	if reason, invoked := callJudgment(t, s, exec, 10, 0, false); invoked || reason != NotStartedCycleBudget {
		t.Fatalf("first launch: %q %v", reason, invoked)
	}
	pinCycleBudget(t, s, 500)
	if reason, invoked := callJudgment(t, s, exec, 10, 0, false); invoked || reason != NotStartedCycleBudget {
		t.Errorf("same side after raising: invoked %v (%q), want still refused", invoked, reason)
	}
}

// 起動前の確かめ（checkCycleBudget）は読み取りだけで、周の記録の額を書かない。
func TestCycleBudgetLive_PrecheckDoesNotWriteTheCycleRecord(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	exec := sideCycle(t, s, CycleSideExec, "manual") // 記録は 10
	pinCycleBudget(t, s, 99)
	if err := s.checkCycleBudget(context.Background(), exec, 5); err != nil {
		t.Fatal(err)
	}
	if got := openCycleBudget(t, s, exec); got != 10 {
		t.Errorf("cycle.budget_usd = %v after the precheck, want it untouched (10)", got)
	}
}

// 途中の変更: 1 件目の判断が動いている間に上限を下げる。1 件目は取り消されず結果と費用が記録され、2 件目だけが断られる。
// 下げただけで次に始めるものが無ければ、止まりの印は無く、終わる理由は settled のまま。
func TestCycleBudgetLive_ChangeWhileARunIsInFlight(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	exec := sideCycle(t, s, CycleSideExec, "manual")
	inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(`{}`), ReportedTotalCostUSD: float64Ptr(3)}}
	inv.onInvoke = func(JudgmentLaunchInput) { pinCycleBudget(t, s, 5) } // 動いている最中に下げる
	launch := func(est float64) (*NotStarted, error) {
		_, ns, err := NewJudgmentCycle(exec).RunJudgment(context.Background(), s, RunJudgmentInput{
			ChallengeID: createChallengeForJudgmentTest(t, s), Judgment: JudgmentJ1, MaxBudgetUSD: est, Stdin: []byte("x"), Invoker: inv,
		})
		return ns, err
	}
	if ns, err := launch(4); err != nil || ns != nil {
		t.Fatalf("first launch = %v, %v", ns, err)
	}
	cyid, _ := parseCycleID(exec)
	var cost int64
	var result string
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT cost_usd, result FROM run WHERE cycle_id = ?`, cyid).Scan(&cost, &result)
	}); err != nil || cost != usdToMicros(3) || result != string(RunResultSucceeded) {
		t.Fatalf("recorded run: cost %d result %q err %v", cost, result, err)
	}
	if got := haltReasonOf(t, s, exec); got != "" {
		t.Fatalf("halt mark after only lowering = %q", got)
	}
	if reason, err := s.haltedEndReason(context.Background(), exec, CycleEndSettled); err != nil || reason != CycleEndSettled {
		t.Errorf("end reason with nothing more to start = %q, %v; want settled", reason, err)
	}
	if ns, err := launch(4); err != nil || ns == nil || ns.Reason != NotStartedCycleBudget { // 使った 3 + 4 > 5
		t.Fatalf("second launch = %+v, %v; want cycle_budget", ns, err)
	}
	if reason, _ := s.haltedEndReason(context.Background(), exec, CycleEndSettled); reason != CycleEndBudget {
		t.Errorf("end reason = %q, want budget", reason)
	}
}

// 変更の後に 2 つの側から同時に始めても、合計は新しい上限を超えない。
func TestCycleBudgetLive_ConcurrentLaunchesStayWithinTheNewLimit(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	plan := sideCycle(t, s, CycleSidePlan, "manual")
	exec := sideCycle(t, s, CycleSideExec, "manual")
	reserve(t, s, plan, 60)
	pinCycleBudget(t, s, 90) // 60 + 10 x 3 まで
	var started, refused atomic.Int32
	release := make(chan struct{}) // 8 件がすべて「始まった」か「断られた」になるまで、始まった実行を終わらせない（時間の長さに頼らない）
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		id := []string{plan, exec}[i%2]
		wg.Add(1)
		go func() {
			defer wg.Done()
			inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(`{}`), ReportedTotalCostUSD: float64Ptr(0)}}
			inv.onInvoke = func(JudgmentLaunchInput) { started.Add(1); <-release }
			_, ns, _ := NewJudgmentCycle(id).RunJudgment(context.Background(), s, RunJudgmentInput{
				ChallengeID: createChallengeForJudgmentTest(t, s), Judgment: JudgmentJ1, MaxBudgetUSD: 10, Stdin: []byte("x"), Invoker: inv,
			})
			if ns != nil {
				refused.Add(1)
			}
		}()
	}
	for started.Load()+refused.Load() < 8 {
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	if n := started.Load(); n > 3 {
		t.Errorf("%d launches started, want at most 3 within the new limit", n)
	}
}
