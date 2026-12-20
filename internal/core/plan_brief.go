package core

// このファイルは、計画の承認の本文（J2 の出力の approval_brief。flywheel#1577）の型・読み取り・記録からの除去を持つ。
// 本文はストアの列を持たず、計画の構造化した出力（task_plan.spec）の中にある。

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// MaxPlanBriefRunes は承認の本文の 1 欄の字数の上限。
const MaxPlanBriefRunes = 400

const planBriefKey = "approval_brief"

// PlanBrief は計画の承認の本文。What は何を・どこまでやるか、Why はなぜいまやるか。
type PlanBrief struct {
	What string `json:"what"`
	Why  string `json:"why"`
}

// planBriefSchema は出力の型の approval_brief。
func planBriefSchema() map[string]any {
	text := map[string]any{"type": "string", "maxLength": MaxPlanBriefRunes}
	return map[string]any{
		"type":                 []string{"object", "null"},
		"properties":           map[string]any{"what": text, "why": text},
		"additionalProperties": false,
	}
}

// j2LenientOutputSchema は J2 の出力の型から、承認の本文の字数の上限と、依頼の要約・違う点の字数と件数の上限だけを外した型を返す
// （超過は、出力ごと不正にせず、parsePlanBrief・parseRequest* がその欄だけを捨てる）。
func j2LenientOutputSchema() []byte {
	var doc map[string]any
	if err := json.Unmarshal(j2OutputSchema(), &doc); err != nil {
		panic(err) // 定数の組み立ての失敗（起きない）
	}
	brief := doc["properties"].(map[string]any)[planBriefKey].(map[string]any)
	for _, field := range brief["properties"].(map[string]any) {
		delete(field.(map[string]any), "maxLength")
	}
	relaxRequestLimits(doc)
	b, _ := json.Marshal(doc)
	return b
}

// parsePlanBrief は出力の approval_brief を読む。使えない（無い・null・形が違う・どちらかの欄が空白だけか長すぎる）なら nil。
func parsePlanBrief(raw json.RawMessage) *PlanBrief {
	var b PlanBrief
	if len(raw) == 0 || json.Unmarshal(raw, &b) != nil {
		return nil
	}
	for _, s := range []string{b.What, b.Why} {
		if strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > MaxPlanBriefRunes {
			return nil
		}
	}
	return &b
}

// dropPlanBrief は出力の JSON の最上位から approval_brief を除く。ほかの欄は並びも値もそのまま残す。
// 読めない JSON は、そのまま返す。
func dropPlanBrief(spec []byte) []byte {
	return dropRootKey(spec, planBriefKey)
}

// dropRootKey は出力の JSON の最上位から key（大文字と小文字を区別しない）を除く。ほかの欄は並びも値もそのまま残す。
// 読めない JSON は、そのまま返す。
func dropRootKey(spec []byte, drop string) []byte {
	dec := json.NewDecoder(bytes.NewReader(spec))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return spec
	}
	var out bytes.Buffer
	out.WriteByte('{')
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		var value json.RawMessage
		if err != nil || !ok || dec.Decode(&value) != nil {
			return spec
		}
		// encoding/json の欄の突き合わせは大文字と小文字を区別しないので、同じ基準で除く。
		if strings.EqualFold(key, drop) {
			continue
		}
		name, err := json.Marshal(key)
		if err != nil {
			return spec
		}
		if out.Len() > 1 {
			out.WriteByte(',')
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes()
}
