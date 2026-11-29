package engine

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// overBudget は claude が --max-budget-usd に当たったときの結果（非 0 終了・subtype error_max_budget_usd）。
func overBudget(cost float64) string {
	return strings.Replace(claudeResult("pass", cost), `"subtype":"success","is_error":false`, `"subtype":"error_max_budget_usd","is_error":true`, 1)
}

func budgetGate(t *testing.T, st *runstate.State) *runstate.BudgetStop {
	t.Helper()
	u := st.Unit(MainUnit)
	if st.Status != runstate.StatusWaiting || u.Gate == nil || u.Gate.Gate != workflow.BudgetGate || u.Gate.Budget == nil {
		t.Fatalf("status = %s (%s) gate = %+v; want waiting at the budget gate", st.Status, st.Reason, u.Gate)
	}
	return u.Gate.Budget
}

func raise(note string) Resolution {
	return Resolution{Input: BudgetRaise, HasInput: true, Note: note, HasNote: note != ""}
}

// ステップが上限に当たったら失敗にせず関門で待ち、上げると同じ会話を引き継いで新しい上限で同じステップを続ける。
func TestStepBudgetStopWaitsAndResumesTheSameSession(t *testing.T) {
	f := newFake(t)
	f.respond(1, 1, overBudget(2.56))
	f.respond(2, 0, claudeResult("pass", 3.5))
	st, e := start(t, "llm", map[string]any{"issue": 1})
	b := budgetGate(t, st)
	if b.Step != "implement" || !near(b.SpentUSD, 2.56) || !near(b.LimitUSD, 2) || !near(b.SuggestedUSD, 6) || !near(b.RunLimitUSD, 5) || !near(b.RunSpentUSD, 2.56) {
		t.Fatalf("budget stop = %+v", b)
	}
	st = mustResolve(t, e, raise("2.2"))
	if u := st.Unit(MainUnit); u.Gate == nil || u.Gate.Gate != "review" {
		t.Fatalf("status = %s (%s) gate = %+v; want the run to go on to review", st.Status, st.Reason, u.Gate)
	}
	sid, _ := flag(f.argv(1), "--session-id")
	if got, _ := flag(f.argv(2), "--resume"); got != sid {
		t.Fatalf("--resume = %q, want the stopped session %q", got, sid)
	}
	if got, _ := flag(f.argv(2), "--max-budget-usd"); got != "2.2" {
		t.Fatalf("--max-budget-usd = %s, want the raised 2.2", got)
	}
	if bud := st.Unit(MainUnit).Budget; !near(bud.LimitUSD, 5) {
		t.Fatalf("run limit = %v, want unchanged 5 (the new step limit fits in it)", bud.LimitUSD)
	}
}

// 実行全体の上限に足りない分だけ、全体の上限も一緒に上がる。
func TestRaisingTheStepRaisesTheRunLimitByTheShortfall(t *testing.T) {
	f := newFake(t)
	f.respond(1, 1, overBudget(2.56))
	f.respond(2, 0, claudeResult("pass", 3.5))
	_, e := start(t, "llm", map[string]any{"issue": 1})
	st := mustResolve(t, e, raise("6"))
	if bud := st.Unit(MainUnit).Budget; !near(bud.LimitUSD, 8.56) {
		t.Fatalf("run limit = %v, want 2.56 + 6", bud.LimitUSD)
	}
	if got, _ := flag(f.argv(2), "--max-budget-usd"); got != "6" {
		t.Fatalf("--max-budget-usd = %s, want 6", got)
	}
}

// 実行全体の上限で起動できないステップも同じ関門で待ち、上げると起動する。
func TestRunBudgetStopWaitsAtTheSameGate(t *testing.T) {
	f := newFake(t)
	f.respond(1, 0, claudeResult("pass", 3.8))
	f.respond(2, 0, claudeResult("pass", 4.9))
	f.respond(3, 0, claudeResult("pass", 5.4))
	_, e := start(t, "llm", map[string]any{"issue": 1})
	mustResolve(t, e, input("respond"))
	st := mustResolve(t, e, input("respond"))
	b := budgetGate(t, st)
	if b.Step != "fix" || b.SpentUSD != 0 || !near(b.LimitUSD, 2) || !near(b.SuggestedUSD, 2) || !near(b.RunSpentUSD, 4.9) {
		t.Fatalf("budget stop = %+v", b)
	}
	if f.calls() != 2 {
		t.Fatalf("claude must not be launched without budget")
	}
	st = mustResolve(t, e, raise(""))
	if u := st.Unit(MainUnit); u.Gate == nil || u.Gate.Gate != "review" {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	if bud := st.Unit(MainUnit).Budget; !near(bud.LimitUSD, 6.9) {
		t.Fatalf("run limit = %v, want 4.9 + 2", bud.LimitUSD)
	}
}

func TestBudgetGateAbortFailsTheRun(t *testing.T) {
	f := newFake(t)
	f.respond(1, 1, overBudget(2.56))
	_, e := start(t, "llm", map[string]any{"issue": 1})
	st := mustResolve(t, e, input(BudgetAbort))
	if st.Status != runstate.StatusFailed || st.Reason != "budget_exhausted" {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
}

// 会話を引き継ぐステップ（本番の commit の形）が止まったら、使った額と案は会話の累計でなくこの実行の分で出し、
// 上げた後も同じ会話を引き継ぐ。
func TestContinuedStepBudgetStopCountsOnlyItsOwnCost(t *testing.T) {
	f := newFake(t)
	f.respond(1, 0, claudeResult("pass", 1.5)) // implement
	f.respond(2, 1, overBudget(3.75))          // fix（--resume の報告は会話の累計。この実行は 2.25）
	f.respond(3, 0, claudeResult("pass", 4.25))
	_, e := start(t, "llm", map[string]any{"issue": 1})
	st := mustResolve(t, e, input("respond"))
	b := budgetGate(t, st)
	if b.Step != "fix" || !near(b.SpentUSD, 2.25) || !near(b.SuggestedUSD, 5) {
		t.Fatalf("budget stop = %+v; want spent 2.25 (not the session total 3.75) and suggested 5", b)
	}
	mustResolve(t, e, raise("3"))
	sid, _ := flag(f.argv(1), "--session-id")
	if got, _ := flag(f.argv(3), "--resume"); got != sid {
		t.Fatalf("--resume = %q, want %q", got, sid)
	}
}

// 上げる額が数でない・止まった上限以下なら受け付けず、関門は開いたまま。
func TestBudgetGateRefusesAnUnusableAmount(t *testing.T) {
	f := newFake(t)
	f.respond(1, 1, overBudget(2.56))
	_, e := start(t, "llm", map[string]any{"issue": 1})
	for _, note := range []string{"abc", "2", "-1", "NaN", "+Inf"} {
		if _, err := resolve(t, e, raise(note)); err == nil {
			t.Errorf("note %q was accepted", note)
		}
	}
	st, _, err := e.Run.Load()
	if err != nil {
		t.Fatal(err)
	}
	budgetGate(t, st)
}
