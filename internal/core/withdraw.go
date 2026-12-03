package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// このファイルは課題の取り下げ（T16。docs/features/m4.5-learning-and-self-improvement.md S4。
// M45H13・M45H28・M45H29）を持つ。形は answer と同じく ① 読み取り（PrepareWithdraw）→
// core.Verify → ② 書き込み（ExecuteWithdraw）。遷移の可否は遷移表（T16）だけが決め、
// 取り下げに伴う不可逆操作の差し戻しと保留の閉じ方はここに持つ。

// WithdrawPreview は PrepareWithdraw が返す、取り下げの ① の結果。
type WithdrawPreview struct {
	ChallengeID string
	Title       string
	Status      Status // 取り下げる前の状態
	Reason      string // 入力された理由をそのまま返す（要約の組み立てに使う）
	Version     int    // 表示時点の課題の版（ExecuteWithdraw の ExpectedVersion にそのまま渡す）
	// RejectedOperations は取り下げと同時に差し戻される不可逆操作（pending・approved。ID 昇順）。
	RejectedOperations []IrreversibleOperation
	// ClosedHold は取り下げと同時に回答なしで閉じる開いている保留の問い。無ければ nil。
	ClosedHold *string
	// ClosedHolds は取り下げと同時に閉じる保留のすべて（閉じていない保留。回答済みのものを含む。ID 昇順）。
	ClosedHolds []WithdrawClosedHold
}

// WithdrawClosedHold は取り下げと同時に閉じる保留 1 件（要約に出す）。
type WithdrawClosedHold struct {
	HoldID   string
	Question string
	Answered bool // 回答済みで閉じていない保留なら真
}

// WithdrawRequest は ExecuteWithdraw の入力（②）。
type WithdrawRequest struct {
	ChallengeID     string
	ExpectedVersion int
	Reason          string
}

// withdrawConflictError は取り下げを止める前提（終わっていない委譲の run・release の実行の試行）に
// 当たったこと。ErrConflict を包み CLI では conflict で終わるが（M45H29）、文言は取り下げを止めた理由を
// そのまま示す（ErrConflict 自体の文言「要約の後に課題が変わった」とは読ませない）。
type withdrawConflictError struct{ msg string }

func (e *withdrawConflictError) Error() string { return e.msg }
func (e *withdrawConflictError) Unwrap() error { return ErrConflict }

// errWithdrawOpenDelegation は、着手中で終わっていない委譲の run がある課題を取り下げようとしたこと。
func errWithdrawOpenDelegation(challengeID string) error {
	return &withdrawConflictError{msg: fmt.Sprintf(
		"core: cannot withdraw challenge %s: it has an unfinished delegation run; wait for the run to end", challengeID)}
}

// errWithdrawSpecDraftRunning は、下書きづくりのコマンドを呼んでいる最中の課題を取り下げようとしたこと。
func errWithdrawSpecDraftRunning(challengeID string) error {
	return &withdrawConflictError{msg: fmt.Sprintf(
		"core: cannot withdraw challenge %s: a spec draft command is still running; wait for it to return", challengeID)}
}

// errWithdrawReleaseInProgress は、課題の release に終わっていない（止まっていない）実行の試行があること。
func errWithdrawReleaseInProgress(challengeID string) error {
	return &withdrawConflictError{msg: fmt.Sprintf(
		"core: cannot withdraw challenge %s: a release execution (op exec) is in progress; wait for it to end", challengeID)}
}

// hasOpenContractRunRow は課題 cid に終わっていない契約の run（contract_run。外部の run が動いている・待っている）があるか。
func hasOpenContractRunRow(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contract_run WHERE challenge_id = ? AND ended_at IS NULL`, cid).Scan(&n)
	return n > 0, err
}

// hasOpenDelegationRun は課題 cid に終わっていない委譲の run（契約の start の最中を含む）があるかを返す。
func hasOpenDelegationRun(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM run WHERE challenge_id = ? AND kind IN (?, ?) AND ended_at IS NULL`,
		cid, string(RunKindDelegate), string(RunKindContract)).Scan(&n)
	return n > 0, err
}

// openReleaseAttempts は課題の不可逆操作の、終わっていない実行の試行を ID 昇順で返す。
func openReleaseAttempts(ctx context.Context, tx *sql.Tx, cid int64) ([]*operationExecutionRow, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT e.id FROM operation_execution e JOIN operation o ON o.id = e.operation_id
		 WHERE o.challenge_id = ? AND e.ended_at IS NULL ORDER BY e.id ASC`, cid)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	out := make([]*operationExecutionRow, 0, len(ids))
	for _, id := range ids {
		r, err := getOperationExecution(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// checkWithdrawable は取り下げの前提（完了・取り下げでない、着手中なら終わっていない委譲の run が無い、
// 結果の無い下書きづくりの実行の記録が無い、止まっていない release の実行の試行が無い）を調べる。
//
// release の実行の試行は `op exec` と同じ判定（releaseAttemptStale）で止まったものを開いていないとみなし、
// その試行を stale として返す（書き込み側が interrupted として閉じる）。止まっていない試行があれば conflict
// （取り下げで release を rejected にすると、依頼中のマージの結果を記録する経路が働かないため）。
func checkWithdrawable(ctx context.Context, tx *sql.Tx, cid int64, current *Challenge, at time.Time, contractRunMayBeOpen bool) (stale []*operationExecutionRow, err error) {
	if IsTerminal(Table, StatusVocabulary, current.Status) {
		return nil, ErrTerminalState
	}
	if current.Status == StatusInProgress {
		open, err := hasOpenDelegationRun(ctx, tx, cid)
		if err != nil {
			return nil, err
		}
		if open {
			return nil, errWithdrawOpenDelegation(current.ID)
		}
	}
	// 開始のコマンドを呼んでいる最中は、契約の run の行がまだ無く、下の取り消しの対象にならないので、状態を問わず ① でも拒む。
	if running, err := hasRunningSpecDraftCommand(ctx, tx, cid); err != nil {
		return nil, err
	} else if running {
		return nil, errWithdrawSpecDraftRunning(current.ID)
	}
	// 開いた契約の run（接続ツール側の run）は、どの状態でも先に止める（CancelOpenContractRuns）。要約（①）は止める前に
	// 呼ばれるので許し、実行（②）で拒む。
	if !contractRunMayBeOpen {
		open, err := hasOpenContractRunRow(ctx, tx, cid)
		if err != nil {
			return nil, err
		}
		if open {
			return nil, errWithdrawOpenDelegation(current.ID)
		}
	}
	attempts, err := openReleaseAttempts(ctx, tx, cid)
	if err != nil {
		return nil, err
	}
	for _, a := range attempts {
		if !releaseAttemptStale(a, at) {
			return nil, errWithdrawReleaseInProgress(current.ID)
		}
		stale = append(stale, a)
	}
	return stale, nil
}

// PrepareWithdraw は withdraw の ①（読み取り）。理由が空なら ErrValidation、課題が無ければ ErrNotFound、
// 完了か取り下げなら ErrTerminalState、着手中で終わっていない委譲の run があるか、結果の無い下書きづくりの実行の記録が
// あれば ErrConflict。
func (s *Store) PrepareWithdraw(ctx context.Context, id string, reason string) (*WithdrawPreview, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, ErrValidation
	}
	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}
	// 異常終了した委譲の run を先に回収し、残骸が取り下げを止めないようにする（runs と同じ）。
	if err := s.ReapInterruptedRuns(ctx); err != nil {
		return nil, err
	}

	var preview WithdrawPreview
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		current, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if _, err := checkWithdrawable(ctx, tx, cid, current, s.currentTime(), true); err != nil {
			return err
		}
		ops, err := loadOperations(ctx, tx, cid)
		if err != nil {
			return err
		}
		var rejected []IrreversibleOperation
		for _, op := range ops {
			if op.State == OperationStatePending || op.State == OperationStateApproved {
				rejected = append(rejected, op)
			}
		}
		var closed *string
		if current.Status == StatusAwaitingHuman {
			_, question, _, _, err := loadUnansweredHold(ctx, tx, cid)
			switch {
			case err == nil:
				closed = &question
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		closing, err := loadHoldsToClose(ctx, tx, cid)
		if err != nil {
			return err
		}
		preview = WithdrawPreview{
			ClosedHolds:        closing,
			ChallengeID:        current.ID,
			Title:              current.Title,
			Status:             current.Status,
			Reason:             reason,
			Version:            current.Version,
			RejectedOperations: rejected,
			ClosedHold:         closed,
		}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &preview, nil
}

// ExecuteWithdraw は withdraw の ②（書き込み）。確認が成立した（att が有効な）ことと、表示時点の版
// （ExpectedVersion）がまだ最新であることを条件に、遷移（T16）・不可逆操作の差し戻し・開いている保留の
// クローズ・作業ログを 1 つのトランザクションで行う。承認の行（approval）は作らない。
//
// 作業ログ（entity=challenge・action=withdraw）の before は元の状態、after は status: withdrawn・理由・
// last_occurrence_id（取り下げた時点の発生の id の最大。無ければ 0）。--relayed の証跡は after の
// relay_session・relay_quote に入れる。
func (s *Store) ExecuteWithdraw(ctx context.Context, req WithdrawRequest, att Attestation) (*Challenge, error) {
	if strings.TrimSpace(req.Reason) == "" {
		return nil, ErrValidation
	}
	if !attestationPermits(att, req.ChallengeID, actionWithdraw) {
		return nil, ErrVerificationRejected
	}

	var evidence string
	apply := func(ctx context.Context, tc *transitionCtx) (err error) {
		evidence, err = applyWithdrawal(ctx, tc, req.Reason, att)
		return err
	}
	c, err := s.verifiedTransition(ctx, att, req.ChallengeID, req.ExpectedVersion, OpWithdraw, NoStatus, nil, apply)
	if err != nil {
		return nil, err
	}
	// 分けるかの保留を開いたまま取り下げた課題の証跡は、取り下げが成立した後に消す（消せなくても取り下げは成立している）。
	if cid, ok := parseChallengeID(c.ID); ok && evidence != "" {
		s.discardRequirementEvidence(ctx, evidence, "challenge", cid, att.Actor())
	}
	return c, nil
}

// applyWithdrawal は取り下げの遷移（T16）に伴う書き込み。取り下げ（ExecuteWithdraw）と、区切りを分ける回答の元の課題の
// 取り下げ（applySliceSplit）が同じものを使う。返すのは、取り下げの書き込みが成立した後に消す証跡の場所（無ければ空）。
func applyWithdrawal(ctx context.Context, tc *transitionCtx, reason string, att Attestation) (string, error) {
	stale, err := checkWithdrawable(ctx, tc.tx, tc.id, tc.current, tc.now, false)
	if err != nil {
		return "", err
	}
	// 止まった試行は `op exec` の再実行と同じく interrupted として閉じる（executeRelease と同じ扱い）。
	for _, a := range stale {
		if err := closeOperationExecution(ctx, tc.tx, a.ID, closeOperationExecutionInput{EndedAt: tc.now, Result: ExecutionResultInterrupted}); err != nil {
			return "", err
		}
	}
	if err := rejectOperationsForWithdrawal(ctx, tc, reason, att); err != nil {
		return "", err
	}
	// 開いている保留（回答済みで閉じていないものを含む）を、理由を付けて閉じる。
	if err := closeHoldsOfSettledChallenge(ctx, tc); err != nil {
		return "", err
	}
	evidence, err := releaseSliceSplitHold(ctx, tc)
	if err != nil {
		return "", err
	}
	// 取り下げた課題のタスクのうち、終わっていないものを取りやめる（done は残す）。
	if err := cancelUnfinishedTasks(ctx, tc.tx, tc.rec, tc.id); err != nil {
		return "", err
	}
	var lastOccurrence int64
	if err := tc.tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM occurrence`).Scan(&lastOccurrence); err != nil {
		return "", err
	}
	tc.after["reason"] = reason
	tc.after["last_occurrence_id"] = lastOccurrence
	att.addRelayTo(tc.after)
	return evidence, nil
}

// rejectOperationsForWithdrawal は課題の pending・approved の不可逆操作を rejected にし、操作ごとに
// 作業ログ（entity=operation・action=reject）を残す（M45H29。取り下げた後に release が実行される経路を断つ）。
// 承認の行は作らない。
func rejectOperationsForWithdrawal(ctx context.Context, tc *transitionCtx, reason string, att Attestation) error {
	rows, err := tc.tx.QueryContext(ctx,
		`SELECT id, state, version FROM operation WHERE challenge_id = ? AND state IN (?, ?) ORDER BY id ASC`,
		tc.id, string(OperationStatePending), string(OperationStateApproved))
	if err != nil {
		return err
	}
	type opRow struct {
		id      int64
		state   string
		version int
	}
	var ops []opRow
	for rows.Next() {
		var r opRow
		if err := rows.Scan(&r.id, &r.state, &r.version); err != nil {
			_ = rows.Close()
			return err
		}
		ops = append(ops, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, r := range ops {
		res, err := tc.tx.ExecContext(ctx,
			`UPDATE operation SET state = ?, version = ? WHERE id = ? AND version = ?`,
			string(OperationStateRejected), r.version+1, r.id, r.version)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return fmt.Errorf("core: withdraw reject operation %s: expected to update 1 row, updated %d", formatOperationID(r.id), n)
		}
		after := map[string]any{"state": string(OperationStateRejected), "version": r.version + 1, "reason": reason}
		att.addRelayTo(after)
		if err := tc.rec.record("operation", r.id, string(OpReject), map[string]any{"state": r.state}, after); err != nil {
			return err
		}
	}
	return nil
}

// loadHoldsToClose は課題の閉じていない保留（回答済みを含む）を ID 昇順で返す（closeHoldsOfSettledChallenge が閉じる範囲と同じ）。
func loadHoldsToClose(ctx context.Context, tx *sql.Tx, cid int64) ([]WithdrawClosedHold, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, question, answer IS NOT NULL FROM hold WHERE challenge_id = ? AND closed_at IS NULL ORDER BY id ASC`, cid)
	if err != nil {
		return nil, err
	}
	var out []WithdrawClosedHold
	for rows.Next() {
		var id int64
		var h WithdrawClosedHold
		if err := rows.Scan(&id, &h.Question, &h.Answered); err != nil {
			_ = rows.Close()
			return nil, err
		}
		h.HoldID = formatHoldID(id)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	return out, rows.Close()
}
