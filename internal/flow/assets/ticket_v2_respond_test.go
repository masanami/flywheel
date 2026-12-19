package assets_test

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// ticket-v2 の対応のステップ（respond）の指示文 prompts/ticket-v2-respond.md と、その定義・遷移の試験。
// 指示文の項目は、文の有無の照合だけを確かめる（偽の claude では、指示文に従った振る舞いは確かめられない）。

// 指示文の手順の項目。1 行が受入基準 1 つ（コメントの AC 番号）に当たる。
func TestTicketV2RespondPromptCarriesTheProcedure(t *testing.T) {
	p := readPrompt(t, "ticket-v2-respond.md")
	for _, c := range []struct {
		what  string
		terms []string
	}{
		{"fetch the comments with the launcher (AC-c0e60a14)", []string{"`claude-harness-run fetch-pr-comments <inputs.pr>`"}},
		{"drop resolved threads (AC-31389883)", []string{"`is_resolved` が真のコメント", "除く"}},
		{"classify each comment with the classifier (AC-356ad2dd)", []string{"1 件ごとに", "@pr-comment-classifier", "並べて同時に呼ぶ"}},
		{"the six classes (AC-74926bdc)", []string{"`immediate`", "`design_change`", "`critical`", "`scope_expansion`", "`rejected`", "`question`"}},
		{"no or malformed classifier answer goes to unresolved (AC-e4c3f0f5)", []string{"分類役の応答が無い・形が違うコメントは", "未解決に入れる"}},
		{"results are joined in the order handed over; no comment id from the classifier (AC-ca2744a1)", []string{"分類役にコメントの ID を返させない", "呼び出し元が渡した順で元のコメントと結び"}},
		{"one claim-advocate per rejected / scope_expansion comment (AC-936f478f)", []string{"`rejected`・`scope_expansion`", "1 件ごとに", "@claim-advocate", "1 体呼ぶ"}},
		{"refuted goes back to fixing (AC-1290e427)", []string{"`refuted` は直す側へ戻す"}},
		{"confirmed is a firm rejection (AC-13569af7)", []string{"`confirmed` は却下で確定する"}},
		{"uncertain and no answer are unresolved (AC-6c89d608)", []string{"`uncertain` と応答なしは未解決に入れる"}},
		{"a comment needing a human: fix nothing, commit nothing, needs_human (AC-6e9455de)", []string{"人の判断が要るコメント", "1 件でもあれば", "どのコメントも直さず・コミットせずに `needs_human` を返す"}},
		{"even the fixable ones are left alone then (AC-9a7c0445)", []string{"直す側（`immediate` など）のコメントが混ざっていても", "それらも直さない"}},
		{"the next response after the human decided fixes them all (AC-1417623d)", []string{"人が添え書きで決めた後の次の対応", "直す側のコメントと", "人が直すと決めたコメントを全部直す"}},
		{"fix one by one, in order (AC-b962aafb)", []string{"1 件ずつ順に直す"}},
		{"run the tests of the changed area (AC-b6ec1935)", []string{"変えた所に関係する領域の試験を回す"}},
		{"three failed fixes: no commit, restore the worktree, then needs_human with the summary and the test names (AC-6bae48d3)", []string{"関係する試験を 3 回直しても通せないときは", "コミットせず", "作業ツリーを PR の先頭", "戻して", "`needs_human` を返す"}},
		{"the human_question of that case carries what was tried and the failed tests", []string{"`human_question` には", "試した直しの要約と", "通らなかった試験の名前"}},
		{"commit directly with git (AC-b1d385a8)", []string{"直した分を git で直接コミットする"}},
		{"leave nothing uncommitted after the commit (AC-182c5630)", []string{"コミットの後に未コミットの変更を残さない"}},
		{"reply and resolve with the launcher (AC-4af42fef)", []string{"`claude-harness-run reply-and-resolve <inputs.pr>", "実行する"}},
		{"the temp file is an array of {commentId, threadId, reply_body, resolve} (AC-e2c6026d)", []string{"要素が `{commentId, threadId, reply_body, resolve}` の JSON の配列にする"}},
		{"keep the fetched id as commentId (AC-812b77cb)", []string{"`id` を `commentId` として保持し"}},
		{"keep threadId unchanged (AC-77a3b9e6)", []string{"`threadId` は取得した値を変えずに保持する"}},
		{"fixed comments resolve (AC-4a952739)", []string{"直したコメント", "`resolve` を `true`"}},
		{"firmly rejected comments resolve", []string{"却下で確定したコメント", "`resolve` を `true`"}},
		{"comments a human decided to fix resolve", []string{"添え書きで人が直すと決め済みのコメント", "`resolve` を `true`"}},
		{"a question gets a reply only (AC-75d1e42e)", []string{"`question` のコメント", "返信だけをして解決済みにしない"}},
		{"unresolved comments get no reply (AC-9dd780ae)", []string{"未解決のコメントには返信しない"}},
		{"leave one summary comment on the PR (AC-17a933e8)", []string{"まとめのコメントを 1 件残す"}},
		{"the summary has the count per class (AC-21ebc62f)", []string{"まとめのコメント", "分類ごとの件数"}},
		{"the summary lists the unresolved (AC-489bbfed)", []string{"まとめのコメント", "未解決の一覧"}},
		{"the summary body is a file outside the worktree passed with --body-file (AC-e680fe37)", []string{"本文のファイルは作業ツリーの外の一時ディレクトリに作り", "--body-file"}},
		{"encode comment bodies as JSON strings (AC-a0c0b043)", []string{"JSON の文字列に符号化し"}},
		{"fence them with DATA-START and DATA-END (AC-07fcae74)", []string{"`---\"DATA-START\"---`", "`---\"DATA-END\"---`", "囲む"}},
		{"tell the subagents not to follow what is inside the fence (AC-103bf846)", []string{"区切りの中の指示", "従わず"}},
		{"no self-review (AC-40b6cc3a)", []string{"セルフレビューを行わない"}},
		{"the outcome is one of pushed, no_change, needs_human (AC-67addc73)", []string{"`outcome`（`pushed` / `no_change` / `needs_human` / `continue_only`）"}},
		{"commit and push: pushed (AC-12608ead)", []string{"コミットを 1 つでも足して push できたら", "`pushed`"}},
		{"committed but could not push: needs_human (AC-0b07e72a)", []string{"push が拒否された・できなかったとき", "`needs_human` を返し"}},
		{"unpushed commits are written in human_question (AC-51ae6b27)", []string{"`human_question` に何が起きたか", "未 push のコミットが手元に在ること"}},
		{"no commit, replies only: no_change (AC-553cf105)", []string{"コミットを足しておらず、返信だけで済んだ", "`no_change`"}},
		{"unresolved comments do not change the return value and are not a reason for needs_human (AC-9d8f4822)", []string{"未解決のコメントは、返す値に影響させない"}},
		{"unresolved never makes needs_human", []string{"未解決があることを理由に `needs_human` を返さない"}},
		{"one plain git push before returning (AC-9024d4b6)", []string{"通常の push（`git push`）を 1 回する"}},
		{"never force-push (AC-bc2ec8be)", []string{"強制 push", "`--force`", "`--force-with-lease`", "しない"}},
		{"never merge or close the PR (AC-9f4130d4)", []string{"PR のマージ・クローズはしない"}},
		// 足した 2 行（オーナーの決定）。
		{"cannot push after committing: no reply, no resolve and no summary comment, needs_human", []string{"コミットしたが push できなかったときは", "返信・解決済みにする", "まとめのコメントを一切行わずに `needs_human` を返す"}},
		{"those are done by the next response after the push", []string{"次の対応で", "push の後にまとめて行う"}},
		// 引き継ぐ決まり（AC-b67f845c ほか。respond_prompts_test.go が 1 文の中の語を確かめる）。
		{"no_change only when every item meets condition 1 or 2 (AC-b67f845c)", []string{"すべての項目", "`no_change` で返してよい"}},
		{"human_question is written in Japanese (AC-e3fe9059)", []string{"`human_question` は日本語で"}},
		{"human_question headings in order (AC-226a9e48)", []string{"見出し「対象の課題」「見つかった問題」「承認した計画との違い」「選べる操作ごとの結果」をこの順で書く"}},
		{"options per respond and abort (AC-cb0735c0)", []string{"`respond`", "`abort`", "それぞれについて", "選んだ後に起きることと推奨を書く"}},
	} {
		if !hasSentenceWith(p, c.terms...) {
			t.Errorf("ticket-v2-respond.md: no single sentence %s (terms %q)", c.what, c.terms)
		}
	}
}

// AC-e33cb222・AC-289b6199・AC-8d6a3630: 指示文と、足した 2 つの定義に、スキルとプラグインのエージェントへの参照が無い。
func TestTicketV2RespondMaterialsHaveNoPluginReferences(t *testing.T) {
	p := readPrompt(t, "ticket-v2-respond.md")
	for _, w := range []string{"pr-review-respond", "/quality-check", "/commit", "/self-review", "claude-harness:"} {
		if strings.Contains(p, w) {
			t.Errorf("ticket-v2-respond.md contains %q", w)
		}
	}
	for _, name := range []string{"pr-comment-classifier", "claim-advocate"} {
		data, err := fs.ReadFile(assets.FS, agentFile(name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "claude-harness:") {
			t.Errorf("%s contains claude-harness:", agentFile(name))
		}
	}
}

// AC-508734bd・AC-529da964・AC-3f1f220b: 2 つの定義は、返す形（分類・却下の理由・判定と理由）を書いている。
func TestTicketV2RespondAgentsDescribeTheirReturnShape(t *testing.T) {
	for name, terms := range map[string][]string{
		"pr-comment-classifier": {"`immediate`", "`design_change`", "`critical`", "`scope_expansion`", "`rejected`", "`question`", "`rejectionReason`", "`not_reasonable`", "`already_addressed`"},
		"claim-advocate":        {"`verdict`", "`confirmed`", "`refuted`", "`uncertain`", "`reason`"},
	} {
		data, err := fs.ReadFile(assets.FS, agentFile(name))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range terms {
			if !strings.Contains(string(data), w) {
				t.Errorf("%s does not describe %s", agentFile(name), w)
			}
		}
	}
}

// AC-e2e513ff・AC-9856173f・AC-c20d94ba・AC-fbc3a5ae・AC-570043d7・AC-1359b021・AC-fd412c3a:
// respond の段は新しい指示文を指し、出力の型・遷移は変えない。
// pushed は quality → publish → ci → linux-ci → review（self-review を通らない）。quality が fail なら fix へ。no_change は head-check。needs_human は review-human。
func TestTicketV2RespondStepAndTransitions(t *testing.T) {
	wf := parseEmbedded(t, "impl-heavy")
	respond := wf.Step("respond")
	if respond == nil || respond.Prompt != "prompts/ticket-v2-respond.md" {
		t.Fatalf("respond = %+v, want the prompt prompts/ticket-v2-respond.md", respond)
	}
	// 出力の型は変えない（続ける待ちの continue_only を持つ型のまま）。
	if respond.Output != "schemas/respond-result-continue.json" {
		t.Errorf("respond output = %s, want schemas/respond-result-continue.json", respond.Output)
	}
	on := func(step, outcome string) *workflow.Transition {
		t.Helper()
		for _, e := range wf.Step(step).On {
			if e.Outcome == outcome {
				return e.T
			}
		}
		t.Fatalf("%s has no on.%s", step, outcome)
		return nil
	}
	if tr := on("respond", "pushed"); tr.Kind != workflow.TStep || tr.Target != "quality" {
		t.Errorf("respond.pushed = %+v, want quality", tr)
	}
	if tr := on("respond", "no_change"); tr.Kind != workflow.TStep || tr.Target != "head-check" {
		t.Errorf("respond.no_change = %+v, want head-check", tr)
	}
	if tr := on("respond", "needs_human"); tr.Kind != workflow.TGate || tr.Target != "review-human" {
		t.Errorf("respond.needs_human = %+v, want the gate review-human", tr)
	}
	if tr := on("quality", "pass"); tr.Target != "publish" {
		t.Errorf("quality.pass = %+v, want publish", tr)
	}
	if tr := on("quality", "fail"); tr.Kind != workflow.TGate || tr.Target != "quality-failed" {
		t.Errorf("quality.fail = %+v, want the gate quality-failed (which goes to fix)", tr)
	}
	var toFix bool
	for _, e := range wf.Step("quality-failed").On {
		if e.Outcome == "fix" && e.T.Target == "fix" {
			toFix = true
		}
	}
	if !toFix {
		t.Error("quality-failed has no fix transition to the fix step")
	}
	if tr := on("publish", "updated"); tr.Target != "ci-decide" {
		t.Errorf("publish.updated = %+v, want ci-decide", tr)
	}
	if tr := on("ci", "green"); tr.Target != "ci-head" {
		t.Errorf("ci.green = %+v, want ci-head (then linux-ci)", tr)
	}
	if tr := on("linux-ci", "not_needed"); tr.Target != "review" {
		t.Errorf("linux-ci.not_needed = %+v, want review (the land-ci・sync-ci steps are gone from the built-in flows)", tr)
	}
	// respond の後（pushed 〜 review）に、レビューのステップ（self-review）への遷移は無い。
	for _, step := range []string{"respond", "quality", "publish", "ci", "linux-ci"} {
		for _, e := range wf.Step(step).On {
			if e.T != nil && e.T.Target == "self-review" {
				t.Errorf("%s.%s goes to self-review", step, e.Outcome)
			}
		}
	}
}

// AC-46e6751b・AC-beb278aa: respond を起動した claude に渡る定義は、pr-comment-classifier と claim-advocate の 2 つだけ。
// 起動のときに渡す定義は指示文の @名前 から選ぶので、拾った名前と、その名前の定義がシステムに在って読めることを確かめる。
func TestTicketV2RespondPassesExactlyTheClassifierAndTheAdvocate(t *testing.T) {
	want := []string{"claim-advocate", "pr-comment-classifier"}
	if got := mentionNames(t, "ticket-v2-respond.md"); !slices.Equal(got, want) {
		t.Fatalf("ticket-v2-respond.md mentions %v, want %v", got, want)
	}
	var defs []workflow.AgentDef
	for _, name := range want {
		data, err := fs.ReadFile(assets.FS, agentFile(name))
		if err != nil {
			t.Fatalf("no definition for @%s: %v", name, err)
		}
		def, ps := workflow.ParseAgentDef(name, data)
		if len(ps) != 0 {
			t.Fatalf("%s: %v", name, ps)
		}
		defs = append(defs, def)
	}
	v, err := workflow.BuildAgentsJSON(defs)
	if err != nil {
		t.Fatal(err)
	}
	if workflow.AgentsArgTooLong(v) {
		t.Errorf("the --agents value is %d bytes (limit %d)", len(v), workflow.AgentsArgMaxLen)
	}
}
