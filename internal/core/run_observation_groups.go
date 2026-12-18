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
	// Count は束ねた確認の件数（束の行の件数の合計）。
	Count int
	// FirstRunID・FirstAt は最初の束の行の run と最初の確認の始まりの時刻、LastRunID は最後の束の行の run、LastAt は最後の確認の始まりの時刻
	// （最後の束の行が寄せた最後の確認の始まり。寄せていなければ行自身の始まり）。FirstRunID・LastRunID は実在する束の行の ID。
	FirstRunID, LastRunID string
	FirstAt, LastAt       time.Time
	// RunIDs は束の行の run の ID（古い順）。束の範囲の途中には、束に入らない run が挟まりうる。
	RunIDs []string
	// lastObservation は最後の確認の run の内部整数 ID（並びの同時刻の決着に使う）。
	lastObservation int64
	// LastObservationRunID は最後の確認の run の ID（"R-<n>"。実在するとは限らない。並びの同時刻の決着用）。
	LastObservationRunID string
}

// loadRunObservationGroups は課題の印付きの確認を束ねる（規則は GroupRunObservations）。
func loadRunObservationGroups(ctx context.Context, tx *sql.Tx, challengeID int64) ([]RunObservationGroup, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, observation_unchanged, contract_run_id, task_id, started_at,
		observation_count, observation_last_run_id, observation_last_started_at FROM run
		WHERE challenge_id = ? AND kind = 'contract' AND (observation_unchanged = 1 OR contract_run_id IS NOT NULL)`, challengeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var runs []Run
	for rows.Next() {
		var id int64
		var marked bool
		var contractRunID, taskID, count, lastRunID sql.NullInt64
		var startedAtStr string
		var lastStartedAtStr sql.NullString
		if err := rows.Scan(&id, &marked, &contractRunID, &taskID, &startedAtStr, &count, &lastRunID, &lastStartedAtStr); err != nil {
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
		if marked {
			r.ObservationCount = int(max(count.Int64, 1))
			r.ObservationLastRunID = r.ID
			if lastRunID.Valid {
				r.ObservationLastRunID = formatRunID(lastRunID.Int64)
			}
			last := startedAt
			if lastStartedAtStr.Valid {
				if last, err = parseTimestamp(lastStartedAtStr.String); err != nil {
					return nil, err
				}
			}
			r.ObservationLastStartedAt = &last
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

// GroupRunObservations は runs（並びは問わない）の変化の無かった状態確認（束の行）を、課題の中の委譲ごとに束ねる（束の最後の確認の
// 始まりが新しい順。同じ時刻は最後の確認の ID が大きい方を先。無ければ空スライス）。同じ委譲の印の無い契約のコマンドの run があれば、そこで束を切る。委譲の結び付きが無い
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
		count := max(r.ObservationCount, 1) // 件数を持たない行（既存の印付きの行）は件数 1
		lastAt, lastObs := r.StartedAt, number(r)
		if r.ObservationLastStartedAt != nil {
			lastAt = *r.ObservationLastStartedAt
		}
		if r.ObservationLastRunID != "" {
			lastObs = number(Run{ID: r.ObservationLastRunID})
		}
		if i, ok := open[k]; ok {
			out[i].Count += count
			out[i].LastRunID, out[i].LastAt, out[i].lastObservation = r.ID, lastAt, lastObs
			out[i].RunIDs = append(out[i].RunIDs, r.ID)
			continue
		}
		open[k] = len(out)
		out = append(out, RunObservationGroup{
			ChallengeID: r.ChallengeID, ContractRunID: r.ContractRunID, TaskID: r.TaskID, Count: count,
			FirstRunID: r.ID, LastRunID: r.ID, FirstAt: r.StartedAt, LastAt: lastAt, RunIDs: []string{r.ID}, lastObservation: lastObs,
		})
	}
	slices.SortStableFunc(out, func(a, b RunObservationGroup) int {
		if c := b.LastAt.Compare(a.LastAt); c != 0 {
			return c
		}
		return cmp.Compare(b.lastObservation, a.lastObservation)
	})
	for i := range out {
		out[i].LastObservationRunID = formatRunID(out[i].lastObservation)
	}
	return out
}
