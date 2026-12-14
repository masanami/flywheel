package workflow

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"gopkg.in/yaml.v3"
)

// ScalarEdit は定義の YAML の、すでに書いてあるスカラーの値 1 つの書き換え。Path は最上位からのキーの並び
// （例: steps・<ステップ>・budget_usd、limits・<名前>）、Value は新しい値の文字列（引用符を除いたもの）。
type ScalarEdit struct {
	Path  []string
	Value string
}

// SetScalars は定義の YAML の、Path が指すスカラーの値の部分だけを書き換えて返す。値の外のバイト（コメント・キーの並び・
// ほかのステップ）は変えない（YAML を書き出し直すと、コメントや行の形が変わる）。
// Path のキーが無い・スカラーでない・複数行・別名を指すときは、何も書き換えずに誤りを返す。引用符つきの値は、引用符を残す。
func SetScalars(data []byte, edits []ScalarEdit) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("invalid YAML: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the workflow is not a mapping")
	}
	type span struct {
		start, end int
		value      string
	}
	spans := make([]span, 0, len(edits))
	for _, e := range edits {
		node := doc.Content[0]
		for _, key := range e.Path {
			node = mappingValue(node, key)
			if node == nil {
				break
			}
		}
		if node == nil {
			return nil, fmt.Errorf("%v is not written in the workflow", e.Path)
		}
		if node.Kind != yaml.ScalarNode || node.Alias != nil || node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || node.Value == "" {
			return nil, fmt.Errorf("%v cannot be rewritten in place (write it as a single-line scalar)", e.Path)
		}
		start := offsetOf(data, node.Line, node.Column)
		if node.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
			start++ // 開きの引用符の次から
		}
		end := start + len(node.Value)
		if end > len(data) || !bytes.Equal(data[start:end], []byte(node.Value)) {
			return nil, fmt.Errorf("%v cannot be rewritten in place (the value is not written as a plain single-line scalar)", e.Path)
		}
		spans = append(spans, span{start, end, e.Value})
	}
	slices.SortFunc(spans, func(a, b span) int { return b.start - a.start }) // 後ろから置き換える
	out := slices.Clone(data)
	for i, s := range spans {
		if i > 0 && s.end > spans[i-1].start {
			return nil, errors.New("two edits overlap")
		}
		out = slices.Concat(out[:s.start], []byte(s.value), out[s.end:])
	}
	return out, nil
}

// mappingValue は mapping の key の値の節（無ければ nil）。
func mappingValue(n *yaml.Node, key string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
