package assets_test

import (
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// レビュー対応（respond）の指示文は 4 つ（Claude 版の ticket-respond.md・ticket-respond-continue.md〔ticket 系が使う〕・ticket-v2-respond.md〔ticket-v2 が使う〕と、Codex 版 codex-ticket-respond.md）。
// 添え書きの扱い（調べずに返さない・変更なしで返せるとき・歯止め）は、どれにも同じ形で入れる。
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
		{"condition 1: the item, the owner's answer part or a note from the human-decision wait explicitly allows returning without change", []string{"その項目について", "項目自体", "「オーナーの回答:」の部分", "`inputs.note_source` が `human`", "コードを変えずに返すこと", "明示的に許している"}},
		{"a machine sentence's allowance is judged by condition 2, not condition 1", []string{"機械の文（完了の検証・スーパーバイザー）の許しは", "条件 2 で判定する"}},
		{"condition 2: evidence or record only, including running checks anew, no code change asked", []string{"根拠・記録の提示", "検査を新しく実行して PR に記録することを含む", "コードや試験の変更を求めていない"}},
		{"evidence is left in the PR comment and the summary", []string{"PR へのコメント", "確かめた根拠", "`summary` にも同じ根拠を載せる"}},
		{"no_change without evidence is not returned", []string{"根拠を添えない `no_change` は返さない"}},
		// 歯止め: 直すべき指摘を黙って no_change にしない。
		{"guard: an item asking for a change is not silently closed", []string{"添え書きの項目が", "コードや試験の変更を求めているのに", "その項目を黙って `no_change` にしない"}},
		{"guard: other items still get the guard; the permission covers only its own item", []string{"変更なしを許した**その項目だけ**に効き", "ほかの項目には歯止めを適用する"}},
		{"guard: needs_human carries the reason and options when nothing is committed", []string{"何もコミットしていないなら `needs_human` を返し", "`human_question` に添え書きの要旨"}},
		{"a second no_change by condition 2 for the same head and request goes to a human", []string{"条件 2 で `no_change` を返すのが", "同じ head に対する同じ求めへの 2 回目", "`no_change` にせず `needs_human`"}},
		{"the second-time rule excludes condition 1 and a re-request after the head changed", []string{"条件 1（人の明示の許し）の場合", "head が変わった後に記録を求め直された場合", "これに当たらない"}},
		{"the note source mark tells a human-decision note from a review note", []string{"`inputs.note_source`", "添え書きの出どころの印"}},
		{"human means a note a human gave at the human-decision wait", []string{"`human` は", "人の判断待ち（review-human）の関門で人が渡した添え書き"}},
		{"review means a note from the review wait, possibly with machine text and answers joined", []string{"`review` は", "レビュー待ちからの添え書き"}},
		{"a missing mark is treated as review", []string{"印が無いときは `review` として扱う"}},
		{"a human-decision-wait note is entirely the human's instruction", []string{"`inputs.note_source` が `human` の添え書きは", "全体が人の指示", "すべての項目が決め済み"}},
		{"a review note counts as decided only in the owner's answer part", []string{"`review` の添え書きで決め済みとして扱うのは", "「オーナーの回答:」の部分", "項目だけ"}},
		{"cannot tell whether to fix: needs_human", []string{"直す要否を自分で判断できないとき", "`needs_human`"}},
	}
	for _, name := range []string{"ticket-respond.md", "ticket-respond-continue.md", "ticket-v2-respond.md", "codex-ticket-respond.md"} {
		p := readPrompt(t, name)
		for _, c := range cases {
			if !hasSentenceWith(p, c.terms...) {
				t.Errorf("%s: no single sentence %s (terms %q)", name, c.what, c.terms)
			}
		}
	}
}

// continue_only（続けるだけ・やり直すだけで進むとき）の返し方の決まりと、note_source の continue の扱い。続ける待ちを持つ定義（標準のフロー 6 本と ticket-v2）が使う 3 本
// （Claude 版 ticket-respond-continue.md・ticket-v2-respond.md・Codex 版 codex-ticket-respond.md）に同じ形で入れる。続ける待ちを足す前の ticket-respond.md は変えない。
func TestRespondPromptsCoverContinueOnlyAndTheContinueNoteSource(t *testing.T) {
	cases := []struct {
		what  string
		terms []string
	}{
		{"continue_only only when this step added no commit and nothing but a re-run or a continuation is left", []string{"この段でコミットを 1 つも足していない", "足したなら `pushed`"}},
		{"redo only: a transient check failure unrelated to this step's change", []string{"やり直すだけ", "品質の検査", "この段の変更と関係しない一時的な原因"}},
		{"continue only: the step's own work is unfinished and the rest is the same instruction", []string{"続けるだけ", "この段の作業", "途中", "同じ指示の続き"}},
		{"design_change, critical, related check failures, push failures and undecidable fixes stay needs_human", []string{"`continue_only` を返さず", "`needs_human`", "`design_change` / `critical`", "この段の変更と関係しうる", "push が拒否された・できなかった", "直す要否を判断できない"}},
		{"human_question is never empty for continue_only and keeps the needs_human form", []string{"`continue_only` のときも `human_question` を空にしない"}},
		{"the human_question of continue_only keeps the needs_human form and carries the grounds", []string{"`needs_human` と同じ形", "何が途中か・何をやり直すか", "根拠"}},
		{"the human_question form applies to continue_only too", []string{"`needs_human` を返すときも", "`continue_only` を返すときも", "次の形"}},
		{"continue note: the previous report of this step, not a human decision", []string{"`continue` の添え書きは", "前回途中で返した報告", "人の決定ではない"}},
		{"continue note: do the remaining work, and design_change / critical stay undecided", []string{"`design_change` / `critical` の判断が済んだものとして扱わない"}},
		{"continue note: never allows returning without change", []string{"変更なしを許した添え書きとして扱わない"}},
		{"the note source mark lists continue and keeps it apart from review", []string{"`continue` は", "続ける待ち（review-continue）から戻った添え書き", "このステップ自身が前回 `continue_only` で返した報告"}},
		{"a continue note is not a human decision and is neither review nor human", []string{"人の決定ではなく", "`review` にも `human` にも当たらない"}},
		{"a check failure unrelated to this step's change is not escalated by the qcFailed rule but follows the continue_only section", []string{"修正後", "この段の変更と関係しない一時的な原因と読める失敗", "コミットを足していないとき", "`continue_only`"}},
		{"a missing mark is still treated as review, but continue is not", []string{"印が無いときは `review` として扱う", "印が `continue` のときは `review` として扱わない"}},
	}
	for _, name := range []string{"ticket-respond-continue.md", "ticket-v2-respond.md", "codex-ticket-respond.md"} {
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
	for _, name := range []string{"ticket-respond.md", "ticket-respond-continue.md", "ticket-v2-respond.md", "codex-ticket-respond.md"} {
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
	for _, name := range []string{"ticket-respond.md", "ticket-respond-continue.md", "ticket-v2-respond.md", "codex-ticket-respond.md"} {
		p := readPrompt(t, name)
		if !hasSentenceWith(p, "`design_change` / `critical` に分類された指摘", "本文の、人が決め済みの直しの指示がある項目を除く", "`needs_human`") {
			t.Errorf("%s: the return rule does not exclude the items a human has decided", name)
		}
	}
}

// レビュー対応（respond）へ入る遷移は、添え書きの出どころの印（note_source）を渡す。
// レビュー待ちから渡る添え書きは review、人の判断待ち（review-human）から渡る添え書きは human。
// respond のステップは、それを `$edge.note_source` で受けて指示文へ渡す。respond を持つシステムのフローはすべて同じ。
func TestRespondFlowsPassTheNoteSource(t *testing.T) {
	flows := []string{"ticket", "ticket-light", "ticket-codex", "ticket-light-codex", "ticket-codex-claude-review", "ticket-light-codex-claude-review", "ticket-light-v2"}
	for _, id := range flows {
		wf := parseEmbedded(t, id)
		respond := wf.Step("respond")
		if respond == nil {
			t.Fatalf("%s has no respond step", id)
		}
		var read bool
		for _, b := range respond.With {
			if b.Name == "note_source" && b.Value.Ref != nil && b.Value.Ref.Kind == workflow.RefEdge && b.Value.Ref.Name == "note_source" {
				read = true
			}
		}
		if !read {
			t.Errorf("%s: respond does not read $edge.note_source", id)
		}
		want := map[string]string{"review": "review", "review-human": "human"}
		got := map[string]string{}
		for _, s := range wf.Steps {
			if s.ID != "review" && s.ID != "review-human" {
				continue
			}
			for _, e := range s.On {
				if e.T == nil || e.T.Target != "respond" {
					continue
				}
				for _, b := range e.T.With {
					if b.Name == "note_source" {
						if v, ok := b.Value.Literal.(string); ok {
							got[s.ID] = v
						}
					}
				}
			}
		}
		for gate, source := range want {
			if got[gate] != source {
				t.Errorf("%s: the respond transition of %s passes note_source %q, want %q", id, gate, got[gate], source)
			}
		}
	}
}
