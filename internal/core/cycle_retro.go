package core

// このファイルは振り返りの側（学びと改修の提案）を持つ（docs/features/reflection-side.md）。ラウンドの繰り返し、
// 自動で始めるときの数え、ほかの側から振り返りの側を始める判定と、振り返りの側から計画の側を始める判定。

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

// runRetroRounds は「学び → 改修の提案」のラウンドを、学べる課題が無くなり改修の提案の条件を満たさなくなるまで、
// 間隔を置かずに繰り返す。止める指示は段の切れ目で読む。1 つの周の中では、呼んだ後に出来事が増えていない課題の学びと
// 改修の提案を呼び直さない（失敗した呼び出しは次の周へ回し、1 つの周で失敗の上限まで使わない）。
func (s *Store) runRetroRounds(ctx context.Context, in CycleRunInput, cycleID string, jc *JudgmentCycle) ([]CyclePhaseResult, CycleEndReason, error) {
	var phases []CyclePhaseResult
	noProgress := 0
	baseCtx := ctx
	finish := func(reason CycleEndReason) ([]CyclePhaseResult, CycleEndReason, error) {
		phases = padAdvancePhases(in, phases)
		for i := range phases {
			phases[i].NotStarted = uniqueNotStarted(phases[i].NotStarted)
		}
		return phases, reason, nil
	}
	for round := 1; ; round++ {
		snapshot, err := s.readCycleScope(baseCtx)
		if err != nil {
			return nil, "", err
		}
		ctx = context.WithValue(baseCtx, cycleScopeKey{}, snapshot)
		if reason, ended, err := s.retroEndReason(ctx, cycleID, jc, nil); err != nil {
			return nil, "", err
		} else if ended {
			return finish(reason)
		}
		before, err := s.countCycleRuns(ctx, cycleID)
		if err != nil {
			return nil, "", err
		}

		j6, err := s.LearnJ6(ctx, J6AutoInput{
			AgentDecl: in.AgentDecl, Invoker: in.Invoker, CycleID: cycleID, Cycle: jc,
			// 2 回目からは、呼んだ後に出来事が増えていない課題を呼び直さない。
			skipAttempted: round > 1,
		})
		if err != nil {
			return nil, "", err
		}
		res := []CyclePhaseResult{{Phase: CyclePhaseLearn, Items: j6.Items, NotStarted: j6.NotStarted}}
		if stop, err := s.cycleStopRequested(ctx, cycleID); err != nil {
			return nil, "", err
		} else if stop {
			phases = mergeRoundPhases(phases, padAdvancePhases(in, res))
			if err := s.SetCycleRounds(ctx, cycleID, round); err != nil {
				return nil, "", err
			}
			return finish(CycleEndStopped)
		}

		improve := CyclePhaseResult{Phase: CyclePhaseImprove, Skipped: cycleScopeRestricted(ctx)}
		call := !improve.Skipped
		if call {
			// 1 回目は成功した呼び出し、2 回目からは結果を問わず、最後の呼び出しより後に対象が増えていなければ呼ばない。
			if err := s.db.Read(ctx, func(tx *sql.Tx) error {
				var err error
				call, err = j8HasNew(ctx, tx, round == 1)
				return err
			}); err != nil {
				return nil, "", classifyReadWriteErr(err)
			}
		}
		if call {
			j8, err := s.ImproveJ8(ctx, ImproveJ8Input{
				AgentDecl: in.AgentDecl, ConnDecl: in.ConnDecl, Invoker: in.Invoker, SlotGit: in.Git,
				CycleID: cycleID, Cycle: jc,
			})
			if err != nil {
				return nil, "", err
			}
			improve.ImproveItems, improve.NotStarted = j8.ImproveItems(), j8.NotStarted
		}
		res = append(res, improve)
		phases = mergeRoundPhases(phases, res)
		if err := s.SetCycleRounds(ctx, cycleID, round); err != nil {
			return nil, "", err
		}

		if reason, ended, err := s.retroEndReason(ctx, cycleID, jc, res); err != nil {
			return nil, "", err
		} else if ended {
			return finish(reason)
		}
		due, err := s.readRetroDue(ctx, in.AgentDecl, true)
		if err != nil {
			return nil, "", err
		}
		if due.learn == 0 && !due.improve {
			return finish(CycleEndSettled)
		}
		// 残っているのに、この周で 1 件も呼べないラウンドが続いたら終わる（ほかの側の進みは数えない）。
		after, err := s.countCycleRuns(ctx, cycleID)
		if err != nil {
			return nil, "", err
		}
		if before != after {
			noProgress = 0
			continue
		}
		if noProgress++; noProgress >= cycleStalledRounds {
			return finish(CycleEndStalled)
		}
	}
}

// retroEndReason は、止める指示・利用上限・費用の上限で振り返りの側を終える理由を返す。費用の不足は、自分の周に
// 止まりの印を書かないので、そのラウンドで起動しなかった理由（res）からも読む。
func (s *Store) retroEndReason(ctx context.Context, cycleID string, jc *JudgmentCycle, res []CyclePhaseResult) (CycleEndReason, bool, error) {
	stop, err := s.cycleStopRequested(ctx, cycleID)
	if err != nil {
		return "", false, err
	}
	rate, budget, err := s.cycleHalt(ctx, cycleID)
	if err != nil {
		return "", false, err
	}
	reason, ended := roundEndReason(stop, jc.RateLimited() || rate, roundHitCycleBudget(res) || budget)
	return reason, ended, nil
}

// uniqueNotStarted は、ラウンドをまたいで繰り返した「起動しなかったもの」を、課題と理由ごとに 1 件にする。
func uniqueNotStarted(in []NotStarted) []NotStarted {
	type key struct {
		challenge string
		reason    NotStartedReason
	}
	seen := map[key]bool{}
	var out []NotStarted
	for _, ns := range in {
		k := key{ns.ChallengeID, ns.Reason}
		if !seen[k] {
			seen[k] = true
			out = append(out, ns)
		}
	}
	return out
}

// countCycleRuns は周 cycleID が起動した run の数。
func (s *Store) countCycleRuns(ctx context.Context, cycleID string) (int, error) {
	var n int
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM run WHERE cycle_id = ?`, cycleDBIDOf(cycleID)).Scan(&n)
	})
	return n, classifyReadWriteErr(err)
}

// retroDue は、振り返りの側を自動で始める・続ける理由。learn は学べる課題の数、improve は改修の提案を呼ぶ番か。
type retroDue struct {
	learn   int
	improve bool
}

func (s *Store) readRetroDue(ctx context.Context, agent *AgentDeclaration, freshOnly bool) (retroDue, error) {
	var due retroDue
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		due, err = s.retroDueTx(ctx, tx, agent, freshOnly)
		return err
	})
	return due, classifyReadWriteErr(err)
}

// retroDueTx は自動の数え。見送る課題（読めない入力・連続の失敗の上限・同じ入力のまま上限額に当たり続けている）は数えない（同じ課題で始め直しを繰り返さない）。
// 改修の提案は、最後に成功した呼び出しより後に対象の出来事が増えていなければ数えない（提案 0 件の出来事が残るだけで呼び続けない）。
//
// freshOnly は、周の中の次のラウンド・振り返りの側の始め直し・ほかの側のラウンドの終わりの数え方で、呼んだ後に出来事が
// 増えていない学びと改修の提案（失敗・記憶へ写せなかった）も数えない。ほかのきっかけ（サイクルの終わり・利用者の操作）では
// 数える（次の周で呼び直す）。
func (s *Store) retroDueTx(ctx context.Context, tx *sql.Tx, agent *AgentDeclaration, freshOnly bool) (retroDue, error) {
	var due retroDue
	ids, err := selectJ6AutoTargets(ctx, tx)
	if err != nil {
		return due, err
	}
	for _, cid := range ids {
		if freshOnly {
			attempted, err := j6Attempted(ctx, tx, cid)
			if err != nil {
				return due, err
			}
			if attempted {
				continue
			}
		}
		ch, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return due, err
		}
		excluded, err := loadJ6AutoExclusion(ctx, tx, cid, ch.Version, agent)
		if err != nil {
			return due, err
		}
		if excluded != "" {
			continue
		}
		if err := loadJ6ContextTx(ctx, tx, cid, &j6Context{}); errors.Is(err, errJ6InputUnreadable) {
			continue
		} else if err != nil {
			return due, err
		}
		due.learn++
	}
	if cycleScopeRestricted(ctx) {
		return due, nil
	}
	n, err := s.countImprove(ctx, tx, agent)
	if err != nil || n == 0 {
		return due, err
	}
	due.improve, err = j8HasNew(ctx, tx, !freshOnly)
	return due, err
}

// j6Attempted は、課題の未分類の発生がどれも、学びの呼び出し（結果を問わない）より前のものか。
func j6Attempted(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var attempted bool
	err := tx.QueryRowContext(ctx,
		`WITH last AS (SELECT MAX(started_at) AS at FROM run WHERE challenge_id = ?1 AND judgment = ?2)
		 SELECT last.at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM occurrence o
		   WHERE o.challenge_id = ?1 AND o.cause IS NULL AND o.created_at > last.at) FROM last`,
		cid, string(JudgmentJ6)).Scan(&attempted)
	return attempted, err
}

// j8HasNew は、最後の改修の提案の呼び出し（succeededOnly なら成功したもの）より後に対象の出来事が増えたか
// （呼び出しが無ければ真）。
func j8HasNew(ctx context.Context, tx *sql.Tx, succeededOnly bool) (bool, error) {
	var has bool
	err := tx.QueryRowContext(ctx,
		`WITH last AS (SELECT id, started_at FROM run WHERE judgment = ?1 AND (NOT ?2 OR result = ?3) ORDER BY id DESC LIMIT 1)
		 SELECT NOT EXISTS (SELECT 1 FROM last) OR EXISTS (SELECT 1 FROM occurrence o, last
		   WHERE o.handled IS NULL AND o.outcome = ?4 AND o.cause IS NOT NULL AND o.cause NOT IN (?5, ?6)
		     AND (o.classified_run_id > last.id OR o.created_at > last.started_at))`,
		string(JudgmentJ8), succeededOnly, string(RunResultSucceeded), string(OccurrenceOutcomeBad),
		string(OccurrenceCausePerformance), string(OccurrenceCauseNone)).Scan(&has)
	return has, err
}

// retroStartDue は、振り返りの側を自動で始める番か。始められるものがあっても、共有の上限に、呼ぶ判断点の上限額の 2 倍
// （呼んだ後の余りを含む）の余りが無い間は始めない（何も呼ばない周を、きっかけのたびに作らない）。
func (s *Store) retroStartDue(ctx context.Context, agent *AgentDeclaration, freshOnly bool) (bool, error) {
	if agent == nil || !agent.AutoCycle {
		return false, nil
	}
	reason, err := s.CheckCycleStart(ctx, agent, CycleSideRetro)
	if err != nil || reason != CycleStartStarted {
		return false, err
	}
	scoped, err := s.cycleScopedContext(ctx)
	if err != nil {
		return false, err
	}
	due, err := s.readRetroDue(scoped, agent, freshOnly)
	if err != nil {
		return false, err
	}
	var calls []float64
	if due.learn > 0 {
		calls = append(calls, agent.JudgmentBudgetFor(JudgmentJ6))
	}
	if due.improve {
		calls = append(calls, agent.JudgmentBudgetFor(JudgmentJ8))
	}
	if len(calls) == 0 {
		return false, nil
	}
	var spent, reserved int64
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		spent, reserved, err = sharedUsageTx(ctx, tx)
		return err
	}); err != nil {
		return false, classifyReadWriteErr(err)
	}
	return spent+reserved+2*usdToMicros(slices.Min(calls)) <= usdToMicros(s.currentCycleBudgetUSD(agent.CycleBudgetUSD)), nil
}

// RetroDueAfterOperation は、利用者の操作 trigger が成立した後に、振り返りの側を始める番かを返す。対象の操作は、
// 承認（完了と反映）と取り下げ。ほかの操作の後は始めない。
func (s *Store) RetroDueAfterOperation(ctx context.Context, agent *AgentDeclaration, trigger string) (bool, error) {
	if trigger != CycleTriggerApprove && trigger != CycleTriggerWithdraw {
		return false, nil
	}
	return s.retroStartDue(ctx, agent, false)
}

// startRetroIfDue は、計画の側・実行の側のラウンドの終わり（roundEnd）とサイクルの終わりに、振り返りの側を始める番なら始める。
func (s *Store) startRetroIfDue(ctx context.Context, in CycleRunInput, roundEnd bool) error {
	if in.StartSide == nil || (in.Side != CycleSidePlan && in.Side != CycleSideExec) {
		return nil
	}
	// 始めるかは、決める直前に読み直した値で見る。宣言を読めなければ、最後に読めた値が「する」でも始めない。
	decl, fresh := s.startDeclaration(in.AgentDecl)
	if !fresh {
		return nil
	}
	due, err := s.retroStartDue(ctx, decl, roundEnd)
	if err != nil || !due {
		return err
	}
	return in.StartSide(ctx, CycleSideRetro)
}

// startPlanAfterRetro は、振り返りの側の周が起票した（項目を足した）課題があり、計画の側に進めるものがあれば、計画の側を始める。
func (s *Store) startPlanAfterRetro(ctx context.Context, in CycleRunInput, cycleID string) error {
	if in.StartSide == nil {
		return nil
	}
	// 始めるかは、決める直前に読み直した値で見る。宣言を読めなければ、最後に読めた値が「する」でも始めない。
	decl, fresh := s.startDeclaration(in.AgentDecl)
	if !fresh || !decl.AutoCycle {
		return nil
	}
	var filed bool
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM run r JOIN activity a ON a.run_id = r.id WHERE r.cycle_id = ?1
			   AND (a.action = ?2 OR (a.action = ?3 AND json_array_length(a.after, '$.followups') > 0)))`,
			cycleDBIDOf(cycleID), ActivityActionImprovement, ActivityActionLearn).Scan(&filed)
	}); err != nil {
		return classifyReadWriteErr(err)
	}
	if !filed {
		return nil
	}
	reason, err := s.CheckCycleStart(ctx, decl, CycleSidePlan)
	if err != nil || reason != CycleStartStarted {
		return err
	}
	return in.StartSide(ctx, CycleSidePlan)
}
