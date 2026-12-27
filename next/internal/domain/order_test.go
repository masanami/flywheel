package domain

import (
	"strings"
	"testing"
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
	if n := d.Copied(said); n != 2 {
		t.Errorf("写し %d", n)
	}
	d.Reason = "三つ目の発言はこの文です"
	if n := d.Copied(said); n <= MaxCopied {
		t.Errorf("会話の写し %d", n)
	}
	said[2].Text = "三つ目は me@example.com の発言です"
	if d, _ = (Draft{Body: d.Body, Reason: said[2].Text}).RedactDraft(nil); d.Copied(said) <= MaxCopied {
		t.Errorf("個人情報を除いた写し = %+v", d)
	}
}

func TestMayInquireFollowsTheStop(t *testing.T) {
	limited := Request{Delegation: &Delegation{TokenLimit: 1}}
	used := []Attempt{{Role: RoleDevelop, Status: AttemptOK, Usage: &Usage{Input: 2}}}
	if MayInquire(Settings{}, Request{Status: Declined}, nil) != "" || MayInquire(Settings{Paused: true}, Request{}, nil) == "" || MayInquire(Settings{}, Request{Paused: true}, nil) == "" || MayInquire(Settings{}, limited, used) == "" {
		t.Error("調査を始める条件")
	}
}
