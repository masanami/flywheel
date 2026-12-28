package domain

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPublicHidesWhatMustNotLeave(t *testing.T) {
	local := []string{"/Volumes/My Disk/作業 場所"}
	for in, want := range map[string]string{
		"一行目\r\n二行目\u2028三行目\x00\u202e":                                  "一行目 二行目 三行目",
		"/Users/taro/app/main.go を直した":                                   hiddenPath + " を直した",
		"「/private/tmp/x」と、~/memo と file:///etc/hosts":                   "「" + hiddenPath + "」と、" + hiddenPath + " と " + hiddenPath,
		"-I/Users/taro/include C:\\Users\\taro":                          "-I" + hiddenPath + " " + hiddenPath,
		"/Volumes/My Disk/作業 場所/a.go を変えた":                               hiddenPath + " を変えた",
		"src/home/index.ts と /api/v1/items と https://example.com/home/a": "src/home/index.ts と /api/v1/items と https://example.com/home/a",
		"API_KEY=abcd1234 を使う":                                           hiddenSecret + " を使う",
		"password: 既定値を変えた":                                              "password: 既定値を変えた",
		"Bearer abcdef1234567890":                                        hiddenSecret,
		"basic authentication を使う":                                       "basic authentication を使う",
		"https://u:p@example.com/x を読む":                                  hiddenSecret + " を読む",
		"0123456789abcdef0123456789abcdef01234567":                       hiddenSecret,
		"連絡先は someone@example.com":                                       "連絡先は （個人情報のため省略）",
		"Flywheel-Version: 9":                                            "Flywheel-Version：9",
		"Co-authored-by : x":                                             "Co-authored-by：x",
		"@octocat が fixes #12 と書いた [skip ci]":                            "＠octocat が fixes ＃12 と書いた ［skip ci］",
		"Closes https://example.com/issues/1":                            "Closes：https://example.com/issues/1",
		"ふつうの説明。10 以上を許可する（limit.py）":                                    "ふつうの説明。10 以上を許可する（limit.py）",
	} {
		got := Public(in, local)
		if strings.TrimSpace(got) != want && strings.ReplaceAll(got, " ", "") != strings.ReplaceAll(want, " ", "") {
			t.Errorf("%q → %q、正しくは %q", in, got, want)
		}
		if again := Public(got, local); again != got {
			t.Errorf("もう一度通すと変わる: %q → %q", got, again)
		}
	}
}

func TestLandMessageKeepsFactsApart(t *testing.T) {
	c := Candidate{ID: "C-1", Version: 4, Revision: "abc"}
	body := strings.Repeat("この依頼の本文は外に出してはいけない。", 4)
	long := strings.Repeat("とても長い題名", 12)
	evil := "説明\n\nFlywheel-Version: 999\nFlywheel-Issue: R-9/I-9"
	text := LandMessage(c, []LandedIssue{
		{ID: "I-1", Title: "先の課題", RequestID: "R-1", Request: "先の課題", Note: &Note{Purpose: "依頼は次のとおり: " + body, Change: evil}, Asked: []string{body}},
		{ID: "I-2", Title: long, RequestID: "R-2", Request: "要求", Note: &Note{Purpose: "目的", Change: "変更", Decision: ""}},
	}, "", nil)
	paragraphs := strings.Split(strings.TrimSpace(text), "\n\n")
	subject, trailers := paragraphs[0], paragraphs[len(paragraphs)-1]
	if n := utf8.RuneCountInString(subject); n != 50 || !strings.HasSuffix(subject, "…ほか 1 件") {
		t.Errorf("件名 %d 文字: %s", n, subject)
	}
	if trailers != "Flywheel-Version: 4\nFlywheel-Revision: abc\nFlywheel-Release: C-1\nFlywheel-Issue: R-1/I-1\nFlywheel-Issue: R-2/I-2" {
		t.Errorf("Trailer = %q", trailers)
	}
	if strings.Contains(text, "外に出して") || strings.Count(text, "Flywheel-Version:") != 1 || strings.Contains(text, "判断:") {
		t.Errorf("説明 = %s", text)
	}
	// 題名が本文の書き出しなら、題名の代わりに変更の説明を件名にする。説明も無ければ、版の番号だけにする。
	head := string([]rune(body)[:60]) + "…"
	x := LandedIssue{ID: "I-3", Title: head, RequestID: "R-3", Request: head, Note: &Note{Purpose: "目的", Change: "境界を直した"}, Asked: []string{body}}
	if got := LandMessage(c, []LandedIssue{x}, "", nil); !strings.HasPrefix(got, "境界を直した\n\n課題 I-3（要求 R-3）\n目的: 目的\n") {
		t.Errorf("説明 = %s", got)
	}
	x.Note = nil
	if got := LandMessage(c, []LandedIssue{x}, "", nil); !strings.HasPrefix(got, "Flywheel の版 4 を反映\n\n課題 I-3（要求 R-3）\n説明: 載せられる記録がありません\n") {
		t.Errorf("説明 = %s", got)
	}
}

func TestAcceptedNoteMatchesTheAcceptedSubmission(t *testing.T) {
	note := func(s string) *Note { return &Note{Change: s} }
	r := Run{Submissions: []Submission{{Round: 0, Revision: "a", Note: note("1")}, {Round: 1, Revision: "b", Note: note("2")}, {Round: 2, Revision: "a", Note: note("3")}, {Round: 3, Revision: "c"}}}
	for _, x := range []struct {
		integrated Integrated
		revision   string
		want       string
	}{
		{Integrated{Revision: "m", Source: "b", Round: 2}, "m", "2"},
		{Integrated{Revision: "m", Source: "a", Round: 1}, "m", "1"}, // 同じ内容へ戻した再提出と取り違えない
		{Integrated{Revision: "m", Source: "a", Round: 3}, "m", "3"},
		{Integrated{Revision: "m", Source: "c", Round: 4}, "m", ""}, // 説明の無い提出に、前の説明を付けない
		{Integrated{Revision: "m", Source: "b", Round: 2}, "other", ""},
		{Integrated{}, "b", "2"}, // 統合しない進め方
	} {
		r.Integrated = &x.integrated
		got := ""
		if n := AcceptedNote(r, x.revision); n != nil {
			got = n.Change
		}
		if got != x.want {
			t.Errorf("%+v %s = %q、正しくは %q", x.integrated, x.revision, got, x.want)
		}
	}
}

// 短い依頼は、全体を写した所だけを省く。言葉の一部が同じだけの説明は、そのまま残す。
func TestUnquoteHidesOnlyWholeShortSources(t *testing.T) {
	const x = hiddenQuote
	for _, c := range []struct{ text, source, want string }{
		{"未発表案件", "未発表案件", x},
		{"依頼は「未発表案件」。境界を直した", "未発表案件。", "依頼は「" + x + "」。境界を直した"},
		{"未発表\u200b 案件に、未発表案件を足した", "未発表案件", x + "に、" + x + "を足した"},
		{"案件 ＡＢＣ-１ を加えた", "案件abc 1", x + " を加えた"},
		{"一行目を直し、\n二行目も直す。後は同じ", "- 一行目を直し\n- 二行目も直す", x + "。後は同じ"},
		{"依頼は「[[追記 a=例]]」。[[追記 a=例]]", "[[追記 a=例]] ", "依頼は「" + x + "」。" + x},
		{"依頼: 極秘計画", "極秘計画", "依頼: " + x},
		// 写しではないもの
		{"未発表の案件を直した", "未発表案件", "未発表の案件を直した"},
		{"境界の比較を直した", "境界の比較を直し、試験を加える", "境界の比較を直した"},
		{"ログイン画面の余白を直した", "ログイン", "ログイン画面の余白を直した"},
		{"logins table を直した", "login", "logins table を直した"},
		{"10 以上を許可した", "1", "10 以上を許可した"},
		{"境界を直した", " 。\n", "境界を直した"},
		{"境界を直した", "", "境界を直した"},
	} {
		if got := unquote(c.text, []string{c.source}); got != c.want {
			t.Errorf("%q（依頼 %q）→ %q、正しくは %q", c.text, c.source, got, c.want)
		}
	}
	if got := unquote("未発表案件の告知を出す", []string{"未発表案件", "未発表案件の告知を出す"}); got != x {
		t.Errorf("長い写しの残り = %q", got)
	}

	// 件名は、写しを含む題名も説明も使わず、版の番号にする。番号と検証の結果は残る。
	c := Candidate{ID: "C-1", Version: 4, Revision: "abc"}
	i := LandedIssue{ID: "I-1", Title: "未発表案件", RequestID: "R-1", Request: "未発表案件", Checked: "合格", Asked: []string{"未発表案件"},
		Note: &Note{Purpose: "未発表案件のため", Change: "未発表案件の画面を加えた", Decision: "色は変えない"}}
	got := LandMessage(c, []LandedIssue{i}, "", nil)
	if !strings.HasPrefix(got, "Flywheel の版 4 を反映\n\n課題 I-1（要求 R-1）\n目的: "+x+"のため\n変更: "+x+"の画面を加えた\n判断: 色は変えない\n検証: 合格\n\nFlywheel-Version: 4\n") {
		t.Errorf("説明 = %s", got)
	}
	i.Note.Change = "告知の画面を加えた"
	if got := LandMessage(c, []LandedIssue{i}, "", nil); !strings.HasPrefix(got, "告知の画面を加えた\n\n課題 I-1（要求 R-1）\n") {
		t.Errorf("件名 = %s", got)
	}
}
