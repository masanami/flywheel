package assets_test

import "testing"

// レビュー対応（respond）の指示文は 2 つ（Claude 版 ticket-respond.md・Codex 版 codex-ticket-respond.md）。
// 添え書きの扱い（調べずに返さない・変更なしで返せるとき・歯止め）は、どちらにも同じ形で入れる。
func TestRespondPromptsHandleNoteWorkAndNoChange(t *testing.T) {
	cases := []struct {
		what  string
		terms []string
	}{
		// #1522: 作業のステップ。調べずに返さない。
		{"is a work step, not a judging step", []string{"作業のステップ", "判定するステップでも"}},
		{"never returns without reading or running", []string{"何も読まず", "`needs_human`", "`no_change`", "返さない"}},
		{"recommending a re-run is abandoning the work", []string{"再実行を推奨します", "作業の放棄"}},
		{"decided fixes are done, not escalated", []string{"人（オーナー）が明示的に直すと決めた項目", "`needs_human` にせずに直す"}},
		{"the decided check is per item, not on the whole note", []string{"この判定は", "項目ごとに行う"}},
		{"only the owner's answer part counts as decided", []string{"決め済みとして扱うのは", "「オーナーの回答:」の部分", "人が明示的に直すと決めた項目だけ"}},
		{"the verification and supervisor parts are not decided by their words", []string{"完了の検証の部分とスーパーバイザーの部分", "「この PR で直す」", "それだけで決め済みとしない"}},
		{"design_change and critical beyond a human decision still go to a human", []string{"人の決定が及ばない `design_change` / `critical` の項目", "`needs_human`"}},
		{"fixed parts are pushed and returned as pushed", []string{"直した分があれば", "コミットして push し", "`pushed` で返す"}},
		{"unfixed points go to the PR comment and summary", []string{"直せなかった点は", "PR へのコメントと `summary`", "具体的な理由つきで明記する"}},
		{"needs_human only when nothing is committed", []string{"何もコミットしておらず", "人の判断が要るときだけ `needs_human`"}},
		{"asked to record checks: run them and record SHA and results in a PR comment", []string{"検査の実行や結果の PR への記録", "実際に検査を実行し", "対象の SHA", "PR のコメントに残す"}},
		// #1521: 変更なしで返せるとき。
		{"no_change needs every item to meet a condition, judged by the kind of request", []string{"すべての項目", "`no_change` で返してよい"}},
		{"which condition applies is decided by the kind of request", []string{"当たるかどうかは", "項目の求めの種類で決め", "自分の判断では決めない"}},
		{"condition 1: the item itself explicitly allows returning without change", []string{"その項目自体が", "コードを変えずに返すこと", "明示的に許している"}},
		{"condition 2: evidence or record only, including running checks anew, no code change asked", []string{"根拠・記録の提示", "検査を新しく実行して PR に記録することを含む", "コードや試験の変更を求めていない"}},
		{"evidence is left in the PR comment and the summary", []string{"PR へのコメント", "確かめた根拠", "`summary` にも同じ根拠を載せる"}},
		{"no_change without evidence is not returned", []string{"根拠を添えない `no_change` は返さない"}},
		// 歯止め: 直すべき指摘を黙って no_change にしない。
		{"guard: an item asking for a change is not silently closed", []string{"添え書きの項目が", "コードや試験の変更を求めているのに", "その項目を黙って `no_change` にしない"}},
		{"guard: other items still get the guard; the permission covers only its own item", []string{"変更なしを許した**その項目だけ**に効き", "ほかの項目には歯止めを適用する"}},
		{"guard: needs_human carries the reason and options when nothing is committed", []string{"何もコミットしていないなら `needs_human` を返し", "`human_question` に添え書きの要旨"}},
		{"a second no_change for the same point goes to a human", []string{"同じ指摘に対して `no_change` を返すのが 2 回目", "`no_change` にせず `needs_human`"}},
		{"cannot tell whether to fix: needs_human", []string{"直す要否を自分で判断できないとき", "`needs_human`"}},
	}
	for _, name := range []string{"ticket-respond.md", "codex-ticket-respond.md"} {
		p := readPrompt(t, name)
		for _, c := range cases {
			if !hasSentenceWith(p, c.terms...) {
				t.Errorf("%s: no single sentence %s (terms %q)", name, c.what, c.terms)
			}
		}
	}
}

// 返す値の節も、変更なしで返せる条件を指す（添え書きがあれば必ず pushed か needs_human、という古い規則を残さない）。
func TestRespondPromptsReturnRuleMentionsNoChangeCondition(t *testing.T) {
	for _, name := range []string{"ticket-respond.md", "codex-ticket-respond.md"} {
		p := readPrompt(t, name)
		if !hasSentenceWith(p, "`inputs.note` が空でなければ", "「変更なしで返せるとき」の条件を満たすときだけ `no_change`") {
			t.Errorf("%s: the return rule does not point to the no-change condition", name)
		}
		if hasSentenceWith(p, "`inputs.note` が空でなければ上のとおり `pushed` か `needs_human`") {
			t.Errorf("%s: the old rule (note present => pushed or needs_human only) is still there", name)
		}
	}
}

// 返す値の節の design_change / critical → needs_human は、本文の、人が決め済みの項目を除く。
func TestRespondPromptsReturnRuleExcludesDecidedItems(t *testing.T) {
	for _, name := range []string{"ticket-respond.md", "codex-ticket-respond.md"} {
		p := readPrompt(t, name)
		if !hasSentenceWith(p, "`design_change` / `critical` に分類された指摘", "本文の、人が決め済みの直しの指示がある項目を除く", "`needs_human`") {
			t.Errorf("%s: the return rule does not exclude the items a human has decided", name)
		}
	}
}
