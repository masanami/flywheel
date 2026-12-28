package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 会話からの仕事の依頼の規則。登録するのは利用者が明示した操作だけで、ここでは内容の読み取りと、登録の前に確かめることを決める。

// 依頼の種類。
const (
	OrderDevelop  = "develop"  // 開発。通常の課題になる
	OrderResearch = "research" // 調査。SV が読むだけで調べ、結果を会話に返す
	OrderDocument = "document" // 決定事項の文書化。合意と理由だけを残す
)

// 文書を残す場所。
const (
	PlaceRepo      = "repo"      // リポジトリの文書。検証を伴う通常の課題になる
	PlaceKnowledge = "knowledge" // ワークスペースの業務知識
)

// Draft は依頼の内容。AI の下書きと、利用者が送る依頼の両方に使う。
type Draft struct {
	Kind       string `json:"kind,omitempty"` // 空なら develop
	Title      string `json:"title"`
	Body       string `json:"body"` // 文書化では、合意した内容
	Acceptance string `json:"acceptance,omitempty"`
	Reason     string `json:"reason,omitempty"` // 文書化の、合意の理由
	Place      string `json:"place,omitempty"`  // 文書化で、残す場所

	Unclear []string `json:"unclear,omitempty"` // AI の下書きで、まだ決まっていないこと。登録の前に利用者が確かめる
	Unasked bool     `json:"unasked,omitempty"` // 利用者が頼んでいないのに、AI が挙げた
}

// Order は、利用者が会話から出した依頼。どの仕事になったかを会話に残す。
type Order struct {
	Draft
	From       string `json:"from,omitempty"` // 元にした下書きの発言
	RequestID  string `json:"requestId,omitempty"`
	IssueID    string `json:"issueId,omitempty"`
	RunID      string `json:"runId,omitempty"`      // 調査と、業務知識への記録
	DecisionID string `json:"decisionId,omitempty"` // 委譲の外なので、採るかを待っている判断
	Checked    string `json:"checked,omitempty"`    // 業務知識に残す前に利用者が確かめた、仕事の除外事項
}

// Report は、会話から出した依頼の結果。
type Report struct {
	Order       string   `json:"order"`  // 依頼の発言
	Status      string   `json:"status"` // done|failed|cancelled|withdrawn|declined
	Basis       []string `json:"basis,omitempty"`
	Unconfirmed []string `json:"unconfirmed,omitempty"`
	File        string   `json:"file,omitempty"` // 残した業務知識（knowledge からの相対パス）
	Revision    string   `json:"revision,omitempty"`
}

// OrderKind は依頼の種類。以前の下書きには無い。
func (d Draft) OrderKind() string {
	if d.Kind == "" {
		return OrderDevelop
	}
	return d.Kind
}

// Trim は前後の空白を除き、種類に関係しない項目を外す。
func (d Draft) Trim() Draft {
	d.Kind, d.Title, d.Body, d.Acceptance, d.Reason = d.OrderKind(), strings.TrimSpace(d.Title), strings.TrimSpace(d.Body), strings.TrimSpace(d.Acceptance), strings.TrimSpace(d.Reason)
	if d.Kind != OrderDocument {
		d.Reason, d.Place = "", ""
	}
	return d
}

// CheckDraft は、受けられない形の依頼を断る。
func CheckDraft(d Draft) error {
	switch {
	case !slices.Contains([]string{OrderDevelop, OrderResearch, OrderDocument}, d.OrderKind()):
		return fmt.Errorf("依頼の種類 %q は使えません", d.Kind)
	case d.Place != "" && d.Place != PlaceRepo && d.Place != PlaceKnowledge:
		return fmt.Errorf("文書を残す場所 %q は使えません", d.Place)
	case d.Title == "":
		return fmt.Errorf("題名を入力してください")
	case len(d.Title) > 1000 || len(d.Body) > 200_000 || len(d.Acceptance) > 200_000 || len(d.Reason) > 200_000:
		return fmt.Errorf("題名か本文が長すぎます")
	case d.OrderKind() == OrderDocument && utf8.RuneCountInString(d.Body)+utf8.RuneCountInString(d.Reason) > 8000:
		return fmt.Errorf("文書に残す内容が長すぎます（合わせて 8,000 字まで）。会話の写しではなく、合意と理由だけに絞ってください")
	}
	return nil
}

// Same は、同じ内容の依頼か。
func (d Draft) Same(o Draft) bool {
	a, b := d.Trim(), o.Trim()
	return a.Kind == b.Kind && a.Title == b.Title && a.Body == b.Body && a.Acceptance == b.Acceptance && a.Reason == b.Reason && a.Place == b.Place
}

// Lacks は、文書化の依頼に足りない項目。AI に補わせず、利用者が書く。
func (d Draft) Lacks() []string {
	var out []string
	if d.OrderKind() != OrderDocument {
		return nil
	}
	if d.Body == "" {
		out = append(out, "合意した内容")
	}
	if d.Reason == "" {
		out = append(out, "合意の理由")
	}
	if d.Place == "" {
		out = append(out, "残す場所（業務知識かリポジトリの文書）")
	}
	return out
}

// ---- 入力欄の文章の読み取り ----

const maxTitle = 100

var section = regexp.MustCompile(`^(?:#+\s*)?(受入条件|理由|合意)\s*(?:[:：]\s*(.*))?$`)

// ReadDraft は、入力欄の文章を依頼の内容にする。1 行目が題名、残りが本文。
// 「受入条件:」と、文書化での「合意:」「理由:」の後は、その項目になる。文章は言い換えない。
func ReadDraft(kind, text string) Draft {
	parts := map[string][]string{}
	at := ""
	for line := range strings.Lines(strings.TrimSpace(text)) {
		line = strings.TrimRight(line, " \t\r\n")
		if m := section.FindStringSubmatch(strings.TrimSpace(line)); m != nil && (kind == OrderDocument) == (m[1] != "受入条件") {
			at, line = m[1], m[2]
		}
		parts[at] = append(parts[at], line)
	}
	join := func(k string) string { return strings.TrimSpace(strings.Join(parts[k], "\n")) }
	d := Draft{Kind: kind, Acceptance: join("受入条件"), Reason: join("理由")}
	head, agreed := join(""), join("合意")
	if head == "" {
		head, agreed = agreed, ""
		d.Body = head // 題名の無い合意は、合意をそのまま本文にも残す
	}
	first, rest, _ := strings.Cut(head, "\n")
	d.Title = strings.TrimSpace(first)
	if utf8.RuneCountInString(d.Title) > maxTitle {
		d.Title, rest = shorten(d.Title), head
	}
	if d.Body == "" {
		d.Body = strings.TrimSpace(strings.TrimSpace(rest) + "\n\n" + agreed)
	}
	if d.Body == "" && kind == OrderDocument {
		d.Body = head
	}
	return d.Trim()
}

func shorten(s string) string {
	r := []rune(s)
	if i := slices.Index(r[:maxTitle], '。'); i > 0 {
		return string(r[:i])
	}
	s = string(r[:60])
	for i := range masked { // 省略の印の途中では切らない
		if i > 0 && strings.HasSuffix(s, masked[:i]) {
			s = strings.TrimSuffix(s, masked[:i])
			break
		}
	}
	return s + "…"
}

// ---- 登録の前に確かめること ----

// 担当には会話が渡らないので、会話の中の何かを指す言葉だけでは、何の仕事か伝わらない。
var pointing = []struct {
	word string
	not  []string // 後ろに続くと、指す言葉ではなくなる
	pre  []string // 前にあると、別の言葉の一部になる
}{
	{"それ", []string{"ぞれ", "でも", "なり", "ゆえ", "では"}, []string{"お", "恐"}},
	{"これ", []string{"から", "まで"}, nil},
	{"あれ", []string{"ば", "これ"}, []string{"で", "と"}},
	{"この件", nil, nil}, {"その件", nil, nil}, {"あの件", nil, nil}, {"例の", nil, []string{"事", "特", "前", "定", "実"}}, {"さっきの", nil, nil}, {"先ほどの", nil, nil}, {"前の話", nil, nil}, {"いまの話", nil, nil}, {"今の話", nil, nil},
}

func refers(s string) string {
	for _, p := range pointing {
		for i := 0; ; {
			n := strings.Index(s[i:], p.word)
			if n < 0 {
				break
			}
			before, after := s[:i+n], s[i+n+len(p.word):]
			i += n + len(p.word)
			if !slices.ContainsFunc(p.not, func(x string) bool { return strings.HasPrefix(after, x) }) &&
				!slices.ContainsFunc(p.pre, func(x string) bool { return strings.HasSuffix(before, x) }) {
				return p.word
			}
		}
	}
	return ""
}

var (
	vague    = regexp.MustCompile(`いい感じ|良い感じ|よしなに|適当に|うまいこと|なんとかして|何とかして|もっと良く|もっとよく`)
	question = regexp.MustCompile(`([?？]|ですか|ますか|でしょうか|だろうか|かな)[。\s]*$`)
	either   = regexp.MustCompile(`それとも|どちらか|どっちか`)
	// 何の仕事かを示さない言葉。長いものから除く。
	filler = regexp.MustCompile(`お願いいたします|お願いします|お願い|よろしく|して(ください|下さい|ほしい|欲しい|おいて)|しておいて|しといて|ください|下さい|いい感じ|良い感じ|よしなに|適当|うまいこと|なんとか|何とか|ちゃんと|もっと|良く|よく|進めて|始めて|着手|承認|対応|直して|直す|修正|改善|調べて|調査|書いて|残して|記録|文書化|やって|全部|了解|はい|いいです|(?i:ok|please|do it)|その件|この件|あの件|例の|さっき|先ほど|前の話|いまの話|今の話|それ|これ|あれ|[でをにはがものとやかねよしてすま\s。、．，！!？?・…「」ー〜~.,]`)
)

// Doubts は、登録の前に利用者が確かめること。free は、下書きではなく入力欄の文章からの依頼。
func (d Draft) Doubts(free bool) []string {
	out := []string{}
	for _, u := range d.Unclear {
		if u = strings.TrimSpace(u); u != "" {
			out = append(out, "まだ決まっていないこと: "+u)
		}
	}
	if lacks := d.Lacks(); len(lacks) > 0 {
		out = append(out, "次の項目がありません: "+strings.Join(lacks, "、")+"。AI では補わないので、下書きを編集して書いてください。")
	}
	all := d.Title + "\n" + d.Body
	switch word := refers(d.Title); {
	case d.Unspecific():
		out = append(out, "何に対する、どんな仕事かが読み取れません。担当には会話が渡らないので、この文章だけで分かるように書いてください。")
	case free && word != "":
		out = append(out, "「"+word+"」が何を指すかは、担当に伝わりません。会話は担当に渡らないため、対象を題名か本文に書いてください。")
	}
	if !free {
		return out
	}
	if d.Acceptance == "" && vague.MatchString(all) {
		out = append(out, "「"+vague.FindString(all)+"」だけでは、どうなれば終わりかを確かめられません。")
	}
	if d.OrderKind() == OrderDevelop && d.Acceptance == "" {
		if question.MatchString(strings.TrimSpace(all)) {
			out = append(out, "質問のように読めます。仕事として登録するか、相談として送るかを選んでください。")
		} else if either.MatchString(all) {
			out = append(out, "どちらにするかが決まっていないように読めます。")
		}
	}
	return out
}

// Unspecific は、対象も内容も読み取れない依頼か。「それでお願いします」のような返事が当たる。
func (d Draft) Unspecific() bool {
	return utf8.RuneCountInString(filler.ReplaceAllString(d.Title+d.Body+d.Acceptance, "")) < 2
}

// ---- 文書に残す内容 ----

const masked = "（個人情報のため省略）"

// personal は、narrow で書き方をそろえた文章から、個人情報と認証情報の範囲を探す。
var personal = []func(string) [][]int{
	all(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)+`),
	all(`〒[\s\p{Zs}]*\d{3}-?\d{4}`),
	phones,
	all(`\b(?:\d{4}[-\s\p{Zs}]){3}\d{4}\b|\b\d{12,19}\b`),
	all(`\b(?:sk|ghp|gho|ghs|github_pat|xox[abposr]|AKIA|AIza)[-_A-Za-z0-9]{12,}`),
}

func all(expr string) func(string) [][]int {
	re := regexp.MustCompile(expr)
	return func(s string) [][]int { return re.FindAllStringIndex(s, -1) }
}

var (
	// 電話番号の形。国番号の後には、国内用の 0 を括弧書きで添えることがある（+81(0)90-1234-5678）。
	phone = regexp.MustCompile(`^((?:\(0\d{1,4}\)|(?:\(\+81\)|\+81)[-\s\p{Zs}(]{0,2}(?:0\)[-\s\p{Zs}]{0,2})?\d{1,4}|0\d{1,4})[-\s\p{Zs}()]{0,2}\d{1,4}[-\s\p{Zs})]{0,2}\d{3,4})(?:\D|$)`)
	// 番号にそのまま続く英数字と、そのうち番号の見出しになる言葉。
	wordBefore  = regexp.MustCompile(`\w*$`)
	wordAfter   = regexp.MustCompile(`^\w*`)
	phoneBefore = regexp.MustCompile(`(?i)(?:tel|fax|phone|mobile|cell)_*$`)
	phoneAfter  = regexp.MustCompile(`(?i)^_*(?:tel|fax|phone|mobile|cell|mail|ext|x\d)`)
	cellular    = regexp.MustCompile(`^0[5-9]0\d{8}$`)
	landline    = regexp.MustCompile(`^0[1-9]\d{8}$`)
)

// phones は、電話番号の範囲を返す。数字の続きからは始めず、数字の途中では終わらない。
func phones(s string) (out [][]int) {
	for i := 0; i < len(s); i++ {
		if !strings.ContainsRune("0(+", rune(s[i])) || s[i] == '0' && i > 0 && isDigit(s[i-1]) {
			continue
		}
		if m := phone.FindStringSubmatchIndex(s[i:]); m != nil && isPhone(s[:i], s[i:i+m[3]], s[i+m[3]:]) {
			out = append(out, []int{i, i + m[3]})
			i += m[3] - 1
		}
	}
	return out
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

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// Redact は、形から分かる個人情報と認証情報を除き、除いた数を返す。
func Redact(s string) (string, int) {
	n := 0
	for _, find := range personal {
		text, at := narrow(s)
		var b strings.Builder
		last := 0
		for _, m := range find(text) {
			b.WriteString(s[last:at[m[0]]])
			b.WriteString(masked)
			last = at[m[1]]
			n++
		}
		b.WriteString(s[last:])
		s = b.String()
	}
	var b strings.Builder
	last := 0
	for _, m := range named.FindAllStringSubmatchIndex(s, -1) {
		name, honor, after := s[m[2]:m[3]], s[m[4]:m[5]], s[m[1]:]
		if !isName(name, honor, after) {
			continue
		}
		b.WriteString(s[last : m[2]-familyBefore(s[last:m[2]], name)])
		b.WriteString(masked)
		last = m[1]
		n++
	}
	b.WriteString(s[last:])
	return strings.ReplaceAll(b.String(), "（"+masked+"）", masked), n // 括弧の中を除いたときに、括弧を重ねない
}

// narrow は、全角の英数字と記号、番号の区切りに使う横線を、半角にそろえた文章と、その各バイトの s での位置を返す。
// 「データー」の長音を壊さないよう、横線とみなすのは数字か閉じ括弧の直後だけ。
func narrow(s string) (string, []int) {
	out, at := make([]byte, 0, len(s)), make([]int, 0, len(s)+1)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r >= '！' && r <= '～' {
			r -= '！' - '!'
		} else if len(out) > 0 && strings.ContainsRune("0123456789)", rune(out[len(out)-1])) && strings.ContainsRune("‐‑‒–—―−ーｰ", r) {
			r = '-'
		}
		if r < utf8.RuneSelf {
			out, at = append(out, byte(r)), append(at, i)
		} else {
			for j := range size {
				out, at = append(out, s[i+j]), append(at, i)
			}
		}
		i += size
	}
	return string(out), append(at, len(s))
}

// Hide は、SV が個人情報だと見分けた文字を除く。空白・全角と半角・大文字と小文字の違いは、同じ文字とみなす。除くだけで、内容を加えない。
func Hide(s string, found []string) (string, int) {
	n := 0
	found = slices.Clone(found)
	slices.SortStableFunc(found, func(a, b string) int { return len(plain(b)) - len(plain(a)) })
	for _, x := range found {
		if utf8.RuneCountInString(plain(x)) < 2 || inMask(x) {
			continue
		}
		var b strings.Builder
		last := 0
		for _, at := range spans(s, x) {
			b.WriteString(s[last:at[0]])
			b.WriteString(masked)
			last = at[1]
			n++
		}
		b.WriteString(s[last:])
		s = b.String()
	}
	return s, n
}

func inMask(x string) bool { return strings.Contains(plain(masked), plain(x)) }

// fold は、書き方の違いを除いた文字。空白と見えない文字は 0 にする。
func fold(r rune) rune {
	switch {
	case unicode.IsSpace(r) || unicode.Is(unicode.Cf, r):
		return 0
	case r >= '！' && r <= '～': // 全角の英数字と記号
		r -= '！' - '!'
	}
	return unicode.ToLower(r)
}

func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r = fold(r); r == 0 {
			return -1
		}
		return r
	}, s)
}

// spans は、書き方の違いを除くと x と同じになる、s の中の範囲。重ならないように前から選ぶ。
// 書き方が違うときは、英数字の語の途中から始まるか途中で終わるものを含めない。「a l」は「a later」の一部ではない。
func spans(s, x string) [][2]int {
	want := []rune(plain(x))
	x = strings.TrimSpace(x)
	if len(want) == 0 {
		return nil
	}
	var runes []rune // 比べる文字と、その s での位置
	var from, to []int
	for i, r := range s {
		if f := fold(r); f != 0 {
			runes, from, to = append(runes, f), append(from, i), append(to, i+utf8.RuneLen(r))
		}
	}
	word := func(r rune) bool { return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r)) }
	var out [][2]int
	for i := 0; i+len(want) <= len(runes); i++ {
		end := i + len(want)
		if !slices.Equal(runes[i:end], want) {
			continue
		}
		a, b := from[i], to[end-1]
		if s[a:b] != x && (i > 0 && to[i-1] == a && word(runes[i-1]) && word(want[0]) ||
			end < len(runes) && from[end] == b && word(runes[end]) && word(want[len(want)-1])) {
			continue
		}
		out = append(out, [2]int{a, b})
		i = end - 1
	}
	return out
}

func (d Draft) kept() string { return d.Title + "\n" + d.Body + "\n" + d.Reason + "\n" + d.Acceptance }

// Unhidable は、SV が個人情報だと見分けたのに Hide では除けず、残す文章に残る文字。
// 1 文字を一律に置き換えると無関係な語を壊すので、除かずに利用者へ書き直しを頼む。
func (d Draft) Unhidable(found []string) []string {
	r, _ := d.RedactDraft(found)
	text := strings.ReplaceAll(r.kept(), masked, "\n")
	return pick(found, func(x string) bool { return len(spans(text, x)) > 0 })
}

// Unfound は、SV が個人情報だと見分けたのに、書き方の違いを除いても依頼の文章に見つからない文字。
// 別の書き方で残っているかもしれないので、除けたことにしない。
func (d Draft) Unfound(found []string) []string {
	text := d.kept()
	return pick(found, func(x string) bool { return !inMask(x) && len(spans(text, x)) == 0 })
}

func pick(found []string, ok func(string) bool) []string {
	var out []string
	for _, x := range found {
		if x = strings.TrimSpace(x); plain(x) != "" && ok(x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// RedactDraft は、文書に残す項目から個人情報を除く。
func (d Draft) RedactDraft(found []string) (Draft, int) {
	total := 0
	// 本文の初めを短くした題名は、切れ目にかかった氏名を見分けられない。本文から除いた後で、題名を作り直す。
	head, cut := strings.CutSuffix(d.Title, "…")
	cut = cut && head != "" && strings.HasPrefix(d.Body, head)
	for _, p := range []*string{&d.Title, &d.Body, &d.Reason, &d.Acceptance} {
		var a, b int
		*p, a = Redact(*p)
		*p, b = Hide(*p, found)
		total += a + b
	}
	if cut && total > 0 {
		d.Title, _, _ = strings.Cut(strings.TrimSpace(d.Body), "\n")
		if d.Title = strings.TrimSpace(d.Title); utf8.RuneCountInString(d.Title) > maxTitle {
			d.Title = shorten(d.Title)
		}
	}
	d.Unclear = slices.Clone(d.Unclear)
	for i := range d.Unclear {
		d.Unclear[i], _ = Redact(d.Unclear[i])
		d.Unclear[i], _ = Hide(d.Unclear[i], found)
	}
	return d, total
}

// Hollow は、個人情報を除いた後に、残す合意か理由が無くなったか。
func (d Draft) Hollow() bool {
	left := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, masked, "")) }
	return left(d.Body) == "" || left(d.Reason) == ""
}

// Copied は、内容が 1 つの会話 said の写しか。次のどれかなら写しとみなす。
//   - 長さのある発言が 3 つ以上、そのまま入っている。合意と理由は 1 つずつの発言で足りる。
//   - 利用者と AI のやり取りの、すべての発言が入っている。短い会話は、全文でも 3 つに届かない。
//   - 依頼と、その結果の両方が、そのまま入っている。結果だけから決めたことや、失敗した依頼と同じ内容は、写しとみなさない。
func (d Draft) Copied(said []Message) bool {
	bare := func(s string) string { // 貼り付けで変わる空白と改行、除いた個人情報の違いを、同じ発言とみなす
		s, _ = Redact(strings.TrimSpace(s))
		return strings.Join(strings.Fields(s), "")
	}
	text := bare(d.Title + "\n" + d.Body + "\n" + d.Reason)
	// 「はい」のような短い発言だけなら、偶然すべて含まれうる。長い発言があるか、内容の半分以上を占めるときだけ写しとみなす。
	const long = 10
	most := func(size int) bool { return size*2 >= utf8.RuneCountInString(text) }
	asked := map[string]string{}
	for _, m := range said {
		if m.Order != nil {
			asked[m.ID] = bare(m.Text)
		}
	}
	for _, m := range said {
		if m.Report == nil {
			continue
		}
		q, a := asked[m.Report.Order], bare(m.Text)
		if q == "" || a == "" || !strings.Contains(text, q) || !strings.Contains(text, a) {
			continue
		}
		if x, y := utf8.RuneCountInString(q), utf8.RuneCountInString(a); max(x, y) >= long || most(x+y) {
			return true
		}
	}
	seen, roles, size, all := map[string]bool{}, map[string]bool{}, 0, true
	for _, m := range said {
		if m.Order != nil || m.Report != nil {
			continue
		}
		t := bare(m.Text)
		if !strings.Contains(text, t) {
			all = false
			continue
		}
		roles[m.Role] = true
		size += utf8.RuneCountInString(t)
		if utf8.RuneCountInString(t) >= long {
			seen[t] = true
		}
	}
	whole := all && len(roles) > 1 && (len(seen) > 0 || most(size))
	return whole || len(seen) > 2
}

// KnowledgeText は、業務知識に残す Markdown。利用者が確かめた合意と理由だけでできている。
func (d Draft) KnowledgeText(day, source string) string {
	return fmt.Sprintf("# %s\n\n%s に合意。出どころ: %s\n\n## 合意した内容\n\n%s\n\n## 理由\n\n%s\n", oneLine(d.Title), day, source, d.Body, d.Reason)
}

const documentRule = `対象は、この合意が関わるリポジトリの文書だけです。上の合意と理由だけを、読み手に合う場所へ反映してください。ここに無い決定、会話の写し、個人情報は書かないでください。`

const documentDone = `- 合意した内容と理由が、対象の文書に過不足なく書かれている。
- 合意に無い決定、会話の写し、個人情報が増えていない。
- 文書のほかは変わっていない。`

// AsIssue は、リポジトリの文書を変える依頼を、通常の課題の内容にする。
func (d Draft) AsIssue() Draft {
	out := Draft{Kind: OrderDevelop, Title: d.Title, Acceptance: d.Acceptance,
		Body: "合意した内容:\n" + d.Body + "\n\n理由:\n" + d.Reason + "\n\n" + documentRule}
	if out.Acceptance == "" {
		out.Acceptance = documentDone
	}
	return out
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Entrusted は、利用者が会話から頼んだ課題を、いまの委譲のまま要求に加えて始めてよいか。
// SV が加える課題の数の上限は、利用者が頼んだ課題には掛けない。
func Entrusted(s Settings, r Request) bool {
	r.Added = 0
	return MayAdd(s, r)
}

// MayInquire は、会話からの調査と記録を起動してよいか。待つ理由を返す。
func MayInquire(s Settings, r Request, attempts []Attempt) string {
	if p := pausedBy(s, r); p != "" {
		return p
	}
	if r.Delegation == nil {
		return ""
	}
	why, _ := overLimit(r.Delegation.TokenLimit, attempts)
	return why
}
