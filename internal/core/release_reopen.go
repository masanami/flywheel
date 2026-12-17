package core

// このファイルは、完了確認まで済んだ課題の release の PR の中身が、検証の後に取り込みだけではない形で変わったとき、課題を完了から
// 検証中へ戻して検証を通って立て直す書き込み（docs/features/m4.5-learning-and-self-improvement.md
// §本番反映の立て直し。遷移表の T18）を持つ。
//
// 呼べるのは ReopenChallengeForRelease（と同じ処理を本番反映の書き込みのトランザクションの中で呼ぶ
// reopenForReleaseInTx）だけ。完了した課題をほかの理由で戻す口にはしない:
// 戻す理由は、いま使う 2 値（検証の後の中身の変更・取り込みだけとも中身の変更とも確かめられず人が戻す方を選んだ）に限る。
// ReopenReason の not_mergeable・limit_reached は、過去の記録を読むためだけに残した値で（区切り S3a で、反映先へ入れられないことを
// 理由に戻す場面は外した）、書き込みは受けない。公開の入口は、core が自分で比較して確かめられる 2 値を受ける。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ReopenForReleaseInput は ReopenChallengeForRelease の入力。
type ReopenForReleaseInput struct {
	// OperationID は立て直す release（"OP-<n>"）。
	OperationID string
	// Reason は戻す理由。公開の入口が受けるのは、core が自分で比較して確かめられる 2 値だけ:
	// content_changed（取り込み以外の変更が入った・履歴が書き換わったと確かに言える）と
	// undeterminable（取り込みだけとも中身の変更とも確かめられず、人が戻す方を選んだ）。
	// not_mergeable・limit_reached は過去の記録を読むためだけに残した値なので、この入口では ErrValidation。
	// 閉集合外も ErrValidation。
	Reason ReopenReason
	// Sources は core が自分で比較し直すための取得の口。口が無い・比較できないときは、戻す対象なら ErrConflict。
	Sources ReleaseHeadSources
	// ContractSources は、戻す前にその課題の終わっていない反映の依頼を commands.cancel で取り消し、終わっていないタスクの契約の実行を commands.status で読むための口。
	// 終わっていないタスクの実行が無ければ使わない（nil でよい）。あるのに無ければ、読めないので戻さない（ErrConflict）。
	ContractSources ReopenContractSources
}

// ReopenContractSources は、課題を完了から戻す前の、反映の依頼の取り消し（commands.cancel）とタスクの契約の実行の状態の読み（commands.status）の入力。
type ReopenContractSources struct {
	Contract   ContractClient
	Agent      *AgentDeclaration
	Connectors *ConnectorsDeclaration
	// LoadErr は、呼び出し元が宣言を読めなかったため口を渡せなかったときの誤り（ErrConfigNotFound・ErrConfigInvalid）。口が要るのに
	// 無いとき、競合（errReopenBlockedByRun）ではなくこれを返す。口が要らなければ（終わっていない実行が無い）使わない。
	LoadErr error
}

// missing は、口が要るのに無いときに返す誤り（宣言を読めなかったならその誤り、そうでなければ errReopenBlockedByRun）。
func (cs ReopenContractSources) missing() error {
	if cs.LoadErr != nil {
		return cs.LoadErr
	}
	return errReopenBlockedByRun
}

// errReopenBlockedByRun は、課題の終わっていないタスクの契約の実行が running か読めない、または終わっていない反映の依頼を
// 取り消せないため、完了から戻さなかったことを表す（ErrConflict の一種）。課題は完了のまま。
var errReopenBlockedByRun = fmt.Errorf("%w: the challenge has an unfinished contract run that is running, could not be read, could not be cancelled, or received a land answer while the reopen was being prepared", ErrConflict)

// readTaskRunBeforeReopen は opID の課題の、終わっていない反映の依頼を commands.cancel で取り消し、終わっていないタスクの契約の実行を
// commands.status で読む（課題に終わっていない契約の実行は高々 1 本）。
// running（委譲先が反映先へ入れている途中かもしれない）か読めなければ errReopenBlockedByRun。待ち（レビュー待ちを含む）なら戻してよい。
// 終わっていれば、status の読みが契約の実行を終わった記録にする。終わっていないタスクの実行が無ければ何も呼ばない。
// 返す印は、読む前に記録にあったタスクの実行の「入れてよい」の状態（無ければ nil）。戻す書き込みが、読みから書き込みまでの間に
// 別のプロセスの反映の段が「入れてよい」を返していないことを確かめるのに使う（taskRunUnchangedInTx）。
// stale は、読みの時点で止まっていた（releaseAttemptStale）終わっていない試行の ID。戻す書き込みが interrupted として閉じる
// （closeStaleAttemptsInTx）。置き換え等で閉じて二度と実行されない反映の操作の試行が、課題を戻せないまま残り続けないようにする。
func (s *Store) readTaskRunBeforeReopen(ctx context.Context, opID int64, cs ReopenContractSources) (mark *taskRunMark, stale []int64, err error) {
	var run *releaseRun
	var lastAttempt int64
	if err := s.db.Read(ctx, func(tx *sql.Tx) error {
		row, err := loadOperationRow(ctx, tx, opID)
		if err != nil {
			return err
		}
		// 止まっていない終わっていない試行（反映の段が「入れてよい」を返す途中かもしれない）があれば、読まずに戻さない。戻す書き込みも
		// 同じ条件で止めるが、ここで止めないと、その試行が読みの後に閉じたとき、控えた最後の試行の ID が変わらず、見分けられない。
		if stale, err = staleReleaseAttemptsOrBlock(ctx, tx, row.ChallengeID, s.currentTime()); err != nil {
			return err
		}
		if lastAttempt, err = lastReleaseAttemptID(ctx, tx, row.ChallengeID); err != nil {
			return err
		}
		run, err = loadOpenRunInTx(ctx, tx, row.ChallengeID)
		if run != nil {
			run.opID = opID
		}
		return err
	}); err != nil {
		return nil, nil, classifyReadWriteErr(err)
	}
	if run == nil {
		return nil, stale, nil
	}
	if run.row.Kind == contractRunKindReflect {
		// 終わっていない反映の依頼は commands.cancel で取り消す（取り消せなければ戻さない）。
		return nil, stale, s.cancelOpenReflectRunBeforeReopen(ctx, run, cs)
	}
	if cs.Contract == nil || cs.Connectors == nil {
		return nil, nil, cs.missing()
	}
	mark = &taskRunMark{id: run.row.ID, landRef: run.row.LandRef, landDelivered: run.row.LandDelivered, lastAttempt: lastAttempt}
	opts := ReleaseExecOptions{Contract: cs.Contract, Agent: cs.Agent, Connectors: cs.Connectors}
	rep, why, err := s.releaseContractCommand(ctx, opts, run, "status", contractFill{}, false)
	if errors.Is(err, errReleaseContractBusy) {
		return nil, nil, errReopenBlockedByRun
	}
	if err != nil {
		return nil, nil, err
	}
	if why != "" || rep.Result != RunResultSucceeded || rep.State == ContractStateRunning {
		return nil, nil, errReopenBlockedByRun
	}
	return mark, stale, nil
}

// staleReleaseAttemptsOrBlock は、課題 cid の反映の操作（閉じた操作を含む）の終わっていない試行を at の時点で分ける。止まっていない
// 試行が 1 件でもあれば errReopenBlockedByRun。無ければ、止まった（releaseAttemptStale）試行の ID を昇順に返す。
func staleReleaseAttemptsOrBlock(ctx context.Context, tx *sql.Tx, cid int64, at time.Time) ([]int64, error) {
	attempts, err := openReleaseAttempts(ctx, tx, cid)
	if err != nil {
		return nil, err
	}
	var stale []int64
	for _, a := range attempts {
		if !releaseAttemptStale(a, at) {
			return nil, errReopenBlockedByRun
		}
		stale = append(stale, a.ID)
	}
	return stale, nil
}

// closeStaleAttemptsInTx は、戻す書き込みの中で、読みの時点で止まっていた試行（ids）を interrupted として閉じる。読みの後に別の経路が
// 閉じていたら（その試行が「入れてよい」を返し終えたかもしれない）errReopenBlockedByRun（呼び出し元のトランザクションごと何も書かない）。
func closeStaleAttemptsInTx(ctx context.Context, tx *sql.Tx, ids []int64, at time.Time) error {
	for _, id := range ids {
		err := closeOperationExecution(ctx, tx, id, closeOperationExecutionInput{EndedAt: at, Result: ExecutionResultInterrupted,
			Detail: "closed as stopped before reopening the challenge"})
		if errors.Is(err, errExecutionNotOpen) {
			return errReopenBlockedByRun
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// taskRunMark は、完了から戻す前の読み（readTaskRunBeforeReopen）が commands.status を呼ぶ前に記録にあった、課題の終わっていない
// タスクの契約の実行の ID と「入れてよい」の状態（land_ref・land_delivered）、その課題の反映の操作の試行のうち最後のものの ID
// （無ければ 0）。
type taskRunMark struct {
	id            int64
	landRef       string
	landDelivered bool
	lastAttempt   int64
}

// lastReleaseAttemptID は、課題 cid の、種類が反映の操作の試行のうち、最後のものの ID を返す（無ければ 0）。
func lastReleaseAttemptID(ctx context.Context, tx *sql.Tx, cid int64) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(id), 0) FROM operation_execution WHERE operation_id IN (SELECT id FROM operation WHERE challenge_id = ? AND kind = ?)`,
		cid, string(OperationKindRelease)).Scan(&id)
	return id, err
}

// taskRunUnchangedInTx は、戻す書き込みの中で、課題 cid の終わっていないタスクの契約の実行が、戻す前の読みの時点（mark）から
// 「入れてよい」を受けていないことを確かめる。読みから書き込みまでの間に、別のプロセスの反映の段が「入れてよい」を返して
// 試行まで閉じていると、終わっていない試行も実行の記録も残らないので、ここで見分ける。次のどれかなら errReopenBlockedByRun
// （何も書かない）: 記録した状態が running（委譲先が反映先へ入れている途中かもしれない）・読みの時点に無かった実行がある・
// land_ref か land_delivered が読みの時点と違う・読みの後に、その課題の反映の操作の試行が増えている（「入れてよい」が届いたか
// 分からないまま閉じた試行は、land_ref・land_delivered を読みの時点と同じ値に戻すので、値の比較だけでは見分けられない）。
// 終わっていないタスクの実行が無ければ（無かった・読みが終わった記録にした）通す。
func taskRunUnchangedInTx(ctx context.Context, tx *sql.Tx, cid int64, mark *taskRunMark) error {
	cr, err := scanContractRun(tx.QueryRowContext(ctx,
		contractRunSelect+` WHERE challenge_id = ? AND kind = ? AND ended_at IS NULL AND `+releaseStageRunWhere+` ORDER BY id LIMIT 1`, cid, contractRunKindTask))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if mark == nil || cr.ID != mark.id || cr.State == ContractStateRunning || cr.LandRef != mark.landRef || cr.LandDelivered != mark.landDelivered {
		return errReopenBlockedByRun
	}
	last, err := lastReleaseAttemptID(ctx, tx, cid)
	if err != nil {
		return err
	}
	if last != mark.lastAttempt {
		return errReopenBlockedByRun
	}
	return nil
}

// ReopenForReleaseResult は ReopenChallengeForRelease の結果。
type ReopenForReleaseResult struct {
	// Reopened は課題を完了から検証中へ戻し、release を置き換えたかどうか。戻さなかった（課題が完了でない・
	// 操作が承認待ちか承認済みの release でない）ときは false で、何も書かない。
	Reopened    bool
	ChallengeID string
	// ClosedOperationID は取り下げた古い release、NewOperationID は作った新しい release（戻さなかったときは空）。
	ClosedOperationID string
	NewOperationID    string
}

// ReopenChallengeForRelease は opID の release の課題が完了なら、同じトランザクションで次を行う（T18）:
// 課題を検証中へ戻し（版 +1）、有効な前の完了確認に「置き換えられた」日時と理由を記録し、古い release を
// closed（理由 superseded）にし、同じ種類・要約・参照の未承認の release を 1 件作って古い操作と結び、
// 戻した記録（challenge_reopen）と作業ログを残す。
//
// 戻す理由は core が自分で比較して確かめる（AssessReleaseReopen）。判定が理由と合わなければ、何も書かず ErrConflict
// （content_changed は「検証し直しが確かに要る」、undeterminable は「人間待ち」のときだけ）。
// 課題が完了でない・操作が release でない・状態が pending か approved でないときは、何も書かず
// Reopened=false を返す。reason が不正なら ErrValidation、opID が存在しなければ ErrNotFound。
// 新しい release は、戻した課題が検証を通って次の完了確認を受けるとき、D12 で同時に承認される。
func (s *Store) ReopenChallengeForRelease(ctx context.Context, ch Channel, in ReopenForReleaseInput) (*ReopenForReleaseResult, error) {
	if _, ok := ParseReopenReason(string(in.Reason)); !ok {
		return nil, ErrValidation
	}
	if in.Reason != ReopenReasonContentChanged && in.Reason != ReopenReasonUndeterminable {
		return nil, ErrValidation
	}
	if _, ok := parseOperationID(in.OperationID); !ok {
		return nil, ErrNotFound
	}
	as, err := s.assessReleaseReopen(ctx, in.OperationID, in.Sources, nil)
	if err != nil {
		return nil, err
	}
	return s.reopenChallengeForRelease(ctx, ch, in.OperationID, in.Reason, as, in.ContractSources)
}

// reopenChallengeForRelease は as（core の評価）が reason に合うことを確かめて戻す。as が戻す対象でない
// （Eligible が偽）ときは書かずに Reopened=false。評価の検証の head が書き込みの時点の最新と異なれば ErrConflict。
func (s *Store) reopenChallengeForRelease(ctx context.Context, ch Channel, opIDText string, reason ReopenReason, as *ReleaseReopenAssessment, cs ReopenContractSources) (*ReopenForReleaseResult, error) {
	opID, ok := parseOperationID(opIDText)
	if !ok {
		return nil, ErrNotFound
	}
	if as.Eligible {
		want := ReleaseReopenRequired
		if reason == ReopenReasonUndeterminable {
			want = ReleaseReopenNeedsHuman
		}
		if as.Verdict != want || as.Assessment == nil {
			return nil, ErrConflict
		}
	}
	actor, err := s.resolveActor()
	if err != nil {
		return nil, err
	}
	// 戻す前に、終わっていないタスクの契約の実行を読む（running か読めなければ戻さない）。
	var mark *taskRunMark
	var stale []int64
	if as.Eligible {
		if mark, stale, err = s.readTaskRunBeforeReopen(ctx, opID, cs); err != nil {
			return nil, err
		}
	}
	if s.reopenReadDone != nil {
		s.reopenReadDone()
	}
	var res *ReopenForReleaseResult
	err = s.mutateAs(ctx, actor, ch, VerificationNone, func(tx *sql.Tx, rec *activityRecorder) error {
		if as.Eligible {
			row, err := loadOperationRow(ctx, tx, opID)
			if err != nil {
				return err
			}
			var ref *string
			if row.Ref.Valid {
				ref = &row.Ref.String
			}
			verified, err := latestVerifiedHead(ctx, tx, ref)
			if err != nil {
				return err
			}
			if verified == nil || *verified != as.Assessment.VerifiedHead {
				return ErrConflict
			}
			// 読みからこの書き込みまでの間に、タスクの実行が「入れてよい」を受けていたら、戻さない。
			if err := taskRunUnchangedInTx(ctx, tx, row.ChallengeID, mark); err != nil {
				return err
			}
			// 読みの時点で止まっていた試行を閉じる（下の書き込みが終わっていない試行を数えて止めるので、その前に）。
			if err := closeStaleAttemptsInTx(ctx, tx, stale, rec.at); err != nil {
				return err
			}
		}
		if !as.Eligible {
			// 判定の時点で戻す対象でなかった。判定から書き込みまでの間に対象になっていても、core が確かめていない理由では戻さない。
			row, err := loadOperationRow(ctx, tx, opID)
			if err != nil {
				return err
			}
			res = &ReopenForReleaseResult{ChallengeID: formatChallengeID(row.ChallengeID), ClosedOperationID: formatOperationID(opID)}
			return nil
		}
		var extra map[string]any
		if len(stale) > 0 {
			extra = map[string]any{"interrupted_attempt_ids": stale}
		}
		var err error
		res, err = reopenForReleaseInTx(ctx, tx, rec, opID, reason, extra)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// reopenForReleaseInTx は ReopenChallengeForRelease の本体。呼び出し元のトランザクションの中で動く
// （呼ぶのは ReopenChallengeForRelease だけ）。
// extra は課題の作業ログの after に足す項目（本番反映の段が試行の結果・契機を載せる。nil 可）。
func reopenForReleaseInTx(ctx context.Context, tx *sql.Tx, rec *activityRecorder, opID int64, reason ReopenReason, extra map[string]any) (*ReopenForReleaseResult, error) {
	row, err := loadOperationRow(ctx, tx, opID)
	if err != nil {
		return nil, err
	}
	res := &ReopenForReleaseResult{ChallengeID: formatChallengeID(row.ChallengeID), ClosedOperationID: formatOperationID(opID)}
	if row.Kind != string(OperationKindRelease) || (row.State != OperationStateApproved && row.State != OperationStatePending) {
		return res, nil
	}
	current, err := loadChallenge(ctx, tx, row.ChallengeID)
	if err != nil {
		return nil, err
	}
	tr, ok := LookupRestricted(current.Status, OpReopenForRelease)
	if !ok {
		return res, nil
	}

	// 読み（readTaskRunBeforeReopen）からこの書き込みまでの間に、別のプロセスの反映の段が反映の依頼を始めたかもしれない。
	// 取り消されていない反映の依頼を残したまま課題を検証中へ戻さないよう、この書き込みの中で確かめ直す（在れば何も書かない）。
	var openReflect int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM contract_run WHERE challenge_id = ? AND kind = ? AND ended_at IS NULL`,
		row.ChallengeID, contractRunKindReflect).Scan(&openReflect); err != nil {
		return nil, err
	}
	if openReflect > 0 {
		return nil, errReopenBlockedByRun
	}
	// 反映の依頼を始めている最中（contract_run の行がまだ無く、run の行だけがある）と、「入れてよい」を送っている最中（この課題の反映の操作のどれかに
	// 終わっていない試行がある）も、同じく何も書かず戻さない。
	var openRuns, openAttempts int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM run WHERE challenge_id = ? AND kind = 'contract' AND result IS NULL`, row.ChallengeID).Scan(&openRuns); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM operation_execution WHERE ended_at IS NULL AND operation_id IN (SELECT id FROM operation WHERE challenge_id = ? AND kind = ?)`,
		row.ChallengeID, string(OperationKindRelease)).Scan(&openAttempts); err != nil {
		return nil, err
	}
	if openRuns > 0 || openAttempts > 0 {
		return nil, errReopenBlockedByRun
	}

	nowStr := formatTimestamp(rec.at)

	// 同じ課題のほかの承認待ち・承認済みの release も置き換える（前の完了確認が置き換えられるので、
	// その承認で同時に承認された release を、課題が検証中・進行中の間に実行させない）。実行の試行が終わっている
	// release だけがここへ来る（終わっていない試行が課題のどれかにあれば、上で何も書かず競合で終えている）。新しい操作を作る前に選ぶ。
	siblings, err := siblingReleasesToSupersede(ctx, tx, row.ChallengeID, opID)
	if err != nil {
		return nil, err
	}
	newID, err := supersedeReleaseInTx(ctx, tx, rec, row, opID, nowStr)
	if err != nil {
		return nil, err
	}
	var siblingNew []string
	for _, sid := range siblings {
		srow, err := loadOperationRow(ctx, tx, sid)
		if err != nil {
			return nil, err
		}
		nid, err := supersedeReleaseInTx(ctx, tx, rec, srow, sid, nowStr)
		if err != nil {
			return nil, err
		}
		siblingNew = append(siblingNew, formatOperationID(nid))
	}

	// 有効な前の完了確認を「置き換えられた」にする（置き換えた承認は、次の完了確認が成立したときに結ぶ）。
	var supersededApproval sql.NullInt64
	err = tx.QueryRowContext(ctx,
		`SELECT MAX(id) FROM approval WHERE challenge_id = ? AND kind = ? AND decision = ? AND superseded_at IS NULL`,
		row.ChallengeID, string(ApprovalKindCompletion), string(ApprovalDecisionApproved)).Scan(&supersededApproval)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE approval SET superseded_at = ?, superseded_reason = ? WHERE challenge_id = ? AND kind = ? AND decision = ? AND superseded_at IS NULL`,
		nowStr, string(reason), row.ChallengeID, string(ApprovalKindCompletion), string(ApprovalDecisionApproved)); err != nil {
		return nil, err
	}

	var approvalArg any
	if supersededApproval.Valid {
		approvalArg = supersededApproval.Int64
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO challenge_reopen (challenge_id, reason, operation_id, new_operation_id, superseded_approval_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		row.ChallengeID, string(reason), opID, newID, approvalArg, nowStr); err != nil {
		return nil, err
	}

	// 課題を検証中へ戻す。
	newVersion := current.Version + 1
	upd, err := tx.ExecContext(ctx,
		`UPDATE challenge SET status = ?, version = ?, updated_at = ? WHERE id = ? AND version = ? AND status = ?`,
		string(tr.Target.Fixed), newVersion, nowStr, row.ChallengeID, current.Version, string(current.Status))
	if err != nil {
		return nil, err
	}
	if n, err := upd.RowsAffected(); err != nil {
		return nil, err
	} else if n != 1 {
		return nil, fmt.Errorf("core: reopen for release: expected to reopen challenge %s, updated %d rows", res.ChallengeID, n)
	}

	// 課題が検証中へ戻るので、承認済みの計画の版の done のタスクを verifying にする。統合先を使う課題は、タスクを済みのままにする
	// （戻した後の J5 は、課題の単位の確かめで、反映の操作の成果物を読む。タスクごとの検証はやり直さない）。
	if usesIntegration, err := challengeUsesIntegration(ctx, tx, row.ChallengeID); err != nil {
		return nil, err
	} else if usesIntegration == nil || !*usesIntegration {
		if err := reverifyDoneTasks(ctx, tx, rec, row.ChallengeID); err != nil {
			return nil, err
		}
	}
	// 承認し直した後に、もう一度「入れてよい」を返せるよう、対応する契約の実行の通した中身の記録を消す。
	if err := clearLandRefs(ctx, tx, row.ChallengeID); err != nil {
		return nil, err
	}

	newOpID := formatOperationID(newID)
	challengeAfter := map[string]any{
		"status": string(tr.Target.Fixed), "version": newVersion, "reason": string(reason),
		"operation_id": formatOperationID(opID), "new_operation_id": newOpID,
	}
	if len(siblingNew) > 0 {
		challengeAfter["superseded_sibling_new_operation_ids"] = siblingNew
	}
	for k, v := range extra {
		challengeAfter[k] = v
	}
	if err := rec.record("challenge", row.ChallengeID, string(OpReopenForRelease),
		map[string]any{"status": string(current.Status)}, challengeAfter); err != nil {
		return nil, err
	}

	res.Reopened = true
	res.NewOperationID = newOpID
	return res, nil
}

// supersedeReleaseInTx は release 1 件（row。状態は pending か approved）を closed（理由 superseded）にし、
// 同じ種類・要約・参照の未承認の release を作って古い操作と結び、両方の作業ログを残す。新しい操作の内部 ID を返す。
func supersedeReleaseInTx(ctx context.Context, tx *sql.Tx, rec *activityRecorder, row *operationRow, opID int64, nowStr string) (int64, error) {
	ins, err := tx.ExecContext(ctx,
		`INSERT INTO operation (challenge_id, kind, summary, ref, state, version, created_at, supersedes_operation_id) VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
		row.ChallengeID, row.Kind, row.Summary, nullableNullString(row.Ref), string(OperationStatePending), nowStr, opID)
	if err != nil {
		return 0, err
	}
	newID, err := ins.LastInsertId()
	if err != nil {
		return 0, err
	}
	oldRes, err := tx.ExecContext(ctx,
		`UPDATE operation SET state = ?, version = ?, closed_reason = ?, closed_at = ? WHERE id = ? AND version = ? AND state = ?`,
		string(OperationStateClosed), row.Version+1, string(ClosedReasonSuperseded), nowStr, opID, row.Version, string(row.State))
	if err != nil {
		return 0, err
	}
	if n, err := oldRes.RowsAffected(); err != nil {
		return 0, err
	} else if n != 1 {
		return 0, fmt.Errorf("core: reopen for release: expected to close operation %s, updated %d rows", formatOperationID(opID), n)
	}
	newOpID := formatOperationID(newID)
	if err := rec.record("operation", opID, ActivityActionOpClose,
		map[string]any{"state": string(row.State)},
		map[string]any{"state": string(OperationStateClosed), "version": row.Version + 1, "closed_reason": string(ClosedReasonSuperseded), "superseded_by": newOpID}); err != nil {
		return 0, err
	}
	var refVal any
	if row.Ref.Valid {
		refVal = row.Ref.String
	}
	if err := rec.record("operation", newID, "op_add", nil, map[string]any{
		"operation_id": newOpID, "kind": row.Kind, "summary": row.Summary, "ref": refVal,
		"state": string(OperationStatePending), "supersedes_operation_id": formatOperationID(opID),
	}); err != nil {
		return 0, err
	}
	return newID, nil
}

// siblingReleasesToSupersede は課題 cid の、exceptOpID 以外の承認待ち・承認済みの release のうち、終わっていない
// 実行の試行が無いものの内部 ID を昇順に返す。
func siblingReleasesToSupersede(ctx context.Context, tx *sql.Tx, cid, exceptOpID int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM operation WHERE challenge_id = ? AND kind = ? AND state IN (?, ?) AND id <> ? ORDER BY id ASC`,
		cid, string(OperationKindRelease), string(OperationStatePending), string(OperationStateApproved), exceptOpID)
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
	if err := rows.Close(); err != nil {
		return nil, err
	}
	var out []int64
	for _, id := range ids {
		last, err := latestOperationExecution(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if last != nil && last.open() {
			continue
		}
		out = append(out, id)
	}
	return out, nil
}

// nullableNullString は sql.NullString を SQL のバインド値（NULL 相当の nil か文字列）にする。
func nullableNullString(s sql.NullString) any {
	if !s.Valid {
		return nil
	}
	return s.String
}

// linkSupersededApprovals は、本番反映のやり直しで置き換えられた前の完了確認（置き換えた承認がまだ無いもの）に、
// いま成立した完了確認 newApprovalID を結ぶ。完了確認（T13・T14）の書き込みと同じトランザクションで呼ぶ。
func linkSupersededApprovals(ctx context.Context, tx *sql.Tx, challengeID, newApprovalID int64) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE approval SET superseded_by_approval_id = ?
		 WHERE challenge_id = ? AND kind = ? AND superseded_at IS NOT NULL AND superseded_by_approval_id IS NULL AND id <> ?`,
		newApprovalID, challengeID, string(ApprovalKindCompletion), newApprovalID)
	return err
}

// labelReopenReason は委譲のブリーフを書く判断点（J3）の入力で、完了から戻した理由を渡すデータの区画の名前。
const labelReopenReason = "main マージのやり直し"

// reopenNote は、課題を完了から戻した記録のうち、その課題の最後の委譲より新しいもの。
type reopenNote struct {
	Reason ReopenReason
	// Ref は立て直す release の参照（PR の URL。参照が無い release は空）。
	Ref string
}

// loadReopenNote は、課題の最後の戻した記録が、その課題の最後の委譲の run の開始より新しいときだけ、その記録を返す
// （委譲の run が無ければ、戻した記録があれば返す）。追従の委譲が一度起動した後は返さない。
func loadReopenNote(ctx context.Context, tx *sql.Tx, challengeID int64) (*reopenNote, error) {
	return loadReopenNoteAfterRuns(ctx, tx, challengeID, "'delegate', 'contract'")
}

// runStartedOnOrAfter は、課題の runKinds の run のうち最後の開始が at（timestampLayout の文字列）以後か。
// 「記録が最後の run より新しいか」の比べ方の共通部（T15・T18 の配達済みの判定）。runKinds は定数だけを渡す。
func runStartedOnOrAfter(ctx context.Context, tx *sql.Tx, challengeID int64, runKinds, at string) (bool, error) {
	var lastRun sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT MAX(`+runLastStartedExpr+`) FROM run WHERE challenge_id = ? AND operation_id IS NULL AND kind IN (`+runKinds+`)`, challengeID).Scan(&lastRun); err != nil {
		return false, err
	}
	return lastRun.Valid && lastRun.String >= at, nil
}

// loadReopenNoteAfterRuns は loadReopenNote の本体。runKinds は比べる run の種類の SQL の列（定数だけを渡す）。
func loadReopenNoteAfterRuns(ctx context.Context, tx *sql.Tx, challengeID int64, runKinds string) (*reopenNote, error) {
	var reason string
	var ref sql.NullString
	var createdAt string
	err := tx.QueryRowContext(ctx,
		`SELECT r.reason, o.ref, r.created_at FROM challenge_reopen r JOIN operation o ON o.id = r.operation_id
		 WHERE r.challenge_id = ? ORDER BY r.id DESC LIMIT 1`, challengeID).Scan(&reason, &ref, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	started, err := runStartedOnOrAfter(ctx, tx, challengeID, runKinds, createdAt)
	if err != nil || started {
		return nil, err
	}
	return &reopenNote{Reason: ReopenReason(reason), Ref: ref.String}, nil
}

// formatReopenSection は J3 の入力の区画「本番反映のやり直し」の本文。課題が完了確認を受けた後に本番反映の段で
// 完了から戻され、検証の後に進行中へ戻ったこと、戻した理由と PR、委譲先にやらせること（検証の後に入った変更を含めた中身を、達成条件を
// 満たすよう直し、検査を通し、同じ PR へ反映する。新しい PR を作らない）を書く。
func formatReopenSection(n *reopenNote, defaultBranch string) string {
	pr := "この課題の PR"
	if n.Ref != "" {
		pr = "PR " + n.Ref
	}
	var b strings.Builder
	b.WriteString("この課題は完了確認を受けたが、main マージの段で完了から戻され、完了の検証で達成条件を満たさないと判定されて進行中へ戻った。\n")
	switch n.Reason {
	case ReopenReasonContentChanged:
		fmt.Fprintf(&b, "理由: 検証の後に、%s へ既定ブランチ（%s）の取り込み以外の変更が入った。入った変更を含めた中身が検証で満たされなかった。\n", pr, defaultBranch)
	case ReopenReasonUndeterminable:
		fmt.Fprintf(&b, "理由: 検証の後に、%s の head が動き、既定ブランチ（%s）の取り込みだけとは確かめられなかった（人が完了から戻した）。動いた中身が検証で満たされなかった。\n", pr, defaultBranch)
	case ReopenReasonLimitReached:
		fmt.Fprintf(&b, "理由: main マージの段で、%s が既定ブランチ（%s）へマージできない状態が連続の上限に達した。\n", pr, defaultBranch)
	default:
		fmt.Fprintf(&b, "理由: main マージの段で、%s が既定ブランチ（%s）へマージできなくなった。\n", pr, defaultBranch)
	}
	b.WriteString("やること: 検証の後に入った変更を含めた中身が、承認済みの計画の達成条件を満たすよう直し、リポジトリの検査（テスト等）を通して、同じ PR へ追加する。新しい PR を作らない。")
	return b.String()
}
