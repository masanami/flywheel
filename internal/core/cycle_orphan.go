package core

import (
	"context"
	"database/sql"
	"time"
)

// reapOrphanCycles は、終わりの記録が無いまま止まった周（ended_at が空）を「中断」で閉じる。
// 閉じるのは、動いているプロセスが無いと確かめられた周だけ。
//   - 排他ロックの保持者の周は閉じない（保持者の回収は reclaimStaleLockOrErrLocked が行う）
//   - 開始が orphanCycleMinAge より新しい周は閉じない（排他を取らない周は run の合間に動いており、run の有無で生死が分からない）
//   - 終わっていない run が残る周は閉じない（プロセスの生死は run の pid・host で見るため、run を持たない周は下の確認で守る）
//   - 終わっていない不可逆操作の実行の試行（operation_execution）のプロセスが生きているときは何も閉じない
//     （排他ロックを取らない周〔op exec〕は自分のプロセスを cycle の行に持たないため、保守側に倒す）
//
// 閉じた周の数を返す。
// orphanCycleMinAge は、中断で閉じる周の開始からの最短の経過時間。排他ロックを取らない個別の操作の周は自分のプロセスを
// cycle の行に持たず、run の合間にも動いているため、生死を確かめられない。個別の操作が通常終わる時間より十分長く
// 経った周だけを対象にして、動いている周を閉じないようにする。
const orphanCycleMinAge = 24 * time.Hour

func (s *Store) reapOrphanCycles(ctx context.Context, tx *sql.Tx, now time.Time) (int, error) {
	threshold := s.lockStaleThreshold()
	if threshold < orphanCycleMinAge {
		threshold = orphanCycleMinAge
	}

	// 動いている不可逆操作の実行の試行が 1 つでもあれば、どの周のものか分からないので何も閉じない。
	execRows, err := tx.QueryContext(ctx, `SELECT pid, host FROM operation_execution WHERE ended_at IS NULL`)
	if err != nil {
		return 0, err
	}
	alive := false
	for execRows.Next() {
		var pid int64
		var host string
		if err := execRows.Scan(&pid, &host); err != nil {
			_ = execRows.Close()
			return 0, err
		}
		if isRunProcessAlive(host, pid) {
			alive = true
		}
	}
	if err := execRows.Err(); err != nil {
		_ = execRows.Close()
		return 0, err
	}
	if err := execRows.Close(); err != nil {
		return 0, err
	}
	if alive {
		return 0, nil
	}

	lock, err := loadLockByName(ctx, tx, cycleLockName)
	if err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT id, started_at FROM cycle c
		 WHERE ended_at IS NULL
		   AND NOT EXISTS (SELECT 1 FROM run r WHERE r.cycle_id = c.id AND r.ended_at IS NULL)
		 ORDER BY id ASC`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var startedStr string
		if err := rows.Scan(&id, &startedStr); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if lock != nil && lock.Holder == formatCycleID(id) {
			continue
		}
		started, err := parseTimestamp(startedStr)
		if err != nil {
			_ = rows.Close()
			return 0, err
		}
		if now.Sub(started) <= threshold {
			continue
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := closeCycleAsEnded(ctx, tx, id, now, cycleResultInterrupted, CycleEndInterrupted); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}
