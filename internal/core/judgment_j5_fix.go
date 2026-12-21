package core

// このファイルは、コンフリクトの解消の確かめ（J5 の 3 つ目の動き方）の、対象選び・入力・実行の記録・結果の振り分けの口を持つ
// （docs/features/core-redesign.md §コンフリクトの解消の確かめ（J5 の動き方））。
//
//   - 対象: 確かめ待ちの中身（contract_run.fix_pending_ref）を持ち、終わっていない契約の実行。統合先宛ては、進めてよい（述語 taskMayProceed）
//     検証中のタスクの実行。反映先宛ては完了の課題の、終わっていない反映の操作に対応する実行。課題を止める保留・そのタスクを止める保留が開いて
//     いる実行は選ばない。見直し前の対象（検証中の課題・検証中のタスク・課題の単位の確かめ）の後に処理する。
//   - 入力: 通した中身から確かめ待ちの中身への変わり方を、上流の比較の口で読み直し、コンフリクトの解消ありのときだけ組み立てる（そうでなければ run を作らない）。
//     作業ディレクトリは確かめ待ちの中身を取り出した一時の作業ツリー。
//   - 実行の記録: 統合先宛てはそのタスクの実行（task_id あり）、反映先宛ては課題の実行（task_id なし）。同じ単位に終わっていない実行があれば始めない。
//     費用は判断点の費用で、タスクの使った額には数えない。
//   - 結果: 満たした・満たしていない・判断できないを、書く直前の読み直し（j5FixStillCurrent）を通した上で、宛先ごとの書き込みの口
//     （j5FixWriters）へ振り分ける。列の更新・作業ログ・承認の取り消しは、その口の実装が行う（このファイルは書かない）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// コンフリクトの解消の確かめの入力の区画のラベル（J5 の指示文はこの名前で区画を指す）。
const (
	labelFixModeSection    = "コンフリクトの解消の確かめ"
	labelFixPassedSection  = "通した中身"
	labelFixPendingSection = "確かめ待ちの中身"
	labelFixDiffSection    = "コンフリクトの解消の差分"
	labelFixCheckoutNotice = "作業ディレクトリの注記"
	// 検査の失敗の直しの確かめ（反映先宛てで、最後の承認より後に「直す」と答えた記録があるとき）の入力の区画。
	labelFixCheckDiffSection = "直しの差分"
	labelFixFailureSection   = "落ちた検査の出力の末尾"
	labelFixAnswerSection    = "直しを頼んだ回答"
)

// j5FixModeNote は区画「コンフリクトの解消の確かめ」の本文。
const j5FixModeNote = "この確認はコンフリクトの解消の確かめである。通した中身（すでに完了条件を読んで確かめた中身）から、確かめ待ちの中身へ変わるときに、" +
	"宛先の最新を取り込むマージで直された差分だけを確かめる。全体を検証し直さない。"

// j5FixDest はコンフリクトの解消の確かめの宛先。
type j5FixDest string

const (
	// j5FixDestIntegration は統合先宛て（進めてよい検証中のタスクの実行）。
	j5FixDestIntegration j5FixDest = "integration"
	// j5FixDestReflect は反映先宛て（完了の課題の、終わっていない反映の操作に対応する実行）。
	j5FixDestReflect j5FixDest = "reflect"
)

// j5FixTarget はコンフリクトの解消の確かめの対象（契約の実行 1 件）。
type j5FixTarget struct {
	ChallengeID int64
	// RunRowID は契約の実行（contract_run）の行の ID。
	RunRowID int64
	Dest     j5FixDest
	// TaskID は統合先宛てのタスクの内部整数 ID（反映先宛ては nil。確かめの run の task_id になる）。
	TaskID *int64
	// OperationID は反映先宛ての、対応する反映の操作の内部整数 ID（統合先宛ては nil）。
	OperationID *int64
}

// j5FixScope は 1 回の確かめが始めたときに読んだ入力と、書く直前に照合する値。
type j5FixScope struct {
	Target     j5FixTarget
	Challenge  Challenge
	Plan       approvedPlan
	Task       *Task
	Source     *SourceChild
	PassedRef  string
	PendingRef string
	// Repo は比較の口へ渡すリポジトリ（"<owner>/<name>"）、Base は宛先のブランチ（統合先、または反映先の既定ブランチ）。
	Repo, Base string
	Change     HeadChange
	// DiffTruncated は、確かめの入力の「コンフリクトの解消の差分」が上限（maxPullRequestDiffBytes）で切られたとき真。判断点は、確かめ待ちの中身の作業ツリーしか読めず、
	// 落ちた分の差分を作り直せないので、真のときは「満たした」を通さない（finalizeJ5FixOutput）。
	DiffTruncated bool
	// FixRecords は、反映先宛てで、この確かめを検査の失敗の直しへ広げた根拠の「直す」の答えの記録（最後の承認より後。古い順）。無ければ空（衝突の解消だけの確かめ）。
	FixRecords []OperationFixAnswer
	// UnreadableFiles は、確かめの入力に差分が入らなかったファイル（上流が差分を返さなかったもの。ConflictFixFile.PatchUnavailable が真）の名前（現れた順・重複なし）。判断点は、確かめ待ちの中身の
	// 作業ツリーに落ちた差分を作り直せないので、1 つでもあれば「満たした」を通さない（finalizeJ5FixOutput）。
	UnreadableFiles []string
}

// fixInputGap は、確かめの入力に差分が入りきらなかった理由 1 つ。Key は、読み替えたことを残す実行の記録の保存した出力のキー。
type fixInputGap struct{ Key, Reason string }

// inputGaps は、確かめの入力に差分が入りきらなかった理由（切られた・読めなかったファイルがある）を返す。空でなければ、判断点の「満たした」は通さない。
func (sc *j5FixScope) inputGaps() []fixInputGap {
	var gaps []fixInputGap
	if sc.DiffTruncated {
		gaps = append(gaps, fixInputGap{"diff_truncated_overridden_from",
			fmt.Sprintf("コンフリクトの解消の差分が上限（%d バイト）を超えて切られ、入力に入らなかった分がある", maxPullRequestDiffBytes)})
	}
	if n := len(sc.UnreadableFiles); n > 0 {
		names := sc.UnreadableFiles
		more := ""
		if n > unreadableFileNamesShown {
			names, more = names[:unreadableFileNamesShown], fmt.Sprintf(" ほか %d 件", n-unreadableFileNamesShown)
		}
		gaps = append(gaps, fixInputGap{"patch_unavailable_overridden_from",
			fmt.Sprintf("差分を読めなかったファイルがある（%s%s）", strings.Join(names, "、"), more)})
	}
	return gaps
}

// unreadableFileNamesShown は、読み替えの理由に名前を書く、読めなかったファイルの数の上限（残りは件数だけ書く）。
const unreadableFileNamesShown = 3

// unreadableConflictFiles は、差分を上流が返さなかったファイルの名前を、現れた順に重複なく返す。
func unreadableConflictFiles(fixes []ConflictFix) []string {
	var out []string
	seen := map[string]bool{}
	for _, fx := range fixes {
		for _, f := range fx.Files {
			if f.PatchUnavailable && !seen[f.Filename] {
				seen[f.Filename] = true
				out = append(out, f.Filename)
			}
		}
	}
	return out
}

// unreadableFixFiles は、確かめる差分（衝突の解消と直しのコミット）のうち、上流が差分を返さなかったファイルの名前を、現れた順に重複なく返す。
func unreadableFixFiles(ch HeadChange) []string {
	out := unreadableConflictFiles(ch.ConflictFixes)
	seen := map[string]bool{}
	for _, n := range out {
		seen[n] = true
	}
	for _, c := range ch.FixCommits {
		for _, f := range c.Files {
			if f.PatchUnavailable && !seen[f.Filename] {
				seen[f.Filename] = true
				out = append(out, f.Filename)
			}
		}
	}
	return out
}

// j5FixResult は確かめの結果。宛先ごとの書き込みの口（j5FixWriters）が受け取る。
type j5FixResult struct {
	Scope *j5FixScope
	// Verdict は J5 の出力の判定（met が満たしたまま、not_met が問題あり、uncertain が判断できない）。
	Verdict  J5Verdict
	Reason   string
	Feedback string
	Question string
	// RunID は確かめの run の表示形（"R-<n>"）。連続の失敗の上限で判断できないと同じに扱うときは、最後に失敗した J5 の run。
	RunID string
	// LimitReached は、J5 を呼ばず、連続の失敗の上限に達したために判断できないと同じに扱ったとき真。
	LimitReached bool
}

// j5FixWriter は確かめの結果を書く口。結果を書く直前の読み直しを通ったときだけ、その書き込みのトランザクションの中で呼ばれる。
type j5FixWriter func(ctx context.Context, tx *sql.Tx, rec *activityRecorder, r *j5FixResult) error

// j5FixWriters は宛先ごとの書き込みの口。nil の口は何も書かない（統合先側・反映先側の実装が、それぞれの口を足す）。
type j5FixWriters struct {
	Integration, Reflect j5FixWriter
}

func (w j5FixWriters) forDest(d j5FixDest) j5FixWriter {
	if d == j5FixDestIntegration {
		return w.Integration
	}
	return w.Reflect
}

// j5FixCandidate は確かめ待ちの中身を持つ、終わっていない契約の実行の行。
type j5FixCandidate struct {
	ID, ChallengeID int64
	TaskID, OpID    sql.NullInt64
	Kind            string
	ChallengeStatus string
}

const j5FixCandidateSelect = `SELECT k.id, k.challenge_id, k.task_id, k.operation_id, k.kind, c.status
	FROM contract_run k JOIN challenge c ON c.id = k.challenge_id
	WHERE k.fix_pending_ref IS NOT NULL AND k.fix_pending_ref <> '' AND k.ended_at IS NULL`

func scanJ5FixCandidates(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]j5FixCandidate, error) {
	rows, err := tx.QueryContext(ctx, j5FixCandidateSelect+where+` ORDER BY k.challenge_id, k.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []j5FixCandidate
	for rows.Next() {
		var c j5FixCandidate
		if err := rows.Scan(&c.ID, &c.ChallengeID, &c.TaskID, &c.OpID, &c.Kind, &c.ChallengeStatus); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// resolveJ5FixTarget は c が確かめの対象か（宛先の条件を満たすか）を返す。完了の課題の実行は反映先宛て。それ以外は統合先宛てで、
// タスクを進めてよい（述語 taskMayProceed。別のタスクを止める保留だけが開いた対応待ちの課題を含む）ときだけ対象にする。
func resolveJ5FixTarget(ctx context.Context, tx *sql.Tx, c j5FixCandidate) (*j5FixTarget, error) {
	if Status(c.ChallengeStatus) == StatusDone {
		opID, err := j5FixReflectOperation(ctx, tx, c)
		if err != nil || opID == 0 {
			return nil, err
		}
		return &j5FixTarget{ChallengeID: c.ChallengeID, RunRowID: c.ID, Dest: j5FixDestReflect, OperationID: &opID}, nil
	}
	if c.Kind != contractRunKindTask || !c.TaskID.Valid {
		return nil, nil
	}
	tid := c.TaskID.Int64
	if may, err := taskMayProceed(ctx, tx, c.ChallengeID, tid); err != nil || !may {
		return nil, err
	}
	integ, err := challengeUsesIntegration(ctx, tx, c.ChallengeID)
	if err != nil {
		return nil, err
	}
	if integ == nil || !*integ {
		return nil, nil
	}
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM task WHERE id = ? AND challenge_id = ?`, tid, c.ChallengeID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if TaskStatus(status) != TaskStatusVerifying {
		return nil, nil
	}
	return &j5FixTarget{ChallengeID: c.ChallengeID, RunRowID: c.ID, Dest: j5FixDestIntegration, TaskID: &tid}, nil
}

// j5FixReflectOperation は、完了の課題の契約の実行 c に対応する、終わっていない（承認待ち・承認済みの）反映の操作の内部整数 ID を返す
// （無ければ 0）。対応の決め方は反映の段（loadReleaseRun）と同じ: 上げる依頼と、委譲先のフローを通らない成果物の反映の依頼は、実行に
// 結び付く操作（operation_id）。統合先を使わない課題のタスクの実行は、その実行が取り込んだ成果物の参照と同じ参照を持つ、終わっていない
// 反映の操作（taskRunImportedRef。その実行が取り込んでいない成果物の操作は選ばない）。対応する操作がちょうど 1 つのときだけ
// 対象にする（openReleaseOpsOfTaskRun。反映の段の fixEligible と同じ数え方）。確かめ待ちの中身の列は契約の実行ごとに 1 つで、どの操作の
// 中身かを持たないので、2 つ以上の操作が対応するとき（1 本の実行が複数の成果物を取り込んでいるとき）は対象にしない。
func j5FixReflectOperation(ctx context.Context, tx *sql.Tx, c j5FixCandidate) (int64, error) {
	open := func(op *operationRow) bool {
		return op.Kind == string(OperationKindRelease) && (op.State == OperationStatePending || op.State == OperationStateApproved)
	}
	switch c.Kind {
	case contractRunKindReflect:
		if !c.OpID.Valid {
			return 0, nil
		}
		op, err := loadOperationRow(ctx, tx, c.OpID.Int64)
		if errors.Is(err, ErrNotFound) {
			return 0, nil
		}
		if err != nil || op.ChallengeID != c.ChallengeID || !open(op) {
			return 0, err
		}
		return op.ID, nil
	case contractRunKindTask:
		integ, err := challengeUsesIntegration(ctx, tx, c.ChallengeID)
		if err != nil || (integ != nil && *integ) {
			return 0, err
		}
		cr, err := scanContractRun(tx.QueryRowContext(ctx, contractRunSelect+` WHERE id = ?`, c.ID))
		if err != nil {
			return 0, err
		}
		ops, err := openReleaseOpsOfTaskRun(ctx, tx, cr)
		if err != nil || len(ops) != 1 {
			return 0, err
		}
		return ops[0], nil
	}
	return 0, nil
}

// j5FixHasActiveRun は、確かめを始めてはいけない、同じ単位の終わっていない実行（run）があるか。統合先宛てはそのタスクの実行と、タスクに
// 結び付かない実行。反映先宛ては、タスクに結び付かない実行。
func j5FixHasActiveRun(ctx context.Context, tx *sql.Tx, tg j5FixTarget) (bool, error) {
	if tg.TaskID != nil {
		if active, err := taskHasActiveRun(ctx, tx, tg.ChallengeID, *tg.TaskID); err != nil || active {
			return active, err
		}
	}
	return taskLessHasActiveRun(ctx, tx, tg.ChallengeID)
}

// selectJ5FixTargets はコンフリクトの解消の確かめの対象を、課題の ID の昇順（課題の中では契約の実行の行の ID の昇順）で返す。only が非 nil なら、
// その課題（内部整数 ID）だけ。終わっていない実行を持つ単位は今は選ばない。取り込み元の食い違いで自動の対象から外す課題は、
// excluded に理由つきで返す（見直し前の J5 と同じ。only を指定した個別の操作では外さない）。
func selectJ5FixTargets(ctx context.Context, tx *sql.Tx, only *int64) (out []j5FixTarget, excluded []NotStarted, err error) {
	var cands []j5FixCandidate
	if only != nil {
		cands, err = scanJ5FixCandidates(ctx, tx, ` AND k.challenge_id = ?`, *only)
	} else {
		cands, err = scanJ5FixCandidates(ctx, tx, "")
	}
	if err != nil {
		return nil, nil, err
	}
	exclusion := map[int64]*NotStarted{}
	reported := map[int64]bool{}
	for _, c := range cands {
		if !cycleScopeAllows(ctx, c.ChallengeID) {
			continue
		}
		tg, err := resolveJ5FixTarget(ctx, tx, c)
		if err != nil {
			return nil, nil, err
		}
		if tg == nil {
			continue
		}
		active, err := j5FixHasActiveRun(ctx, tx, *tg)
		if err != nil {
			return nil, nil, err
		}
		if active {
			continue
		}
		if only == nil {
			ex, seen := exclusion[tg.ChallengeID]
			if !seen {
				if ex, err = challengeAutoExclusion(ctx, tx, tg.ChallengeID); err != nil {
					return nil, nil, err
				}
				exclusion[tg.ChallengeID] = ex
			}
			if ex != nil {
				if !reported[tg.ChallengeID] {
					reported[tg.ChallengeID] = true
					excluded = append(excluded, *ex)
				}
				continue
			}
		}
		out = append(out, *tg)
	}
	return out, excluded, nil
}

// remoteOfRepoName は宣言のリポジトリの名前 name の remote（"<owner>/<name>"）。引けなければ空。
func remoteOfRepoName(decl *ConnectorsDeclaration, name string) string {
	if decl == nil {
		return ""
	}
	for i := range decl.Repos {
		if decl.Repos[i].Name == name {
			return decl.Repos[i].Remote
		}
	}
	return ""
}

// loadJ5FixScope は tg の確かめの入力のうち、ストアから読めるものを読む。tg が対象でなくなっている（行が終わった・確かめ待ちの中身が消えた・
// 課題かタスクが対象の状態でなくなった）ときは nil。承認済みの計画が無ければ ErrValidation（引けない理由があれば *planUnavailableError）。
// 通した中身・リポジトリ・宛先のブランチが引けないときも nil（比較できないので確かめを始めない）。
func loadJ5FixScope(ctx context.Context, tx *sql.Tx, in J5AutoInput, tg j5FixTarget) (*j5FixScope, error) {
	cands, err := scanJ5FixCandidates(ctx, tx, ` AND k.id = ?`, tg.RunRowID)
	if err != nil || len(cands) != 1 {
		return nil, err
	}
	cur, err := resolveJ5FixTarget(ctx, tx, cands[0])
	if err != nil || cur == nil || cur.Dest != tg.Dest {
		return nil, err
	}
	row, err := scanContractRun(tx.QueryRowContext(ctx, contractRunSelect+` WHERE id = ?`, tg.RunRowID))
	if err != nil {
		return nil, err
	}
	ch, err := loadChallenge(ctx, tx, tg.ChallengeID)
	if err != nil {
		return nil, err
	}
	plan, gap, detail, err := lookupApprovedPlan(ctx, tx, tg.ChallengeID)
	if err != nil {
		return nil, err
	}
	if gap != planGapNone {
		if gap != planGapNoApproval {
			return nil, &planUnavailableError{Detail: detail}
		}
		return nil, fmt.Errorf("%w: the challenge has no approved plan", ErrValidation)
	}
	sc := &j5FixScope{Target: tg, Challenge: *ch, Plan: plan, PendingRef: row.FixPendingRef}

	switch tg.Dest {
	case j5FixDestIntegration:
		sc.PassedRef = row.VerifiedRef
		task, err := loadTask(ctx, tx, *tg.TaskID)
		if err != nil {
			return nil, err
		}
		sc.Task = task
		sc.Repo = remoteOfRepoName(in.Connectors, task.Repo)
		var ref sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT integration_ref FROM challenge WHERE id = ?`, tg.ChallengeID).Scan(&ref); err != nil {
			return nil, err
		}
		sc.Base = ref.String
		if task.SourceKey != "" {
			children, err := loadSourceChildren(ctx, tx, tg.ChallengeID)
			if err != nil {
				return nil, err
			}
			for i := range children {
				if children[i].ExternalKey == task.SourceKey {
					sc.Source = &children[i]
				}
			}
		}
	default:
		sc.PassedRef = row.FixVerifiedRef
		op, err := loadOperationRow(ctx, tx, *tg.OperationID)
		if err != nil {
			return nil, err
		}
		if sc.PassedRef == "" {
			if sc.PassedRef, err = latestReleaseApprovedHead(ctx, tx, op.ID); err != nil {
				return nil, err
			}
		}
		if repo, _, ok := parseReleasePullRequestRef(op.Ref.String); ok && in.Connectors != nil {
			for i := range in.Connectors.Repos {
				if strings.EqualFold(in.Connectors.Repos[i].Remote, repo) {
					sc.Repo, sc.Base = in.Connectors.Repos[i].Remote, in.Connectors.Repos[i].DefaultBranch
				}
			}
		}
	}
	if sc.PassedRef == "" || sc.PendingRef == "" || sc.Repo == "" || sc.Base == "" {
		return nil, nil
	}
	return sc, nil
}

// j5FixStillCurrent は、確かめの結果を書く直前の読み直し（書き込みのトランザクションの中）。契約の実行がまだ終わっておらず、確かめ待ちの
// 中身が確かめを始めたときと同じで、まだ対象の状態（統合先宛てはタスクを進めてよい〔述語 taskMayProceed〕・反映先宛ては課題が完了）で、反映先宛てなら対応する
// 反映の操作も同じなら真。違えば結果を捨てる。統合先宛ては、中身の識別（content_ref）も確かめ待ちの中身と同じことを確かめる。反映先宛ての
// 確かめ待ちの中身は、反映の段が上流から読んだ中身で、委譲先が言う中身の識別（content_ref）とは別に動くので、content_ref は条件にしない。
func j5FixStillCurrent(ctx context.Context, tx *sql.Tx, sc *j5FixScope) (bool, error) {
	var contentRef, pending sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT content_ref, fix_pending_ref FROM contract_run WHERE id = ? AND ended_at IS NULL`,
		sc.Target.RunRowID).Scan(&contentRef, &pending)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !pending.Valid || pending.String != sc.PendingRef {
		return false, nil
	}
	if sc.Target.Dest == j5FixDestIntegration && (!contentRef.Valid || contentRef.String != sc.PendingRef) {
		return false, nil
	}
	cands, err := scanJ5FixCandidates(ctx, tx, ` AND k.id = ?`, sc.Target.RunRowID)
	if err != nil || len(cands) != 1 {
		return false, err
	}
	cur, err := resolveJ5FixTarget(ctx, tx, cands[0])
	if err != nil || cur == nil || cur.Dest != sc.Target.Dest {
		return false, err
	}
	if sc.Target.OperationID != nil && (cur.OperationID == nil || *cur.OperationID != *sc.Target.OperationID) {
		return false, nil
	}
	return true, nil
}

// formatExpectedScenes は「完了したら見えるもの」の本文（課題の予想を優先し、無ければ承認済みの計画の構造化した出力のもの）。
func formatExpectedScenes(ch Challenge, plan approvedPlan) string {
	var sp j2RawOutput
	if plan.HasSpec {
		_ = json.Unmarshal([]byte(plan.Spec), &sp)
	}
	expected := ch.Expected
	if len(expected) == 0 {
		expected = sp.Expected
	}
	if len(expected) == 0 {
		return "（記録なし）"
	}
	var b strings.Builder
	for _, e := range expected {
		fmt.Fprintf(&b, "- %s（変更前: %s → 変更後: %s）\n", e.Scene, e.Before, e.After)
	}
	return strings.TrimRight(b.String(), "\n")
}

// formatConflictFixes は区画「コンフリクトの解消の差分」の本文。取り込みのマージのコミットごとに、両方の親と違う形になったファイルの名前と、通した中身の側の
// 親からの差分を書く。差分を上流が返さなかったファイルは、名前と、差分を読めなかった旨を書く。上限を超えた分は切り、切ったことを書き、truncated を真にして返す。
func formatConflictFixes(fixes []ConflictFix) (content string, truncated bool) {
	return limitFixDiff(conflictFixBlocks(fixes))
}

// limitFixDiff は差分のブロックを区画の本文へまとめ、上限（maxPullRequestDiffBytes。ちょうどは切らない）で切る。切ったときは注記を足して truncated を真にする。
func limitFixDiff(blocks []string) (content string, truncated bool) {
	content, omitted := formatPullRequestDiffs(blocks)
	if omitted > 0 {
		content += fmt.Sprintf("\n\n（差分は合計 %d バイトあり、先頭の %d バイトまでを入れて残りを省略した）", omitted, maxPullRequestDiffBytes)
	}
	return content, omitted > 0
}

// conflictFixBlocks は取り込みのマージのコミットごとの差分のブロック（直したファイルが無いマージは出さない）。
func conflictFixBlocks(fixes []ConflictFix) []string {
	var blocks []string
	for _, fx := range fixes {
		if len(fx.Files) == 0 {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "取り込みのマージのコミット: %s\n両方の親と違う形になったファイルと、通した中身の側の親からの差分:", fx.MergeCommit)
		for _, f := range fx.Files {
			if f.PatchUnavailable {
				fmt.Fprintf(&b, "\n\nファイル: %s\n（差分は上流が返さなかったので、読めなかった）", f.Filename)
				continue
			}
			fmt.Fprintf(&b, "\n\nファイル: %s\n%s", f.Filename, f.Patch)
		}
		blocks = append(blocks, b.String())
	}
	return blocks
}

// fixCheckSections は確かめの入力（データの区画）を組み立てる。diff は区画「コンフリクトの解消の差分」の本文（formatConflictFixes）。checkoutNote は作業ディレクトリの注記。
func fixCheckSections(sc *j5FixScope, diff, checkoutNote string, memoryIndex []JudgmentDataSection) []JudgmentDataSection {
	ch := sc.Challenge
	urgency, priority := "", ""
	if ch.Urgency != nil {
		urgency = string(*ch.Urgency)
	}
	if ch.Priority != nil {
		priority = string(*ch.Priority)
	}
	criteria, origin := "", ""
	if sc.Task != nil {
		criteria, origin = sc.Task.DoneCriteria, "タスクの完了条件"
	} else {
		criteria, origin = formatExpectedScenes(ch, sc.Plan), "計画の「完了したら見えるもの」"
		if list, err := loadPlanAcceptanceCriteria(sc.Plan.Spec); err == nil && list != nil {
			var b strings.Builder
			b.WriteString(criteria + "\n\n計画の受入基準:")
			for _, it := range list.Items {
				fmt.Fprintf(&b, "\n- %s: %s", it.ID, it.Text)
			}
			criteria, origin = b.String(), "計画の「完了したら見えるもの」と受入基準"
		}
	}
	sections := []JudgmentDataSection{
		{Label: "課題", Content: fmt.Sprintf("タイトル: %s\n\n説明:\n%s\n\n緊急度: %s\n優先度: %s\n起票者: %s",
			ch.Title, ch.Description, urgency, priority, ch.Reporter)},
		{Label: "達成条件", Content: criteria + "\n\n（出所: " + origin + "）"},
		{Label: labelFixModeSection, Content: j5FixModeNote},
	}
	checkFix := sc.Change.Kind == HeadChangeFixCommits
	if checkFix {
		sections[2].Content = j5FixCheckModeNote
	}
	if sc.Task != nil {
		sections = append(sections, JudgmentDataSection{Label: labelTaskSection, Content: formatTaskSection(*sc.Task)})
	}
	if sc.Source != nil {
		sections = append(sections, JudgmentDataSection{Label: labelTaskSourceSection, Content: formatTaskSourceSection(*sc.Source)})
	}
	diffLabel := labelFixDiffSection
	if checkFix {
		diffLabel = labelFixCheckDiffSection
	}
	sections = append(sections,
		JudgmentDataSection{Label: labelFixPassedSection, Content: sc.PassedRef},
		JudgmentDataSection{Label: labelFixPendingSection, Content: sc.PendingRef},
		JudgmentDataSection{Label: diffLabel, Content: diff},
	)
	if checkFix {
		sections = append(sections, fixRecordSections(sc.FixRecords)...)
	}
	if checkoutNote != "" {
		sections = append(sections, JudgmentDataSection{Label: labelFixCheckoutNotice, Content: checkoutNote})
	}
	return append(sections, memoryIndex...)
}

// verifyFixTarget はコンフリクトの解消の確かめ 1 件を実行する。対象でなくなっていれば ErrInvalidTransition、同じ単位に終わっていない実行があれば
// ErrRunInProgress、承認済みの計画が無ければ ErrValidation（または *planUnavailableError）を返す。変わり方がコンフリクトの解消ありでない（比較の口が
// 無い・判定できない・取り込みだけ・関係のない変更あり）ときは、run を作らず、列も変えずに (nil, nil, nil)。
func (s *Store) verifyFixTarget(ctx context.Context, in J5AutoInput, jc *JudgmentCycle, tg j5FixTarget) (*JudgmentAutoItem, *NotStarted, error) {
	chID := formatChallengeID(tg.ChallengeID)
	if jc != nil && jc.RateLimited() {
		return nil, &NotStarted{ChallengeID: chID, Reason: NotStartedRateLimited}, nil
	}
	var scope *j5FixScope
	var active bool
	if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		if scope, err = loadJ5FixScope(ctx, tx, in, tg); err != nil || scope == nil {
			return err
		}
		active, err = j5FixHasActiveRun(ctx, tx, tg)
		return err
	})); err != nil {
		return nil, nil, err
	}
	if scope == nil {
		return nil, nil, ErrInvalidTransition
	}
	if active {
		return nil, nil, ErrRunInProgress // 上流の取得や予算の評価より先に（取り違えない）
	}
	// 通した中身から確かめ待ちの中身への変わり方を、上流の比較の口で自分で読み直す（委譲先の申告は使わない）。
	if in.Compare == nil {
		return nil, nil, nil
	}
	// 反映先宛てで、最後の承認より後に「直す」と答えた記録があるときは、普通のコミット（検査の失敗の直し）も確かめる。
	classify := ClassifyHeadChange
	if tg.Dest == j5FixDestReflect && tg.OperationID != nil {
		records, err := s.releaseFixRecords(ctx, *tg.OperationID)
		if err != nil {
			return nil, nil, err
		}
		if len(records) > 0 {
			classify, scope.FixRecords = ClassifyHeadChangeWithFixes, records
		}
	}
	scope.Change = classify(context.WithoutCancel(ctx), in.Compare, scope.Repo, scope.Base, scope.PassedRef, scope.PendingRef)
	if move := classifyContentMove(scope.Change); move != contentMoveConflictFix && move != contentMoveCheckFix {
		return nil, nil, nil
	}

	// J5 の呼び出しが連続の失敗の上限に達していれば、呼ばずに、判断できないと同じに扱う。
	var hit *judgmentLimitHit
	if err := classifyReadWriteErr(s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		hit, err = loadJudgmentLimitHit(ctx, tx, tg.ChallengeID, scope.Challenge.Version, JudgmentJ5, judgmentFailureLimit(in.AgentDecl))
		return err
	})); err != nil {
		return nil, nil, err
	}
	if hit != nil {
		_, err := s.applyJ5Fix(ctx, hit.Last.ID, scope, &j5FixResult{
			Verdict: J5VerdictUncertain, LimitReached: true,
			Reason:   fmt.Sprintf("判断点 J5 の連続失敗の上限に達した（連続失敗: %d 回、上限: %d）", hit.Count, hit.Limit),
			Question: judgmentLimitQuestion(hit),
		})
		return nil, nil, err
	}

	j5Budget := in.AgentDecl.JudgmentBudgetFor(JudgmentJ5)
	if err := s.checkCycleBudget(ctx, in.CycleID, j5Budget); err != nil {
		if reason, ok := cycleRefusal(err); ok && jc != nil {
			return nil, &NotStarted{ChallengeID: chID, Reason: reason}, nil
		}
		return nil, nil, err
	}

	// 作業ディレクトリは、確かめ待ちの中身を取り出した一時の作業ツリー。取り出せなければ確かめを始めない。
	co, reason, err := s.checkoutJ5Commit(ctx, in, scope.Repo, scope.PendingRef)
	if err != nil {
		return nil, &NotStarted{ChallengeID: chID, Reason: NotStartedUpstreamFetchFailed, Detail: err.Error()}, nil
	}
	if reason != "" {
		// 取り出せなかったときは、J5 を呼ばない（ワークスペースを作業ディレクトリにして続けると、関係のない中身を見て満たしたと答えうる）。
		// run も作らず列も変えない。次のサイクルで、もう一度試す。
		return nil, &NotStarted{ChallengeID: chID, Reason: NotStartedUpstreamFetchFailed,
			Detail: fmt.Sprintf("確かめ待ちの中身（%s）を取り出せなかった（%s）", scope.PendingRef, reason)}, nil
	}
	head := &j5Head{git: in.HeadGit, WorkDir: co.WorkDir, clone: co.clone, ref: co.ref}
	defer head.remove(ctx)
	note := fmt.Sprintf("作業ディレクトリは、確かめ待ちの中身（%s）を取り出した作業ツリーである。", scope.PendingRef)

	var diff string
	var truncated bool
	if scope.Change.Kind == HeadChangeFixCommits {
		diff, truncated = formatCheckFixDiff(scope.Change)
	} else {
		diff, truncated = formatConflictFixes(scope.Change.ConflictFixes)
	}
	scope.DiffTruncated = truncated
	scope.UnreadableFiles = unreadableFixFiles(scope.Change)

	planVersion := int64(scope.Plan.Version)
	runIn := RunJudgmentInput{
		ChallengeID:  chID,
		Judgment:     JudgmentJ5,
		MaxBudgetUSD: j5Budget,
		TimeoutSec:   in.AgentDecl.TimeoutSec.Judgment,
		Sections:     fixCheckSections(scope, diff, note, memoryIndexSections(s.workspace, in.AgentDecl)),
		OutputSchema: j5OutputSchema(),
		Invoker:      in.Invoker,
		PlanVersion:  &planVersion,
		WorkDir:      head.WorkDir,
		TaskID:       tg.TaskID, // 統合先宛てはそのタスクの実行。反映先宛ては nil（課題の実行）
	}
	res, notStarted, err := s.runJ5Correctable(ctx, in, jc, runIn, 0, false, nil, func(ctx context.Context, tx *sql.Tx) (bool, error) {
		return j5FixStillCurrent(ctx, tx, scope)
	})
	if err != nil || notStarted != nil || res == nil {
		return nil, notStarted, err
	}
	item := &JudgmentAutoItem{ChallengeID: res.ChallengeID, RunID: res.RunID, Result: res.Result}
	if res.Result == RunResultSucceeded {
		item.Outcome, item.Status, item.Result, err = s.finalizeJ5FixOutput(ctx, res.RunID, scope, res.StructuredOutput)
		if err != nil {
			return nil, nil, err
		}
	}
	return item, nil, nil
}

// finalizeJ5FixOutput は run が succeeded のときに、確かめの出力を検査し直して振り分ける。検査に落ちたら run の結果を invalid_output にし、
// 何も書かない。書かなかった（直前の読み直しで対象が変わっていた）ときは status が nil。status は書いた後の課題の状態（確かめは課題の状態を動かさない）。
func (s *Store) finalizeJ5FixOutput(ctx context.Context, runIDDisplay string, scope *j5FixScope, structured []byte) (outcome string, status *string, result RunResult, err error) {
	v, ok := validateJ5Output(structured)
	if !ok {
		if err := s.invalidateRunOutput(ctx, runIDDisplay); err != nil {
			return "", nil, "", err
		}
		return "", nil, RunResultInvalidOutput, nil
	}
	r := &j5FixResult{Verdict: v.Verdict, Reason: v.Reason}
	if v.Feedback != nil {
		r.Feedback = *v.Feedback
	}
	if v.Question != nil {
		r.Question = *v.Question
	}
	if gaps := scope.inputGaps(); len(gaps) > 0 && r.Verdict == J5VerdictMet {
		// 入力に、差分が入りきらなかった分がある（上限で切られた・上流が差分を返さなかったファイルがある）。判断点は、確かめ待ちの中身の作業ツリーに、
		// 落ちた分の差分を作り直せないので、「満たした」を通さず、判断できないと同じに扱う。
		reasons := make([]string, len(gaps))
		for i, g := range gaps {
			reasons[i] = g.Reason
		}
		joined := strings.Join(reasons, "。また、")
		r.Verdict = J5VerdictUncertain
		r.Reason = fmt.Sprintf("%s。そのため、判断点が「満たした」と答えたが通さなかった（%s）", joined, v.Reason)
		r.Question = fmt.Sprintf("%s。判断点が全体を確かめられなかった。検証か承認をやり直すか。", joined)
		if err := s.recordFixOverride(ctx, runIDDisplay, structured, r, gaps); err != nil {
			return "", nil, "", err
		}
	}
	mapped, err := s.applyJ5Fix(ctx, runIDDisplay, scope, r)
	if err != nil {
		return "", nil, "", err
	}
	outcome = string(r.Verdict)
	if !mapped {
		return outcome, nil, RunResultSucceeded, nil
	}
	st := string(scope.Challenge.Status)
	return outcome, &st, RunResultSucceeded, nil
}

// recordFixOverride は、差分が入りきらなかったので「満たした」を判断できないへ読み替えたことを、run の保存済みの出力へ残す（読み替えた理由と、当たった理由ごとの
// キーに判断点の元の判定、元の出力そのもの。run の履歴を読む人が、満たしたのに通っていない形を見ないため。両方が当たれば両方のキーを残す）。
func (s *Store) recordFixOverride(ctx context.Context, runIDDisplay string, structured []byte, r *j5FixResult, gaps []fixInputGap) error {
	rid, ok := parseRunID(runIDDisplay)
	if !ok {
		return ErrValidation
	}
	m := map[string]any{
		"verdict":   string(r.Verdict),
		"reason":    r.Reason,
		"question":  r.Question,
		"j5_output": json.RawMessage(structured),
	}
	for _, g := range gaps {
		m[g.Key] = string(J5VerdictMet)
	}
	out, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return classifyReadWriteErr(s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE run SET output = ? WHERE id = ?`, string(out), rid)
		return err
	}))
}

// applyJ5Fix は確かめの結果 r を、書く直前の読み直し（j5FixStillCurrent）を通したときだけ、宛先ごとの書き込みの口へ振り分ける。
// 読み直しで対象が変わっていれば何も書かず mapped=false。
func (s *Store) applyJ5Fix(ctx context.Context, runIDDisplay string, scope *j5FixScope, r *j5FixResult) (mapped bool, err error) {
	runInt, ok := parseRunID(runIDDisplay)
	if !ok {
		return false, ErrValidation
	}
	actor, err := s.resolveActor()
	if err != nil {
		return false, err
	}
	r.Scope, r.RunID = scope, runIDDisplay
	err = s.mutateAsRun(context.WithoutCancel(ctx), actor, ChannelInvoker, VerificationNone, &runInt, func(tx *sql.Tx, rec *activityRecorder) error {
		cur, err := j5FixStillCurrent(ctx, tx, scope)
		if err != nil || !cur {
			return err
		}
		mapped = true
		if write := s.fixWriters.forDest(scope.Target.Dest); write != nil {
			return write(ctx, tx, rec, r)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return mapped, nil
}
