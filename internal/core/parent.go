package core

import (
	"context"
	"database/sql"
)

// このファイルは課題の親子（challenge_parent。docs/features/ui-relation-graph.md §親子）の
// 登録と取り外しを持つ。親子は課題のツリーの parent・children の表示にだけ使い、状態機械・委譲の起動の判定・
// 依存の評価には使わない。親は 0 個か 1 個（2 つ目の登録は付け替え）。課題の版は上げない
// （版は承認の照合に使うので、表示だけの関係の変更では動かさない）。

// loadParentOf は cid の親の内部 ID を返す（無ければ ok=false）。
func loadParentOf(ctx context.Context, tx *sql.Tx, cid int64) (parent int64, ok bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT parent_id FROM challenge_parent WHERE challenge_id = ?`, cid).Scan(&parent)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return parent, true, nil
}

// parentWouldCycle は cid の親を pid にすると輪ができるか（pid から親をたどって cid に届くか）。
// 親は 1 つまでなので、たどる道は 1 本。ストアに既にある輪に入り込んでも止まるよう、訪れた課題を覚える。
func parentWouldCycle(ctx context.Context, tx *sql.Tx, cid, pid int64) (bool, error) {
	seen := map[int64]bool{}
	for cur := pid; ; {
		if cur == cid {
			return true, nil
		}
		if seen[cur] {
			return false, nil
		}
		seen[cur] = true
		next, ok, err := loadParentOf(ctx, tx, cur)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
		cur = next
	}
}

// setParentInTx は cid の親を pid にする（存在の確認は呼び出し側）。変えたときだけ true。
// 循環になるなら ErrParentCycle を返し、何も書かない。
func setParentInTx(ctx context.Context, tx *sql.Tx, rec *activityRecorder, cid, pid int64) (bool, error) {
	old, had, err := loadParentOf(ctx, tx, cid)
	if err != nil {
		return false, err
	}
	if had && old == pid {
		return false, nil
	}
	cycle, err := parentWouldCycle(ctx, tx, cid, pid)
	if err != nil {
		return false, err
	}
	if cycle {
		return false, ErrParentCycle
	}
	if had {
		_, err = tx.ExecContext(ctx, `UPDATE challenge_parent SET parent_id = ?, created_at = ? WHERE challenge_id = ?`, pid, formatTimestamp(rec.at), cid)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO challenge_parent (challenge_id, parent_id, created_at) VALUES (?, ?, ?)`, cid, pid, formatTimestamp(rec.at))
	}
	if err != nil {
		return false, err
	}
	var before map[string]any
	if had {
		before = map[string]any{"parent_id": formatChallengeID(old)}
	}
	if err := rec.record("challenge", cid, ActivityActionParentSet, before, map[string]any{"parent_id": formatChallengeID(pid)}); err != nil {
		return false, err
	}
	return true, nil
}

// clearParentInTx は cid の親を外す。外したときだけ true。
func clearParentInTx(ctx context.Context, tx *sql.Tx, rec *activityRecorder, cid int64) (bool, error) {
	old, had, err := loadParentOf(ctx, tx, cid)
	if err != nil || !had {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM challenge_parent WHERE challenge_id = ?`, cid); err != nil {
		return false, err
	}
	if err := rec.record("challenge", cid, ActivityActionParentClear, map[string]any{"parent_id": formatChallengeID(old)}, nil); err != nil {
		return false, err
	}
	return true, nil
}
