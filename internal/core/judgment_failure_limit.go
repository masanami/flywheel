package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// judgmentLimitHit は判断点（J1・J2・J5）の連続失敗の上限の検出。
type judgmentLimitHit struct {
	Judgment JudgmentPoint
	Count    int
	Limit    int
	// Last は最後に数えた失敗の run（保留の原因の run になる）。
	Last runRow
}

// judgmentFailureLimit は判断点の連続失敗の上限。J3 の failure_limit と同じ値を使う。
func judgmentFailureLimit(decl *AgentDeclaration) int {
	if decl == nil || decl.FailureLimit <= 0 {
		return defaultFailureLimit
	}
	return decl.FailureLimit
}

// loadJudgmentLimitHit は、課題の判断点 j の run を、課題の現在の版（version）に限り、最後の
// 回答済みの保留より後のものだけ数えて、連続失敗の数が limit に達していれば検出を返す。
// 枠超過の run は数えず連続も切らない（J3 の decideLaunch と同じ規則）。
func loadJudgmentLimitHit(ctx context.Context, tx *sql.Tx, challengeID int64, version int, j JudgmentPoint, limit int) (*judgmentLimitHit, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM run WHERE challenge_id = ? AND kind = 'judgment' AND judgment = ? AND challenge_version = ? ORDER BY id ASC`,
		challengeID, string(j), int64(version))
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if len(ids) == 0 {
		return nil, nil
	}

	lastHold, err := loadJudgmentLimitLastHold(ctx, tx, challengeID, j, nil)
	if err != nil {
		return nil, err
	}

	var since []runRow
	for _, id := range ids {
		r, err := loadRunByID(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if r == nil {
			continue
		}
		if lastHold != nil && holdIsAfterRun(*lastHold, *r) {
			continue
		}
		since = append(since, *r)
	}

	count := 0
	reachedHold := true // 連続が、最後の回答済みの保留まで切れていないか
	var last *runRow
	for i := len(since) - 1; i >= 0; i-- {
		r := since[i]
		if r.RateLimited || (j == JudgmentJ5 && r.Result == RunResultSucceeded && isRequalityOutput(r.Output)) {
			continue // 枠超過と、判断の呼び出しをしなかった置き換え（#1535）は、数えず連続も切らない
		}
		if !isCountedFailure(r.Result) {
			reachedHold = false
			break
		}
		count++
		if last == nil {
			rr := r
			last = &rr
		}
	}
	if last != nil && reachedHold && lastHold != nil && lastHold.RetriedFailureLimit {
		count += limit - 1 // スーパーバイザーの retry で閉じた上限の保留: 数えは上限 − 1 から
	}
	if last == nil || count < limit {
		return nil, nil
	}
	return &judgmentLimitHit{Judgment: j, Count: count, Limit: limit, Last: *last}, nil
}

// loadJudgmentLimitLastHold は連続失敗の数えの境になる最後の保留を読む。対象の判断点の
// 上限の保留をスーパーバイザーが retry で閉じた場合だけ、あと 1 回の起動になる印を返す。
// タスクの単位では別タスクの保留を除き、課題全体の保留は境としてだけ扱う。
func loadJudgmentLimitLastHold(ctx context.Context, tx *sql.Tx, challengeID int64, j JudgmentPoint, taskID *int64) (*holdRef, error) {
	var (
		ref                    holdRef
		runID                  sql.NullInt64
		answer, raisedAtString sql.NullString
	)
	runFilter := "judgment = ?"
	holdFilter := holdNotOpenTaskScopedSQL
	retryHoldFilter := ""
	args := []any{string(StopKindJudgmentFailed), string(j)}
	if taskID != nil {
		runFilter += " AND task_id = ?"
		retryHoldFilter = " AND task_id IS NOT NULL"
		holdFilter = "(task_id = ? OR (task_id IS NULL AND " + challengeScopedHoldSQL + "))"
		args = append(args, *taskID)
	}
	args = append(args, challengeID)
	if taskID != nil {
		args = append(args, *taskID)
	}
	err := tx.QueryRowContext(ctx,
		`SELECT id, run_id, answer, raised_at,
			COALESCE(stop_kind = ? AND supervisor_action_id IN
				(SELECT id FROM supervisor_action WHERE hand = 'retry' AND result = 'executed')
			 AND run_id IN (SELECT id FROM run WHERE `+runFilter+`)`+retryHoldFilter+`, 0)
		 FROM hold WHERE challenge_id = ? AND `+holdFilter+` ORDER BY id DESC LIMIT 1`, args...).
		Scan(&ref.ID, &runID, &answer, &raisedAtString, &ref.RetriedFailureLimit)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	case !answer.Valid:
		return nil, nil
	}
	if runID.Valid {
		ref.RunID = &runID.Int64
	}
	if ref.RaisedAt, err = parseTimestamp(raisedAtString.String); err != nil {
		return nil, err
	}
	return &ref, nil
}

// judgmentLimitQuestion は判断点の連続失敗の上限で対応待ちにするときの保留の問い。
func judgmentLimitQuestion(hit *judgmentLimitHit) string {
	q := fmt.Sprintf("判断点 %s の連続失敗の上限に達したため、自動の判断の呼び出しを止めて対応待ちにした（判断点: %s、連続失敗: %d 回、上限: %d）。\n"+
		"直近の失敗: %s（結果: %s）。回答すると、次の周から数え直して再び自動で呼び出す。",
		hit.Judgment, hit.Judgment, hit.Count, hit.Limit, hit.Last.ID, hit.Last.Result)
	if hit.Judgment == JudgmentJ5 && (hit.Last.Result == RunResultInvalidOutput || hit.Last.Result == RunResultMalformed) && hit.Last.Error != "" {
		q += "\n形式不備: " + truncateUTF8(hit.Last.Error, 1000)
	}
	return q
}

// holdForJudgmentFailureLimit は、自動の段が判断点 j を起動する直前に呼ぶ。課題の連続失敗が上限に
// 達していれば、判断を起動せず課題を対応待ち（T11）にして NotStarted（failure_limit）を返す。
// 達していなければ (nil, nil)。want は j を起動してよい課題の状態で、読み直した状態が違えば何もしない。
func (s *Store) holdForJudgmentFailureLimit(ctx context.Context, ch Challenge, j JudgmentPoint, want Status, decl *AgentDeclaration, cycleID string) (ns *NotStarted, skip bool, err error) {
	cid, ok := parseChallengeID(ch.ID)
	if !ok {
		return nil, false, ErrNotFound
	}
	limit := judgmentFailureLimit(decl)
	var hit *judgmentLimitHit
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		h, err := loadJudgmentLimitHit(ctx, tx, cid, ch.Version, j, limit)
		hit = h
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, false, err
	}
	if hit == nil {
		return nil, false, nil
	}
	_, err = s.transitionAsInvoker(ctx, hit.Last.ID, ch.ID, OpHold, func(ctx context.Context, tc *transitionCtx) error {
		if tc.current.Status != want || tc.current.Version != ch.Version {
			return errReconcileNotEligible
		}
		_, err := s.insertHoldWithOccurrenceOptions(ctx, tc, judgmentLimitQuestion(hit), holdReasonFailureLimit, cycleID, stopHoldOptions(StopKindJudgmentFailed, s.liveDeclaration(decl)))
		return err
	})
	if err != nil {
		if errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrTerminalState) || errors.Is(err, errReconcileNotEligible) {
			return nil, true, nil // 課題が対象でなくなった。起動しない
		}
		return nil, false, err
	}
	return &NotStarted{ChallengeID: ch.ID, Reason: NotStartedFailureLimit,
		Detail: fmt.Sprintf("%s: %d consecutive failures (limit %d)", hit.Judgment, hit.Count, hit.Limit)}, false, nil
}

// loadJ8LimitHit は課題を持たない J8 の run を新しい方から数え、連続失敗の数が limit に達していれば検出を返す。
// 枠超過の run は数えず連続も切らない。成功（または終了していない run）で連続は切れる。J8 は課題を持たないので
// 課題の版・保留では区切らない（回答する保留が無い）。
func loadJ8LimitHit(ctx context.Context, tx *sql.Tx, limit int) (*judgmentLimitHit, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, result, rate_limited FROM run
		 WHERE kind = 'judgment' AND judgment = ? AND challenge_id IS NULL AND rate_limited = 0 ORDER BY id DESC`, string(JudgmentJ8))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	count := 0
	var last *runRow
	for rows.Next() {
		var (
			id          int64
			result      sql.NullString
			rateLimited bool
		)
		if err := rows.Scan(&id, &result, &rateLimited); err != nil {
			return nil, err
		}
		if rateLimited {
			continue
		}
		if !isCountedFailure(RunResult(result.String)) {
			break
		}
		count++
		if last == nil {
			last = &runRow{ID: formatRunID(id), Result: runResult(result.String)}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if last == nil || count < limit {
		return nil, nil
	}
	return &judgmentLimitHit{Judgment: JudgmentJ8, Count: count, Limit: limit, Last: *last}, nil
}

// judgmentBudgetRepeatLimit は、同じ入力・同じ上限額のまま、結果 budget_exhausted で終わった判断点の run を
// 自動で呼び直す回数の上限（flywheel#1925）。上限額だけで決まる失敗は何度呼び直しても同じ結果になるので、
// failure_limit（宣言）とは別の定数にする。
const judgmentBudgetRepeatLimit = 2

// judgmentBudgetLoopHit は、同じ入力のまま上限額に当たり続けている判断点の検出。
type judgmentBudgetLoopHit struct {
	Judgment JudgmentPoint
	Count    int
	// MaxBudgetMicros は、数えた run のうち最も新しいものの上限額。
	MaxBudgetMicros int64
}

func (h *judgmentBudgetLoopHit) detail() string {
	return fmt.Sprintf("%s: %d consecutive budget_exhausted runs with the same input (limit %d, run budget %.2f USD); raise the judgment budget or run it for this challenge by ID",
		h.Judgment, h.Count, judgmentBudgetRepeatLimit, microsToUSD(h.MaxBudgetMicros))
}

// loadJudgmentBudgetLoopHit は、課題の判断点 j の run を、課題の現在の版に限って新しい方から読み、
// 「結果が budget_exhausted・その run の上限額がいまの上限額 budgetMicros 以上・その run の開始より後に
// 課題の未分類の発生が増えていない」run が judgmentBudgetRepeatLimit 回続いていれば検出を返す。
// 枠超過の run は数えず連続も切らない。ほかの結果の run・上限額を上げる前の run・発生が増える前の run で
// 連続は切れる（入力か上限額が変われば、また呼べる）。未分類の発生を入力にするのは J6 なので、いまは J6 だけが使う。
func loadJudgmentBudgetLoopHit(ctx context.Context, tx *sql.Tx, challengeID int64, version int, j JudgmentPoint, budgetMicros int64) (*judgmentBudgetLoopHit, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT r.result, r.rate_limited, r.max_budget_usd,
			NOT EXISTS (SELECT 1 FROM occurrence o WHERE o.challenge_id = r.challenge_id AND o.cause IS NULL AND o.created_at > r.started_at)
		 FROM run r WHERE r.challenge_id = ? AND r.kind = 'judgment' AND r.judgment = ? AND r.challenge_version = ?
		 ORDER BY r.id DESC`, challengeID, string(j), int64(version))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	hit := &judgmentBudgetLoopHit{Judgment: j}
	for rows.Next() {
		var (
			result      sql.NullString
			rateLimited bool
			maxBudget   int64
			sawAll      bool
		)
		if err := rows.Scan(&result, &rateLimited, &maxBudget, &sawAll); err != nil {
			return nil, err
		}
		if rateLimited {
			continue
		}
		if RunResult(result.String) != RunResultBudgetExhausted || maxBudget < budgetMicros || !sawAll {
			break
		}
		if hit.Count == 0 {
			hit.MaxBudgetMicros = maxBudget
		}
		hit.Count++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if hit.Count < judgmentBudgetRepeatLimit {
		return nil, nil
	}
	return hit, nil
}

// loadJ6AutoExclusion は、自動の選択が課題の J6 を見送る訳（not_started の詳細）を返す。見送らなければ ""。
// 見送るのは、結果の失敗の連続が failure_limit に達したときと、同じ入力のまま上限額に当たり続けているとき。
func loadJ6AutoExclusion(ctx context.Context, tx *sql.Tx, cid int64, version int, decl *AgentDeclaration) (string, error) {
	limit := judgmentFailureLimit(decl)
	hit, err := loadJudgmentLimitHit(ctx, tx, cid, version, JudgmentJ6, limit)
	if err != nil {
		return "", err
	}
	if hit != nil {
		return fmt.Sprintf("%s: %d consecutive failures (limit %d)", hit.Judgment, hit.Count, hit.Limit), nil
	}
	if decl == nil {
		return "", nil
	}
	loop, err := loadJudgmentBudgetLoopHit(ctx, tx, cid, version, JudgmentJ6, usdToMicros(decl.JudgmentBudgetFor(JudgmentJ6)))
	if err != nil || loop == nil {
		return "", err
	}
	return loop.detail(), nil
}
