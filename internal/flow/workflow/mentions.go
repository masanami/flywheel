package workflow

import (
	"regexp"
	"strings"
)

// AgentNamePattern はサブエージェントの名前の規則（@名前 の名前・定義のファイルの名前）。
const AgentNamePattern = `[a-z0-9][a-z0-9-]*`

var reAgentName = regexp.MustCompile(`^` + AgentNamePattern + `$`)

// ValidAgentName は name がサブエージェントの名前の規則に合うか。
func ValidAgentName(name string) bool { return reAgentName.MatchString(name) }

// Mention は指示文の本文に書かれた @名前 の 1 件。
type Mention struct {
	Name string // @ の後の名前
	Line int    // その名前が最初に現れた行（本文の先頭を 1 行目とする）
}

// AgentMentions は、llm のステップの指示文の本文から @名前 の集まりを返す。検査と実行が同じ関数を使う。
//
//   - 次の中の @ は拾わない: フェンスのコードブロック（行頭の ``` または ~~~ で始まり、同じ印で閉じる範囲。
//     閉じる行は、同じ印を開いた長さ以上に並べただけの行。閉じなければ本文の最後まで）と、
//     インラインのコード（同じ長さのバッククォートの並びで囲んだ範囲。段落の中なら行をまたぐ。
//     段落は空行かフェンスの行で切れ、閉じる並びが段落の中に無ければ、開く並びは文字として読む）。
//   - @ の直前は、行頭か、ASCII の英数字・.・_・%・+・-・/・@ のどれでもない文字。
//   - @ の直後は名前の規則に合う語。最長の並びで切り、末尾の - は名前に含めない。
//     切った並びの直後が ASCII の英数字・_・@ なら拾わない。直後が . で、その次が ASCII の英数字でも拾わない（@example.com の形）。
//   - 同じ名前は 1 つとし、最初の行を返す。順は最初に現れた順。
func AgentMentions(body string) []Mention {
	var out []Mention
	seen := map[string]bool{}
	var fence fenceState
	var para []string // 段落（フェンスの外の、空行で切れる行の並び）
	paraStart := 0
	flush := func() {
		if len(para) == 0 {
			return
		}
		for _, m := range scanParagraph(strings.Join(para, "\n"), paraStart) {
			if !seen[m.Name] {
				seen[m.Name] = true
				out = append(out, m)
			}
		}
		para = nil
	}
	for i, line := range strings.Split(body, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if fence.open {
			if fence.closes(line) {
				fence = fenceState{}
			}
			continue
		}
		if f, ok := fenceOpening(line); ok {
			flush()
			fence = f
			continue
		}
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if len(para) == 0 {
			paraStart = i + 1
		}
		para = append(para, line)
	}
	flush()
	return out
}

// fenceState はフェンスのコードブロックの中にいるときの、開いた印。
type fenceState struct {
	open bool
	mark byte // '`' か '~'
	n    int  // 開いた印の並びの長さ
}

// fenceOpening は line がフェンスを開く行（行頭の ``` または ~~~ の 3 つ以上の並び）か。
func fenceOpening(line string) (fenceState, bool) {
	if line == "" || (line[0] != '`' && line[0] != '~') {
		return fenceState{}, false
	}
	n := runLen(line, 0)
	if n < 3 {
		return fenceState{}, false
	}
	// バッククォートのフェンスの情報の文字列にバッククォートは書けない（その行はインラインのコードの並び）。
	if line[0] == '`' && strings.Contains(line[n:], "`") {
		return fenceState{}, false
	}
	return fenceState{open: true, mark: line[0], n: n}, true
}

// closes は line が、開いているフェンスを閉じる行か（同じ印を開いた長さ以上に並べただけの行）。
func (f fenceState) closes(line string) bool {
	if line == "" || line[0] != f.mark {
		return false
	}
	n := runLen(line, 0)
	return n >= f.n && strings.TrimSpace(line[n:]) == ""
}

// runLen は s の at 以降で、s[at] と同じバイトが続く長さ。
func runLen(s string, at int) int {
	n := 0
	for at+n < len(s) && s[at+n] == s[at] {
		n++
	}
	return n
}

// scanParagraph は段落 text（行を \n でつないだもの。先頭は本文の startLine 行目）の @名前 を、現れた順に返す
// （同じ名前の重複も含む）。
func scanParagraph(text string, startLine int) []Mention {
	var ms []Mention
	line := startLine
	for i := 0; i < len(text); {
		switch text[i] {
		case '\n':
			line++
			i++
		case '`':
			n := runLen(text, i)
			if end, ok := closingBackticks(text, i+n, n); ok {
				line += strings.Count(text[i:end], "\n")
				i = end // 閉じる並びの後ろから読む
			} else {
				i += n // 閉じないバッククォートは文字として読む
			}
		case '@':
			if name, next, ok := mentionAt(text, i); ok {
				ms = append(ms, Mention{Name: name, Line: line})
				i = next
			} else {
				i++
			}
		default:
			i++
		}
	}
	return ms
}

// closingBackticks は line の from 以降（行をまたぐ）で、ちょうど n 個のバッククォートの並びを探し、その並びの後ろの位置を返す。
func closingBackticks(line string, from, n int) (int, bool) {
	for i := from; i < len(line); {
		if line[i] != '`' {
			i++
			continue
		}
		m := runLen(line, i)
		if m == n {
			return i + m, true
		}
		i += m
	}
	return 0, false
}

// mentionAt は line[at] の @ が名前として拾えるなら、名前と、読み終えた位置を返す。
func mentionAt(line string, at int) (string, int, bool) {
	if at > 0 {
		switch p := line[at-1]; {
		case isASCIIAlnum(p), p == '.', p == '_', p == '%', p == '+', p == '-', p == '/', p == '@':
			return "", 0, false
		}
	}
	start := at + 1
	end := start
	for end < len(line) && isNameByte(line[end], end == start) {
		end++
	}
	if end == start {
		return "", 0, false
	}
	// 語の直後の条件は、最長の並びの直後で見る（末尾の - を切る前）。
	if end < len(line) {
		c := line[end]
		if isASCIIAlnum(c) || c == '_' || c == '@' {
			return "", 0, false
		}
		if c == '.' && end+1 < len(line) && isASCIIAlnum(line[end+1]) {
			return "", 0, false
		}
	}
	name := strings.TrimRight(line[start:end], "-")
	if name == "" { // 名前の先頭は英数字なので、ここへは来ない
		return "", 0, false
	}
	return name, end, true
}

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// isNameByte は名前の規則（[a-z0-9][a-z0-9-]*）の 1 バイト。first は名前の先頭か。
func isNameByte(c byte, first bool) bool {
	if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
		return true
	}
	return !first && c == '-'
}
