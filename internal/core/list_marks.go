package core

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// このファイルは一覧の行に添える値（取り込み元の Issue の番号・承認したときの影響・完了した時刻）を読む。
// どれもストアには持たず、取り込み元の結び付き・不可逆操作・計画・作業ログから導く。値が導けない課題は載せない。

// ChallengeImpact は、オーナー待ちの課題を承認したときの影響（あなた待ちの一覧の行の札）。
type ChallengeImpact struct {
	// MainMerge は完了確認待ちで、承認すると同時に承認される未承認の main マージ（kind=release・state=pending）があるとき真。
	MainMerge bool
	// BudgetLimitUSD は計画の承認待ち（提案を含む）で、承認すると決まる費用の上限（課題の詳細の予算の上限と同じ値）。
	// 見込みが決められないときは nil。
	BudgetLimitUSD *float64
}

// IssueNumberOf は取り込み元の外部キー（"<owner>/<repo>#<番号>"）から Issue の番号を取り出す。形が違えば false。
func IssueNumberOf(externalKey string) (int, bool) {
	_, n, ok := parseExternalKey(externalKey)
	return n, ok
}

// loadIssueNumbers は課題の ID ごとの取り込み元の Issue の番号を読む（結び付きの無い課題・外部キーの形が違う課題は載せない）。
func loadIssueNumbers(ctx context.Context, tx *sql.Tx) (map[string]int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT challenge_id, external_key FROM source_binding`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var cid int64
		var key string
		if err := rows.Scan(&cid, &key); err != nil {
			return nil, err
		}
		if n, ok := IssueNumberOf(key); ok {
			out[formatChallengeID(cid)] = n
		}
	}
	return out, rows.Err()
}

// ListIssueNumbers は課題の ID ごとの取り込み元の Issue の番号を返す（結び付きの無い課題は載せない）。読み取り専用。
func (s *Store) ListIssueNumbers(ctx context.Context) (map[string]int, error) {
	var out map[string]int
	err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		out, err = loadIssueNumbers(ctx, tx)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

// loadChallengeImpacts は cs（オーナー待ちの課題）のうち、承認したときの影響を導ける課題の影響を読む。
// 完了確認待ちは未承認の main マージがあるときだけ、計画の承認待ちは費用の上限が決まるときだけ載せる。
func loadChallengeImpacts(ctx context.Context, tx *sql.Tx, cs []Challenge, agent *AgentDeclaration) (map[string]ChallengeImpact, error) {
	out := map[string]ChallengeImpact{}
	for _, c := range cs {
		cid, ok := parseChallengeID(c.ID)
		if !ok {
			continue
		}
		switch c.Status {
		case StatusAwaitingCompletionApproval:
			ops, err := loadOperations(ctx, tx, cid)
			if err != nil {
				return nil, err
			}
			for _, op := range ops {
				if op.Kind == OperationKindRelease && op.State == OperationStatePending {
					out[c.ID] = ChallengeImpact{MainMerge: true}
					break
				}
			}
		case StatusAwaitingPlanApproval:
			b, err := loadChallengeDetailBudget(ctx, tx, cid, c.Status, agent)
			if err != nil {
				return nil, err
			}
			if b.LimitUSD != nil {
				out[c.ID] = ChallengeImpact{BudgetLimitUSD: b.LimitUSD}
			}
		}
	}
	return out, nil
}

// challengeDoneAt は完了の課題 c が完了になった最後の時刻（作業ログの状態遷移のうち after の status が done の最後の記録の at）。
// 記録が無い（作業ログより前の）課題は nil（更新の時刻で代えない）。
func challengeDoneAt(ctx context.Context, tx *sql.Tx, cid int64) (*time.Time, error) {
	var at string
	err := tx.QueryRowContext(ctx,
		`SELECT at FROM activity WHERE entity = 'challenge' AND entity_id = ? AND json_extract(after, '$.status') = ? ORDER BY id DESC LIMIT 1`,
		cid, string(StatusDone)).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := parseTimestamp(at)
	if err != nil {
		return nil, err
	}
	return &t, nil
}
