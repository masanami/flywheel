package engine

// 予算の上限の関門: ステップがステップの上限か実行全体の上限に当たったら、実行を失敗にせずシステムの budget ゲートで
// 待たせる。作業ツリー・ブランチ・会話は残し、raise で同じステップを同じ会話で新しい上限で続け、abort で失敗にする。

import (
	"math"
	"strconv"
	"strings"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// システムの budget ゲートが受け付ける値。raise の --note は、そのステップの新しい上限（USD。無ければ案の額）。
const (
	BudgetRaise = "raise"
	BudgetAbort = "abort"
)

const (
	outcomeBudgetExhausted = "budget_exhausted"
	// subtypeMaxBudget は claude が --max-budget-usd に当たったときの結果の subtype。
	subtypeMaxBudget = "error_max_budget_usd"
)

// waitsOnBudget は、step が上限で止まったとき budget ゲートで待たせるか。呼び出し元が失敗で終えると指定した実行と、
// 定義が budget_exhausted の遷移を書いたステップは待たせない。
func (e *Engine) waitsOnBudget(step *workflow.Step) bool {
	return !e.FailOnBudget && step.OnFor(outcomeBudgetExhausted) == nil
}

// withRaisedLimit は、関門で上げた上限があれば budget_usd を差し替えたステップの写しを返す。
func withRaisedLimit(u *runstate.Unit, step *workflow.Step) *workflow.Step {
	limit, ok := u.StepLimits[step.ID]
	if !ok {
		return step
	}
	raised := *step
	raised.BudgetUSD = limit
	return &raised
}

// stoppedSession は、このラウンドが budget ゲートの raise で始まり、step の最初の実行になるとき、止まった実行の会話を返す
// （無ければ空）。
func stoppedSession(u *runstate.Unit, step string) string {
	r := u.CurrentRound()
	if r == nil || len(r.Steps) != 0 || r.Trigger.Gate != workflow.BudgetGate {
		return ""
	}
	for i := len(u.Gates) - 1; i >= 0; i-- {
		if b := u.Gates[i].Budget; b != nil {
			if b.Step != step {
				return ""
			}
			return b.SessionID
		}
	}
	return ""
}

// suggestedLimit は上げる額の案（ステップの新しい上限）。ステップの上限に当たったら、上限と使った額の大きい方の 2 倍
// （1 USD 単位に切り上げ）。実行全体の残りで止まって、使った額がステップの上限に収まっていれば、いまの上限のまま。
func suggestedLimit(limit, spent float64, stepCapped bool) float64 {
	switch {
	case stepCapped:
		return math.Ceil(2 * math.Max(limit, spent))
	case spent >= limit:
		return math.Ceil(2 * spent)
	}
	return limit
}

// budgetGateEvent は budget ゲートを開くイベント。b の RunSpentUSD は止まった実行の費用を足した後の累計。
func budgetGateEvent(unit string, b *runstate.BudgetStop) runstate.Event {
	why := "the run limit " + formatUSD(b.RunLimitUSD) + " USD leaves too little for step " + b.Step
	if b.StepCapped {
		why = "step " + b.Step + " reached its limit"
	}
	action := why + ": the step spent " + formatUSD(roundUSD(b.SpentUSD)) + " USD (step limit " + formatUSD(b.LimitUSD) + " USD; run spent " +
		formatUSD(roundUSD(b.RunSpentUSD)) + " of " + formatUSD(b.RunLimitUSD) + " USD). The working tree, the branch and the session are kept. " +
		"Resume with " + BudgetRaise + " (--note <new step limit in USD>; without it " + formatUSD(b.SuggestedUSD) + ") to continue the step, or " +
		BudgetAbort + " to fail the run"
	return runstate.Event{Type: runstate.EvGateOpened, GateOpened: &runstate.GateOpened{
		Unit: unit, Gate: workflow.BudgetGate, Type: workflow.GateInput, Decider: workflow.DeciderAny,
		RequestedAction: action, QuestionTitle: "予算の上限を引き上げるか", Inputs: []string{BudgetRaise, BudgetAbort}, Builtin: true, Budget: b,
	}}
}

func roundUSD(v float64) float64 { return math.Round(v*10000) / 10000 }

// raisedAmount は raise の要求の新しいステップの上限を読む。使えない額は断る（ゲートは開いたまま）。
func raisedAmount(b *runstate.BudgetStop, req Resolution) (float64, error) {
	if !req.HasNote {
		return b.SuggestedUSD, nil
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(req.Note), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < MinLaunchUSD {
		return 0, refused("%s takes the new step limit in USD (at least %s) as --note, not %q", BudgetRaise, formatUSD(MinLaunchUSD), req.Note)
	}
	if b.StepCapped && v <= b.LimitUSD {
		return 0, refused("the new step limit must be above the reached limit %s USD (got %s)", formatUSD(b.LimitUSD), formatUSD(v))
	}
	return v, nil
}

// raiseEvent は上限を上げる記録。実行全体の上限は、新しいステップの上限に足りない分だけ上げる（1 セント単位に切り上げ）。
func raiseEvent(u *runstate.Unit, step string, amount float64) runstate.Event {
	need := math.Ceil((u.Budget.SpentUSD+amount)*100-1e-6) / 100
	return runstate.Event{Type: runstate.EvBudgetRaised, BudgetRaised: &runstate.BudgetRaised{
		Unit: u.Key, Step: step, StepLimitUSD: amount, RunLimitUSD: math.Max(u.Budget.LimitUSD, need),
	}}
}
