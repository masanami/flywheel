package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// このファイルは、SV の仮決めを直す操作（docs/features/supervisor-provisional-decisions.md の「直す（S2）」）を持つ。
// 直しの記録（状態 corrected・直しの文・確かめた時刻と経路と方式）・作業ログの 1 行（provisional_correct）・後の操作
// （新しい課題の作成）を、1 つの書き込みのトランザクションで書く。後の操作が書けなければ直しの記録も残さない（仮決めは pending のまま）。
//
// 後の操作は、仮決めの課題の状態で分かれる。
//   - 取り下げ: 記録だけ（none）。課題の状態・数は変えない。
//   - 完了: 直しの文を本文の先頭にした新しい課題を作る（new_challenge）。元の課題には触れない。
//   - 完了していない課題: この版では誤り（ErrInvalidTransition）で何も書かない。分類済へ戻す道（replan）は別のタスクが作る。

// ProvisionalCorrectionEffect は仮決めを直した後の操作。
type ProvisionalCorrectionEffect string

// 直した後の操作の値（表 provisional_decision の correction_effect）。
const (
	ProvisionalCorrectionReplan       ProvisionalCorrectionEffect = "replan"        // 計画を作り直す（課題を分類済へ戻す）
	ProvisionalCorrectionNewChallenge ProvisionalCorrectionEffect = "new_challenge" // 直しの課題を作った（完了した課題）
	ProvisionalCorrectionNone         ProvisionalCorrectionEffect = "none"          // 取り下げた課題なので、直しの記録だけ
)

// ActivityActionProvisionalCorrect は作業ログ（entity=provisional_decision）の action。仮決めを直した記録。
const ActivityActionProvisionalCorrect = "provisional_correct"

// provisionalCorrectionTitleSuffix は直しの課題の題名「<元の課題の題名>の直し（PD-<n>）」の、元の題名の後ろの語（全角の括弧）。
const provisionalCorrectionTitleSuffix = "の直し"

// provisionalCorrectionPlan は、仮決めを直すときに決まる後の操作。
type provisionalCorrectionPlan struct {
	decision *ProvisionalDecision
	n        int64
	orig     *Challenge
	effect   ProvisionalCorrectionEffect
}

// planProvisionalCorrection は直せるかを検査し、後の操作を決める（何も書かない）。PrepareProvisionalCorrect と
// CorrectProvisionalDecision が同じ規則を通る。空白だけの文は ErrValidation、形の不正・在らない ID は ErrNotFound、
// 確かめ済み・直し済み・完了でも取り下げでもない課題は ErrInvalidTransition。
func planProvisionalCorrection(ctx context.Context, tx *sql.Tx, id, text string) (*provisionalCorrectionPlan, error) {
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("%w: the correction text is empty", ErrValidation)
	}
	d, n, err := loadProvisionalDecision(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if d.Status != ProvisionalStatusPending {
		return nil, errProvisionalNotPending(d)
	}
	cid, _ := parseChallengeID(d.ChallengeID)
	orig, err := loadChallenge(ctx, tx, cid)
	if err != nil {
		return nil, err
	}
	p := &provisionalCorrectionPlan{decision: d, n: n, orig: orig}
	switch orig.Status {
	case StatusWithdrawn:
		p.effect = ProvisionalCorrectionNone
	case StatusDone:
		p.effect = ProvisionalCorrectionNewChallenge
	default:
		label, _ := orig.Status.Label()
		return nil, fmt.Errorf("%w: %s は%sです。完了していない課題の仮決めを直す道はまだありません（完了・取り下げの課題だけ直せます）", ErrInvalidTransition, orig.ID, label)
	}
	return p, nil
}

// PrepareProvisionalCorrect は直す前の本人確認の要約のために、対象の仮決めと直した後の操作を返す（読み取りだけ）。
// CorrectProvisionalDecision と同じ検査を通り、直せないものは同じ誤りになる。
func (s *Store) PrepareProvisionalCorrect(ctx context.Context, id, text string) (*ProvisionalDecision, ProvisionalCorrectionEffect, error) {
	var p *provisionalCorrectionPlan
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		p, err = planProvisionalCorrection(ctx, tx, id, text)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, "", err
	}
	return p.decision, p.effect, nil
}

// provisionalCorrectionChallengeBody は直しの課題の本文（直しの文を先頭に、元の課題と SV が決めたことを添える）。
func provisionalCorrectionChallengeBody(text string, d *ProvisionalDecision) string {
	var b strings.Builder
	b.WriteString(text)
	fmt.Fprintf(&b, "\n\nこの課題は仮決め %s の直しから作った。\n元の課題: %s（%s）\n種類: %s\n", d.ID, d.ChallengeID, d.ChallengeTitle, d.Kind)
	for _, q := range d.Questions {
		b.WriteString("問い: " + q + "\n")
	}
	b.WriteString("SV が決めたこと: " + d.Decision)
	return b.String()
}

// CorrectProvisionalDecision は CorrectProvisionalDecisionExpecting を、見せた後の操作を照らさずに呼ぶ。
func (s *Store) CorrectProvisionalDecision(ctx context.Context, id, text string, att Attestation) (*ProvisionalDecision, error) {
	return s.CorrectProvisionalDecisionExpecting(ctx, id, text, "", att)
}

// errProvisionalEffectChanged は、本人確認の要約で見せた後の操作が、書き込みの時点では変わっていたときの誤り（ErrConflict を包む）。
func errProvisionalEffectChanged(d *ProvisionalDecision, shown, now ProvisionalCorrectionEffect) error {
	return fmt.Errorf("%w: %s の課題が確認の後に変わり、直しの後の操作が %s から %s になりました。もう一度確かめてください（何も変えていません）", ErrConflict, d.ID, shown, now)
}

// CorrectProvisionalDecisionExpecting は未確認の仮決めを直す。expected が空でなければ、本人確認の要約で見せた後の操作
// （PrepareProvisionalCorrect の戻り値）と書き込みの時点の後の操作が同じことを確かめる。確認を待つ間に課題の状態が変わって
// 後の操作が変わっていたら ErrConflict で、何も書かない（仮決めは pending のまま）。
// 直しの文 text は入力のまま保存する（空白だけは ErrValidation）。
// 状態を corrected にし、確かめた時刻・経路・方式（relayed なら会話の識別と発言の要旨）と直しの文・後の操作を残し、作業ログに
// 1 行 provisional_correct を書く。完了した課題の仮決めでは、直しの課題を同じ書き込みで作る（作れなければ全部巻き戻す）。
// 本人確認の対象は仮決めの ID。確かめ済み・直し済み・完了でも取り下げでもない課題は ErrInvalidTransition、在らない ID は ErrNotFound で、何も書かない。
func (s *Store) CorrectProvisionalDecisionExpecting(ctx context.Context, id, text string, expected ProvisionalCorrectionEffect, att Attestation) (*ProvisionalDecision, error) {
	if !attestationPermits(att, id, actionProvisionalCorrect) {
		return nil, ErrVerificationRejected
	}
	var out *ProvisionalDecision
	err := s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionProvisionalCorrect, ""); err != nil {
			return err
		}
		p, err := planProvisionalCorrection(ctx, tx, id, text)
		if err != nil {
			return err
		}
		if expected != "" && p.effect != expected {
			return errProvisionalEffectChanged(p.decision, expected, p.effect)
		}
		var newChallenge any
		after := map[string]any{
			"status":          string(ProvisionalStatusCorrected),
			"correction_text": text,
		}
		if p.effect == ProvisionalCorrectionNewChallenge {
			title := p.orig.Title + provisionalCorrectionTitleSuffix + "（" + p.decision.ID + "）"
			cid, err := insertDerivedFollowupChallenge(ctx, tx, rec, p.orig, title, provisionalCorrectionChallengeBody(text, p.decision), nil)
			if err != nil {
				return err
			}
			newChallenge = cid
			// 経路 chat では、課題の作成と同じ書き込みの中で会話と作った課題を紐づける（返事の費用をこの課題に数える）。
			if err := linkChatOperation(ctx, tx, att, cid, chatLinkCreate, formatTimestamp(rec.at)); err != nil {
				return err
			}
			after["correction_challenge_id"] = formatChallengeID(cid)
		}
		after["correction_effect"] = string(p.effect)
		var session, quote any
		if att.verification == VerificationRelayed {
			session, quote = att.relayColumns()
		}
		res, err := tx.ExecContext(ctx,
			`UPDATE provisional_decision SET status = ?, confirmed_at = ?, confirmed_route = ?, confirmed_method = ?, confirmed_session = ?, confirmed_quote = ?,
			   correction = ?, correction_effect = ?, correction_challenge_id = ?
			 WHERE id = ? AND status = ?`,
			string(ProvisionalStatusCorrected), formatTimestamp(rec.at), string(att.channel), string(att.verification), session, quote,
			text, string(p.effect), newChallenge,
			p.n, string(ProvisionalStatusPending))
		if err != nil {
			return err
		}
		if changed, err := res.RowsAffected(); err != nil {
			return err
		} else if changed != 1 {
			return errProvisionalNotPending(p.decision)
		}
		att.addRelayTo(after)
		if err := rec.record("provisional_decision", p.n, ActivityActionProvisionalCorrect, map[string]any{"status": string(ProvisionalStatusPending)}, after); err != nil {
			return err
		}
		list, err := queryProvisionalDecisions(ctx, tx, `WHERE p.id = ?`, p.n)
		if err != nil {
			return err
		}
		if len(list) != 1 {
			return errors.New("core: provisional_decision vanished")
		}
		out = &list[0]
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
