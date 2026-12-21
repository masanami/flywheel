package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// 完了の承認のアンケート（docs/features/before-start-evaluation.md の「1. アンケート」）。課題ごとに 1 つの答えを表 completion_survey に持つ。
// 答えは完了確認待ち（awaiting_completion_approval）と完了（done）の課題だけが受ける。答えの保存は課題の行・状態・版を変えない
// （画面が読んだ版を添えて送る完了の承認が、版の食い違いで断られないため）。差し戻しや状態の変化で答えを消さない。

// SurveyAnswer はアンケートの答え。
type SurveyAnswer string

// SurveyAnswer の値。
const (
	SurveyGood SurveyAnswer = "good"
	SurveyFair SurveyAnswer = "fair"
	SurveyPoor SurveyAnswer = "poor"
)

// SurveyReason は「普通」「悪い」のときに選べる理由（1 つ）。
type SurveyReason string

// SurveyReason の値。
const (
	SurveyReasonTooMuch        SurveyReason = "too_much"
	SurveyReasonNotEnough      SurveyReason = "not_enough"
	SurveyReasonWrongDirection SurveyReason = "wrong_direction"
	SurveyReasonHardToUse      SurveyReason = "hard_to_use"
)

// ActivityActionSurvey は作業ログ（entity=challenge）の action。アンケートの答えを足した・変えたときに残す。
// before は変える前の answer・reason（初めて答えたときは無し）、after は answer・reason。課題の版は含めない。
const ActivityActionSurvey = "survey"

// CompletionSurvey は課題のアンケートの答え。
type CompletionSurvey struct {
	Answer SurveyAnswer
	// Reason は理由。選んでいなければ nil（「良い」のときは必ず nil）。
	Reason *SurveyReason
	// AnsweredAt は最初に答えた時刻、UpdatedAt は最後に変えた時刻。
	AnsweredAt time.Time
	UpdatedAt  time.Time
}

func (a SurveyAnswer) valid() bool {
	return a == SurveyGood || a == SurveyFair || a == SurveyPoor
}

func (r SurveyReason) valid() bool {
	switch r {
	case SurveyReasonTooMuch, SurveyReasonNotEnough, SurveyReasonWrongDirection, SurveyReasonHardToUse:
		return true
	}
	return false
}

// SaveCompletionSurvey は課題 id のアンケートの答えを、送られた答えと理由（nil は理由なし）の組で置き換える。
// 値が決まった語でない・「良い」と理由の組は ErrValidation、課題が無ければ ErrNotFound、完了確認待ちと完了のほかの状態は
// ErrInvalidTransition で、どれも何も書かない。前と同じ組なら成功とし、行も作業ログも変えない。
// 状態の検査・保存・作業ログは 1 つのトランザクションで行い、課題の行・状態・版は変えない。
func (s *Store) SaveCompletionSurvey(ctx context.Context, id string, answer SurveyAnswer, reason *SurveyReason) (*CompletionSurvey, error) {
	if !answer.valid() {
		return nil, fmt.Errorf("%w: answer must be one of good, fair, poor", ErrValidation)
	}
	if reason != nil {
		if !reason.valid() {
			return nil, fmt.Errorf("%w: reason must be one of too_much, not_enough, wrong_direction, hard_to_use or null", ErrValidation)
		}
		if answer == SurveyGood {
			return nil, fmt.Errorf("%w: a good answer takes no reason", ErrValidation)
		}
	}
	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}
	actor, err := s.resolveActor()
	if err != nil {
		return nil, err
	}
	var out *CompletionSurvey
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		c, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return err
		}
		if c.Status != StatusAwaitingCompletionApproval && c.Status != StatusDone {
			return ErrInvalidTransition
		}
		prev, err := loadCompletionSurvey(ctx, tx, cid)
		if err != nil {
			return err
		}
		if prev != nil && prev.Answer == answer && sameSurveyReason(prev.Reason, reason) {
			out = prev
			return nil
		}
		now := s.currentTime()
		nowStr := formatTimestamp(now)
		var reasonCol any
		if reason != nil {
			reasonCol = string(*reason)
		}
		before := map[string]any(nil)
		if prev == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO completion_survey (challenge_id, answer, reason, answered_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
				cid, string(answer), reasonCol, nowStr, nowStr)
		} else {
			before = map[string]any{"answer": string(prev.Answer), "reason": surveyReasonValue(prev.Reason)}
			_, err = tx.ExecContext(ctx, `UPDATE completion_survey SET answer = ?, reason = ?, updated_at = ? WHERE challenge_id = ?`,
				string(answer), reasonCol, nowStr, cid)
		}
		if err != nil {
			return err
		}
		rec := &activityRecorder{tx: tx, at: now, actor: actor, channel: ChannelUI, verification: VerificationNone, insert: s.insertActivity}
		after := map[string]any{"answer": string(answer), "reason": surveyReasonValue(reason)}
		if err := rec.record("challenge", cid, ActivityActionSurvey, before, after); err != nil {
			return err
		}
		out, err = loadCompletionSurvey(ctx, tx, cid)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}

func surveyReasonValue(r *SurveyReason) any {
	if r == nil {
		return nil
	}
	return string(*r)
}

func sameSurveyReason(a, b *SurveyReason) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// loadCompletionSurvey は課題のアンケートの答えを返す。答えが無ければ nil。
func loadCompletionSurvey(ctx context.Context, tx *sql.Tx, cid int64) (*CompletionSurvey, error) {
	var (
		answer, answered, updated string
		reason                    sql.NullString
	)
	err := tx.QueryRowContext(ctx, `SELECT answer, reason, answered_at, updated_at FROM completion_survey WHERE challenge_id = ?`, cid).Scan(&answer, &reason, &answered, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sv := &CompletionSurvey{Answer: SurveyAnswer(answer)}
	if reason.Valid {
		r := SurveyReason(reason.String)
		sv.Reason = &r
	}
	if sv.AnsweredAt, err = parseTimestamp(answered); err != nil {
		return nil, err
	}
	if sv.UpdatedAt, err = parseTimestamp(updated); err != nil {
		return nil, err
	}
	return sv, nil
}

// GetCompletionSurvey は課題のアンケートの答えを返す（無ければ nil）。課題が無ければ ErrNotFound。状態は問わない。
func (s *Store) GetCompletionSurvey(ctx context.Context, id string) (*CompletionSurvey, error) {
	cid, ok := parseChallengeID(id)
	if !ok {
		return nil, ErrNotFound
	}
	var out *CompletionSurvey
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		if _, err := loadChallenge(ctx, tx, cid); err != nil {
			return err
		}
		var err error
		out, err = loadCompletionSurvey(ctx, tx, cid)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}
