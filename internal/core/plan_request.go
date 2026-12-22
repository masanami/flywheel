package core

// このファイルは、計画を作る判断点（J2）の出力の request_summary（依頼の要約）と request_differences（依頼と違う点）の
// 型・読み取り・記録からの除去を持つ。2 つの欄はストアの列を持たず、計画の構造化した出力（task_plan.spec）の中にある。
// 承認の本文（approval_brief。plan_brief.go）とは別の欄で、片方が使えなくてももう片方は使う。

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// MaxRequestSummaryRunes は依頼の要約の字数の上限（前後の空白を除いて数える）。
	MaxRequestSummaryRunes = 200
	// MaxRequestDifferenceRunes は違う点 1 件の文の字数の上限（前後の空白を除いて数える）。
	MaxRequestDifferenceRunes = 120
	// MaxRequestDifferences は違う点の件数の上限。
	MaxRequestDifferences = 20
)

const (
	requestSummaryKey     = "request_summary"
	requestDifferencesKey = "request_differences"
	// requestDecisionChangedKey は、計画の作り直しで、前の計画の版より後のオーナーの回答・差し戻しが、要求の文書で決めていたことを
	// 変えたか（真・偽）を書く欄。無い・null・形が違う・要求の文書が無い課題の値は「記録なし」。
	requestDecisionChangedKey = "request_decision_changed"
)

// 違う点の札（kind）。順に「入らない」「増えた」「AI が決めた」「戻しにくい」。日本語の言葉は画面が持つ。
const (
	RequestDifferenceMissing    = "missing"
	RequestDifferenceAdded      = "added"
	RequestDifferenceAIDecided  = "ai_decided"
	RequestDifferenceHardToUndo = "hard_to_undo"
)

// requestDifferenceKinds は kind の閉集合（出力の型の enum と同じ並び）。
var requestDifferenceKinds = []string{RequestDifferenceMissing, RequestDifferenceAdded, RequestDifferenceAIDecided, RequestDifferenceHardToUndo}

// RequestDifference は依頼と計画の違う点 1 件。Text は前後の空白を除いた文。
type RequestDifference struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// requestSummarySchema は出力の型の request_summary。
func requestSummarySchema() map[string]any {
	return map[string]any{"type": []string{"string", "null"}, "maxLength": MaxRequestSummaryRunes}
}

// requestDifferencesSchema は出力の型の request_differences。
func requestDifferencesSchema() map[string]any {
	return map[string]any{
		"type":     []string{"array", "null"},
		"maxItems": MaxRequestDifferences,
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"kind": map[string]any{"type": "string", "enum": requestDifferenceKinds},
				"text": map[string]any{"type": "string", "maxLength": MaxRequestDifferenceRunes},
			},
			"required":             []string{"kind", "text"},
			"additionalProperties": false,
		},
	}
}

// requestDecisionChangedSchema は出力の型の request_decision_changed。
func requestDecisionChangedSchema() map[string]any {
	return map[string]any{"type": []string{"boolean", "null"}}
}

// relaxRequestLimits は出力の型の doc から、2 つの欄の字数と件数の上限と、request_decision_changed の型を外す
// （超過・形の違いは出力ごと不正にせず、parseRequest* が欄だけを捨てる）。2 つの欄の型と kind の一覧は変えない。
func relaxRequestLimits(doc map[string]any) {
	props := doc["properties"].(map[string]any)
	delete(props[requestDecisionChangedKey].(map[string]any), "type")
	delete(props[requestSummaryKey].(map[string]any), "maxLength")
	diffs := props[requestDifferencesKey].(map[string]any)
	delete(diffs, "maxItems")
	delete(diffs["items"].(map[string]any)["properties"].(map[string]any)["text"].(map[string]any), "maxLength")
}

// usableRequestText は前後の空白を除いた文 s が、1〜limit 字で改行を含まないとき、その文を返す。
func usableRequestText(s string, limit int) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > limit || strings.ContainsAny(s, "\r\n") {
		return "", false
	}
	return s, true
}

// parseRequestSummary は出力の request_summary を読む。使えない（無い・null・文字列でない・空白だけ・201 字以上・改行あり）なら nil。
func parseRequestSummary(raw json.RawMessage) *string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return nil
	}
	text, ok := usableRequestText(s, MaxRequestSummaryRunes)
	if !ok {
		return nil
	}
	return &text
}

// parseRequestDifferences は出力の request_differences を読む。使える一覧なら、空の配列も含めて非 nil の一覧を返す。
// 無い・null・形が違う・21 件以上・1 件でも使えないもの（知らない kind・空の文・長すぎる文・改行）があれば nil
// （使えるものだけを残さない。件数が実際より少なく出て「依頼どおり」と誤って出るのを避ける）。
func parseRequestDifferences(raw json.RawMessage) []RequestDifference {
	var items []RequestDifference
	if len(raw) == 0 {
		return nil
	}
	// 定義外の欄を持つ要素は形の違いとして、一覧の全体を捨てる（出力の型の additionalProperties:false と同じ）。
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&items) != nil || items == nil || len(items) > MaxRequestDifferences {
		return nil
	}
	out := make([]RequestDifference, 0, len(items))
	for _, it := range items {
		text, ok := usableRequestText(it.Text, MaxRequestDifferenceRunes)
		if !ok || !slices.Contains(requestDifferenceKinds, it.Kind) {
			return nil
		}
		out = append(out, RequestDifference{Kind: it.Kind, Text: text})
	}
	return out
}

// parseRequestDecisionChanged は出力の request_decision_changed を読む。真・偽ならその値、
// 無い・null・真偽でない（形が違う）なら nil（記録なし）。
func parseRequestDecisionChanged(raw json.RawMessage) *bool {
	var b bool
	// null は json.Unmarshal が何もせず成功するので、偽と取り違えないよう先に除く。
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &b) != nil {
		return nil
	}
	return &b
}

// dropUnusableRequestFields は、使えない依頼の要約・違う点の欄を、出力の JSON の最上位から除く。ほかの欄は並びも値もそのまま残す。
// 欄が無い・null の欄は「書かれていない」で、記録にも残さない。
//
// decisionChanged は、使えない値に加えて、要求の文書が無い課題（hasRequestDocument が偽）で書かれた真偽も除く
// （区画「要求の文書」を入力に足すかと同じ判定。文書の無い課題には、変えたかを比べる元が無い）。
func dropUnusableRequestFields(spec []byte, summary, differences, decisionChanged json.RawMessage, hasRequestDocument bool) []byte {
	if summary != nil && parseRequestSummary(summary) == nil {
		spec = dropRootKey(spec, requestSummaryKey)
	}
	if differences != nil && parseRequestDifferences(differences) == nil {
		spec = dropRootKey(spec, requestDifferencesKey)
	}
	if decisionChanged != nil && (!hasRequestDocument || parseRequestDecisionChanged(decisionChanged) == nil) {
		spec = dropRootKey(spec, requestDecisionChangedKey)
	}
	return spec
}
