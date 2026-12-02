package core

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

// RunObservationGroup は、1 つの委譲（契約の実行）の中で、変化のあった出来事（印の無い契約のコマンドの run）に挟まれずに続いた
// 変化の無かった状態確認（印付きの run）の束。課題の詳細は印付きの run を一覧に入れず、この束だけを返す。
type RunObservationGroup struct {
	// ContractRunID は束が属する契約の実行（委譲）の内部整数 ID。結び付きの記録が無い過去の行の束は nil。
	ContractRunID *int64
	// TaskID は結び付くタスク（"T-<n>"）。課題の単位の実行は nil。
	TaskID *string
	// Count は束ねた確認の件数。
	Count int
	// FirstRunID・FirstAt は最初の確認の run と始まりの時刻、LastRunID・LastAt は最後の確認の run と始まりの時刻。
	FirstRunID, LastRunID string
	FirstAt, LastAt       time.Time
}

// loadRunObservationGroups は課題の印付きの確認を委譲ごとに束ねる（新しい順。無ければ空スライス）。同じ委譲の印の無い run があれば、そこで束を切る。
// 委譲の結び付きが無い過去の印付きの行は、同じタスクごとに束ねる。
func loadRunObservationGroups(ctx context.Context, tx *sql.Tx, challengeID int64) ([]RunObservationGroup, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, observation_unchanged, contract_run_id, task_id, started_at FROM run
		WHERE challenge_id = ? AND kind = 'contract' AND (observation_unchanged = 1 OR contract_run_id IS NOT NULL) ORDER BY id ASC`, challengeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	type key struct {
		contract int64
		task     int64
	}
	open := map[key]int{} // 委譲 → out の中の開いている束の位置
	var out []RunObservationGroup
	var lastIDs []int64
	for rows.Next() {
		var id int64
		var marked bool
		var contractRunID, taskID sql.NullInt64
		var startedAtStr string
		if err := rows.Scan(&id, &marked, &contractRunID, &taskID, &startedAtStr); err != nil {
			return nil, err
		}
		startedAt, err := parseTimestamp(startedAtStr)
		if err != nil {
			return nil, err
		}
		k := key{contract: -1, task: -1}
		if contractRunID.Valid {
			k.contract = contractRunID.Int64
		} else if taskID.Valid {
			k.task = taskID.Int64
		}
		if !marked {
			delete(open, k)
			continue
		}
		if i, ok := open[k]; ok {
			out[i].Count++
			out[i].LastRunID, out[i].LastAt = formatRunID(id), startedAt
			lastIDs[i] = id
			continue
		}
		g := RunObservationGroup{
			ContractRunID: nullInt64Ptr(contractRunID), Count: 1,
			FirstRunID: formatRunID(id), LastRunID: formatRunID(id), FirstAt: startedAt, LastAt: startedAt,
		}
		if taskID.Valid {
			t := formatTaskID(taskID.Int64)
			g.TaskID = &t
		}
		open[k] = len(out)
		out = append(out, g)
		lastIDs = append(lastIDs, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	idx := make([]int, len(out))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return lastIDs[idx[a]] > lastIDs[idx[b]] })
	sorted := make([]RunObservationGroup, 0, len(out))
	for _, i := range idx {
		sorted = append(sorted, out[i])
	}
	return sorted, nil
}
