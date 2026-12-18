package flow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// 重い実装（impl-heavy・impl-heavy-codex）のレビューを強めた点（S6 の 5 件目。docs/features/ticket-v2.md の「レビューを強める点（S6）」）。
// 本物の AI は動かさないので、指示文の決まりは文面で、実行の道は偽の claude・codex で確かめる。

func readWorkflowAsset(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("assets", "files", "workflows", rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mustHaveAll(t *testing.T, what, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("%s lacks %q", what, w)
		}
	}
}

func mustHaveNone(t *testing.T, what, text string, bans ...string) {
	t.Helper()
	for _, b := range bans {
		if strings.Contains(text, b) {
			t.Errorf("%s still has %q", what, b)
		}
	}
}

// AC-07ef8569・AC-a92c79cb・AC-8676a5ba（impl-heavy）: 毎回の Codex・疑う対象は medium 以上・low は全件を residual_findings に載せて理由を書く。
func TestImplHeavySelfReviewPromptRunsCodexEveryRoundAndVerifiesOnlyMediumAndAbove(t *testing.T) {
	t.Parallel()
	p := readWorkflowAsset(t, "prompts/ticket-v2-self-review.md")
	mustHaveAll(t, "ticket-v2-self-review.md", p,
		"このステップが動くたびに", "`inputs.codex_review` が `on`",
		"重さが `medium` 以上", "渡す指摘が 0 件なら呼ばない", "Codex の指摘は渡さない",
		"軽い指摘（`low`）は疑わず、直すべき指摘にもせず、`residual_findings` に全件載せる", "軽い指摘なので疑う役に渡していない",
		"対応表だけの食い違い。差分の試験は基準を確かめている")
	mustHaveNone(t, "ticket-v2-self-review.md", p, "`harness.attempt` が 1", "`skipped`", "2 回目以降は走らせず")
	// Codex が完了しなかったときの扱いは変えない。
	mustHaveAll(t, "ticket-v2-self-review.md", p, "`unverified` に 1 件書く", "`outcome` を `incomplete` にしない")
}

// AC-a92c79cb・AC-8676a5ba（impl-heavy-codex）。peer-review の全件を返す決まりは変えない。
func TestImplHeavyCodexReviewPromptVerifiesOnlyMediumAndAbove(t *testing.T) {
	t.Parallel()
	p := readWorkflowAsset(t, "prompts/impl-heavy-codex-review.md")
	mustHaveAll(t, "impl-heavy-codex-review.md", p,
		"重さが `medium` 以上（`medium`・`high`）のものを 1 件ずつ",
		"軽い指摘（`low`）は疑わず、直すべき指摘にもせず、`residual_findings` に全件載せる", "軽い指摘なので疑う役に渡していない",
		"対応表だけの食い違い。差分の試験は基準を確かめている")
	pr := readWorkflowAsset(t, "prompts/impl-heavy-codex-peer-review.md")
	mustHaveNone(t, "impl-heavy-codex-peer-review.md", pr, "軽い指摘なので疑う役に渡していない")
}

// AC-9c304bd7・AC-f6f032a3（impl-heavy）: 1 回目が findings、直した後の 2 回目が codex_review: failed で未検証 1 件を返しても、
// 実行は止まらずに commit へ進み、PR の本文の「未検証」にその 1 件が載る。
func TestImplHeavyGoesOnWhenCodexFailsInTheReReviewAndTheReasonReachesThePRBody(t *testing.T) {
	t.Parallel()
	const reason = "Codex のレビューは完了しなかった: 利用の上限（再開できる時刻 03:00）"
	second := reviewResult("clean")
	second["codex_review"] = "failed"
	second["unverified"] = []string{reason}
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(),
		claudeStructured(reviewResult("findings"), 1.0), fixPass(),
		claudeStructured(second, 1.0), commitOK())
	id := f.startV2()
	f.reviewWait(id)
	if st := f.status(id); st.State != "waiting" {
		t.Fatalf("state = %q, want waiting (review)", st.State)
	}
	joined := strings.Join(f.lightEvents(id).all, " ")
	mustContainAll(t, joined, "self-review:findings→self-review-fix", "self-review-fix:pass→self-review", "self-review:clean→commit")
	body := f.prBody()
	if n := strings.Count(body, reason); n != 1 {
		t.Errorf("PR body has the unverified reason %d times, want 1:\n%s", n, body)
	}
	if !strings.Contains(body, "未検証") {
		t.Errorf("PR body has no 未検証 section:\n%s", body)
	}
}

// 両方の版の定義のコメントが fix_threshold を low に下げたときの扱いを書き、with・遷移・回数の上限は変えていない。
func TestImplHeavyDefinitionsWarnAboutLoweringFixThreshold(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"impl-heavy", "impl-heavy-codex"} {
		text := readWorkflowAsset(t, name+".yaml")
		var line string
		for _, l := range strings.Split(text, "\n") {
			if strings.Contains(l, "fix_threshold:") {
				line = l
			}
		}
		mustHaveAll(t, name+" fix_threshold", line, "fix_threshold: medium", "low に下げると", "疑", "直すべき指摘")
		var def struct {
			Steps map[string]struct {
				On map[string]any `yaml:"on"`
			} `yaml:"steps"`
		}
		if err := yaml.Unmarshal([]byte(text), &def); err != nil {
			t.Fatal(err)
		}
		if f, ok := def.Steps["self-review"].On["findings"].(map[string]any); !ok || f["limit"] != "self_review" || f["goto"] != "self-review-fix" {
			t.Errorf("%s: self-review findings edge changed: %v", name, def.Steps["self-review"].On["findings"])
		}
	}
}

// AC-996b3766（定義）: impl-heavy-codex の self-review へ入る道は peer-review の 3 つの結果だけ。直した後（self-review-fix・fix〔E2E あり・なし〕）は、
// peer-review か、peer-review へ進む e2e・e2e-route を必ず通る。
func TestImplHeavyCodexOnlyPeerReviewLeadsIntoSelfReview(t *testing.T) {
	t.Parallel()
	var def struct {
		Steps map[string]struct {
			On map[string]any `yaml:"on"`
		} `yaml:"steps"`
	}
	if err := yaml.Unmarshal([]byte(readWorkflowAsset(t, "impl-heavy-codex.yaml")), &def); err != nil {
		t.Fatal(err)
	}
	target := func(v any) string {
		switch x := v.(type) {
		case string:
			return x
		case map[string]any:
			g, _ := x["goto"].(string)
			return g
		}
		return ""
	}
	for step, s := range def.Steps {
		for outcome, v := range s.On {
			if target(v) == "self-review" && step != "peer-review" {
				t.Errorf("%s:%s goes straight to self-review", step, outcome)
			}
		}
	}
	for _, c := range [][2]string{{"self-review-fix", "pass"}, {"e2e", "pass"}, {"e2e-route", "no"}} {
		if got := target(def.Steps[c[0]].On[c[1]]); got != "peer-review" {
			t.Errorf("%s:%s goes to %q, want peer-review", c[0], c[1], got)
		}
	}
	if got := target(def.Steps["fix"].On["pass"]); got != "e2e-route" {
		t.Errorf("fix:pass goes to %q, want e2e-route (→ e2e or peer-review)", got)
	}
	if got := target(def.Steps["e2e-route"].On["yes"]); got != "e2e" {
		t.Errorf("e2e-route:yes goes to %q, want e2e", got)
	}
}

// AC-996b3766（実行）: E2E ありで、E2E の失敗を直した後も、レビューの直しの後も、self-review の前に毎回 peer-review が回る。
func TestImplHeavyCodexRunsPeerReviewBeforeEverySelfReviewAfterFixes(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.f.branch = v2Branch
	analyze := implHeavyCodexAnalyze()
	analyze["e2e_target"] = "yes"
	e2eFail := map[string]any{"outcome": "fail", "failure_summary": "保存で落ちる", "scenarios": []string{"保存"}, "traceability": "要件 ↔ 保存"}
	e2ePass := map[string]any{"outcome": "pass", "failure_summary": "", "scenarios": []string{"保存"}, "traceability": "要件 ↔ 保存"}
	peerOK := claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5)
	for i := 1; i <= 3; i++ {
		c.f.respond(i, peerOK)
	}
	seq := []map[string]any{analyze, implementResultV2(criteriaV2()), e2eFail, ticketFixPass(), e2ePass,
		implHeavyCodexReview("findings", "claude", "complete", ""), ticketFixPass(),
		implHeavyCodexReview("clean", "claude", "complete", ""), ticketCommitPass()}
	for i, r := range seq {
		c.respond(i+1, r)
	}
	id := c.start("impl-heavy")
	c.waitReview(id)
	joined := strings.Join(c.f.lightEvents(id).all, " ")
	mustContainAll(t, joined, "e2e:fail→fix", "fix:pass→e2e-route", "e2e:pass→peer-review", "peer-review:reviewed→self-review",
		"self-review:findings→self-review-fix", "self-review-fix:pass→peer-review", "self-review:clean→commit")
	if n := strings.Count(joined, "peer-review:reviewed→self-review"); n != 2 {
		t.Errorf("peer-review→self-review = %d times, want 2 (one per review): %s", n, joined)
	}
}
