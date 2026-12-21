package core

// このファイルは、反映の操作に付く問い（操作の問い。表 operation_question）を持つ
// （docs/features/core-redesign.md の反映の段・docs/features/ci-wait-once-before-main.md の S2）。
//
// 完了の課題の、承認済みの反映の操作に operation_id で結び付いた上げる依頼（契約の実行の種類が reflect）が、検査の失敗の待ち
// （選択肢に fix か rerun があるもの。promotion-failed・linux-ci-failed）に居るとき、完了の課題には保留を作れないので、
// 承認を取り消さず、この問いを 1 件立てる。オーナーは `flywheel answer <OP-ID> --option <識別> [--answer <文>]` で答える。
//
//   - 問いを立てる・見つける・閉じる: judgeOperationQuestion（反映の段が回すたび。同じ待ちの問いは 1 件のまま）。
//   - 答えを記録する: ExecuteOperationAnswer（本人確認つき。スーパーバイザー・判断点の応答からは通さない）。
//   - 答えを上げる依頼へ返す: 反映の段（記録の直後に 1 回回す。失敗したら回答を失わず、次の段が送り直す）。
//   - fix・rerun の選択と文だけを返す。land と承認は選択肢に入れず、問いが開いている間・回答を送り終えるまで land を返さない。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// 操作の問いの選択肢の識別（上げるフローの検査の失敗の待ちの入力）。
const (
	OperationQuestionFix   = "fix"
	OperationQuestionRerun = "rerun"
	OperationQuestionAbort = "abort"
)

// 操作の問いを閉じた理由（closed_reason）。
const (
	// OperationQuestionClosedHanded は、回答を上げる依頼へ送り終えた。
	OperationQuestionClosedHanded = "handed"
	// OperationQuestionClosedAdvanced は、待ちが外から進んだ（別の待ちに替わった・実行が動き出した・終わった）。
	OperationQuestionClosedAdvanced = "advanced"
	// OperationQuestionClosedApprovalGone は、反映の操作の承認が取り消された・実行された・閉じた、または課題が完了でなくなった。
	OperationQuestionClosedApprovalGone = "approval_gone"
	// OperationQuestionClosedAborted は、オーナーが「やめる」を選び、上げる依頼を取り消して承認待ちへ戻した。
	OperationQuestionClosedAborted = "aborted"
)

// operationQuestionOptionIDs は操作の問いの選択肢にしてよい識別（この順に並べる。land・承認は入れない）。
var operationQuestionOptionIDs = []string{OperationQuestionFix, OperationQuestionRerun, OperationQuestionAbort}

var operationQuestionDefaultLabels = map[string]string{
	OperationQuestionFix:   "直す",
	OperationQuestionRerun: "やり直す",
	OperationQuestionAbort: "やめる",
}

// OperationQuestionOption は操作の問いの選択肢 1 つ。
type OperationQuestionOption struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Effect string `json:"effect"`
	// AcceptsNote は、この選択肢に添えた文が上げるフローの次のステップへ渡ること（待ちの note_options に入っているとき）。
	AcceptsNote bool `json:"accepts_note,omitempty"`
}

// OperationQuestionAnswer は操作の問いへの回答の記録。
type OperationQuestionAnswer struct {
	Option       string
	Text         string
	AnsweredAt   time.Time
	AnsweredBy   string
	Channel      string
	Verification string
	RelaySession *string
	RelayQuote   *string
}

// OperationQuestion は反映の操作に付く問い 1 件。
type OperationQuestion struct {
	ID          int64
	OperationID string
	ChallengeID string
	// ChallengeTitle は課題の題名（status・show の表示用）。
	ChallengeTitle string
	// ContractRunID は問いを出した上げる依頼の契約の実行の内部の番号。
	ContractRunID int64
	Reason        string
	Options       []OperationQuestionOption
	RaisedAt      time.Time
	// Answer は回答（未回答は nil）。HandedAt は上げる依頼へ送り終えた時刻（未送信は nil）。
	Answer   *OperationQuestionAnswer
	HandedAt *time.Time
	// ClosedAt・ClosedReason は閉じた時刻と理由（開いている問いは nil・空）。
	ClosedAt     *time.Time
	ClosedReason string
	// NoteUndelivered は、送った文が上げるフローのどのステップにも届かなかったこと。
	NoteUndelivered bool
	// waitKey は問いを立てた待ちの見分け。
	waitKey string
}

// Open は問いが開いているか（回答を送り終えるまで開いたまま）。
func (q OperationQuestion) Open() bool { return q.ClosedAt == nil }

// Waiting は、オーナーの回答を待っているか（開いていて、まだ答えていない）。
func (q OperationQuestion) Waiting() bool { return q.Open() && q.Answer == nil }

const operationQuestionColumns = `q.id, q.operation_id, o.challenge_id, c.title, q.contract_run_id, q.reason, q.options, q.raised_at,
	q.answer_option, q.answer_text, q.answered_at, q.answered_by, q.answered_channel, q.answered_verification, q.relay_session, q.relay_quote,
	q.handed_at, q.closed_at, q.closed_reason, q.note_undelivered, q.wait_key`

const operationQuestionFrom = ` FROM operation_question q JOIN operation o ON o.id = q.operation_id JOIN challenge c ON c.id = o.challenge_id`

func scanOperationQuestion(sc interface{ Scan(...any) error }) (*OperationQuestion, error) {
	var (
		q                                    OperationQuestion
		opID, cid                            int64
		options, raisedAt                    string
		ansOpt, ansText, ansAt, ansBy, ansCh sql.NullString
		ansVer, relSess, relQuote            sql.NullString
		handedAt, closedAt, closedReason     sql.NullString
		undelivered                          int
	)
	if err := sc.Scan(&q.ID, &opID, &cid, &q.ChallengeTitle, &q.ContractRunID, &q.Reason, &options, &raisedAt,
		&ansOpt, &ansText, &ansAt, &ansBy, &ansCh, &ansVer, &relSess, &relQuote,
		&handedAt, &closedAt, &closedReason, &undelivered, &q.waitKey); err != nil {
		return nil, err
	}
	q.OperationID, q.ChallengeID = formatOperationID(opID), formatChallengeID(cid)
	if err := json.Unmarshal([]byte(options), &q.Options); err != nil {
		return nil, fmt.Errorf("core: operation question %d: options: %w", q.ID, err)
	}
	var err error
	if q.RaisedAt, err = parseTimestamp(raisedAt); err != nil {
		return nil, err
	}
	if ansOpt.Valid {
		a := &OperationQuestionAnswer{Option: ansOpt.String, Text: ansText.String, AnsweredBy: ansBy.String, Channel: ansCh.String, Verification: ansVer.String}
		if a.AnsweredAt, err = parseTimestamp(ansAt.String); err != nil {
			return nil, err
		}
		if relSess.Valid {
			v := relSess.String
			a.RelaySession = &v
		}
		if relQuote.Valid {
			v := relQuote.String
			a.RelayQuote = &v
		}
		q.Answer = a
	}
	parse := func(n sql.NullString) (*time.Time, error) {
		if !n.Valid {
			return nil, nil
		}
		t, err := parseTimestamp(n.String)
		return &t, err
	}
	if q.HandedAt, err = parse(handedAt); err != nil {
		return nil, err
	}
	if q.ClosedAt, err = parse(closedAt); err != nil {
		return nil, err
	}
	q.ClosedReason = closedReason.String
	q.NoteUndelivered = undelivered != 0
	return &q, nil
}

// loadOpenOperationQuestionInTx は反映の操作 opID の、開いている問い（無ければ nil）。
func loadOpenOperationQuestionInTx(ctx context.Context, tx *sql.Tx, opID int64) (*OperationQuestion, error) {
	q, err := scanOperationQuestion(tx.QueryRowContext(ctx,
		`SELECT `+operationQuestionColumns+operationQuestionFrom+` WHERE q.operation_id = ? AND q.closed_at IS NULL`, opID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return q, err
}

// listOperationQuestionsWhere は条件 where（引数 args）に合う問いを、問いの番号の昇順に返す。
func listOperationQuestionsWhere(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]OperationQuestion, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+operationQuestionColumns+operationQuestionFrom+` WHERE `+where+` ORDER BY q.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []OperationQuestion{}
	for rows.Next() {
		q, err := scanOperationQuestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *q)
	}
	return out, rows.Err()
}

// operationQuestionLiveCondition は、いま答えを待てる問いの条件: 開いていて、反映の操作が承認済みで、課題が完了のまま。
// 閉じ忘れた問いを、状況・表示に出さないための条件（閉じる処理は closeStaleOperationQuestions）。
const operationQuestionLiveCondition = `q.closed_at IS NULL AND o.state = 'approved' AND c.status = 'done'`

// listWaitingOperationQuestions は、オーナーの回答を待っている問い（開いていて未回答）を、問いの番号の昇順に返す（status の表示用）。
func listWaitingOperationQuestions(ctx context.Context, tx *sql.Tx) ([]OperationQuestion, error) {
	return listOperationQuestionsWhere(ctx, tx, operationQuestionLiveCondition+` AND q.answer_option IS NULL`)
}

// listOperationQuestionsOfChallenge は課題の反映の操作に付いた問いを、閉じたものも含めて問いの番号の昇順に返す。
func listOperationQuestionsOfChallenge(ctx context.Context, tx *sql.Tx, challengeID int64) ([]OperationQuestion, error) {
	return listOperationQuestionsWhere(ctx, tx, `o.challenge_id = ?`, challengeID)
}

// listOperationQuestionsOfOperation は反映の操作の問いを、閉じたものも含めて問いの番号の昇順に返す。
func listOperationQuestionsOfOperation(ctx context.Context, tx *sql.Tx, opID int64) ([]OperationQuestion, error) {
	return listOperationQuestionsWhere(ctx, tx, `q.operation_id = ?`, opID)
}

// closeOperationQuestionsTx は反映の操作 opID の開いている問いを理由つきで閉じる（無ければ何もしない）。
func closeOperationQuestionsTx(ctx context.Context, tx *sql.Tx, opID int64, reason string, at time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE operation_question SET closed_at = ?, closed_reason = ? WHERE operation_id = ? AND closed_at IS NULL`,
		formatTimestamp(at), reason, opID)
	return err
}

// closeStaleOperationQuestions は、反映の操作が承認済みでなくなった（承認の取り消し・実行・閉じた）か、課題が完了から戻された・取り下げられた問いを閉じる。
// 反映の段の始めに呼ぶ。閉じる対象が無ければ何も書かない。
func (s *Store) closeStaleOperationQuestions(ctx context.Context, at time.Time) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE operation_question SET closed_at = ?, closed_reason = ?
			WHERE closed_at IS NULL AND operation_id IN (
				SELECT o.id FROM operation o JOIN challenge c ON c.id = o.challenge_id WHERE o.state != 'approved' OR c.status != 'done')`,
			formatTimestamp(at), OperationQuestionClosedApprovalGone)
		return err
	})
	return classifyReadWriteErr(err)
}

// releaseAnswerWait は、課題の反映の依頼（対応する契約の実行が reflect）が、検査の失敗の待ち（選択肢に fix か rerun がある answer の待ち）に
// 居るときに、その待ちを返す。そうでなければ nil。タスクの実行の待ち・land だけの review の待ちは対象にしない。
func releaseAnswerWait(run *releaseRun, rep *ContractRunReport) *ContractRequestedAction {
	if run == nil || !run.corresponds || run.row.Kind != contractRunKindReflect || rep == nil || rep.State != ContractStateWaiting {
		return nil
	}
	ra := rep.RequestedAction
	if ra == nil || ra.Kind != contractRequestedKindAnswer || (!hasOption(ra.Options, OperationQuestionFix) && !hasOption(ra.Options, OperationQuestionRerun)) {
		return nil
	}
	return ra
}

// operationQuestionDraft は待ちから作る問いの中身。
type operationQuestionDraft struct {
	reason  string
	options []OperationQuestionOption
}

// draftOperationQuestion は検査の失敗の待ち ra を、問いの理由と選択肢にする。理由は、フローの待ちの owner_text の状況（何の検査が落ちたか）と、
// 待ちの詳細（落ちた出力の末尾）。選択肢の文は owner_text から取り、無ければ既定の文にする。land・承認は選択肢に入れない。
//
// flowForm が偽（form: cli の接続）で、待ちが「直す」の添え書きを受けない（note_options に fix が無い）なら、文は直す AI に渡らない
// （取り消して上げ直しても、宣言に回答を差し込む口が無い）ので、理由にそのことを書く。
func draftOperationQuestion(ra *ContractRequestedAction, flowForm bool) operationQuestionDraft {
	var parts []string
	if ra.OwnerText != nil {
		if v := strings.TrimSpace(ra.OwnerText.Situation); v != "" {
			parts = append(parts, v)
		}
	}
	if v := strings.TrimSpace(ra.Text); v != "" {
		parts = append(parts, v)
	}
	d := operationQuestionDraft{reason: strings.Join(parts, "\n\n")}
	for _, id := range operationQuestionOptionIDs {
		if !hasOption(ra.Options, id) {
			continue
		}
		o := OperationQuestionOption{ID: id, Label: operationQuestionDefaultLabels[id], AcceptsNote: hasOption(ra.NoteOptions, id)}
		if ra.OwnerText != nil {
			if t, ok := ra.OwnerText.Options[id]; ok {
				if v := strings.TrimSpace(t.Label); v != "" {
					o.Label = v
				}
				o.Effect = strings.TrimSpace(t.Effect)
				switch t.Exhausted {
				case exhaustedFail:
					o.Effect = exhaustedFailEffect
				case exhaustedGate:
					o.Effect = exhaustedGateEffect
				}
			}
		}
		d.options = append(d.options, o)
	}
	if d.reason == "" {
		d.reason = "上げるフローが検査の失敗で止まっています"
	}
	if !flowForm && hasOption(ra.Options, OperationQuestionFix) && !hasOption(ra.NoteOptions, OperationQuestionFix) {
		d.reason += cliNoteNotice + "「直す」に文を添えても受け付けません（文なしで答えてください）。"
	}
	return d
}

// operationWaitKey は待ちの見分け（待ちの文・選択肢・前に答えた回数）。同じ実行の中で別の検査の待ちに替わった・同じ関門に戻った
// ときに、古い問いと回答を流用しないために使う。
func operationWaitKey(ra *ContractRequestedAction) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00", ra.Text, strings.Join(ra.Options, ","))
	keys := make([]string, 0, len(ra.PriorAnswers))
	for k := range ra.PriorAnswers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		_, _ = fmt.Fprintf(h, "%s=%d;", k, ra.PriorAnswers[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// reconcileOperationQuestion は、反映の操作 row の開いている問いが、いまの待ちと合っているかを確かめ、待ちが外から進んでいれば閉じる
// （問いを出した上げる依頼でなくなった・待ちが fix か rerun を持たなくなった・実行が動き出した・終わった）。
func (s *Store) reconcileOperationQuestion(ctx context.Context, row *operationRow, run *releaseRun, rep *ContractRunReport, at time.Time) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		q, err := loadOpenOperationQuestionInTx(ctx, tx, row.ID)
		if err != nil || q == nil {
			return err
		}
		if q.Answer != nil && q.Answer.Option == OperationQuestionAbort {
			return nil // やめる回答は、待ちが進んでいても失わない（judgeRelease が取り消す）
		}
		if ra := releaseAnswerWait(run, rep); ra != nil && run.row.ID == q.ContractRunID && q.waitKey == operationWaitKey(ra) {
			return nil
		}
		if isEndedWaitKey(q.waitKey) && run != nil && run.row.ID == q.ContractRunID && rep != nil && rep.State.Terminal() {
			return nil // 終わった上げる依頼の問いは、依頼が終わりのままの間は開いたまま
		}
		return closeOperationQuestionsTx(ctx, tx, row.ID, OperationQuestionClosedAdvanced, at)
	})
	return classifyReadWriteErr(err)
}

// judgeOperationQuestion は、上げる依頼が検査の失敗の待ち ra に居るときの反映の段の判定（承認は保ち、課題は完了のまま）。
//   - 開いている問いが無ければ、問いを 1 件立てる（同じ待ちを何回回しても 1 件）。
//   - 未回答なら、待つ。
//   - 回答済みで未送信なら、fix・rerun は選択と文を resume で返し（失敗したら回答を残して待ち、次の段で送り直す）、abort は上げる依頼を取り消して承認待ちへ戻す。
//
// スーパーバイザーを先に入れる入口は、問いを立てる前（呼び出し側）に差し込む。この関数は問いを立てて待つ・回答を返すだけを持つ。
func (s *Store) judgeOperationQuestion(ctx context.Context, row *operationRow, opts ReleaseExecOptions, run *releaseRun, ra *ContractRequestedAction, observed string) (releaseJudgment, error) {
	now := opts.Now
	if now == nil {
		now = s.currentTime
	}
	j := releaseJudgment{observedHead: observed, route: run.route()}
	flowForm := !connectorIsCLIForm(opts.Connectors, run.row.ConnectorID)
	draft := draftOperationQuestion(ra, flowForm)
	key := operationWaitKey(ra)
	// 同じ待ちの問いがまだ無いとき、または問いはあるが判断の機会が無いまま（op exec など判断を呼べない経路）立てたもので、いま呼べるときに、
	// スーパーバイザーが先に答える（対処の記録がある問いは、オーナーが答えるまで待つ。呼び直さない）。
	hasQuestion, unconsidered, err := s.openOperationQuestionState(ctx, row.ID, run.row.ID, key)
	if err != nil {
		return releaseJudgment{}, err
	}
	if !hasQuestion || (unconsidered && canRouteToSupervisor(opts.Judgment, opts.Agent) && opts.CycleID != "") {
		handled, svReason, svj, err := s.superviseOperationWait(ctx, row, opts, run, ra, key, draft, j)
		if err != nil {
			return releaseJudgment{}, err
		}
		if handled {
			if hasQuestion {
				// 先に立てていた問いは、スーパーバイザーが答えたので閉じる。
				if err := s.db.Write(ctx, func(tx *sql.Tx) error {
					return closeOperationQuestionsTx(ctx, tx, row.ID, OperationQuestionClosedAdvanced, svNow(s, opts)())
				}); classifyReadWriteErr(err) != nil {
					return releaseJudgment{}, classifyReadWriteErr(err)
				}
			}
			return svj, nil
		}
		if svReason != "" && !hasQuestion {
			draft.reason = svReason + "\n\n" + draft.reason
		}
	}
	q, err := s.ensureOperationQuestion(ctx, row.ID, run.row.ID, key, draft, now())
	if err != nil {
		return releaseJudgment{}, err
	}
	j.result = ExecutionResultWaitingDelegate
	if q.Answer == nil {
		j.detail = "waiting for the owner's answer to the question: " + formatOperationID(row.ID)
		return j, nil
	}
	switch q.Answer.Option {
	case OperationQuestionAbort:
		// 取り消し（承認待ちへ戻す）の結果。対応する上げる依頼は、判定の後の取り消し（cancelsCorrespondingRun）が取り消す。
		j.result = ExecutionResultDelegateEnded
		j.detail = "the owner chose to abort the release at the question " + formatOperationID(row.ID)
		return j, nil
	case OperationQuestionFix, OperationQuestionRerun:
		// form: cli の接続は、取り消して上げ直しても文が届かないので、この道に入れない（文つきの「直す」は、回答を記録する前に断る。
		// 断る前に記録された回答は、これまでどおり選択だけを返し、届かなかった文を残す）。
		if flowForm && strings.TrimSpace(q.Answer.Text) != "" && q.Answer.Option == OperationQuestionFix && !hasOption(ra.NoteOptions, OperationQuestionFix) {
			// 「直す」が添え書きを受けない（受けると確かめられない）待ちに文が付いている（文を受け取らない「やり直す」の文は、これまでどおり送って、届かなかったことを残す）。
			// 文を捨てて再開しない。その依頼を取り消し、文を owner_note に入れて、同じ道で上げ直す。
			if note := s.cancelReleaseRunNote(ctx, opts, run, nil); note != "" {
				j.detail = "could not cancel the contract run to restart it with the owner's text (the answer is kept and tried again at the next stage): " + note
				return j, nil
			}
			return s.restartReflectAfterAnswer(ctx, row, opts, run, observed)
		}
		rep, why, err := s.releaseContractCommand(ctx, opts, run, "resume",
			contractFill{Answer: contractAnswer{Choice: q.Answer.Option, Note: q.Answer.Text, AnsweredBy: contractAnsweredByOwner}}, true)
		if err != nil {
			return releaseJudgment{}, err
		}
		switch {
		case why != "":
			j.detail = "could not return the owner's answer (it is kept and sent again at the next stage): " + why
			return j, nil
		case rep.Result != RunResultSucceeded:
			j.detail = fmt.Sprintf("could not return the owner's answer (it is kept and sent again at the next stage): %s: %s", rep.Result, rep.Error)
			return j, nil
		}
		if rep.State == ContractStateWaiting && rep.RequestedAction != nil && operationWaitKey(rep.RequestedAction) == key {
			// フローが再開を受け付けず、同じ待ちに残った。回答は残し、次の段が送り直す。
			j.detail = "the contract run did not accept the owner's answer and is still at the same wait (it is kept and sent again at the next stage)"
			return j, nil
		}
		undelivered := q.Answer.Text != "" && rep.NoteDelivered != nil && !*rep.NoteDelivered
		if err := s.db.Write(ctx, func(tx *sql.Tx) error {
			at := formatTimestamp(now())
			_, err := tx.ExecContext(ctx, `UPDATE operation_question SET handed_at = ?, closed_at = ?, closed_reason = ?, note_undelivered = ? WHERE id = ? AND closed_at IS NULL`,
				at, at, OperationQuestionClosedHanded, boolToInt(undelivered), q.ID)
			return err
		}); classifyReadWriteErr(err) != nil {
			return releaseJudgment{}, classifyReadWriteErr(err)
		}
		j.detail = "returned the owner's answer " + q.Answer.Option + " to the contract run"
		return j, nil
	}
	return releaseJudgment{}, fmt.Errorf("core: operation question %d has an unknown answer %q", q.ID, q.Answer.Option)
}

// operationWaitLogKey は、対処の記録の作業ログ（supervise）の after に、判断した待ちの見分けを残すキー。
const operationWaitLogKey = "operation_wait"

// operationWaitToken は、反映の操作 opID の、上げる依頼 contractRunID の待ち key を 1 つに決める印。
func operationWaitToken(opID, contractRunID int64, key string) string {
	return fmt.Sprintf("%d:%d:%s", opID, contractRunID, key)
}

// openOperationQuestionState は、反映の操作 opID に、上げる依頼 contractRunID の待ち key の開いている問いがあるか（exists）と、
// それが未回答で、この待ちをスーパーバイザーがまだ判断していないか（unconsidered）を返す（読み取りだけ）。
// 判断したかは、この待ちの印を持つ対処の記録の作業ログがあるかで見る（時刻の前後には頼らない。前の別の待ちの記録は印が違う）。
func (s *Store) openOperationQuestionState(ctx context.Context, opID, contractRunID int64, key string) (exists, unconsidered bool, err error) {
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		var answered sql.NullString
		e := tx.QueryRowContext(ctx, `SELECT answer_option FROM operation_question WHERE operation_id = ? AND closed_at IS NULL AND contract_run_id = ? AND wait_key = ?`,
			opID, contractRunID, key).Scan(&answered)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		exists = true
		if answered.Valid {
			return nil
		}
		frag, e := json.Marshal(operationWaitToken(opID, contractRunID, key))
		if e != nil {
			return e
		}
		var n int
		if e := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM activity WHERE action = ? AND instr(after, ?) > 0`,
			ActivityActionSupervise, `"`+operationWaitLogKey+`":`+string(frag)).Scan(&n); e != nil {
			return e
		}
		unconsidered = n == 0
		return nil
	})
	return exists, unconsidered, classifyReadWriteErr(err)
}

func svNow(s *Store, opts ReleaseExecOptions) func() time.Time {
	if opts.Now != nil {
		return opts.Now
	}
	return s.currentTime
}

// OperationAnswerPreview は答える前に示す要約の材料。
type OperationAnswerPreview struct {
	OperationID    string
	ChallengeID    string
	ChallengeTitle string
	Reason         string
	Option         OperationQuestionOption
	// QuestionID は要約を示した問いの番号。回答の記録で照合する。
	QuestionID int64
}

// OperationAnswerRequest は ExecuteOperationAnswer の入力。
type OperationAnswerRequest struct {
	// OperationID は反映の操作の ID（OP-<n>）、Option は選択肢の識別、Text は添える文（空でもよい）。
	OperationID string
	Option      string
	Text        string
	// QuestionID が 0 でなければ、本人確認で示した問いの番号。いまの未回答の問いと違えば ErrConflict。
	QuestionID int64
}

// OperationAnswerResult は ExecuteOperationAnswer の結果。
type OperationAnswerResult struct {
	Question OperationQuestion
	// Release は記録の直後に回した反映の段の結果（回せなかったときは nil）。
	Release *ReleaseExecResult
	// DeliveryError は、回答は記録したが、上げる依頼への送り（反映の段）が失敗したときの理由（回答は残り、次の段が送り直す）。
	DeliveryError string
}

// loadAnswerableQuestion は反映の操作 opID の、答えられる問い（開いていて未回答）を返す。
func loadAnswerableQuestion(ctx context.Context, tx *sql.Tx, opID int64, opRaw string) (*OperationQuestion, error) {
	row, err := loadOperationRow(ctx, tx, opID)
	if err != nil {
		return nil, err
	}
	q, err := loadOpenOperationQuestionInTx(ctx, tx, opID)
	if err != nil {
		return nil, err
	}
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM challenge WHERE id = ?`, row.ChallengeID).Scan(&status); err != nil {
		return nil, err
	}
	switch {
	case row.Kind != string(OperationKindRelease) || row.State != OperationStateApproved || status != string(StatusDone) || q == nil:
		return nil, fmt.Errorf("%w: %s has no question waiting for an answer", ErrNotFound, opRaw)
	case q.Answer != nil:
		return nil, fmt.Errorf("%w: the question of %s is already answered (%s)", ErrValidation, opRaw, q.Answer.Option)
	}
	return q, nil
}

func findQuestionOption(q *OperationQuestion, option string) (OperationQuestionOption, bool) {
	for _, o := range q.Options {
		if o.ID == option {
			return o, true
		}
	}
	return OperationQuestionOption{}, false
}

// PrepareOperationAnswer は、操作 operationID（OP-<n>）の問いへ option で答えるときの要約の材料を返す（何も書かない）。
// 形式の不正な ID・問いの無い操作・2 回目の回答は ErrNotFound か ErrValidation、知らない選択肢は ErrValidation。
func (s *Store) PrepareOperationAnswer(ctx context.Context, operationID, option string) (*OperationAnswerPreview, error) {
	opID, ok := parseOperationID(operationID)
	if !ok {
		return nil, ErrNotFound
	}
	var out *OperationAnswerPreview
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		q, err := loadAnswerableQuestion(ctx, tx, opID, operationID)
		if err != nil {
			return err
		}
		o, ok := findQuestionOption(q, option)
		if !ok {
			return fmt.Errorf("%w: %q is not an option of the question of %s", ErrValidation, option, operationID)
		}
		out = &OperationAnswerPreview{OperationID: q.OperationID, ChallengeID: q.ChallengeID, ChallengeTitle: q.ChallengeTitle, Reason: q.Reason, Option: o, QuestionID: q.ID}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// ExecuteOperationAnswer は操作の問いへの回答を記録し、記録の直後に反映の段を 1 回回して上げる依頼へ送る。回答は画面と `flywheel answer` からだけ
// 記録する: 本人確認（att）の経路が CLI か UI でなければ（スーパーバイザー・判断点の応答・対話の印は）断る。
// 回答は land・承認にならない（選択肢は問いが持つ fix・rerun・abort だけ）。送りに失敗しても記録は失わない（DeliveryError に理由を返し、次の段が送り直す）。
func (s *Store) ExecuteOperationAnswer(ctx context.Context, req OperationAnswerRequest, att Attestation, opts ReleaseExecOptions) (*OperationAnswerResult, error) {
	qid, err := s.recordOperationAnswer(ctx, req, att, opts.Connectors)
	if err != nil {
		return nil, err
	}
	return s.deliverOperationAnswer(ctx, req.OperationID, qid, opts)
}

// RecordOperationAnswer は操作の問いへの回答を記録するだけで、反映の段は回さない（画面の口が使う。上げる依頼への送りは、
// 回答の後に起動する反映の段〔op exec〕が行う）。判定と記録は ExecuteOperationAnswer と同じ（本人確認の経路が CLI か UI でなければ断る・
// 知らない選択肢・答え済み・必須の文が空は ErrValidation、問いの番号の食い違いは ErrConflict）。conn は cli の接続の判定に使う（nil 可）。
func (s *Store) RecordOperationAnswer(ctx context.Context, req OperationAnswerRequest, att Attestation, conn *ConnectorsDeclaration) (*OperationAnswerResult, error) {
	qid, err := s.recordOperationAnswer(ctx, req, att, conn)
	if err != nil {
		return nil, err
	}
	out := &OperationAnswerResult{}
	if err := s.readOperationAnswerResult(ctx, qid, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) recordOperationAnswer(ctx context.Context, req OperationAnswerRequest, att Attestation, conn *ConnectorsDeclaration) (int64, error) {
	if att.Channel() != ChannelCLI && att.Channel() != ChannelUI {
		return 0, ErrVerificationRejected
	}
	opID, ok := parseOperationID(req.OperationID)
	if !ok {
		return 0, ErrNotFound
	}
	var qid int64
	err := s.mutateAs(ctx, att.Actor(), att.Channel(), att.Verification(), func(tx *sql.Tx, rec *activityRecorder) error {
		q, err := loadAnswerableQuestion(ctx, tx, opID, req.OperationID)
		if err != nil {
			return err
		}
		if req.QuestionID != 0 && req.QuestionID != q.ID {
			return ErrConflict
		}
		o, ok := findQuestionOption(q, req.Option)
		if !ok {
			return fmt.Errorf("%w: %q is not an option of the question of %s", ErrValidation, req.Option, req.OperationID)
		}
		if o.ID == OperationQuestionFix && strings.TrimSpace(req.Text) != "" && !o.AcceptsNote {
			// 文を受けない待ちへの文つきの「直す」。flow の接続は、取り消して文つきで上げ直す。cli の接続は、取り消して上げ直しても文が届かないので、
			// 何も記録せずに理由を返して断る。
			var connID string
			if err := tx.QueryRowContext(ctx, `SELECT connector_id FROM contract_run WHERE id = ?`, q.ContractRunID).Scan(&connID); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if connectorIsCLIForm(conn, connID) {
				return fmt.Errorf("%w: the connector of %s is form: cli, so the answer text would not reach the AI that fixes the problem (nothing was recorded); answer %q without text, or answer in a way that needs no text", ErrValidation, req.OperationID, req.Option)
			}
		}
		if o.ID == OperationQuestionRetry && strings.TrimSpace(req.Text) == "" {
			return fmt.Errorf("%w: %q of %s needs the answer text (--answer): it is passed to the AI that fixes the problem", ErrValidation, req.Option, req.OperationID)
		}
		sess, quote := att.relayColumns()
		res, err := tx.ExecContext(ctx, `UPDATE operation_question SET answer_option = ?, answer_text = ?, answered_at = ?, answered_by = ?, answered_channel = ?,
				answered_verification = ?, relay_session = ?, relay_quote = ? WHERE id = ? AND answer_option IS NULL AND closed_at IS NULL`,
			req.Option, req.Text, formatTimestamp(rec.at), att.Actor(), string(att.Channel()), string(att.Verification()), sess, quote, q.ID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("%w: the question of %s is already answered", ErrValidation, req.OperationID)
		}
		qid = q.ID
		after := map[string]any{"operation_id": q.OperationID, "option": req.Option, "text": req.Text}
		att.addRelayTo(after)
		return rec.record("operation_question", q.ID, "operation_question_answer", nil, after)
	})
	if err = classifyReadWriteErr(err); err != nil {
		return 0, err
	}
	return qid, nil
}

// deliverOperationAnswer は記録の直後に反映の段を 1 回回して上げる依頼へ送り、問いを読み直して返す。
func (s *Store) deliverOperationAnswer(ctx context.Context, operationID string, qid int64, opts ReleaseExecOptions) (*OperationAnswerResult, error) {
	out := &OperationAnswerResult{}
	rel, relErr := s.ExecuteReleases(ctx, []string{operationID}, opts)
	out.Release = rel
	if relErr != nil {
		out.DeliveryError = relErr.Error()
	}
	if err := s.readOperationAnswerResult(ctx, qid, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) readOperationAnswerResult(ctx context.Context, qid int64, out *OperationAnswerResult) error {
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		q, err := scanOperationQuestion(tx.QueryRowContext(ctx, `SELECT `+operationQuestionColumns+operationQuestionFrom+` WHERE q.id = ?`, qid))
		if err != nil {
			return err
		}
		out.Question = *q
		return nil
	})
	return classifyReadWriteErr(err)
}

// OperationFixAnswer は「直す」と答えた記録 1 件（後のタスクが、直しのコミットを AI の確かめに回す条件に使う）。
type OperationFixAnswer struct {
	QuestionID  int64
	OperationID string
	// ContractRunID は問いを出した上げる依頼の契約の実行の内部の番号。
	ContractRunID int64
	AnsweredAt    time.Time
	// SupervisorActionID は、スーパーバイザーが答えた記録（対処の記録の ID。結果が executed のもの）のとき、その ID。オーナーの回答は 0。
	// このとき QuestionID・ContractRunID は 0。
	SupervisorActionID int64
	// Failure は答えた待ちの、落ちた検査の状況（問いの理由。スーパーバイザーの答えは、答えた待ちの文）。Text は答えに添えた文（無ければ空）。
	// どちらも外から来た文（検査の出力・人や AI が書いた文）で、そのまま渡さず、出どころを付けた区画に入れる。
	Failure, Text string
}

// OperationFixAnswers は反映の操作の、「直す」と答えた記録を古い順に返す（回答を送ったか・問いを閉じたかによらない。上げ直して実行が替わっても、
// 同じ操作の記録は残る）。オーナーの回答（操作の問い）と、スーパーバイザーの答え（対処の記録で、反映の操作の ID が付いて結果が executed のもの。
// 上げる依頼へ返せたもの）を、同じ引き方で返す。操作の承認の時刻より後かどうかは、呼び出し側が AnsweredAt で見る。
func (s *Store) OperationFixAnswers(ctx context.Context, operationID string) ([]OperationFixAnswer, error) {
	opID, ok := parseOperationID(operationID)
	if !ok {
		return nil, ErrNotFound
	}
	var out []OperationFixAnswer
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		qs, err := listOperationQuestionsOfOperation(ctx, tx, opID)
		if err != nil {
			return err
		}
		for _, q := range qs {
			if q.Answer != nil && q.Answer.Option == OperationQuestionFix {
				out = append(out, OperationFixAnswer{QuestionID: q.ID, OperationID: q.OperationID, ContractRunID: q.ContractRunID, AnsweredAt: q.Answer.AnsweredAt,
					Failure: q.Reason, Text: q.Answer.Text})
			}
		}
		actions, err := querySupervisorActions(ctx, tx, `WHERE operation_id = ? AND hand = ? AND result = ?`, opID, string(HandAnswer), string(ActionExecuted))
		if err != nil {
			return err
		}
		for _, a := range actions {
			if len(a.Questions) == 1 && a.Questions[0].Answer == OperationQuestionFix {
				out = append(out, OperationFixAnswer{OperationID: operationID, AnsweredAt: a.CreatedAt, SupervisorActionID: a.ID,
					Failure: a.Questions[0].Question, Text: a.Note})
			}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].AnsweredAt.Before(out[j].AnsweredAt) })
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// hasAbortedOperationQuestion は、反映の操作 opID に、「やめる」と答えて、まだ閉じていない問いがあるか。
func (s *Store) hasAbortedOperationQuestion(ctx context.Context, opID int64) (bool, error) {
	var n int
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM operation_question WHERE operation_id = ? AND closed_at IS NULL AND answer_option = ?`,
			opID, OperationQuestionAbort).Scan(&n)
	})
	return n > 0, classifyReadWriteErr(err)
}

// ensureOperationQuestion は反映の操作 opID の、契約の実行 runID・待ちの見分け key の開いている問いを返す。無ければ draft から 1 件立てる
// （同じ待ちを何回回しても 1 件）。別の実行・別の待ちの開いている問いは、advanced で閉じてから立てる。
func (s *Store) ensureOperationQuestion(ctx context.Context, opID, runID int64, key string, draft operationQuestionDraft, at time.Time) (*OperationQuestion, error) {
	var q *OperationQuestion
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		if q, err = loadOpenOperationQuestionInTx(ctx, tx, opID); err != nil {
			return err
		}
		if q != nil && (q.ContractRunID != runID || q.waitKey != key) {
			if err := closeOperationQuestionsTx(ctx, tx, opID, OperationQuestionClosedAdvanced, at); err != nil {
				return err
			}
			q = nil
		}
		if q != nil {
			return nil
		}
		raw, err := json.Marshal(draft.options)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO operation_question (operation_id, contract_run_id, reason, options, raised_at, wait_key) VALUES (?, ?, ?, ?, ?, ?)`,
			opID, runID, draft.reason, string(raw), formatTimestamp(at), key); err != nil {
			return err
		}
		q, err = loadOpenOperationQuestionInTx(ctx, tx, opID)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return q, nil
}
