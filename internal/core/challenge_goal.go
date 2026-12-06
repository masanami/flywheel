package core

import (
	"context"
	"database/sql"
	"errors"
)

// このファイルは課題と目標のつながり（課題 1 つに 0 個以上の目標）の付ける・外すと読み取りを持つ。付ける・外すは目標の操作と同じく
// 本人確認つき（端末か、対話で受けたことの記録〔--relayed〕、対話の欄の印）で、作業ログ（entity=challenge。課題のログに並ぶ）に残す。
// 取り下げた目標は新しく付けられない（ErrValidation）。取り下げた目標を指す既存のつながりは残り、外すことはできる。
// 画面（経路 ui・本人確認なし）からは書けない。付ける・外すは冪等で、すでに付いている・付いていないときは何も書かず作業ログも残さない。

// 作業ログ（entity=challenge）の action。課題に目標を付けた・外した記録。
const (
	ActivityActionChallengeGoalAttach = "goal_attach"
	ActivityActionChallengeGoalDetach = "goal_detach"
)

// challengeGoalColumns は目標の列に別名 g. を付けた並び（challenge_goal と JOIN して読む）。
const challengeGoalColumns = `g.id, g.statement, g.due_date, g.status, g.withdraw_reason, g.created_at, g.updated_at, g.withdrawn_at`

// PrepareChallengeGoal は付ける・外す前の本人確認の要約のために、課題の題名と目標を返す（読み取りだけ）。
// 課題か目標が存在しなければ ErrNotFound。attach が true のとき、取り下げた目標は ErrValidation（外すときは取り下げた目標も対象）。
func (s *Store) PrepareChallengeGoal(ctx context.Context, challengeID, goalID string, attach bool) (title string, g *Goal, err error) {
	rerr := s.db.Read(ctx, func(tx *sql.Tx) error {
		_, title, g, err = loadChallengeGoalTarget(ctx, tx, challengeID, goalID, attach)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	if rerr = classifyReadWriteErr(rerr); rerr != nil {
		return "", nil, rerr
	}
	return title, g, nil
}

func loadChallengeGoalTarget(ctx context.Context, tx *sql.Tx, challengeID, goalID string, attach bool) (int64, string, *Goal, error) {
	cid, ok := parseChallengeID(challengeID)
	if !ok {
		return 0, "", nil, ErrNotFound
	}
	var title string
	if err := tx.QueryRowContext(ctx, `SELECT title FROM challenge WHERE id = ?`, cid).Scan(&title); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "", nil, ErrNotFound
		}
		return 0, "", nil, err
	}
	gid, ok := parseGoalID(goalID)
	if !ok {
		return 0, "", nil, ErrNotFound
	}
	g, err := loadGoal(ctx, tx, gid)
	if err != nil {
		return 0, "", nil, err
	}
	if attach && g.Status != GoalStatusActive {
		return 0, "", nil, ErrValidation
	}
	return cid, title, g, nil
}

// AttachGoal は課題に active の目標を付ける。本人確認の対象は課題の ID。すでに付いていれば何も書かない。
func (s *Store) AttachGoal(ctx context.Context, challengeID, goalID string, att Attestation) error {
	return s.setChallengeGoal(ctx, challengeID, goalID, att, true)
}

// DetachGoal は課題から目標を外す（取り下げた目標も外せる）。本人確認の対象は課題の ID。付いていなければ何も書かない。
func (s *Store) DetachGoal(ctx context.Context, challengeID, goalID string, att Attestation) error {
	return s.setChallengeGoal(ctx, challengeID, goalID, att, false)
}

func (s *Store) setChallengeGoal(ctx context.Context, challengeID, goalID string, att Attestation, attach bool) error {
	act, action := actionGoalDetach, ActivityActionChallengeGoalDetach
	if attach {
		act, action = actionGoalAttach, ActivityActionChallengeGoalAttach
	}
	if err := goalAttestation(att, challengeID, act); err != nil {
		return err
	}
	return s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, act, ""); err != nil {
			return err
		}
		cid, _, g, err := loadChallengeGoalTarget(ctx, tx, challengeID, goalID, attach)
		if err != nil {
			return err
		}
		gid, _ := parseGoalID(g.ID)
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM challenge_goal WHERE challenge_id = ? AND goal_id = ?`, cid, gid).Scan(&n); err != nil {
			return err
		}
		if (n > 0) == attach {
			return nil
		}
		if attach {
			if _, err := tx.ExecContext(ctx, `INSERT INTO challenge_goal (challenge_id, goal_id, created_at) VALUES (?, ?, ?)`, cid, gid, formatTimestamp(rec.at)); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `DELETE FROM challenge_goal WHERE challenge_id = ? AND goal_id = ?`, cid, gid); err != nil {
			return err
		}
		after := map[string]any{"goal_id": g.ID}
		att.addRelayTo(after)
		return rec.record("challenge", cid, action, nil, after)
	})
}

// loadChallengeGoals は課題 cid の目標を目標の番号の昇順で返す（取り下げた目標も含む。無ければ空のスライス）。
func loadChallengeGoals(ctx context.Context, tx *sql.Tx, cid int64) ([]Goal, error) {
	m, err := queryChallengeGoals(ctx, tx, `WHERE cg.challenge_id = ?`, cid)
	if err != nil {
		return nil, err
	}
	if gs := m[formatChallengeID(cid)]; gs != nil {
		return gs, nil
	}
	return []Goal{}, nil
}

// ListChallengeGoals は課題の ID（"C-<n>"）ごとの目標を返す（目標の番号の昇順。取り下げた目標も含む。目標の無い課題は載せない。読み取りだけ）。
func (s *Store) ListChallengeGoals(ctx context.Context) (map[string][]Goal, error) {
	var out map[string][]Goal
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = queryChallengeGoals(ctx, tx, ``)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

func queryChallengeGoals(ctx context.Context, tx *sql.Tx, where string, args ...any) (map[string][]Goal, error) {
	rows, err := tx.QueryContext(ctx, `SELECT cg.challenge_id, `+challengeGoalColumns+` FROM challenge_goal cg JOIN goal g ON g.id = cg.goal_id `+where+` ORDER BY cg.challenge_id, g.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]Goal{}
	for rows.Next() {
		var cid int64
		var (
			id                         int64
			statement, status          string
			due, reason, withdrawnStr  sql.NullString
			createdAtStr, updatedAtStr string
		)
		if err := rows.Scan(&cid, &id, &statement, &due, &status, &reason, &createdAtStr, &updatedAtStr, &withdrawnStr); err != nil {
			return nil, err
		}
		g, err := goalFromColumns(id, statement, status, due, reason, createdAtStr, updatedAtStr, withdrawnStr)
		if err != nil {
			return nil, err
		}
		k := formatChallengeID(cid)
		out[k] = append(out[k], *g)
	}
	return out, rows.Err()
}
