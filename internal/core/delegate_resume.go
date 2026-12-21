package core

// このファイルは委譲の起動の形（新しいセッションか `--resume` か）の決定と、連続失敗の
// 上限（親要件チケット #98 §保留と再開・§失敗・差し戻しの上限。決定 M3P16・M3P17・M3P30・
// M3P38・M3P39・M3P40）を持つ。
//
// 起動の形は、課題の委譲の run の履歴と最後の保留だけから決める（run に起動の形の列を
// 足さない）:
//
//   - 最後の保留が最後の委譲の run より後に作られ、回答済みなら、保留の原因の run の
//     セッションへ回答を渡して再開する（原因の run が無い保留は新しいセッション）
//   - そうでなければ、最後の委譲の run の結果で決める（errored 等は同じセッションを
//     中断の文面で再開、launch_failed は失敗した起動と同じ形で起動し直す）
//
// 連続失敗は、同じ計画の版の、最後の回答済みの保留より後の委譲の run だけを数える。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// NotStartedFailureLimit は、連続失敗の上限に達したため委譲を起動せず、課題を対応待ちに
// したことを表す。`cycle` の not_started の閉集合（NotStartedReasonValues）に含まれる。
const NotStartedFailureLimit NotStartedReason = "failure_limit"

// NotStartedReworkLimit は、差し戻しの上限に達したため委譲を起動せず、課題を対応待ちに
// したことを表す（M3P17・M3P39）。`cycle` の not_started の閉集合（NotStartedReasonValues）に含まれる。
const NotStartedReworkLimit NotStartedReason = "rework_limit"

// ResumeKind は `--resume` で渡す固定の文面の種類。
type ResumeKind string

const (
	// ResumeKindAnswer は保留への回答を渡す再開。
	ResumeKindAnswer ResumeKind = "answer"
	// ResumeKindInterrupted は中断の事実と状態の報告を求める再開。
	ResumeKindInterrupted ResumeKind = "interrupted"
	// ResumeKindBudget は、実装枠の上限へ到達して止まった run を、`flywheel budget` で枠を増やした
	// 後に続けさせる再開（上限到達で中断した事実と、続行を求める）。
	ResumeKindBudget ResumeKind = "budget"
	// ResumeKindRework は、J5 が達成条件を満たさないと判定して進行中に戻した課題の、直前の委譲の
	// セッションへの再開（J5 の差し戻しの指摘を渡す）。
	ResumeKindRework ResumeKind = "rework"
)

// resumePlan は `--resume` で起動するときの宛先と入力。
type resumePlan struct {
	Kind ResumeKind
	// Target は再開するセッションを持つ run（launch_failed でない run）。
	Target runRow
	// Answer は Kind が answer のときの人間の回答。Question はその保留の問い。
	Answer   string
	Question string
	// Branch は子の最後の報告（無ければ照合）のブランチ名。無ければ ""。
	Branch string
	// Feedback は Kind が rework のときの J5 の差し戻しの指摘。
	Feedback string
}

// failureLimitHit は連続失敗の上限の検出。
type failureLimitHit struct {
	Count int
	Limit int
	// Last は最後に数えた失敗の run（保留の原因の run になる）。
	Last runRow
}

// reworkLimitHit は差し戻しの上限の検出。
type reworkLimitHit struct {
	Count int
	Limit int
	// Last は最後に数えた J5 の run（保留の原因の run になる）。
	Last runRow
}

// holdRef は保留の起動の形の決定に使う列（hold.run_id を含む）。
type holdRef struct {
	ID         int64
	Question   string
	RunID      *int64
	Answer     *string
	AnsweredAt *time.Time
	RaisedAt   time.Time
	// TaskID は保留が結び付くタスクの表示形（"T-<n>"。nil が NULL＝課題の単位の保留と過去の行）。
	TaskID *string
	// SupervisorAnswered は、回答がスーパーバイザーの手で閉じたもの（オーナーの回答ではない）。差し戻しの数え直しの境にしない。
	SupervisorAnswered bool
	// RetriedFailureLimit は、委譲の連続失敗の上限（止まり方 delegate_stopped で、原因の run が委譲の run）の保留を、スーパーバイザーの retry が閉じたか。
	// 真なら、その後の連続失敗の数えは上限 − 1 から始まる（次の 1 回の失敗で、同じ上限の保留になる）。
	RetriedFailureLimit bool
}

// sendBackRef は、スーパーバイザーの手 send_back の、結果が executed の対処の記録 1 件（差し戻しの回数に数える）。
type sendBackRef struct {
	// TaskID は対処したタスクの表示形（"T-<n>"。タスクを指さない記録は nil）。
	TaskID *string
	At     time.Time
}

// retriedFailureLimitSQL は hold の行について、連続失敗の上限の保留を、スーパーバイザーの retry（結果 executed）が閉じたかを返す SQL の式。
// stopKind は保留の止まり方。
//
// 行ごとに主キーで引く（IN の副問い合わせは、run・supervisor_action の表を端から端まで読むので使わない）。
const retriedFailureLimitSQL = `COALESCE(stop_kind = ? AND EXISTS (SELECT 1 FROM run WHERE run.id = hold.run_id AND run.kind = 'delegate') AND EXISTS
	(SELECT 1 FROM supervisor_action sa WHERE sa.id = hold.supervisor_action_id AND sa.hand = 'retry' AND sa.result = 'executed'), 0)`

// launchHistory は課題の委譲の run（id 昇順。全部の計画の版）と保留（id 昇順）。
type launchHistory struct {
	Runs  []runRow
	Holds []holdRef
	// Verifications は課題の J5 の run（id 昇順。全部の計画の版）。
	Verifications []runRow
	// AnswerRuns は課題の、子の問いへの答えの元になる run（J4 と、子の問いに答えたスーパーバイザーの run。id 昇順。全部の計画の版）。
	AnswerRuns []runRow
	// SendBacks は、スーパーバイザーの send_back の、結果が executed の対処の記録（古い順）。
	SendBacks []sendBackRef
	// foreign は、窓の読みで履歴に載せなかった、別のタスクの run の ID（保留の原因の run の判定用。forTask が使う）。
	foreign map[int64]bool
}

// forTask は履歴を、タスク taskID（"T-<n>"）の単位に絞った写しを返す。あるタスクの失敗・差し戻し・保留が、
// 同じ課題の別のタスクの連続失敗・差し戻しの数や再開の対象に入らないようにする。
// タスクに結び付かない run（task_id が NULL。課題の単位の実行と、タスクの列を持たない過去の行）は、どのタスクの履歴にも残す
// （タスクが 1 個の課題の動きを変えない）。保留は、保留自身のタスクが別のものなら外し、タスクの列が無ければ原因の run が別のタスクのものなら外す（どちらも無い保留は課題の単位なので残す）。
func (h *launchHistory) forTask(taskID string) *launchHistory {
	mine := func(r runRow) bool { return r.TaskID == nil || *r.TaskID == taskID }
	out := &launchHistory{}
	other := map[int64]bool{} // 別のタスクの run の ID（保留の原因の判定用）
	for id := range h.foreign {
		other[id] = true
	}
	for _, rs := range [][]runRow{h.Runs, h.Verifications, h.AnswerRuns} {
		for _, r := range rs {
			if !mine(r) {
				other[runIntID(r)] = true
			}
		}
	}
	filter := func(rs []runRow) []runRow {
		var o []runRow
		for _, r := range rs {
			if mine(r) {
				o = append(o, r)
			}
		}
		return o
	}
	out.Runs, out.Verifications, out.AnswerRuns = filter(h.Runs), filter(h.Verifications), filter(h.AnswerRuns)
	for _, sb := range h.SendBacks {
		if sb.TaskID == nil || *sb.TaskID == taskID {
			out.SendBacks = append(out.SendBacks, sb)
		}
	}
	for _, hd := range h.Holds {
		if hd.TaskID != nil {
			if *hd.TaskID != taskID {
				continue
			}
		} else if hd.RunID != nil && other[*hd.RunID] {
			continue // タスクの列を持たない保留は、原因の run のタスクで推し量る
		}
		out.Holds = append(out.Holds, hd)
	}
	return out
}

// historyReads は loadLaunchHistoryWith の、実行の出力・誤りの全文を読む範囲。nil なら全部読む（委譲の起動の側）。
// 状況・一覧・needs-human・数えの側は、出力を読まずに済む形を選ぶ（読む必要がある分だけを下で足す）。
type historyReads struct {
	// planVersion は、起動の形の判定が J5 の出力を読む計画の版。J5 の run は、この版で結果が succeeded のものだけ出力を読む
	// （decideRework が検査を通った出力だけを見るため）。回答の元になる run も、結果が succeeded のものだけ出力を読む（j4AnswerPlan が同じ）。
	// 委譲の run の出力・誤りは、判定が見ないので読まない。
	planVersion int64
	// noOutputs が真なら、J5・回答の元の run も出力を読まない（履歴の run の結果・時刻・ID だけを見る呼び出し用）。
	noOutputs bool
	// taskID が 0 でなければ（かつ planVersion も付いていれば）、そのタスク・その計画の版の履歴だけを、新しい方から必要な分だけ読む
	// （loadLaunchHistoryWindow）。呼び出し側は、後で forTask で同じタスクに絞る。
	taskID int64
	// window が真なら、taskID が 0 でも窓の読みにする（タスクの行を持たない過去の課題の単位の読み。task_id が NULL の行だけが対象）。
	window bool
	// reworkLimit が 0 でなければ、J5 の窓は、差し戻しの数えがこの上限に達した所で読むのをやめうる（loadJ5Window）。
	reworkLimit int
}

// launchHistoryChunk は、起動の履歴の窓が一度に読む委譲の run の件数。
const launchHistoryChunk = 4

// lightRunSelectColumns は runSelectColumns の output・error を NULL に置き換えたもの（列を選ばない）。
var lightRunSelectColumns = strings.Replace(runSelectColumns, "output, error,", "NULL, NULL,", 1)

// loadRunByIDLight は loadRunByID の、output・error の列を選ばない版（Output・Error は空になる）。無ければ (nil, nil)。
func loadRunByIDLight(ctx context.Context, tx *sql.Tx, id int64) (*runRow, error) {
	r, err := scanRunRow(tx.QueryRowContext(ctx, lightRunSelectColumns+" WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

// loadRunForHistory は reads に従って run を読む。出力を要る run（want が真）だけ、列を選んで読み直す。
func loadRunForHistory(ctx context.Context, tx *sql.Tx, id int64, reads *historyReads, want func(*runRow) bool) (*runRow, error) {
	if reads == nil {
		return loadRunByID(ctx, tx, id)
	}
	r, err := loadRunByIDLight(ctx, tx, id)
	if err != nil || r == nil || reads.noOutputs || want == nil || !want(r) {
		return r, err
	}
	return loadRunByID(ctx, tx, id)
}

func loadLaunchHistory(ctx context.Context, tx *sql.Tx, challengeID int64) (*launchHistory, error) {
	return loadLaunchHistoryWith(ctx, tx, challengeID, nil)
}

func loadLaunchHistoryWith(ctx context.Context, tx *sql.Tx, challengeID int64, reads *historyReads) (*launchHistory, error) {
	if reads != nil && (reads.taskID > 0 || reads.window) && reads.planVersion > 0 && !reads.noOutputs {
		return loadLaunchHistoryWindow(ctx, tx, challengeID, reads)
	}
	h := &launchHistory{}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM run WHERE challenge_id = ? AND kind = 'delegate' ORDER BY id ASC`, challengeID)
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
	_ = rows.Close()
	for _, id := range ids {
		r, err := loadRunForHistory(ctx, tx, id, reads, nil) // 委譲の run の出力・誤りは、起動の形の判定が見ない
		if err != nil {
			return nil, err
		}
		if r != nil {
			h.Runs = append(h.Runs, *r)
		}
	}

	jrows, err := tx.QueryContext(ctx, `SELECT id FROM run WHERE challenge_id = ? AND kind = 'judgment' AND judgment = 'J5' ORDER BY id ASC`, challengeID)
	if err != nil {
		return nil, err
	}
	var jids []int64
	for jrows.Next() {
		var id int64
		if err := jrows.Scan(&id); err != nil {
			_ = jrows.Close()
			return nil, err
		}
		jids = append(jids, id)
	}
	if err := jrows.Err(); err != nil {
		_ = jrows.Close()
		return nil, err
	}
	_ = jrows.Close()
	for _, id := range jids {
		var wantJ5 func(*runRow) bool
		if reads != nil {
			wantJ5 = func(r *runRow) bool {
				return r.Result == RunResultSucceeded && r.PlanVersion != nil && *r.PlanVersion == reads.planVersion
			}
		}
		r, err := loadRunForHistory(ctx, tx, id, reads, wantJ5)
		if err != nil {
			return nil, err
		}
		if r != nil {
			h.Verifications = append(h.Verifications, *r)
		}
	}

	// 答えを渡す再開の元になる run は、J4 の run（過去）と、スーパーバイザー（SV）の run（子の問いに答えたもの）。
	j4ids, err := judgmentRunIDs(ctx, tx, challengeID, "J4")
	if err != nil {
		return nil, err
	}
	svids, err := answeredSVRunIDs(ctx, tx, challengeID)
	if err != nil {
		return nil, err
	}
	j4ids = append(j4ids, svids...)
	sort.Slice(j4ids, func(i, k int) bool { return j4ids[i] < j4ids[k] })
	for _, id := range j4ids {
		r, err := loadRunForHistory(ctx, tx, id, reads, func(r *runRow) bool { return r.Result == RunResultSucceeded })
		if err != nil {
			return nil, err
		}
		if r != nil {
			h.AnswerRuns = append(h.AnswerRuns, *r)
		}
	}

	if h.SendBacks, err = loadSendBackRefs(ctx, tx, challengeID); err != nil {
		return nil, err
	}

	h.Holds, err = loadHoldRefs(ctx, tx, challengeID)
	return h, err
}

// loadHoldRefs は課題の保留（id 昇順）を読む。
func loadHoldRefs(ctx context.Context, tx *sql.Tx, challengeID int64) ([]holdRef, error) {
	var holds []holdRef
	hrows, err := tx.QueryContext(ctx,
		`SELECT id, question, run_id, answer, answered_at, raised_at, task_id, answered_by, answered_channel, answered_verification, `+retriedFailureLimitSQL+` FROM hold WHERE challenge_id = ? ORDER BY id ASC`,
		string(StopKindDelegateStopped), challengeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = hrows.Close() }()
	for hrows.Next() {
		var (
			ref                    holdRef
			runID                  sql.NullInt64
			answer, answeredAtText sql.NullString
			raisedAtText           string
			holdTask               sql.NullInt64
			by, channel, verif     sql.NullString
		)
		if err := hrows.Scan(&ref.ID, &ref.Question, &runID, &answer, &answeredAtText, &raisedAtText, &holdTask, &by, &channel, &verif, &ref.RetriedFailureLimit); err != nil {
			return nil, err
		}
		ref.SupervisorAnswered = answer.Valid && isSupervisorAnswerColumns(by.String, channel.String, verif.String)
		if holdTask.Valid {
			v := formatTaskID(holdTask.Int64)
			ref.TaskID = &v
		}
		if runID.Valid {
			v := runID.Int64
			ref.RunID = &v
		}
		if answer.Valid {
			v := answer.String
			ref.Answer = &v
		}
		if answeredAtText.Valid {
			t, err := parseTimestamp(answeredAtText.String)
			if err != nil {
				return nil, err
			}
			ref.AnsweredAt = &t
		}
		if ref.RaisedAt, err = parseTimestamp(raisedAtText); err != nil {
			return nil, err
		}
		holds = append(holds, ref)
	}
	return holds, hrows.Err()
}

// loadSendBackRefs は課題の、結果が executed の send_back の対処の記録を古い順に返す。
func loadSendBackRefs(ctx context.Context, tx *sql.Tx, challengeID int64) ([]sendBackRef, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT task_id, created_at FROM supervisor_action WHERE challenge_id = ? AND hand = ? AND result = ? ORDER BY id ASC`,
		challengeID, string(HandSendBack), string(ActionExecuted))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []sendBackRef
	for rows.Next() {
		var task sql.NullInt64
		var at string
		if err := rows.Scan(&task, &at); err != nil {
			return nil, err
		}
		ref := sendBackRef{}
		if task.Valid {
			v := formatTaskID(task.Int64)
			ref.TaskID = &v
		}
		if ref.At, err = parseTimestamp(at); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// judgmentRunIDs は課題の判断点 judgment の run の ID を昇順で返す。
func judgmentRunIDs(ctx context.Context, tx *sql.Tx, challengeID int64, judgment string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM run WHERE challenge_id = ? AND kind = 'judgment' AND judgment = ? ORDER BY id ASC`, challengeID, judgment)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// j4AnswerPlan は、委譲の run target の問いに J4 が全問答えた run（target より後で before より前。before が 0 なら上限なし）
// のうち最後のものを、回答を渡す再開にして返す。無ければ nil。
func (h *launchHistory) j4AnswerPlan(target runRow, before int64) *resumePlan {
	var found *runRow
	for i := range h.AnswerRuns {
		r := h.AnswerRuns[i]
		id := runIntID(r)
		if id <= runIntID(target) || (before > 0 && id >= before) || r.Result != RunResultSucceeded {
			continue
		}
		if _, ok := j4StoredAllAnswered(r.Output); ok {
			found = &h.AnswerRuns[i]
		}
	}
	if found == nil {
		return nil
	}
	ds, _ := j4StoredAllAnswered(found.Output)
	plan := &resumePlan{Kind: ResumeKindAnswer, Target: target, Answer: formatJ4Answers(ds)}
	if qs := j4StoredQuestions(target.Output); len(qs) > 0 {
		plan.Question = formatQuestionsHold(&DelegationReport{Questions: qs})
	}
	return plan
}

func runIntID(r runRow) int64 {
	n, _ := parseRunID(r.ID)
	return n
}

// isCountedFailure は連続失敗に数える結果か（launch_failed を含む。budget_exhausted は
// 実装枠の規則〈予算ガード〉が扱い、ここでは数えない）。
func isCountedFailure(r RunResult) bool {
	switch r {
	case RunResultErrored, RunResultMalformed, RunResultInvalidOutput, RunResultTimedOut,
		RunResultInterrupted, RunResultLaunchFailed:
		return true
	}
	return false
}

// holdIsAfterRun は保留 h が委譲の run r より後に作られたか。原因の run が分かる保留は
// run の ID の順（単調増加）で、無い保留（人間の hold）は作られた時刻で比べる。
func holdIsAfterRun(h holdRef, r runRow) bool {
	if h.RunID != nil {
		return runIntID(r) <= *h.RunID
	}
	return !h.RaisedAt.Before(r.StartedAt)
}

// effectiveResumeTarget は run からセッションを引き継げる run を返す。launch_failed の run は
// セッションを使っていない（または元の宛先を再開しようとして失敗した）ため、その再開元をたどる。
// 新しいセッションの起動の失敗しか無ければ nil。
func (h *launchHistory) effectiveResumeTarget(r runRow) *runRow {
	for depth := 0; depth < len(h.Runs)+1; depth++ {
		if r.Result != RunResultLaunchFailed {
			if r.SessionID == "" {
				return nil
			}
			return &r
		}
		if r.ResumedFromRunID == nil {
			return nil
		}
		next := h.runByDisplayID(*r.ResumedFromRunID)
		if next == nil {
			return nil
		}
		r = *next
	}
	return nil
}

func (h *launchHistory) runByDisplayID(id string) *runRow {
	for i := range h.Runs {
		if h.Runs[i].ID == id {
			r := h.Runs[i]
			return &r
		}
	}
	return nil
}

// decideLaunch は課題の次の委譲の起動の形と、連続失敗の上限の検出を返す。resume が nil なら
// 新しいセッション。limit が非 nil なら、委譲を起動せず対応待ちにする。
func (h *launchHistory) decideLaunch(planVersion, failureLimit int) (resume *resumePlan, limit *failureLimitHit) {
	var runs []runRow
	for _, r := range h.Runs {
		if r.PlanVersion != nil && *r.PlanVersion == int64(planVersion) {
			runs = append(runs, r)
		}
	}
	var lastHold *holdRef
	if n := len(h.Holds); n > 0 && h.Holds[n-1].Answer != nil {
		lastHold = &h.Holds[n-1]
	}

	// 最後の回答済みの保留より後の run だけが、連続失敗の対象。
	var since []runRow
	for _, r := range runs {
		if lastHold == nil || !holdIsAfterRun(*lastHold, r) {
			since = append(since, r)
		}
	}

	if len(runs) > 0 && lastHold != nil && holdIsAfterRun(*lastHold, runs[len(runs)-1]) {
		// 回答を受けた直後の起動。原因の run が委譲の run で、使えるセッションがあるときだけ再開する。
		if lastHold.RunID == nil {
			return nil, nil
		}
		for _, r := range runs {
			if runIntID(r) != *lastHold.RunID {
				continue
			}
			if target := h.effectiveResumeTarget(r); target != nil {
				return &resumePlan{Kind: ResumeKindAnswer, Target: *target, Answer: *lastHold.Answer, Question: lastHold.Question}, nil
			}
		}
		return nil, nil
	}
	if len(since) == 0 {
		return nil, nil
	}

	// 最後の委譲の run の問いに J4 が全問答えていて、まだ再開していなければ、回答を渡して再開する（保留は無い）。
	if last := since[len(since)-1]; last.Result == RunResultSucceeded && last.SessionID != "" {
		if plan := h.j4AnswerPlan(last, 0); plan != nil {
			return plan, nil
		}
	}

	// 連続失敗の数（枠超過の run は数えず、連続も切らない）。
	count := 0
	reachedHold := true // 連続が、最後の回答済みの保留まで切れていないか
	var last *runRow
	for i := len(since) - 1; i >= 0; i-- {
		r := since[i]
		if r.RateLimited {
			continue
		}
		if !isCountedFailure(r.Result) {
			reachedHold = false
			break
		}
		count++
		if last == nil {
			rr := r
			last = &rr
		}
	}
	if last != nil && reachedHold && lastHold != nil && lastHold.RetriedFailureLimit {
		count += failureLimit - 1 // スーパーバイザーの retry で閉じた上限の保留: 数えは上限 − 1 から
	}
	if last != nil && count >= failureLimit {
		return nil, &failureLimitHit{Count: count, Limit: failureLimit, Last: *last}
	}

	latest := since[len(since)-1]
	switch latest.Result {
	case RunResultBudgetExhausted:
		// 枠が増やされていなければ、委譲の起動の前に実装枠の残りの検査が止める。
		if latest.SessionID == "" {
			return nil, nil
		}
		return &resumePlan{Kind: ResumeKindBudget, Target: latest}, nil
	case RunResultErrored, RunResultMalformed, RunResultInvalidOutput, RunResultTimedOut, RunResultInterrupted:
		if latest.SessionID == "" {
			return nil, nil
		}
		return &resumePlan{Kind: ResumeKindInterrupted, Target: latest}, nil
	case RunResultLaunchFailed:
		if latest.ResumedFromRunID == nil {
			return nil, nil // 新しいセッションの起動の失敗は、新しいセッションで起動し直す
		}
		target := h.effectiveResumeTarget(latest)
		if target == nil {
			return nil, nil
		}
		kind := ResumeKindInterrupted
		if target.Result == RunResultBudgetExhausted {
			kind = ResumeKindBudget // 上限到達の後の再開が起動に失敗したら、同じ文面で起動し直す
		}
		plan := &resumePlan{Kind: kind, Target: *target}
		// 失敗した起動が J4 の回答を渡す再開だったなら、同じ回答で起動し直す。
		if jp := h.j4AnswerPlan(*target, runIntID(latest)); jp != nil && kind == ResumeKindInterrupted {
			return jp, nil
		}
		// 失敗した起動が回答を渡す再開だったか: 再開元の run を原因とする回答済みの保留があるか。
		for i := len(h.Holds) - 1; i >= 0; i-- {
			hd := h.Holds[i]
			if hd.Answer != nil && hd.RunID != nil && *hd.RunID >= runIntID(*target) && !holdIsAfterRun(hd, latest) {
				plan.Kind, plan.Answer, plan.Question = ResumeKindAnswer, *hd.Answer, hd.Question
				break
			}
		}
		return plan, nil
	}
	return nil, nil
}

// resumeBudgetGrant は、費用が取れない失敗（費用の出所が unknown）に続く `--resume` の再開に限り、
// その 1 回だけ起動を許す実装枠の上限（USD の 100 万分の 1）を返す。許さないときは 0。上限は
// 失敗した run に渡した上限額（＝失敗前の実装枠の残り）。失敗が費用の取れたものである・失敗した
// run 自体が費用の取れない失敗の再開だった（許可は 1 回）・失敗の後に費用を使った run がある、のいずれかなら許さない。
func (h *launchHistory) resumeBudgetGrant(planVersion int, resume *resumePlan) int64 {
	if resume == nil || resume.Kind != ResumeKindInterrupted {
		return 0
	}
	t := resume.Target
	if t.CostSource != costSourceUnknown || !isCountedFailure(t.Result) {
		return 0
	}
	// 失敗した run 自体が、費用の取れない失敗の再開だったなら、許可は使用済み。
	if t.ResumedFromRunID != nil {
		src := h.runByDisplayID(*t.ResumedFromRunID)
		if src == nil || (src.CostSource == costSourceUnknown && isCountedFailure(src.Result)) {
			return 0
		}
	}
	for _, r := range h.Runs {
		if r.PlanVersion == nil || *r.PlanVersion != int64(planVersion) || runIntID(r) <= runIntID(t) {
			continue
		}
		if r.CostUSD == nil || *r.CostUSD != 0 {
			return 0
		}
	}
	return t.MaxBudgetUSD
}

// launchDecision は課題の次の委譲の起動の形（再開・連続失敗の上限・差し戻しの上限）。
type launchDecision struct {
	Resume    *resumePlan
	LimitHit  *failureLimitHit
	ReworkHit *reworkLimitHit
}

// decideLaunchFull は decideLaunch と decideRework を 1 つにまとめた、起動の形の判定の入口。
// 差し戻しの再開は、連続失敗の上限に達しておらず他の再開が無いときだけ採る。
func (h *launchHistory) decideLaunchFull(planVersion int, agent *AgentDeclaration) launchDecision {
	var d launchDecision
	d.Resume, d.LimitHit = h.decideLaunch(planVersion, agent.FailureLimit)
	if rework, hit := h.decideRework(planVersion, agent.ReworkLimit); hit != nil {
		d.ReworkHit = hit
	} else if rework != nil && d.LimitHit == nil {
		d.Resume = rework
	}
	return d
}

// effectiveImplBudget は実装枠の残り implRemaining（USD の 100 万分の 1）に、費用が取れない失敗の
// 後の再開の許可（決定 C）を適用した額を返す。許可は、残りが 1 USD 未満で、連続失敗・差し戻しの
// 上限に達しておらず、resumeBudgetGrant が残りを超える額を返すときだけ適用する。
// status（listBudgetExhausted）と委譲の起動（loadDelegationContext）は、この関数だけで
// 許可の有無を判定する。
func (h *launchHistory) effectiveImplBudget(planVersion int, d launchDecision, implRemaining int64) int64 {
	if implRemaining >= minImplLaunchMicros || d.LimitHit != nil || d.ReworkHit != nil {
		return implRemaining
	}
	if grant := h.resumeBudgetGrant(planVersion, d.Resume); grant > implRemaining {
		return grant
	}
	return implRemaining
}

// decideRework は J5 の差し戻しに関する 2 つを返す。回数は、スーパーバイザーが閉じたものを除く最後の回答済みの保留より後の、
// 同じ計画の版の J5 の not_met と、スーパーバイザーの send_back の数（send_back の後は、次の not_met が来るまで上限にしない）。
// 同じ計画の版の、最後の回答済みの保留より後の
// J5 の not_met（コンフリクトの PR・品質ゲートの回し直しのための core の置き換えを除く）の数が上限に達していれば limit（委譲を起動せず対応待ちにする。回数は保留への
// 回答の後の J5 から数え直す）。そうでなく、最後の J5 が not_met で、その後に委譲の run も回答済みの
// 保留も無ければ、直前の委譲のセッションを J5 の指摘つきで再開する resume。
func (h *launchHistory) decideRework(planVersion, reworkLimit int) (resume *resumePlan, limit *reworkLimitHit) {
	var lastHold *holdRef
	if n := len(h.Holds); n > 0 && h.Holds[n-1].Answer != nil {
		lastHold = &h.Holds[n-1]
	}
	// 数え直しの境は、最後に回答済みの保留のうち、スーパーバイザーが閉じたものを除いたもの（スーパーバイザーの回答では数え直さない）。
	var boundary *holdRef
	for i := len(h.Holds) - 1; i >= 0; i-- {
		if h.Holds[i].Answer != nil && !h.Holds[i].SupervisorAnswered {
			boundary = &h.Holds[i]
			break
		}
	}
	var verdicts []runRow // 同じ計画の版の、検査を通った J5 の run
	parsed := map[string]*j5ValidatedOutput{}
	for _, r := range h.Verifications {
		if r.PlanVersion == nil || *r.PlanVersion != int64(planVersion) || r.Result != RunResultSucceeded {
			continue
		}
		v, ok := validateJ5Output([]byte(r.Output))
		if !ok {
			continue
		}
		verdicts = append(verdicts, r)
		parsed[r.ID] = v
	}

	count := 0
	var last *runRow
	for _, r := range verdicts {
		if parsed[r.ID].Verdict != J5VerdictNotMet || parsed[r.ID].uncounted() {
			continue // コンフリクトの PR（決定 2: 人には聞かない）・品質ゲートの回し直し（#1535）のための core の置き換えは上限に数えない
		}
		if boundary != nil && holdIsAfterRun(*boundary, r) {
			continue
		}
		count++
		rr := r
		last = &rr
	}
	// スーパーバイザーの send_back は、差し戻しの回数に数える（境より後のもの。タスクの検証の連続の数えとは別）。
	// 数えるのは、この計画の版の最初の J5 より後のもの（計画の版をまたいで持ち越さない）。
	sendBackAfterLast := false
	for _, sb := range h.SendBacks {
		if len(verdicts) > 0 && sb.At.Before(verdicts[0].StartedAt) {
			continue
		}
		if boundary == nil || boundary.AnsweredAt == nil || !sb.At.Before(*boundary.AnsweredAt) {
			count++
			if last != nil && sb.At.After(last.StartedAt) {
				sendBackAfterLast = true
			}
		}
	}
	// 差し戻しを返した後は、次の「満たしていない」が来るまで、上限の保留にしない（返した修正を確かめてから）。
	if last != nil && count >= reworkLimit && !sendBackAfterLast {
		return nil, &reworkLimitHit{Count: count, Limit: reworkLimit, Last: *last}
	}

	if len(verdicts) == 0 {
		return nil, nil
	}
	latest := verdicts[len(verdicts)-1]
	if parsed[latest.ID].Verdict != J5VerdictNotMet || (lastHold != nil && holdIsAfterRun(*lastHold, latest)) {
		return nil, nil
	}
	var delegations []runRow
	for _, r := range h.Runs {
		if r.PlanVersion != nil && *r.PlanVersion == int64(planVersion) {
			delegations = append(delegations, r)
		}
	}
	if len(delegations) == 0 {
		return nil, nil
	}
	// J5 の後の委譲が起動に失敗しただけ（launch_failed）なら、指摘はまだ渡せていないので、同じ指摘で
	// 再開し直す。起動できた委譲（結果が launch_failed 以外）があれば、指摘は渡した後。
	for _, r := range delegations {
		if runIntID(r) > runIntID(latest) && r.Result != RunResultLaunchFailed {
			return nil, nil
		}
	}
	prev := delegations[len(delegations)-1]
	target := h.effectiveResumeTarget(prev)
	if target == nil {
		return nil, nil // セッションが無ければ新しいセッションで始める
	}
	return &resumePlan{Kind: ResumeKindRework, Target: *target, Feedback: *parsed[latest.ID].Feedback}, nil
}

// loadRunBranch は再開元の run の子の最後の報告のブランチ名（報告が無い・ブランチが null の
// ときは、照合が確かめたリモートのブランチ）を返す。既定ブランチは子が作ったブランチではない
// ので返さない。無ければ ""。
func loadRunBranch(ctx context.Context, tx *sql.Tx, r runRow, declared []HumanQuestionKind, defaultBranch string) (string, error) {
	if r.Result == RunResultSucceeded && r.Output != "" {
		if rep, ok := validateDelegationReport([]byte(r.Output), declared); ok && rep.Branch != nil && plausibleBranchName(strings.TrimSpace(*rep.Branch)) && strings.TrimSpace(*rep.Branch) != defaultBranch {
			return strings.TrimSpace(*rep.Branch), nil
		}
	}
	var ref sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT ref FROM run_artifact WHERE run_id = ? AND kind = ? ORDER BY id DESC LIMIT 1`, runIntID(r), string(artifactKindBranch)).Scan(&ref)
	if err != nil && err != sql.ErrNoRows {
		return "", err
	}
	if ref.Valid && plausibleBranchName(ref.String) && ref.String != defaultBranch {
		return ref.String, nil
	}
	return "", nil
}

// followBranch は、再開でない新しい委譲が追従する前の委譲のブランチと、その run のスロット
// （表示形。記録が無ければ ""）。
type followBranch struct {
	Branch string
	SlotID string
}

// loadFollowBranch は同じ課題の委譲の run を新しい順に見て、既定ブランチ以外のブランチ
// （loadRunBranch と同じ規則で読めるもの）を報告した最も新しい run のブランチとスロットを返す。
// 無ければ nil（新しい委譲は base へ揃えて始める）。計画の版が変わった後の新しい委譲が既存の
// PR を追従するとき、そのブランチを別のスロットが checkout したままでも外して起動するために使う（#526）。
func loadFollowBranch(ctx context.Context, tx *sql.Tx, runs []runRow, declared []HumanQuestionKind, defaultBranch string) (*followBranch, error) {
	for i := len(runs) - 1; i >= 0; i-- {
		b, err := loadRunBranch(ctx, tx, runs[i], declared, defaultBranch)
		if err != nil {
			return nil, err
		}
		if b == "" {
			continue
		}
		// そのブランチの PR がマージ済み・閉じ済みとストアの記録で分かれば追従しない（base へ
		// 揃える）。マージの後に課題が戻されたとき、古いブランチで新しい委譲を起動しないため。
		// 記録に無い（GitHub で直接マージ・閉じた）場合は分からず、追従する（gh は呼ばない）。
		done, err := followedPRFinished(ctx, tx, runIntID(runs[i]))
		if err != nil {
			return nil, err
		}
		if done {
			return nil, nil
		}
		f := &followBranch{Branch: b}
		if runs[i].SlotID != nil {
			f.SlotID = *runs[i].SlotID
		}
		return f, nil
	}
	return nil, nil
}

// followedPRFinished は runID の run の成果物の PR が、ストアの記録の上でマージ済み・閉じ済みかを
// 返す。成果物の PR の状態（照合の時点の merged・closed）か、その PR を参照する実行済みの本番反映
// （release の不可逆操作）のどちらかがあれば真。
func followedPRFinished(ctx context.Context, tx *sql.Tx, runID int64) (bool, error) {
	arts, err := listRunArtifacts(ctx, tx, runID)
	if err != nil {
		return false, err
	}
	type prKey struct {
		repo string
		n    int
	}
	prs := map[prKey]bool{}
	for _, a := range arts {
		if a.Kind != artifactKindPR {
			continue
		}
		if a.State == artifactStateMerged || a.State == artifactStateClosed {
			return true, nil
		}
		if repo, n, ok := parseReleasePullRequestRef(a.Ref); ok {
			prs[prKey{strings.ToLower(repo), n}] = true
		}
	}
	if len(prs) == 0 {
		return false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT ref FROM operation WHERE kind = ? AND state = ?`,
		string(OperationKindRelease), string(OperationStateExecuted))
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var ref sql.NullString
		if err := rows.Scan(&ref); err != nil {
			return false, err
		}
		if repo, n, ok := parseReleasePullRequestRef(ref.String); ok && prs[prKey{strings.ToLower(repo), n}] {
			return true, nil
		}
	}
	return false, rows.Err()
}

// formatQuestionsHold は結末 questions の報告の問いを、保留の問いにする整形した文にする。
func formatQuestionsHold(rep *DelegationReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "子が %d 件の問いを報告して止まった。\n", len(rep.Questions))
	if s := strings.TrimSpace(rep.Summary); s != "" {
		fmt.Fprintf(&b, "要約: %s\n", s)
	}
	for i, q := range rep.Questions {
		fmt.Fprintf(&b, "\n%d. [%s] %s\n", i+1, q.Kind, q.Text)
		if len(q.Options) > 0 {
			fmt.Fprintf(&b, "   選択肢: %s\n", strings.Join(q.Options, " / "))
		}
		if q.Recommendation != nil && strings.TrimSpace(*q.Recommendation) != "" {
			fmt.Fprintf(&b, "   推奨: %s\n", *q.Recommendation)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// questionsHoldOptions は結末 questions の報告の問いの保留に持たせる選択肢。問いが 1 件で、その問いに選択肢があるときだけ、
// その選択肢を（件数によらず、そのまま）持たせる。問いが 2 件以上なら選択肢を持たせない。見出しにできない選択肢
// （空・複数行）が 1 つでもあれば持たせない（問いの文には残る）。
func questionsHoldOptions(rep *DelegationReport) HoldOptionsInput {
	if rep == nil || len(rep.Questions) == 0 {
		return HoldOptionsInput{}
	}
	first := rep.Questions[0]
	var opts HoldOptionsInput
	if len(rep.Questions) == 1 {
		opts = holdOptionsFromLabels(first.Options)
	}
	opts.QuestionTitle, opts.OriginalQuestion = first.QuestionTitle, first.Text
	opts.ReportQuestionCount = len(rep.Questions)
	return opts
}

// formatBlockedHold は結末 blocked の報告を、保留の問いにする文にする。
func formatBlockedHold(rep *DelegationReport) string {
	return "子は作業を進められないと報告した（blocked）。\n要約: " + strings.TrimSpace(rep.Summary)
}

// failureLimitQuestion は連続失敗の上限で対応待ちにするときの保留の問い。
func failureLimitQuestion(hit *failureLimitHit) string {
	return fmt.Sprintf("連続失敗の上限に達したため、委譲を起動せず対応待ちにした（上限の種類: 連続失敗、回数: %d、上限: %d）。\n"+
		"直近の失敗: %s（結果: %s）。文だけの回答か「委譲し直す」なら、次の周から数え直して委譲を起動する（「引き取る」「やめる」を選ぶと、このタスクは委譲しない）。",
		hit.Count, hit.Limit, hit.Last.ID, hit.Last.Result)
}

// reworkLimitQuestion は差し戻しの上限で対応待ちにするときの保留の問い。
func reworkLimitQuestion(hit *reworkLimitHit) string {
	return fmt.Sprintf("差し戻しの上限に達したため、委譲を起動せず対応待ちにした（上限の種類: 差し戻し、回数: %d、上限: %d）。\n"+
		"直近の検証: %s（達成条件を満たさないと判定された）。回答すると、次の周から数え直して委譲を起動する。",
		hit.Count, hit.Limit, hit.Last.ID)
}

// slotWaitInterval は、元のスロットが使用中の間、空くのを待つ確認の間隔（テストが短くする）。
var slotWaitInterval = 200 * time.Millisecond

// maxIdleRetries は、取れなかった後の状態が idle だった場合に、待たずに連続して取り直す回数の上限。
const maxIdleRetries = 3

// acquireDelegationSlot は委譲のスロットを割り当てる。新しいセッションの起動は通常の割り当て
// （worktree で前の委譲がブランチを報告していれば、そのブランチを checkout し、前の run のスロットを先に試す）。
// `--resume` の再開は、元のスロット（再開元の run が使ったもの）を次のように使う
// （M3P16・M3P30・M3P38）:
//
//   - worktree: 元のスロットだけ。idle ならそれを使い、busy なら同じ周の中で空くのを待ち
//     （再開元の委譲の時間の上限まで）、needs_attention なら待たずに ErrSlotUnavailable
//   - clone で回答を渡す再開、かつブランチが push 済み: 元のスロットが idle ならそれを、そうでなければ他の空きを使う
//   - 中断の後の再開（仕様に定めが無い）: 作業ツリーの状態を引き継ぐため、clone でも元のスロットだけ
//   - clone でブランチが未 push: 元のスロットだけ。idle でなければ待たずに ErrSlotUnavailable
//
// recording は run の記録と許可の数の解放の区間（許可が無ければ nil）。スロットの空き待ちは区間の外で行う。
func (s *Store) acquireDelegationSlot(ctx context.Context, in DelegateInput, dc *delegationContext, bind SlotBinder, recording runRecordingSection) (*SlotAssignment, error) {
	if dc.Resume == nil {
		// 再開でない新しい委譲: 前の委譲がブランチを報告していれば、そのブランチのまま起動する
		// （worktree のスロットのとき。前の run のスロットを先に試す。#526）。
		if dc.Follow != nil && dc.Repo.Slots.Provider == string(slotProviderWorktree) {
			choice := slotChoice{Prefer: dc.Follow.SlotID, Branch: dc.Follow.Branch}
			return waitForBranchHolder(ctx, delegationDeadline(in),
				func() (*SlotAssignment, error) { return s.acquireSlot(ctx, in.Git, dc.Repo, bind, choice, recording) })
		}
		return s.acquireSlot(ctx, in.Git, dc.Repo, bind, slotChoice{}, recording)
	}
	if dc.Resume.Target.SlotID == nil {
		return s.acquireSlot(ctx, in.Git, dc.Repo, bind, slotChoice{}, recording)
	}
	original := *dc.Resume.Target.SlotID
	worktree := dc.Repo.Slots.Provider == string(slotProviderWorktree)
	if !worktree && dc.ResumeBranchPushed && (dc.Resume.Kind == ResumeKindAnswer || dc.Resume.Kind == ResumeKindRework) {
		return s.acquireSlot(ctx, in.Git, dc.Repo, bind, slotChoice{Prefer: original}, recording)
	}
	choice := slotChoice{Only: original, Branch: dc.Resume.Branch, KeepTree: dc.Resume.Branch == ""}
	if !worktree {
		return s.acquireSlot(ctx, in.Git, dc.Repo, bind, choice, recording)
	}
	return waitForOriginalSlot(ctx, delegationDeadline(in),
		func() (*SlotAssignment, error) { return s.acquireSlot(ctx, in.Git, dc.Repo, bind, choice, recording) },
		func() (slotState, error) { return s.slotStateOf(ctx, original) })
}

// delegationDeadline は、スロットが空くのを待つ上限（委譲の時間の上限）。宣言が無ければ待たない。
func delegationDeadline(in DelegateInput) time.Time {
	if in.AgentDecl == nil {
		return time.Now()
	}
	return time.Now().Add(time.Duration(in.AgentDecl.TimeoutSec.Delegate) * time.Second)
}

// waitForBranchHolder は、追従するブランチを使用中（busy）の他のスロットが checkout している間
// （errSlotBranchBusy）、そのスロットが空くのを待って取り直す。待つ間はスロットを押さえない。
// 期限切れは ErrSlotUnavailable。それ以外の結果（未コミットの変更で外せない等）はそのまま返す。
func waitForBranchHolder(ctx context.Context, deadline time.Time, acquire func() (*SlotAssignment, error)) (*SlotAssignment, error) {
	for {
		a, err := acquire()
		if !errors.Is(err, errSlotBranchBusy) {
			return a, err
		}
		if time.Now().After(deadline) {
			return nil, ErrSlotUnavailable
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(slotWaitInterval):
		}
	}
}

// waitForOriginalSlot は元のスロットを取れるまで、取り直しを繰り返す。
// 取れなかった（ErrSlotUnavailable）後に読んだ状態が busy なら待って取り直す。idle なら、取れなかった
// 後に他のプロセスが解放したということなので、待たずに取り直す。needs_attention・行の欠落・
// 期限切れは ErrSlotUnavailable のまま返す。
func waitForOriginalSlot(ctx context.Context, deadline time.Time,
	acquire func() (*SlotAssignment, error), stateOf func() (slotState, error)) (*SlotAssignment, error) {
	idleRetries := 0
	for {
		a, err := waitForBranchHolder(ctx, deadline, acquire)
		if !errors.Is(err, ErrSlotUnavailable) {
			return a, err
		}
		state, serr := stateOf()
		if serr != nil {
			return nil, serr
		}
		if (state != slotStateBusy && state != slotStateIdle) || time.Now().After(deadline) {
			return nil, err
		}
		if state == slotStateIdle {
			idleRetries++
			if idleRetries > maxIdleRetries {
				return nil, err
			}
			continue
		}
		idleRetries = 0
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(slotWaitInterval):
		}
	}
}

func (s *Store) slotStateOf(ctx context.Context, slotID string) (slotState, error) {
	id, ok := parseSlotID(slotID)
	if !ok {
		return "", ErrNotFound
	}
	var state slotState
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		r, err := loadSlotByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if r != nil {
			state = r.State
		}
		return nil
	})
	return state, classifyReadWriteErr(err)
}

// holdForFailureLimit は連続失敗の上限に達した課題を、委譲を起動せずに対応待ちにする
// （原因の run は最後の失敗の run）。そのタスクを進めてよくなくなっていれば（述語 taskMayProceed。課題が進行中でも、
// タスクを止める保留を重ねられる対応待ちでもない）何もしない。
func (s *Store) holdForFailureLimit(ctx context.Context, dc *delegationContext, cycleID string) (*JudgmentAutoItem, *NotStarted, error) {
	hit := dc.LimitHit
	opts := stopHoldOptions(StopKindDelegateStopped, s.liveDeclaration(dc.Agent))
	opts.Options = delegationStopOptions(dc.Task.ID, "同じタスクを、次の周から数え直して委譲し直す")
	status, _, err := s.mapReconciliationOptions(ctx, dc, hit.Last.ID, OpHold, failureLimitQuestion(hit), holdReasonFailureLimit, cycleID, false, opts)
	if err != nil {
		return nil, nil, err
	}
	if status == nil {
		return nil, nil, nil // タスクを進めてよくなくなっていた（保留を書かなかった）
	}
	return nil, &NotStarted{ChallengeID: dc.Challenge.ID, Reason: NotStartedFailureLimit,
		Detail: fmt.Sprintf("%d consecutive failures (limit %d)", hit.Count, hit.Limit)}, nil
}

// holdForReworkLimit は差し戻しの上限に達した課題を、委譲を起動せずに対応待ちにする
// （原因の run は最後の J5 の run）。そのタスクを進めてよくなくなっていれば（述語 taskMayProceed）何もしない。
func (s *Store) holdForReworkLimit(ctx context.Context, dc *delegationContext, cycleID string) (*JudgmentAutoItem, *NotStarted, error) {
	hit := dc.ReworkHit
	// 止まりを誰に渡すかは、決める時点の値で見る（この 1 件の写しを作る）。
	live := *dc
	live.Agent = s.liveDeclaration(dc.Agent)
	status, _, err := s.mapReconciliationStop(ctx, &live, hit.Last.ID, reworkLimitQuestion(hit), holdReasonReworkLimit, cycleID, false, StopKindReworkLimit)
	if err != nil {
		return nil, nil, err
	}
	if status == nil {
		return nil, nil, nil // タスクを進めてよくなくなっていた（保留を書かなかった）
	}
	return nil, &NotStarted{ChallengeID: dc.Challenge.ID, Reason: NotStartedReworkLimit,
		Detail: fmt.Sprintf("%d J5 rejections (limit %d)", hit.Count, hit.Limit)}, nil
}

// answeredSVRunIDs は、課題の、子の問いに答えたスーパーバイザーの run の ID（昇順）。検査を通って記録された答え
// （手が answer で結果が executed の対処の記録）が指す run だけを返す（記録の無い答え・検査に落ちた答えで再開しないため）。
// 下書きの問いに答えた run は、委譲先へ答えを返さないので入れない。
func answeredSVRunIDs(ctx context.Context, tx *sql.Tx, challengeID int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT run_id FROM supervisor_action
		WHERE challenge_id = ? AND stop_kind = ? AND hand = 'answer' AND result = 'executed' AND run_id IS NOT NULL ORDER BY run_id ASC`,
		challengeID, string(StopKindChildQuestion))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
