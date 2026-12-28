package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 枝に加えるコミットの説明。開発担当が提出のときに残した説明と、Flywheel の記録だけから機械的に組み立てる。
// 後で外部へ push されうるので、要求の本文・会話・指示文は使わず、担当の説明と題名も、必ず Public を通す。

// Note は、開発担当が提出版と一緒に残す、変更の経緯の説明。
type Note struct {
	Purpose  string `json:"purpose"`            // 目的と理由
	Change   string `json:"change"`             // 何を変えたか
	Decision string `json:"decision,omitempty"` // 重要な判断。無ければ空
}

// AcceptedNote は、実行 r の、受入に合格した版 revision の元になった提出の説明。ほかの提出の説明で代えない。無ければ nil。
// revision は、Latest に統合する進め方では統合した版、前からの進め方では提出版。
func AcceptedNote(r Run, revision string) *Note {
	source, round := revision, 0
	if x := r.Integrated; x != nil && x.Revision == revision {
		source, round = x.Source, x.Round
	}
	for _, s := range slices.Backward(r.Submissions) {
		if s.Revision == source && (round == 0 || s.Round+1 == round) {
			return s.Note
		}
	}
	return nil
}

// LandedIssue は、反映する版に含まれる課題 1 件の記録。
type LandedIssue struct {
	ID        string
	Title     string
	RequestID string
	Request   string // 要求の題名
	Note      *Note
	Checked   string // Flywheel の記録による検証の結果

	// 題名と説明が、次の文章の写しでないかを確かめるためだけに使う。
	Asked []string // 要求の本文と受入条件
	Told  []string // 担当に渡した課題の本文と補足
}

const (
	maxSubject  = 50 // 件名の文字数
	maxNotePart = 240
)

// LandMessage は、反映のコミットの説明。同じ記録からは同じ説明になる。checked は、出荷の検証の結果。
// local は、この PC の場所（保存先、リポジトリ）。
func LandMessage(c Candidate, issues []LandedIssue, checked string, local []string) string {
	// 題名も、題名を付けない依頼では本文の書き出しになる。写しを含むものは使わない。
	public := func(s string, n int, sources ...string) string {
		if copied(s, sources) || unquote(s, sources) != s {
			return ""
		}
		return cutTo(Public(s, local), n)
	}
	subject := fmt.Sprintf("Flywheel の版 %d を反映", c.Version)
	if n := len(issues); n > 0 {
		more, last := "", issues[n-1]
		if n > 1 {
			more = fmt.Sprintf("ほか %d 件", n-1)
		}
		room := maxSubject - utf8.RuneCountInString(more)
		head := public(last.Title, room, last.Asked...)
		if head == "" && last.Note != nil {
			head = public(last.Note.Change, room, slices.Concat(last.Asked, last.Told)...)
		}
		if head != "" {
			subject = head + more
		}
	}
	var b strings.Builder
	b.WriteString(subject + "\n")
	for _, i := range issues {
		title, request := public(i.Title, maxTitle, i.Asked...), public(i.Request, maxTitle, i.Asked...)
		b.WriteString("\n課題 " + i.ID)
		if title != "" {
			b.WriteString(": " + title)
		}
		if i.RequestID != "" {
			b.WriteString("（要求 " + i.RequestID)
			if request != "" && request != title {
				b.WriteString("「" + request + "」")
			}
			b.WriteString("）")
		}
		b.WriteString("\n")
		noted := false
		if i.Note != nil {
			for _, x := range [][2]string{{"目的", i.Note.Purpose}, {"変更", i.Note.Change}, {"判断", i.Note.Decision}} {
				sources := slices.Concat(i.Asked, i.Told)
				if copied(x[1], sources) {
					continue
				}
				if text := cutTo(Public(unquote(x[1], sources), local), maxNotePart); text != "" {
					b.WriteString(x[0] + ": " + text + "\n")
					noted = true
				}
			}
		}
		if !noted {
			b.WriteString("説明: 載せられる記録がありません\n")
		}
		if i.Checked != "" {
			b.WriteString("検証: " + i.Checked + "\n")
		}
	}
	if checked != "" {
		b.WriteString("\n出荷の検証: " + checked + "\n")
	}
	// Git は最後の段落だけを Trailer として読む。
	fmt.Fprintf(&b, "\nFlywheel-Version: %d\nFlywheel-Revision: %s\nFlywheel-Release: %s\n", c.Version, c.Revision, c.ID)
	for _, i := range issues {
		if i.RequestID != "" {
			fmt.Fprintf(&b, "Flywheel-Issue: %s/%s\n", i.RequestID, i.ID)
		}
	}
	return b.String()
}

func cutTo(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

const (
	hiddenPath   = "（この PC の場所のため省略）"
	hiddenSecret = "（認証情報の形のため省略）"
	hiddenQuote  = "（依頼の文章のため省略）"

	pathEnd = `[^\s、。，．「」『』（）()<>"'` + "`" + `;,|]*`
)

var (
	secrets = []*regexp.Regexp{
		regexp.MustCompile(`-----BEGIN [A-Z ]+-----.*?(?:-----END [A-Z ]+-----|$)`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]*)?`),
		regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s/@]+@[!-~]*`), // 認証情報の入った URL
		regexp.MustCompile(`(?i)[a-z0-9_-]*(?:password|passwd|secret|token|api[_-]?key|access[_-]?key)["']?\s*[:=]\s*["']?[!-~]{4,}`),
	}
	// 数字と英字が混ざるときだけ、認証情報とみなす。
	token = regexp.MustCompile(`(?i:\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{12,})|[A-Za-z0-9_+=-]{32,}`)
	// 絶対パスは、この PC の場所だと分かる書き出しだけを見る。/api/items のような URL の経路とは見分けられない。
	onDisk = regexp.MustCompile(`(?i)(^|[^\w./~-]|-[a-z])(?:file:/+|~[a-z0-9_-]*/|/(?:Users|home|root|private|tmp|var|opt|etc|mnt|media|Volumes|srv|usr|Library|Applications|workspaces?)/|[a-z]:[\\/]|\\\\)` + pathEnd)

	// Git と公開先のサービスが、説明の中でも意味を読み取る書き方。
	trailer = regexp.MustCompile(`([A-Za-z0-9]+(?:-[A-Za-z0-9]+)+)\s*:\s*`)
	mention = regexp.MustCompile(`(^|[^A-Za-z0-9_])@([A-Za-z0-9])`)
	ticket  = regexp.MustCompile(`#(\d)`)
	closing = regexp.MustCompile(`(?i)\b(close[sd]?|fix(?:e[sd])?|resolve[sd]?)(?:\s*:\s*|\s+)(https?://|[a-z]+-\d)`)
	skipCI  = regexp.MustCompile(`(?i)\[((?:skip|no) ci|ci skip|skip actions|actions skip)\]`)
)

// Public は、文章を、外部へ出しうる 1 行にする。改行と見えない文字を除き、個人情報・認証情報・この PC の場所を、形で分かる範囲で省く。
// Trailer、メンション、公開先の課題の番号、CI への指示に見える書き方は、読めるまま、働かない形にする。
func Public(s string, local []string) string {
	s = oneLine(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r) || unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError:
			return -1
		}
		return r
	}, s))
	for _, x := range secrets {
		s = x.ReplaceAllLiteralString(s, hiddenSecret)
	}
	local = slices.Clone(local)
	slices.SortFunc(local, func(a, b string) int { return len(b) - len(a) })
	for _, dir := range local { // 分かっている場所は、空白を含んでいても全体を省く
		if len(dir) > 1 {
			s = regexp.MustCompile(regexp.QuoteMeta(dir)+pathEnd).ReplaceAllLiteralString(s, hiddenPath)
		}
	}
	s = onDisk.ReplaceAllString(s, "${1}"+hiddenPath)
	s = token.ReplaceAllStringFunc(s, func(x string) string {
		if strings.ContainsAny(x, "0123456789") && strings.ContainsFunc(x, unicode.IsLetter) {
			return hiddenSecret
		}
		return x
	})
	s, _ = Redact(s)
	s = trailer.ReplaceAllString(s, "${1}：")
	s = mention.ReplaceAllString(s, "${1}＠${2}")
	s = ticket.ReplaceAllString(s, "＃${1}")
	s = closing.ReplaceAllString(s, "${1}：${2}")
	return skipCI.ReplaceAllString(s, "［${1}］")
}

// copied は、text に sources のどれかと 40 文字以上続けて同じ所があるか。空白と改行の違いは無視する。
func copied(text string, sources []string) bool {
	const long = 40
	bare := func(s string) string { return strings.Join(strings.Fields(s), "") }
	r := []rune(bare(text))
	for _, s := range sources {
		s = bare(s)
		for i := 0; i+long <= len(r); i++ {
			if strings.Contains(s, string(r[i:i+long])) {
				return true
			}
		}
	}
	return false
}

// unquote は、短い sources の全体を写した所だけを省く。前後の説明は残す。
// 記号・空白・見えない文字と、大文字小文字・全角半角の違いは無視する。sources の一部の言葉と同じだけの所は省かない。
func unquote(text string, sources []string) string {
	sources = slices.Clone(sources)
	slices.SortFunc(sources, func(a, b string) int { return len(b) - len(a) }) // 短い写しで、長い写しを切り分けない
	for _, s := range sources {
		s = strings.TrimSpace(s)
		want, in := letters(s)
		if len(want) < 2 {
			continue
		}
		end := func(s string, at int) int { _, size := utf8.DecodeRuneInString(s[at:]); return at + size }
		head, tail := s[:in[0]], s[end(s, in[len(in)-1]):] // 写しの前後の記号も、同じなら一緒に省く
		var b strings.Builder
		key, at := letters(text)
		last := 0
		for i := 0; i+len(want) <= len(key); {
			from, to := at[i], end(text, at[i+len(want)-1])
			if !slices.Equal(key[i:i+len(want)], want) || !standsAlone(text[:from], want, text[to:]) {
				i++
				continue
			}
			b.WriteString(strings.TrimSuffix(text[last:from], head) + hiddenQuote)
			last, i = len(text)-len(strings.TrimPrefix(text[to:], tail)), i+len(want)
		}
		text = b.String() + text[last:]
	}
	return text
}

// letters は、比べるための文字と、その s での位置。
func letters(s string) (key []rune, at []int) {
	for i, r := range s {
		if r >= '！' && r <= '～' {
			r -= '！' - '!'
		}
		if isLetter(r) {
			key, at = append(key, unicode.ToLower(r)), append(at, i)
		}
	}
	return key, at
}

func isLetter(r rune) bool { return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) }

// standsAlone は、before と after に挟まれた want が、別の言葉の一部ではないか。
// 4 文字までの短い言葉は、「ログイン画面」の「ログイン」のように別の言葉の一部になりやすいので、区切られているときだけ写しとみなす。
func standsAlone(before string, want []rune, after string) bool {
	word := func(r rune) bool { return r < utf8.RuneSelf && isLetter(r) }
	l, _ := utf8.DecodeLastRuneInString(before)
	n, _ := utf8.DecodeRuneInString(after)
	if len(want) <= 4 && (isLetter(l) || isLetter(n)) {
		return false
	}
	return !(word(l) && word(want[0]) || word(n) && word(want[len(want)-1]))
}
