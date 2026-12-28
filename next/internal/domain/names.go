package domain

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 敬称の付いた名前を、一般の言葉（利用者さん、お客様、画面仕様）と見分ける規則。
// どちらか決められないときは除く。除いた後の内容は、登録の前に利用者が確かめるので、除きすぎは気づけるが、残した氏名は気づきにくい。

// kana はカタカナの氏名に使う文字。半角の長音と濁点は \p{Katakana} に入らない。
const kana = `[\p{Katakana}ー・ｰﾞﾟ]`

// 敬称との間の空白（全角を含む。Go の \s には入らない）は、あってもよい。「マリ子」のように、カタカナの後に 1 文字だけ漢字が付く名もある。
var named = regexp.MustCompile(`([\p{Han}々]{1,6}|` + kana + `{2,12}[子美代江]?)(?:\s|[\t\p{Zs}]*)(さん|さま|様|氏|くん|ちゃん)`)

// role は、役割や所属を表す言葉で終わるか。
// 末尾の 1 文字だけで役割と決めるのは、氏名の終わりにほぼ使われない文字だけ。部・長・屋・方・師は氏名（阿部、信長、土屋、緒方、土師）にもあるので、言葉で決める。
var role = regexp.MustCompile(`(?:[者客員社課店係業側先主]|皆|` +
	`^方|(?:先|相手|親|味|貴|両|双|当|他|奥|殿|地|仕入)方|` +
	`^部|(?:営業|開発|人事|総務|経理|法務|技術|企画|広報|製造|管理|業務|財務|情報|品質|購買|販売|事業|監査|調達|物流|運用|保守|設計|研究|教育|編集|本|支|外|内|各|全|幹|一|当|他|同)部|` +
	`^長|[部課社店係会校院所局室班隊団員議市町村区館園場船駅次組座学塾署科]長|` +
	`^屋|(?:^本|花|魚|八百|床|薬|電気|肉|酒|米|服|靴|菓子|豆腐|楽|問|宿|古本|工務|水道|^部|^小)屋|` +
	`^師|[医護講教技剤容理牧漁恩導]師|` +
	`ユーザー|オーナー|メンバー|リーダー|マネージャー|スタッフ|ゲスト|チーム)$`)

// phrase は、敬称と合わさって一般の言葉になる文字。「山本健一さん」の「一」とは違い、全体がその言葉のときだけ残す。
var phrase = map[string]string{
	"様":  "多一異有別無何王神奥同仕模両各",
	"さま": "王神奥",
	"さん": "奥",
	"氏":  "同両各摂華彼某諸",
}

// compound は、前に別の言葉が続いても一般の言葉になるもの（画面仕様、前回同様、多種多様）。氏名の終わりには使われない文字に限る。
var compound = regexp.MustCompile(`(?:[仕同模異両各]|種多)$`)

// 「氏」「様」の後の文字と合わさって別の言葉（氏名、様式、様子、様相）になるか。
// 後の文字が「名義」「子会社」のような別の言葉の始まりなら、敬称とみなす。「氏名義務」は「氏名」の「義務」と読む。
var (
	afterShi     = regexp.MustCompile(`^名(?:義務|[^義誉刺古]|古[^屋]|古?$)`)
	afterSama    = regexp.MustCompile(`^[々式子相]`)
	afterSamaNew = regexp.MustCompile(`^(?:式[場典辞次]|子(?:会社|供|育)|相[談手続当互])`)
)

// isName は、敬称 honor の前の name が氏名か。after は敬称の後の文章。
func isName(name, honor, after string) bool {
	switch {
	case role.MatchString(name), utf8.RuneCountInString(name) == 1 && strings.Contains(phrase[honor], name):
		return false
	case honor == "氏":
		return !afterShi.MatchString(after)
	case honor == "様":
		return !compound.MatchString(name) && (!afterSama.MatchString(after) || afterSamaNew.MatchString(after))
	}
	return true
}

// ---- 名の前の姓 ----

var (
	// 名の前の、続いた漢字かカタカナ。間の空白は 1 つまで。
	beforeName = regexp.MustCompile(`([\p{Han}々]+|` + kana + `+)([\t\p{Zs}]?)$`)
	// 氏名の前に見出しや区切りとして置く言葉。「担当 山本さん」の「担当」を、姓とみなさない。
	label = regexp.MustCompile(`^.*(?:[者客員課店係側]|担当|理由|合意|決定|内容|備考|相手|参加|出席|同席|欠席|承認|確認|依頼|報告|連絡|相談|提案|発案|起案|立案|作成|記録|記入|記載|更新|変更|修正|追加|削除|対応|対象|宛先|窓口|責任|代表|代理|監修|協力|発言|質問|回答|意見|要望|希望|指摘|指示|判断|許可|拒否|了承|了解|同意|賛成|反対|保留|結論|結果|経緯|背景|目的|条件|前提|方針|案内|説明|紹介|訪問|面談|会議|会合|会話|電話|契約|発注|受注|納品|検収|請求|支払|営業|開発|設計|総務|経理|人事|法務|広報|技術|企画|運用|保守|管理|製造|品質|現場|本日|昨日|明日|今日|今回|前回|次回|初回|毎回|今週|来週|先週|毎週|今月|来月|先月|毎月|今年|来年|昨年|午前|午後|以上|以下|以前|以後|以外|以降|当時|当初|現在|最終|最初|最後|最新|一次|二次|新規|既存|重要|至急|緊急|補足|注記|注意|参考|資料|議題|議事|司会|書記|進行|共有|配布|送付|受付|受領|受取|調査|検討|検証|試験|評価|審査|監査|件名|題名|氏名|名前|住所|日時|日付|場所|申込|締切|打合|見積|取引|手続|全体|全部|一部|一覧|部分|通常|原則|例外|関係|関連|共通|個別|画面|機能|仕様|文書|業務|知識|作業|課題|仕事|利用|使用|実施|実装|実行|完了|終了|開始|予定|期限|状況|状態|問題|原因|影響|教授|博士|先生|第[一二三四五六七八九十]+)`)
	// 1 文字だけなら、数え方や位置を表す言葉。
	mark        = "件名人円回案版図表章節例注旧新計等他前後上下中内外左右各全両年月日時分秒点個号番様氏宛付済別要可否元主書録用第的化性共毎"
	katakanaTag = regexp.MustCompile(`(?:レビュー|リリース|テスト|デモ|メモ|コメント|ミーティング|プロジェクト|サーバー|システム|アプリ|データ|ファイル|リスト|タスク|テーマ|ポイント|ルール|サポート|パートナー|リーダー|マネージャー|オーナー|ユーザー|メンバー|スタッフ|ゲスト|チーム|グループ|クライアント|エンジニア|デザイナー|アドバイザー|プロダクト|サービス|ページ|メール)$`)
)

// familyBefore は、氏名 name の前に姓があれば、その長さ（空白を含むバイト数）を返す。before は name の前の文章。
// 姓とみなすのは、空白 1 つで区切ったもの（山本 太郎）と、カタカナの名にそのまま続く漢字（山本ハナ）。
func familyBefore(before, name string) int {
	m := beforeName.FindStringSubmatchIndex(before)
	if m == nil {
		return 0
	}
	family, joined := before[m[2]:m[3]], m[4] == m[5]
	han := func(s string) bool {
		r, _ := utf8.DecodeRuneInString(s)
		return unicode.Is(unicode.Han, r) || r == '々'
	}
	if joined && (!han(family) || han(name) || katakanaTag.MatchString(name)) { // 「設備レビューさん」の「設備」は姓ではない
		return 0
	}
	if !han(family) {
		// カタカナの姓は、名もカタカナのときだけ。「レビュー 山本さん」のような一般の言葉のほうが多い。
		if han(name) || utf8.RuneCountInString(family) < 2 || katakanaTag.MatchString(family) {
			return 0
		}
		return len(before) - m[2]
	}
	if last, _ := utf8.DecodeLastRuneInString(before[:m[2]]); unicode.IsDigit(last) { // 「10 件 山本さん」「3月 山本さん」
		return 0
	}
	if at := label.FindStringIndex(family); at != nil { // 「担当山本 太郎さん」は、見出しの後だけを姓とみなす
		family = family[at[1]:]
	}
	n := utf8.RuneCountInString(family)
	if n == 0 || n == 1 && strings.Contains(mark, family) || role.MatchString(family) {
		return 0
	}
	if n > 3 && !joined { // 空白で区切った長い言葉は、姓より見出しのことが多い。続けて書いた「部長山本ハナさん」は、どこからが姓か決められないので除く
		return 0
	}
	return len(before) - (m[3] - len(family))
}
