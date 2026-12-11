package workflow

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// ReplaceID は定義の YAML の、最上位の id の値だけを id に書き換えて返す。ほかのバイトは変えない
// （YAML を書き出し直すと、コメントや行の形が変わる）。書き換えた結果の id が読めなければ誤り。
func ReplaceID(data []byte, id string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("invalid YAML: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("the workflow is not a mapping")
	}
	top := doc.Content[0].Content
	for i := 0; i+1 < len(top); i += 2 {
		if top[i].Value != "id" {
			continue
		}
		v := top[i+1]
		if v.Kind != yaml.ScalarNode || v.Value == "" {
			break
		}
		// 値の開始の位置（引用符などを含む）から後で、最初に現れる値の文字列を置き換える。
		start := offsetOf(data, v.Line, v.Column)
		at := bytes.Index(data[start:], []byte(v.Value))
		if at < 0 {
			break
		}
		at += start
		value := id
		// 引用符なしの値は、null・true などを書くと文字列でなくなる。
		var plain any
		if v.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) == 0 && (yaml.Unmarshal([]byte(id), &plain) != nil || plain != id) {
			value = `"` + id + `"`
		}
		out := slices.Concat(data[:at], []byte(value), data[at+len(v.Value):])
		var got map[string]any
		if err := yaml.Unmarshal(out, &got); err != nil || got["id"] != id {
			break
		}
		return out, nil
	}
	return nil, errors.New("cannot rewrite the top-level id (write it as a plain `id: <name>` line)")
}

// offsetOf は YAML の読み取りが返す位置（1 始まりの行と、文字で数えた列）のバイトの位置。
func offsetOf(data []byte, line, column int) int {
	off := 0
	for ; line > 1; line-- {
		next := bytes.IndexByte(data[off:], '\n')
		if next < 0 {
			return off
		}
		off += next + 1
	}
	for ; column > 1 && off < len(data); column-- {
		_, size := utf8.DecodeRune(data[off:])
		off += size
	}
	return off
}
