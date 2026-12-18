package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// runJ5Correctable asks for at most one corrective output, reusing the same
// verified worktree and data. A correction never changes the verdict to met
// mechanically. Both attempts use the ordinary costs, runs and cycle guard.
func (s *Store) runJ5Correctable(ctx context.Context, in J5AutoInput, jc *JudgmentCycle, runIn RunJudgmentInput,
	expectedCount int, taskScope bool, allowMismatchRetry func(context.Context, *j5ValidatedOutput) (bool, error),
	stillCurrent func(context.Context, *sql.Tx) (bool, error)) (*RunJudgmentResult, *NotStarted, error) {
	launch := func(input RunJudgmentInput) (*RunJudgmentResult, *NotStarted, error) {
		if jc != nil {
			return jc.RunJudgment(ctx, s, input)
		}
		input.CycleID = &in.CycleID
		res, err := s.RunJudgment(ctx, input)
		return res, nil, err
	}
	res, ns, err := launch(runIn)
	if err != nil || ns != nil || res == nil {
		return res, ns, err
	}
	problem, mismatch, err := s.j5FormatProblem(ctx, res, expectedCount, allowMismatchRetry)
	if err != nil || problem == "" {
		return res, nil, err
	}
	remaining := microsToUSD(usdToMicros(runIn.MaxBudgetUSD) - usdToMicros(res.CostUSD))
	current, err := s.j5ScopeCurrent(ctx, stillCurrent)
	if err != nil {
		return nil, nil, err
	}
	if !current {
		return s.finishJ5Format(ctx, res, problem+"（検証対象が変わったため再出力しない）", false)
	}
	if remaining <= 0 || judgmentFailureLimit(in.AgentDecl) <= 1 {
		return s.finishJ5Format(ctx, res, problem, mismatch)
	}
	if err := s.checkCycleBudget(ctx, in.CycleID, remaining); err != nil {
		if _, refused := cycleRefusal(err); !refused {
			return nil, nil, err
		}
		return s.finishJ5Format(ctx, res, problem, mismatch)
	}
	// Record the first output as invalid rather than allowing it to
	// determine any approval, even if starting the second run later fails.
	if _, _, err := s.finishJ5Format(ctx, res, problem, false); err != nil {
		return nil, nil, err
	}
	hit, err := s.j5CorrectionLimitHit(ctx, in, runIn, taskScope)
	if err != nil || hit {
		return res, nil, err
	}
	runIn.MaxBudgetUSD = remaining
	runIn.Sections = append(append([]JudgmentDataSection(nil), runIn.Sections...), JudgmentDataSection{
		Label:   "前回の出力の形式不備",
		Content: fmt.Sprintf("前回の検証結果 %s は形式を満たさなかった。%s。同じ証拠と判定基準で構造化出力を返し直す。確認していない実物を作らない。証拠が不足し判断できなければ uncertain と具体的な問いを返す。", res.RunID, problem),
	})
	next, ns, err := launch(runIn)
	if _, refused := cycleRefusal(err); ns != nil || refused || errors.Is(err, ErrRunInProgress) {
		return res, nil, nil // first run (failed) is already recorded
	}
	if err != nil || next == nil {
		return nil, nil, err
	}
	if next.Result == RunResultSucceeded {
		// The correction used the first attempt's evidence: never map it
		// after the target scope changed during either attempt.
		current, err := s.j5ScopeCurrent(ctx, stillCurrent)
		if err != nil {
			return nil, nil, err
		}
		if !current {
			return s.finishJ5Format(ctx, next, "再出力中に検証対象が変わった", false)
		}
	}
	problem, mismatch, err = s.j5FormatProblem(ctx, next, expectedCount, allowMismatchRetry)
	if err != nil {
		return nil, nil, err
	}
	return s.finishJ5Format(ctx, next, problem, mismatch)
}

func (s *Store) j5ScopeCurrent(ctx context.Context, stillCurrent func(context.Context, *sql.Tx) (bool, error)) (bool, error) {
	var current bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		current, err = stillCurrent(ctx, tx)
		return err
	})
	return current, classifyReadWriteErr(err)
}

func (s *Store) j5FormatProblem(ctx context.Context, res *RunJudgmentResult, expectedCount int,
	allowMismatchRetry func(context.Context, *j5ValidatedOutput) (bool, error)) (problem string, mismatch bool, err error) {
	if res.RateLimited || ctx.Err() != nil {
		return "", false, nil
	}
	switch res.Result {
	case RunResultSucceeded:
		v, problem := inspectJ5Output(res.StructuredOutput)
		if problem != "" {
			return problem, false, nil
		}
		if expectedCount > 0 && v.Verdict == J5VerdictMet && len(v.Actual) != expectedCount {
			allow, err := allowMismatchRetry(ctx, v)
			if err != nil {
				return "", false, err
			}
			if allow {
				return fmt.Sprintf("met の actual は %d 件必要だが %d 件だった", expectedCount, len(v.Actual)), true, nil
			}
		}
	case RunResultInvalidOutput, RunResultMalformed:
		// Provider schema validation may already have rejected the output.
		// Keep its error in the run; do not reinterpret launch/network errors.
		problem := "構造化出力が無いか、スキーマに一致しない"
		if expectedCount > 0 {
			problem += fmt.Sprintf("。met の actual は予想と同じ %d 件必要", expectedCount)
		}
		rid, ok := parseRunID(res.RunID)
		if !ok {
			return problem, false, nil
		}
		err := s.db.Read(ctx, func(tx *sql.Tx) error {
			row, err := loadRunByID(ctx, tx, rid)
			if err == nil && row != nil && row.Error != "" {
				problem += ": " + truncateUTF8(row.Error, 1000)
			}
			return err
		})
		return problem, false, classifyReadWriteErr(err)
	}
	return "", false, nil
}

// Actual count mismatch has its existing M4H44 human-hold fallback. Other
// malformed output remains a failed run and is never mapped as a success.
func (s *Store) finishJ5Format(ctx context.Context, res *RunJudgmentResult, problem string, mismatch bool) (*RunJudgmentResult, *NotStarted, error) {
	if problem != "" && !mismatch && res.Result == RunResultSucceeded {
		if err := s.invalidateRunOutputWithReason(ctx, res.RunID, "J5: "+problem); err != nil {
			return nil, nil, err
		}
		res.Result = RunResultInvalidOutput
	}
	return res, nil, nil
}

func (s *Store) j5CorrectionLimitHit(ctx context.Context, in J5AutoInput, runIn RunJudgmentInput, taskScope bool) (bool, error) {
	cid, _ := parseChallengeID(runIn.ChallengeID)
	var hit *judgmentLimitHit
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		ch, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if taskScope {
			hit, err = loadTaskJ5FormatLimitHit(ctx, tx, cid, *runIn.TaskID, ch.Version, judgmentFailureLimit(in.AgentDecl))
		} else {
			hit, err = loadJudgmentLimitHit(ctx, tx, cid, ch.Version, JudgmentJ5, judgmentFailureLimit(in.AgentDecl))
		}
		return err
	})
	return hit != nil, classifyReadWriteErr(err)
}

// Only format failures in the same task and challenge version count here.
// 判断の呼び出しをしなかった置き換え（出力に requality。#1535）は、連続を切らないよう、数える窓からも外す。
// Ordinary task failures and the existing not_met/rework rule are untouched.
func loadTaskJ5FormatLimitHit(ctx context.Context, tx *sql.Tx, cid, tid int64, version, limit int) (*judgmentLimitHit, error) {
	lastHold, err := loadJudgmentLimitLastHold(ctx, tx, cid, JudgmentJ5, &tid)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, result, started_at FROM run
		WHERE challenge_id = ? AND task_id = ? AND challenge_version = ? AND kind = 'judgment' AND judgment = 'J5' AND rate_limited = 0
		AND NOT (result = 'succeeded' AND output LIKE '%`+requalityOutputMarker+`%')
		ORDER BY id DESC LIMIT ?`, cid, tid, version, limit)
	if err != nil {
		return nil, err
	}
	var last int64
	count := 0
	reachedHold := true
	for rows.Next() {
		var id int64
		var result sql.NullString
		var startedAt string
		if err := rows.Scan(&id, &result, &startedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if lastHold != nil {
			at, err := parseTimestamp(startedAt)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			if holdIsAfterRun(*lastHold, runRow{ID: formatRunID(id), StartedAt: at}) {
				break
			}
		}
		if !result.Valid || (result.String != string(RunResultInvalidOutput) && result.String != string(RunResultMalformed)) {
			reachedHold = false
			break
		}
		if count == 0 {
			last = id
		}
		count++
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	if count > 0 && reachedHold && lastHold != nil && lastHold.RetriedFailureLimit {
		count += limit - 1
	}
	if count < limit {
		return nil, nil
	}
	r, err := loadRunByID(ctx, tx, last)
	if err != nil || r == nil {
		return nil, err
	}
	return &judgmentLimitHit{Judgment: JudgmentJ5, Count: count, Limit: limit, Last: *r}, nil
}

func (s *Store) holdTaskJ5FormatLimit(ctx context.Context, in J5AutoInput, ch Challenge, scope *j5TaskScope) (bool, error) {
	cid, tid := challengeIntID(&ch), taskIntID(&scope.Task)
	var hit *judgmentLimitHit
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		hit, err = loadTaskJ5FormatLimitHit(ctx, tx, cid, tid, ch.Version, judgmentFailureLimit(in.AgentDecl))
		return err
	}); err != nil {
		return false, classifyReadWriteErr(err)
	}
	if hit == nil {
		return false, nil
	}
	_, err := s.transitionAsInvoker(ctx, hit.Last.ID, ch.ID, OpHold, func(ctx context.Context, tc *transitionCtx) error {
		current, err := j5TaskStillCurrent(ctx, tc.tx, cid, scope)
		if err != nil {
			return err
		}
		if !current || tc.current.Version != ch.Version {
			return errReconcileNotEligible
		}
		tc.taskID = &tid
		opts, err := taskStopOptions(ctx, tc, stopHoldOptions(StopKindJudgmentFailed, s.liveDeclaration(in.AgentDecl)))
		if err != nil {
			return err
		}
		_, err = s.insertHoldWithOccurrenceOptions(ctx, tc, judgmentLimitQuestion(hit), holdReasonFailureLimit, in.CycleID, opts)
		return err
	})
	if errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) || errors.Is(err, errReconcileNotEligible) {
		return false, nil
	}
	return err == nil, err
}
