package core

// このファイルは分類の判断点（J1）が、課題の向いている目標を入力に受けて出力し、core が記録する部分を持つ。
// 目標を付けるのは J2 ではなく J1（計画の前の課題にも目標が付くようにするため）。
// オーナーが付け・外した後（channel が invoker でない goal_attach・goal_detach が課題の作業ログにある）は、J1 は付けない。
// J1 が付けるだけで、外すことはしない。

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// loadActiveGoals は active の目標を番号の昇順で返す。
func loadActiveGoals(ctx context.Context, tx *sql.Tx) ([]Goal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+goalColumns+` FROM goal WHERE status = ? ORDER BY id`, string(GoalStatusActive))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Goal
	for rows.Next() {
		g, err := scanGoal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

// formatGoalsSection は J1 の入力の区画「目標」の本文（active の目標が無ければ空）。
func formatGoalsSection(goals []Goal) string {
	var b strings.Builder
	for _, g := range goals {
		fmt.Fprintf(&b, "%s: %s", g.ID, g.Statement)
		if g.DueDate != nil && *g.DueDate != "" {
			fmt.Fprintf(&b, "（期限: %s）", *g.DueDate)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// ownerTouchedChallengeGoals は、オーナー（invoker 以外の経路）が課題の目標を付け・外したことがあるかを返す。
func ownerTouchedChallengeGoals(ctx context.Context, tx *sql.Tx, cid int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM activity WHERE entity = 'challenge' AND entity_id = ? AND action IN (?, ?) AND channel <> ?`,
		cid, ActivityActionChallengeGoalAttach, ActivityActionChallengeGoalDetach, string(ChannelInvoker)).Scan(&n)
	return n > 0, err
}

// attachJ1Goals は J1 の出力の目標を課題へ付け、作業ログ（goal_attach。run_id は原因の run）に残す。
// オーナーが付け替えた課題には何もしない。存在しない・取り下げた目標・すでに付いている目標は飛ばす。
func attachJ1Goals(ctx context.Context, tc *transitionCtx, goalIDs []string) error {
	if len(goalIDs) == 0 {
		return nil
	}
	touched, err := ownerTouchedChallengeGoals(ctx, tc.tx, tc.id)
	if err != nil || touched {
		return err
	}
	for _, id := range goalIDs {
		gid, ok := parseGoalID(id)
		if !ok {
			continue
		}
		g, err := loadGoal(ctx, tc.tx, gid)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return err
		}
		if g.Status != GoalStatusActive {
			continue
		}
		res, err := tc.tx.ExecContext(ctx, `INSERT OR IGNORE INTO challenge_goal (challenge_id, goal_id, created_at) VALUES (?, ?, ?)`, tc.id, gid, tc.nowStr)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		if err := tc.rec.record("challenge", tc.id, ActivityActionChallengeGoalAttach, nil, map[string]any{"goal_id": g.ID}); err != nil {
			return err
		}
	}
	return nil
}
