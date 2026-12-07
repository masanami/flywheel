package core

// このファイルは、完了確認の本文（#1576。J5 の出力の completion_brief）の型・検査・記録と読み出しを持つ。
//
// 本文は、完了確認待ちへ進める検証（統合先を使わない課題の検証と、課題の単位の確かめ）が「満たした」ときだけ受け取り、
// その遷移（T8）の作業ログの after に残す。使えない本文は本文だけを捨て、判定はそのまま採る（検証を不正な出力にしない）。

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// CompletionRecommendation は、完了確認の推奨。
type CompletionRecommendation string

const (
	// CompletionRecommendApprove は、承認を勧める。
	CompletionRecommendApprove CompletionRecommendation = "approve"
	// CompletionRecommendCheck は、確かめてから承認することを勧める。
	CompletionRecommendCheck CompletionRecommendation = "check"
)

// CompletionRecommendationValues は推奨の閉集合。
var CompletionRecommendationValues = []CompletionRecommendation{CompletionRecommendApprove, CompletionRecommendCheck}

// CompletionBrief は完了確認の本文と推奨。
type CompletionBrief struct {
	Changes              string                   `json:"changes"`
	Verification         string                   `json:"verification"`
	Remaining            *string                  `json:"remaining"`
	Recommendation       CompletionRecommendation `json:"recommendation"`
	RecommendationReason string                   `json:"recommendation_reason"`
}

// 本文の欄の文字数の上限。
const (
	maxCompletionBriefRunes       = 400
	maxCompletionBriefReasonRunes = 300
)

// activityKeyCompletionBrief は、T8（verify_met）の作業ログの after に残す完了確認の本文のキー。
const activityKeyCompletionBrief = "completion_brief"

// AdvisorySchemaKey は、出力の型のこの欄の中の値の制約（字数・閉集合・必須）では出力を拒まない、という印。
// internal/invoker がプロバイダへ渡す前に制約と印を外し、検査は core が受け取った後に行う。
const AdvisorySchemaKey = "x-flywheel-advisory"

// completionBriefSchema は J5 の出力の型の completion_brief。
func completionBriefSchema() map[string]any {
	recommendations := make([]string, 0, len(CompletionRecommendationValues))
	for _, v := range CompletionRecommendationValues {
		recommendations = append(recommendations, string(v))
	}
	text := func(typ any, limit int, description string) map[string]any {
		return map[string]any{"type": typ, "maxLength": limit, "description": description}
	}
	return map[string]any{
		"type":            []string{"object", "null"},
		AdvisorySchemaKey: true,
		"description":     "承認の前にオーナーが読む本文。指示文の同じ名前の節に当たるときだけ書き、それ以外は null。",
		"properties": map[string]any{
			"changes":      text("string", maxCompletionBriefRunes, "何を変えたか。400 字以内。"),
			"verification": text("string", maxCompletionBriefRunes, "何をどう確かめたか。400 字以内。"),
			"remaining":    text([]string{"string", "null"}, maxCompletionBriefRunes, "残した点・確かめられなかった点。400 字以内。無ければ null。"),
			"recommendation": map[string]any{"type": "string", "enum": recommendations,
				"description": "推奨。" + recommendations[0] + "（そのまま承認してよい）か " + recommendations[1] + "（確かめてから承認する）。"},
			"recommendation_reason": text("string", maxCompletionBriefReasonRunes, "推奨の理由。確かめてほしいときは何を確かめるか。300 字以内。"),
		},
		"required":             []string{"changes", "verification", "remaining", "recommendation", "recommendation_reason"},
		"additionalProperties": false,
	}
}

// parseCompletionBrief は本文を検査する。使えなければ nil と訳を返す。文字列の前後の空白は除く。
func parseCompletionBrief(raw json.RawMessage) (*CompletionBrief, string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, "本文の欄が無い"
	}
	if string(trimmed) == "null" {
		return nil, "本文が null"
	}
	var b CompletionBrief
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return nil, "本文の形が違う"
	}
	check := func(name string, p *string, limit int) string {
		*p = strings.TrimSpace(*p)
		if *p == "" {
			return name + " が空"
		}
		if utf8.RuneCountInString(*p) > limit {
			return name + " が長すぎる"
		}
		return ""
	}
	problems := []string{
		check("changes", &b.Changes, maxCompletionBriefRunes),
		check("verification", &b.Verification, maxCompletionBriefRunes),
		check("recommendation_reason", &b.RecommendationReason, maxCompletionBriefReasonRunes),
	}
	if b.Remaining != nil {
		problems = append(problems, check("remaining", b.Remaining, maxCompletionBriefRunes))
	}
	for _, p := range problems {
		if p != "" {
			return nil, p
		}
	}
	if b.Recommendation != CompletionRecommendApprove && b.Recommendation != CompletionRecommendCheck {
		return nil, "recommendation が閉集合の外"
	}
	return &b, ""
}

// recordCompletionBrief は、完了確認待ちへ進む遷移の中で、本文を作業ログの after に残す。使えなければ捨てたことを 1 行残す。
func recordCompletionBrief(tc *transitionCtx, raw json.RawMessage) error {
	brief, problem := parseCompletionBrief(raw)
	if brief != nil {
		tc.after[activityKeyCompletionBrief] = brief
		return nil
	}
	return tc.rec.record("challenge", tc.id, ActivityActionCompletionBriefDiscarded, nil, map[string]any{"reason": problem})
}

// loadCompletionBrief は課題の最新の T8 の作業ログから完了確認の本文を返す。無い・読めない値は nil（承認を止めない）。
func loadCompletionBrief(ctx context.Context, tx *sql.Tx, cid int64) (*CompletionBrief, error) {
	var after sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT after FROM activity WHERE entity = 'challenge' AND entity_id = ? AND action = ? ORDER BY id DESC LIMIT 1`,
		cid, string(OpVerifyMet)).Scan(&after)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !after.Valid) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(after.String), &m) != nil {
		return nil, nil
	}
	brief, _ := parseCompletionBrief(m[activityKeyCompletionBrief])
	return brief, nil
}
