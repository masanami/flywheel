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
		{"decided fixes are done, not escalated", []string{"人が決め済みの直しの指示", "`needs_human` にせずに直す"}},
		{"unfixable points are reported after pushing the rest", []string{"直せない点があれば", "push", "その点だけを `human_question`"}},
		{"asked to record checks: run them and record SHA and results in a PR comment", []string{"検査の実行や結果の PR への記録", "実際に検査を実行し", "対象の SHA", "PR のコメントに残す"}},
		// #1521: 変更なしで返せるとき。
		{"no_change is allowed when the note allows no change", []string{"`no_change` で返してよい", "コミットを足さずに"}},
		{"condition 1: note explicitly allows returning without change", []string{"添え書き自体が", "コードを変えずに返すこと", "明示的に許している"}},
		{"condition 2: showing evidence is enough", []string{"根拠を示すだけで足り", "コードの変更を要さない"}},
		{"evidence is left in the PR comment and the summary", []string{"PR へのコメント", "確かめた根拠", "`summary` にも同じ根拠を載せる"}},
		{"no_change without evidence is not returned", []string{"根拠を添えない `no_change` は返さない"}},
		// 歯止め: 直すべき指摘を黙って no_change にしない。
		{"guard: a note asking for a change is not silently closed", []string{"コードや試験の変更を求めている", "黙って `no_change` にしない"}},
		{"guard: needs_human carries the reason and options", []string{"`needs_human` を返し", "`human_question` に添え書きの要旨"}},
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
