package flow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// システムの ticket-light-v2（簡易フローの新しい定義。flywheel#1932）を、偽の claude と偽の codex の応答で確かめる。
// claude の呼び出しの順は、実装・レビュー・（直し・直しの後の確かめ）・コミット。応答は呼び出しの番号で並べる。
// Codex のレビューは、実装の後の codex-review のステップが偽の codex を 1 回起動して行い、その結果が遷移でレビューのステップへ渡る。
// 使えないときに Claude のレビュー役へ代えるのは、レビューのステップのプロンプトの中（文面は assets の試験が確かめる）。
// ここでは、Codex の結果がレビューのステップへ渡ることと、その結果（どの目で見たか・代えた理由）を返した実行の進み方を確かめる。

// lightV2CodexReport は偽の codex が返すレビューの報告（JSON の文字列）。
const lightV2CodexReport = `{"findings":[{"file":"README.md","line":1,"severity":"medium","claim":"typo","evidence":"widget"}],"unverified":[]}`

// installLightV2Codex は偽の codex を置く。mode は ok（報告を返す）・incomplete（最後まで行えなかったと返す）・garbage（型に合わない出力を返す）・
// error（起動してすぐ 0 以外で終わる）・hang（ターンを始めた後、何も返さずに居座る）。
// レビューのために起動された回数（フックの信頼の確かめだけで終わる起動は数えない）は codexCalls で読む。
func installLightV2Codex(t *testing.T, f *fixture, mode string) {
	t.Helper()
	dir := filepath.Join(f.root, "codex-light-v2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{"outcome": "reviewed", "summary": "1 件", "report": lightV2CodexReport}
	switch mode {
	case "incomplete":
		out = map[string]any{"outcome": "incomplete", "summary": "差分を読めなかった", "report": `{"findings":[],"unverified":["差分を読めなかった"]}`}
	case "garbage":
		out = map[string]any{"outcome": "clean"}
	}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := json.Marshal(map[string]any{"method": "item/completed", "params": map[string]any{
		"threadId": "thread-1", "turnId": "test-turn", "item": map[string]any{"type": "agentMessage", "phase": "final_answer", "text": string(data)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "answer.json"), string(frame)+"\n", 0o600)
	f.setToolEnv("FAKE_CODEX_LIGHT_V2_DIR", dir)
	f.setToolEnv("FAKE_CODEX_LIGHT_V2_MODE", mode)
	f.installCodex(`#!/bin/sh
set -eu
dir="$FAKE_CODEX_LIGHT_V2_DIR"
count() { n=$(( $(cat "$dir/count" 2>/dev/null || echo 0) + 1 )); echo "$n" > "$dir/count"; }
case "$FAKE_CODEX_LIGHT_V2_MODE" in
  error) count; echo "codex: usage limit reached" >&2; exit 7 ;;
esac
` + fakeCodexHandshake + `
count
read -r thread
printf '{"id":%s,"result":{"thread":{"id":"thread-1"},"model":"gpt-6.2-sol"}}\n' $((2+fence))
read -r turn
printf '{"id":%s,"result":{"turn":{"id":"test-turn","status":"inProgress"}}}\n' $((3+fence))
if [ "$FAKE_CODEX_LIGHT_V2_MODE" = hang ]; then exec sleep 600; fi
printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-1","turnId":"test-turn","tokenUsage":{"total":{"inputTokens":1000,"cachedInputTokens":0,"outputTokens":100,"reasoningOutputTokens":0,"totalTokens":1100}}}}\n'
cat "$dir/answer.json"
printf '{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"test-turn","status":"completed"}}}\n'
read -r finish
`)
}

// codexCalls は偽の codex がレビューのために起動された回数。
func (f *fixture) codexCalls() int {
	b, _ := os.ReadFile(filepath.Join(f.root, "codex-light-v2", "count"))
	n := 0
	_, _ = fmt.Sscan(strings.TrimSpace(string(b)), &n)
	return n
}

// lightV2Review はレビューのステップの出力。reviewedBy は codex・claude・recheck。
func lightV2Review(outcome, reviewedBy, codex, reason string) map[string]any {
	r := reviewResult(outcome)
	r["reviewed_by"], r["codex_review"], r["fallback_reason"] = reviewedBy, codex, reason
	for _, f := range r["findings"].([]map[string]any) {
		f["source"] = reviewedBy
	}
	return r
}

// newLightV2Fixture は応答を 1 番（実装）から並べ直す（残りの応答は消す。想定より多く呼ばれると、応答が無くて失敗する）。
// 偽の codex は、指摘 1 件の報告を返す（ほかの返し方は installLightV2Codex で置き直す）。
func newLightV2Fixture(t *testing.T, afterImplement ...string) (*fixture, []string) {
	t.Helper()
	f := newV2Fixture(t, append([]string{claudeStructured(implementPass, 2.0)}, afterImplement...)...)
	installLightV2Codex(t, f, "ok")
	f.branch = "feature/task-12-light"
	taskFile := filepath.Join(f.root, "task.md")
	writeFile(t, taskFile, "# task\nwidget を足す\n", 0o644)
	return f, []string{"task_file=" + taskFile, "task_id=T-12"}
}

// lightV2ToReview は ticket-light-v2 を始め、レビュー待ちまで進める。
func lightV2ToReview(t *testing.T, f *fixture, extra []string) string {
	t.Helper()
	id := f.startV2Named("ticket-light-v2", extra...)
	w := waitEnd(f, id)
	if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "review" {
		t.Fatalf("state %s (%s), want waiting at review", w.State, w.Summary)
	}
	f.waitRunnerExit(id)
	return id
}

// reviewOutputs は、レビューのステップ（self-review）の終わった実行の出力を、実行の記録から順に読む。
func (f *fixture) reviewOutputs(id string) []map[string]any {
	f.t.Helper()
	events, _, err := runstate.ReadEvents(filepath.Join(runsDir(f.ws), id, runstate.EventsFile))
	if err != nil {
		f.t.Fatal(err)
	}
	var out []map[string]any
	for _, ev := range events {
		if ev.Type != runstate.EvStepFinished || ev.StepFinished.Step != "self-review" {
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal(ev.StepFinished.Output, &doc); err != nil {
			f.t.Fatalf("self-review output: %v\n%s", err, ev.StepFinished.Output)
		}
		out = append(out, doc)
	}
	return out
}

// promptData は n 回目の claude の呼び出しのプロンプトに添えたデータ（harness と inputs）を読む。
func (f *fixture) promptData(n int) (prompt string, attempt float64, inputs map[string]any) {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.fdir, "calls", fmt.Sprint(n)+".stdin"))
	if err != nil {
		f.t.Fatal(err)
	}
	prompt = string(raw)
	i := strings.LastIndex(prompt, "```json\n")
	j := strings.LastIndex(prompt, "\n```")
	if i < 0 || j < i {
		f.t.Fatalf("call %d has no data block:\n%s", n, prompt)
	}
	var data struct {
		Harness struct {
			Step    string  `json:"step"`
			Attempt float64 `json:"attempt"`
		} `json:"harness"`
		Inputs map[string]any `json:"inputs"`
	}
	if err := json.Unmarshal([]byte(prompt[i+len("```json\n"):j]), &data); err != nil {
		f.t.Fatalf("call %d data block: %v", n, err)
	}
	return prompt, data.Harness.Attempt, data.Inputs
}

// 受入基準「新しい定義がシステムのフローとして読め、定義の検査を通る」: ticket-light-v2 はシステムのフローの一覧に在り、flow check を通る。
// ほかのシステムの定義も、この変更の後に flow check を通る。
func TestTicketLightV2BuiltinPassesCheck(t *testing.T) {
	f := newFixture(t, "5.3.0")
	names := embeddedNames()
	if !slices.Contains(names, "ticket-light-v2") {
		t.Fatalf("ticket-light-v2 is not among the builtin names %v", names)
	}
	env, out, errb := f.env()
	if code := Check(env, CheckOptions{Names: []string{"ticket-light-v2"}, JSON: true}); code != ExitOK {
		t.Fatalf("check ticket-light-v2 exit %d\n%s\n%s", code, out, errb)
	}
	var doc checkDoc
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Definitions) != 1 || !doc.Definitions[0].OK || doc.Definitions[0].Source != runstate.DefinitionBuiltin {
		t.Fatalf("ticket-light-v2 is not a passing builtin: %+v", doc.Definitions)
	}
	for _, name := range names {
		env, out, errb = f.env()
		if code := Check(env, CheckOptions{Names: []string{name}}); code != ExitOK {
			t.Errorf("check %s exit %d\n%s\n%s", name, code, out, errb)
		}
	}
	if got := listed(t, f.listFlows(), "ticket-light-v2")["display_name"]; got != "ticket-light-v2" {
		t.Errorf("list: display_name = %v", got)
	}
}

// Codex が使えるとき: Codex のレビュー（1 回）→ その指摘をレビューのステップが返す → 直し 1 回 → 直しの後の確かめ → コミット → レビュー待ち。
// レビューのステップの 1 回目は、Codex の結果（complete）と報告を受け取る。直しの後の 2 回目は skipped を受け取り、Codex はもう起動されない。
// どの目で見たか（codex）は、実行の記録のステップの出力に残る。
func TestTicketLightV2CodexFindingsAreFixedOnceAndTheRunGoesOn(t *testing.T) {
	f, extra := newLightV2Fixture(t,
		claudeStructured(lightV2Review("findings", "codex", "complete", ""), 0.5),
		fixPass(),
		claudeStructured(lightV2Review("clean", "recheck", "skipped", ""), 0.3),
		commitOK())
	id := lightV2ToReview(t, f, extra)

	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "implement:pass→codex-review", "codex-review:reviewed→self-review", "self-review:findings→self-review-fix", "self-review-fix:pass→self-review",
		"self-review:clean→commit", "quality:pass→publish")
	if n := f.count("self-review-fix", l.started); n != 1 {
		t.Errorf("self-review-fix started %d times, want 1: %v", n, l.started)
	}
	if n := f.calls(); n != 5 {
		t.Errorf("claude was started %d times, want 5 (implement, review, fix, recheck, commit)", n)
	}
	outs := f.reviewOutputs(id)
	if len(outs) != 2 || outs[0]["reviewed_by"] != "codex" || outs[0]["codex_review"] != "complete" || outs[0]["fallback_reason"] != "" || outs[1]["reviewed_by"] != "recheck" {
		t.Errorf("review outputs in the run record = %v", outs)
	}
	if n := f.codexCalls(); n != 1 {
		t.Errorf("codex was started %d times, want 1 (not again after the fix)", n)
	}
	if n := f.count("codex-review", l.started); n != 1 {
		t.Errorf("codex-review started %d times, want 1: %v", n, l.started)
	}
	prompt, _, inputs := f.promptData(2)
	if !strings.Contains(prompt, "ticket-light-v2: レビュー") {
		t.Errorf("call 2 is not the ticket-light-v2 review step")
	}
	if inputs["codex"] != "complete" || inputs["codex_report"] != lightV2CodexReport || inputs["fix_threshold"] != "medium" || inputs["reviewers"] != nil {
		t.Errorf("review inputs = %v", inputs)
	}
	if _, _, inputs := f.promptData(4); inputs["codex"] != "skipped" || inputs["codex_report"] != "" {
		t.Errorf("call 4 (the recheck) inputs = %v, want codex skipped", inputs)
	}
	if _, _, inputs := f.promptData(3); inputs["findings"] == nil {
		t.Errorf("the fix step did not receive the findings: %v", inputs)
	}
	if body := f.prBody(); !strings.Contains(body, "残指摘（全 0 件）") {
		t.Errorf("PR body:\n%s", body)
	}
}

// 直しは 1 回まで。直しの後の確かめで指摘が残れば、もう直しへは戻らず、残った指摘を PR に載せて進む。
func TestTicketLightV2ResidualFindingsGoToThePRAfterOneFix(t *testing.T) {
	f, extra := newLightV2Fixture(t,
		claudeStructured(lightV2Review("findings", "codex", "complete", ""), 0.5),
		fixPass(),
		claudeStructured(lightV2Review("findings", "recheck", "skipped", ""), 0.3),
		commitOK())
	id := lightV2ToReview(t, f, extra)
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "self-review:findings→self-review-fix", "self-review:findings→commit")
	if n := f.count("self-review-fix", l.started); n != 1 {
		t.Errorf("self-review-fix started %d times, want 1: %v", n, l.started)
	}
	if body := f.prBody(); !strings.Contains(body, "残指摘（全 1 件）") || !strings.Contains(body, "typo") {
		t.Errorf("the PR body does not carry the residual finding:\n%s", body)
	}
}

// Codex のレビューのステップが、0 以外で終わる（step_error）・型に合わない出力を返す（invalid_output）・最後まで行えなかったと返す（incomplete）・
// 時間切れになる（step_timeout）のどれでも、実行は失敗せずにレビューのステップへ進み、レビューのステップは Codex が使えなかったこと（その結果の名前）を受け取る。
// 時間切れは、システムの定義をワークスペースへ写して codex-review の時間の上限だけを短くした定義で確かめる（行き先はシステムの定義のまま）。
func TestTicketLightV2CodexReviewThatDoesNotCompleteStillReachesTheReviewStep(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ mode, outcome, report string }{
		{"error", "step_error", ""},
		{"garbage", "invalid_output", ""},
		{"incomplete", "incomplete", `{"findings":[],"unverified":["差分を読めなかった"]}`},
		{"hang", "step_timeout", ""},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			t.Parallel()
			reason := "Codex のステップが完了しなかった（結果: " + tc.outcome + "）"
			review := lightV2Review("clean", "claude", "failed", reason)
			review["unverified"] = []string{"Codex のレビューは完了しなかった: " + reason + "。Claude のレビュー役で代えた"}
			f, extra := newLightV2Fixture(t, claudeStructured(review, 0.5), commitOK())
			installLightV2Codex(t, f, tc.mode)
			if tc.mode == "hang" {
				var out, errb bytes.Buffer
				if code := Export(Env{Workspace: f.ws, Stdout: &out, Stderr: &errb}, "ticket-light-v2"); code != ExitOK {
					t.Fatalf("export exit %d: %s", code, errb.String())
				}
				dst := filepath.Join(FlowsDir(f.ws), "ticket-light-v2.yaml")
				b, err := os.ReadFile(dst)
				if err != nil {
					t.Fatal(err)
				}
				const before = "    output: schemas/ticket-light-v2-codex-review-result.json\n    budget_usd: 8\n    timeout: 30m\n"
				if strings.Count(string(b), before) != 1 {
					t.Fatal("the codex-review timeout line of ticket-light-v2.yaml was not found")
				}
				writeFile(t, dst, strings.Replace(string(b), before, strings.Replace(before, "timeout: 30m", "timeout: 1s", 1), 1), 0o644)
			}
			id := lightV2ToReview(t, f, extra)
			if st := f.load(id); st.Status == runstate.StatusFailed {
				t.Fatalf("the run failed: %s", st.Reason)
			}
			l := f.lightEvents(id)
			mustContainAll(t, strings.Join(l.all, " "), "implement:pass→codex-review", "codex-review:"+tc.outcome+"→self-review", "self-review:clean→commit")
			if n := f.codexCalls(); n != 1 {
				t.Errorf("codex was started %d times, want 1", n)
			}
			if _, _, inputs := f.promptData(2); inputs["codex"] != tc.outcome || inputs["codex_report"] != tc.report {
				t.Errorf("review inputs = %v, want codex %s", inputs, tc.outcome)
			}
			if outs := f.reviewOutputs(id); len(outs) != 1 || outs[0]["reviewed_by"] != "claude" || outs[0]["fallback_reason"] != reason {
				t.Errorf("review outputs in the run record = %v", outs)
			}
		})
	}
}

// Codex が使えないとき: レビューのステップは Claude のレビュー役に代えた結果を返し、実行は失敗せずにレビュー待ちまで進む。
// どの目で見たか（claude）と代えた理由は実行の記録のステップの出力に残り、未検証の事項として PR の本文にも載る。
func TestTicketLightV2CodexUnavailableFallsBackWithoutFailing(t *testing.T) {
	const reason = "Codex のステップが完了しなかった（結果: step_error）"
	review := lightV2Review("clean", "claude", "failed", reason)
	review["unverified"] = []string{"Codex のレビューは完了しなかった: " + reason + "。Claude のレビュー役で代えた"}
	f, extra := newLightV2Fixture(t, claudeStructured(review, 0.5), commitOK())
	installLightV2Codex(t, f, "error")
	id := lightV2ToReview(t, f, extra)

	st := f.load(id)
	if st.Status == runstate.StatusFailed {
		t.Fatalf("the run failed: %s", st.Reason)
	}
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "self-review:clean→commit")
	if slices.Contains(l.started, "self-review-fix") {
		t.Errorf("the fix step ran without findings: %v", l.started)
	}
	if n := f.count("self-review", l.started); n != 1 {
		t.Errorf("the review step started %d times, want 1 (one review, not Codex and Claude side by side as two steps)", n)
	}
	outs := f.reviewOutputs(id)
	if len(outs) != 1 || outs[0]["reviewed_by"] != "claude" || outs[0]["fallback_reason"] != reason || outs[0]["codex_review"] != "failed" {
		t.Errorf("review outputs in the run record = %v", outs)
	}
	// 代える先の Claude のレビュー役（@code-reviewer・@design-reviewer）の定義は、flywheel がレビューのステップの起動に渡す。
	agents := agentsOf(t, f.claudeArgvForStep(id, "self-review"))
	if agents["code-reviewer"].Prompt == "" || agents["design-reviewer"].Prompt == "" || len(agents) != 2 {
		t.Errorf("the review step was not started with the two reviewer definitions: %v", agents)
	}
	if body := f.prBody(); !strings.Contains(body, "Codex のレビューは完了しなかった") {
		t.Errorf("the PR body does not carry the fallback:\n%s", body)
	}
	if w := f.reviewWait(id); w.Facts["self_review"] != "complete" {
		t.Errorf("facts.self_review = %q, want complete", w.Facts["self_review"])
	}
}

// Codex が使えないときの Claude のレビュー役の指摘も、直し 1 回の道を通る（代えた後も道は同じ）。
func TestTicketLightV2FallbackFindingsAreFixedOnce(t *testing.T) {
	f, extra := newLightV2Fixture(t,
		claudeStructured(lightV2Review("findings", "claude", "failed", "Codex のステップが完了しなかった（結果: step_error）"), 0.5),
		fixPass(),
		claudeStructured(lightV2Review("clean", "recheck", "skipped", ""), 0.3),
		commitOK())
	installLightV2Codex(t, f, "error")
	id := lightV2ToReview(t, f, extra)
	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "codex-review:step_error→self-review", "self-review:findings→self-review-fix", "self-review-fix:pass→self-review", "self-review:clean→commit")
	if n := f.codexCalls(); n != 1 {
		t.Errorf("codex was started %d times, want 1 (not again after the fix)", n)
	}
}

// どの目で見たかを返さないレビューの出力（ticket-light の型の出力）は、型に合わない出力になり、先へ進まない。
func TestTicketLightV2ReviewOutputWithoutTheReviewerIsInvalid(t *testing.T) {
	f, extra := newLightV2Fixture(t, claudeStructured(reviewResult("clean"), 0.5))
	id := f.startV2Named("ticket-light-v2", extra...)
	w := waitEnd(f, id)
	if w.State != "failed" || !strings.Contains(w.Summary, "invalid_output") {
		t.Fatalf("state %s (%s), want failed with invalid_output", w.State, w.Summary)
	}
}

// レビュー待ちで land を受けた後は、マージ前の確かめ（merge-review）を通らず、claude も起動せずに、機械の確かめ（land）だけで入れる。
func TestTicketLightV2LandGoesInWithoutTheMergeReview(t *testing.T) {
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	id := lightV2ToReview(t, f, extra)
	head := f.originHead()
	f.setPR("OPEN", head, "")
	f.ghFile("merge.then", `{"state":"MERGED","headRefOid":"`+head+`","baseRefName":"main","mergeCommit":{"oid":"squashed0000000000000000000000000000000000"},"isDraft":false}`)
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head}); code != ExitOK {
		t.Fatalf("resume exit %d\n%s", code, errOut)
	}
	f.waitState(id, "succeeded")
	if n := f.merges(); n != 1 {
		t.Errorf("gh pr merge was called %d times, want exactly 1", n)
	}
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "review:land→land", "land:landed→cleanup")
	for _, s := range []string{"merge-review", "merge", "merge-route"} {
		if slices.Contains(l.started, s) {
			t.Errorf("step %s was started: %v", s, l.started)
		}
	}
	if n := f.calls(); n != 3 {
		t.Errorf("claude was started %d times, want 3 (no llm step after the review wait)", n)
	}
}

// 承認した先頭と PR の先頭が違えば入れず、レビュー待ちへ戻る。承認の先頭を添えない land も入れない。
// ready は宛先へ入れるステップへ進まず、PR の実状態を確かめる待ちで止まる。
func TestTicketLightV2DoesNotLandAnUnapprovedHead(t *testing.T) {
	for name, approved := range map[string]string{"another head": strings.Repeat("a", 40), "no approved head": ""} {
		t.Run(name, func(t *testing.T) {
			f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
			id := lightV2ToReview(t, f, extra)
			f.setPR("OPEN", f.originHead(), "")
			_, _, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: approved})
			if approved != "" {
				if code != ExitOK {
					t.Fatalf("resume exit %d", code)
				}
				f.reviewWait(id)
				mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "land:mismatch→review")
			}
			f.waitRunnerExit(id)
			if n := f.merges(); n != 0 {
				t.Errorf("gh pr merge was called %d times though the approved head did not match", n)
			}
			if st := f.load(id); st.Status == runstate.StatusSucceeded {
				t.Errorf("the run succeeded without an approved head")
			}
		})
	}
	t.Run("ready", func(t *testing.T) {
		f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
		id := lightV2ToReview(t, f, extra)
		f.setPR("OPEN", f.originHead(), "")
		if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "ready", HasInput: true}); code != ExitOK {
			t.Fatalf("resume exit %d\n%s", code, errOut)
		}
		f.waitGate(id, "human-merge")
		f.waitRunnerExit(id)
		if n := f.merges(); n != 0 {
			t.Errorf("gh pr merge was called %d times on ready", n)
		}
		if n := f.calls(); n != 3 {
			t.Errorf("claude was started %d times, want 3 (ready starts no llm step)", n)
		}
	})
}
