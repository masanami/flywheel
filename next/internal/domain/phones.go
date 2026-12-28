package domain

import (
	"regexp"
	"slices"
	"strings"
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
func phones(s string) [][]int {
	var found [3][][]int // 0: 区切りがそろう、1: 区切りが混ざる、2: 改行をまたぐ
	for i := range len(s) {
		if startsNumber(s, i) {
			if end, rank := dial(s, i); end > 0 && isPhone(s[:i], s[i:end], s[end:]) {
				found[rank] = append(found[rank], []int{i, end})
			}
		}
	}
	var out [][]int
	for _, list := range found {
		var kept [][]int
		for _, m := range list {
			if slices.ContainsFunc(out, func(o []int) bool { return m[0] < o[1] && o[0] < m[1] }) {
				continue
			}
			if n := len(kept); n > 0 && m[0] < kept[n-1][1] { // どちらが番号か決められないので、両方を除く
				kept[n-1][1] = max(kept[n-1][1], m[1])
				continue
			}
			kept = append(kept, m)
		}
		out = append(out, kept...)
	}
	byStart := func(a, b []int) int { return a[0] - b[0] }
	slices.SortFunc(out, byStart)
	at := 0
	for _, m := range append(slices.Clone(out), []int{len(s), len(s)}) { // 残った部分から、桁の数が合わない番号を探す
		for i := at; i < m[0]; i++ {
			if !startsNumber(s, i) {
				continue
			}
			x := rough.FindStringSubmatchIndex(s[i:m[0]])
			if x == nil {
				continue
			}
			end := i + x[3]
			number := s[i:end]
			if !strings.Contains(number, "+") && strings.Contains(number, "-") && apart.MatchString(number) || !isPhone(s[:i], number, s[end:]) { // 「015-0001 100」は、2 つの数字
				continue
			}
			end += len(chain.FindString(s[end:m[0]])) // 続きの組を残さない
			out = append(out, []int{i, end})
			i = end - 1
		}
		at = m[1]
	}
	slices.SortFunc(out, byStart)
	return out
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

// phonesIn は、書き方をそろえる前の文章での、電話番号の範囲。
func phonesIn(s string) [][]int {
	text, at := narrow(s)
	out := phones(text)
	for _, m := range out {
		m[0], m[1] = at[m[0]], at[m[1]]
	}
	return out
}
