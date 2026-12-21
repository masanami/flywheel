package core

import (
	"context"
	"database/sql"
	"errors"
	"sort"
)

// loadLaunchHistoryWindow は loadLaunchHistoryWith の、1 つのタスク・1 つの計画の版に絞った読み（reads.taskID・reads.planVersion）。
// 終わった実行が増えても、受け取る行と問い合わせの数が増えないようにする。判定の結果は全件を読む版と同じ。
//
//   - 委譲の run は、そのタスク（タスクに結び付かない run を含む）・その計画の版のものを、新しい方から 4 件ずつ読む。
//     連続失敗の数え・起動の形の判定が見るのは、末尾から「数えない結果の run」か「最後の回答済みの保留より前の run」までなので、
//     そこへ届いたら読むのをやめる（届かなければ最後まで読む）。
//   - 再開の元をたどる run（resumed_from_run_id）は、窓に無ければ足す。
//   - J5 は、そのタスク・その計画の版で結果が succeeded のものだけ（差し戻しの数えが見るのはこれだけ）。
//   - 回答の元になる run は、窓の最も古い run より後のものだけ（再開の元の run より後のものしか見ない）。
func loadLaunchHistoryWindow(ctx context.Context, tx *sql.Tx, challengeID int64, reads *historyReads) (*launchHistory, error) {
	h := &launchHistory{}
	var err error
	if h.Holds, err = loadHoldRefs(ctx, tx, challengeID); err != nil {
		return nil, err
	}
	var lastHold *holdRef
	if n := len(h.Holds); n > 0 && h.Holds[n-1].Answer != nil {
		lastHold = &h.Holds[n-1]
	}

	var runs []runRow // 新しい順
	before := int64(1) << 62
	for done := false; !done; {
		rows, err := tx.QueryContext(ctx, lightRunSelectColumns+` WHERE challenge_id = ? AND kind = 'delegate' AND plan_version = ? AND (task_id IS NULL OR task_id = ?) AND id < ? ORDER BY id DESC LIMIT ?`,
			challengeID, reads.planVersion, reads.taskID, before, launchHistoryChunk)
		if err != nil {
			return nil, err
		}
		n := 0
		for rows.Next() {
			r, err := scanRunRow(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			n++
			before = runIntID(*r)
			runs = append(runs, *r)
			if windowTerminates(lastHold, *r) {
				done = true
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
		if n < launchHistoryChunk {
			done = true
		}
	}
	have := map[int64]bool{}
	for _, r := range runs {
		have[runIntID(r)] = true
	}
	// 再開の元をたどる run を足す（窓の外でも、起動の形の判定が引く）。
	for i := 0; i < len(runs); i++ {
		src := runs[i].ResumedFromRunID
		if src == nil {
			continue
		}
		id, ok := parseRunID(*src)
		if !ok || have[id] {
			continue
		}
		r, err := loadRunByIDLight(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if r == nil {
			continue
		}
		have[id] = true
		runs = append(runs, *r)
	}
	sort.Slice(runs, func(i, k int) bool { return runIntID(runs[i]) < runIntID(runs[k]) })
	h.Runs = runs
	minRun := int64(0)
	if len(runs) > 0 {
		minRun = runIntID(runs[0])
	}

	var jlight []runRow
	jrows, err := tx.QueryContext(ctx, lightRunSelectColumns+` WHERE challenge_id = ? AND kind = 'judgment' AND judgment = 'J5' AND result = ? AND plan_version = ? AND (task_id IS NULL OR task_id = ?) ORDER BY id ASC`,
		challengeID, string(RunResultSucceeded), reads.planVersion, reads.taskID)
	if err != nil {
		return nil, err
	}
	for jrows.Next() {
		r, err := scanRunRow(jrows)
		if err != nil {
			_ = jrows.Close()
			return nil, err
		}
		jlight = append(jlight, *r)
	}
	if err := jrows.Err(); err != nil {
		_ = jrows.Close()
		return nil, err
	}
	_ = jrows.Close()
	for _, lr := range jlight { // 検査に出力を見るので、出力つきで読み直す
		r, err := loadRunByID(ctx, tx, runIntID(lr))
		if err != nil {
			return nil, err
		}
		if r != nil {
			h.Verifications = append(h.Verifications, *r)
		}
	}

	arows, err := tx.QueryContext(ctx, `SELECT id FROM run WHERE challenge_id = ? AND kind = 'judgment' AND judgment = 'J4' AND id > ?
		UNION SELECT run_id FROM supervisor_action
		WHERE challenge_id = ? AND stop_kind = ? AND hand = 'answer' AND result = 'executed' AND run_id IS NOT NULL AND run_id > ?
		ORDER BY 1 ASC`, challengeID, minRun, challengeID, string(StopKindChildQuestion), minRun)
	if err != nil {
		return nil, err
	}
	var aids []int64
	for arows.Next() {
		var id int64
		if err := arows.Scan(&id); err != nil {
			_ = arows.Close()
			return nil, err
		}
		aids = append(aids, id)
	}
	if err := arows.Err(); err != nil {
		_ = arows.Close()
		return nil, err
	}
	_ = arows.Close()
	for _, id := range aids {
		r, err := loadRunForHistory(ctx, tx, id, reads, func(r *runRow) bool { return r.Result == RunResultSucceeded })
		if err != nil {
			return nil, err
		}
		if r != nil {
			h.AnswerRuns = append(h.AnswerRuns, *r)
		}
	}

	if h.SendBacks, err = loadSendBackRefs(ctx, tx, challengeID); err != nil {
		return nil, err
	}

	// タスクの列を持たない保留の絞りに使う、原因の run が別のタスクのものか。
	for _, hd := range h.Holds {
		if hd.TaskID != nil || hd.RunID == nil {
			continue
		}
		var task sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT task_id FROM run WHERE id = ?`, *hd.RunID).Scan(&task)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if task.Valid && task.Int64 != reads.taskID {
			if h.foreign == nil {
				h.foreign = map[int64]bool{}
			}
			h.foreign[*hd.RunID] = true
		}
	}
	return h, nil
}

// windowTerminates は、新しい方から数えた run r が、連続失敗の数え・起動の形の判定の遡りの終わりか。
// 最後の回答済みの保留より前の run、または連続失敗に数えない結果の run（枠超過の run は数えず切らない）。
func windowTerminates(lastHold *holdRef, r runRow) bool {
	if lastHold != nil && holdIsAfterRun(*lastHold, r) {
		return true
	}
	return !r.RateLimited && !isCountedFailure(r.Result)
}
