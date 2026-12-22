package core

// このファイルは #84（親要件チケット #77・docs/features/m3-invoker-delegation.md
// §判断点の共通の規則）が持つ、判断点に依らない共通のクエリ・入力の組み立て
// 補助を持つ。J1（本チケット。judgment_j1.go）と、後続の J2（#85）が共有する
// 想定で新規ファイルに切り出す。判断点固有の写像・検査・CLI の結線は
// judgment_j1.go（と #85 の judgment_j2.go）に置く。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// priorityRank は優先度の並び順（P0→P1→P2→未設定→P3→P4）を表す整数を返す
// （§一括の操作（サイクル）の「各段の対象は優先度の順、同じ優先度では ID の昇順」。
// この規則は個別の `--auto` 操作にも適用する。未設定は P2 と P3 の間に置く:
// 優先度を付けていない課題を、放置しても壊れない P3 以下より先に見るため）。
// 知らない値（新しい版が書いた値）は未設定と同じに扱わず、最後に置く。
func priorityRank(p *Priority) int {
	if p == nil {
		return 3
	}
	switch *p {
	case PriorityP0:
		return 0
	case PriorityP1:
		return 1
	case PriorityP2:
		return 2
	case PriorityP3:
		return 4
	case PriorityP4:
		return 5
	default:
		return 6
	}
}

// loadChallengesByStatusSorted は status の課題を、優先度→目標に向いているか→ID の昇順
// （priorityRank。同じ優先度の中でだけ、active の目標につながる課題を先にする。それ以外は SQL の `ORDER BY id ASC` の並びを
// sort.SliceStable が保つ）で返す。
func loadChallengesByStatusSorted(ctx context.Context, tx *sql.Tx, status Status) ([]Challenge, error) {
	rows, err := tx.QueryContext(ctx, challengeSelectColumns+` WHERE status = ? ORDER BY id ASC`, string(status))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []Challenge
	for rows.Next() {
		c, err := scanChallengeRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := sortChallengesByPriorityThenGoal(ctx, tx, out); err != nil {
		return nil, err
	}
	return withoutOtherSideChallengesTx(ctx, tx, out)
}

// sortChallengesByPriorityThenGoal は out を、優先度（priorityRank）→目標に向いているか→元の並び（ID 昇順）で並べ直す。
func sortChallengesByPriorityThenGoal(ctx context.Context, tx *sql.Tx, out []Challenge) error {
	onGoal, err := activeGoalChallengeSet(ctx, tx)
	if err != nil {
		return err
	}
	stableSortChallengesByGoal(out, onGoal)
	return nil
}

// stableSortChallengesByGoal は、優先度（priorityRank）で並んだ out を、同じ優先度の中でだけ、active の目標に向いている
// 課題（onGoal の集合の内部整数 ID）を先にして安定ソートする。優先度の違う課題どうしの順は変えない。
func stableSortChallengesByGoal(out []Challenge, onGoal map[int64]bool) {
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := priorityRank(out[i].Priority), priorityRank(out[j].Priority)
		if ri != rj {
			return ri < rj
		}
		ci, _ := parseChallengeID(out[i].ID)
		cj, _ := parseChallengeID(out[j].ID)
		return onGoal[ci] && !onGoal[cj]
	})
}

// activeGoalChallengeSet は active の目標につながっている課題の内部整数 ID の集合を返す（取り下げた目標だけにつながる課題は
// 向いているとみなさない）。
func activeGoalChallengeSet(ctx context.Context, tx *sql.Tx) (map[int64]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT cg.challenge_id FROM challenge_goal cg JOIN goal g ON g.id = cg.goal_id WHERE g.status = ?`, string(GoalStatusActive))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// challengeOnActiveGoal は課題 cid が active の目標のどれかにつながっているかを返す。
func challengeOnActiveGoal(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM challenge_goal cg JOIN goal g ON g.id = cg.goal_id WHERE cg.challenge_id = ? AND g.status = ?`, cid, string(GoalStatusActive)).Scan(&n)
	return n > 0, err
}

// contractRunReviewWaitWhere は、契約の run（k）が成果物のレビュー待ち（waiting・review）である条件。課題の状態は問わない。
// 成果物を取り込んで検証中へ進める前も、検証中・完了確認待ち・本番反映の間も、ready を返して run が終わるまで、契約の run は
// 開いたままだが、実行中としては数えない（同じ課題の別のタスクの起動・検証・反映を妨げない）。
const contractRunReviewWaitWhere = `(k.state = 'waiting' AND k.requested_kind = 'review')`

// challengeHasActiveRun は challengeID（内部整数 ID）の課題が実行中かを返す（§判断点の共通の規則「判断の呼び出しの対象に
// するのは…終了していない run を持たない課題に限る」）。課題の単位の判断点（分類・計画・学び）が見る述語で、その課題の
// どれかのタスクが実行中か、タスクに結び付かない、終わっていない実行の記録か、作業している契約の実行があること。
func challengeHasActiveRun(ctx context.Context, tx *sql.Tx, challengeID int64) (bool, error) {
	return activeRunScoped(ctx, tx, challengeID, nil)
}

// taskHasActiveRun は challengeID の課題のタスク taskID が実行中かを返す。そのタスクに、終わっていない実行の記録があるか、
// 作業している契約の実行（終わっていなくて、最後に読んだ状態が、レビュー待ち・オーナーへの問いの待ちでないもの）があること。
// 起動の判定（beginContractRunForTask）と、統合先を使う課題の J5 のタスクの単位の対象の選び方・検証の起動
// （selectJ5TaskTargetsOf・verifyTarget）が見るタスクの単位の述語。統合先を使わない課題の J5・J1・J2・J6 の対象の選び方は、
// 課題の単位の challengeHasActiveRun のまま。保留の間の成功の扱い（held_success）も、統合先を使わない課題だけが持つので課題の単位のまま。
// 課題の単位の述語は、オーナーへの問いの待ちを引き続き数える（保留の課題を、課題の単位の判断点の対象にしないため）。
func taskHasActiveRun(ctx context.Context, tx *sql.Tx, challengeID, taskID int64) (bool, error) {
	return activeRunScoped(ctx, tx, challengeID, &taskID)
}

// taskLessHasActiveRun は challengeID の課題の、タスクに結び付かない実行（task_id が空の run・契約の run）が実行中かを返す。
// タスクの起動は、自分のタスクの実行に加えて、タスクに結び付かない実行とも重ならない。
func taskLessHasActiveRun(ctx context.Context, tx *sql.Tx, challengeID int64) (bool, error) {
	none := int64(0)
	return activeRunScoped(ctx, tx, challengeID, &none)
}

// activeRunScoped は challengeHasActiveRun（taskID が nil）と taskHasActiveRun（非 nil）の本体。taskID が指す値が 0 のときは、
// タスクに結び付かない実行だけを見る（taskLessHasActiveRun）。
func activeRunScoped(ctx context.Context, tx *sql.Tx, challengeID int64, taskID *int64) (bool, error) {
	// task は、タスクの単位で絞るときの条件の足し方（列の別名 col の task_id がそのタスクであること）と引数。
	taskClause := func(col string) string {
		switch {
		case taskID == nil:
			return ""
		case *taskID == 0:
			return " AND " + col + ".task_id IS NULL"
		}
		return " AND " + col + ".task_id = ?"
	}
	count := func(q string, col string) (bool, error) {
		args := []any{challengeID}
		if taskID != nil && *taskID != 0 {
			args = append(args, *taskID)
		}
		var n int
		err := tx.QueryRowContext(ctx, q+taskClause(col), args...).Scan(&n)
		return n > 0, err
	}
	// 終わっていない run。
	if ok, err := count(`SELECT COUNT(*) FROM run r WHERE r.challenge_id = ? AND r.result IS NULL`, "r"); err != nil || ok {
		return ok, err
	}
	// 周をまたいで続く契約の run（form: cli）も、実行中として数える。ただし、レビュー待ち（contractRunReviewWaitWhere）は数えない
	// （検証・完了確認・本番反映の間、J5 などの対象から外さないため）。タスクの単位では、オーナーへの問いの待ちも数えない。
	q := `SELECT COUNT(*) FROM contract_run k JOIN challenge c ON c.id = k.challenge_id
		WHERE k.challenge_id = ? AND k.ended_at IS NULL AND NOT ` + contractRunReviewWaitWhere
	if taskID != nil {
		q += ` AND NOT ` + ownerWaitContractRunWhere
	}
	if ok, err := count(q, "k"); err != nil || ok {
		return ok, err
	}
	// 保留の間に契約の run が成功し、まだ検証中へ進めていない課題（二つ目の委譲を起動させない）も同じ。
	if ok, err := count(`SELECT COUNT(*) FROM contract_run k JOIN challenge c ON c.id = k.challenge_id
		WHERE k.challenge_id = ? AND k.held_success = 1 AND c.status = 'in_progress'`, "k"); err != nil || ok {
		return ok, err
	}
	// 契約の start の最中に回収され、まだ保留に写していない課題（外部の run が残っているかもしれない）も、実行中として数える。
	if ok, err := count(`SELECT COUNT(*) FROM run r JOIN challenge c ON c.id = r.challenge_id
		WHERE r.challenge_id = ? AND `+reclaimedContractStartWhere, "r"); err != nil || ok {
		return ok, err
	}
	// 契約の run が failed・cancelled で終わったのに保留を作れていない課題も同じ。
	return count(`SELECT COUNT(*) FROM contract_run k JOIN challenge c ON c.id = k.challenge_id
		WHERE k.challenge_id = ? AND `+unheldContractStopWhere, "k")
}

// challengeAutoExclusion は challengeID が §判断点の共通の規則「周の中で自動で選ぶ対象からは、
// 上流の状態が closed・missing の課題と、ポリシーの状態が out_of_policy の課題を除く」に当たるかを
// 判定し、当たれば除外の理由（not_started の 1 要素）を返す。当たらなければ nil（ID を指定した
// 個別の操作では呼ばない＝この除外を適用しない。§判断点の共通の規則「課題の ID を指定した個別の
// 操作は、上の除外を適用しない」）。対応（source_binding）が無い課題（`create` で作った課題）は
// 除外しない。
//
// 上流の状態が closed でも、その課題自身の本番反映の操作で取り込み元が閉じた（closedByOwnRelease
// が真）なら、上流の状態では除外しない（#440。委譲の PR は `Closes #<取り込み元>` を書くので、
// 完了の検証より前に本番反映を実行すると取り込み元が閉じる。ここで外すと課題が検証中のまま止まる）。
// ポリシーの状態による除外はそのまま当てる。
//
// 理由は食い違いの種類ごとに分ける（upstream_closed・upstream_missing・out_of_policy）。複数に
// 当たるときは上流の状態を先に見る（食い違いの表示〈discrepancyKinds〉の並びと同じ）。Detail は
// 取り込み元の URL。
func challengeAutoExclusion(ctx context.Context, tx *sql.Tx, challengeID int64) (*NotStarted, error) {
	sb, err := loadSourceBindingByChallengeID(ctx, tx, challengeID)
	if err != nil {
		return nil, err
	}
	if sb == nil {
		return nil, nil
	}
	ns := func(r NotStartedReason) *NotStarted {
		return &NotStarted{ChallengeID: formatChallengeID(challengeID), Reason: r, Detail: sb.URL}
	}
	switch sb.UpstreamState {
	case upstreamStateClosed:
		own, err := closedByOwnRelease(ctx, tx, challengeID)
		if err != nil {
			return nil, err
		}
		if !own {
			return ns(NotStartedUpstreamClosed), nil
		}
	case upstreamStateMissing:
		return ns(NotStartedUpstreamMissing), nil
	}
	if sb.PolicyState == policyStateOutOfPolicy {
		return ns(NotStartedOutOfPolicy), nil
	}
	return nil, nil
}

// closedByOwnRelease は、challengeID の課題の取り込み元が「その課題自身の本番反映（委譲の PR の
// マージ）で閉じた」とストアの記録だけで見なせるかを返す（#440。GitHub への問い合わせはしない）。
// 条件は次の 2 つ。
//
//  1. その課題の release の不可逆操作のうち、実行済み（state=executed。実行の結果が merged・
//     already_merged のときだけこの状態になる）で、参照（ref）が PR の URL として読め、マージの
//     コミット（merge_commit）と実行の日時（executed_at）が記録されているものが 1 つ以上ある。
//  2. そのうち最も新しい実行より後に、取り込みが取り込み元の reopen（upstream_state_change で
//     upstream_state が open になった作業ログ）を記録していない。本番反映の後に reopen された
//     取り込み元が再び閉じたのは、本番反映によるものではないため（外部の理由で閉じたものと同じに扱う）。
//
// flywheel を通さず GitHub で直接マージされた課題（release が未実行）は、委譲の run の成果物の
// PR と一致しても真にしない（外部の理由で閉じたものと同じに扱う）。
func closedByOwnRelease(ctx context.Context, tx *sql.Tx, challengeID int64) (bool, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT ref, merge_commit, executed_at FROM operation WHERE challenge_id = ? AND kind = ? AND state = ? ORDER BY id`,
		challengeID, string(OperationKindRelease), string(OperationStateExecuted))
	if err != nil {
		return false, err
	}
	latest := ""
	for rows.Next() {
		var ref, mergeCommit, executedAt sql.NullString
		if err := rows.Scan(&ref, &mergeCommit, &executedAt); err != nil {
			_ = rows.Close()
			return false, err
		}
		if !ref.Valid || !mergeCommit.Valid || strings.TrimSpace(mergeCommit.String) == "" || !executedAt.Valid {
			continue
		}
		if _, _, ok := parseReleasePullRequestRef(ref.String); !ok {
			continue
		}
		if executedAt.String > latest {
			latest = executedAt.String
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, err
	}
	_ = rows.Close()
	if latest == "" {
		return false, nil
	}
	reopened, err := upstreamReopenedAfter(ctx, tx, challengeID, latest)
	if err != nil {
		return false, err
	}
	return !reopened, nil
}

// upstreamReopenedAfter は、challengeID の課題に、日時 at（formatTimestamp の形）より後の取り込み元の
// reopen（action=upstream_state_change で after の upstream_state が open）の作業ログがあるかを返す。
// 日時の形は固定の桁なので文字列の比較で前後を決める。
func upstreamReopenedAfter(ctx context.Context, tx *sql.Tx, challengeID int64, at string) (bool, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT after FROM activity WHERE entity = 'challenge' AND entity_id = ? AND action = 'upstream_state_change' AND at > ?`,
		challengeID, at)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var after sql.NullString
		if err := rows.Scan(&after); err != nil {
			return false, err
		}
		if !after.Valid {
			continue
		}
		var v struct {
			UpstreamState string `json:"upstream_state"`
		}
		if err := json.Unmarshal([]byte(after.String), &v); err != nil {
			return false, err
		}
		if v.UpstreamState == string(upstreamStateOpen) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// latestJudgmentRun は latestSucceededJudgmentOutput が返す、直近で成功した
// 判断の呼び出し 1 件の要点。
type latestJudgmentRun struct {
	RunID            string
	ChallengeVersion int64
	Output           string
}

// latestSucceededJudgmentOutput は challengeID の、判断点 j の run のうち
// 結果が succeeded だった直近 1 件（run.id 降順の先頭）の ID・起動時点の
// 課題の版・構造化出力（JSON 文字列）を返す（無ければ nil）。判定結果を
// 課題自身の列に持たせず run の記録から導くために使う（J1 の not_mine 除外・
// `status` の triage 表示。judgment_j1.go 参照）。
func latestSucceededJudgmentOutput(ctx context.Context, tx *sql.Tx, challengeID int64, j JudgmentPoint) (*latestJudgmentRun, error) {
	row := tx.QueryRowContext(ctx,
		`SELECT id, challenge_version, output FROM run
		 WHERE challenge_id = ? AND judgment = ? AND kind = ? AND result = ?
		 ORDER BY id DESC LIMIT 1`,
		challengeID, string(j), string(runKindJudgment), string(runResultSucceeded),
	)
	var id, version int64
	var output sql.NullString
	err := row.Scan(&id, &version, &output)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !output.Valid {
		return nil, nil
	}
	return &latestJudgmentRun{RunID: formatRunID(id), ChallengeVersion: version, Output: output.String}, nil
}

// formatSourceBindingSection は課題の取り込み元の対応（source_binding）を
// 判断点の入力向けのテキストへ整形する（§判断点の共通の規則・§J1「J1 の
// 入力は…取り込み元の対応の記録（あれば）…である」）。対応が無い課題
// （sb が nil。`create` で作った課題）では空文字列を返す（呼び出し側はこの
// 場合データの区画を作らない）。
func formatSourceBindingSection(sb *sourceBinding) string {
	if sb == nil {
		return ""
	}
	return "URL: " + sb.URL + "\n" +
		"外部キー: " + sb.ExternalKey + "\n" +
		"上流の状態: " + string(sb.UpstreamState) + "\n" +
		"ポリシーの状態: " + string(sb.PolicyState)
}

// formatHoldsSection は保留の記録（問いと回答）を古い順のテキストへ整形する
// （§判断点の共通の規則「判断点の入力に、その課題に保留の記録があれば、
// すべての保留の問いと回答を古い順に含める」）。holds は既に古い順
// （loadHolds が id 昇順で返す）。空なら空文字列を返す（呼び出し側はこの
// 場合データの区画を作らない＝空の区画を渡さない）。
func formatHoldsSection(holds []Hold) string {
	return formatHoldsSectionSince(holds, nil)
}

// formatHoldsSectionSince は formatHoldsSection に、回答が前の計画の版（prev）より後かの印を添える（J2 の計画の作り直し用）。
// prev が nil（最初の計画）か、未回答・回答の日時が無い保留には印を付けない。
func formatHoldsSectionSince(holds []Hold, prev *time.Time) string {
	if len(holds) == 0 {
		return ""
	}
	var b strings.Builder
	for i, h := range holds {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("問い: ")
		b.WriteString(h.Question)
		if h.Kind == HoldKindParentDirect {
			// 人へ尋ねた問いではなく、親が直接行う理由（J2 が立てたものを含む）。
			b.WriteString(" （種類: 親が直接行う。オーナーが答える問いではない）")
		}
		b.WriteString("\n回答: ")
		switch {
		case h.Answer != nil:
			b.WriteString(*h.Answer)
			if m := prevPlanMark(h.AnsweredAt, prev); m != "" {
				b.WriteString("\n回答の時期: " + m)
			}
			if isSupervisorAnswered(h) {
				b.WriteString("\n回答者: スーパーバイザー（オーナーの回答ではない）")
			}
		case h.ClosedAt != nil:
			b.WriteString("(回答なしで閉じた)")
		default:
			b.WriteString("(未回答)")
		}
	}
	return b.String()
}
