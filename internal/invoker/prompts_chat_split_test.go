package invoker

import (
	"strings"
	"testing"
)

const chatSplitHeading = "## 分けるかの問いで「分ける」を選ばれたとき"

// 実行時に使う指示文の試験。docs/features/partial-source-issue-scope.md の節「分けるときの手順」の受入基準ごとに、
// chat.md の節に規則の文があることを確かめる。
func TestChatInstructions_SplitProcedure(t *testing.T) {
	section := promptSection(t, chatInstructions(t), chatSplitHeading)
	cases := []struct {
		ac      string
		phrases []string
	}{
		{"AC-72658309", []string{"残りの区切り 1 つにつき `flywheel create` で課題を 1 件作る"}},
		{"AC-5374f9a0", []string{"`flywheel dep add <後の課題の ID> <先の課題の ID>` でつなぐ"}},
		{"AC-60f960dd", []string{"元の Issue は、本文とコメントを読む", "本文を置き換える", "本文は、元の課題で扱う範囲だけの文章にする。範囲の外の元の文章は残さない"}},
		{"AC-90f58c89", []string{"本文を直した案の全文をオーナーに見せ、確かめる", "確かめるまで課題を作らず、Issue も書き換えない"}},
		{"AC-fc122987", []string{"全文を、印 `<!-- flywheel-original-body -->` を付けたコメントに写す", "読み直して写せたことを確かめる", "確かめられなければ置き換えずに止め"}},
		{"AC-c97af91d", []string{"印の付いたコメントがすでにあれば、元の文章を写さない"}},
		{"AC-af3a5be3", []string{"`Refs:`・`Base:`・`Closes:` の行", "は残す"}},
		{"AC-124d21a4", []string{"題名・ラベル・担当者・マイルストーンは変えない"}},
		{"AC-5158d528", []string{"説明に元の Issue の URL を書く"}},
		{"AC-42189b0f", []string{"引き受ける受入基準があれば、その識別・文・仕様の文書の場所も書く"}},
		{"AC-98207871", []string{"元の課題の区切りの後に進める課題は、元の課題を依存先にする"}},
		{"AC-b3a01c84", []string{"元の課題が要求の記録を指していれば、同じ ID を `--requirement` に渡す"}},
		{"AC-cdb1139c", []string{"本文には残りの課題の題名"}},
		{"AC-2b11463e", []string{"「作らない」と決めたことの理由を書く"}},
		{"AC-df720d71", []string{"`gh` が使えないか断られたら、回避せずオーナーに伝え、「分ける」を記録しない"}},
		{"AC-4da52ae6", []string{"最後に `flywheel answer <課題の ID> --option split` で記録する"}},
	}
	for _, c := range cases {
		requirePhrases(t, c.ac, section, c.phrases...)
	}
}

// j2.md と chat.md の、元の文章の写しの印は同じ文字列。
func TestChatAndJ2_ShareTheOriginalBodyMark(t *testing.T) {
	const mark = "<!-- flywheel-original-body -->"
	if !strings.Contains(chatInstructions(t), mark) {
		t.Errorf("chat.md lacks %q", mark)
	}
	if !strings.Contains(j2Instructions(t), mark) {
		t.Errorf("j2.md lacks %q", mark)
	}
}
