package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const verificationTitle = "完了条件を満たしたと判断してよいか"

// 任意の見出しだけを独立して読み、文字列以外は省略と同じにする。
func decodedQuestionTitle(raw json.RawMessage) string {
	var title string
	if json.Unmarshal(raw, &title) != nil {
		return ""
	}
	return title
}

func questionTitleSchema() map[string]any {
	return map[string]any{"description": "本文とは異なる、判断内容を表す短い文字列（1〜60文字、改行なし）。"}
}

// NormalizeQuestionTitle は任意のタイトルが有効なときだけ整えた値を返す。
// bodies には案内を加える前の元の問いと、保存する本文を渡せる。
func NormalizeQuestionTitle(value any, bodies ...string) (string, bool) {
	title, ok := value.(string)
	if !ok || strings.ContainsAny(title, "\r\n\u0085\u2028\u2029") {
		return "", false
	}
	title = strings.TrimSpace(title)
	if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > 60 {
		return "", false
	}
	for _, body := range bodies {
		if title == strings.TrimSpace(body) {
			return "", false
		}
	}
	return title, true
}

func (opts HoldOptionsInput) savedQuestionTitle(task bool, question, stored string) string {
	bodies := []string{opts.OriginalQuestion, question, stored}
	target := "課題"
	if task {
		target = "タスク"
	}
	suffix := ""
	fallback := opts.FallbackTitle
	if fallback == "" {
		fallback = "この" + target + "をどう進めるか"
	}
	if opts.ReportQuestionCount > 0 {
		fallback = "委譲先の問いにどう答えるか"
		if opts.ReportQuestionCount > 1 {
			suffix = fmt.Sprintf("（ほか%d問）", opts.ReportQuestionCount-1)
		}
	}
	for _, value := range []any{opts.QuestionTitle, fallback, target + "の進め方を決める", "この" + target + "をどう進めるか"} {
		title, ok := NormalizeQuestionTitle(value, bodies...)
		if !ok {
			continue
		}
		if suffix == "" {
			return title
		}
		if counted, ok := NormalizeQuestionTitle(title+suffix, bodies...); ok {
			return counted
		}
	}
	return target + "の次の手順を選ぶ" + suffix
}
