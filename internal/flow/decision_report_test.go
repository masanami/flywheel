package flow

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

const decisionReport = "対象外の画面に同種の競合があります。\n案A: 同じ修正に含める。\n案B: 別タスクにする。\n推奨: 案A。再発を防げるため。"

func deviationOutput(report string) map[string]any {
	return map[string]any{"outcome": "deviation", "pr_title": "fix: 修正", "summary": "判断待ち",
		"behaviors": []map[string]string{}, "unverified": []string{}, "cross_repo_attestation": "", "deviation_report": report}
}

// 実物のフローを偽のモデルの構造化出力で走らせ、status の契約に報告が届くことと操作の閉集合を確かめる。
// Codex の版でも Claude へ置き換えず、偽の App Server と通信する。
func TestDesignDeviationCarriesTheCurrentReportAcrossBuiltins(t *testing.T) {
	for _, name := range []string{"ticket", "ticket-light", "ticket-light-codex", "ticket-light-codex-claude-review"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "5.4.0")
			env, out, errb := f.env()
			inputs := []string{"issue=42"}
			switch name {
			case "ticket":
				f.respond(2, claudeStructured(deviationOutput(decisionReport), 1))
			case "ticket-light":
				f.respond(1, claudeStructured(deviationOutput(decisionReport), 1))
			default:
				env.PrimaryEngine = "codex"
				fakeCodexDecisionOutput(t, f, deviationOutput(decisionReport))
			}
			code := Start(env, StartOptions{Name: name, Inputs: inputs, PermissionMode: "auto", DelegatedRun: "R-start"})
			d := decodeDoc(t, out.String())
			if code != ExitOK || d.RunID == nil {
				t.Fatalf("start: %d %s (%s)", code, errb.String(), d.Summary)
			}
			id := *d.RunID
			waiting := f.waitState(id, "waiting")
			f.waitRunnerExit(id)
			a := waiting.RequestedAction
			assertDecisionAction(t, a, decisionReport, []string{"follow-decision", "abort"})
			if !strings.Contains(a.Text, "添え書き") {
				t.Errorf("does not explain how to submit a decision: %s", a.Text)
			}
			if got := f.load(id).Unit(mainUnit).Gate.Detail; got != decisionReport {
				t.Errorf("persisted detail = %q", got)
			}
		})
	}
}

func assertDecisionAction(t *testing.T, a *requestedAction, report string, inputs []string) {
	t.Helper()
	if a == nil || a.Kind != "approve" || a.Decider != "human" || a.ResolvableBy != "terminal" || !slices.Equal(a.Options, inputs) {
		t.Fatalf("changed authority or choices: %+v", a)
	}
	for _, line := range strings.Split(report, "\n") {
		i := strings.Index(a.Text, line)
		if i < 0 || i >= strings.Index(a.Text, "[gate ") {
			t.Errorf("report must precede gate identifiers: %q in %q", line, a.Text)
		}
	}
}

func fakeCodexDecisionOutput(t *testing.T, f *fixture, v any) {
	t.Helper()
	reply := map[string]any{"method": "item/completed", "params": map[string]any{
		"threadId": "thread-test", "turnId": "test-turn", "item": map[string]any{"type": "agentMessage", "phase": "final_answer"},
	}}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	reply["params"].(map[string]any)["item"].(map[string]any)["text"] = string(data)
	message, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(f.root, "codex-response.json")
	writeFile(t, p, string(message)+"\n", 0600)
	t.Setenv("FAKE_CODEX_DECISION_RESPONSE", p)
	bin := filepath.Join(f.bin, "codex")
	writeFile(t, bin, `#!/bin/sh
set -eu
`+fakeCodexHandshake+`
read -r thread
printf '{"id":%s,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol"}}\n' $((2+fence))
read -r turn
printf '{"id":%s,"result":{"turn":{"id":"test-turn","status":"inProgress"}}}\n' $((3+fence))
printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-test","turnId":"test-turn","tokenUsage":{"total":{"inputTokens":1000,"cachedInputTokens":0,"outputTokens":100,"reasoningOutputTokens":0,"totalTokens":1100}}}}'
cat "$FAKE_CODEX_DECISION_RESPONSE"
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-test","turn":{"id":"test-turn","status":"completed"}}}'
read -r finish
`, 0700)
	t.Setenv("FLYWHEEL_CODEX_BIN", bin)
}

func TestReviewHumanCarriesTheRespondReport(t *testing.T) {
	f := newFixture(t, "5.4.0")
	id := f.runToReview()
	f.respond(5, claudeStructured(map[string]any{"outcome": "needs_human", "summary": "判断待ち", "human_question": decisionReport}, 1))
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "respond", HasInput: true}); code != ExitOK {
		t.Fatalf("resume exit %d: %s", code, errOut)
	}
	waiting := f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	assertDecisionAction(t, waiting.RequestedAction, decisionReport, []string{"respond", "abort"})
}

func TestDesignDeviationMissingReportStillWaitsSafely(t *testing.T) {
	f, extra := newLightFixture(t)
	f.respond(1, claudeStructured(deviationOutput(""), 1))
	id := f.startLight(extra...)
	waiting := f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	a := waiting.RequestedAction
	if a == nil || a.Kind != "approve" || a.Decider != "human" || a.ResolvableBy != "terminal" || !slices.Equal(a.Options, []string{"follow-decision", "abort"}) {
		t.Fatalf("missing context must not change the gate: %+v", a)
	}
	assertMissingReportFallback(t, a.Text)
}

func assertMissingReportFallback(t *testing.T, text string) {
	t.Helper()
	if !hasLineWith(text, "報告を取れ", ".flywheel/flow/runs/<実行の識別>/", "flywheel flow status <実行の識別>", "続行しないで") {
		t.Errorf("no fallback when report is missing: %q", text)
	}
}

// 1 つの行が、すべての語をこの順に含むか。
func hasLineWith(text string, terms ...string) bool {
	return slices.ContainsFunc(strings.Split(text, "\n"), func(line string) bool {
		for _, term := range terms {
			_, rest, ok := strings.Cut(line, term)
			if !ok {
				return false
			}
			line = rest
		}
		return true
	})
}

var decisionFlows = []string{"ticket", "ticket-light", "ticket-codex", "ticket-light-codex",
	"ticket-codex-claude-review", "ticket-light-codex-claude-review"}

var reportHeadings = []string{"「対象の課題」", "「見つかった問題」", "「承認した計画との違い」", "「選べる操作ごとの結果」"}

func builtinWorkflow(t *testing.T, name string) *workflow.Workflow {
	t.Helper()
	data, err := fs.ReadFile(assets.FS, "workflows/"+name+".yaml")
	if err != nil {
		t.Fatal(err)
	}
	wf, err := workflow.Parse(name+".yaml", data)
	if err != nil {
		t.Fatal(err)
	}
	return wf
}

// 6 本の関門の文は、選択肢ごとの実際の遷移と、報告が空のときの確かめ先を示す。
func TestDecisionGatesExplainTheirChoices(t *testing.T) {
	for _, name := range decisionFlows {
		t.Run(name, func(t *testing.T) {
			wf := builtinWorkflow(t, name)
			deviation, review := wf.Step("design-deviation"), wf.Step("review-human")
			if deviation == nil || review == nil {
				t.Fatal("decision gates are missing")
			}
			if got := deviation.OnFor("follow-decision"); got == nil || got.Target != "fix" {
				t.Errorf("follow-decision no longer goes to fix: %+v", got)
			}
			if got := review.OnFor("respond"); got == nil || got.Target != "respond" {
				t.Errorf("respond no longer goes to respond: %+v", got)
			}
			for _, g := range []*workflow.Step{deviation, review} {
				if got := g.OnFor("abort"); got == nil || got.Kind != workflow.TFail {
					t.Errorf("%s: abort no longer fails the run: %+v", g.ID, got)
				}
				if !hasLineWith(g.RequestedAction, "- abort:", "中止", "失敗で終わ") {
					t.Errorf("%s does not explain abort: %q", g.ID, g.RequestedAction)
				}
				assertMissingReportFallback(t, g.RequestedAction)
			}
			if !hasLineWith(deviation.RequestedAction, "設計・要件・作業範囲", "人の判断が必要") {
				t.Errorf("design-deviation does not say why it stopped: %q", deviation.RequestedAction)
			}
			if !hasLineWith(deviation.RequestedAction, reportHeadings...) {
				t.Errorf("design-deviation does not point to the report headings: %q", deviation.RequestedAction)
			}
			if !hasLineWith(deviation.RequestedAction, "- follow-decision:", "添え書きを指示として", "修正（fix）のステップへ戻") ||
				!hasLineWith(deviation.RequestedAction, "どの案", "具体的な指示", "添え書き") {
				t.Errorf("design-deviation does not explain follow-decision: %q", deviation.RequestedAction)
			}
			if !hasLineWith(review.RequestedAction, "レビュー対応・統合", "人の判断が必要", "統合ブランチへマージできなかった") {
				t.Errorf("review-human does not say why it stopped: %q", review.RequestedAction)
			}
			if !hasLineWith(review.RequestedAction, "- respond:", "添え書きを渡して", "レビュー対応を続け") {
				t.Errorf("review-human does not explain respond: %q", review.RequestedAction)
			}
		})
	}
}

// 関門の報告を書くステップの指示文は、4 つの見出しをこの順で求め、選択肢ごとの結果と推奨を書かせる。
func TestDecisionReportPromptsRequireTheHeadings(t *testing.T) {
	routes := []struct{ outcome, gate, field, input string }{
		{"deviation", "design-deviation", "deviation_report", "`follow-decision`"},
		{"needs_human", "review-human", "human_question", "`respond`"},
	}
	seen := map[string]bool{}
	for _, name := range decisionFlows {
		for _, s := range builtinWorkflow(t, name).Steps {
			for _, r := range routes {
				to := s.OnFor(r.outcome)
				if s.Prompt == "" || to == nil || to.Target != r.gate || seen[s.Prompt] {
					continue
				}
				seen[s.Prompt] = true
				data, err := fs.ReadFile(assets.FS, "workflows/"+s.Prompt)
				if err != nil {
					t.Fatal(err)
				}
				p := string(data)
				if !hasLineWith(p, append([]string{"`" + r.field + "`", "日本語"}, reportHeadings...)...) {
					t.Errorf("%s does not require the Japanese headings of %s in order", s.Prompt, r.field)
				}
				if !hasLineWith(p, "「選べる操作ごとの結果」には", r.input, "`abort`", "選んだ後に起きること", "推奨") {
					t.Errorf("%s does not require the result of each choice", s.Prompt)
				}
				if strings.Contains(p, "選択肢・推奨") || strings.Contains(p, "選択肢と推奨") {
					t.Errorf("%s still asks for the old report form", s.Prompt)
				}
			}
		}
	}
	// implement・fix・self-review-fix（Claude・Codex × 標準・簡略）、respond 2 本、標準の Codex のレビュー 2 本。
	if len(seen) != 16 {
		t.Errorf("report prompts = %d, want 16: %v", len(seen), seen)
	}
}

// 実装時の報告とレビュー修正時の報告が同じ欄を使っても、実際に止まった修正の報告が選ばれる。
func TestSelfReviewFixCarriesItsOwnDecisionReport(t *testing.T) {
	f, extra := newLightFixture(t)
	impl := deviationOutput("以前の実装の報告")
	impl["outcome"] = "pass"
	f.respond(1, claudeStructured(impl, 1))
	f.respond(2, claudeStructured(reviewResult("findings"), 0.5))
	f.respond(3, claudeStructured(map[string]any{"outcome": "deviation", "summary": "直せない", "deviation_report": decisionReport}, 1))
	id := f.startLight(extra...)
	waiting := f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	assertDecisionAction(t, waiting.RequestedAction, decisionReport, []string{"follow-decision", "abort"})
	if strings.Contains(waiting.RequestedAction.Text, "以前の実装の報告") {
		t.Fatalf("unrelated report = %q", waiting.RequestedAction.Text)
	}
}

// レビューへの回答ではなく統合ステップで止まった場合は、統合ステップの報告が判断材料になる。
func TestMergeBlockedCarriesTheMergeReport(t *testing.T) {
	f := newFixture(t, "5.4.0")
	d, errOut, code := f.start("uses_integration=true", "challenge_id=C-1")
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start exit %d: %s (%s)", code, errOut, d.Summary)
	}
	id := *d.RunID
	first := f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	if first.RequestedAction == nil || first.RequestedAction.Kind != "review" {
		t.Fatalf("not at review: %+v", first)
	}
	f.respond(5, claudeStructured(map[string]any{"outcome": "blocked", "summary": decisionReport}, 1))
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "ready", HasInput: true}); code != ExitOK {
		t.Fatalf("resume exit %d: %s", code, errOut)
	}
	waiting := f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	assertDecisionAction(t, waiting.RequestedAction, decisionReport, []string{"respond", "abort"})
	// 組み込みの ticket の起動で、gh pr merge を拒否しないのは merge ステップ（allow_pr_merge: true）だけ。既定ブランチへの push はどれも拒否する。
	assertDenied(t, "merge", f.claudeArgvForStep(id, "merge"), false)
	for _, step := range []string{"analyze", "implement", "self-review", "commit"} {
		assertDenied(t, step, f.claudeArgvForStep(id, step), true)
	}
}
