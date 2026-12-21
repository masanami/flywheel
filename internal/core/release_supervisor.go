package core

// このファイルは、承認済みの反映の操作の上げる依頼が検査の失敗の待ち（fix・rerun を選べる待ち。promotion-failed・linux-ci-failed）に居るとき、
// 操作の問い（release_question.go）を立てる前に、スーパーバイザーが先に「直す」か「やり直す」を答える経路を持つ
// （docs/features/ci-wait-once-before-main.md の S3。承認の前の待ちと同じ順）。
//
//   - 入口は、完了の課題のうち、承認済みの反映の操作に結び付いた上げる依頼がその待ちに居るときだけ（ほかの完了の課題は通さない）。
//   - 答えてよいのは fix と rerun だけ。やめる・main への取り込み・承認は答えさせない（選べる選択肢に入れない）。
//   - 答えは pending で書き、上げる依頼へ resume で返した結果で executed・rejected・failed に書き換える。判断の間・再開の前に、承認が取り消された・待ちが進んだなら、捨てて再開しない。
//   - 答えられないとき（使わない設定・決められない・上げる・出力の不備・回数の上限・上げる依頼へ返せなかった）は、操作の問いにする。理由に見立てを足す。
//   - 答えて再開できる回数の上限（supervisorAnswerLimit）は、承認の前の答えと同じ数に入る（課題ごとに、最後のオーナーの回答より後）。
//     オーナーの回答には、操作の問いへの回答も数える（lastOwnerAnswerAt）。フローの側の回数（直す 2 回・やり直す 2 回）は、フローが持つ。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// supervisorReleaseNoteHead は、スーパーバイザーが書いた添え書きの先頭に付ける印（上げるフローの次のステップへ渡る文で、書いた者が分かるようにする）。
const supervisorReleaseNoteHead = "スーパーバイザーの添え書き: "

// supervisorReleaseAnswerable は、スーパーバイザーに答えさせてよい選択肢（待ちが持つものだけ。やめる・main への取り込み・承認は含めない）。
func supervisorReleaseAnswerable(ra *ContractRequestedAction) []string {
	var out []string
	for _, id := range []string{OperationQuestionFix, OperationQuestionRerun} {
		if hasOption(ra.Options, id) {
			out = append(out, id)
		}
	}
	return out
}

// superviseOperationWait は、上げる依頼の検査の失敗の待ち ra に、操作の問いを立てる前に、判断点 SV を呼ぶ。
// 答えて上げる依頼へ返せたら handled を真にして、その周の判定 j を返す（問いは立てない）。そうでなければ handled は偽で、reason が空でなければ
// 操作の問いの理由の先頭へ付ける（呼べなかった・上げる・出力の不備・回数の上限・返せなかったときの見立て）。呼ばないとき（使わない設定など）は reason も空。
func (s *Store) superviseOperationWait(ctx context.Context, row *operationRow, opts ReleaseExecOptions, run *releaseRun, ra *ContractRequestedAction, key string, draft operationQuestionDraft, base releaseJudgment) (handled bool, reason string, j releaseJudgment, err error) {
	if !canRouteToSupervisor(opts.Judgment, opts.Agent) || opts.CycleID == "" {
		return false, "", j, nil
	}
	choices := supervisorReleaseAnswerable(ra)
	if len(choices) == 0 {
		return false, "", j, nil
	}
	if reached, err := s.answerLimitReached(ctx, row.ChallengeID); err != nil {
		return false, "", j, err
	} else if reached {
		return false, supervisorAnswerLimitNotice, j, nil
	}
	connector, _ := findCLIConnector(opts.Connectors, run.row.ConnectorID)
	text := strings.TrimSpace(ra.Text)
	if text == "" {
		text = draft.reason
	}
	question := "承認済みの main へのマージの上げる依頼が、main に入れる前の検査で止まっている（承認は保たれている）。直す（fix）かやり直す（rerun）だけを答えてよい。" +
		"中止・main への取り込み・承認は答えられない。\n" + draft.reason
	route, err := s.routeChildQuestions(ctx, childRouteParams{
		Decl: opts.Agent, Judgment: opts.Judgment, CycleID: opts.CycleID, Cycle: opts.JudgmentCycle,
		ChallengeID: row.ChallengeID, Question: question,
		Questions:     []ChildQuestion{{Question: text, Options: choices}},
		RunRecordDir:  contractWaitRunRecordDir(connector, ra, run.row.ExternalRunID),
		Operation:     row.ID,
		OperationWait: operationWaitToken(row.ID, run.row.ID, key),
		TargetBase:    targetBaseOfWorkDir(s.workspace, opts.Connectors, run.row.WorkDir),
	})
	if err != nil {
		return false, "", j, err
	}
	if !route.Answered {
		// 判断の間に承認が取り消された・課題が完了でなくなったときは、古い待ちの問いを立てない。
		open, err := s.releaseWaitApproved(ctx, row.ID)
		if err != nil {
			return false, "", j, err
		}
		if !open {
			base.result = ExecutionResultWaitingDelegate
			base.detail = "the approval was withdrawn while the supervisor judged; no question was raised"
			return true, "", base, nil
		}
		return false, supervisorEscalationReason(route), j, nil
	}
	answer := route.Answers[0].Answer
	done := context.WithoutCancel(ctx) // 呼んだ後の記録は、周が止められても行う
	finish := func(result SupervisorActionResult, why SupervisorRejectReason) error {
		_, err := s.finishSupervisorGateAction(done, route.ActionID, result, why)
		return err
	}
	// 判断の間・再開の前に、承認が取り消された・待ちが進んだなら、答えを捨てて再開しない。
	still, err := s.releaseWaitStillOpen(ctx, row.ID, run.row.ID, ra)
	if err != nil {
		return false, "", j, err
	}
	if !still {
		if err := finish(ActionRejected, RejectStateChanged); err != nil {
			return false, "", j, err
		}
		base.result = ExecutionResultWaitingDelegate
		base.detail = "discarded the supervisor's answer " + answer + ": the approval was withdrawn or the wait moved on while it was judged"
		return true, "", base, nil
	}
	// 判断の間にオーナーが問いに答えていたら、スーパーバイザーの答えを捨てる（再開せず、問いも閉じない。オーナーの回答は次の送りが処理する）。
	discardForOwner := func() (bool, error) {
		answered, err := s.operationQuestionAnswered(ctx, row.ID)
		if err != nil || !answered {
			return false, err
		}
		return true, finish(ActionRejected, RejectStateChanged)
	}
	if discarded, err := discardForOwner(); err != nil || discarded {
		return false, "", j, err
	}
	// 再開の前に、上げる依頼の待ちを読み直し、判断した待ちのままか（選択肢・前に答えた回数まで同じか）を確かめる。
	if cur, _, serr := s.releaseContractCommand(ctx, opts, run, "status", contractFill{}, true); serr != nil {
		return false, "", j, serr
	} else if cur == nil || cur.Result != RunResultSucceeded || cur.State != ContractStateWaiting || cur.RequestedAction == nil || operationWaitKey(cur.RequestedAction) != key {
		if err := finish(ActionRejected, RejectStateChanged); err != nil {
			return false, "", j, err
		}
		base.result = ExecutionResultWaitingDelegate
		base.detail = "discarded the supervisor's answer " + answer + ": the wait moved on while it was judged"
		return true, "", base, nil
	}
	if discarded, err := discardForOwner(); err != nil || discarded {
		return false, "", j, err
	}
	note := ""
	if route.Note != "" && hasOption(ra.NoteOptions, answer) {
		note = supervisorReleaseNoteHead + route.Note
	}
	rep, why, err := s.releaseContractCommand(ctx, opts, run, "resume",
		contractFill{Answer: contractAnswer{Choice: answer, Note: note, AnsweredBy: contractAnsweredBySupervisor}}, true)
	if err != nil {
		if ferr := finish(ActionFailed, ""); ferr != nil {
			return false, "", j, ferr
		}
		return false, "", j, err
	}
	var failure string
	switch {
	case why != "":
		failure = why
	case rep.Result != RunResultSucceeded:
		failure = fmt.Sprintf("%s: %s", rep.Result, rep.Error)
	case rep.State == ContractStateWaiting && rep.RequestedAction != nil && operationWaitKey(rep.RequestedAction) == key:
		failure = "the contract run did not accept the answer and is still at the same wait"
	}
	if failure != "" {
		if err := finish(ActionFailed, ""); err != nil {
			return false, "", j, err
		}
		return false, fmt.Sprintf("スーパーバイザーが「%s」と答えたが、上げる依頼へ返せなかった（%s）。", answer, failure), j, nil
	}
	if err := finish(ActionExecuted, ""); err != nil {
		return false, "", j, err
	}
	base.result = ExecutionResultWaitingDelegate
	base.detail = "returned the supervisor's answer " + answer + " to the contract run (action " + strconv.FormatInt(route.ActionID, 10) + ")"
	return true, "", base, nil
}

// supervisorEscalationReason は、スーパーバイザーが答えなかった route の、操作の問いの理由の先頭へ付ける文（見立てがあれば足す）。無ければ空。
func supervisorEscalationReason(route childRoute) string {
	var parts []string
	if route.Reason != "" {
		parts = append(parts, route.Reason)
	}
	if e := route.Escalation; e != nil {
		if v := strings.TrimSpace(e.Findings); v != "" {
			parts = append(parts, "スーパーバイザーの見立て: "+v)
		}
		if v := strings.TrimSpace(e.Recommendation); v != "" {
			parts = append(parts, "スーパーバイザーの推奨: "+v)
		}
	}
	return strings.Join(parts, "\n")
}

// operationQuestionAnswered は、反映の操作 opID の開いている問いに、オーナーの回答が入っているか（読み取りだけ）。
func (s *Store) operationQuestionAnswered(ctx context.Context, opID int64) (bool, error) {
	var n int
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM operation_question WHERE operation_id = ? AND closed_at IS NULL AND answer_option IS NOT NULL`, opID).Scan(&n)
	})
	return n > 0, classifyReadWriteErr(err)
}

// releaseWaitStillOpen は、反映の操作 opID がまだ承認済みで課題が完了のままで、上げる依頼（契約の実行 contractRunID）が、判断した待ち ra のまま
// 待っているか（読み取りだけ）。
func (s *Store) releaseWaitStillOpen(ctx context.Context, opID, contractRunID int64, ra *ContractRequestedAction) (bool, error) {
	var ok bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		row, err := loadOperationRow(ctx, tx, opID)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		ch, err := loadChallenge(ctx, tx, row.ChallengeID)
		if err != nil {
			return err
		}
		if ok, err = releaseWaitMayProceed(ctx, tx, ch, opID); err != nil || !ok {
			return err
		}
		var state, text sql.NullString
		var ended sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT state, requested_text, ended_at FROM contract_run WHERE id = ?`, contractRunID).Scan(&state, &text, &ended); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				ok = false
				return nil
			}
			return err
		}
		ok = !ended.Valid && state.String == string(ContractStateWaiting) && strings.TrimSpace(text.String) == strings.TrimSpace(ra.Text)
		return nil
	})
	return ok, classifyReadWriteErr(err)
}

// releaseWaitApproved は、反映の操作 opID がまだ承認済みで課題が完了のままか（読み取りだけ）。
func (s *Store) releaseWaitApproved(ctx context.Context, opID int64) (bool, error) {
	var ok bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		row, err := loadOperationRow(ctx, tx, opID)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		ch, err := loadChallenge(ctx, tx, row.ChallengeID)
		if err != nil {
			return err
		}
		ok, err = releaseWaitMayProceed(ctx, tx, ch, opID)
		return err
	})
	return ok, classifyReadWriteErr(err)
}
