package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// このファイルは、仮決めの区分（見てほしいもの・記録だけのもの）と、行ごとの表示の値（要約・理由・ほかの案）の規則を持つ
// （docs/features/supervisor-provisional-decisions.md の §8・決定 14。S5）。
// 区分は記録のときに決めて行に書く（読むときに導かない）。要約・理由・ほかの案は、行に監督役が書いた値か flywheel が選択肢から作ったほかの案だけを書き、
// 無いときの組み立ては読むときに 1 つの関数（composeProvisionalDisplay）で行う。ここは純粋関数だけで、ストアを読み書きしない。

// ReviewClass は仮決めの区分。
type ReviewClass string

// 仮決めの区分の値（表 provisional_decision の review_class）。
const (
	ReviewClassReview     ReviewClass = "review"      // 見てほしいもの
	ReviewClassRecordOnly ReviewClass = "record_only" // 記録だけのもの
)

// svLenientText は、監督役の出力の文字列の欄。文字列でない値・null は空として読み、出力全体を不正にしない。
type svLenientText string

// UnmarshalJSON は文字列だけを受け、ほかの型の値は空にする（誤りにしない）。
func (t *svLenientText) UnmarshalJSON(b []byte) error {
	var v string
	if err := json.Unmarshal(b, &v); err != nil {
		*t = ""
		return nil
	}
	*t = svLenientText(v)
	return nil
}

// svLenientList は、監督役の出力の文字列の配列の欄。配列でない値は nil、文字列でない要素と空白だけの要素は捨てる（出力全体を不正にしない）。
type svLenientList []string

// UnmarshalJSON は文字列の配列だけを受ける。
func (l *svLenientList) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		*l = nil
		return nil
	}
	var out []string
	for _, r := range raw {
		var s string
		if err := json.Unmarshal(r, &s); err != nil || strings.TrimSpace(s) == "" {
			continue
		}
		out = append(out, s)
	}
	*l = out
	return nil
}

// SVDeclaration は、監督役が出力に書く区分・要約・理由・ほかの案の申告（SVOutput の最上位と SVAnswer の各要素に同じキーで置く）。
// どの欄も、無い・null・型が違うときは空として読み、出力全体を不正にはしない。申告は、答えてよいか・上げるかの判定（根拠の検査・任せるモードの絞り）に使わない。
type SVDeclaration struct {
	ReviewClass  svLenientText `json:"review_class,omitempty"`
	Summary      svLenientText `json:"summary,omitempty"`
	Reason       svLenientText `json:"reason,omitempty"`
	Alternatives svLenientList `json:"alternatives,omitempty"`
}

// declaredReviewClass は、申告の区分を読む。文字列 record_only と完全に一致するときだけ記録だけ、ほかは見てほしいもの。
func (d SVDeclaration) declaredReviewClass() ReviewClass {
	if string(d.ReviewClass) == string(ReviewClassRecordOnly) {
		return ReviewClassRecordOnly
	}
	return ReviewClassReview
}

// collapseToOneLine は文を前後の空白を除いた 1 行にする（改行を含む空白の連なりを 1 つの空白にする）。
func collapseToOneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// normalizedAlternatives は申告のほかの案から、空白だけのものを除き、前後の空白を除いたものを返す。無ければ nil。
func (d SVDeclaration) normalizedAlternatives() []string {
	var out []string
	for _, a := range d.Alternatives {
		if t := strings.TrimSpace(a); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// qualityGateOptionSets は品質検査の待ちの選択肢の並び（fix・rerun・abort の待ちと、rerun・abort の待ち。並びまで一致したものだけ）。
var qualityGateOptionSets = [][]string{{"fix", "rerun", "abort"}, {"rerun", "abort"}}

// isQualityGateOptions は、選択肢が品質検査の待ちの並びと一致するか。respond・abort や follow-decision・abort など、並びが違う待ちには当てない。
func isQualityGateOptions(options []string) bool {
	for _, set := range qualityGateOptionSets {
		if slices.Equal(options, set) {
			return true
		}
	}
	return false
}

// answerReviewClass は、問い（選択肢 options）への答え answer の区分を決める。
// 品質検査の待ちに fix か rerun で答えたものは、申告に関わらず記録だけ（flywheel の固定）。abort と、ほかの問いは申告に従う（無い・読めないは見てほしいもの）。
func answerReviewClass(options []string, answer string, declared SVDeclaration) ReviewClass {
	if isQualityGateOptions(options) {
		switch strings.TrimSpace(answer) {
		case "fix", "rerun":
			return ReviewClassRecordOnly
		}
	}
	return declared.declaredReviewClass()
}

// answerAlternatives は、答えのほかの案。問いに選択肢があれば、選ばなかった選択肢の見出し（選んだ見出しを除いた残り）、
// 無ければ監督役の申告のほかの案（無ければ nil）。
func answerAlternatives(options []string, answer string, declared SVDeclaration) []string {
	if len(options) == 0 {
		return declared.normalizedAlternatives()
	}
	chosen := strings.TrimSpace(answer)
	var out []string
	for _, o := range options {
		if strings.TrimSpace(o) != chosen {
			out = append(out, o)
		}
	}
	return out
}

// applyDeclaration は、答えた問い q に、区分・要約・理由・ほかの案を入れる（対処の記録の questions の要素へ持たせる。人あてのゲートへの答えは、
// 結果が決まった後に仮決めを書くので、答えたときの申告をここから引き継ぐ）。options は問いの選択肢の見出し（無ければ空）。
// qualityGateRule が真のときだけ、品質検査の待ちの規則（answerReviewClass）を当てる（下書きの問いには当てない）。
func applyDeclaration(q SupervisorQuestion, options []string, d SVDeclaration, qualityGateRule bool) SupervisorQuestion {
	if qualityGateRule {
		q.ReviewClass = string(answerReviewClass(options, q.Answer, d))
	} else {
		q.ReviewClass = string(d.declaredReviewClass())
	}
	q.Summary = collapseToOneLine(string(d.Summary))
	q.Reason = strings.TrimSpace(string(d.Reason))
	q.Alternatives = answerAlternatives(options, q.Answer, d)
	return q
}

// provisionalDisplay は、仮決めの行ごとの表示の値（要約・理由・ほかの案）。
type provisionalDisplay struct {
	Summary      string
	Reason       string
	Alternatives []string
}

// firstLine は文の最初の空でない行を、前後の空白を除いて返す。
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			return t
		}
	}
	return ""
}

// composeProvisionalDisplay は仮決めの行の要約・理由・ほかの案を、行に書いた値と無いときの規則（§8）から組み立てる（読むときの唯一の関数）。
// stored は行の列（無ければ空・nil）、actionNote・actionFindings は元の対処の記録の添え書きと調べた内容、planVersion は元の対処の記録の計画の版（approve_plan だけが使う）。
func composeProvisionalDisplay(d *ProvisionalDecision, stored provisionalDisplay, actionNote, actionFindings string, planVersion *int64) provisionalDisplay {
	reasonFallback := joinNonEmpty("\n", strings.TrimSpace(actionNote), strings.TrimSpace(actionFindings))
	if d.Kind == ProvisionalKindApprovePlan {
		out := provisionalDisplay{Reason: reasonFallback, Alternatives: []string{}}
		out.Summary = firstLine(d.Decision)
		if planVersion != nil {
			out.Summary = fmt.Sprintf("計画の第 %d 版を承認した", *planVersion)
		}
		var lines []string
		for _, b := range d.Basis {
			lines = append(lines, fmt.Sprintf("%s（%s）", b.Path, b.Locator))
		}
		if len(lines) > 0 {
			out.Reason = strings.Join(lines, "\n")
		}
		return out
	}
	out := provisionalDisplay{Summary: stored.Summary, Reason: stored.Reason, Alternatives: stored.Alternatives}
	if out.Summary == "" {
		decision := firstLine(d.Decision)
		question := ""
		if len(d.Questions) > 0 {
			question = firstLine(d.Questions[0])
		}
		switch {
		case question != "" && decision != "":
			out.Summary = question + " → " + decision
		case decision != "":
			out.Summary = decision
		default:
			out.Summary = question
		}
	}
	if out.Reason == "" {
		out.Reason = reasonFallback
	}
	if out.Alternatives == nil {
		out.Alternatives = []string{}
	}
	return out
}

// joinNonEmpty は空でない文だけを sep でつなぐ。
func joinNonEmpty(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}
