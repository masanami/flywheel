package core

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"time"
)

// RunObservationGroup は、1 つの委譲（契約の実行）の中で、変化のあった出来事（印の無い契約のコマンドの run）に挟まれずに続いた
// 変化の無かった状態確認（印付きの run）の束。課題の詳細は印付きの run を一覧に入れず、この束だけを返す。
type RunObservationGroup struct {
	// ChallengeID は束の run の課題（"C-<n>"。課題に属さない run は ""）。
	ChallengeID string
	// ContractRunID は束が属する契約の実行（委譲）の内部整数 ID。結び付きの記録が無い過去の行の束は nil。
	ContractRunID *int64
	// TaskID は結び付くタスク（"T-<n>"）。課題の単位の実行は nil。
	TaskID *string
	// Count は束ねた確認の件数。
	Count int
	// FirstRunID・FirstAt は最初の確認の run と始まりの時刻、LastRunID・LastAt は最後の確認の run と始まりの時刻。
	FirstRunID, LastRunID string
	FirstAt, LastAt       time.Time
	// RunIDs は束ねた確認の run の ID（古い順）。束の範囲の途中には、束に入らない run が挟まりうる。
	RunIDs []string
}

// loadRunObservationGroups は課題の印付きの確認を束ねる（規則は GroupRunObservations）。
func loadRunObservationGroups(ctx context.Context, tx *sql.Tx, challengeID int64) ([]RunObservationGroup, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, observation_unchanged, contract_run_id, task_id, started_at FROM run
		WHERE challenge_id = ? AND kind = 'contract' AND (observation_unchanged = 1 OR contract_run_id IS NOT NULL)`, challengeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var runs []Run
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
		r := Run{
			ID: formatRunID(id), Kind: runKindContract, ChallengeID: formatChallengeID(challengeID),
			ContractRunID: nullInt64Ptr(contractRunID), ObservationUnchanged: marked, StartedAt: startedAt,
		}
		if taskID.Valid {
			t := formatTaskID(taskID.Int64)
			r.TaskID = &t
		}
		runs = append(runs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return GroupRunObservations(runs), nil
}

// GroupRunObservations は runs（並びは問わない）の変化の無かった状態確認を、課題の中の委譲ごとに束ねる（束の最後の確認が
// 新しい順。無ければ空スライス）。同じ委譲の印の無い契約のコマンドの run があれば、そこで束を切る。委譲の結び付きが無い
// 過去の印付きの行は、同じタスクごとに束ねる。`show` の束と、テキストの `runs` の表示が使う。
func GroupRunObservations(runs []Run) []RunObservationGroup {
	number := func(r Run) int64 {
		n, _ := parseRunID(r.ID)
		return n
	}
	ordered := slices.Clone(runs)
	slices.SortFunc(ordered, func(a, b Run) int { return cmp.Compare(number(a), number(b)) })
	type key struct {
		challenge string
		contract  int64
		task      string
	}
	open := map[key]int{} // 委譲 → out の中の開いている束の位置
	out := []RunObservationGroup{}
	for _, r := range ordered {
		if r.Kind != runKindContract || (!r.ObservationUnchanged && r.ContractRunID == nil) {
			continue
		}
		k := key{challenge: r.ChallengeID, contract: -1}
		if r.ContractRunID != nil {
			k.contract = *r.ContractRunID
		} else if r.TaskID != nil {
			k.task = *r.TaskID
		}
		if !r.ObservationUnchanged {
			delete(open, k)
			continue
		}
		if i, ok := open[k]; ok {
			out[i].Count++
			out[i].LastRunID, out[i].LastAt = r.ID, r.StartedAt
			out[i].RunIDs = append(out[i].RunIDs, r.ID)
			continue
		}
		open[k] = len(out)
		out = append(out, RunObservationGroup{
			ChallengeID: r.ChallengeID, ContractRunID: r.ContractRunID, TaskID: r.TaskID, Count: 1,
			FirstRunID: r.ID, LastRunID: r.ID, FirstAt: r.StartedAt, LastAt: r.StartedAt, RunIDs: []string{r.ID},
		})
	}
	slices.SortStableFunc(out, func(a, b RunObservationGroup) int {
		return cmp.Compare(number(Run{ID: b.LastRunID}), number(Run{ID: a.LastRunID}))
	})
	return out
}
