package core

import (
	"context"
)

// holdClosedReasonSettled は、課題が完了・取り下げになったときに保留を閉じた理由（hold.closed_reason。
// マイグレーション 0054 が既存の分に付ける値と同じ）。
const holdClosedReasonSettled = "課題が完了・取り下げになったため"

// closeHoldsOfSettledChallenge は、完了・取り下げになる課題の、閉じていない保留（回答済みを含む）をすべて閉じ、
// 閉じた時刻と理由を記録する。回答・回答者・回答の時刻は変えない。作業ログには閉じた保留の ID と理由を残す。
func closeHoldsOfSettledChallenge(ctx context.Context, tc *transitionCtx) error {
	rows, err := tc.tx.QueryContext(ctx, `SELECT id FROM hold WHERE challenge_id = ? AND closed_at IS NULL ORDER BY id ASC`, tc.id)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	closed := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, err := tc.tx.ExecContext(ctx, `UPDATE hold SET closed_at = ?, closed_reason = ? WHERE id = ? AND closed_at IS NULL`,
			tc.nowStr, holdClosedReasonSettled, id); err != nil {
			return err
		}
		closed = append(closed, formatHoldID(id))
	}
	if len(closed) > 0 {
		tc.after["closed_holds"] = closed
		tc.after["closed_holds_reason"] = holdClosedReasonSettled
	}
	return nil
}
