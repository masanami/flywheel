package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// システムの ticket-light-v2（簡易フローの新しい定義。flywheel#1932）を、偽の claude の応答で確かめる。
// 呼び出しの順は、実装・レビュー・（直し・直しの後の確かめ）・コミット。応答は呼び出しの番号で並べる。
// Codex のレビューと、使えないときの Claude のレビュー役への代え方は、レビューのステップのプロンプトの中で行う
// （プロンプトの文面は assets の試験が確かめる）。ここでは、その結果（どの目で見たか・代えた理由）を返した実行の進み方を確かめる。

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
func newLightV2Fixture(t *testing.T, afterImplement ...string) (*fixture, []string) {
	t.Helper()
	f := newV2Fixture(t, append([]string{claudeStructured(implementPass, 2.0)}, afterImplement...)...)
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

// Codex が使えるとき: Codex の指摘 → 直し 1 回 → 直しの後の確かめ → コミット → レビュー待ち。
// レビューのステップの 1 回目は新しいプロンプトで起動し、Claude のレビュー役の名前（代えるとき用）を受け取る。
// どの目で見たか（codex）は、実行の記録のステップの出力に残る。
func TestTicketLightV2CodexFindingsAreFixedOnceAndTheRunGoesOn(t *testing.T) {
	f, extra := newLightV2Fixture(t,
		claudeStructured(lightV2Review("findings", "codex", "complete", ""), 0.5),
		fixPass(),
		claudeStructured(lightV2Review("clean", "recheck", "skipped", ""), 0.3),
		commitOK())
	id := lightV2ToReview(t, f, extra)

	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "implement:pass→self-review", "self-review:findings→self-review-fix", "self-review-fix:pass→self-review",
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
	prompt, attempt, inputs := f.promptData(2)
	if !strings.Contains(prompt, "ticket-light-v2: レビュー") || attempt != 1 {
		t.Errorf("call 2 is not the first run of the ticket-light-v2 review step (attempt %v)", attempt)
	}
	if inputs["reviewers"] != "claude-harness:code-reviewer,claude-harness:design-reviewer" || inputs["fix_threshold"] != "medium" {
		t.Errorf("review inputs = %v", inputs)
	}
	if _, attempt, _ := f.promptData(4); attempt != 2 {
		t.Errorf("call 4 (the recheck) has attempt %v, want 2", attempt)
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

// Codex が使えないとき: レビューのステップは Claude のレビュー役に代えた結果を返し、実行は失敗せずにレビュー待ちまで進む。
// どの目で見たか（claude）と代えた理由は実行の記録のステップの出力に残り、未検証の事項として PR の本文にも載る。
func TestTicketLightV2CodexUnavailableFallsBackWithoutFailing(t *testing.T) {
	const reason = "codex_usage_limit: codex exec failed: usage limit reached"
	review := lightV2Review("clean", "claude", "failed", reason)
	review["unverified"] = []string{"Codex のレビューは完了しなかった: " + reason + "。Claude のレビュー役で代えた"}
	f, extra := newLightV2Fixture(t, claudeStructured(review, 0.5), commitOK())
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
		claudeStructured(lightV2Review("findings", "claude", "failed", "codex: command not found"), 0.5),
		fixPass(),
		claudeStructured(lightV2Review("clean", "recheck", "skipped", ""), 0.3),
		commitOK())
	id := lightV2ToReview(t, f, extra)
	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "self-review:findings→self-review-fix", "self-review-fix:pass→self-review", "self-review:clean→commit")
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
