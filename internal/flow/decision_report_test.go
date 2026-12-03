package flow

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r thread
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol"}}'
read -r turn
printf '%s\n' '{"id":3,"result":{"turn":{"id":"test-turn","status":"inProgress"}}}'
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
	if !strings.Contains(a.Text, "報告が表示されない場合") {
		t.Errorf("no fallback when report is missing: %q", a.Text)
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
	// 組み込みの ticket の起動で、gh pr merge を拒否しないのは merge ステップ（5 回目）だけ。既定ブランチへの push はどれも拒否する。
	for n := 1; n <= 5; n++ {
		argv := f.claudeArgv(n)
		if denied := slices.Contains(argv, "Bash(gh pr merge:*)"); denied == (n == 5) {
			t.Errorf("claude call %d: gh pr merge denied = %v", n, denied)
		}
		if !slices.Contains(argv, "Bash(git push * main)") {
			t.Errorf("claude call %d: pushing the default branch is not denied: %v", n, argv)
		}
	}
}
