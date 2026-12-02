// このファイルは show・status が返す不可逆操作の要素に足す、実行の表示用の値
// （approved_head・last_execution_result・consecutive_failures・waiting_since）を
// 読み取る（docs/features/m4.5-learning-and-self-improvement.md S1）。
// executed_at・merge_commit は operation の列なので scanOperationRow が読む。

package core

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// fillOperationExecutionInfo は ops の各要素に、実行の表示用の値を埋める。
// 連続の回数は consecutiveFailures（導出の唯一の関数）を使い、列としては持たない。
func fillOperationExecutionInfo(ctx context.Context, tx *sql.Tx, ops []IrreversibleOperation) error {
	for i := range ops {
		opID, ok := parseOperationID(ops[i].ID)
		if !ok {
			continue
		}
		head, err := latestReleaseApprovedHead(ctx, tx, opID)
		if err != nil {
			return err
		}
		if head != "" {
			ops[i].ApprovedHead = &head
		}
		last, err := latestOperationExecution(ctx, tx, opID)
		if err != nil {
			return err
		}
		if last != nil && last.Result != "" {
			r := last.Result
			ops[i].LastExecutionResult = &r
			if last.Detail != "" {
				d := last.Detail
				ops[i].LastExecutionDetail = &d
			}
		}
		if ops[i].ConsecutiveFailures, err = consecutiveFailures(ctx, tx, opID); err != nil {
			return err
		}
		if ops[i].State == OperationStateApproved {
			if ops[i].WaitingSince, err = firstAttemptSinceApproval(ctx, tx, opID); err != nil {
				return err
			}
		}
		if ops[i].State == OperationStatePending && ops[i].Kind == OperationKindRelease {
			if ops[i].VerifiedHeadSHA, err = latestVerifiedHead(ctx, tx, ops[i].Ref); err != nil {
				return err
			}
		}
		if ops[i].State == OperationStatePending {
			cid, ok := parseChallengeID(ops[i].ChallengeID)
			if !ok {
				continue
			}
			if ops[i].ApprovalBlockedReason, err = approvalBlockedReason(ctx, tx, opID, ops[i].Kind, cid); err != nil {
				return err
			}
		}
		var by sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM operation WHERE supersedes_operation_id = ? ORDER BY id DESC LIMIT 1`, opID).Scan(&by); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if by.Valid {
			v := formatOperationID(by.Int64)
			ops[i].SupersededByOperationID = &v
		}
	}
	return nil
}

// firstAttemptSinceApproval は opID の最新の承認の後の最初の試行の開始日時を返す
// （試行が無ければ nil）。「最新の承認の後」は consecutiveFailures と同じく、最後の
// 取り消しの試行より後の試行（id で決める）とする。
func firstAttemptSinceApproval(ctx context.Context, tx *sql.Tx, opID int64) (*time.Time, error) {
	cancelPH, cancelArgs := executionResultsWhere(func(r ExecutionResult) bool {
		c, _ := r.Class()
		return c == ExecutionClassCancel
	})
	args := append([]any{opID, opID}, cancelArgs...)
	var started sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT started_at FROM operation_execution
		 WHERE operation_id = ?
		   AND id > COALESCE((SELECT MAX(id) FROM operation_execution WHERE operation_id = ? AND result IN (`+cancelPH+`)), 0)
		 ORDER BY id ASC LIMIT 1`, args...).Scan(&started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := parseTimestamp(started.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// approvalBlockedReason は承認待ちの操作がいま承認できない理由を返す（承認できるなら空）。
// 承認の検査（承認の事前確認 PrepareOperationApproval と ExecuteOperationApproval の承認側）と、
// 画面・status の approvable の判定が、この 1 つの関数を共有する（食い違わせない）。
//
//   - 承認し直しの禁止は rejectReapproval と同じ判定（reapprovalForbidden）。
//   - 本番反映は、課題が完了確認待ちになる前は承認できない（完了確認の後に承認できる）。
//     「前」は未分類〜検証中。人間対応待ちは保留に入る直前の状態（hold.from_status）で振り分け、
//     取り下げは承認待ちの操作が残らない（取り下げで閉じる）ので承認できない側には入れない。
//
// 差し戻し（rejected）はこの検査の対象外（常に通す）。
func approvalBlockedReason(ctx context.Context, tx *sql.Tx, opID int64, kind OperationKind, challengeID int64) (ApprovalBlockedReason, error) {
	forbidden, err := reapprovalForbidden(ctx, tx, opID)
	if err != nil {
		return "", err
	}
	if forbidden {
		return ApprovalBlockedMergedUnapproved, nil
	}
	if kind != OperationKindRelease {
		return "", nil
	}
	c, err := loadChallenge(ctx, tx, challengeID)
	if err != nil {
		return "", err
	}
	status := c.Status
	if status == StatusAwaitingHuman {
		_, _, from, _, err := loadUnansweredHold(ctx, tx, challengeID)
		switch {
		case err == nil:
			status = from
		case errors.Is(err, sql.ErrNoRows):
			return "", nil
		default:
			return "", err
		}
	}
	if statusBeforeCompletion(status) {
		return ApprovalBlockedBeforeCompletion, nil
	}
	return "", nil
}

// statusBeforeCompletion は、課題の状態が完了確認待ちより前（未分類〜検証中）か。
func statusBeforeCompletion(s Status) bool {
	switch s {
	case StatusUnclassified, StatusClassified, StatusAwaitingPlanApproval, StatusInProgress, StatusVerifying:
		return true
	}
	return false
}

// rejectUnapprovable は opID の承認を、approvalBlockedReason が理由を返すときに拒む（何も書かない）。
// merged_unapproved は ReapprovalForbiddenError、before_completion は ApprovalNotYetError。
func rejectUnapprovable(ctx context.Context, tx *sql.Tx, opID int64, kind OperationKind, challengeID int64) error {
	reason, err := approvalBlockedReason(ctx, tx, opID, kind, challengeID)
	if err != nil {
		return err
	}
	switch reason {
	case ApprovalBlockedMergedUnapproved:
		return &ReapprovalForbiddenError{OperationID: formatOperationID(opID)}
	case ApprovalBlockedBeforeCompletion:
		return &ApprovalNotYetError{OperationID: formatOperationID(opID), Reason: reason}
	}
	return nil
}
