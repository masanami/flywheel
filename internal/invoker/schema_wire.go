package invoker

import (
	"encoding/json"

	"github.com/masanami/flywheel/internal/core"
)

// claudeTopLevelUnsupported は、claude の --json-schema（構造化出力の道具の input_schema）が
// 最上位から外す合成・条件のキーワード。受け付けないものが最上位にあると API が 400 で拒否し、判断の呼び出しが
// 毎回 errored になる（例: J5 の出力の型の allOf）。
// claude CLI 2.1.336 の実測で API が 400 にしたのは allOf・anyOf・oneOf で、最上位の if/then/else は受け付けた
// （internal/flow/engine の写し方はこの 3 つだけを落とす）。ここは判断点の型を広めに外す。
var claudeTopLevelUnsupported = []string{"allOf", "anyOf", "oneOf", "not", "if", "then", "else"}

// claudeWireSchema は claude へ渡す出力スキーマから、最上位の合成・条件のキーワードだけを外す。
// 外した制約は core が出力を受け取った後の検査（各判断点の validate）で強制するので、受け入れの正本は変わらない。
// 入れ子の properties の中の anyOf などは claude が受け付けるので触らない。
// JSON として読めない・オブジェクトでないときは、そのまま返す（検査は core に任せる）。
func claudeWireSchema(raw []byte) string {
	raw = relaxAdvisorySchema(raw)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return string(raw)
	}
	changed := false
	for _, k := range claudeTopLevelUnsupported {
		if _, ok := doc[k]; ok {
			delete(doc, k)
			changed = true
		}
	}
	if !changed {
		return string(raw)
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return string(raw)
	}
	return string(b)
}

// relaxAdvisorySchema は、印の付いた欄の中の値の制約（閉集合・字数・必須）と印を外す。プロバイダの型の検査で
// 出力の全体が拒まれると、任意の欄の不備が判定の失敗になるため。値の検査は core が受け取った後に行う。
// 印が無い・JSON として読めないときは、そのまま返す。
func relaxAdvisorySchema(raw []byte) []byte {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return raw
	}
	props, _ := doc["properties"].(map[string]any)
	changed := false
	for _, p := range props {
		node, ok := p.(map[string]any)
		if !ok || node[core.AdvisorySchemaKey] != true {
			continue
		}
		delete(node, core.AdvisorySchemaKey)
		stripValueConstraints(node)
		changed = true
	}
	if !changed {
		return raw
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return raw
	}
	return b
}

func stripValueConstraints(node map[string]any) {
	for _, k := range []string{"enum", "maxLength", "minLength", "required"} {
		delete(node, k)
	}
	props, _ := node["properties"].(map[string]any)
	for _, p := range props {
		if child, ok := p.(map[string]any); ok {
			stripValueConstraints(child)
		}
	}
}
