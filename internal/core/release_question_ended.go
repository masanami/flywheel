package core

// このファイルは、完了の課題の上げる依頼（契約の実行の種類が reflect）が、衝突か検査の失敗を直せずに終わったとき（docs/features/resume-after-promotion-stop.md §2）の
// 操作の問いと、「回答を付けて上げ直す」を持つ。
//
//   - 終わりの失敗の識別が対象（sync_conflict・promotion_gate_red・promotion_gate_rerun_exhausted・linux_ci_red・linux_ci_rerun_exhausted）なら、承認を取り消さず
//     （結果 waiting_delegate）、課題を完了のまま、問いを 1 件立てる（judgeEndedOperationQuestion）。選択肢は「回答を付けて上げ直す」（retry。文が必須）と「やめる」。
//   - 「回答を付けて上げ直す」は、終わった上げる依頼の記録を閉じ、同じ startReflectRequest の道で新しい依頼を始める。owner_note に、この問いと回答を入れる。
//     空きが無い・費用の上限のときは、回答を残して次の段で始める（二重には始めない）。始められなかったときは、その理由を新しい問いに出す。
//   - 検査の失敗の待ちの「直す」に文が付いていて、待ちがその文を受けない（note_options に fix が無い）とき、文を捨てて再開せず、その依頼を取り消して同じ道で上げ直す。

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// OperationQuestionRetry は、終わった上げる依頼の問いの選択肢「回答を付けて上げ直す」の識別。
const OperationQuestionRetry = "retry"

const (
	// OperationQuestionClosedRestarted は、回答を付けて上げ直す新しい依頼を始めた。
	OperationQuestionClosedRestarted = "restarted"
	// OperationQuestionClosedStartFailed は、上げ直しを始められなかった（理由は新しい問いに出す）。
	OperationQuestionClosedStartFailed = "start_failed"
)

const endedWaitKeyPrefix = "ended:"

// reflectFailureReasons は、直せずに終わった失敗の識別と、問いの理由に書く言い方。
var reflectFailureReasons = map[string]string{
	"sync_conflict":                  "main との衝突を直せずに終わりました",
	"promotion_gate_red":             "main に入れる前の検査が落ちたまま終わりました",
	"promotion_gate_rerun_exhausted": "main に入れる前の検査のやり直しの回数を使い切って終わりました",
	"linux_ci_red":                   "main に入れる前の Linux の CI が落ちたまま終わりました",
	"linux_ci_rerun_exhausted":       "main に入れる前の Linux の CI のやり直しの回数を使い切って終わりました",
}

var failedSummaryReason = regexp.MustCompile(`: failed \(([a-z0-9_]+)\)`)

// reflectEndedFailureCode は、終わりを読んだ上げる依頼の失敗の識別（対象のものだけ。それ以外・失敗で終わっていないときは空）。
// 契約の出力の failure があればその識別、無い古い実行は要約の「failed (識別)」から読む。読めなければ空（いまの扱いのまま）。
func reflectEndedFailureCode(rep *ContractRunReport) string {
	if rep == nil || rep.State != ContractStateFailed {
		return ""
	}
	code := ""
	if rep.Failure != nil && rep.Failure.Reason != "" {
		code = rep.Failure.Reason
	} else if m := failedSummaryReason.FindStringSubmatch(rep.Summary); m != nil {
		code = m[1]
	}
	if _, ok := reflectFailureReasons[code]; !ok {
		return ""
	}
	return code
}

// endedFailureText は、問いの理由・保留の問いに足す、直せなかった理由の文（失敗の識別・直す AI の要約・落ちた検査の出力の末尾）。
// 契約の出力の failure が無い古い実行は、失敗の識別と委譲先の要約だけ。
func endedFailureText(code string, rep *ContractRunReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "上げる依頼が、%s（失敗の識別: %s）。", reflectFailureReasons[code], code)
	hasDetail := false
	if f := rep.Failure; f != nil {
		if v := strings.TrimSpace(f.StepSummary); v != "" {
			hasDetail = true
			b.WriteString("\n\n直せなかった理由（直す AI の要約）:\n" + v)
		}
		if v := strings.TrimSpace(f.OutputTail); v != "" {
			hasDetail = true
			b.WriteString("\n\n落ちた検査の出力の末尾:\n" + v)
		}
	}
	if !hasDetail {
		b.WriteString("\n\n（フローの出力に、直せなかった理由の詳細が無かった。失敗の識別だけを出す）")
		if v := strings.TrimSpace(rep.Summary); v != "" {
			b.WriteString("\n委譲先の要約: " + v)
		}
	}
	return b.String()
}

// replyTextNotice は、回答の文が上げるフローの直す AI に渡らない委譲先（form: cli）の問いに足す文。
const replyTextNotice = "\n\nこの委譲先は form: cli で、宣言の commands.reflect に回答を差し込む口が無いので、回答の文は直す AI に渡りません。"

// cliNoteNotice は、待ちの選択肢に添えた文が直す AI に渡らない委譲先（form: cli）の、検査の失敗の待ちの問いに足す文。
const cliNoteNotice = "\n\nこの委譲先は form: cli で、回答の文は直す AI に渡りません。"

// connectorIsCLIForm は、宣言 d の接続 id が form: cli か。宣言に見つからない・宣言が無いときは偽（flow として扱う。これまでの扱い）。
func connectorIsCLIForm(d *ConnectorsDeclaration, id string) bool {
	c, err := findCLIConnector(d, id)
	return err == nil && c.Form != ConnectorFormFlow
}

func draftEndedOperationQuestion(code string, rep *ContractRunReport, connector *Connector) operationQuestionDraft {
	flowForm := connector != nil && connector.Form == ConnectorFormFlow
	reason := endedFailureText(code, rep)
	if !flowForm {
		reason += replyTextNotice
	}
	return operationQuestionDraft{reason: reason, options: []OperationQuestionOption{
		{ID: OperationQuestionRetry, Label: "回答を付けて上げ直す", AcceptsNote: flowForm, Effect: retryEffect(flowForm)},
		{ID: OperationQuestionAbort, Label: "やめる", Effect: "上げる依頼を取り消し、main へのマージの操作を承認待ちへ戻す。課題は完了のまま。"},
	}}
}

// retryEffect は「回答を付けて上げ直す」を選ぶと何が起きるか。form: cli は文が直す AI に渡らないので、渡るとは書かない。
func retryEffect(flowForm bool) string {
	if flowForm {
		return "回答の文を必須にして、承認を保ったまま、新しい上げる依頼を始める。回答の文は、この問いと一緒に直す AI へ渡る。"
	}
	return "回答の文を必須にして、承認を保ったまま、新しい上げる依頼を始める。回答の文は直す AI には渡らない（この委譲先は form: cli）。"
}

func isEndedWaitKey(key string) bool { return strings.HasPrefix(key, endedWaitKeyPrefix) }

// judgeEndedOperationQuestion は、上げる依頼が対象の失敗（code）で終わっているときの反映の段の判定（承認は保ち、課題は完了のまま）。
// 開いている問いが無ければ 1 件立てて待つ。未回答なら待つ。「回答を付けて上げ直す」の回答があれば、終わった依頼の記録を閉じて新しい依頼を始める。
func (s *Store) judgeEndedOperationQuestion(ctx context.Context, row *operationRow, opts ReleaseExecOptions, run *releaseRun, rep *ContractRunReport, code, observed string) (releaseJudgment, error) {
	now := opts.Now
	if now == nil {
		now = s.currentTime
	}
	j := releaseJudgment{observedHead: observed, route: run.route(), result: ExecutionResultWaitingDelegate}
	var connector *Connector
	if c, err := findCLIConnector(opts.Connectors, run.row.ConnectorID); err == nil {
		connector = c
	}
	q, err := s.ensureOperationQuestion(ctx, row.ID, run.row.ID, endedWaitKeyPrefix+code, draftEndedOperationQuestion(code, rep, connector), now())
	if err != nil {
		return releaseJudgment{}, err
	}
	if q.Answer == nil {
		j.detail = "waiting for the owner's answer to the question: " + formatOperationID(row.ID)
		return j, nil
	}
	switch q.Answer.Option {
	case OperationQuestionAbort:
		j.result = ExecutionResultDelegateEnded
		j.detail = "the owner chose to abort the release at the question " + formatOperationID(row.ID)
		return j, nil
	case OperationQuestionRetry:
		return s.restartReflectAfterAnswer(ctx, row, opts, run, observed)
	}
	return releaseJudgment{}, fmt.Errorf("core: operation question %d has an unknown answer %q", q.ID, q.Answer.Option)
}

// endReleaseRunRecord は反映の依頼の契約の実行 run を、終わった記録にする（終わっていなければ）。委譲先のコマンドは呼ばない。
func (s *Store) endReleaseRunRecord(ctx context.Context, run *releaseRun) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE contract_run SET ended_at = ?, fix_pending_ref = NULL, fix_verified_ref = NULL, fix_rejected_ref = NULL WHERE id = ? AND ended_at IS NULL`,
			formatTimestamp(s.currentTime()), run.row.ID)
		return err
	})
	return classifyReadWriteErr(err)
}

// restartReflectAfterAnswer は、終わった（または取り消した）上げる依頼の記録を閉じて、同じ道（startReflectRequest）で新しい依頼を始める。
// 承認は保つ。始める前に閉じるので、始められなかった（空き・費用）ときも、次の段が回答を残したまま始め直す（二重には始めない）。
func (s *Store) restartReflectAfterAnswer(ctx context.Context, row *operationRow, opts ReleaseExecOptions, run *releaseRun, observed string) (releaseJudgment, error) {
	if err := s.endReleaseRunRecord(ctx, run); err != nil {
		return releaseJudgment{}, err
	}
	j, err := s.startReflectRequest(ctx, row, opts, observed)
	if err != nil {
		return releaseJudgment{}, err
	}
	j.run = nil
	return j, nil
}

// pendingRestartQuestion は反映の操作 opID の、回答済みで上げ直しの順番を待っている問い（開いていて、回答が上げ直し〔retry〕か、文つきで取り消して上げ直す
// 「直す」）を返す。無ければ nil。unanswered は、回答を待っている問いが開いているか。
func (s *Store) pendingRestartQuestion(ctx context.Context, opID int64) (pending *OperationQuestion, unanswered bool, err error) {
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		q, err := loadOpenOperationQuestionInTx(ctx, tx, opID)
		if err != nil || q == nil {
			return err
		}
		switch {
		case q.Answer == nil:
			unanswered = true
		case q.Answer.Option == OperationQuestionRetry, q.Answer.Option == OperationQuestionFix && q.Answer.Text != "":
			pending = q
		}
		return nil
	})
	return pending, unanswered, classifyReadWriteErr(err)
}

func (s *Store) closeRestartQuestion(ctx context.Context, qid int64, reason string, at time.Time) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE operation_question SET handed_at = ?, closed_at = ?, closed_reason = ? WHERE id = ? AND closed_at IS NULL`,
			formatTimestamp(at), formatTimestamp(at), reason, qid)
		return err
	})
	return classifyReadWriteErr(err)
}

// startReflectRequest は beginReflectRequest の、問いの扱いを足した入口。回答を待つ問いが開いている間は、上げる依頼を始め直さない。
// 回答済みで上げ直しを待つ問いがあれば、その問いと回答を owner_note に入れて始め、始められたら問いを閉じる。始められなかった（失敗・宣言が
// owner_note を受けない定義など）ときは、その理由を新しい問いに出して待つ（承認は取り消さない）。
func (s *Store) startReflectRequest(ctx context.Context, row *operationRow, opts ReleaseExecOptions, observed string) (releaseJudgment, error) {
	pending, unanswered, err := s.pendingRestartQuestion(ctx, row.ID)
	if err != nil {
		return releaseJudgment{}, err
	}
	if unanswered {
		return releaseJudgment{result: ExecutionResultWaitingDelegate, observedHead: observed,
			detail: "waiting for the owner's answer to the question: " + formatOperationID(row.ID)}, nil
	}
	j, err := s.beginReflectRequest(ctx, row, opts, observed)
	if pending == nil || err != nil {
		return j, err
	}
	now := opts.Now
	if now == nil {
		now = s.currentTime
	}
	switch j.result {
	case ExecutionResultReflectStarted:
		return j, s.closeRestartQuestion(ctx, pending.ID, OperationQuestionClosedRestarted, now())
	case ExecutionResultUnsupported, ExecutionResultReflectFailed:
		// 始められなかった理由（古い定義が owner_note を受けない・宣言を埋められない・作業ディレクトリが無い など）を、新しい問いに出す。承認は保つ。
		reason := "回答を付けた上げ直しを始められませんでした。\n" + j.detail + "\n\n回答の文は残っています。理由を直してから、もう一度答えてください（前の回答も、次の上げ直しの owner_note に入ります）。"
		if err := s.closeRestartQuestion(ctx, pending.ID, OperationQuestionClosedStartFailed, now()); err != nil {
			return releaseJudgment{}, err
		}
		flowForm := true
		_ = s.db.Read(ctx, func(tx *sql.Tx) error {
			var connID string
			if err := tx.QueryRowContext(ctx, `SELECT connector_id FROM contract_run WHERE id = ?`, pending.ContractRunID).Scan(&connID); err == nil {
				flowForm = !connectorIsCLIForm(opts.Connectors, connID)
			}
			return nil
		})
		if !flowForm {
			reason += cliNoteNotice
		}
		draft := operationQuestionDraft{reason: reason, options: []OperationQuestionOption{
			{ID: OperationQuestionRetry, Label: "回答を付けて上げ直す", Effect: "回答の文を必須にして、承認を保ったまま、新しい上げる依頼をもう一度始める。" + map[bool]string{true: "", false: "回答の文は直す AI には渡らない（この委譲先は form: cli）。"}[flowForm]},
			{ID: OperationQuestionAbort, Label: "やめる", Effect: "main へのマージの操作を承認待ちへ戻す。課題は完了のまま。"},
		}}
		if _, err := s.ensureOperationQuestion(ctx, row.ID, pending.ContractRunID, endedWaitKeyPrefix+"start_failed", draft, now()); err != nil {
			return releaseJudgment{}, err
		}
		return releaseJudgment{result: ExecutionResultWaitingDelegate, observedHead: observed,
			detail: "could not start the reflect request again; asking the owner: " + j.detail}, nil
	}
	return j, nil
}
