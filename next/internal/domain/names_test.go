package domain

import (
	"strings"
	"testing"
)

var honors = []string{"さん", "さま", "様", "氏", "くん"}

// 一般の言葉と同じ文字で終わる氏名も、敬称が付いていれば除く。
func TestNamesEndingLikeCommonWordsAreRedacted(t *testing.T) {
	for _, name := range []string{"山本健一", "健一", "本多", "波多", "阿部", "服部", "渡部", "長谷部", "土屋", "守屋", "古屋", "緒方", "土方", "小方", "石神", "陸奥", "国有", "信長", "土師", "大別", "佐々木", "長谷川", "田中"} {
		for _, honor := range honors {
			for _, gap := range []string{"", " ", "　"} {
				if got, n := Redact("この件は、" + name + gap + honor + "の案で決めた"); got != "この件は、"+masked+"の案で決めた" || n != 1 {
					t.Errorf("%s%s%s → %q", name, gap, honor, got)
				}
			}
		}
	}
	for text, want := range map[string]string{"王さんの案": masked + "の案", "林氏の案": masked + "の案", "何さんの案": masked + "の案"} {
		if got, _ := Redact(text); got != want {
			t.Errorf("%s → %q", text, got)
		}
	}
}

// 空白 1 つで区切った姓も、名と一緒に除く。見出しや数の言葉は残す。
func TestFamilyNameBeforeTheGapIsRedacted(t *testing.T) {
	for _, gap := range []string{" ", "　"} {
		for text, want := range map[string]string{
			"山本_太郎さんの案":          masked + "の案",
			"山本_太郎_さんの案":         masked + "の案",
			"担当は山本_健一様":          "担当は" + masked,
			"林_太郎氏と佐々木_次郎氏":      masked + "と" + masked,
			"長谷川_花子さん、阿部_一郎さん":   masked + "、" + masked,
			"スミス_ジョンさんの案":        masked + "の案",
			"鈴木_イチローさんの案":        masked + "の案",
			"担当山本_太郎さん":          "担当" + masked,
			"営業担当者山本_太郎さん":       "営業担当者" + masked,
			"山本さん_佐藤さん":          masked + gap + masked,
			"田中様_山本_太郎様":         masked + gap + masked,
			"担当_山本さん":            "担当" + gap + masked,
			"決定理由_山本さんの案":        "決定理由" + gap + masked + "の案",
			"営業部_山本さん":           "営業部" + gap + masked,
			"確認済_山本さん":           "確認済" + gap + masked,
			"変更前_山本さん":           "変更前" + gap + masked,
			"部長_山本さん":            "部長" + gap + masked,
			"利用者_山本さん":           "利用者" + gap + masked,
			"10件_山本さん":           "10件" + gap + masked,
			"12月28日_山本さん":        "12月28日" + gap + masked,
			"再発防止対策会議_山本さん":      "再発防止対策会議" + gap + masked,
			"レビュー_山本さん":          "レビュー" + gap + masked,
			"プロジェクトメンバー_スミスさん":   "プロジェクトメンバー" + gap + masked,
			"決めた_山本さん":           "決めた" + gap + masked,
			"山本_利用者さん":           "山本" + gap + "利用者さん",
			"許可する。\n山本さんと\n太郎さん": "許可する。\n" + masked + "と\n" + masked,
		} {
			got, _ := Redact(strings.ReplaceAll(text, "_", gap))
			if got != want {
				t.Errorf("%q（区切り %q）→ %q 期待 %q", text, gap, got, want)
			}
			if again, n := Redact(got); again != got || n != 0 {
				t.Errorf("除き直すと変わる: %q → %q", got, again)
			}
		}
	}
	// 行をまたいだ言葉は、姓とみなさない。
	if got, _ := Redact("山本\n太郎さん"); got != "山本\n"+masked {
		t.Errorf("行をまたいだ言葉 → %q", got)
	}
}

// 役割と一般の言葉は消さない。
func TestCommonWordsWithHonorificsAreKept(t *testing.T) {
	for _, keep := range []string{
		"利用者さん", "担当者様", "お客様", "お客さん", "皆さん", "皆様", "関係者皆様", "会員様", "取引先様", "御社様", "株主様", "職員さん",
		"営業部さん", "開発部様", "本部さん", "部長さん", "社長様", "店長さん", "支店長様", "委員長さん", "先方さん", "先方様", "相手方様", "親方さん",
		"本屋さん", "花屋さん", "問屋さん", "パン屋さん", "看護師さん", "医師様", "奥さん", "奥様", "神様", "王様",
		"仕様", "画面仕様", "多様", "多種多様", "同様", "前回同様", "一様", "異様", "模様", "有様", "両様", "各様", "別様", "無様", "何様", "様々", "多様式", "同氏", "両氏", "摂氏 20 度", "彼氏", "氏名", "担当 氏名", "許可　氏名の欄",
		"ユーザーさん", "チームメンバーさん",
	} {
		if got, n := Redact("この件は、" + keep + "に合わせる"); got != "この件は、"+keep+"に合わせる" || n != 0 {
			t.Errorf("残すはずの %q → %q", keep, got)
		}
	}
}

// 「氏名」「様式」のような言葉と、敬称の後に別の言葉（名義、相談）が続く氏名を見分ける。
func TestHonorificsFollowedByAnotherWord(t *testing.T) {
	for text, want := range map[string]string{
		"山本太郎氏名義で申請する":  masked + "名義で申請する",
		"口座は林氏名義":       "口座は" + masked + "名義",
		"山本　太郎　氏名義の契約":  masked + "名義の契約",
		"山本ハナ氏名義の口座":    masked + "名義の口座",
		"山本氏名誉教授":       masked + "名誉教授",
		"山本氏名古屋支店":      masked + "名古屋支店",
		"山本様相談の件":       masked + "相談の件",
		"山本様子会社の件":      masked + "子会社の件",
		"申請者氏名は山本太郎氏名義": "申請者氏名は" + masked + "名義",
	} {
		if got, n := Redact(text); got != want || n != 1 {
			t.Errorf("%q → %q (%d)", text, got, n)
		}
	}
	for _, keep := range []string{
		"申請者氏名", "申請者氏名義", "登録氏名", "登録氏名の欄", "登録氏名義務", "担当 氏名", "氏名義務", "氏名を書く", "連絡先氏名、住所", "同氏名義", "登録氏名簿",
		"発注様式", "様式典型例", "様子", "様々", "様相", "画面仕様相談", "取引先様相談", "お客様相談室",
	} {
		if got, n := Redact(keep); got != keep || n != 0 {
			t.Errorf("残すはずの %q → %q", keep, got)
		}
	}
}

// カタカナの名にそのまま続く漢字の姓も除く。見出しや数の言葉は残す。
func TestKanjiFamilyNameJoinedToKatakanaIsRedacted(t *testing.T) {
	for text, want := range map[string]string{
		"山本ハナさんの案":        masked + "の案",
		"山本ハナ　さんの案":       masked + "の案",
		"この件は佐々木ハナ様と林マリ氏": "この件は" + masked + "と" + masked,
		"山本マリ子さんの案":       masked + "の案",
		"山本・ハナさんの案":       masked + "の案",
		"山本ｼﾞｭﾘｰさんの案":     masked + "の案",
		"担当山本ハナさん":        "担当" + masked,
		"担当 山本ハナさん":       "担当 " + masked,
		"部長山本ハナさん":        masked,
		"山本さん佐藤ハナさん":      masked + masked,
		// 姓ではない言葉は残す。カタカナの部分は、氏名でないと決められないので除く。
		"担当レビューさん":  "担当" + masked,
		"設備レビューさん":  "設備" + masked,
		"担当ハナさん":    "担当" + masked,
		"営業部ハナさん":   "営業部" + masked,
		"部長ハナさん":    "部長" + masked,
		"利用者ハナさん":   "利用者" + masked,
		"旧ハナさん":     "旧" + masked,
		"3年ハナさん":    "3年" + masked,
		"レビュー山本さん":  "レビュー" + masked,
		"決めたハナさんの案": "決めた" + masked + "の案",
	} {
		got, _ := Redact(text)
		if got != want {
			t.Errorf("%q → %q 期待 %q", text, got, want)
		}
		if again, n := Redact(got); again != got || n != 0 {
			t.Errorf("除き直すと変わる: %q → %q", got, again)
		}
	}
	for _, keep := range []string{"外部スタッフさん", "担当マネージャーさん", "開発チームさん", "山本ハナの案", "画面デザイン仕様"} {
		if got, n := Redact(keep); got != keep || n != 0 {
			t.Errorf("残すはずの %q → %q", keep, got)
		}
	}
}
