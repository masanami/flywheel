package core

import (
	"context"
	"database/sql"
	"time"
)

// orphanCycleMinAge は、周を始めたプロセス（pid・host）の記録が無い過去の周を中断で閉じるときの、開始からの最短の経過時間。
// 記録の無い周は生死を確かめられないので、個別の操作が通常終わる時間より十分長く経った周だけを対象にする。
const orphanCycleMinAge = 24 * time.Hour

// findOrphanCycleIDs は、終わりの記録が無いまま止まった周（ended_at が空）のうち、中断で閉じてよいものの ID を昇順で返す。
// 読むだけで、ストアを書かない（閲覧の口が、閉じる対象があるときだけ書き込みを取るための事前の確かめにも使う）。
//
// どの周も、次のどれかに当たれば閉じない。
//   - 周の排他（allCycleLockNames）の保持者の周（保持者の回収は reclaimStaleLockOrErrLocked が行う）
//   - 終わっていない run が残る周（run のプロセスの生死は run の回収〔ReapInterruptedRuns〕が見る）
//
// そのうえで、周を始めたプロセスの記録（pid・host。スキーマ版 54 から BeginCycle が書く）の有無で分ける。
//   - 記録のある周: プロセスの生死で判定する。同じホストで pid が生きていれば閉じない。別のホストの周は確かめようが
//     ないので閉じない（isRunProcessAlive が生きている扱いにする）。同じホストで pid が無ければ閉じる。
//   - 記録の無い過去の周: 生死が分からないので、開始から orphanCycleMinAge（と排他ロックの回収の閾値の長い方）より
//     長く経ち、かつ終わっていない不可逆操作の実行の試行（operation_execution）のプロセスが 1 つも生きていないときだけ閉じる
//     （試行はどの周のものか分からないため、保守側に倒す）。
func (s *Store) findOrphanCycleIDs(ctx context.Context, tx *sql.Tx, now time.Time) ([]int64, error) {
	locks, err := loadCycleLocks(ctx, tx, allCycleLockNames)
	if err != nil {
		return nil, err
	}
	holders := map[string]bool{}
	for _, l := range locks {
		holders[l.Holder] = true
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT id, started_at, pid, host FROM cycle c
		 WHERE ended_at IS NULL
		   AND NOT EXISTS (SELECT 1 FROM run r WHERE r.cycle_id = c.id AND r.ended_at IS NULL)
		 ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		id      int64
		started time.Time
		pid     sql.NullInt64
		host    sql.NullString
	}
	var cands []candidate
	for rows.Next() {
		var c candidate
		var startedStr string
		if err := rows.Scan(&c.id, &startedStr, &c.pid, &c.host); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if holders[formatCycleID(c.id)] {
			continue
		}
		if c.started, err = parseTimestamp(startedStr); err != nil {
			_ = rows.Close()
			return nil, err
		}
		cands = append(cands, c)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	threshold := s.lockStaleThreshold()
	if threshold < orphanCycleMinAge {
		threshold = orphanCycleMinAge
	}
	var (
		ids         []int64
		execChecked bool
		execAlive   bool
	)
	for _, c := range cands {
		if c.pid.Valid {
			if isRunProcessAlive(c.host.String, c.pid.Int64) {
				continue
			}
			ids = append(ids, c.id)
			continue
		}
		if now.Sub(c.started) <= threshold {
			continue
		}
		if !execChecked {
			if execAlive, err = anyOpenExecutionAlive(ctx, tx); err != nil {
				return nil, err
			}
			execChecked = true
		}
		if execAlive {
			continue
		}
		ids = append(ids, c.id)
	}
	return ids, nil
}

// anyOpenExecutionAlive は、終わっていない不可逆操作の実行の試行のうち、プロセスが生きているものが 1 つでもあるかを返す。
func anyOpenExecutionAlive(ctx context.Context, tx *sql.Tx) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT pid, host FROM operation_execution WHERE ended_at IS NULL`)
	if err != nil {
		return false, err
	}
	alive := false
	for rows.Next() {
		var pid int64
		var host string
		if err := rows.Scan(&pid, &host); err != nil {
			_ = rows.Close()
			return false, err
		}
		if isRunProcessAlive(host, pid) {
			alive = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, err
	}
	return alive, rows.Close()
}

// reapOrphanCycles は、findOrphanCycleIDs が返す周を「中断」で閉じ、閉じた周の数を返す。
func (s *Store) reapOrphanCycles(ctx context.Context, tx *sql.Tx, now time.Time) (int, error) {
	ids, err := s.findOrphanCycleIDs(ctx, tx, now)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := closeCycleAsEnded(ctx, tx, id, now, cycleResultInterrupted, CycleEndInterrupted); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}
