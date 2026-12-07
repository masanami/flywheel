package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// このファイルは提案の見送り（T23。docs/features/proposal-pass.md）を持つ。対象は、計画の承認を待っている提案
// （loadProposalFacts）。見送りは分類済へ戻して優先度を P4 にし、承認の記録（plan・passed）と作業ログに残す。
// 取り込み元への書き込み・発生（occurrence）の記録・サイクルの開始はしない。

// PassPreview は PreparePass が返す、見送りの①（読み取り）の結果。
type PassPreview struct {
	ChallengeID string
	Title       string
	Version     int       // 表示時点の課題の版（ExecutePass の ExpectedVersion にそのまま渡す）
	Priority    *Priority // いまの優先度（見送ると P4 になる）
}

// PassRequest は ExecutePass の入力。Reason は任意で、空白だけなら理由なしとして扱う。
type PassRequest struct {
	ChallengeID     string
	ExpectedVersion int
	Reason          string
}

// PreparePass は見送りの①（読み取り）。課題が無ければ ErrNotFound、完了・取り下げなら ErrTerminalState、
// 計画の承認待ちでなければ ErrInvalidTransition、提案でなければ ErrValidation。
func (s *Store) PreparePass(ctx context.Context, id string) (*PassPreview, error) {
	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}
	var preview PassPreview
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		current, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if IsTerminal(Table, StatusVocabulary, current.Status) {
			return ErrTerminalState
		}
		if _, ok := Lookup(current.Status, OpPass); !ok {
			return ErrInvalidTransition
		}
		if err := requirePassableSource(ctx, tx, *current); err != nil {
			return err
		}
		preview = PassPreview{ChallengeID: current.ID, Title: current.Title, Version: current.Version, Priority: current.Priority}
		return nil
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return &preview, nil
}

// requirePassableSource は、課題が提案（loadProposalFacts。出どころが Issue・改修の提案で、対話の欄の依頼でないもの）で
// なければ ErrValidation を返す。
func requirePassableSource(ctx context.Context, tx *sql.Tx, c Challenge) error {
	cid, ok := parseChallengeID(c.ID)
	if !ok {
		return ErrNotFound
	}
	f, err := loadProposalFacts(ctx, tx, cid)
	if err != nil {
		return err
	}
	if !f.Proposal {
		return fmt.Errorf("%w: only a proposal can be passed", ErrValidation)
	}
	return nil
}

// ExecutePass は見送りの②（書き込み）。承認の記録・遷移・優先度の変更・作業ログを 1 つのトランザクションで行う。
// 版が違えば ErrConflict。どの誤りでも何も書かない。
func (s *Store) ExecutePass(ctx context.Context, req PassRequest, att Attestation) (*Challenge, *Approval, error) {
	var reason *string
	if strings.TrimSpace(req.Reason) != "" {
		reason = &req.Reason
	}
	var out Approval
	apply := func(ctx context.Context, tc *transitionCtx) error {
		if err := requirePassableSource(ctx, tc.tx, *tc.current); err != nil {
			return err
		}
		var upstreamUpdatedAt sql.NullString
		err := tc.tx.QueryRowContext(ctx, `SELECT upstream_updated_at FROM source_binding WHERE challenge_id = ?`, tc.id).Scan(&upstreamUpdatedAt)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		// 計画の版（plan_version）は差し戻しと同じく持たない。rejected_fields は使わない。
		relaySession, relayQuote := att.relayColumns()
		res, err := tc.tx.ExecContext(ctx,
			`INSERT INTO approval (challenge_id, operation_id, kind, decision, target_version, actor, channel, verification, reason, decided_at, relay_session, relay_quote)
			 VALUES (?, NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			tc.id, string(ApprovalKindPlan), string(ApprovalDecisionPassed), tc.current.Version, att.Actor(), string(att.Channel()), string(att.Verification()),
			reason, tc.nowStr, relaySession, relayQuote)
		if err != nil {
			return err
		}
		rowID, err := res.LastInsertId()
		if err != nil {
			return err
		}

		p4 := PriorityP4
		tc.priority = &p4
		tc.before["priority"] = tc.current.Priority
		tc.after["priority"] = p4
		tc.after["approval_kind"] = string(ApprovalKindPlan)
		tc.after["decision"] = string(ApprovalDecisionPassed)
		tc.after["target_version"] = tc.current.Version
		tc.after["reason"] = reason
		tc.after["upstream_updated_at"] = nil
		if upstreamUpdatedAt.Valid && upstreamUpdatedAt.String != "" {
			tc.after["upstream_updated_at"] = upstreamUpdatedAt.String
		}
		att.addRelayTo(tc.after)

		out = Approval{
			ID:            formatApprovalID(rowID),
			Kind:          ApprovalKindPlan,
			Decision:      ApprovalDecisionPassed,
			TargetVersion: tc.current.Version,
			Actor:         att.Actor(),
			Channel:       string(att.Channel()),
			Verification:  string(att.Verification()),
			Reason:        reason,
			DecidedAt:     tc.now,
		}
		out.RelaySession, out.RelayQuote = att.relayPtrs()
		return nil
	}
	c, err := s.verifiedTransition(ctx, att, req.ChallengeID, req.ExpectedVersion, OpPass, NoStatus, nil, apply)
	if err != nil {
		return nil, nil, err
	}
	return c, &out, nil
}
