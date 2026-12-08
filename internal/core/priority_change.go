package core

import (
	"context"
	"database/sql"
	"fmt"
)

// このファイルは、分類した後の課題の優先度を変える操作（flywheel#1726。docs/features/proposal-pass.md 区切り 2）を持つ。
// 対象は分類済み以降の終わっていない課題（未分類は classify の T2 で付ける）。状態は変えず、優先度だけを変える。
// 本人確認つき（端末か、対話で受けたことの記録〔--relayed〕、対話の欄の印）で、画面（経路 ui）からは受けない。
// 作業ログ（entity=challenge・action=priority）に前後の値を残し、課題の版を 1 進める。同じ値への変更は何も書かない。
// サイクルの各段は回りの頭で課題を読み直す（priorityStopsAuto）ので、P4 から上げた課題は、走っているサイクルの次の回りから進む。

// ActivityActionPriority は優先度を変えた記録の作業ログの action。
const ActivityActionPriority = "priority"

// PriorityPreview は PreparePriorityChange が返す、変更の①（読み取り）の結果。
type PriorityPreview struct {
	ChallengeID string
	Title       string
	Version     int       // 表示時点の課題の版（ChangePriority の ExpectedVersion にそのまま渡す）
	Priority    *Priority // いまの優先度（無ければ nil）
	To          Priority  // 変えた後の優先度
}

// PriorityChangeRequest は ChangePriority の入力。
type PriorityChangeRequest struct {
	ChallengeID     string
	ExpectedVersion int
	Priority        string
}

// PreparePriorityChange は変更の①（読み取り）。優先度が閉集合外なら ErrValidation、課題が無ければ ErrNotFound、
// 完了・取り下げなら ErrTerminalState、未分類なら ErrInvalidTransition。
func (s *Store) PreparePriorityChange(ctx context.Context, id, priority string) (*PriorityPreview, error) {
	to, ok := ParsePriority(priority)
	if !ok {
		return nil, ErrValidation
	}
	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}
	var preview PriorityPreview
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		current, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if err := requirePriorityChangeable(current); err != nil {
			return err
		}
		preview = PriorityPreview{ChallengeID: current.ID, Title: current.Title, Version: current.Version, Priority: current.Priority, To: to}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &preview, nil
}

// requirePriorityChangeable は、課題の優先度をこの操作で変えられるかを判定する。
func requirePriorityChangeable(c *Challenge) error {
	if IsTerminal(Table, StatusVocabulary, c.Status) {
		return ErrTerminalState
	}
	if c.Status == StatusUnclassified {
		return fmt.Errorf("%w: an unclassified challenge gets its priority by classify", ErrInvalidTransition)
	}
	return nil
}

// ChangePriority は変更の②（書き込み）。優先度・版・作業ログを 1 つのトランザクションで書く。版が違えば ErrConflict、
// 本人確認が対象と合わないか画面の経路なら ErrVerificationRejected。どの誤りでも何も書かない。
func (s *Store) ChangePriority(ctx context.Context, req PriorityChangeRequest, att Attestation) (*Challenge, error) {
	to, ok := ParsePriority(req.Priority)
	if !ok {
		return nil, ErrValidation
	}
	if !attestationPermits(att, req.ChallengeID, actionPriority) {
		return nil, ErrVerificationRejected
	}
	cid, ok := parseChallengeID(req.ChallengeID)
	if !ok {
		return nil, ErrNotFound
	}
	var out *Challenge
	err := s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionPriority, ""); err != nil {
			return err
		}
		current, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if err := requirePriorityChangeable(current); err != nil {
			return err
		}
		if current.Version != req.ExpectedVersion {
			return ErrConflict
		}
		if current.Priority != nil && *current.Priority == to {
			out = current
			return nil
		}
		newVersion := current.Version + 1
		nowStr := formatTimestamp(rec.at)
		res, err := tx.ExecContext(ctx, `UPDATE challenge SET priority = ?, version = ?, updated_at = ? WHERE id = ? AND version = ?`,
			string(to), newVersion, nowStr, cid, current.Version)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrConflict
		}
		before := map[string]any{"priority": nullablePriority(current.Priority)}
		after := map[string]any{"priority": string(to), "version": newVersion}
		att.addRelayTo(after)
		if err := rec.record("challenge", cid, ActivityActionPriority, before, after); err != nil {
			return err
		}
		if err := linkChatOperation(ctx, tx, att, cid, chatLinkPriority, nowStr); err != nil {
			return err
		}
		out, err = loadChallenge(ctx, tx, cid)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
