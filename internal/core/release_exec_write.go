package core

// このファイルは release の実行の試行の終わり方ごとの書き込みを持つ。実行済みと取り消しは
// それぞれ 1 つのトランザクションの関数（executeReleaseInTx・cancelReleaseInTx）にまとめる。
// 発生（occurrence）は取り消しの書き込み（cancelReleaseInTx）の中で同じトランザクションに乗せて作る。実行済みと待つ結果では作らない。
//
// release が approved から pending へ戻る経路は cancelReleaseInTx だけである。連続の回数の導出
// （consecutiveFailures）は、この前提で「最後の取り消しの試行より後」を最新の承認より後とみなす。

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// releaseOutcomeWrite は executeReleaseInTx・cancelReleaseInTx の入力。
type releaseOutcomeWrite struct {
	opID        int64
	challengeID int64
	attemptID   int64
	// version は更新前の不可逆操作の版（楽観ロックの条件）。
	version      int
	result       ExecutionResult
	approvedHead string
	observedHead string
	mergeCommit  string
	detail       string
	trigger      string
	at           time.Time
	// cycleID は発生に持たせる周の内部整数 ID（周を持たない呼び出しでは nil）。
	cycleID *int64
}

func (w releaseOutcomeWrite) after(extra map[string]any) map[string]any {
	m := map[string]any{
		"result":        string(w.result),
		"approved_head": nullableTextColumn(w.approvedHead),
		"observed_head": nullableTextColumn(w.observedHead),
		"merge_commit":  nullableTextColumn(w.mergeCommit),
		"trigger":       w.trigger,
	}
	if w.detail != "" {
		m["detail"] = w.detail
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

// bumpChallengeVersionQuietly は課題の版を 1 上げる（作業ログは残さない。呼び出し側が残す）。
func bumpChallengeVersionQuietly(ctx context.Context, tx *sql.Tx, challengeID int64, nowStr string) (int, error) {
	var cur int
	if err := tx.QueryRowContext(ctx, `SELECT version FROM challenge WHERE id = ?`, challengeID).Scan(&cur); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE challenge SET version = ?, updated_at = ? WHERE id = ? AND version = ?`, cur+1, nowStr, challengeID, cur)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, err
	} else if n != 1 {
		return 0, fmt.Errorf("core: op_execute: expected to bump challenge %s version, updated %d rows", formatChallengeID(challengeID), n)
	}
	return cur + 1, nil
}

// updateOperationForExecution は approved の操作を newState へ変え、版を 1 上げる。
func updateOperationForExecution(ctx context.Context, tx *sql.Tx, w releaseOutcomeWrite, newState OperationState, executedAt, mergeCommit any) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE operation SET state = ?, version = ?, executed_at = ?, merge_commit = ? WHERE id = ? AND version = ? AND state = ?`,
		string(newState), w.version+1, executedAt, mergeCommit, w.opID, w.version, string(OperationStateApproved))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return fmt.Errorf("core: op_execute operation %s: expected to update 1 row, updated %d", formatOperationID(w.opID), n)
	}
	return nil
}

// executeReleaseInTx は実行済み（merged・already_merged）の書き込み: 試行を閉じ、状態を executed にし、
// executed_at と merge_commit を記録し、不可逆操作と課題の版をそれぞれ 1 上げ、
// entity=operation の op_execute を残す。課題の状態は変えない。
func executeReleaseInTx(ctx context.Context, tx *sql.Tx, rec *activityRecorder, w releaseOutcomeWrite) error {
	nowStr := formatTimestamp(w.at)
	if err := closeOperationExecution(ctx, tx, w.attemptID, closeOperationExecutionInput{
		EndedAt: w.at, Result: w.result, ObservedHead: w.observedHead, Detail: w.detail}); err != nil {
		return err
	}
	if err := updateOperationForExecution(ctx, tx, w, OperationStateExecuted, nowStr, nullableTextColumn(w.mergeCommit)); err != nil {
		return err
	}
	if _, err := bumpChallengeVersionQuietly(ctx, tx, w.challengeID, nowStr); err != nil {
		return err
	}
	before := map[string]any{"state": string(OperationStateApproved)}
	return rec.record("operation", w.opID, ActivityActionOpExecute, before,
		w.after(map[string]any{"state": string(OperationStateExecuted), "version": w.version + 1}))
}

// cancelReleaseInTx は取り消しの書き込み: 試行を閉じ、approved から pending へ戻し（結果が merged_unapproved の
// ときは closed にして理由 merged_unapproved を残す）、不可逆操作と課題の版を
// それぞれ 1 上げ、entity=operation と entity=challenge の op_execute を同じトランザクションで残す。
// 承認の行（approval）は消さない。課題の状態は変えない。
// 結果が merged_unapproved なら unapproved_merge、それ以外（取り消しの結果）は release_withdrawn の
// 発生を、参照を試行にして同じトランザクションで作る。
func (s *Store) cancelReleaseInTx(ctx context.Context, tx *sql.Tx, rec *activityRecorder, w releaseOutcomeWrite) error {
	nowStr := formatTimestamp(w.at)
	if err := closeOperationExecution(ctx, tx, w.attemptID, closeOperationExecutionInput{
		EndedAt: w.at, Result: w.result, ObservedHead: w.observedHead, Detail: w.detail}); err != nil {
		return err
	}
	// 承認していない head でマージ済みになった release は、承認し直せないので pending へ戻さず closed にする
	// （理由 merged_unapproved。承認なしの本番反映の発生は下で残す）。それ以外の取り消しは pending へ戻す。
	newState, afterExtra := OperationStatePending, map[string]any{}
	if w.result == ExecutionResultMergedUnapproved {
		newState = OperationStateClosed
		afterExtra["closed_reason"] = string(ClosedReasonMergedUnapproved)
	}
	if err := updateOperationForExecution(ctx, tx, w, newState, nil, nil); err != nil {
		return err
	}
	// 承認を取り消した操作の開いている問いは、答えを待たせない。
	if _, err := tx.ExecContext(ctx, `UPDATE operation_question SET closed_at = ?, closed_reason = CASE WHEN answer_option = ? THEN ? ELSE ? END
		WHERE operation_id = ? AND closed_at IS NULL`, formatTimestamp(w.at), OperationQuestionAbort, OperationQuestionClosedAborted,
		OperationQuestionClosedApprovalGone, w.opID); err != nil {
		return err
	}
	if newState == OperationStateClosed {
		if _, err := tx.ExecContext(ctx, `UPDATE operation SET closed_reason = ?, closed_at = ? WHERE id = ?`,
			string(ClosedReasonMergedUnapproved), nowStr, w.opID); err != nil {
			return err
		}
	}
	newChallengeVersion, err := bumpChallengeVersionQuietly(ctx, tx, w.challengeID, nowStr)
	if err != nil {
		return err
	}
	before := map[string]any{"state": string(OperationStateApproved)}
	afterExtra["state"] = string(newState)
	afterExtra["version"] = w.version + 1
	if err := rec.record("operation", w.opID, ActivityActionOpExecute, before, w.after(afterExtra)); err != nil {
		return err
	}
	if err := rec.record("challenge", w.challengeID, ActivityActionOpExecute, nil, map[string]any{
		"version":      newChallengeVersion,
		"operation_id": formatOperationID(w.opID),
		"result":       string(w.result),
	}); err != nil {
		return err
	}
	// 承認し直した後に、もう一度「入れてよい」を返せるよう、対応する契約の実行の通した中身の記録を消す。
	if err := clearLandRefsForOperation(ctx, tx, w.challengeID, w.opID); err != nil {
		return err
	}
	kind := OccurrenceKindReleaseWithdrawn
	if w.result == ExecutionResultMergedUnapproved {
		kind = OccurrenceKindUnapprovedMerge
	}
	return s.insertReleaseOccurrence(tx, w, kind)
}

// insertReleaseOccurrence は試行を参照にした bad の発生を 1 行作る（出来事と同じトランザクションの中で呼ぶ）。
func (s *Store) insertReleaseOccurrence(tx *sql.Tx, w releaseOutcomeWrite, kind OccurrenceKind) error {
	attemptID := w.attemptID
	return s.insertOccurrenceRow(tx, occurrenceInput{
		ChallengeID: w.challengeID, CycleID: w.cycleID, Kind: kind,
		Ref: OccurrenceRef{ExecutionID: &attemptID}, Outcome: OccurrenceOutcomeBad, At: w.at,
	})
}

// finishReleaseAttempt は判定 j の結果で試行を閉じる。待つ結果は試行の行だけを書き（作業ログなし）、
// 数える結果で連続の回数が failure_limit に達したときは limit_reached として取り消す。
func (s *Store) finishReleaseAttempt(ctx context.Context, actor string, opID int64, row *operationRow, attempt *operationExecutionRow, approvedHead string, j releaseJudgment, opts ReleaseExecOptions, cycleID *int64, now func() time.Time) (*ReleaseExecItem, error) {
	class, ok := j.result.Class()
	if !ok {
		return nil, ErrValidation
	}
	limit := judgmentFailureLimit(opts.Agent)
	item := &ReleaseExecItem{
		OperationID:  formatOperationID(opID),
		ChallengeID:  formatChallengeID(row.ChallengeID),
		ApprovedHead: approvedHead,
	}
	err := s.mutateAs(ctx, actor, ChannelCLI, VerificationNone, func(tx *sql.Tx, rec *activityRecorder) error {
		rec.at = now()
		w := releaseOutcomeWrite{
			opID: opID, challengeID: row.ChallengeID, attemptID: attempt.ID, version: row.Version,
			result: j.result, approvedHead: approvedHead, observedHead: j.observedHead,
			mergeCommit: j.mergeCommit, detail: appendDetail(j.detail, j.cancelNote), trigger: opts.Trigger, at: rec.at, cycleID: cycleID,
		}
		// 状態が変わっていれば（別の経路で取り消された等）、楽観ロックで失敗させる。
		cur, err := loadOperationRow(ctx, tx, opID)
		if err != nil {
			return err
		}
		if cur.Version != row.Version || cur.State != OperationStateApproved {
			return ErrConflict
		}
		if j.result.Counts() {
			prior, err := consecutiveFailures(ctx, tx, opID)
			if err != nil {
				return err
			}
			if prior+1 >= limit {
				w.result = ExecutionResultLimitReached
				w.detail = limitReachedDetail(opID, j)
				class = ExecutionClassCancel
			}
		}
		switch class {
		case ExecutionClassExecuted:
			if err := executeReleaseInTx(ctx, tx, rec, w); err != nil {
				return err
			}
		case ExecutionClassCancel:
			if err := s.cancelReleaseInTx(ctx, tx, rec, w); err != nil {
				return err
			}
		default:
			if err := closeOperationExecution(ctx, tx, attempt.ID, closeOperationExecutionInput{
				EndedAt: w.at, Result: w.result, ObservedHead: w.observedHead, Detail: w.detail}); err != nil {
				return err
			}
		}
		if err := applyReleaseFixWrites(ctx, tx, j, w.result); err != nil {
			return err
		}
		if j.run != nil && j.run.corresponds && (class == ExecutionClassExecuted || class == ExecutionClassCancel) {
			// 反映の段が読んだ終わり（succeeded・failed・cancelled）は、待つ以外の結果を書くこの書き込みで、契約の実行の終わった記録にする。
			if _, err := tx.ExecContext(ctx, `UPDATE contract_run SET ended_at = ?, fix_pending_ref = NULL, fix_verified_ref = NULL, fix_rejected_ref = NULL WHERE id = ? AND ended_at IS NULL AND state IN ('succeeded', 'failed', 'cancelled')`,
				formatTimestamp(w.at), j.run.row.ID); err != nil {
				return err
			}
		}
		if j.landDeliveredRunID != 0 && j.result == ExecutionResultLandSent && w.result == j.result {
			// 「入れてよい」が届いた記録は、結果 land_sent と同じ書き込みで真にする。
			if _, err := tx.ExecContext(ctx, `UPDATE contract_run SET land_delivered = 1 WHERE id = ?`, j.landDeliveredRunID); err != nil {
				return err
			}
		}
		item.Result = w.result
		item.ObservedHead = w.observedHead
		item.Route = j.route
		item.WaitNotResolving = j.waitNotResolving && w.result == ExecutionResultWaitingChecks
		if class == ExecutionClassExecuted {
			item.MergeCommit = w.mergeCommit
		}
		n, err := consecutiveFailures(ctx, tx, opID)
		if err != nil {
			return err
		}
		item.ConsecutiveFailures = n
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 試行の記録で不可逆操作の状態が変わった（実行済み・取り消し）。完了した課題の下書きは、最後の 1 件が終われば消す。
	if class != ExecutionClassWait {
		s.cleanupSpecDraft(ctx, row.ChallengeID, actor)
	}
	return item, nil
}

// limitReachedDetail は、数える結果 j が連続の回数の上限に達して limit_reached で取り消すときの試行の詳細。
// 本来の結果を先頭に置き（詳細に本来の結果を残す）、操作の ID・本来の詳細・反映の依頼を取り消した結果の文を続ける。
// 例: "checks_failed (OP-64); failed checks: e2e-real (failure)"。承認待ちへ戻った操作を人が一覧で見るときの理由になる。
func limitReachedDetail(opID int64, j releaseJudgment) string {
	return appendDetail(appendDetail(string(j.result)+" ("+formatOperationID(opID)+")", j.detail), j.cancelNote)
}
