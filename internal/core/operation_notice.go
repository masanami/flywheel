package core

// このファイルは、画面の判断の操作の応答に付ける知らせ（docs/features/operation-feedback.md）の文を作るための、読み取りだけの問い合わせ。

import (
	"context"
	"database/sql"
)

// IsProposalChallenge は課題 id（"C-<n>"）が提案（Issue・改修の提案で、対話の欄の依頼でないもの）かを返す。
func (s *Store) IsProposalChallenge(ctx context.Context, id string) (bool, error) {
	cid, ok := parseChallengeID(id)
	if !ok {
		return false, ErrNotFound
	}
	var f proposalFacts
	var direct bool
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		f, err = loadProposalFacts(ctx, tx, cid)
		if err != nil || !f.Proposal {
			return err
		}
		// 最新の計画がオーナーの直接の指示で作られたものは依頼で、提案ではない（画面の「提案か」と同じ）。
		direct, err = latestPlanIsDirect(ctx, tx, cid)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return false, err
	}
	return f.Proposal && !direct, nil
}

// CountOpenQuestions は課題 id（"C-<n>"）の、答えも閉じもされていない、オーナーへの問い（種類が人の保留）の数。
func (s *Store) CountOpenQuestions(ctx context.Context, id string) (int, error) {
	cid, ok := parseChallengeID(id)
	if !ok {
		return 0, ErrNotFound
	}
	var n int
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM hold WHERE challenge_id = ? AND kind = ? AND answer IS NULL AND closed_at IS NULL`,
			cid, string(HoldKindHuman)).Scan(&n)
	})
	if err = classifyReadWriteErr(err); err != nil {
		return 0, err
	}
	return n, nil
}
