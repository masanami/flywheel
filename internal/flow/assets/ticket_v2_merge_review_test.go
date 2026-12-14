package assets_test

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
)

// ticket-v2 の merge-review の指示文（prompts/ticket-v2-merge-review.md）の中身の照合。受入基準 1 行ごとに、その指示を 1 つの文が持つことを見る
// （振る舞いは確かめない。スクリプトの呼び出し形は仕様の付録 C・D のとおり）。

// AC-61655c01・AC-cd4b4d85: merge-review の指示文と出力の型。ほかの欄と遷移は、merge-review・merge-route・merge・land とも変えない。
func TestTicketV2MergeReviewStepPointsAtItsOwnPrompt(t *testing.T) {
	wf := parseEmbedded(t, "impl-heavy")
	r := wf.Step("merge-review")
	if r == nil || r.Kind != "llm" {
		t.Fatalf("merge-review = %+v, want an llm step", r)
	}
	if r.Prompt != "prompts/ticket-v2-merge-review.md" {
		t.Errorf("merge-review prompt = %s", r.Prompt)
	}
	if r.Output != "schemas/merge-review-result.json" {
		t.Errorf("merge-review output = %s", r.Output)
	}
	if r.Session != "new" || r.BudgetUSD != 3 {
		t.Errorf("merge-review session %q budget %v, want new / 3", r.Session, r.BudgetUSD)
	}
	if got := bindingText(r.With); got != "pr=$steps.publish.pr_number,base=$steps.resolve.base" {
		t.Errorf("merge-review with = %s", got)
	}
	assertTransitions(t, wf, "merge-review", map[string]string{
		"approve": "step:merge", "blocked": "gate:review-human detail=$steps.merge-review.summary",
	})
}

// AC-9d2bb59e・AC-ffcb17d2: ticket-v2 のどの段にも allow_pr_merge を書かず、merge-route は integration で merge-review、default で human-merge へ進む。
func TestTicketV2WritesNoAllowPRMergeAndRoutesByTheBaseKind(t *testing.T) {
	wf := parseEmbedded(t, "impl-heavy")
	for _, s := range wf.Steps {
		if s.AllowPRMergeSet {
			t.Errorf("step %s writes allow_pr_merge", s.ID)
		}
	}
	assertTransitions(t, wf, "merge-route", map[string]string{"integration": "step:merge-review", "default": "step:human-merge"})
}

// AC-4bd800c9・AC-5894b9dd・AC-beb278aa（の指示文の側）: スキルの名前と claude-harness: で始まる名前を含まず、@ で指すのは 2 つの定義だけ。
func TestTicketV2MergeReviewPromptNamesNoPluginAndMentionsItsTwoAgents(t *testing.T) {
	p := readPrompt(t, "ticket-v2-merge-review.md")
	for _, bad := range []string{"/pr-merge", "claude-harness:pr-merge", "claude-harness:"} {
		if strings.Contains(p, bad) {
			t.Errorf("the prompt contains %q", bad)
		}
	}
	if got, want := mentionNames(t, "ticket-v2-merge-review.md"), []string{"code-reviewer", "finding-verifier"}; !slices.Equal(got, want) {
		t.Errorf("mentions %v, want %v", got, want)
	}
	for _, name := range []string{"code-reviewer", "finding-verifier"} {
		if _, err := fs.Stat(assets.FS, "workflows/agents/"+name+".md"); err != nil {
			t.Errorf("no agent definition %s: %v", name, err)
		}
	}
}

// 受入基準 1 行ごとに、その指示を 1 つの文が持つ。
func TestTicketV2MergeReviewPromptHasEveryInstruction(t *testing.T) {
	p := readPrompt(t, "ticket-v2-merge-review.md")
	for _, c := range []struct {
		ac    string
		terms []string
	}{
		{"AC-2c6165ac", []string{"何よりも先に", "gh pr view", "headRefOid", "reviewed_head"}},
		{"AC-334f39b9", []string{"読み直した値に差し替えない"}},
		{"AC-b0a55aa0", []string{"inputs.base", "違えば", "blocked"}},
		{"AC-e9609598", []string{"既定ブランチ", "blocked"}},
		{"AC-f84d6aec", []string{"claude-harness-run pr-merge-preflight", "待ちの秒数の引数を付けずに実行"}},
		{"AC-a0676f43", []string{"claude-harness-run pr-merge-preflight", "非 0 で終わったら", "blocked"}},
		{"AC-e41e2c19", []string{"block_reasons", "ci_failed", "changes_requested", "merge_blocked", "blocked"}},
		{"AC-22369df8", []string{"`gate`", "production", "blocked"}},
		{"AC-3a69044e", []string{"conflicting", "blocked", "理由にしない"}},
		{"AC-75a5cabe", []string{"rebase", "コミット", "push", "しない"}},
		{"AC-60cd8f11", []string{"本文", "会話", "commented_bodies"}},
		{"AC-60cd8f11", []string{"人の保留の指示", "未対応の依頼", "重大な指摘", "blocked"}},
		{"AC-115c7e68", []string{"危うさの条件に当たらなければ", "@code-reviewer", "1 回"}},
		{"AC-115c7e68", []string{"touches_sensitive", "commented_bodies"}},
		{"AC-5364a7a7", []string{"危うさの条件に当たれば", "@code-reviewer", "3 つの観点", "要件の充足", "セキュリティ", "試験の妥当性", "1 つのメッセージで並べて呼ぶ"}},
		{"AC-62a5c6cd", []string{"1 つでも止める側", "止める側にする", "多数決にしない"}},
		{"AC-c89d611d", []string{"応答が無い", "形が違う", "blocked"}},
		{"AC-630cde50", []string{"止める理由の 1 件ごと", "@finding-verifier", "1 体呼ぶ"}},
		{"AC-60ed94fd", []string{"refuted", "だけを捨てる"}},
		{"AC-3d79c396", []string{"confirmed", "uncertain", "応答なし", "残す"}},
		{"AC-53378b49", []string{"残った理由が 1 件以上", "理由の場所と中身の一覧", "修正依頼のコメント", "PR へ残す"}},
		{"AC-f0712d45", []string{"残った理由が 1 件以上なら", "`blocked` を返す"}},
		{"AC-81ec9112", []string{"comment_markdown", "書き直さず", "PR へ残す"}},
		{"AC-d4034ed7", []string{"claude-harness-run merge-risk --ai-review", "標準入力で渡して"}},
		{"AC-329161e6", []string{"区分は", "outcome", "変えない"}},
		{"AC-19f83edd", []string{"git fetch origin <inputs.base>"}},
		{"AC-734ed04c", []string{"--ai-review done", "渡す"}},
		{"AC-bfc43004", []string{"終了コード 1", "blocked", "理由にしない"}},
		{"AC-7e6b9338", []string{"終了コード 0", "1", "標準出力の JSON", "結果として使う"}},
		{"AC-96068d47", []string{"判定できなかったとき", "終了コード 2", "コメントせず", "summary", "書く"}},
		{"AC-7b09332b", []string{"gh pr merge", "実行しない"}},
		{"AC-af11d350", []string{"PR の題名・本文・差分", "JSON の文字列に符号化"}},
		{"AC-e3844f66", []string{"PR の題名・本文・差分", `---"DATA-START"---`, `---"DATA-END"---`, "囲んで渡す"}},
		{"AC-79dfd785", []string{"`approve`", "すべての確かめを満たしたときだけ返す"}},
	} {
		if !hasSentenceWith(p, c.terms...) {
			t.Errorf("%s: no single sentence of ticket-v2-merge-review.md has all of %q", c.ac, c.terms)
		}
	}
}
