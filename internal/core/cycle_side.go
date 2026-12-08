package core

// このファイルは、サイクルの側（計画の側・実行の側・振り返りの側）と、課題をどちらの側が受け持つかの決め方を持つ
// （docs/features/core-redesign.md §側と、課題の受け持ち）。側は課題に記録せず、承認・保留の記録から毎回決める。

import (
	"context"
	"database/sql"
	"errors"
)

// CycleSide はサイクルの側。
type CycleSide string

// CycleSide の値。CycleSideNone は「どちらでもない」（課題の受け持ち）と「側を分けない」（周）を表す。
// CycleSideRetro は課題を受け持たず、学びと改修の提案だけを受け持つ。
const (
	CycleSideNone  CycleSide = ""
	CycleSidePlan  CycleSide = "plan"
	CycleSideExec  CycleSide = "exec"
	CycleSideRetro CycleSide = "retro"
)

func (s CycleSide) validOrNone() bool {
	return s == CycleSideNone || s == CycleSidePlan || s == CycleSideExec || s == CycleSideRetro
}

// ChallengeSide は課題 challengeID（"C-<n>"）を受け持つ側を返す（読むだけ）。課題が無ければ ErrNotFound。
func (s *Store) ChallengeSide(ctx context.Context, challengeID string) (CycleSide, error) {
	cid, ok := parseChallengeID(challengeID)
	if !ok {
		return CycleSideNone, ErrNotFound
	}
	var side CycleSide
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		v, err := challengeSideTx(ctx, tx, cid)
		side = v
		return err
	})
	if err != nil {
		return CycleSideNone, classifyReadWriteErr(err)
	}
	return side, nil
}

// challengeSideTx は課題の受け持ちを決める唯一の実装。上から順に当てはめる。
//   - done・withdrawn → どちらでもない
//   - unclassified・classified・awaiting_plan_approval → plan（計画を作る段の対象の状態。統合先を使う課題の完了の差し戻しは、
//     承認済みの版のまま classified へ戻るので、承認の記録だけでは決められない）
//   - 最新の計画の版に承認があり、その承認より後に作り直しの回答も計画の差し戻しも無い → exec
//   - それ以外 → plan
//
// 保留中（awaiting_human）の課題も同じ決め方で、承認済みの計画があれば exec。
func challengeSideTx(ctx context.Context, tx *sql.Tx, cid int64) (CycleSide, error) {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM challenge WHERE id = ?`, cid).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return CycleSideNone, ErrNotFound
	}
	if err != nil {
		return CycleSideNone, err
	}
	switch Status(status) {
	case StatusDone, StatusWithdrawn:
		return CycleSideNone, nil
	case StatusUnclassified, StatusClassified, StatusAwaitingPlanApproval:
		return CycleSidePlan, nil
	}

	version, ok, err := latestPlanVersion(ctx, tx, cid)
	if err != nil || !ok {
		return CycleSidePlan, err
	}
	var approved bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM approval WHERE challenge_id = ? AND kind = ? AND decision = ? AND plan_version = ?)`,
		cid, string(ApprovalKindPlan), string(ApprovalDecisionApproved), version).Scan(&approved); err != nil {
		return CycleSideNone, err
	}
	if !approved {
		return CycleSidePlan, nil
	}
	replanned, err := replannedAfterApproval(ctx, tx, cid)
	if err != nil || replanned {
		return CycleSidePlan, err
	}
	return CycleSideExec, nil
}

// replannedAfterApproval は、課題の最後の計画の承認より後に、計画の差し戻しか作り直しの回答が記録されたか。
// 承認・差し戻し・回答は表が分かれていて時刻は巻き戻りうるので、どれも残す作業ログの ID の順で比べる。
func replannedAfterApproval(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var found bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM activity r WHERE r.entity = 'challenge' AND r.entity_id = ?1
		AND (json_extract(r.after, '$.replan') = 1
		    OR (json_extract(r.after, '$.approval_kind') = ?2 AND json_extract(r.after, '$.decision') = ?3))
		AND r.id > (SELECT COALESCE(MAX(a.id), 0) FROM activity a WHERE a.entity = 'challenge' AND a.entity_id = ?1
		    AND json_extract(a.after, '$.approval_kind') = ?2 AND json_extract(a.after, '$.decision') = ?4))`,
		cid, string(ApprovalKindPlan), string(ApprovalDecisionRejected), string(ApprovalDecisionApproved),
	).Scan(&found)
	return found, err
}

// cycleSideKey は、走っている周の側を段の中へ伝える context の鍵。段の並び・状態の確認の対象・数え・進みの判定は、この値を読む。
// 値が無い（側を分けない周・個別の操作）ときは、どちらの側の分も扱う。
type cycleSideKey struct{}

func withCycleSide(ctx context.Context, side CycleSide) context.Context {
	return context.WithValue(ctx, cycleSideKey{}, side)
}

func cycleSideOf(ctx context.Context) CycleSide {
	side, _ := ctx.Value(cycleSideKey{}).(CycleSide)
	return side
}

// sideOfCycle は周 cycleID の記録の側を返す（側を分けない周・記録の無い周は空）。
func (s *Store) sideOfCycle(ctx context.Context, cycleID string) (CycleSide, error) {
	id, ok := parseCycleID(cycleID)
	if !ok {
		return CycleSideNone, nil
	}
	var side string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(side, '') FROM cycle WHERE id = ?`, id).Scan(&side)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return CycleSide(side), classifyReadWriteErr(err)
}

// withoutOtherSideChallengesTx は、段の対象の課題の一覧から、context の側ではない側が受け持つ課題を外す
// （側を分けないときは何も外さない）。
func withoutOtherSideChallengesTx(ctx context.Context, tx *sql.Tx, challenges []Challenge) ([]Challenge, error) {
	side := cycleSideOf(ctx)
	if side == CycleSideNone {
		return challenges, nil
	}
	out := challenges[:0]
	for _, c := range challenges {
		cid, ok := parseChallengeID(c.ID)
		if !ok {
			continue
		}
		got, err := challengeSideTx(ctx, tx, cid)
		if err != nil {
			return nil, err
		}
		if got == side || got == CycleSideNone {
			out = append(out, c)
		}
	}
	return out, nil
}

// sideAllowsTx は、context の側が課題 cid を受け持つか（側を分けないときは常に真）。スーパーバイザーの保留の選びと
// 進みの判定が使う。
func sideAllowsTx(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	side := cycleSideOf(ctx)
	if side == CycleSideNone {
		return true, nil
	}
	got, err := challengeSideTx(ctx, tx, cid)
	return got == side, err
}

// runSideCond は、実行の記録を context の側の分に絞る SQL の条件（" AND …"。側を分けないときは空）。実行の持ち主は、課題の側ではなく
// 記録そのもので決める。spec は、記録が仕様の下書きの実行であることを表す SQL の式。下書きの実行は計画の側、ほかは実行の側が持つ。
func runSideCond(ctx context.Context, spec string) string {
	switch cycleSideOf(ctx) {
	case CycleSidePlan:
		return ` AND ` + spec
	case CycleSideExec:
		return ` AND NOT ` + spec
	case CycleSideRetro:
		return ` AND 0`
	}
	return ""
}
