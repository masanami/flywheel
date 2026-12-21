package core

// このファイルは承認済みの release の実行（docs/features/m4.5-learning-and-self-improvement.md
// §承認済みの release の実行・§実行できないときの扱い・§IF / API「実行の判定の順（S1）」）の
// 公開 API と判定の順を持つ。実行は決定的で、LLM を呼ばない（claude を起動しない）。
//
// 1 件の流れ:
//
//	① 操作を読む（release で approved でなければ not_executable）
//	② 止まった試行を interrupted で閉じ、新しい試行を始める（終了していない試行が生きていれば in_progress）
//	③ 成果物を上流から読んで確かめ、道を選ぶ（GitHub の読み取りだけ。flywheel は反映先へ入れない）
//	④ 結果に応じて試行を閉じる（実行済み・取り消しは release_exec_write.go の 1 トランザクションの関数）。
//	   2 回目からの waiting_outside は、開いた試行の行を消して始めなかった理由で返す

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// ReleaseExecTrigger は実行の契機（作業ログの after の trigger）。
const (
	ReleaseExecTriggerOpExec = "op exec"
	ReleaseExecTriggerCycle  = "cycle"
)

// NotStartedInProgress は、同じ操作の実行の試行が終わっておらず飛ばしたことを表す
// （詳細は終わっていない試行の ID）。
const NotStartedInProgress NotStartedReason = "in_progress"

// NotStartedNotExecutable は、release 以外、または状態が approved でない操作を外部を呼ばずに
// 飛ばしたことを表す（詳細は `kind=<種類> state=<状態>`）。
const NotStartedNotExecutable NotStartedReason = "not_executable"

// NotStartedWaitingOutside は、直前の試行の結果が waiting_outside の反映の操作が、もう一度
// flywheel の外での反映を待つことになり、試行の行を増やさず飛ばしたことを表す。
const NotStartedWaitingOutside NotStartedReason = "waiting_outside"

// NotStartedDependency は、依存先に満たされていないものがあり委譲を起動しなかったことを表す
// （S2。Detail は満たされていない依存先の ID を昇順に "," で連ねた文字列）。
const NotStartedDependency NotStartedReason = "dependency"

// releaseAttemptStaleAfter は、終了していない試行を、プロセスの有無によらず止まったとみなす経過時間。
// ちょうどこの時間は止まったに含めない。
const releaseAttemptStaleAfter = 15 * time.Minute

// ReleaseExecOptions は ExecuteReleases の入力。Checks・Connectors は必須
// （どれかが nil なら ErrValidation）。
type ReleaseExecOptions struct {
	// Checks は PR の状態・チェックの読み取り（GET だけ）。UpstreamCommitChecksSource も実装していれば、承認した head のチェックの有無の確認に使う（ラップする値はこれも通すこと）。
	Checks UpstreamCheckSource
	// Compare は、PR の head が承認の head から動いたとき、動いた中身が既定ブランチの取り込みだけかを判定するための比較の取得
	// （GET だけ）。nil なら、その判定をしない（承認待ちの release の片付けのうち、反映先へ入っていた〔マージ済み〕ものを閉じる処理は動く）。
	Compare UpstreamCompareSource
	// Connectors は PR のリポジトリ・既定ブランチを引く宣言。
	Connectors *ConnectorsDeclaration
	// Agent は failure_limit と、契約のコマンドの時間の上限の出どころ。nil なら既定値。
	Agent *AgentDeclaration
	// Contract は契約のコマンド（status・resume）の起動。課題に対応する契約の実行があるときに使う（nil なら読めなかったものとして扱う）。
	Contract ContractClient
	// CycleID は発生に持たせる周の ID（"Y-<n>"）。空なら周を持たない（NULL）。形式不正は ErrValidation。
	CycleID string
	// cycleID は ExecuteReleases が CycleID を解釈した内部整数 ID。
	cycleID *int64
	// ChallengeID（"C-<n>"）が空でなければ、ids を指定しない呼び出しでも、その課題の承認済みで未実行の release だけを実行し、
	// 承認待ちの release の片付けはしない（他の課題の release を閉じたり、課題を戻したりしない）。ids と同時の指定は ErrValidation、
	// 形式不正・存在しない課題は ErrNotFound。
	ChallengeID string
	// Trigger は作業ログの契機（ReleaseExecTrigger*）。空なら ReleaseExecTriggerOpExec。
	Trigger string
	// Now は現在時刻。nil ならストアの時計（テストから与えられる）。
	Now func() time.Time
	// PID・Host は試行に記録する値。0・空ならこのプロセスの値。
	PID  int64
	Host string
	// Judgment が非 nil で、Agent の supervisor が真なら、上げる依頼が検査の失敗の待ち（fix・rerun を選べる待ち）に居るとき、操作の問いを立てる前に
	// スーパーバイザーが先に答える（release_supervisor.go）。CycleID が空のときは呼ばない（対処の記録は周に結び付く）。JudgmentCycle は周の判断の束（無ければ nil）。
	Judgment      JudgmentInvoker
	JudgmentCycle *JudgmentCycle
}

// ReleaseExecItem は実行を試みた release 1 件の結果。
type ReleaseExecItem struct {
	OperationID         string
	ChallengeID         string
	Result              ExecutionResult
	ApprovedHead        string
	ObservedHead        string
	MergeCommit         string
	ConsecutiveFailures int
	// Route は反映の依頼の経路（ReleaseRouteWaitingRun・ReleaseRouteReflectRequest・ReleaseRouteOutside）。対応する契約の実行が無い・
	// 対応しない実行を待つときは空。
	Route string
	// WaitNotResolving は、Result が waiting_checks で、待っても解けない待ち（承認した head のチェックが読めない・読む手段が無い）のとき真。
	// 回りの終わりの数えはこの待ちをチェック待ちに数えない。出力の形には出さない。
	WaitNotResolving bool
}

// ReleaseRouteOutside は、flywheel の外で反映先へ入るのを待っている反映の経路（route の値）。
const ReleaseRouteOutside = "outside"

// ReleaseTidyAction は承認待ちの release の片付けで行ったこと。
type ReleaseTidyAction string

const (
	// ReleaseTidyClosed は、PR がマージ済みの承認待ちの release を closed にしたこと。
	ReleaseTidyClosed ReleaseTidyAction = "closed"
	// ReleaseTidyReopened は、検証の後に中身が変わった PR の release を置き換え、完了の課題を検証中へ戻したこと。
	ReleaseTidyReopened ReleaseTidyAction = "reopened"
	// ReleaseTidyNeedsHuman は、完了の課題の release の PR の head が検証の後に動いたが、取り込みだけとも中身の変更とも
	// 確かめられず（比較の打ち切り・head 無し等）、人間待ちにしたこと。何も書かない。人が承認するか検証中へ戻すかを選ぶ。
	ReleaseTidyNeedsHuman ReleaseTidyAction = "needs_human"
	// ReleaseTidySkipped は、完了の課題を検証中へ戻す前の読みで、終わっていないタスクの契約の実行が running か読めなかったため、
	// その課題を飛ばしたこと（課題は完了のまま。次の反映の段でやり直す）。
	ReleaseTidySkipped ReleaseTidyAction = "skipped"
)

// ReleaseTidyItem は承認待ちの release の片付け 1 件の結果。
type ReleaseTidyItem struct {
	OperationID string
	ChallengeID string
	Action      ReleaseTidyAction
	// ClosedReason は Action が closed のときの閉じた理由。
	ClosedReason ClosedReason
	// ReopenReason・NewOperationID は Action が reopened のときの戻した理由と新しい release。
	ReopenReason   ReopenReason
	NewOperationID string
	// WaitReason は Action が needs_human のとき・skipped のときの、判定できなかった理由。
	WaitReason string
	// CancelNote は Action が closed のとき、対応する契約の実行を取り消せなかった（読めなかった）理由（取り消せたか不要なら空）。
	CancelNote string
}

// PartialReleaseError は release の段が途中でエラーになったとき、それまでに実行済みの結果（マージ済みの
// release 等）を運ぶ。Unwrap で元のエラーを返すので errors.Is の判定は変わらない。
type PartialReleaseError struct {
	Err   error
	Items []ReleaseExecItem
}

func (e *PartialReleaseError) Error() string { return e.Err.Error() }
func (e *PartialReleaseError) Unwrap() error { return e.Err }

// ReleaseExecResult は ExecuteReleases の結果。
type ReleaseExecResult struct {
	Items      []ReleaseExecItem
	NotStarted []NotStarted
	// Tidied は承認待ちの release の片付け（ids を指定しない呼び出しだけ）の結果。
	Tidied []ReleaseTidyItem
}

// ListExecutableReleases は状態が approved の release の ID を、ID の昇順に返す。
func (s *Store) ListExecutableReleases(ctx context.Context) ([]string, error) {
	return s.listExecutableReleases(ctx, nil)
}

// listExecutableReleases は ListExecutableReleases の本体。challengeID が nil でなければ、その課題の release だけに絞る。
func (s *Store) listExecutableReleases(ctx context.Context, challengeID *int64) ([]string, error) {
	var out []string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		q := `SELECT id FROM operation WHERE kind = 'release' AND state = ?` + cycleScopeWhere(ctx, "challenge_id")
		args := []any{string(OperationStateApproved)}
		if challengeID != nil {
			q += ` AND challenge_id = ?`
			args = append(args, *challengeID)
		}
		rows, err := tx.QueryContext(ctx, q+` ORDER BY id ASC`, args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out = append(out, formatOperationID(id))
		}
		return rows.Err()
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// ExecuteReleases は ids の操作を ID の昇順に実行する。ids が空なら承認済みで未実行の release
// すべて。存在しない ID（形式不正を含む）は何も実行せず ErrNotFound。実行は課題の状態を変えない。
func (s *Store) ExecuteReleases(ctx context.Context, ids []string, opts ReleaseExecOptions) (*ReleaseExecResult, error) {
	if opts.Checks == nil || opts.Connectors == nil {
		return nil, ErrValidation
	}
	if opts.Trigger == "" {
		opts.Trigger = ReleaseExecTriggerOpExec
	}
	if opts.Trigger != ReleaseExecTriggerOpExec && opts.Trigger != ReleaseExecTriggerCycle {
		return nil, ErrValidation
	}

	if opts.CycleID != "" {
		n, ok := parseCycleID(opts.CycleID)
		if !ok {
			return nil, ErrValidation
		}
		opts.cycleID = &n
	}

	// ids も課題も指定しない呼び出し（周の release の段・`op exec` の指定なし）だけ、承認待ちの release の片付けも行う。
	sweepPending := len(ids) == 0 && opts.ChallengeID == ""
	var opIDs []int64
	if opts.ChallengeID != "" {
		if len(ids) > 0 {
			return nil, ErrValidation
		}
		cid, ok := parseChallengeID(opts.ChallengeID)
		if !ok {
			return nil, ErrNotFound
		}
		if err := s.db.Read(ctx, func(tx *sql.Tx) error {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM challenge WHERE id = ?`, cid).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return ErrNotFound
			}
			return nil
		}); err != nil {
			return nil, classifyReadWriteErr(err)
		}
		listed, err := s.listExecutableReleases(ctx, &cid)
		if err != nil {
			return nil, err
		}
		ids = listed
	} else if len(ids) == 0 {
		listed, err := s.ListExecutableReleases(ctx)
		if err != nil {
			return nil, err
		}
		ids = listed
		if cycleScopeRestricted(ctx) {
			monitors, err := s.listReleaseMonitors(ctx)
			if err != nil {
				return nil, err
			}
			ids = append(ids, monitors...)
		}
	}
	for _, id := range ids {
		n, ok := parseOperationID(id)
		if !ok {
			return nil, ErrNotFound
		}
		opIDs = append(opIDs, n)
	}
	sort.Slice(opIDs, func(i, j int) bool { return opIDs[i] < opIDs[j] })
	// 存在の確認は、何も実行する前に済ませる（周の ID も。無いと発生の挿入が外部キーで失敗し、
	// 反映の依頼や「入れてよい」を返した後に取り消しの記録だけが残らなくなる）。
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		if opts.cycleID != nil {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cycle WHERE id = ?`, *opts.cycleID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return ErrValidation
			}
		}
		for _, id := range opIDs {
			if _, err := loadOperationRow(ctx, tx, id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, classifyReadWriteErr(err)
	}

	// 承認が取り消された・課題が完了から戻された・取り下げられた反映の操作の、開いている問いを閉じる。
	if err := s.closeStaleOperationQuestions(ctx, s.currentTime()); err != nil {
		return nil, err
	}
	res := &ReleaseExecResult{Items: []ReleaseExecItem{}, NotStarted: []NotStarted{}, Tidied: []ReleaseTidyItem{}}
	// 承認待ちの release の片付けは、実行より先に行う（実行で取り消した・置き換えた release を同じ呼び出しで読み直さない）。
	if sweepPending {
		tidied, err := s.tidyPendingReleases(ctx, opts)
		res.Tidied = append(res.Tidied, tidied...)
		if err != nil {
			return res, err
		}
	}
	seen := map[int64]bool{}
	for _, id := range opIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		item, ns, err := s.executeRelease(ctx, id, opts)
		if errors.Is(err, ErrConflict) || errors.Is(err, errExecutionNotOpen) {
			// 試行を始める前に別の呼び出しが同じ操作・試行を変えた。この release は飛ばして続ける。
			// detail には、その時点で開いている試行の ID を入れる（無ければ出さない）。
			cid, detail := "", ""
			_ = s.db.Read(ctx, func(tx *sql.Tx) error {
				if r, e := loadOperationRow(ctx, tx, id); e == nil {
					cid = formatChallengeID(r.ChallengeID)
				}
				if cur, e := latestOperationExecution(ctx, tx, id); e == nil && cur != nil && cur.open() {
					detail = fmt.Sprintf("%d", cur.ID)
				}
				return nil
			})
			res.NotStarted = append(res.NotStarted, NotStarted{ChallengeID: cid, OperationID: formatOperationID(id), Reason: NotStartedInProgress, Detail: detail})
			continue
		}
		if err != nil {
			return res, err
		}
		if ns != nil {
			res.NotStarted = append(res.NotStarted, *ns)
		}
		if item != nil {
			res.Items = append(res.Items, *item)
		}
	}
	return res, nil
}

// releaseJudgment は成果物の確認と道の選択の結果。
type releaseJudgment struct {
	result       ExecutionResult
	observedHead string
	mergeCommit  string
	detail       string
	// waitNotResolving は、waiting_checks のうち、待ってもチェックが進んでも解けない待ち（承認した head のチェックが読めない・読む手段が無い・
	// 取り込みで動いた中身のチェックが上限を超えても始まらない）のとき真。
	waitNotResolving bool
	// route は試行の route（空は null）。
	route string
	// landDeliveredRunID が 0 でないとき、結果を書く書き込みで、その契約の実行の「入れてよい」が届いた記録（land_delivered）を真にする。
	landDeliveredRunID int64
	// run は反映の操作の課題の終わっていない契約の実行（judgeRelease が入れる。無ければ nil）。cancelNote は、連続の回数の上限で取り消すとき、
	// 対応する反映の依頼を取り消した結果の文（試行の記録の詳細に足す）。
	run        *releaseRun
	cancelNote string
	// fixPendingRef が空でないとき、結果（waiting_fix_check）を書く書き込みで、対応する契約の実行（run）の確かめ待ちの中身をこの値にする
	// （コンフリクトの解消の確かめ。承認は取り消さない）。clearFixRejected が真のとき、同じ書き込みで、その実行の確かめが通らなかった中身を消す
	// （いまの中身が通らなかった中身と違うので、起点から見分け直した）。
	// clearFixPending が真のとき（見分けの結果がコンフリクトの解消ありでないのに確かめ待ちの中身が残っている）、同じ書き込みで確かめ待ちの中身を消す。
	fixPendingRef    string
	clearFixRejected bool
	clearFixPending  bool
}

func (s *Store) executeRelease(ctx context.Context, opID int64, opts ReleaseExecOptions) (*ReleaseExecItem, *NotStarted, error) {
	now := opts.Now
	if now == nil {
		now = s.currentTime
	}
	host := opts.Host
	if host == "" {
		h, err := os.Hostname()
		if err != nil || h == "" {
			h = "unknown"
		}
		host = h
	}
	pid := opts.PID
	if pid <= 0 {
		pid = int64(os.Getpid())
	}

	actor, err := s.resolveActor()
	if err != nil {
		return nil, nil, err
	}

	var (
		row          *operationRow
		attempt      *operationExecutionRow
		notStarted   *NotStarted
		approvedRow  string
		prevResult   ExecutionResult
		prevObserved string
	)
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		r, err := loadOperationRow(ctx, tx, opID)
		if err != nil {
			return err
		}
		row = r
		cid := formatChallengeID(r.ChallengeID)
		if r.Kind != string(OperationKindRelease) || r.State != OperationStateApproved {
			notStarted = &NotStarted{ChallengeID: cid, OperationID: formatOperationID(opID), Reason: NotStartedNotExecutable,
				Detail: fmt.Sprintf("kind=%s state=%s", r.Kind, r.State)}
			return nil
		}
		at := now()
		if open, err := latestOperationExecution(ctx, tx, opID); err != nil {
			return err
		} else if open != nil && open.open() {
			if !releaseAttemptStale(open, at) {
				notStarted = &NotStarted{ChallengeID: cid, OperationID: formatOperationID(opID), Reason: NotStartedInProgress,
					Detail: fmt.Sprintf("%d", open.ID)}
				return nil
			}
			if err := closeOperationExecution(ctx, tx, open.ID, closeOperationExecutionInput{EndedAt: at, Result: ExecutionResultInterrupted}); err != nil {
				return err
			}
		}
		head, err := latestReleaseApprovedHead(ctx, tx, opID)
		if err != nil {
			return err
		}
		approvedRow = head
		if prevResult, prevObserved, err = lastDecidedExecution(ctx, tx, opID); err != nil {
			return err
		}
		attempt, err = beginOperationExecution(ctx, tx, opID, beginOperationExecutionInput{StartedAt: at, ApprovedHead: head, PID: pid, Host: host})
		if errors.Is(err, errActiveExecutionExists) {
			// 別のプロセスが先に試行を始めた。
			attempt = nil
			detail := ""
			if cur, lerr := latestOperationExecution(ctx, tx, opID); lerr == nil && cur != nil && cur.open() {
				detail = fmt.Sprintf("%d", cur.ID)
			}
			notStarted = &NotStarted{ChallengeID: cid, OperationID: formatOperationID(opID), Reason: NotStartedInProgress, Detail: detail}
			return nil
		}
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, nil, err
	}
	if notStarted != nil || attempt == nil {
		return nil, notStarted, nil
	}

	j, err := s.judgeRelease(ctx, row, approvedRow, opts)
	var notStartedErr *releaseNotStartedError
	if errors.As(err, &notStartedErr) {
		// 同時に走らせる数・サイクルの費用の上限で、反映の依頼を始めなかった。開いた試行の行を消して（試行の行を増やさない）、承認を保つ。
		if derr := s.db.Write(ctx, func(tx *sql.Tx) error { return deleteOpenOperationExecution(ctx, tx, attempt.ID) }); classifyReadWriteErr(derr) != nil {
			s.abandonReleaseAttempt(ctx, attempt.ID, now(), err)
		}
		return nil, &NotStarted{ChallengeID: formatChallengeID(row.ChallengeID), OperationID: formatOperationID(opID), Reason: notStartedErr.reason}, nil
	}
	if errors.Is(err, errReleaseContractBusy) {
		// 契約のコマンドを呼ぶための実行の記録を作れない。開いた試行の行を消して（試行の行を増やさない）、次の反映の段でやり直す。
		detail := ""
		_ = s.db.Read(ctx, func(tx *sql.Tx) error {
			if a, e := loadActiveRunByChallengeID(ctx, tx, row.ChallengeID); e == nil && a != nil {
				detail = a.ID
			}
			return nil
		})
		if derr := s.db.Write(ctx, func(tx *sql.Tx) error { return deleteOpenOperationExecution(ctx, tx, attempt.ID) }); classifyReadWriteErr(derr) != nil {
			s.abandonReleaseAttempt(ctx, attempt.ID, now(), err)
		}
		return nil, &NotStarted{ChallengeID: formatChallengeID(row.ChallengeID), OperationID: formatOperationID(opID), Reason: NotStartedInProgress, Detail: detail}, nil
	}
	if errors.Is(err, ErrConflict) {
		s.abandonReleaseAttempt(ctx, attempt.ID, now(), err)
		s.closeHeldEndAfterConflict(ctx, row.ChallengeID)
		return nil, &NotStarted{ChallengeID: formatChallengeID(row.ChallengeID), OperationID: formatOperationID(opID),
			Reason: NotStartedInProgress, Detail: fmt.Sprintf("%d", attempt.ID)}, nil
	}
	if err != nil {
		s.abandonReleaseAttempt(ctx, attempt.ID, now(), err)
		return nil, nil, err
	}

	// 残っている確かめ待ちの中身を消すのは、この操作が書いたもの（直前の閉じた試行が waiting_fix_check で、その中身を見ていた）だけ。
	// 1 本のタスクの実行に反映の操作が複数対応するとき、別の操作の確かめ待ちの中身を消さない。
	if j.clearFixPending && (prevResult != ExecutionResultWaitingFixCheck || j.run == nil || prevObserved != j.run.row.FixPendingRef) {
		j.clearFixPending = false
	}
	// 待っている間は試行の行を増やさない: 直前の試行も flywheel の外での反映を待っていたなら、開いた行を消して返す。
	// コンフリクトの解消の確かめを待つ間も同じ: 直前の試行が waiting_fix_check で同じ中身を見ていて、確かめ待ちの中身もすでにその中身なら増やさない。
	sameFixWait := j.result == ExecutionResultWaitingFixCheck && prevResult == ExecutionResultWaitingFixCheck && prevObserved == j.observedHead &&
		j.run != nil && j.run.row.FixPendingRef == j.fixPendingRef && !j.clearFixRejected
	if (j.result == ExecutionResultWaitingOutside && prevResult == ExecutionResultWaitingOutside) || sameFixWait {
		derr := s.db.Write(ctx, func(tx *sql.Tx) error {
			// 判定の間に別の経路が操作を変えていたら、待っているとは返さない（試行の終わり方と同じ楽観ロック）。
			cur, err := loadOperationRow(ctx, tx, opID)
			if err != nil {
				return err
			}
			if cur.Version != row.Version || cur.State != OperationStateApproved {
				return ErrConflict
			}
			return deleteOpenOperationExecution(ctx, tx, attempt.ID)
		})
		if derr = classifyReadWriteErr(derr); derr != nil {
			s.abandonReleaseAttempt(ctx, attempt.ID, now(), derr)
			if errors.Is(derr, ErrConflict) {
				s.closeHeldEndAfterConflict(ctx, row.ChallengeID)
				return nil, &NotStarted{ChallengeID: formatChallengeID(row.ChallengeID), OperationID: formatOperationID(opID),
					Reason: NotStartedInProgress, Detail: fmt.Sprintf("%d", attempt.ID)}, nil
			}
			return nil, nil, derr
		}
		if sameFixWait {
			// 閉集合の理由に待つ専用の値は無いので、in_progress に待っている結果を詳細で添える。
			return nil, &NotStarted{ChallengeID: formatChallengeID(row.ChallengeID), OperationID: formatOperationID(opID), Reason: NotStartedInProgress,
				Detail: string(ExecutionResultWaitingFixCheck)}, nil
		}
		return nil, &NotStarted{ChallengeID: formatChallengeID(row.ChallengeID), OperationID: formatOperationID(opID), Reason: NotStartedWaitingOutside}, nil
	}

	if j, err = s.cancelReflectRunOnLimit(ctx, opts, opID, j); err != nil {
		s.abandonReleaseAttempt(ctx, attempt.ID, now(), err)
		return nil, nil, err
	}
	item, err := s.finishReleaseAttempt(ctx, actor, opID, row, attempt, approvedRow, j, opts, opts.cycleID, now)
	if err != nil {
		// 試行を終えられなかった。終了していない行が残ると次の口が 15 分待つことになるので、
		// 可能なら interrupted で閉じる（失敗しても元のエラーを返す）。
		s.abandonReleaseAttempt(ctx, attempt.ID, now(), err)
		if errors.Is(err, ErrConflict) || errors.Is(err, errExecutionNotOpen) {
			s.closeHeldEndAfterConflict(ctx, row.ChallengeID)
			// 実行の途中で別の呼び出しが同じ操作・試行を変えた。自分の試行の ID を詳細に入れて飛ばす。
			return nil, &NotStarted{ChallengeID: formatChallengeID(row.ChallengeID), OperationID: formatOperationID(opID),
				Reason: NotStartedInProgress, Detail: fmt.Sprintf("%d", attempt.ID)}, nil
		}
		return nil, nil, err
	}
	return item, nil, nil
}

// closeHeldEndAfterConflict は、試行が競合で閉じた（結果を書けなかった）後に、終わりを開けている契約の実行を、対応する承認済みの
// 反映の操作がもう無ければ終わった記録にする（closeHeldEndWithoutOwner）。操作が承認済みのままなら開けたままにし、次の反映の段が
// 終わりを使う。閉じられなくても元の結果は変えない（別の反映の操作の反映の段・片付け・完了から戻す前の読みが閉じる）。
func (s *Store) closeHeldEndAfterConflict(ctx context.Context, challengeID int64) {
	_, _ = s.closeHeldEndWithoutOwner(context.WithoutCancel(ctx), challengeID)
}

// abandonReleaseAttempt は、終えられなかった試行を interrupted で閉じる（閉じられなくても何もしない）。
func (s *Store) abandonReleaseAttempt(ctx context.Context, attemptID int64, at time.Time, cause error) {
	_ = s.db.Write(ctx, func(tx *sql.Tx) error {
		return closeOperationExecution(ctx, tx, attemptID, closeOperationExecutionInput{EndedAt: at, Result: ExecutionResultInterrupted, Detail: cause.Error()})
	})
}

// releaseAttemptStale は終了していない試行が止まっているかを返す: 同じホストで pid のプロセスが
// 無い、または開始から 15 分を過ぎた（ホストを問わない。ちょうど 15 分は過ぎたに含めない）。
func releaseAttemptStale(a *operationExecutionRow, now time.Time) bool {
	if !isRunProcessAlive(a.Host, a.PID) {
		return true
	}
	return now.Sub(a.StartedAt) > releaseAttemptStaleAfter
}

// latestReleaseApprovedHead は opID の最新の承認（approved）の記録の head_sha を返す（無ければ空）。
func latestReleaseApprovedHead(ctx context.Context, tx *sql.Tx, opID int64) (string, error) {
	var head sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT head_sha FROM approval WHERE operation_id = ? AND kind = ? AND decision = ? ORDER BY id DESC LIMIT 1`,
		opID, string(ApprovalKindRelease), string(ApprovalDecisionApproved)).Scan(&head)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return head.String, nil
}

// checkOutcome はチェック 1 件の分類（チェックの分類の表）。
type checkOutcome int

const (
	checkPass checkOutcome = iota
	checkFail
	checkPending
)

func classifyCheck(c UpstreamCheck) checkOutcome {
	if !checkCompleted(c) {
		return checkPending
	}
	if c.Status == UpstreamCheckStatusLegacy {
		if c.Conclusion == "success" {
			return checkPass
		}
		return checkFail
	}
	switch c.Conclusion {
	case "success", "neutral", "skipped":
		return checkPass
	}
	return checkFail
}

// movedByMergeInOnly は、head の動きが既定ブランチの取り込みだけで、取り込みに紛れた変更（コンフリクトの解消の差分）が
// 無いかを返す。差分を人が見ない道なので、コンフリクトを解消するために直したファイルがある取り込みは含めない
// （コンフリクトの解消を承認し直さずに通す形は、区切り S3b）。
func movedByMergeInOnly(ctx context.Context, src UpstreamCompareSource, repo, prBase, approvedHead, head string) bool {
	return classifyContentMove(ClassifyHeadChange(ctx, src, repo, prBase, approvedHead, head)) == contentMoveMergeInOnly
}

// 承認した head にもチェックが無かった反映の detail と、取り込み後の head にチェックが無くて待つ 3 つの理由の detail。
const (
	noChecksMergeDetail                 = "merged with no checks on the updated head (the approved head had none either)"
	waitDetailNoChecksYet               = "no checks on the updated head yet"
	waitDetailApprovedChecksUnsupported = "cannot tell whether the approved head had checks: the connector does not support reading commit checks"
	waitDetailApprovedChecksUnreadable  = "cannot read the checks of the approved head: "
)

// waitDetailChecksNotStarted は、取り込みで動いた中身のチェックが 0 件のまま（承認した中身か、取り込む前の中身にはチェックがあった）、待つ時間の上限
// （checksNotStartedLimit。統合先へ入れる側と同じ値）を超えた後の待ちの詳細（flywheel#1922）。承認は保ち、結果は waiting_checks のまま、
// 待っても解けない待ち（waitNotResolving）として返す。チェックが付けば、その結果に従って進む（承認し直しは要らない）。
// 完了の課題は保留にできないので、統合先へ入れる側の保留（理由 checks_not_started）の代わりに、試行の記録の詳細と状態の表示で知らせる。
var waitDetailChecksNotStarted = fmt.Sprintf("the checks on the updated head have not started for %d minutes (the approved head or the content before the merge-in had checks): "+
	"start them by hand on the branch of the pull request; the approval is kept and the release proceeds once they pass", int(checksNotStartedLimit/time.Minute))

// ReleaseChecksNotStarted は、反映の操作 op の最後の試行が「取り込みで動いた中身のチェックが、上限を超えても始まらない」待ちか
// （状態の表示が、チェックの完了を待っているのではなく、人がチェックを起動するのを待っていると書くために使う）。
func ReleaseChecksNotStarted(op IrreversibleOperation) bool {
	return op.LastExecutionResult != nil && *op.LastExecutionResult == ExecutionResultWaitingChecks &&
		op.LastExecutionDetail != nil && *op.LastExecutionDetail == waitDetailChecksNotStarted
}

// checksNotStartedSince は、反映の操作 opID が、承認した中身 approvedHead のまま、いまの中身 head のチェックが 0 件で待ち始めた時刻
// （その中身を見て「チェックがまだ無い」で閉じた最初の試行の始まり）を返す。まだ無ければ ok=false。列は足さず、試行の記録から引く。
func (s *Store) checksNotStartedSince(ctx context.Context, opID int64, approvedHead, head string) (since time.Time, ok bool, err error) {
	var first sql.NullString
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT MIN(started_at) FROM operation_execution
			WHERE operation_id = ? AND approved_head = ? AND observed_head = ? AND result = ? AND detail IN (?, ?)`,
			opID, approvedHead, head, string(ExecutionResultWaitingChecks), waitDetailNoChecksYet, waitDetailChecksNotStarted).Scan(&first)
	})
	if err = classifyReadWriteErr(err); err != nil || !first.Valid {
		return time.Time{}, false, err
	}
	since, perr := parseTimestamp(first.String)
	if perr != nil {
		return time.Time{}, false, nil
	}
	return since, true, nil
}

// headChecksState はコミット 1 つのチェックの状態（取り込む前の中身を根拠にするときの読み方）。
type headChecksState int

const (
	// headChecksUnreadable は、取得に失敗した（誤りを持つ）。
	headChecksUnreadable headChecksState = iota
	// headChecksUnsupported は、取得の手段が無い。
	headChecksUnsupported
	// headChecksNone は、チェックが 1 件も付いていない。
	headChecksNone
	// headChecksPending は、失敗は無いが、終わっていないチェックがある。
	headChecksPending
	// headChecksFailed は、失敗したチェックがある（未完了が一緒でも失敗）。
	headChecksFailed
	// headChecksPassed は、1 件以上で、すべて合格。
	headChecksPassed
)

// classifyHeadChecks は取得済みのチェックの状態（none・pending・failed・passed）。規則は summarizeChecks と同じ。
func classifyHeadChecks(checks []UpstreamCheck) headChecksState {
	if len(checks) == 0 {
		return headChecksNone
	}
	failed, pending := summarizeChecks(checks)
	switch {
	case failed:
		return headChecksFailed
	case pending:
		return headChecksPending
	}
	return headChecksPassed
}

// readHeadChecksState は ref のチェックを読んで状態にする（読めない・手段が無いときは、そう表す状態とエラー）。
func readHeadChecksState(ctx context.Context, src UpstreamCheckSource, repo, ref string) (headChecksState, error) {
	cs, ok := src.(UpstreamCommitChecksSource)
	if !ok {
		return headChecksUnsupported, nil
	}
	checks, err := cs.GetCommitChecks(ctx, repo, ref)
	if err != nil {
		return headChecksUnreadable, err
	}
	return classifyHeadChecks(checks), nil
}

// approvedHeadChecks は、1 つの head のチェックの取得結果を 1 回の判定の中で使い回す入れ物（head ごとに別の入れ物を使う）。
type approvedHeadChecks struct {
	done  bool
	state headChecksState
	err   error
	// unsupported・none は state から導く（判定の呼び出し元が読む）。
	unsupported bool
	none        bool
}

// read は ref のチェックの状態を返す（初回だけ取得する）。
func (a *approvedHeadChecks) read(ctx context.Context, src UpstreamCheckSource, repo, ref string) (headChecksState, error) {
	if !a.done {
		a.done = true
		a.state, a.err = readHeadChecksState(ctx, src, repo, ref)
		a.unsupported = a.state == headChecksUnsupported
		a.none = a.state == headChecksNone
	}
	return a.state, a.err
}

// noChecks は、承認した head にチェックが 1 件も付いていなかったと確かめられたときだけ none=true を返す。
// 取得の手段が無い場合は none=false・err=nil、取得に失敗した場合は none=false・err（確かめられないので待つ側に倒す）。
func (a *approvedHeadChecks) noChecks(ctx context.Context, src UpstreamCheckSource, repo, approvedHead string) (bool, error) {
	_, err := a.read(ctx, src, repo, approvedHead)
	return a.none, err
}

// 取り込んだ後の head のチェックが未完了のとき、GitHub の保護が止めている間の待ちの詳細。
// 取り込む前の中身のチェックが未完了で、取り込んだ後の head にチェックが 0 件のときの待ちの詳細。
// どちらも checksNotStartedSince の数える 2 つの文（waitDetailNoChecksYet・waitDetailChecksNotStarted）とは別にする（10 分の数えに入れない）。
const (
	waitDetailProtectedByChecks     = "the checks on the updated head are not finished and the branch protection is holding the merge"
	waitDetailEarlierChecksNotFinal = "the checks of the content before the merge-in are not finished yet"
)

// holdsMergeForChecks は、未完了のチェックがあるときに限って、GitHub の保護の規則がマージを止めているとみなせる mergeable_state か。
// blocked は必要なレビューなどでも返るので、呼び出し元は未完了のチェックがあるときにだけ使う。unknown（計算中）も、チェックが終われば
// 解けるので次の読みへ回す。空（欄が無い）は止まっていないものとして扱う。
func holdsMergeForChecks(mergeableState string) bool {
	switch strings.ToLower(strings.TrimSpace(mergeableState)) {
	case "blocked", "unknown":
		return true
	}
	return false
}

// judgeRelease は成果物を上流から読んで確かめ（承認した中身・宛先・入っているか・閉じているか・取り込みだけの変わり方・
// チェック）、道を選んで結果を返す。読み取りだけで、反映先へは何も書かない。
//
// head が承認の head から動いていても、動いた中身が既定ブランチの取り込みだけ（ClassifyHeadChange）なら外さず、
// 承認し直さない。取り込んだ後の head のチェック（必須でないものを含む）に失敗があれば止め、すべて成功していれば進む。0 件か未完了の
// ときは、取り込む前に確かめた中身のチェックがすべて通っているか、もともと 0 件なら待たずに進み、それ以外と、GitHub の保護の規則が未完了の
// チェックの終わりを求めて止めている間は待つ（docs/features/ci-wait-once-before-main.md）。
//
// 道は chooseReleasePath が選ぶ（タスクの実行へ「入れてよい」を返す・対応しない実行を待つ・flywheel の外での反映を待つ）。
// 返すエラーは、ストアを読めなかったときだけ。
func (s *Store) judgeRelease(ctx context.Context, row *operationRow, approvedHead string, opts ReleaseExecOptions) (releaseJudgment, error) {
	run, err := s.loadReleaseRun(ctx, row)
	if err != nil {
		return releaseJudgment{}, err
	}
	// オーナーが「やめる」と答えた問いがあれば、待ちの進みや上流の読めなさによらず、上げる依頼を取り消して承認待ちへ戻す。
	if aborted, err := s.hasAbortedOperationQuestion(ctx, row.ID); err != nil {
		return releaseJudgment{}, err
	} else if aborted {
		j := releaseJudgment{result: ExecutionResultDelegateEnded, route: run.route(), run: run,
			detail: "the owner chose to abort the release at the question of " + formatOperationID(row.ID)}
		if cancelsCorrespondingRun(run, j.result) {
			j.detail = appendDetail(j.detail, s.cancelReleaseRunNote(ctx, opts, run, nil))
		}
		return j, nil
	}
	// 対応する契約の実行があれば、先に commands.status で読む（「入れてよい」を返したか・最後に読んだ状態が何かによらない）。
	// ただし終わりを持ち越している実行（state が終わりで ended_at が空）は status を呼ばず、記録した状態・要約から判定する。
	var rep *ContractRunReport
	if run != nil && run.corresponds {
		var early *releaseJudgment
		if run.row.State.Terminal() {
			// 終わりを読んで持ち越している実行（ended_at が空）は、委譲先を呼ばず、記録した状態・要約から判定へ進む。
			rep = &ContractRunReport{Result: RunResultSucceeded, State: run.row.State, Summary: run.row.Summary, ExternalRunID: run.row.ExternalRunID}
		} else if rep, early, err = s.readReleaseRun(ctx, opts, run, true); err != nil {
			return releaseJudgment{}, err
		}
		// 開いている操作の問いが、いまの待ちと合っているか（待ちが外から進んでいれば閉じる。状態を読めなかったときは閉じない）。
		if rep != nil {
			if err := s.reconcileOperationQuestion(ctx, row, run, rep, s.currentTime()); err != nil {
				return releaseJudgment{}, err
			}
		}
		if early != nil {
			early.route = run.route()
			early.run = run
			return *early, nil
		}
		// 「入れてよい」が届いた後に、同じ中身のレビュー待ちが戻った: 委譲先が入れられなかった。
		if refused := landRefusal(run, rep); refused != nil {
			refused.run = run
			if cancelsCorrespondingRun(run, refused.result) {
				refused.detail = appendDetail(refused.detail, s.cancelReleaseRunNote(ctx, opts, run, rep))
			}
			return *refused, nil
		}
	}
	if !cycleScopeAllows(ctx, row.ChallengeID) && (rep == nil || !rep.State.Terminal()) {
		return releaseJudgment{result: ExecutionResultWaitingDelegate, route: run.route(), run: run}, nil
	}
	j, err := s.judgeReleaseUpstream(ctx, row, approvedHead, opts, run, rep)
	if err != nil {
		return releaseJudgment{}, err
	}
	if j.route == "" && j.result != ExecutionResultWaitingOutside {
		j.route = run.route()
	}
	j.run = run
	if j.result == ExecutionResultReflectStarted {
		j.run = nil // 終わった（または取り消した）依頼の代わりに、新しい依頼を始めた
	}
	// 通らなかった中身と違う中身を見たら、同じ書き込みで通らなかった中身を消す（起点から見分け直した）。
	if run != nil && run.fixEligible && run.row.FixRejectedRef != "" && j.observedHead != "" && j.observedHead != run.row.FixRejectedRef {
		j.clearFixRejected = true
	}
	// 委譲先の succeeded を読む以外の道で終わるとき、終わっていない対応する実行を取り消す（開いたまま残さない）。
	if cancelsCorrespondingRun(run, j.result) {
		j.detail = appendDetail(j.detail, s.cancelReleaseRunNote(ctx, opts, run, rep))
	}
	return j, nil
}

// judgeReleaseUpstream は judgeRelease の、成果物を上流から読んで確かめ、道を選ぶ部分。
func (s *Store) judgeReleaseUpstream(ctx context.Context, row *operationRow, approvedHead string, opts ReleaseExecOptions, run *releaseRun, rep *ContractRunReport) (out releaseJudgment, _ error) {
	// 見分けの結果がコンフリクトの解消ありでない（起点と同じ・取り込みだけ）のに確かめ待ちの中身が残っていれば、この試行の結果を書く書き込みで消す。
	staleFixPending := false
	defer func() { out.clearFixPending = out.clearFixPending || staleFixPending }()
	approved := &approvedHeadChecks{}
	// 1
	if approvedHead == "" {
		return releaseJudgment{result: ExecutionResultNoApprovedHead}, nil
	}
	// 2
	repo, number, ok := parseReleasePullRequestRef(row.Ref.String)
	var decl *ConnectorRepo
	if ok {
		for i := range opts.Connectors.Repos {
			if strings.EqualFold(opts.Connectors.Repos[i].Remote, repo) {
				decl = &opts.Connectors.Repos[i]
				break
			}
		}
	}
	if !row.Ref.Valid || !ok || decl == nil {
		return releaseJudgment{result: ExecutionResultUnsupported}, nil
	}
	// 3
	pr, err := opts.Checks.GetPullRequestChecks(ctx, repo, number)
	if err != nil {
		return releaseJudgment{result: ExecutionResultUpstreamFailed, detail: err.Error()}, nil
	}
	observed := pr.HeadSHA
	// 4
	if pr.State == string(artifactStateMerged) {
		if pr.HeadSHA == approvedHead || movedByMergeInOnly(ctx, opts.Compare, repo, decl.DefaultBranch, approvedHead, pr.HeadSHA) ||
			returnedLandRef(run, pr.HeadSHA) {
			detail := ""
			if pr.HeadSHA != approvedHead && len(pr.Checks) == 0 {
				if none, _ := approved.noChecks(ctx, opts.Checks, repo, approvedHead); none {
					detail = noChecksMergeDetail
				}
			}
			// 委譲先が succeeded で終わって入っていれば landed、failed・cancelled で終わった（または終わりを読んでいない）なら already_merged。
			result := ExecutionResultAlreadyMerged
			if rep != nil && rep.State == ContractStateSucceeded {
				result = ExecutionResultLanded
			}
			return releaseJudgment{result: result, observedHead: observed, mergeCommit: pr.MergeCommitSHA, detail: detail}, nil
		}
		return releaseJudgment{result: ExecutionResultMergedUnapproved, observedHead: observed}, nil
	}
	// 委譲先が終わりの状態で、成果物が反映先へ入っていない（succeeded を返したときを含む）。取り消して、承認し直しを待つ。
	if rep != nil && rep.State.Terminal() {
		// 完了の課題の上げる依頼が、衝突か検査の失敗を直せずに終わった: 承認を取り消さず、理由を付けた問いをオーナーに出す。
		if run != nil && run.corresponds && run.row.Kind == contractRunKindReflect {
			if code := reflectEndedFailureCode(rep); code != "" {
				return s.judgeEndedOperationQuestion(ctx, row, opts, run, rep, code, observed)
			}
		}
		return releaseJudgment{result: ExecutionResultDelegateEnded, observedHead: observed,
			detail: fmt.Sprintf("the contract run %s ended as %s without landing the artifact", run.row.ExternalRunID, rep.State)}, nil
	}
	// 5
	if pr.State == string(artifactStateClosed) {
		return releaseJudgment{result: ExecutionResultClosed, observedHead: observed}, nil
	}
	// 6
	if pr.Base != decl.DefaultBranch {
		return releaseJudgment{result: ExecutionResultBaseChanged, observedHead: observed, detail: pr.Base}, nil
	}
	// 7
	answerWait := releaseAnswerWait(run, rep)
	moved := pr.HeadSHA != approvedHead
	origin := approvedHead // 取り込みだけで動いたとき、取り込む前に確かめた中身（コンフリクトの解消の確かめを通した中身があればそれ）
	var fix releaseFixMove
	if run != nil && run.fixEligible {
		// 対応する契約の実行があり、コンフリクトの解消の確かめの道に入ってよい（fixEligible）: 見分けの起点は、通した中身（あれば）か承認した中身。コンフリクトの解消ありは、承認を取り消さず確かめを待つ。
		var fixRecords []OperationFixAnswer
		if moved {
			if fixRecords, err = s.releaseFixRecords(ctx, row.ID); err != nil {
				return releaseJudgment{}, err
			}
		}
		fix = s.classifyFixMove(ctx, opts, run, repo, decl.DefaultBranch, approvedHead, pr.HeadSHA, len(fixRecords) > 0)
		switch fix.outcome {
		case fixMoveRejected:
			return releaseJudgment{result: ExecutionResultHeadChanged, observedHead: observed,
				detail: fixRejectedDetail(pr.HeadSHA, s.lastFixRejectedReason(ctx, row.ID, pr.HeadSHA))}, nil
		case fixMoveContentChanged:
			return releaseJudgment{result: ExecutionResultHeadChanged, observedHead: observed, detail: fix.detail}, nil
		case fixMoveConflictFix:
			// 上げる依頼が検査の失敗の待ちに居る間は、確かめ待ちにせず、待ちへの答えに進む（下の操作の問い）。
			if answerWait == nil {
				return releaseJudgment{result: ExecutionResultWaitingFixCheck, observedHead: observed, route: run.route(),
					fixPendingRef: pr.HeadSHA}, nil
			}
		}
		staleFixPending = run.row.FixPendingRef != ""
		origin = fix.origin
	} else if moved && !movedByMergeInOnly(ctx, opts.Compare, repo, decl.DefaultBranch, approvedHead, pr.HeadSHA) {
		// 回答を付けた上げ直しの順番を待っている（古い依頼の記録は閉じた。起動が延期された）間は、前の依頼で直して push 済みのコミットが
		// あっても承認を取り消さず、上げ直しを始める（始めた後の依頼が、次の段で直しを確かめる）。
		if run == nil {
			if pending, _, err := s.pendingRestartQuestion(ctx, row.ID); err != nil {
				return releaseJudgment{}, err
			} else if pending != nil {
				if recs, err := s.releaseFixRecords(ctx, row.ID); err != nil {
					return releaseJudgment{}, err
				} else if len(recs) > 0 {
					return s.startReflectRequest(ctx, row, opts, observed)
				}
			}
		}
		return releaseJudgment{result: ExecutionResultHeadChanged, observedHead: observed}, nil
	}
	// 上げる依頼が検査の失敗の待ち（fix・rerun を選べる待ち）に居る間は、PR のチェックの失敗・未完了・0 件より前に、待ちへの答えに進む
	// （PR が閉じた・別の形で入った・宛先が変わった・説明のつかない中身の変更は、上で先に見ている）。
	if answerWait != nil {
		return s.judgeOperationQuestion(ctx, row, opts, run, answerWait, observed)
	}
	// 回答を付けた上げ直しの順番を待っている（終わった依頼の記録は閉じた）間は、PR のチェックが落ちたままでも、先に上げ直しを始める
	// （チェックの失敗で待たされ続けて、承認を失わない）。
	if run == nil {
		if pending, _, err := s.pendingRestartQuestion(ctx, row.ID); err != nil {
			return releaseJudgment{}, err
		} else if pending != nil {
			return s.startReflectRequest(ctx, row, opts, observed)
		}
	}
	// 8・9
	failed, pending := summarizeChecks(pr.Checks)
	if failed {
		return releaseJudgment{result: ExecutionResultChecksFailed, observedHead: observed, detail: failedChecksDetail(latestCheckRuns(pr.Checks))}, nil
	}
	// 衝突の無い取り込みだけで動いた先頭（取り込む前に確かめた中身 origin から動いた）は、チェックが 0 件か未完了でも、取り込む前の中身の
	// チェックを根拠にして、終わりを待たずに進める。承認した先頭そのもの・確かめを通した先頭そのもの（origin と同じ）は、これまでどおり。
	tolerated := false
	originFailed := false // 取り込む前に確かめた中身のチェックに失敗がある（承認した中身のチェックが 0 件でも、進める根拠にしない）
	if pr.HeadSHA != origin && (pending || len(pr.Checks) == 0) {
		earlier := &approvedHeadChecks{}
		if origin == approvedHead {
			earlier = approved
		}
		st, rerr := earlier.read(ctx, opts.Checks, repo, origin)
		originFailed = st == headChecksFailed
		// 取り込む前の中身のチェックが、根拠にできるか（すべて通っている・もともと 0 件）。通した中身（衝突を直した中身）を起点にして、そのチェックが
		// 0 件のときは、承認した中身も 0 件のときだけ根拠にできる（承認した中身のチェックが通っていても、直した中身が一度もチェックされないまま
		// main に入る穴を作らない）。
		usable := st == headChecksPassed || st == headChecksNone
		if usable && origin != approvedHead && st == headChecksNone {
			ast, _ := approved.read(ctx, opts.Checks, repo, approvedHead)
			usable = ast == headChecksNone
		}
		switch {
		case pending && usable:
			if holdsMergeForChecks(pr.MergeableState) {
				return releaseJudgment{result: ExecutionResultWaitingChecks, observedHead: observed, detail: waitDetailProtectedByChecks}, nil
			}
			tolerated = true
		case pending:
			// 取り込む前の中身が通っていない・読めない: これまでどおり待つ。
		case usable:
			tolerated = true
		case st == headChecksPending:
			return releaseJudgment{result: ExecutionResultWaitingChecks, observedHead: observed, detail: waitDetailEarlierChecksNotFinal}, nil
		case rerr != nil && origin != approvedHead:
			return releaseJudgment{result: ExecutionResultWaitingChecks, observedHead: observed, detail: waitDetailApprovedChecksUnreadable + rerr.Error(), waitNotResolving: true}, nil
		}
	}
	if pending && !tolerated {
		return releaseJudgment{result: ExecutionResultWaitingChecks, observedHead: observed}, nil
	}
	// 取り込んだ後の head は、チェックが 1 件も付いていない間は何も見ていないので待つ。
	// 承認した head にもチェックが 0 件だった（読めない場合は 0 件と見なさない）なら、何も見ていないのは承認の時点から同じなので待たない。
	// ただし、取り込む前に確かめた中身（コンフリクトの解消の確かめを通した中身）に失敗があれば、承認した head が 0 件でも待つ。
	if moved && len(pr.Checks) == 0 && !tolerated {
		none, _ := approved.noChecks(ctx, opts.Checks, repo, approvedHead)
		switch {
		case approved.err != nil:
			return releaseJudgment{result: ExecutionResultWaitingChecks, observedHead: observed, detail: waitDetailApprovedChecksUnreadable + approved.err.Error(), waitNotResolving: true}, nil
		case approved.unsupported:
			return releaseJudgment{result: ExecutionResultWaitingChecks, observedHead: observed, detail: waitDetailApprovedChecksUnsupported, waitNotResolving: true}, nil
		case !none || originFailed:
			// 始まりかけのチェックを待つ。ただし黙って待ち続けない（flywheel#1922）: 上限を超えたら、承認を保ったまま、待っても解けない待ちとして知らせる。
			since, ok, err := s.checksNotStartedSince(ctx, row.ID, approvedHead, pr.HeadSHA)
			if err != nil {
				return releaseJudgment{}, err
			}
			now := opts.Now
			if now == nil {
				now = s.currentTime
			}
			if ok && now().Sub(since) >= checksNotStartedLimit {
				return releaseJudgment{result: ExecutionResultWaitingChecks, observedHead: observed, detail: waitDetailChecksNotStarted, waitNotResolving: true}, nil
			}
			return releaseJudgment{result: ExecutionResultWaitingChecks, observedHead: observed, detail: waitDetailNoChecksYet}, nil
		}
	}
	// 道（通す中身は、成果物のいまの中身。承認した中身と同じか、反映先の最新の取り込みだけを足したもの）。
	return s.chooseReleasePath(ctx, row, opts, run, rep, pr.HeadSHA, observed)
}

// lastDecidedExecution は opID の、閉じた試行のうち最後のもの（interrupted を除く）の結果と見た中身を返す（無ければどちらも空）。
func lastDecidedExecution(ctx context.Context, tx *sql.Tx, opID int64) (ExecutionResult, string, error) {
	var r, h sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT result, observed_head FROM operation_execution WHERE operation_id = ? AND result IS NOT NULL AND result != ? ORDER BY id DESC LIMIT 1`,
		opID, string(ExecutionResultInterrupted)).Scan(&r, &h)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return ExecutionResult(r.String), h.String, err
}
