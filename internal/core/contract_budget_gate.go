package core

// このファイルは、接続ツールの run が予算の上限の関門（requested_action.budget）で待っているときの扱いを持つ。
// 上げる額が課題の枠の残りに収まれば、スーパーバイザーを使う宣言ではスーパーバイザーが上げて続ける（同じ実行の同じ
// ステップは 1 回まで）。それ以外はオーナーの保留にし、「上限を〇 USD に上げて続ける」か「やめる」を選ばせる。
// 上げた額は枠の残りに収まるものだけを送る（枠を越えて続けるには、先に枠を上げる）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// 予算の上限の関門へ返す答えの選択肢の値（契約の汎用の値）。raise の添え書きは新しいステップの上限（USD）。
const (
	contractChoiceRaiseBudget = "raise"
	contractChoiceAbortBudget = "abort"
)

const (
	budgetAbortLabel = "やめる"
	// activityActionRaiseStepBudget は作業ログ（entity=challenge）の action で、ステップの上限を上げて続けた記録。
	activityActionRaiseStepBudget = "raise_step_budget"
	// minRaisedStepUSD は上げた後のステップの上限の最小額（委譲先がステップを起動する最低額）。
	minRaisedStepUSD = 0.25
)

var budgetRaiseAnswer = regexp.MustCompile(`^上限を\s*([0-9]+(?:\.[0-9]+)?)\s*USD\s*に上げて続ける$`)

func budgetRaiseLabel(usd float64) string {
	return fmt.Sprintf("上限を %s USD に上げて続ける", formatBudgetStopUSD(usd))
}

// formatBudgetStopUSD は、関門の額を 1/100 セントまでの桁で、末尾の 0 を省いて書く（回答の見出しを読み戻せる形）。
func formatBudgetStopUSD(v float64) string {
	return strconv.FormatFloat(float64(usdToMicros(v)/100)/10000, 'f', -1, 64)
}

// contractBudgetRemainingTx は、契約の実行 row のタスクの枠の残り（実装の枠とレビュー対応の枠の合計）を返す。タスクの枠が
// 分からないときは、run の上限額から累計の費用を引いた額。
func contractBudgetRemainingTx(ctx context.Context, tx *sql.Tx, row *contractRunRow, costMicros int64, agent *AgentDeclaration) (int64, error) {
	if row.TaskID != nil {
		bs, err := loadTaskBudgets(ctx, tx, row.ChallengeID, agent)
		if err != nil {
			return 0, err
		}
		for _, tb := range bs {
			if tb.TaskID == *row.TaskID && tb.Known {
				rem, err := taskRemaining(ctx, tx, row.ChallengeID, tb, bs)
				if err != nil {
					return 0, err
				}
				return max(rem.Impl, 0) + max(rem.Review, 0), nil
			}
		}
	}
	return max(row.MaxBudget-costMicros, 0), nil
}

// loadBudgetStopRun は rep の契約の実行の行と、その枠の残りを読む。
func (s *Store) loadBudgetStopRun(ctx context.Context, rep *ContractRunReport, agent *AgentDeclaration) (row *contractRunRow, remaining int64, err error) {
	cid, ok := parseChallengeID(rep.ChallengeID)
	if !ok {
		return nil, 0, ErrValidation
	}
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		row, err = scanContractRun(tx.QueryRowContext(ctx, contractRunSelect+` WHERE challenge_id = ? AND external_run_id = ? ORDER BY id DESC LIMIT 1`, cid, rep.ExternalRunID))
		if err != nil {
			return err
		}
		remaining, err = contractBudgetRemainingTx(ctx, tx, row, row.CostMicros, agent)
		return err
	})
	return row, remaining, classifyReadWriteErr(err)
}

// supervisorMayRaiseTx は、スーパーバイザーがオーナーに聞かずに上げてよいか: 案の額が枠の残りに収まり、同じ実行の
// 同じステップをまだ上げていない。
func supervisorMayRaiseTx(ctx context.Context, tx *sql.Tx, row *contractRunRow, b *ContractBudgetStop, remaining int64) (bool, error) {
	if usdToMicros(b.SuggestedUSD) > remaining {
		return false, nil
	}
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM activity WHERE entity = 'challenge' AND entity_id = ? AND action = ? AND actor = ?
		AND json_extract(after, '$.external_run_id') = ? AND json_extract(after, '$.step') = ?`,
		row.ChallengeID, activityActionRaiseStepBudget, supervisorActorName, row.ExternalRunID, b.Step).Scan(&n)
	return n == 0, err
}

func (s *Store) supervisorMayRaise(ctx context.Context, row *contractRunRow, b *ContractBudgetStop, remaining int64) (ok bool, err error) {
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		ok, err = supervisorMayRaiseTx(ctx, tx, row, b, remaining)
		return err
	})
	return ok, classifyReadWriteErr(err)
}

// afterContractBudgetStop は、読んだ状態が予算の上限の関門のときの写し。スーパーバイザーが上げてよければ保留にせず
// （状態の読みの後の raiseBudgetAsSupervisor が上げる）、それ以外はオーナーの保留にする。
func (s *Store) afterContractBudgetStop(ctx context.Context, rep *ContractRunReport, rs *contractReleaseSource) error {
	var agent *AgentDeclaration
	if rs != nil {
		agent = rs.Agent
	}
	if rs != nil && rs.ToSupervisor {
		row, remaining, err := s.loadBudgetStopRun(ctx, rep, agent)
		if err != nil {
			return err
		}
		if ok, err := s.supervisorMayRaise(ctx, row, rep.RequestedAction.Budget, remaining); err != nil || ok {
			return err
		}
	}
	return s.holdContractBudgetStop(ctx, rep, "", agent)
}

// holdContractBudgetStop は予算の上限の関門をオーナーの保留へ写す。refusal は直前の回答を送らなかった理由（無ければ空）。
func (s *Store) holdContractBudgetStop(ctx context.Context, rep *ContractRunReport, refusal string, agent *AgentDeclaration) error {
	_, remaining, err := s.loadBudgetStopRun(ctx, rep, agent)
	if err != nil {
		return err
	}
	b := rep.RequestedAction.Budget
	held, err := s.holdContractWaitWith(ctx, rep, contractBudgetQuestion(rep.ExternalRunID, rep.ChallengeID, b, remaining, refusal),
		holdOptionsFromLabels([]string{budgetRaiseLabel(b.SuggestedUSD), budgetAbortLabel}))
	rep.Held = held
	return err
}

// contractBudgetQuestion は予算の上限の保留の問い。
func contractBudgetQuestion(runID, challengeID string, b *ContractBudgetStop, remainingMicros int64, refusal string) string {
	var q strings.Builder
	if refusal != "" {
		q.WriteString("直前の回答は接続ツールへ送っていない: " + refusal + "\n")
	}
	fmt.Fprintf(&q, "接続ツールの run（%s）が予算の上限の関門で待っている。止まったステップ: %s。このステップで使った額: %s USD。ステップの上限: %s USD。"+
		"実行全体: 使った額 %s USD / 上限 %s USD。作業ツリー・ブランチ・会話は残っている。\n",
		runID, b.Step, formatBudgetStopUSD(b.SpentUSD), formatBudgetStopUSD(b.LimitUSD), formatBudgetStopUSD(b.RunSpentUSD), formatBudgetStopUSD(b.RunLimitUSD))
	fmt.Fprintf(&q, "上げる額の案（ステップの新しい上限）: %s USD。課題の枠の残り（このタスクの実装の枠とレビュー対応の枠の合計）: %s USD。\n",
		formatBudgetStopUSD(b.SuggestedUSD), formatBudgetStopUSD(microsToUSD(remainingMicros)))
	if usdToMicros(b.SuggestedUSD) > remainingMicros {
		fmt.Fprintf(&q, "案の額は枠の残りを超える。続けるなら、先に flywheel budget %s で枠を上げてから回答する。\n", challengeID)
	}
	fmt.Fprintf(&q, "「%s」と答えると、同じステップを同じ会話で新しい上限で続ける（額は書き換えて答えてよい。足りなければ実行全体の上限も足りない分だけ上がる）。"+
		"「%s」と答えると実行を終える。", budgetRaiseLabel(b.SuggestedUSD), budgetAbortLabel)
	return q.String()
}

// budgetAnswer はオーナーの回答の読み替え。Refusal が空でなければ、答えを送らない。
type budgetAnswer struct {
	Answer   contractAnswer
	StopNote string
	Refusal  string
}

// applyBudgetAnswer は予算の上限の保留への回答 text を契約の答えへ読み替える。上げる回答は、枠の残りに収まれば、
// run の上限額を広げて作業ログに残す（row の上限額も書き換える）。
func (s *Store) applyBudgetAnswer(ctx context.Context, row *contractRunRow, agent *AgentDeclaration, text string) (budgetAnswer, error) {
	text = strings.TrimSpace(text)
	if text == budgetAbortLabel {
		return budgetAnswer{Answer: contractAnswer{Choice: contractChoiceAbortBudget},
			StopNote: fmt.Sprintf("予算の上限の関門で「%s」が選ばれたため、接続ツールの run（%s）を終えた。", budgetAbortLabel, row.ExternalRunID)}, nil
	}
	m := budgetRaiseAnswer.FindStringSubmatch(text)
	if m == nil {
		return budgetAnswer{Refusal: fmt.Sprintf("「上限を〇 USD に上げて続ける」か「%s」の形で答える。", budgetAbortLabel)}, nil
	}
	b := row.RequestedBudget
	amount, err := strconv.ParseFloat(m[1], 64)
	if err != nil || !validBudgetAmount(amount) || amount < minRaisedStepUSD || (b.StepCapped && amount <= b.LimitUSD) {
		return budgetAnswer{Refusal: fmt.Sprintf("新しい上限は %s USD 以上で、ステップの上限に当たったときはいまの上限（%s USD）より大きい額にする。",
			formatBudgetStopUSD(minRaisedStepUSD), formatBudgetStopUSD(b.LimitUSD))}, nil
	}
	actor, err := s.resolveActor()
	if err != nil {
		return budgetAnswer{}, err
	}
	var remaining int64
	if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		remaining, err = contractBudgetRemainingTx(ctx, tx, row, row.CostMicros, agent)
		return err
	}); err != nil {
		return budgetAnswer{}, classifyReadWriteErr(err)
	}
	if usdToMicros(amount) > remaining {
		return budgetAnswer{Refusal: fmt.Sprintf("%s USD は課題の枠の残り（%s USD）を超える。先に flywheel budget で枠を上げてから回答する。",
			formatBudgetStopUSD(amount), formatBudgetStopUSD(microsToUSD(remaining)))}, nil
	}
	if err := s.recordStepBudgetRaise(ctx, actor, row, b, amount, remaining); err != nil {
		return budgetAnswer{}, err
	}
	return budgetAnswer{Answer: raiseBudgetAnswer(amount)}, nil
}

func raiseBudgetAnswer(amount float64) contractAnswer {
	return contractAnswer{Choice: contractChoiceRaiseBudget, Note: formatBudgetStopUSD(amount)}
}

// recordStepBudgetRaise は、上げたことを作業ログに残し、契約の run の上限額を、累計の費用と枠の残りの合計まで広げる
// （中止の判定が、上げて続ける前の上限額で止めないように）。
func (s *Store) recordStepBudgetRaise(ctx context.Context, actor string, row *contractRunRow, b *ContractBudgetStop, amount float64, remaining int64) error {
	maxBudget := max(row.MaxBudget, row.CostMicros+remaining)
	err := s.mutateAs(ctx, actor, ChannelInvoker, VerificationNone, func(tx *sql.Tx, rec *activityRecorder) error {
		if _, err := tx.ExecContext(ctx, `UPDATE contract_run SET max_budget_usd = ? WHERE id = ?`, maxBudget, row.ID); err != nil {
			return err
		}
		after := map[string]any{"external_run_id": row.ExternalRunID, "step": b.Step, "step_spent_usd": b.SpentUSD,
			"step_limit_usd": amount, "budget_remaining_usd": microsToUSD(remaining)}
		if row.TaskID != nil {
			after["task_id"] = formatTaskID(*row.TaskID)
		}
		return rec.record("challenge", row.ChallengeID, activityActionRaiseStepBudget, map[string]any{"step_limit_usd": b.LimitUSD}, after)
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	row.MaxBudget = maxBudget
	return nil
}

// raiseBudgetAsSupervisor は、予算の上限の関門で待つ契約の run の上限を案の額へ上げ、宣言の resume で続ける。上げて
// よくなければオーナーの保留にする。そのタスクを進めてよくなければ何もしない。
func (s *Store) raiseBudgetAsSupervisor(ctx context.Context, in ContractPollInput, row *contractRunRow, connector *Connector, binding *sourceBinding, planVersion, cycleID *int64, rep *ContractRunReport) (*ContractRunReport, error) {
	if ok, err := s.taskMayProceedFor(ctx, row.ChallengeID, row.TaskID); err != nil || !ok {
		return rep, err
	}
	latest, remaining, err := s.loadBudgetStopRun(ctx, rep, in.AgentDecl)
	if err != nil {
		return nil, err
	}
	latest.reqFacts, latest.holdSuccessEnd = row.reqFacts, row.holdSuccessEnd
	ra := rep.RequestedAction
	b := ra.Budget
	ok, err := s.supervisorMayRaise(ctx, latest, b, remaining)
	if err != nil {
		return nil, err
	}
	if !ok || !resumeCarriesAnswer(connector) {
		return rep, s.holdContractBudgetStop(ctx, rep, "", in.AgentDecl)
	}
	command, err := s.fillRowCommandArgs(connector, latest, contractCmdResume, rep.ChallengeID, binding, raiseBudgetAnswer(b.SuggestedUSD))
	if err != nil {
		return nil, err
	}
	if err := s.recordStepBudgetRaise(ctx, supervisorActorName, latest, b, b.SuggestedUSD, remaining); err != nil {
		return nil, err
	}
	workDir := existingContractWorkDir(row, in.WorkDir)
	rrep, err := s.runExistingContractCommand(ctx, in.Client, in.AgentDecl, workDir, latest, "resume", command, planVersion, cycleID, "")
	if err != nil {
		return nil, err
	}
	if rrep.Result != RunResultSucceeded {
		held, err := s.holdReclaimedContractStart(ctx, rrep.RunID, rrep.ChallengeID, contractResumeFailedQuestion(row.ExternalRunID, rrep.Result, rrep.Error), in.AgentDecl)
		rrep.Held = held
		return rrep, err
	}
	// 答えを返した直後に同じ関門の waiting が返っても、次の状態の読みで改めて扱う。
	if rrep.State == ContractStateWaiting && sameRequestedAction(latest, rrep.RequestedAction) {
		return rrep, nil
	}
	if err := s.afterContractRead(ctx, rrep, connector, in.releaseSource()); err != nil {
		return nil, err
	}
	return rrep, nil
}

// encodeContractBudget・decodeContractBudget は contract_run.requested_budget の読み書き（nil は NULL）。
func encodeContractBudget(b *ContractBudgetStop) (any, error) {
	if b == nil {
		return nil, nil
	}
	data, err := json.Marshal(b)
	return string(data), err
}

func decodeContractBudget(s string) (*ContractBudgetStop, error) {
	if s == "" {
		return nil, nil
	}
	var b ContractBudgetStop
	if err := json.Unmarshal([]byte(s), &b); err != nil {
		return nil, fmt.Errorf("contract_run.requested_budget: %w", err)
	}
	return &b, nil
}
