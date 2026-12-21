package core

// このファイルは反映の段（release_exec.go）の、コンフリクトの解消の確かめ（S3c）の道を持つ
// （docs/features/core-redesign.md §反映の段・§コンフリクトの解消の確かめ）。
//
//   - 見分け（classifyFixMove）: 見分けの起点（通した中身 fix_verified_ref があればそれ、無ければ承認した中身）からいまの中身への変わり方を、
//     上流の比較の口で core が自分で読んで見分ける（委譲先の申告は使わない。取り込みのほかにコミットが 1 つでも足されていればコンフリクトの解消の道に入らない）。
//   - コンフリクトの解消あり: 承認は取り消さず、いまの中身を確かめ待ちの中身（fix_pending_ref）に記録し、反映の試行の結果 waiting_fix_check を残す。
//     課題は完了のまま、commands.resume は呼ばない。確かめ（J5）は別の口が行う。
//   - 確かめが通らなかった中身（fix_rejected_ref）と同じ中身なら、結果 head_changed の道（承認を取り消す）。
//   - J5 の結果の書き込みの口（反映先宛て。writeReflectFix）。

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// fixMoveOutcome は見分けの結果。
type fixMoveOutcome int

const (
	// fixMoveProceed は、起点と同じ・取り込みだけ（S3a のまま。チェックを確かめて進む）。
	fixMoveProceed fixMoveOutcome = iota
	// fixMoveConflictFix は、コンフリクトの解消あり。
	fixMoveConflictFix
	// fixMoveContentChanged は、関係のない変更あり・判定できない（S3a のまま。承認を取り消す）。
	fixMoveContentChanged
	// fixMoveRejected は、いまの中身が確かめの通らなかった中身と同じ（承認を取り消す）。
	fixMoveRejected
)

type releaseFixMove struct {
	outcome fixMoveOutcome
	// origin は見分けの起点（通した中身 fix_verified_ref があればそれ、無ければ承認した中身）。outcome が fixMoveProceed のときだけ入る。
	// いまの中身が起点と違えば、起点から取り込みだけで動いた中身（その起点のチェックを、取り込んだ後の先頭の根拠にできる）。
	origin string
	// detail は outcome が fixMoveContentChanged のとき、確かめに回せなかった理由（記録を根拠に広げた見分けだけ。無ければ空）。
	detail string
}

// fixRejectedDetail は、確かめが通らなかった中身で head_changed にした試行の記録の詳細。reason は確かめが書いた、何が変わったか・なぜ確かめられなかったか（無ければ空）。
func fixRejectedDetail(ref, reason string) string {
	d := fmt.Sprintf("the conflict-fix check did not pass for %s", ref)
	if reason != "" {
		d += ": " + reason
	}
	return d
}

// 直しの種類（作業ログ conflict_fix_passed・conflict_fix_rejected の after の kind）。
const (
	// fixKindConflict は、既定ブランチの取り込みで直したファイルだけ（衝突の解消）。
	fixKindConflict = "conflict_fix"
	// fixKindCheck は、普通のコミットを含む（検査の失敗の直し。取り込み・衝突の解消が混ざってよい）。
	fixKindCheck = "check_fix"
)

func fixKindOf(ch HeadChange) string {
	if ch.Kind == HeadChangeFixCommits {
		return fixKindCheck
	}
	return fixKindConflict
}

// fixFileNames は、確かめた差分（衝突の解消のファイルと、直しのコミットのファイル）の名前を、現れた順に重複なく返す（無ければ空のスライス。nil でない）。
func fixFileNames(ch HeadChange) []string {
	out := conflictFixFileNames(ch.ConflictFixes)
	seen := map[string]bool{}
	for _, n := range out {
		seen[n] = true
	}
	for _, c := range ch.FixCommits {
		for _, f := range c.Files {
			if !seen[f.Filename] {
				seen[f.Filename] = true
				out = append(out, f.Filename)
			}
		}
	}
	return out
}

// releaseFixRecords は、反映の操作 opID の「直す」と答えた記録のうち、最後の承認より後のものを古い順に返す（上げ直して実行が替わっても、同じ操作の記録は数える。
// 別の操作の記録・承認し直す前の記録は数えない。オーナーの回答とスーパーバイザーの答えの両方）。承認の記録が無ければ空。
func (s *Store) releaseFixRecords(ctx context.Context, opID int64) ([]OperationFixAnswer, error) {
	var decidedAt sql.NullString
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT decided_at FROM approval WHERE operation_id = ? AND kind = ? AND decision = ? ORDER BY id DESC LIMIT 1`,
			opID, string(ApprovalKindRelease), string(ApprovalDecisionApproved)).Scan(&decidedAt)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	approvedAt, err := parseTimestamp(decidedAt.String)
	if err != nil {
		return nil, err
	}
	all, err := s.OperationFixAnswers(ctx, formatOperationID(opID))
	if err != nil {
		return nil, err
	}
	var out []OperationFixAnswer
	for _, a := range all {
		if a.AnsweredAt.After(approvedAt) {
			out = append(out, a)
		}
	}
	return out, nil
}

// lastFixRejectedReason は、反映の操作 opID の確かめが ref を通さなかったときに残した理由（作業ログ conflict_fix_rejected の最後のもの）。無ければ空。
func (s *Store) lastFixRejectedReason(ctx context.Context, opID int64, ref string) string {
	var after sql.NullString
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT after FROM activity WHERE entity = 'operation' AND entity_id = ? AND action = ?
			AND json_extract(after, '$.ref') = ? ORDER BY id DESC LIMIT 1`, opID, ActivityActionConflictFixRejected, ref).Scan(&after)
	})
	if err != nil || !after.Valid {
		return ""
	}
	var a struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal([]byte(after.String), &a)
	return a.Reason
}

// classifyFixMove は、対応する契約の実行 run があるときの、いまの中身 head の見分け。ストアは書かない。
//
// allowFixCommits が真（この操作に、最後の承認より後の「直す」の答えの記録がある）のとき、取り込み・衝突の解消のほかに普通のコミットが足されていても、
// 検査の失敗の直しとして確かめ待ちにする（ClassifyHeadChangeWithFixes）。偽のときは、普通のコミットは中身の変更（承認を取り消す）のまま。
func (s *Store) classifyFixMove(ctx context.Context, opts ReleaseExecOptions, run *releaseRun, repo, base, approvedHead, head string, allowFixCommits bool) releaseFixMove {
	if r := run.row.FixRejectedRef; r != "" && head == r {
		return releaseFixMove{outcome: fixMoveRejected}
	}
	if head == approvedHead {
		return releaseFixMove{outcome: fixMoveProceed, origin: head}
	}
	origin := approvedHead
	if v := run.row.FixVerifiedRef; v != "" {
		origin = v
	}
	if head == origin {
		return releaseFixMove{outcome: fixMoveProceed, origin: origin}
	}
	classify := ClassifyHeadChange
	if allowFixCommits {
		classify = ClassifyHeadChangeWithFixes
	}
	ch := classify(ctx, opts.Compare, repo, base, origin, head)
	switch classifyContentMove(ch) {
	case contentMoveMergeInOnly:
		return releaseFixMove{outcome: fixMoveProceed, origin: origin}
	case contentMoveConflictFix, contentMoveCheckFix:
		return releaseFixMove{outcome: fixMoveConflictFix}
	}
	mv := releaseFixMove{outcome: fixMoveContentChanged}
	if allowFixCommits && ch.Detail != "" {
		mv.detail = "the commits added after the approval cannot be sent to the fix check: " + ch.Detail
	}
	return mv
}

// applyReleaseFixWrites は結果を書く書き込み（finishReleaseAttempt）の中で、確かめ待ちの中身の記録（すでにあれば、いまの中身に改める）・
// コンフリクトの解消ありでなくなったときの確かめ待ちの中身の消去・通らなかった中身の消去を行う。
func applyReleaseFixWrites(ctx context.Context, tx *sql.Tx, j releaseJudgment, written ExecutionResult) error {
	if j.run == nil || !j.run.fixEligible {
		return nil
	}
	id := j.run.row.ID
	if j.clearFixRejected {
		if _, err := tx.ExecContext(ctx, `UPDATE contract_run SET fix_rejected_ref = NULL WHERE id = ? AND ended_at IS NULL`, id); err != nil {
			return err
		}
	}
	if j.clearFixPending {
		// 見分けの結果がコンフリクトの解消ありでない（起点と同じ・取り込みだけ）のに残っている確かめ待ちの中身は、もう確かめる中身ではないので消す。
		// 消すのは判定のときに読んだ値のままのときだけ。判定の間に J5 がその中身を通した中身に書いていたら、判定のときの通した中身へ戻す
		// （この判定は、その起点で見分けた）。
		stale, verified := j.run.row.FixPendingRef, j.run.row.FixVerifiedRef
		if _, err := tx.ExecContext(ctx, `UPDATE contract_run SET fix_pending_ref = NULL WHERE id = ? AND ended_at IS NULL AND fix_pending_ref = ?`, id, stale); err != nil {
			return err
		}
		if stale != verified {
			if _, err := tx.ExecContext(ctx, `UPDATE contract_run SET fix_verified_ref = NULLIF(?, '') WHERE id = ? AND ended_at IS NULL AND fix_verified_ref = ?`, verified, id, stale); err != nil {
				return err
			}
		}
	}
	if j.fixPendingRef != "" && written == ExecutionResultWaitingFixCheck {
		res, err := tx.ExecContext(ctx, `UPDATE contract_run SET fix_pending_ref = ? WHERE id = ? AND ended_at IS NULL`, j.fixPendingRef, id)
		if err := requireOneRow(res, err); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrConflict // 判定の間に契約の実行が終わった
			}
			return err
		}
	}
	return nil
}

// writeReflectFix は反映先宛て（完了の課題の、終わっていない反映の操作に対応する契約の実行）の J5 の確かめの結果の書き込みの口（j5FixWriter）。
// 書く直前の読み直し（j5FixStillCurrent）を通った後の、同じトランザクションの中で呼ばれる。反映の承認・反映の操作・課題の状態・
// 反映の試行の記録は変えない（反映の段だけが書く）。
//   - 満たしたまま: 確かめ待ちだった中身を通した中身（fix_verified_ref）に記録し、確かめ待ちの中身を消す。作業ログ conflict_fix_passed
//     （entity は反映の操作）を 1 件残す。
//   - 問題あり・判断できない・連続の失敗の上限: 確かめ待ちだった中身を通らなかった中身（fix_rejected_ref）に記録し、確かめ待ちの中身を消す。
func (s *Store) writeReflectFix(ctx context.Context, tx *sql.Tx, rec *activityRecorder, r *j5FixResult) error {
	sc := r.Scope
	rowID := sc.Target.RunRowID
	switch r.Verdict {
	case J5VerdictMet:
		res, err := tx.ExecContext(ctx, `UPDATE contract_run SET fix_verified_ref = ?, fix_pending_ref = NULL WHERE id = ? AND fix_pending_ref = ?`,
			sc.PendingRef, rowID, sc.PendingRef)
		if err := requireOneRow(res, err); err != nil {
			return err
		}
		return rec.record("operation", *sc.Target.OperationID, ActivityActionConflictFixPassed,
			map[string]any{"ref": sc.PassedRef},
			map[string]any{"ref": sc.PendingRef, "kind": fixKindOf(sc.Change), "files": fixFileNames(sc.Change), "run_id": r.RunID})
	case J5VerdictNotMet, J5VerdictUncertain:
		res, err := tx.ExecContext(ctx, `UPDATE contract_run SET fix_rejected_ref = ?, fix_pending_ref = NULL WHERE id = ? AND fix_pending_ref = ?`,
			sc.PendingRef, rowID, sc.PendingRef)
		if err := requireOneRow(res, err); err != nil {
			return err
		}
		why := r.Reason
		if r.Verdict == J5VerdictUncertain && r.Question != "" && !r.LimitReached {
			why = r.Reason + "（問い: " + r.Question + "）"
		}
		return rec.record("operation", *sc.Target.OperationID, ActivityActionConflictFixRejected,
			map[string]any{"ref": sc.PassedRef},
			map[string]any{"ref": sc.PendingRef, "kind": fixKindOf(sc.Change), "verdict": string(r.Verdict), "reason": why, "run_id": r.RunID})
	}
	return fmt.Errorf("%w: unknown verdict %q", ErrValidation, r.Verdict)
}

// returnedLandRef は、成果物がすでに入っているとき（手順 4）の、いまの中身 head が、対応する契約の実行へ「入れてよい」を付けて返すと決めた中身
// （land_ref）と同じか。land_ref は、flywheel がチェックと見分けを確かめて返すと決めたときにだけ、commands.resume の前に書く。届いた記録
// （land_delivered）は見ない。resume が失敗と返したが届いていた・届いた記録を書く前に止まった場合も、委譲先がその中身で入れたなら、flywheel が許した中身である
// （承認した中身で入れたときと同じ扱いにそろえる）。
// 委譲先が取り込み後の中身をマージのコミットで入れると、その中身は反映先の祖先になり、比較の口は取り込みだけと言えなくなるため、
// 比べる相手は land_ref にする。land_ref は 1 本の実行に 1 つで、どの操作のために返したかを持たないので、コンフリクトの解消の確かめの道に入ってよい実行
// （fixEligible。反映の依頼か、対応する操作がちょうど 1 つのタスクの実行）に限る。
// 通した中身（fix_verified_ref）は比べる相手にしない。判断点の確かめだけで通したもので、オーナーが承認した中身でも、そこから取り込みだけで動いた中身でも、
// flywheel が「入れてよい」を返すと決めた中身でもないため、返す前に入っていれば、通した中身（やそこから取り込みだけで動いた中身）でも merged_unapproved になる。
// 返した後に委譲先が land_ref からさらに取り込みだけで動かした中身で入れた場合も、land_ref と違う中身なので merged_unapproved
// （委譲先は、動かしたら新しい中身を返して待つ決まり）。
func returnedLandRef(run *releaseRun, head string) bool {
	return run != nil && run.fixEligible && run.row.LandRef != "" && head == run.row.LandRef
}
