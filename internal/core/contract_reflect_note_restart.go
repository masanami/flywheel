package core

// このファイルは、完了の前（課題を統合先から main へ上げる途中）の上げる依頼の待ちへの、文つきの「直す」の扱いを持つ
// （docs/features/core-redesign.md の「終わった上げる依頼の問いと、回答を付けた上げ直し」。完了の後の操作の問いの judgeOperationQuestion と同じ決まり）。
//
//   - 待ちが「直す」の添え書きを受ける（requested_action.note_options に fix が入っている）なら、これまでどおり resume で返す。
//   - 受けない待ちへの、文つきの「直す」は、文を捨てて再開しない。resume を呼ばず、その上げる依頼を取り消す。問いと回答は保留に残るので、
//     次に始める上げる依頼の owner_note に入る（collectOwnerNoteItems）。
//   - 取り消しに失敗したときは、保留との結び付きを外さない（回答を失わず、次の確認が取り消しからやり直す）。
//
// 文の無い「直す」・タスクの実行の待ちは対象外。

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// pendingReflectFixNote は、上げる依頼 row の待ちを写した保留に、課題を進めてよい状態で、文つきの「直す」の回答が付いているかを返す
// （読み取りだけ。結び付きは外さない）。
func (s *Store) pendingReflectFixNote(ctx context.Context, row *contractRunRow) (int64, bool, error) {
	if row.Kind != contractRunKindReflect || row.OperationID != nil || row.State != ContractStateWaiting {
		return 0, false, nil
	}
	var holdID int64
	var a, chosen, rawOpts sql.NullString
	found := false
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		qerr := tx.QueryRowContext(ctx,
			`SELECT h.id, h.answer, h.answer_option, h.options FROM contract_run k JOIN hold h ON h.id = k.wait_hold_id JOIN challenge c ON c.id = k.challenge_id
			 WHERE k.id = ? AND k.state = 'waiting' AND c.status IN ('in_progress', 'awaiting_human') AND h.answered_at IS NOT NULL`, row.ID).Scan(&holdID, &a, &chosen, &rawOpts)
		if errors.Is(qerr, sql.ErrNoRows) {
			return nil
		}
		if qerr != nil {
			return qerr
		}
		found, qerr = s.rowMayProceed(ctx, tx, row)
		return qerr
	})
	if err = classifyReadWriteErr(err); err != nil || !found {
		return 0, false, err
	}
	given, err := splitHoldAnswer(a.String, chosen, rawOpts)
	if err != nil {
		return 0, false, nil
	}
	return holdID, given.Choice == OperationQuestionFix && strings.TrimSpace(given.Note) != "", nil
}

// cancelReflectForFixNote は、上げる依頼 row の待ちへの文つきの「直す」の回答が、待ちに受け取られないとき（待ちの note_options に fix が無い）、
// resume を呼ばずにその依頼を取り消す。handled が真なら、この確認はこれで終わり（rep を返す）。偽なら、これまでどおり答えを返す道へ進む。
// form: cli の接続は、取り消して上げ直しても文が届かないので、対象にしない（ここへは来ない決まりの文は、回答を記録する前に断る）。
func (s *Store) cancelReflectForFixNote(ctx context.Context, in ContractPollInput, row *contractRunRow, connector *Connector, binding *sourceBinding, planVersion, cycleID *int64) (rep *ContractRunReport, handled bool, err error) {
	if connector.Form != ConnectorFormFlow {
		return nil, false, nil
	}
	holdID, ok, err := s.pendingReflectFixNote(ctx, row)
	if err != nil || !ok {
		return nil, false, err
	}
	challengeID := formatChallengeID(row.ChallengeID)
	// 待ちがいま「直す」の添え書きを受けるかは、委譲先の状態の確認（requested_action.note_options）で読む。
	command, err := s.fillRowCommandArgs(connector, row, contractCmdStatus, challengeID, binding, contractAnswer{})
	if err != nil {
		return nil, false, err
	}
	workDir := existingContractWorkDir(row, in.WorkDir)
	st, err := s.runExistingContractCommandWith(ctx, in.Client, in.AgentDecl, workDir, row, "status", command, planVersion, cycleID, "", nil, true)
	row.observedRunID = 0
	if err != nil {
		return nil, false, err
	}
	if st.Result != RunResultSucceeded || st.State != ContractStateWaiting || st.RequestedAction == nil || hasOption(st.RequestedAction.NoteOptions, OperationQuestionFix) {
		return nil, false, nil
	}
	rep, err = s.cancelObsoleteContractRun(ctx, in, row, connector, binding, planVersion, cycleID,
		"完了の前の上げる依頼の待ちへの、文つきの「直す」の回答が、待ちに受け取られない（添え書きを受ける選択肢の印が無い）ため、文を捨てて再開せず、依頼の中止を依頼した（回答と文は残り、上げ直す依頼の owner_note に入る）。")
	row.observedRunID = 0
	if err != nil {
		return nil, false, err
	}
	if rep != nil && (rep.Result != RunResultSucceeded || !rep.State.Terminal()) {
		// 取り消せなかった。取り消しの記録が待ちの印を外すので、保留との結び付きを戻す（回答を失わず、次の確認が取り消しからやり直す）。
		if err := classifyReadWriteErr(s.db.Write(context.WithoutCancel(ctx), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE contract_run SET wait_hold_id = ? WHERE id = ? AND wait_hold_id IS NULL AND ended_at IS NULL`, holdID, row.ID)
			return err
		})); err != nil {
			return nil, false, err
		}
	}
	return rep, true, nil
}
