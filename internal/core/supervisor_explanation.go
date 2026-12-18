package core

// このファイルは、監督役が人へ上げる問いに書く説明（SVExplanation）の検査（docs/features/readable-waiting-question.md の要件 6）を 1 か所に持つ。
// 1 つでも外れたら説明の全体を使わず、用意した文を出す（一部だけを残して混ぜない）。検査に外れても「上げる」の判断と調べたこと・推奨は残す。

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// 説明の欄の長さ（文字数）の範囲。
const (
	svExplanationTitleMax    = 60
	svExplanationHappenedMax = 300
	svExplanationAssessMax   = 300
	svExplanationReasonMax   = 200
)

// 説明を使わなかった理由の文（用意した文にした理由。保存して、後から数えられるようにする）。
const (
	preparedReasonExplanationMissing  = "監督役が説明を書かなかったため、用意した文を出しています"
	preparedReasonExplanationRejected = "監督役の説明が決まりに合わなかったため（%s）、用意した文を出しています"
	preparedReasonAnswerNotAccepted   = "監督役の答えは受け付けず（答えられる回数の上限に達しているため）、用意した文を出しています"
	preparedReasonExplainDone         = "この待ちでは説明のための呼び出しを済ませているため、用意した文を出しています"
)

var (
	// 検査（1）番号。前後が半角の英数字でないひとかたまりに当てる（svBoundedMatch）。
	svIDPattern = regexp.MustCompile(`(?:C|G|H|R|Y|T|L|O|F|OP|AP|PD|BM|RQ|SL|TA)-[0-9]+`)
	// 検査（2）外部の実行の番号（フローの実行の番号）。9 桁以上の数字は、トークンごとに見る。
	svFlowRunPattern = regexp.MustCompile(`[0-9]{8}-[0-9]{6}-[0-9a-f]{6}`)
	// 検査（4）ファイルの場所。先頭が / ~/ ./ ../ のものと、/ でつないだ名前が拡張子で終わるもの。
	svPathStartPattern = regexp.MustCompile(`(?:^|[\s\x{3000}(（\[［「『【〈《"'“‘<、。，．,.;:：；!?！？])(?:~/|\./|\.\./|/)[0-9A-Za-z]`)
	svPathChainPattern = regexp.MustCompile(`[0-9A-Za-z_.\-]+(?:/[0-9A-Za-z_.\-]+)+\.[A-Za-z][0-9A-Za-z]*`)
	// 検査（5）URL。
	svURLPattern = regexp.MustCompile(`https?://`)
	// 検査（3）（2）と内部の値の検査が使う、半角の英数字の連なり・値のひとかたまり。
	svAlnumRun  = regexp.MustCompile(`[0-9A-Za-z]+`)
	svValueRun  = regexp.MustCompile(`[0-9A-Za-z_-]+`)
	svHexCommit = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	svAllDigits = regexp.MustCompile(`^[0-9]+$`)
)

// svIsAlnum は半角の英数字か。
func svIsAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// svBoundedMatch は、re に当たるものが、前後が半角の英数字でないひとかたまりとしてあるかを返す。
func svBoundedMatch(re *regexp.Regexp, s string) bool {
	for _, loc := range re.FindAllStringIndex(s, -1) {
		if loc[0] > 0 && svIsAlnum(s[loc[0]-1]) {
			continue
		}
		if loc[1] < len(s) && svIsAlnum(s[loc[1]]) {
			continue
		}
		return true
	}
	return false
}

// svTextFlaw は、説明の 1 つの欄の文 text に混じりものがあれば、その種類を返す（無ければ空）。internal は内部の値（止まり方・手・表示名を持つ選択肢の渡す値）。
func svTextFlaw(text string, internal map[string]bool) string {
	switch {
	case strings.Contains(text, "`"):
		return "バッククォートまたはコードの囲み"
	case svURLPattern.MatchString(text):
		return "URL"
	case svBoundedMatch(svIDPattern, text):
		return "課題などの番号"
	case svBoundedMatch(svFlowRunPattern, text):
		return "外部の実行の番号"
	case svPathStartPattern.MatchString(text) || svPathChainPattern.MatchString(text):
		return "ファイルの場所"
	}
	for _, tok := range svAlnumRun.FindAllString(text, -1) {
		if len(tok) >= 9 && svAllDigits.MatchString(tok) {
			return "外部の実行の番号"
		}
		if svHexCommit.MatchString(tok) && !svAllDigits.MatchString(tok) {
			return "コミットの番号"
		}
	}
	for _, tok := range svValueRun.FindAllString(text, -1) {
		if internal[tok] {
			return "内部の値"
		}
	}
	return ""
}

// svInternalValues は、説明の文に書いてはいけない内部の値の集合を作る。止まり方・手の値（写しを持たず、一覧から取る）と、
// 表示名を持つ選択肢の渡す値。表示名の無い選択肢の渡す値は、止まり方や手と同じ綴りでも外す（その値は説明に書いてよい）。
func svInternalValues(values []string, ot *ContractOwnerText) map[string]bool {
	m := map[string]bool{}
	for _, k := range StopKindValues() {
		m[string(k)] = true
	}
	for _, h := range SupervisorHandValues() {
		m[string(h)] = true
	}
	for _, v := range values {
		if svHasDisplayName(ot, v) {
			m[v] = true
		} else {
			delete(m, v)
		}
	}
	return m
}

// svHasDisplayName は、選択肢の渡す値 v が表示名を持つか（owner_text に label が書かれているか）。
func svHasDisplayName(ot *ContractOwnerText, v string) bool {
	if ot == nil {
		return false
	}
	o, ok := ot.Options[v]
	return ok && o.Label != ""
}

// checkSVExplanation は監督役の説明 ex を検査する。values は問いの選択肢の渡す値（並びの順）、ot は関門の定義の文（無ければ nil）。
// 使えるなら、前後の空白を除いた説明を返す。使えなければ、使わない理由（短い文）を返す。
func checkSVExplanation(ex *SVExplanation, values []string, ot *ContractOwnerText) (*SVExplanation, string) {
	if ex == nil {
		return nil, ""
	}
	if ex.RecommendedOption == nil || ex.RecommendedReason == nil {
		return nil, "おすすめの欄が無い"
	}
	rawFields := []string{ex.Title, ex.Happened, ex.Assessment, *ex.RecommendedOption, *ex.RecommendedReason}
	for _, r := range rawFields {
		// 改行と長さは、空白を除く前の文で見る（前後の改行・空白も外れにする）。
		if !utf8.ValidString(r) || strings.ContainsAny(r, "\r\n\u0085\u2028\u2029") {
			return nil, "欄に改行が含まれる"
		}
	}
	opt, reason := strings.TrimSpace(*ex.RecommendedOption), strings.TrimSpace(*ex.RecommendedReason)
	out := SVExplanation{
		Title: strings.TrimSpace(ex.Title), Happened: strings.TrimSpace(ex.Happened), Assessment: strings.TrimSpace(ex.Assessment),
		RecommendedOption: &opt, RecommendedReason: &reason,
	}
	type field struct {
		name     string
		text     string
		raw      string
		max      int
		required bool
	}
	fields := []field{
		{"題名", out.Title, ex.Title, svExplanationTitleMax, true},
		{"何が起きたか", out.Happened, ex.Happened, svExplanationHappenedMax, true},
		{"見立て", out.Assessment, ex.Assessment, svExplanationAssessMax, true},
		{"おすすめの理由", reason, *ex.RecommendedReason, svExplanationReasonMax, opt != ""},
	}
	internal := svInternalValues(values, ot)
	for _, f := range fields {
		if f.text == "" {
			if f.required {
				return nil, f.name + "の欄が無い"
			}
			continue
		}
		if n := utf8.RuneCountInString(f.raw); n > f.max {
			return nil, fmt.Sprintf("%sが長すぎる（%d 字）", f.name, n)
		}
		if flaw := svTextFlaw(f.text, internal); flaw != "" {
			return nil, fmt.Sprintf("%sに%sが含まれる", f.name, flaw)
		}
	}
	if opt == "" && reason != "" {
		return nil, "おすすめの選択肢が空なのに理由がある"
	}
	if opt != "" && !slices.Contains(values, opt) {
		return nil, "おすすめの選択肢が問いの選択肢に無い"
	}
	return &out, ""
}
