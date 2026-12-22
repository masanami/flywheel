package invoker

import (
	"strings"
	"testing"
)

// 上限の項は、比べる合計に済みのタスクの枠が自動で足されることと、作り直しでの上限の書き方を述べる（Issue #2293）。
func TestJ2Prompt_SaysHowToWriteTheBudgetLimitWhenDoneTasksRemain(t *testing.T) {
	line := promptLine(t, promptSection(t, j2Instructions(t), "## 判断"), "   - 上限（budget_limit_usd）と理由")
	requirePhrases(t, "the budget limit rule", line,
		"残る済みのタスクの枠が自動で足される",
		"区画「済みのタスク」があるときは、新しいタスクに追加分の枠だけを書き、上限と理由はどちらも null",
		"済みの分を含む合計額になる",
		"使用額から上限を自分で計算しない",
		"人の回答が上限の額を指定しているときはその額に従",
		"人の指定であることを理由に書く",
		// 済みのタスクが無い計画の決まりは残る。
		"全タスクの枠の合計以上", "省略は合計額", "合計より大きくするなら、何を足す見込みかを理由に書く")
}

// 計画の点検は、複数タスクの計画の最後のタスクに、触った文書を通して合わせる作業を持たせる（Issue #2293）。
func TestJ2Prompt_PutsTheReadThroughOfTouchedDocumentsOnTheLastTask(t *testing.T) {
	section := promptSection(t, j2Instructions(t), "## 計画の点検")
	const prefix = "- タスクが 2 件以上で文書か指示文に触る計画では"
	line := promptLine(t, section, prefix)
	requirePhrases(t, "the read-through rule", line,
		"ほかのすべてのタスクの後に入る最後のタスクの手順と達成条件へ",
		"「この課題で触った文書と指示文を通して読み、この課題で済んだことを未了・後回し・別のタスクと書いた箇所と、変わる前の仕様のまま残った箇所を直す」を入れる",
		"「後の区切り」「別の区切り」「別のタスク」「直していないこと」",
		"並行するタスクで終わる計画では、すべてに依存する最後のタスクに持たせ、無ければ 1 件足す",
		"前提は成果が要るときだけ引く決まりに反しない",
		"文書に触らない計画には求めない")
	// 直す文書の一覧と検索語の項の隣に置き、その内容を重ねない。
	if !strings.Contains(section, "古い記述を見つける検索語を本文に書く。\n"+prefix) {
		t.Errorf("the read-through rule is not right after the rule about the document list and search words")
	}
	if strings.Contains(line, "直す文書の一覧") {
		t.Errorf("the read-through rule repeats the document list rule:\n%s", line)
	}
}
