package domain

import (
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReadDraftKeepsTheWords(t *testing.T) {
	for name, c := range map[string]struct {
		kind, text string
		want       Draft
	}{
		"1 行":       {OrderDevelop, " 10 件ちょうどを許可する \n", Draft{Title: "10 件ちょうどを許可する"}},
		"受入条件":      {OrderDevelop, "境界を直す\n\n背景の説明\n続き\n受入条件:\n- 9 を拒否\n- 10 を許可", Draft{Title: "境界を直す", Body: "背景の説明\n続き", Acceptance: "- 9 を拒否\n- 10 を許可"}},
		"同じ行":       {OrderResearch, "境界を調べる\n受入条件：場所が分かる", Draft{Title: "境界を調べる", Acceptance: "場所が分かる"}},
		"合意と理由":     {OrderDocument, "境界の決定\n合意: 10 を許可する\n理由: 案内と合わせるため", Draft{Title: "境界の決定", Body: "10 を許可する", Reason: "案内と合わせるため"}},
		"合意から始まる":   {OrderDocument, "合意: 10 を許可する\n理由: 案内と合わせるため", Draft{Title: "10 を許可する", Body: "10 を許可する", Reason: "案内と合わせるため"}},
		"理由は開発では本文": {OrderDevelop, "境界を直す\n理由: 困っている", Draft{Title: "境界を直す", Body: "理由: 困っている"}},
	} {
		c.want.Kind = c.kind
		if got := ReadDraft(c.kind, c.text); !got.Same(c.want) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	long := strings.Repeat("長い説明", 30) + "。続き"
	if d := ReadDraft(OrderDevelop, long); d.Body != long || len([]rune(d.Title)) > maxTitle {
		t.Errorf("長い 1 行 = %+v", d)
	}
}

func TestDoubtsAskOnlyWhenUnclear(t *testing.T) {
	for _, text := range []string{"それでお願いします", "これ直して", "OK、進めてください", "さっきのを直して", "いい感じにしておいて", "お願いします", "画面をいい感じにして", "10 件ちょうどは許可されますか？", "件数で絞るか、それとも日付で絞る", "例の不具合を直して", "その件を進めて"} {
		if len(ReadDraft(OrderDevelop, text).Doubts(true)) == 0 {
			t.Errorf("確かめない: %s", text)
		}
	}
	for _, text := range []string{"10 件ちょうどの注文が拒否される不具合を直して", "CI を速くする", "それぞれの画面に戻るボタンを付ける", "件数があれば表示する", "これまでの記録を CSV で出せるようにする", "事例の一覧を追加する", "おそれのある操作の前に尋ねる", "limit.py の境界を直す\n\nそれ以外は変えない", "README の誤字を直す"} {
		if got := ReadDraft(OrderDevelop, text).Doubts(true); len(got) != 0 {
			t.Errorf("%s: %q", text, got)
		}
	}
	if got := ReadDraft(OrderResearch, "10 件ちょうどは許可されますか？").Doubts(true); len(got) != 0 {
		t.Errorf("調査の問い = %q", got)
	}
	if got := (Draft{Title: "境界を直す", Unclear: []string{"数値以外の扱い", " "}}).Doubts(false); len(got) != 1 || !strings.Contains(got[0], "数値以外の扱い") {
		t.Errorf("下書きの未決 = %q", got)
	}
	if got := (Draft{Kind: OrderDocument, Title: "境界の決定", Body: "10 を許可"}).Lacks(); len(got) != 2 {
		t.Errorf("足りない項目 = %q", got)
	}
}

func TestRedactPersonalButKeepTheDecision(t *testing.T) {
	for text, want := range map[string]string{
		"田中さん（tanaka@example.com、090-1234-5678）と決めた": masked + "（" + masked + "、" + masked + "）と決めた",
		"住所は〒100-0001、鍵は ghp_abcdefghijklmnop0123":   "住所は" + masked + "、鍵は " + masked,
		"スミス様と山田氏の合意":                                masked + "と" + masked + "の合意",
		"カードは 4111 1111 1111 1111":                   "カードは " + masked,
	} {
		if got, n := Redact(text); got != want || n == 0 {
			t.Errorf("%q → %q (%d)", text, got, n)
		}
	}
	keep := "お客様と利用者さんへの画面仕様は同様。氏名の欄、2026-12-28 の 10:30、100-200 件、版 d6086a84285bb83fd5dfbe45e593fe50e8e032f3、多様な様式、皆さん、担当者さん、ユーザーさん、E-24"
	if got, n := Redact(keep); got != keep || n != 0 {
		t.Errorf("残すはずの文 → %q", got)
	}
	d, n := Draft{Body: "tanaka_t が決めた。tanaka_t", Reason: "理由"}.RedactDraft([]string{"tanaka_t", "無い文字", "a", "個人"})
	if n != 2 || strings.Contains(d.Body, "tanaka") || d.Reason != "理由" || d.Hollow() {
		t.Errorf("SV が見つけた文字 = %+v %d", d, n)
	}
	if d, _ := (Draft{Body: "a@example.com", Reason: "理由"}).RedactDraft(nil); !d.Hollow() {
		t.Errorf("空になった合意 = %+v", d)
	}
}

func TestCopiedCountsWholeMessages(t *testing.T) {
	said := []Message{{Text: "一つ目の発言はこの文です"}, {Text: "二つ目の発言はこの文です"}, {Text: "三つ目の発言はこの文です"}, {Text: "はい"}}
	d := Draft{Body: "一つ目の発言はこの文です\n二つ目の発言はこの文です", Reason: "はい"}
	if d.Copied(said) {
		t.Error("合意と理由だけを、写しとみなした")
	}
	d.Reason = "三つ目の発言はこの文です"
	if !d.Copied(said) {
		t.Error("会話の写しを見落とした")
	}
	said[2].Text = "三つ目は me@example.com の発言です"
	if d, _ = (Draft{Body: d.Body, Reason: said[2].Text}).RedactDraft(nil); !d.Copied(said) {
		t.Errorf("個人情報を除いた写し = %+v", d)
	}
}

func TestCopiedFindsAWholeShortTalk(t *testing.T) {
	talk := func(texts ...string) (out []Message) {
		for i, x := range texts {
			out = append(out, Message{Role: []string{"user", "ai"}[i%2], Text: x})
		}
		return out
	}
	for name, c := range map[string]struct {
		said []Message
		d    Draft
		want bool
	}{
		"1 往復の全文":        {talk("今日は雨だった。10 件は許可でよいか", "はい、案内と合います"), Draft{Body: "あなた: 今日は雨だった。10 件は許可でよいか\n\nAI: はい、\n案内と合います", Reason: "記録"}, true},
		"短い発言だけの全文":      {talk("許可でよい？", "よいです"), Draft{Body: "許可でよい？\nよいです", Reason: "記録"}, true},
		"合意と理由に分けた全文":    {talk("10 件ちょうどは許可する", "案内の表記と合わせるためです"), Draft{Body: "10 件ちょうどは許可する", Reason: "案内の表記と合わせるためです"}, true},
		"利用者の発言だけ":       {talk("10 件ちょうどは許可する", "承知しました。ほかに決めることはありますか"), Draft{Body: "10 件ちょうどは許可する", Reason: "案内と合わせる"}, false},
		"短い相づちが偶然含まれる":   {talk("許可", "はい"), Draft{Body: "はい・いいえの選択肢を持つ確認画面では、管理者の許可を求める", Reason: "誤操作を減らすため"}, false},
		"応答の無い、1 つの発言だけ": {talk("10 件ちょうどは許可する"), Draft{Body: "10 件ちょうどは許可する", Reason: "案内と合わせる"}, false},
	} {
		if got := c.d.Copied(c.said); got != c.want {
			t.Errorf("%s: 写し = %v", name, got)
		}
	}
}

func TestUnhidableNamesAreReported(t *testing.T) {
	d := Draft{Title: "林道の決定", Body: "担当は林。山本 太郎も同席", Reason: "案内と合わせる"}
	if got := d.Unhidable([]string{"林", "山本 太郎", "", "森"}); !slices.Equal(got, []string{"林"}) {
		t.Errorf("除けない文字 = %q", got)
	}
	if got := d.Unhidable([]string{"担当は林", "林道"}); len(got) != 0 {
		t.Errorf("除けた文字 = %q", got)
	}
}

func TestMayInquireFollowsTheStop(t *testing.T) {
	limited := Request{Delegation: &Delegation{TokenLimit: 1}}
	used := []Attempt{{Role: RoleDevelop, Status: AttemptOK, Usage: &Usage{Input: 2}}}
	if MayInquire(Settings{}, Request{Status: Declined}, nil) != "" || MayInquire(Settings{Paused: true}, Request{}, nil) == "" || MayInquire(Settings{}, Request{Paused: true}, nil) == "" || MayInquire(Settings{}, limited, used) == "" {
		t.Error("調査を始める条件")
	}
}

// SV が書き写した名前の空白・全角と半角・大文字と小文字が違っても除く。似ただけの語は壊さず、見つからないものは黙って済ませない。
func TestNamesAreHiddenDespiteTheirSpelling(t *testing.T) {
	for _, c := range []struct{ text, found, want string }{
		{"担当は山本 太郎と決めた", "山本太郎", "担当は" + masked + "と決めた"},
		{"担当は山本太郎と決めた", "山本　太郎", "担当は" + masked + "と決めた"},
		{"山本太郎と山本 太郎", "山本太郎", masked + "と" + masked},
		{"ＴＡＮＡＫＡ＿Ｔ が決めた", "tanaka_t", masked + " が決めた"},
		{"Taro  Yamamoto が決めた", "taro yamamoto", masked + " が決めた"},
		{"見る a later 版", "al", "見る a later 版"},
	} {
		if got, _ := Hide(c.text, []string{c.found}); got != c.want {
			t.Errorf("%q から %q = %q", c.text, c.found, got)
		}
	}
	d := Draft{Title: "決定", Body: "山本 太郎と Sato が決めた", Reason: "案内と合わせる"}
	if got := d.Unfound([]string{"山本太郎", "山本", "ＳＡＴＯ", " ", "個人情報", "山元太郎"}); !slices.Equal(got, []string{"山元太郎"}) {
		t.Errorf("見つからない文字 = %q", got)
	}
	if got := d.Unhidable([]string{"山本太郎", "山本", "ＳＡＴＯ"}); len(got) != 0 {
		t.Errorf("除けない文字 = %q", got)
	}
}

// 題名を短くする切れ目が氏名にかかっても、題名に氏名の一部を残さない。
func TestShortenedTitleKeepsNoName(t *testing.T) {
	for lead := 40; lead <= 60; lead++ {
		for name, found := range map[string][]string{"山本太郎さん": nil, "山本太郎": {"山本太郎"}, "taro@example.com": nil} {
			line := strings.Repeat("あ", lead) + name + strings.Repeat("い", 60)
			d := ReadDraft(OrderDocument, line+"\n理由: 案内と合わせる")
			got, n := d.RedactDraft(found)
			if n == 0 || strings.ContainsAny(got.KnowledgeText("2026-01-02", "E-1"), "山本太郎") || strings.Contains(got.Title, "taro") || !strings.HasSuffix(got.Title, "…") || utf8.RuneCountInString(got.Title) > maxTitle {
				t.Errorf("%d %s: %q", lead, name, got.Title)
			}
			if again, _ := got.RedactDraft(found); again.Title != got.Title {
				t.Errorf("除き直すと題名が変わる: %q → %q", got.Title, again.Title)
			}
		}
	}
	keep := ReadDraft(OrderDocument, strings.Repeat("あ", 120)+"\n理由: 案内と合わせる")
	if got, n := keep.RedactDraft(nil); n != 0 || got.Title != keep.Title {
		t.Errorf("除くものの無い題名 = %q", got.Title)
	}
}

// 敬称との間にどの空白があっても、名前を除く。番号の区切りの全角空白も同じ。
func TestRedactAcceptsWideSpaces(t *testing.T) {
	for _, gap := range []string{"", " ", "　", "　　", " 　", "\u00a0", "\t"} {
		for _, honor := range []string{"さん", "様", "氏", "くん"} {
			if got, n := Redact("山本太郎" + gap + honor + "の案で10件を許可する"); got != masked+"の案で10件を許可する" || n != 1 {
				t.Errorf("%q → %q", gap+honor, got)
			}
		}
	}
	for text, want := range map[string]string{"〒　100-0001 と 090　1234　5678": masked + " と " + masked, "4111　1111　1111　1111": masked} {
		if got, _ := Redact(text); got != want {
			t.Errorf("%q → %q", text, got)
		}
	}
	for _, keep := range []string{"利用者　さんへの案内", "担当者　様", "許可　氏名の欄", "決定　様式は変えない", "2026　12　28"} {
		if got, n := Redact(keep); got != keep || n != 0 {
			t.Errorf("残すはずの文 %q → %q", keep, got)
		}
	}
}

// 全角で書いた番号・メールアドレス・鍵も、半角と同じ規則で除く。前後の文章はそのまま残す。
func TestRedactTreatsWideFormsAsTheSame(t *testing.T) {
	for _, secret := range []string{
		"０９０－１２３４－５６７８", "０９０ー１２３４ー５６７８", "０９０−１２３４‐５６７８", "090－1234-５６７８", "０９０　１２３４　５６７８", "０９０１２３４５６７８", "＋８１－９０－１２３４－５６７８",
		"（０３）１２３４－５６７８", "(03)1234-5678", "０３（１２３４）５６７８",
		"〒１００－０００１", "〒　１００ー０００１", "〒１０００００１",
		"４１１１－１１１１－１１１１－１１１１", "４１１１　１１１１　１１１１　１１１１", "４１１１１１１１１１１１１１１１",
		"ｔａｒｏ＠ｅｘａｍｐｌｅ．ｃｏｍ", "taro＠example.com", "ｇｈｐ＿ａｂｃｄｅｆｇｈｉｊｋｌｍｎｏｐ０１２３",
	} {
		got, n := Redact("連絡先は" + secret + "、上限は１０件とする")
		if got != "連絡先は"+masked+"、上限は１０件とする" || n != 1 {
			t.Errorf("%q → %q (%d)", secret, got, n)
		}
		if again, n := Redact(got); again != got || n != 0 {
			t.Errorf("除き直すと変わる: %q → %q", got, again)
		}
	}
	if got, _ := Redact("連絡先（０３－１２３４－５６７８）と（ｔａｒｏ＠ｅｘａｍｐｌｅ．ｃｏｍ）"); got != "連絡先"+masked+"と"+masked {
		t.Errorf("括弧の中 → %q", got)
	}
	for _, keep := range []string{"２０２６－１２－２８の１０：３０", "１００－２００件", "１００ー２００件", "データー３ー５", "サーバー（１）ー（２）", "版 １．２．３", "内線０１２－３４５", "Ｅ－２４", "１０時＠会議室", "壊れた\xff文字 １０件"} {
		if got, n := Redact(keep); got != keep || n != 0 {
			t.Errorf("残すはずの文 %q → %q", keep, got)
		}
	}
}

// widen は、英数字と記号を全角にする。
func widen(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '!' && r <= '~' {
			return r + '！' - '!'
		}
		return r
	}, s)
}

// 同じ電話番号は、全角と半角、区切り、国番号、前後にそのまま続く見出しの違いによらず除く。
func TestPhoneNumbersAreRedactedInEveryForm(t *testing.T) {
	for _, number := range []string{
		"090-1234-5678", "090 1234 5678", "09012345678", "090(1234)5678", "03-1234-5678", "0312345678", "(03)1234-5678", "(03) 1234-5678", "0120-123-456", "0800-123-4567",
		"+81-90-1234-5678", "+81 90 1234 5678", "+819012345678", "+81(0)90-1234-5678", "+81 (0)90-1234-5678", "+81-(0)-90-1234-5678", "+81(0) 90 1234 5678", "+81(0)9012345678",
		"+81(0)3-1234-5678", "+81 (0)3 1234 5678", "(+81)90-1234-5678", "(+81)(0)90-1234-5678", "+81(90)1234-5678", "0081-90-1234-5678",
		"090 - 1234 - 5678", "03 - 1234 - 5678", "0120 - 123 - 456", "(03) - 1234 - 5678", "090 -1234 -5678", "090-1234 - 5678", "+81 - 90 - 1234 - 5678", "+81(0)90 - 1234 - 5678", "+81 (0)3 - 1234 - 5678",
		"090.1234.5678", "03.1234.5678", "0120.123.456", "(03)1234.5678", "03.1234-5678", "090 . 1234 . 5678", "+81.90.1234.5678", "+81(0)90.1234.5678", "+81 (0)3.1234.5678",
		"090　-　1234　-　5678", "090 ー 1234 ー 5678", "090 − 1234 − 5678", "090 – 1234 – 5678", "090-12345678", "090\n1234\n5678", "090-1234\n5678", "090-\n1234-5678",
	} {
		for _, around := range [][2]string{{"", ""}, {"TEL", ""}, {"Tel.", ""}, {"TEL:", ""}, {"TEL ", ""}, {"TEL_", ""}, {"携帯TEL", ""}, {"3FTEL", ""}, {"FAX", ""}, {"mobile", ""}, {"", "FAX"}, {"TEL", "ext12"}, {"（", "、担当）"}} {
			for form, text := range map[string]string{
				"半角":     around[0] + "|" + number + "|" + around[1],
				"全角":     widen(around[0]) + "|" + widen(number) + "|" + widen(around[1]),
				"見出しが全角": widen(around[0]) + "|" + number + "|" + widen(around[1]),
				"番号が全角":  around[0] + "|" + widen(number) + "|" + around[1],
			} {
				part := strings.Split(text, "|")
				in, want := "連絡先は"+strings.Join(part, "")+"、上限は10件", "連絡先は"+part[0]+masked+part[2]+"、上限は10件"
				got, n := Redact(in)
				if got != want || n != 1 {
					t.Errorf("%s %q → %q (%d)", form, in, got, n)
				}
				if again, n := Redact(got); again != got || n != 0 {
					t.Errorf("除き直すと変わる: %q → %q", got, again)
				}
			}
		}
	}
	for text, want := range map[string]string{
		"TEL03-1234-5678FAX03-1234-5679": "TEL" + masked + "FAX" + masked,
		"TEL0312345678/FAX0312345679":    "TEL" + masked + "/FAX" + masked,
		"営業T03-1234-5678":                "営業T" + masked,
		"docomo09012345678":              "docomo" + masked,
	} {
		for _, in := range []string{text, widen(text)} {
			got, _ := Redact(in)
			if in != text {
				want = strings.ReplaceAll(widen(strings.ReplaceAll(want, masked, "\n")), "\n", masked)
			}
			if got != want {
				t.Errorf("%q → %q", in, got)
			}
		}
	}
}

// 日付、件数、英数字の識別番号と、桁の合わない数字は、見出しに続いていても消さない。
func TestNumbersThatAreNotPhonesAreKept(t *testing.T) {
	for _, keep := range []string{
		"2026-12-28", "TEL2026-12-28", "20261228", "v01-02-2026", "2026-12-28 10:30", "2026/12/28 09:00-10:00", "100-200件", "1000件", "上限0件", "TEL0120", "内線TEL012-345",
		"E-24", "SKU0123456789", "ID0202612281030", "ABC-0012", "PO0012-3456-7890", "a0123456789b", "0123456789abcdef", "d6086a84285bb83fd5dfbe45e593fe50e8e032f3", "3e695190b5", "550e8400-e29b-41d4-a716-4466554400ab", "12ab03-1234-5678",
		"10901234567", "TEL1090-1234-5678", "090-1234-56789", "+81(0)3-12", "2026.12.28", "2026 - 12 - 28", "01.02.2026", "2026.12.28 10.30", "100 - 200件", "0 - 100件", "0100 - 0200 - 0300", "0100 - 200000件", "05 - 1000 - 2000件", "05.1000.2000",
		"版 0.12.3456", "v1.03.1234.5678", "03.1234.5678.9", "010.020.030.040", "192.168.001.010", "03.12345678", "第 3.1 節", "TEL2026.12.28", "(0)", "+81", "10(0)件",
	} {
		for _, text := range []string{keep, widen(keep)} {
			if got, n := Redact("対象は" + text + "とする"); got != "対象は"+text+"とする" || n != 0 {
				t.Errorf("残すはずの %q → %q", text, got)
			}
		}
	}
}

// 隣にある別の数字とつなげずに、電話番号の全体だけを除く。
func TestPhoneNumbersNextToOtherNumbers(t *testing.T) {
	others := []string{"001", "0012", "060-0001", "015-0001", "064-0801", "0600001", "2026-12-28", "2026.12.28", "10:30", "10", "1234567", "0"}
	for _, number := range []string{"090-1234-5678", "09012345678", "03-1234-5678", "0312345678", "(03)1234-5678", "0123-45-6789", "0120-123-456", "+81(0)90-1234-5678", "090 - 1234 - 5678", "03.1234.5678"} {
		for _, other := range others {
			for _, gap := range []string{" ", "　", "\n", "\n\n", "、", "/", " / ", "番 "} {
				for in, want := range map[string]string{
					"受付" + other + gap + number + "で統一": "受付" + other + gap + masked + "で統一",
					"受付" + number + gap + other + "で統一": "受付" + masked + gap + other + "で統一",
				} {
					for _, wide := range []bool{false, true} {
						if wide {
							in, want = widen(in), strings.ReplaceAll(widen(strings.ReplaceAll(want, masked, "\r")), "\r", masked)
						}
						if got, n := Redact(in); got != want || n != 1 {
							t.Errorf("%q → %q (%d)", in, got, n)
						}
					}
				}
			}
		}
		for _, next := range []string{"090-8765-4321", "03-8765-4321", "0120-765-432"} {
			for _, gap := range []string{" ", "\n", "、", "/"} {
				if got, n := Redact("窓口は" + number + gap + next + "とする"); got != "窓口は"+masked+gap+masked+"とする" || n != 2 {
					t.Errorf("%q と %q → %q (%d)", number, next, got, n)
				}
			}
		}
	}
	for in, want := range map[string]string{
		"受付001\n1234567件":                "受付001\n1234567件",
		"060-0001 100件":                  "060-0001 100件",
		"015-0001 100件":                  "015-0001 100件",
		"+81(0)90-1234-567":              masked, // 桁の数が合わなくても、国番号があれば除く
		"090-1234-567":                   masked,
		"0909 -1234-5678":                masked,
		"0901-2345-6789-0":               masked, // 続きの組を残さない
		"〒060-0001 011-123-4567":         masked + " " + masked,
		"TEL 03-1234-5678 FAX 1234-5679": "TEL " + masked + " FAX 1234-5679",
		"015 0001 090 1234 5678":         "015 0001 " + masked,
		"0901 090 1234 5678":             masked, // どこまでが受付番号か決められないので、両方を除く
	} {
		if got, _ := Redact(in); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
}

// 鍵とカード番号は、中の数字が電話番号や長い数字の形でも、全体を除く。
func TestSecretsContainingNumbersAreRedactedWhole(t *testing.T) {
	// 電話番号やカード番号に似た数字列を含む架空の認証情報を組み立てる。
	fakeSlackToken := func(prefix string, team, id int64, suffix string) string {
		return fmt.Sprintf("%s-%012d-%d-%s", prefix, team, id, suffix)
	}
	for _, secret := range []string{
		"ghp_abc09012345678abcdefghijklmnopqrstuv", "ghp_09012345678abcdefghijklmnopqrstuv", "sk-proj-03-1234-5678-abcdefghijkl", "github_pat_11ABC090-1234-5678_abcdefgh", "AKIA0901234567812345",
		fakeSlackToken("xoxb", 123_456_789_012, 123_456_789_012, "abcdefghijklmnop"),
		fakeSlackToken("xoxb", 1_234_567_890_123, 1_234_567_890_123, "AbCdEfGh"),
		fakeSlackToken("xoxp", 90_123_456_789, 4_111_111_111_111_111, "abcdef"),
		"4111 0111 1111 1111", "4111-0901-2345-6789", "0120 1234 5678 9012",
	} {
		for _, x := range []string{secret, widen(secret)} {
			got, n := Redact("鍵は " + x + " とする")
			if got != "鍵は "+masked+" とする" || n != 1 {
				t.Errorf("%q → %q (%d)", x, got, n)
			}
		}
	}
}

// 電話番号とカード番号が並んでも、片方の一部を取り込まずに、両方の全体を除く。隣の受付番号や郵便番号は残す。
func TestCardNumbersNextToPhoneNumbers(t *testing.T) {
	const m = masked
	phones := []string{"03-1234-5678", "090-1234-5678", "09012345678", "03 1234 5678", "090 1234 5678", "(03)1234-5678", "+81(0)90-1234-5678", "0123-45-6789", "0120-123-456", "090 - 1234 - 5678", "03.1234.5678"}
	cards := []string{"4111 1111 1111 1111", "4111-1111-1111-1111", "4111111111111111", "4111 0111 1111 1111", "4111-0901-2345-6789", "0120 1234 5678 9012", "4111　1111　1111　1111"}
	same := func(in, want string) {
		t.Helper()
		for _, wide := range []bool{false, true} {
			if wide {
				in, want = widen(in), strings.ReplaceAll(widen(strings.ReplaceAll(want, m, "\r")), "\r", m)
			}
			got, n := Redact(in)
			if got != want || n != strings.Count(want, m) {
				t.Errorf("%q → %q 期待 %q (%d)", in, got, want, n)
			}
			if again, n := Redact(got); again != got || n != 0 {
				t.Errorf("除き直すと変わる: %q → %q", got, again)
			}
		}
	}
	for _, card := range cards {
		for _, gap := range []string{" ", "　", "\n", "、", " / ", " カード "} {
			for _, phone := range phones {
				same("窓口はTEL"+phone+gap+card+"とする", "窓口はTEL"+m+gap+m+"とする")
				same("窓口は"+card+gap+phone+"とする", "窓口は"+m+gap+m+"とする")
				same("窓口は"+phone+gap+card+gap+phone+"とする", "窓口は"+m+gap+m+gap+m+"とする")
			}
			for _, other := range []string{"001", "060-0001", "2026-12-28", "10:30", "10", "1234567"} {
				same("受付"+other+gap+card+"で統一", "受付"+other+gap+m+"で統一")
				same("受付"+card+gap+other+"で統一", "受付"+m+gap+other+"で統一")
			}
			same("鍵は"+card+gap+card+"とする", "鍵は"+m+gap+m+"とする")
		}
	}
	for in, want := range map[string]string{
		"受付0012 4111-1111-1111-1111":                                                          "受付0012 " + m,
		"受付0012\n4111 1111 1111 1111":                                                         "受付" + m, // 「4111\n1111 1111 1111 2026」と見分けられないので、両方を除く
		"受付0012\n4111-1111-1111-1111":                                                         "受付" + m,
		"カードは 4111\n1111 1111 1111 2026年まで有効":                                                 "カードは " + m + " 2026年まで有効",
		"カードは 4111\n1111 1111 1111 2026 年まで有効":                                                "カードは " + m + " 2026 年まで有効",
		"カードは 4111\n1111-1111-1111 2026年まで有効":                                                 "カードは " + m + " 2026年まで有効",
		"カードは 4111 1111\n1111 1111 2026/12/28まで":                                              "カードは " + m + " 2026/12/28まで",
		"カードは 4111\n1111 1111 1111 2026 件":                                                    "カードは " + m + " 件",
		"カードは 4111 1111 1111 1111\n2026年から":                                                   "カードは " + m + "\n2026年から",
		"カードは 4111 1111 1111 1111\n2026-12-28から":                                              "カードは " + m + "\n2026-12-28から",
		"受付090 4111 1111\n1111 1111を廃止":                                                       "受付" + m + "を廃止",
		"受付090 4111-1111\n1111-1111を廃止":                                                       "受付" + m + "を廃止",
		"受付090 4111\n1111 1111 1111を廃止":                                                       "受付" + m + "を廃止",
		"受付001 4111 1111\n1111 1111を廃止":                                                       "受付001 " + m + "を廃止",
		"受付(03) 4111 1111\n1111 1111を廃止":                                                      "受付" + m + "を廃止",
		"03-1234-5678\n1000 2000件":                                                            m + "\n1000 2000件",
		"(03) 1234-5678\n1000 2000件":                                                          m + "\n1000 2000件",
		"03-1234-5678\n4111 1111\n1111 1111":                                                  m + "\n" + m,
		"受付090 4111-1111-1111-1111":                                                           "受付090 " + m,
		"受付090\n4111 1111 1111 1111":                                                          "受付090\n" + m,
		"受付0012 4111 1111 1111 1111":                                                          "受付" + m, // どこからがカード番号か決められないので、両方を除く
		"受付090 4111 1111 1111 1111":                                                           "受付" + m,
		"4111 1111 1111 1111 2026":                                                            m,
		"4111 1111 1111 0901 234 5678":                                                        m,
		"03-1234-5678 1000 2000件":                                                             m + " 1000 2000件",
		"03 1234 5678\n1000 2000件":                                                            m + "件", // 「090 4111 1111\n1111 1111」と見分けられない
		"03-1234-5678-4111-1111-1111-1111":                                                    m + "-" + m,
		"4111 1111 1111 1111 4222 2222 2222 2222-0":                                           m + " " + m + "-0",
		"4111-1111-1111-1111 4222 2222 2222 2222 2026 2027":                                   m,
		"4222 0222 2222 2222 4111-1111-1111-1111 4111 1111 1111 1111":                         m + " " + m + " " + m,
		"受付1234 4111 1111 1111 1111-001":                                                      "受付" + m + "-001",
		"015-0001 4111 1111 1111 1111 4222 2222 2222 2222 2026-12-28":                         "015-0001 " + m + " " + m + " 2026-12-28",
		"4111 1111 1111 1111-2026":                                                            m + "-2026",
		"2026-4111 1111 1111 1111":                                                            "2026-" + m,
		"4111-1111-1111-1111-4222 2222 2222 2222":                                             m + "-" + m,
		"4111 1111 1111 1111-2026-1234-5678":                                                  m,
		"2026 4111 1111 1111 1111-03-1234-5678":                                               m + "-" + m,
		"4111 1111 1111 1111 0901-23-4567":                                                    m + " " + m,
		"1-4111 1111 1111 1111 2026":                                                          "1-" + m,
		"受付(03) 4111 1111 1111 1111":                                                          "受付" + m,
		"受付012345- 4111 1111 1111 1111":                                                       "受付" + m,
		"受付012345 4111 1111 1111 1111":                                                        "受付" + m,
		"受付012345 4111-1111-1111-1111":                                                        "受付012345 " + m,
		"(03) 1234-5678 4111 1111 1111 1111":                                                  m + " " + m,
		"2026 1228 1030件":                                                                     "2026 1228 1030件",
		"〒060-0001 03-1234-5678 4111 1111 1111 1111 ghp_abc09012345678abcdefghijklmnopqrstuv": m + " " + m + " " + m + " " + m,
	} {
		same(in, want)
	}
}

// カードの種別や見出しにそのまま続く番号も除く。ほかの英字に続く番号は、識別番号として残す。
func TestCardNumbersAfterALabel(t *testing.T) {
	for _, label := range []string{"VISA", "Visa", "MasterCard", "Master", "JCB", "AMEX", "Diners", "DinersClub", "Discover", "UnionPay", "card", "CardNo", "card_no_", "CARD_"} {
		for _, card := range []string{"4111-1111-1111-1111", "4111 1111 1111 1111", "4111111111111111", "4111 1111\n1111 1111", "4111-0901-2345-6789"} {
			for _, in := range []string{label + card, widen(label + card), widen(label) + card, label + widen(card)} {
				for _, tail := range []string{"を失効させる", " 2026年まで", "\n10件", "TEL03-1234-5678"} {
					want := in[:strings.IndexAny(in, "4４")]
					if at := strings.IndexRune(in, '４'); at >= 0 {
						want = in[:at]
					}
					got, _ := Redact("決済は" + in + tail)
					if want = "決済は" + want + masked + strings.ReplaceAll(tail, "03-1234-5678", masked); got != want {
						t.Errorf("%q → %q 期待 %q", in+tail, got, want)
					}
				}
			}
		}
	}
	for _, keep := range []string{"SKU4111-1111-1111-1111", "PO4111 1111 1111 1111", "ID4111111111111111", "SKU_4111-1111-1111-1111", "a4111111111111111", "VISA2026-12-28", "card2026 1228 1030", "Visa4111-1111", "VISA41111111111111111111"} {
		for _, in := range []string{keep, widen(keep)} {
			if got, n := Redact("対象は" + in + "とする"); got != "対象は"+in+"とする" || n != 0 {
				t.Errorf("残すはずの %q → %q", in, got)
			}
		}
	}
}

// 数字がどう並んでも、範囲は前から順に並び、重ならない。ほかの数字にくっついていないカード番号は、一部も残さない。
func TestNumbersNeverOverlap(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	piece := []string{"0", "1", " ", " ", " ", "-", "-", "\n", "4777 7777 7777 7777", "4777-7777-7777-7777", "4777 7777\n7777 7777", "4777\n7777 7777 7777", "4777-7777-7777\n7777", "VISA4777-7777-7777-7777", "2026", "2026年", "0012", "03-1234-5678", "090 1234 5678", "090", "0901 234 5678", "0123-45-6789", "　", "番"}
	glued := regexp.MustCompile(`\d4777|7777[\dV]`)
	for range 100_000 {
		var b strings.Builder
		for range 2 + r.Intn(7) {
			b.WriteString(piece[r.Intn(len(piece))])
		}
		s, end := b.String(), 0
		for _, m := range numbers(s) {
			if m[0] < end || m[1] <= m[0] || m[1] > len(s) {
				t.Fatalf("%q の範囲 = %v", s, numbers(s))
			}
			end = m[1]
		}
		if got, _ := Redact(s); strings.Contains(got, "7777") && !glued.MatchString(s) {
			t.Fatalf("%q → %q", s, got)
		}
	}
}

// 1 行目の終わりで分かれた番号と氏名は、1 行目から作った題名にも残さない。除くものが無ければ、題名は変えない。
func TestTitleDoesNotKeepHalfOfANumber(t *testing.T) {
	for _, agreed := range []string{"合意: ", "記録の窓口\n合意: ", ""} {
		for _, number := range []string{"090-1234\n5678", "090\n1234-5678", "090-\n1234-5678", "03-1234\n5678", "０９０－１２３４\n５６７８", "+81(0)90-1234\n5678"} {
			d, n := ReadDraft(OrderDocument, agreed+"連絡先はTEL"+number+"とする\n理由: 窓口を一本化する").RedactDraft(nil)
			if text := d.Title + d.Body; n == 0 || strings.ContainsAny(text, "0123456789０１２３４５６７８９") || !strings.Contains(text, "連絡先はTEL"+masked) || !strings.HasSuffix(d.Body, masked+"とする") {
				t.Errorf("%q → 題名 %q 本文 %q", agreed+number, d.Title, d.Body)
			}
			if again, n := d.RedactDraft(nil); n != 0 || !again.Same(d) {
				t.Errorf("除き直すと変わる: %+v → %+v", d, again)
			}
		}
	}
	d, _ := ReadDraft(OrderDocument, "合意: 担当は佐々木\n次郎に決めた\n理由: 窓口を一本化する").RedactDraft([]string{"佐々木次郎"})
	if d.Title != "担当は"+masked+"に決めた" {
		t.Errorf("行で分かれた氏名 → 題名 %q", d.Title)
	}
	// カード番号も、題名と本文のどちらにも残さない。
	for _, agreed := range []string{"合意: ", "記録の窓口\n合意: ", ""} {
		for _, number := range []string{"4111 1111\n1111 1111", "4111\n1111 1111 1111", "4111-1111-1111\n1111", "4111\n1111\n1111\n1111", "４１１１　１１１１\n１１１１　１１１１", "VISA4111-1111\n1111-1111"} {
			d, n := ReadDraft(OrderDocument, agreed+"カードは "+number+" を失効させる\n理由: 番号を変更するため").RedactDraft(nil)
			if text := d.Title + d.Body; n == 0 || strings.ContainsAny(text, "14１４") || !strings.HasSuffix(d.Body, masked+" を失効させる") || !strings.HasPrefix(d.Title+d.Body, "カードは ") && agreed != "記録の窓口\n合意: " {
				t.Errorf("%q → 題名 %q 本文 %q", agreed+number, d.Title, d.Body)
			}
			if again, n := d.RedactDraft(nil); n != 0 || !again.Same(d) {
				t.Errorf("除き直すと変わる: %+v → %+v", d, again)
			}
		}
	}
	for _, keep := range []Draft{
		{Kind: OrderDocument, Title: "2026 1228", Body: "1030 件まで許可する", Reason: "理由"},
		{Kind: OrderDocument, Title: "上限は 10", Body: "20 件まで許可する", Reason: "理由"},
		{Kind: OrderDocument, Title: "受付 001", Body: "1234567 件まで許可する", Reason: "理由"},
		{Kind: OrderDocument, Title: "窓口の決定", Body: "窓口の決定\n10 件まで", Reason: "理由"},
	} {
		if got, n := keep.RedactDraft(nil); n != 0 || !got.Same(keep) {
			t.Errorf("%+v → %+v", keep, got)
		}
	}
	d, _ = (Draft{Kind: OrderDocument, Title: "窓口 001", Body: "090-1234-5678 とする", Reason: "理由"}).RedactDraft(nil)
	if d.Title != "窓口 001" || d.Body != masked+" とする" {
		t.Errorf("題名の番号と本文の電話番号 → %q %q", d.Title, d.Body)
	}
}

// 依頼と結果だけの会話も、両方が入っていれば写しとして断る。結果だけ、結果の一部、失敗した依頼の頼み直しは受ける。
func TestCopiedFindsAnInquiryAndItsResult(t *testing.T) {
	const ask, answer = "境界値の扱いを調べる", "10 件ちょうどは拒否されています。\n案内の表記とは合っていません。"
	said := []Message{
		{ID: "M-1", Role: "user", Text: ask, Order: &Order{}},
		{ID: "M-2", Role: "ai", Text: answer, Report: &Report{Order: "M-1"}},
		{ID: "M-3", Role: "user", Text: "10 件は許可する\n理由: 案内と合わせる", Order: &Order{}},
		{ID: "M-4", Role: "ai", Text: "文書化「10 件は許可する」を終えられませんでした。", Report: &Report{Order: "M-3"}},
		{ID: "M-5", Role: "user", Text: "決定", Order: &Order{}},
		{ID: "M-6", Role: "ai", Text: "済み", Report: &Report{Order: "M-5"}},
	}
	for name, c := range map[string]struct {
		d    Draft
		want bool
	}{
		"全文":          {Draft{Title: "記録", Body: ask + "\n" + answer, Reason: "残すため"}, true},
		"話者を付けて貼った全文": {Draft{Title: "記録", Body: "あなた\n" + ask + "\n\nFlywheel\n" + strings.ReplaceAll(answer, "\n", "　\n\n"), Reason: "残すため"}, true},
		"合意と理由に分けた全文": {Draft{Title: "記録", Body: ask, Reason: answer}, true},
		"結果だけ":        {Draft{Title: "境界値の決定", Body: answer, Reason: "調査で分かったため"}, false},
		"依頼と結果の一部":    {Draft{Title: ask, Body: "10 件ちょうどは拒否されています。", Reason: "調査で分かったため"}, false},
		"別の依頼と結果":     {Draft{Title: "記録", Body: "決定\n" + answer, Reason: "残すため"}, false},
		"失敗した依頼の頼み直し": {Draft{Title: "10 件は許可する", Body: "10 件は許可する", Reason: "案内と合わせる"}, false},
		"短い言葉が偶然含まれる": {Draft{Title: "上限の決定", Body: "確認済みの上限は 100 件とし、超えた分は次の日に回す", Reason: "処理の時間に収めるため"}, false},
	} {
		if got := c.d.Copied(said); got != c.want {
			t.Errorf("%s: 写し = %v", name, got)
		}
	}
}
