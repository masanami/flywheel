package core

// このファイルは、下書きづくりの問いの題名（title）と読む文（owner_text）の検査
// （docs/features/spec-draft-questions.md の要件 2）を持つ。どちらも任意の欄で、欠けていても決まりに合わなくても
// 下書きづくりは失敗にしない。問いごとに独立に見て、AI は呼び直さない。
// 題名だけの不備は題名だけを捨てる。読む文の不備は、その問いの読む文の全体を使わず、理由を 1 行で残す（一部だけを残して全文と混ぜない）。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// 題名と読む文の長さの上限（前後の空白を除いた Unicode のコードポイントの数）。
const (
	specTitleMax          = 60
	specWhyMax            = 200
	specNowMax            = 200
	specRecReasonMax      = 200
	specOptionNameMax     = 40
	specOptionEffectMax   = 120
	specDecisionChangeMax = 120
)

var (
	// 下書きの問いだけに足す 5 つの形（svTextFlaw はそのまま使い、その後に見る）。数字・英数字は半角だけを見る。
	// 決定の番号: 「決定」の後に数字が続く（間の空白はあってもなくてもよい）。
	specDecisionNumberPattern = regexp.MustCompile(`決定[ \t\x{3000}]*[0-9]`)
	// 受入基準の番号: AC- の後に英数字が続く。前後が半角の英数字でないひとかたまりに当てる（svBoundedMatch）。
	specACPattern = regexp.MustCompile(`AC-[0-9A-Za-z]+`)
	// ファイル名: 英数字の名前の後に「.」と決まった拡張子が付く。前後が半角の英数字でないひとかたまり（「.json」を「.js」で切らない）。
	specDottedRun = regexp.MustCompile(`[0-9A-Za-z]+(?:\.[0-9A-Za-z]+)+`)
	// 下線でつないだ名前: 半角の英数字どうしを _ でつないだもの。
	specSnakePattern = regexp.MustCompile(`[0-9A-Za-z]_[0-9A-Za-z]`)
	// 関数の名前: 半角の英数字の直後に半角の () が付く。
	specFuncPattern = regexp.MustCompile(`[0-9A-Za-z]\(\)`)

	specFileExtensions = map[string]bool{
		"go": true, "ts": true, "tsx": true, "js": true, "md": true, "json": true, "yaml": true,
		"yml": true, "toml": true, "sql": true, "sh": true, "py": true, "css": true, "html": true,
	}
)

// specTextFlaw は、下書きの問いの題名・読む文の 1 つの文に混じりものがあれば、その種類を返す（無ければ空）。
// 監督役の説明の検査（svTextFlaw）をそのまま使い、5 つの形を足す。ほかの「あなた待ち」の検査は変えない。
func specTextFlaw(text string) string {
	if flaw := svTextFlaw(text, svInternalValues(nil, nil)); flaw != "" {
		return flaw
	}
	switch {
	case specDecisionNumberPattern.MatchString(text):
		return "決定の番号"
	case svBoundedMatch(specACPattern, text):
		return "受入基準の番号"
	case specHasFileName(text):
		return "ファイル名"
	case specSnakePattern.MatchString(text):
		return "下線でつないだ名前"
	case specFuncPattern.MatchString(text):
		return "関数の名前"
	}
	return ""
}

// specHasFileName は、text に「名前.拡張子」の形があるか。ドットでつないだ英数字のひとかたまりを見て、
// 先頭以外の部分が拡張子の一覧にあれば当てる（前の部分が重なる拡張子も、ひとかたまりの全体で比べる）。
func specHasFileName(text string) bool {
	for _, run := range specDottedRun.FindAllString(text, -1) {
		for _, ext := range strings.Split(run, ".")[1:] {
			if specFileExtensions[ext] {
				return true
			}
		}
	}
	return false
}

// specLineFlaw は、1 つの文 raw（前後の空白を除く前の値）の欠け・改行・長さ・混じりものを見て、外れの説明（短い文）を返す。
// name は欄の呼び名。空も外れ。
func specLineFlaw(name, raw string, limit int) string {
	if !utf8.ValidString(raw) || strings.ContainsAny(raw, "\r\n\u0085\u2028\u2029") {
		return name + "に改行が含まれる"
	}
	text := strings.TrimSpace(raw)
	if text == "" {
		return name + "が空"
	}
	if n := utf8.RuneCountInString(text); n > limit {
		return fmt.Sprintf("%sが長すぎる（%d 字）", name, n)
	}
	if flaw := specTextFlaw(text); flaw != "" {
		return fmt.Sprintf("%sに%sが含まれる", name, flaw)
	}
	return ""
}

// specOwnerTextWire は、読む文の JSON の読み取り用の形。
type specOwnerTextWire struct {
	Why               *string `json:"why"`
	Now               *string `json:"now"`
	RecommendedReason *string `json:"recommended_reason"`
	Options           []struct {
		Name           *string         `json:"name"`
		Effect         *string         `json:"effect"`
		DecisionChange json.RawMessage `json:"decision_change"`
	} `json:"options"`
}

// isRawNull は raw が無い・null か。
func isRawNull(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

// checkSpecTitle は題名 raw を検査する。使えるなら前後の空白を除いた題名を返し、使えなければ空を返す（題名だけを捨てる）。
// question は問いの全文（題名が全文と同じなら使わない。どちらも前後の空白を除いて比べる）。
func checkSpecTitle(raw json.RawMessage, question string) string {
	if isRawNull(raw) {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	if specLineFlaw("題名", s, specTitleMax) != "" || strings.TrimSpace(s) == strings.TrimSpace(question) {
		return ""
	}
	return strings.TrimSpace(s)
}

// checkSpecOwnerText は読む文 raw を、問いの選択肢の件数 options に照らして検査する。
// 使えるなら前後の空白を除いた読む文を返す。使えないなら、使わない理由（1 行）を返す（読む文が元から無いときは理由も空）。
func checkSpecOwnerText(raw json.RawMessage, options int) (*SpecOwnerText, string) {
	if isRawNull(raw) {
		return nil, "読む文が無い"
	}
	var w specOwnerTextWire
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, "読む文の型が違う"
	}
	if len(w.Options) != options {
		return nil, "選択肢の件数が全文と違う"
	}
	top := []struct {
		name string
		v    *string
		max  int
	}{
		{"なぜ決めるか", w.Why, specWhyMax}, {"いまの状態", w.Now, specNowMax}, {"おすすめの理由", w.RecommendedReason, specRecReasonMax},
	}
	out := SpecOwnerText{Options: make([]SpecOwnerTextOption, 0, options)}
	var texts [3]string
	for i, f := range top {
		if f.v == nil {
			return nil, f.name + "が無い"
		}
		if flaw := specLineFlaw(f.name, *f.v, f.max); flaw != "" {
			return nil, flaw
		}
		texts[i] = strings.TrimSpace(*f.v)
	}
	out.Why, out.Now, out.RecommendedReason = texts[0], texts[1], texts[2]
	for i, o := range w.Options {
		label := fmt.Sprintf("選択肢 %d の", i+1)
		if o.Name == nil || o.Effect == nil {
			return nil, label + "名前か結果が無い"
		}
		if flaw := specLineFlaw(label+"名前", *o.Name, specOptionNameMax); flaw != "" {
			return nil, flaw
		}
		if flaw := specLineFlaw(label+"結果", *o.Effect, specOptionEffectMax); flaw != "" {
			return nil, flaw
		}
		opt := SpecOwnerTextOption{Name: strings.TrimSpace(*o.Name), Effect: strings.TrimSpace(*o.Effect)}
		if len(bytes.TrimSpace(o.DecisionChange)) == 0 {
			return nil, label + "決定の変わり方の項目が無い"
		}
		if !isRawNull(o.DecisionChange) {
			var dcs string
			if json.Unmarshal(o.DecisionChange, &dcs) != nil {
				return nil, label + "決定の変わり方の型が違う"
			}
			if flaw := specLineFlaw(label+"決定の変わり方", dcs, specDecisionChangeMax); flaw != "" {
				return nil, flaw
			}
			dc := strings.TrimSpace(dcs)
			opt.DecisionChange = &dc
		}
		out.Options = append(out.Options, opt)
	}
	return &out, ""
}
