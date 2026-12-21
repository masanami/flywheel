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
//   - J5 は、そのタスク・その計画の版で結果が succeeded のものを、新しい方から読み、数え直しの境（loadJ5Window）で止める。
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

	// 差し戻しの数えと、タスクの列を持たない保留の絞りは、先に読む（J5 の窓の止め所が、タスクに絞った保留と send_back を見る）。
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
	if h.Verifications, err = loadJ5Window(ctx, tx, challengeID, reads, h); err != nil {
		return nil, err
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

// loadJ5Window は、そのタスク・その計画の版で結果が succeeded の J5 の run を、新しい方から出力つきで読み、id 昇順で返す。
// decideRework が見るのは、最新の検査を通った判定・数え直しの境（スーパーバイザーが閉じたものを除く最後の回答済みの保留）より後の not_met の数と
// 最後のもの・send_back を数える起点（最初の検査を通った判定）だけなので、次で読むのをやめる（終わった J5 が増えても読む量が増えない）。
//
//   - 境より前の run に届いた（検査を通った判定を 1 件以上読んだ後）。
//   - 数えが差し戻しの上限（reads.reworkLimit）に達し、検査を通った最新の判定が決まった。ただし send_back とスーパーバイザーが閉じた保留が
//     無いときだけ（それらがあると、上限を超えた数まで数えうる）。回数（reworkLimitHit.Count）は、上限に達した所で頭打ちになりうる
//     （上限を下げる設定の変更の直後など、上限を超えて数えていた課題だけ）。
//
// send_back があるときは、最初の検査を通った判定も足す（decideRework が send_back を数える起点に使う）。
func loadJ5Window(ctx context.Context, tx *sql.Tx, challengeID int64, reads *historyReads, h *launchHistory) ([]runRow, error) {
	holds := h.Holds
	if reads.taskID > 0 {
		holds = h.forTask(formatTaskID(reads.taskID)).Holds
	}
	var boundary *holdRef
	supervisorAnswered := false
	for i := len(holds) - 1; i >= 0; i-- {
		if holds[i].Answer != nil && holds[i].SupervisorAnswered {
			supervisorAnswered = true
		}
		if boundary == nil && holds[i].Answer != nil && !holds[i].SupervisorAnswered {
			boundary = &holds[i]
		}
	}
	stopAtLimit := reads.reworkLimit > 0 && len(h.SendBacks) == 0 && !supervisorAnswered

	const j5Where = ` WHERE challenge_id = ? AND kind = 'judgment' AND judgment = 'J5' AND result = ? AND plan_version = ? AND (task_id IS NULL OR task_id = ?)`
	var newest []runRow // 新しい順
	haveValid, reachedStart := false, false
	count := 0
	before := int64(1) << 62
	for done := false; !done; {
		chunk, err := queryLightRuns(ctx, tx, j5Where+` AND id < ? ORDER BY id DESC LIMIT ?`,
			challengeID, string(RunResultSucceeded), reads.planVersion, reads.taskID, before, launchHistoryChunk)
		if err != nil {
			return nil, err
		}
		for _, lr := range chunk {
			before = runIntID(lr)
			pastBoundary := boundary != nil && holdIsAfterRun(*boundary, lr)
			if pastBoundary && haveValid {
				done = true
				break
			}
			r, err := loadRunByID(ctx, tx, before) // 出力は、読むと決めた run だけ読む
			if err != nil {
				return nil, err
			}
			if r == nil {
				continue
			}
			newest = append(newest, *r)
			if v, ok := validateJ5Output([]byte(r.Output)); ok {
				haveValid = true
				if v.Verdict == J5VerdictNotMet && !v.uncounted() && !pastBoundary {
					count++
				}
				if stopAtLimit && count >= reads.reworkLimit {
					done = true
					break
				}
			}
		}
		if !done && len(chunk) < launchHistoryChunk {
			done, reachedStart = true, true
		}
	}
	out := make([]runRow, 0, len(newest)+1)
	if !reachedStart && len(h.SendBacks) > 0 {
		// send_back を数える起点（最初の検査を通った判定）。窓の外なら足す。
		first, err := loadFirstValidJ5(ctx, tx, challengeID, reads, j5Where)
		if err != nil {
			return nil, err
		}
		if first != nil {
			out = append(out, *first)
		}
	}
	for i := len(newest) - 1; i >= 0; i-- {
		if len(out) > 0 && runIntID(out[0]) == runIntID(newest[i]) {
			continue
		}
		out = append(out, newest[i])
	}
	return out, nil
}

// loadFirstValidJ5 は、そのタスク・その計画の版の succeeded の J5 のうち、最も古い、検査を通った run を返す（無ければ nil）。
func loadFirstValidJ5(ctx context.Context, tx *sql.Tx, challengeID int64, reads *historyReads, where string) (*runRow, error) {
	after := int64(0)
	for {
		chunk, err := queryLightRuns(ctx, tx, where+` AND id > ? ORDER BY id ASC LIMIT ?`,
			challengeID, string(RunResultSucceeded), reads.planVersion, reads.taskID, after, launchHistoryChunk)
		if err != nil {
			return nil, err
		}
		for _, lr := range chunk {
			after = runIntID(lr)
			r, err := loadRunByID(ctx, tx, after)
			if err != nil {
				return nil, err
			}
			if r == nil {
				continue
			}
			if _, ok := validateJ5Output([]byte(r.Output)); ok {
				return r, nil
			}
		}
		if len(chunk) < launchHistoryChunk {
			return nil, nil
		}
	}
}

// queryLightRuns は run を、出力・誤りを選ばずに読み切って返す（lightRunSelectColumns + tail。呼び出し側が出力を要る run だけ読み直す）。
func queryLightRuns(ctx context.Context, tx *sql.Tx, tail string, args ...any) ([]runRow, error) {
	rows, err := tx.QueryContext(ctx, lightRunSelectColumns+tail, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []runRow
	for rows.Next() {
		r, err := scanRunRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}
