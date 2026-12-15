package core

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Stuck は「止まったまま」の 1 件。通知用の題名も同じ読み取りで返す。
type Stuck struct {
	WaitTime
	Reason              string
	ChallengeID         string
	ChallengeTitle      string
	PRURL               string   // verifying
	OperationID         string   // release_checks
	LastExecutionDetail string   // release_checks
	ChallengeIDs        []string // dependency_cycle
}

// stuckDependencyCycles は輪の先頭の課題の食い違いだけを使い、輪ごとに 1 件返す。
// 担当の振り分け前の人待ちと actionable を合わせると、P4 を含む未完了の全課題になる。
func stuckDependencyCycles(discrepancies []Discrepancy, actionable, humanChallenges []Challenge) []Stuck {
	var out []Stuck
	var unfinished map[string]bool
	for _, d := range discrepancies {
		if len(d.ChallengeIDs) == 0 || d.ChallengeID != d.ChallengeIDs[0] {
			continue
		}
		if unfinished == nil {
			unfinished = make(map[string]bool, len(actionable)+len(humanChallenges))
			for _, c := range actionable {
				unfinished[c.ID] = true
			}
			for _, c := range humanChallenges {
				unfinished[c.ID] = true
			}
		}
		for _, id := range d.ChallengeIDs {
			if unfinished[id] {
				out = append(out, Stuck{Reason: "dependency_cycle", ChallengeID: d.ChallengeID, ChallengeIDs: d.ChallengeIDs})
				break
			}
		}
	}
	return out
}

func listStuck(ctx context.Context, tx *sql.Tx, actionable []Challenge, approved []IrreversibleOperation, now time.Time, thresholds waitingThresholds) ([]Stuck, error) {
	var out []Stuck
	for _, c := range actionable {
		if c.Status != StatusVerifying || priorityStopsAuto(c.Priority) {
			continue
		}
		since, err := challengeWaitingSince(ctx, tx, c)
		if err != nil {
			return nil, err
		}
		if since == nil || now.Sub(*since) < thresholds.verifying {
			continue
		}
		cid, _ := parseChallengeID(c.ID)
		var running bool
		var ref sql.NullString
		// タスクや役割で絞らず、最新の PR を選んだ後で URL を検査する。
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM run WHERE challenge_id=? AND result IS NULL),
 (SELECT a.ref FROM run_artifact a JOIN run r ON r.id=a.run_id
 WHERE r.challenge_id=? AND a.kind='pr' ORDER BY a.id DESC LIMIT 1)`, cid, cid).Scan(&running, &ref)
		if err != nil {
			return nil, err
		}
		if running {
			continue
		}
		item := Stuck{Reason: "verifying", ChallengeID: c.ID, ChallengeTitle: c.Title, WaitTime: NewWaitTime(since, now)}
		if strings.HasPrefix(ref.String, "https://") {
			item.PRURL = ref.String
		}
		out = append(out, item)
	}
	for _, op := range approved {
		if op.Kind != OperationKindRelease {
			continue
		}
		item, err := releaseChecksWait(ctx, tx, op, now, thresholds.releaseChecks)
		if err != nil {
			return nil, err
		}
		if item != nil {
			out = append(out, *item)
		}
	}
	return out, nil
}

// 終了した試行を新しい順にたどり、別の結果で打ち切る。詳細は最新、起点は連続した待ちの最古の行から取る。
func releaseChecksWait(ctx context.Context, tx *sql.Tx, op IrreversibleOperation, now time.Time, threshold time.Duration) (*Stuck, error) {
	oid, _ := parseOperationID(op.ID)
	rows, err := tx.QueryContext(ctx, `SELECT c.title,e.started_at,e.result,e.detail
 FROM operation_execution e JOIN operation o ON o.id=e.operation_id JOIN challenge c ON c.id=o.challenge_id
 WHERE e.operation_id=? AND e.ended_at IS NOT NULL AND c.priority IS NOT ?
 ORDER BY e.id DESC`, oid, PriorityP4)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	item := Stuck{Reason: "release_checks", ChallengeID: op.ChallengeID, OperationID: op.ID}
	var first string
	for rows.Next() {
		var start string
		var result, detail sql.NullString
		if err := rows.Scan(&item.ChallengeTitle, &start, &result, &detail); err != nil {
			return nil, err
		}
		if ExecutionResult(result.String) != ExecutionResultWaitingChecks {
			break
		}
		if first == "" {
			item.LastExecutionDetail = detail.String
		}
		first = start
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if first == "" {
		return nil, nil
	}
	since, err := parseTimestamp(first)
	if err != nil {
		return nil, err
	}
	if now.Sub(since) < threshold {
		return nil, nil
	}
	item.WaitTime = NewWaitTime(&since, now)
	return &item, nil
}
