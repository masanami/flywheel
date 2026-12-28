package domain

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// 電話番号を、隣の数字（受付番号、郵便番号、日付、件数）や英数字の識別番号と見分ける規則。文章は narrow で書き方をそろえてから渡す。
// 続いた数字の組を 1 つずつ読み、桁数と組の分かれ方が日本の電話番号に合うものを、区切りのそろったものから順に選ぶ。
// こうすると、「001 090-1234-5678」の 001 とつなげて、番号の末尾を残すことがない。

const blank = `[\s\p{Zs}]{0,2}`

var (
	// 国番号と、国内用に添える 0（+81(0)90-1234-5678）。
	country = regexp.MustCompile(`^(?:\(\+81\)|\+81|0081)` + blank + `[-.]?` + blank + `(?:(?:\(0\)|0[-.\s\p{Zs}])` + blank + `[-.]?` + blank + `)?`)
	group   = regexp.MustCompile(`^(?:\((\d+)\)|(\d+))`)
	between = regexp.MustCompile(`^` + blank + `[-.]?` + blank)
	spaced  = regexp.MustCompile(`^[\s\p{Zs}]+-[\s\p{Zs}]+$`)
	apart   = regexp.MustCompile(`\d[\s\p{Zs}]+\d`)

	cellular = regexp.MustCompile(`^0[5-9]0\d{8}$`)
	landline = regexp.MustCompile(`^0[1-9]\d{8}$`)
	virtual  = regexp.MustCompile(`^0[5-9]0`) // 固定電話には無い始まり

	// 桁の数が合わない番号の形。隣の数字とつなげないよう、改行はまたがない。
	rough = regexp.MustCompile(`^((?:\(0\d{1,4}\)|(?:\(\+81\)|\+81)[- \t\p{Zs}(]{0,2}(?:0\)[- \t\p{Zs}]{0,2})?\d{1,4}|0[1-9]\d{0,3})[- \t\p{Zs}()]{0,2}\d{1,4}[- \t\p{Zs})]{0,2}\d{3,4})(?:\D|$)`)
	chain = regexp.MustCompile(`^(?:-\d+)+`)

	// 番号にそのまま続く英数字と、そのうち番号の見出しになる言葉。
	wordBefore  = regexp.MustCompile(`\w*$`)
	wordAfter   = regexp.MustCompile(`^\w*`)
	phoneBefore = regexp.MustCompile(`(?i)(?:tel|fax|phone|mobile|cell)_*$`)
	phoneAfter  = regexp.MustCompile(`(?i)^_*(?:tel|fax|phone|mobile|cell|mail|ext|x\d)`)
	dotBefore   = regexp.MustCompile(`\d\.$`)
	dotAfter    = regexp.MustCompile(`^\.\d`)
)

// phones は、電話番号の範囲を前から順に返す。数字の続きからは始めず、数字の途中では終わらない。
func phones(s string) [][]int { return withRough(s, dialed(s)) }

// span は、番号の範囲と、その区切りのそろい方。
type span struct{ from, to, rank int }

const (
	even    = iota // 区切りがそろう
	uneven         // 区切りが混ざる
	cutting        // カード番号の候補が、別の数字や日付の途中を切るか、空白とハイフンを混ぜている
	broken         // 改行をまたぐ
)

func (a span) meets(b span) bool { return a.from < b.to && b.from < a.to }

func (a span) in(list []span) bool { return slices.ContainsFunc(list, a.meets) }

// settle は、候補を区切りのそろったものから順に選ぶ。同じそろい方で重なるときは、どちらが番号か決められないので、まとめて 1 つにする。
func settle(found []span) (out []span) {
	for rank := even; rank <= broken; rank++ {
		var kept []span
		for _, m := range found {
			if m.rank != rank || m.in(out) {
				continue
			}
			if n := len(kept); n > 0 && m.from < kept[n-1].to {
				kept[n-1].to = max(kept[n-1].to, m.to)
				continue
			}
			kept = append(kept, m)
		}
		out = append(out, kept...)
	}
	slices.SortFunc(out, func(a, b span) int { return a.from - b.from })
	return out
}

// dialed は、桁数と組の分かれ方が合う電話番号。
func dialed(s string) []span {
	var found []span
	for i := range len(s) {
		if startsNumber(s, i) {
			if end, rank := dial(s, i); end > 0 && isPhone(s[:i], s[i:end], s[end:]) {
				found = append(found, span{i, end, rank})
			}
		}
	}
	return settle(found)
}

// withRough は、選んだ番号 taken に、残った部分にある、桁の数が合わない電話番号を加える。
func withRough(s string, taken []span) (out [][]int) {
	at := 0
	for _, m := range append(slices.Clone(taken), span{from: len(s), to: len(s)}) {
		for i := at; i < m.from; i++ {
			if !startsNumber(s, i) {
				continue
			}
			x := rough.FindStringSubmatchIndex(s[i:m.from])
			if x == nil {
				continue
			}
			end := i + x[3]
			number := s[i:end]
			if !strings.Contains(number, "+") && strings.Contains(number, "-") && apart.MatchString(number) || !isPhone(s[:i], number, s[end:]) { // 「015-0001 100」は、2 つの数字
				continue
			}
			end += len(chain.FindString(s[end:m.from])) // 続きの組を残さない
			out = append(out, []int{i, end})
			i = end - 1
		}
		if m.from < len(s) {
			out = append(out, []int{m.from, m.to})
		}
		at = m.to
	}
	return out
}

// ---- カード番号と、隣の電話番号 ----

var (
	postBefore = regexp.MustCompile(`(?:^|\D)\d{3}-$`)                                                             // 郵便番号の途中
	partAfter  = regexp.MustCompile(`^(?:(?:19|20)\d\d(?:-\d{1,2}-\d|/\d{1,2}/\d|[ \p{Zs}]?年)|0\d{3}-\d{1,3}-\d)`) // 最後の組が、日付の年か、電話番号の初め
	loose      = regexp.MustCompile(`[\d)][\s\p{Zs}]+[\d(]`)                                                       // 空白だけで区切った組
	fours      = regexp.MustCompile(`^\d{4}([-\s\p{Zs}])\d{4}([-\s\p{Zs}])\d{4}([-\s\p{Zs}])\d{4}`)
	digits     = regexp.MustCompile(`\d+`)
	// 番号にそのまま続けて書く、カードの種別と見出し。ほかの英字（SKU、PO）に続く番号は、識別番号とみなして残す。
	cardBefore = regexp.MustCompile(`(?i)(?:visa|master|jcb|amex|americanexpress|diners|dinersclub|discover|unionpay|card(?:_?(?:no|num|number))?)_*$`)
)

// cards は、4 桁ずつ 4 組に区切ったカード番号の候補。4 桁の組が 5 つ以上続けば、重なったまま全部を返す。
// 改行も区切りとみなす。空白と改行は隣の数字との区切りにも使うので、電話番号と重なるときは、ハイフンでつないだものだけを、そろった区切りとみなす。
func cards(s string) (out []span) {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			continue
		}
		m := fours.FindStringSubmatchIndex(s[i:])
		if m == nil || !isCard(s, i, i+m[1]) {
			continue
		}
		gaps := s[i+m[2]:i+m[3]] + s[i+m[4]:i+m[5]] + s[i+m[6]:i+m[7]]
		inLine := strings.ReplaceAll(gaps, "\n", "")
		rank := uneven
		switch {
		case gaps == "---":
			rank = even
		case strings.Contains(inLine, "-") && strings.Trim(inLine, "-") != "", postBefore.MatchString(s[:i]), partAfter.MatchString(s[i+m[1]-4:]): // 「060-0001 4111 …」の 0001 から始まる候補は、郵便番号の途中を切る
			rank = cutting
		}
		out = append(out, span{i, i + m[1], rank})
	}
	return out
}

// longs は、区切らずに書いたカード番号や口座番号。
func longs(s string) (out [][]int) {
	for _, m := range digits.FindAllStringIndex(s, -1) {
		if n := m[1] - m[0]; n >= 12 && n <= 19 && isCard(s, m[0], m[1]) {
			out = append(out, m)
		}
	}
	return out
}

// isCard は、s の from から to までの数字が、ほかの数字の途中でも、英字に続く識別番号でもないか。
func isCard(s string, from, to int) bool {
	labeled := cardBefore.MatchString(s[max(0, from-24):from])
	if from > 0 && inWord(s[from-1]) && !labeled {
		return false
	}
	return to == len(s) || !inWord(s[to]) || labeled && (s[to] < '0' || s[to] > '9')
}

func inWord(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// numbers は、カード番号と電話番号の範囲を前から順に返す。
// 片方を先に除くと、もう片方の一部を取り込んで残りを見分けられなくなるので、同じ文章から一緒に探す。
func numbers(s string) [][]int {
	calls := dialed(s)
	var clear, clash []span
	for _, c := range cards(s) {
		if c.in(calls) {
			clash = append(clash, c)
		} else {
			c.rank = max(c.rank, uneven) // カード番号どうしでは、ハイフンと空白のどちらでつないだかで優先を決めない
			clear = append(clear, c)
		}
	}
	// 「03-1234-5678 4111 1111 1111 1111」の 1234 から始まる候補は電話番号に重なるが、4111 から始まる候補は重ならない。
	taken := split(clear)
	for _, c := range clash {
		if !c.in(taken) {
			calls = join(s, calls, c)
		}
	}
	taken = append(taken, calls...)
	slices.SortFunc(taken, func(a, b span) int { return a.from - b.from })
	return withRough(s, taken)
}

// split は、カード番号が 2 つ以上続くときに 1 つずつへ分ける。4 組ずつに分けられなければ、どこからが番号か決められないので、まとめて 1 つにする。
func split(found []span) (out []span) {
	settled := settle(found)
	for k, m := range settled {
		each := tile(found, m, m.rank)
		if each == nil { // 端の組を残さないよう、途中を切る候補も合わせて分け直す
			others := slices.Delete(slices.Clone(settled), k, k+1)
			for _, c := range found {
				if c.rank == cutting && c.meets(m) && !c.in(others) && !c.in(out) {
					m.from, m.to = min(m.from, c.from), max(m.to, c.to)
				}
			}
			each = tile(found, m, cutting)
		}
		if each == nil {
			each = []span{m}
		}
		out = append(out, each...)
	}
	return out
}

// tile は、m の中を、rank までの候補で端から端まですき間なく分ける。分けられなければ nil。
func tile(found []span, m span, rank int) (out []span) {
	at := m.from
	for _, c := range found {
		if c.rank > rank || c.from < at || c.to > m.to {
			continue
		}
		if c.from-at > utf8.UTFMax { // 間に、区切りの 1 文字だけでなく数字が残る
			return nil
		}
		out, at = append(out, c), c.to
	}
	if at != m.to {
		return nil
	}
	return out
}

// join は、選んだ番号 calls に、それと重なるカード番号の候補 c を加える。どちらが番号か決められないときは、まとめて 1 つにする。
func join(s string, calls []span, c span) []span {
	var rest []span
	all := c
	for _, p := range calls {
		switch {
		case !p.meets(c):
			rest = append(rest, p)
		case p.rank > c.rank && !strings.Contains(s[c.from:c.to], "\n"): // 「090 4111-1111-1111-1111」の 090 は、カード番号とは別の数字
		case p.from < c.from && s[p.to] != '-' && p.rank == even && (!loose.MatchString(s[p.from:p.to]) || s[p.to] == '\n' && c.rank == cutting): // 「03-1234-5678 1000 2000」は、電話番号の後に別の数字が続く
			return calls
		default:
			all.from, all.to = min(all.from, p.from), max(all.to, p.to)
		}
	}
	return append(rest, all)
}

func startsNumber(s string, i int) bool {
	return s[i] == '(' || s[i] == '+' || s[i] == '0' && (i == 0 || s[i-1] < '0' || s[i-1] > '9')
}

// dial は、s の i から始まる、桁数と組の分かれ方が合う電話番号の終わりと、区切りのそろい方を返す。無ければ 0。
func dial(s string, i int) (end, rank int) {
	at := i + len(country.FindString(s[i:]))
	var sizes []int
	number, same, wide, dotted := "", "", false, false
	for n := range 3 {
		gap := ""
		if n > 0 {
			gap = between.FindString(s[at:])
		}
		m := group.FindStringSubmatch(s[at+len(gap):])
		if m == nil {
			return 0, 0
		}
		digits := m[1] + m[2]
		if n == 0 && at > i {
			digits = "0" + strings.TrimPrefix(digits, "0")
		}
		if n > 0 {
			dotted = dotted || strings.Contains(gap, ".")
			wide = wide || strings.Contains(gap, ".") || spaced.MatchString(gap)
			switch {
			case strings.Contains(gap, "\n"):
				rank = 2
			case m[1] != "" || s[at-1] == ')': // 括弧も区切りになる
			case same == "":
				same = gap
			case same != gap:
				rank = max(rank, 1)
			}
		}
		at += len(gap) + len(m[0])
		number += digits
		sizes = append(sizes, len(digits))
		if !fits(number, sizes, wide, dotted) || dotted && (dotBefore.MatchString(s[:i]) || dotAfter.MatchString(s[at:])) {
			continue
		}
		if n == 1 {
			rank = max(rank, 1)
		}
		return at, rank
	}
	return 0, 0
}

// fits は、桁数と組の分かれ方が電話番号に合うか。wide は、ピリオドか、両側に空白のある記号で区切ったもの。版や範囲の書き方にも使うので、狭く受ける。
func fits(number string, sizes []int, wide, dotted bool) bool {
	mobile := cellular.MatchString(number)
	if !mobile && (!landline.MatchString(number) || virtual.MatchString(number)) {
		return false
	}
	first, last := sizes[0], sizes[len(sizes)-1]
	switch len(sizes) {
	case 1:
		return true
	case 2:
		return (!wide || mobile && !dotted) && (first >= 2 && last >= 6 && last <= 8 || last == 4)
	}
	if wide && first == 2 && !strings.Contains("346", number[1:2]) { // 2 桁の市外局番は 03、04、06 だけ
		return false
	}
	return first >= 2 && first <= 5 && (last == 4 || slices.Equal(sizes, []int{4, 3, 3}))
}

// isPhone は、電話番号の形をした x が電話番号か。日付や短い番号は、桁数で見分ける。
// 英数字がそのまま続くときは、識別番号（SKU0123456789、ハッシュ値）と見分けるため、見出し（TEL）か、携帯電話の形か、区切りがあるものに限る。
func isPhone(before, x, after string) bool {
	number := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, x)
	if len(number) < 10 {
		return false
	}
	head, tail := wordBefore.FindString(before), wordAfter.FindString(after)
	if x[0] != '0' { // 括弧か国番号から始まる
		head = ""
	}
	switch {
	case head == "" && tail == "", phoneBefore.MatchString(head), phoneAfter.MatchString(tail), strings.Contains(x, "+"), cellular.MatchString(number):
		return true
	}
	return landline.MatchString(number) && len(x) > len(number) && !strings.ContainsAny(head+tail, "0123456789")
}

// numbersIn は、書き方をそろえる前の文章での、カード番号と電話番号の範囲。
func numbersIn(s string) [][]int {
	text, at := narrow(s)
	out := numbers(text)
	for _, m := range out {
		m[0], m[1] = at[m[0]], at[m[1]]
	}
	return out
}
