package flow

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 重い実装（impl-heavy・impl-heavy-codex）を標準の実装とそろえた点（S6 の 1 件目。docs/features/ticket-v2.md）を、偽の claude・codex で確かめる。
// Issue の一部だけを扱う入力・形の崩れのやり直し・時間の上限・コミットの軽いモデル。

var implHeavyBoth = []string{"impl-heavy", "impl-heavy-codex"}

// 型に合わない出力（outcome が列挙の外）。
func invalidOutputV2() string { return claudeStructured(map[string]any{"outcome": "done"}, 0.1) }

func invalidOutputMap() map[string]any { return map[string]any{"outcome": "done"} }

// AC-6d7d7be1・AC-7b817974（impl-heavy）: keep_open_issue を渡して始められ、PR の本文は Closes で閉じずに Refs で参照する。渡さないときは Closes。
func TestImplHeavyKeepOpenIssueRefersToTheIssueInsteadOfClosingIt(t *testing.T) {
	t.Parallel()
	for _, keep := range []bool{true, false} {
		name := "without"
		if keep {
			name = "with"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
			var extra []string
			if keep {
				extra = []string{"keep_open_issue=42"}
			}
			id := f.startV2(extra...)
			f.reviewWait(id)
			assertRefsNotCloses(t, f.prBody(), keep)
		})
	}
}

// AC-6d7d7be1・AC-7b817974（impl-heavy-codex）。
func TestImplHeavyCodexKeepOpenIssueRefersToTheIssueInsteadOfClosingIt(t *testing.T) {
	t.Parallel()
	for _, keep := range []bool{true, false} {
		name := "without"
		if keep {
			name = "with"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newCodexTicketFixture(t)
			c.f.branch = v2Branch
			c.respond(1, implHeavyCodexAnalyze())
			c.respond(2, implementResultV2(criteriaV2()))
			c.f.respond(1, claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5))
			c.respond(3, implHeavyCodexReview("clean", "claude", "complete", ""))
			c.respond(4, ticketCommitPass())
			var extra []string
			if keep {
				extra = []string{"keep_open_issue=42"}
			}
			id := c.start("impl-heavy", extra...)
			c.waitReview(id)
			assertRefsNotCloses(t, c.f.prBody(), keep)
		})
	}
}

func assertRefsNotCloses(t *testing.T, body string, keep bool) {
	t.Helper()
	hasRefs, hasCloses := strings.Contains(body, "Refs #42"), strings.Contains(body, "Closes #42")
	if keep && (!hasRefs || hasCloses) {
		t.Errorf("keep_open_issue=42: Refs #42 = %v, Closes #42 = %v, want Refs without Closes:\n%s", hasRefs, hasCloses, body)
	}
	if !keep && (hasRefs || !hasCloses) {
		t.Errorf("no keep_open_issue: Refs #42 = %v, Closes #42 = %v, want Closes without Refs:\n%s", hasRefs, hasCloses, body)
	}
}

// retryCase は、やり直す 3 つのステップごとの、実行を進める応答の並び。invalid はやり直す対象のステップの崩れた出力を差し込む位置。
type retryCaseV2 struct {
	step string
	// responses は Claude 版の応答の並び（崩れた出力を n 回差し込む前）。head は対象のステップの手前まで、tail は対象のステップが通った後。
	head, tail []string
}

func claudeRetryCases() []retryCaseV2 {
	return []retryCaseV2{
		{"self-review-fix", []string{analyzeV2("no", "no"), implementOKV2(), claudeStructured(reviewResult("findings"), 0.5)},
			[]string{fixPass(), reviewCleanV2(), commitOK()}},
		{"fix", []string{analyzeV2("no", "yes"), implementOKV2(), e2eFailV2("保存で落ちる")},
			[]string{fixPass(), e2ePassV2(), reviewCleanV2(), commitOK()}},
		{"commit", []string{analyzeV2("no", "no"), implementOKV2(), reviewCleanV2()}, []string{commitOK()}},
	}
}

// AC-5f9b5689（impl-heavy）: self-review-fix・fix・commit は、型に合わない出力を 1 回返すと、同じ会話でやり直し、通れば先へ進む。
func TestImplHeavyRetriesAnInvalidOutputOnceInTheSameConversation(t *testing.T) {
	t.Parallel()
	for _, c := range claudeRetryCases() {
		t.Run(c.step, func(t *testing.T) {
			t.Parallel()
			resp := slices.Concat(c.head, []string{invalidOutputV2()}, c.tail)
			f := newV2Fixture(t, resp...)
			id := f.startV2()
			f.reviewWait(id)
			l := f.lightEvents(id)
			mustContainAll(t, strings.Join(l.all, " "), c.step+":invalid_output→"+c.step)
			if n := f.count(c.step, l.started); n != 2 {
				t.Errorf("%s started %d times, want 2: %v", c.step, n, l.started)
			}
			failed := len(c.head) + 1 // 崩れた出力を返した呼び出しの番号
			sid := flagValue(f.claudeArgv(2), "--session-id")
			if sid == "" || flagValue(f.claudeArgv(failed), "--resume") != sid || flagValue(f.claudeArgv(failed+1), "--resume") != sid {
				t.Errorf("the retry did not continue the implement conversation %q: %v / %v", sid, f.claudeArgv(failed), f.claudeArgv(failed+1))
			}
		})
	}
}

// AC-055582fa（impl-heavy）: やり直した出力も崩れたら、2 回目のやり直しをせずに実行を失敗（invalid_output）で終える。
func TestImplHeavyFailsWithInvalidOutputWhenTheRetryIsInvalidToo(t *testing.T) {
	t.Parallel()
	for _, c := range claudeRetryCases() {
		t.Run(c.step, func(t *testing.T) {
			t.Parallel()
			resp := slices.Concat(c.head, []string{invalidOutputV2(), invalidOutputV2()}, c.tail)
			f := newV2Fixture(t, resp...)
			id := f.startV2()
			f.waitRunnerExit(id)
			if got := f.load(id).Reason; got != "invalid_output" {
				t.Errorf("failure reason = %q, want invalid_output", got)
			}
			l := f.lightEvents(id)
			if n := f.count(c.step, l.started); n != 2 {
				t.Errorf("%s started %d times, want 2 (one retry only): %v", c.step, n, l.started)
			}
		})
	}
}

// AC-0d10cb0f（impl-heavy）: やり直さない AI のステップ（analyze・implement・self-review・e2e）は、崩れた出力を返してもやり直さず、実行は失敗で終わる。
func TestImplHeavyDoesNotRetryTheOtherAISteps(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		step string
		resp []string
	}{
		{"analyze", []string{invalidOutputV2(), implementOKV2()}},
		{"implement", []string{analyzeV2("no", "no"), invalidOutputV2(), implementOKV2()}},
		{"e2e", []string{analyzeV2("no", "yes"), implementOKV2(), invalidOutputV2(), e2ePassV2()}},
		{"self-review", []string{analyzeV2("no", "no"), implementOKV2(), invalidOutputV2(), reviewCleanV2()}},
		{"design", []string{analyzeV2("yes", "no"), invalidOutputV2(), designOKV2("案")}},
	} {
		t.Run(c.step, func(t *testing.T) {
			t.Parallel()
			f := newV2Fixture(t, c.resp...)
			id := f.startV2()
			f.waitRunnerExit(id)
			if st := f.status(id).State; st != "failed" {
				t.Fatalf("state = %s, want failed", st)
			}
			if n := f.count(c.step, f.lightEvents(id).started); n != 1 {
				t.Errorf("%s started %d times, want 1 (no retry)", c.step, n)
			}
		})
	}
}

// AC-5f9b5689・AC-055582fa（impl-heavy-codex）: 3 つのステップの 1 回目だけ崩れたらやり直して進み、2 回とも崩れたら invalid_output で失敗する。
func TestImplHeavyCodexRetriesAnInvalidOutputOnceAndFailsWhenItIsInvalidTwice(t *testing.T) {
	t.Parallel()
	peerOK := claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5)
	review := func(outcome string) map[string]any { return implHeavyCodexReview(outcome, "claude", "complete", "") }
	e2eFail := map[string]any{"outcome": "fail", "failure_summary": "保存で落ちる", "scenarios": []string{"保存"}, "traceability": "要件 ↔ 保存"}
	e2ePass := map[string]any{"outcome": "pass", "failure_summary": "", "scenarios": []string{"保存"}, "traceability": "要件 ↔ 保存"}
	analyzeE2E := implHeavyCodexAnalyze()
	analyzeE2E["e2e_target"] = "yes"
	for _, tc := range []struct {
		step string
		head []map[string]any // 対象のステップの手前までの Codex の応答
		tail []map[string]any // 通った後の Codex の応答
		peer int              // Claude（peer-review）の呼び出し回数
	}{
		{"self-review-fix", []map[string]any{implHeavyCodexAnalyze(), implementResultV2(criteriaV2()), review("findings")},
			[]map[string]any{ticketFixPass(), review("clean"), ticketCommitPass()}, 2},
		{"fix", []map[string]any{analyzeE2E, implementResultV2(criteriaV2()), e2eFail},
			[]map[string]any{ticketFixPass(), e2ePass, review("clean"), ticketCommitPass()}, 1},
		{"commit", []map[string]any{implHeavyCodexAnalyze(), implementResultV2(criteriaV2()), review("clean")},
			[]map[string]any{ticketCommitPass()}, 1},
	} {
		for _, twice := range []bool{false, true} {
			name := tc.step + "/once"
			bad := []map[string]any{invalidOutputMap()}
			if twice {
				name, bad = tc.step+"/twice", append(bad, invalidOutputMap())
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				c := newCodexTicketFixture(t)
				c.f.branch = v2Branch
				for i := 1; i <= tc.peer; i++ {
					c.f.respond(i, peerOK)
				}
				seq := slices.Concat(tc.head, bad, tc.tail)
				for i, r := range seq {
					c.respond(i+1, r)
				}
				id := c.start("impl-heavy")
				failedCall := len(tc.head) + 1
				if twice {
					c.f.waitRunnerExit(id)
					if got := c.f.load(id).Reason; got != "invalid_output" {
						t.Errorf("failure reason = %q, want invalid_output", got)
					}
				} else {
					c.waitReview(id)
				}
				l := c.f.lightEvents(id)
				if n := c.f.count(tc.step, l.started); n != 2 {
					t.Errorf("%s started %d times, want 2 (one retry only): %v", tc.step, n, l.started)
				}
				mustContainAll(t, strings.Join(l.all, " "), tc.step+":invalid_output→"+tc.step)
				for _, n := range []int{failedCall, failedCall + 1} { // 崩れた呼び出しも、やり直しの呼び出し（1 回だけ崩れたときは成功する側）も、同じスレッドを引き継ぐ
					if th := c.call(n, "thread"); !strings.Contains(th, "thread/resume") || !strings.Contains(th, `"threadId":"thread-2"`) {
						t.Errorf("codex call %d did not continue the implement thread: %s", n, th)
					}
				}
			})
		}
	}
}

// AC-0d10cb0f（impl-heavy-codex）: やり直さない AI のステップは崩れた出力でやり直さず失敗する。peer-review は崩れてもやり直さず self-review へ進む。
func TestImplHeavyCodexDoesNotRetryTheOtherAISteps(t *testing.T) {
	t.Parallel()
	review := implHeavyCodexReview("clean", "claude", "complete", "")
	analyzeE2E := implHeavyCodexAnalyze()
	analyzeE2E["e2e_target"] = "yes"
	impl := implementResultV2(criteriaV2())
	analyzeDesign := implHeavyCodexAnalyze()
	analyzeDesign["design_needed"] = "yes"
	designOK := map[string]any{"outcome": "ok", "design": "案", "deviation_report": ""}
	for _, tc := range []struct {
		step string
		resp []map[string]any
	}{
		{"analyze", []map[string]any{invalidOutputMap(), impl}},
		{"design", []map[string]any{analyzeDesign, invalidOutputMap(), designOK, impl}},
		{"implement", []map[string]any{implHeavyCodexAnalyze(), invalidOutputMap(), impl}},
		{"e2e", []map[string]any{analyzeE2E, impl, invalidOutputMap(), map[string]any{"outcome": "pass", "failure_summary": "", "scenarios": []string{"s"}, "traceability": "t"}}},
		{"self-review", []map[string]any{implHeavyCodexAnalyze(), impl, invalidOutputMap(), review}},
	} {
		t.Run(tc.step, func(t *testing.T) {
			t.Parallel()
			c := newCodexTicketFixture(t)
			c.f.branch = v2Branch
			c.f.respond(1, claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5))
			for i, r := range tc.resp {
				c.respond(i+1, r)
			}
			id := c.start("impl-heavy")
			c.f.waitRunnerExit(id)
			if st := c.f.status(id).State; st != "failed" {
				t.Fatalf("state = %s, want failed", st)
			}
			if n := c.f.count(tc.step, c.f.lightEvents(id).started); n != 1 {
				t.Errorf("%s started %d times, want 1 (no retry)", tc.step, n)
			}
		})
	}
}

// AC-0d10cb0f（定義）: 両方の版で、やり直す（retry の遷移を持つ）のは self-review-fix・fix・commit だけで、どれも 1 回で、尽きたら invalid_output で失敗する。
// 実行で試さないステップ（sync-resolve・land-sync-resolve・merge-sync-resolve・respond・merge-review・peer-review）も、ここで見る。
func TestImplHeavyOnlyTheThreeStepsRetryAnInvalidOutput(t *testing.T) {
	t.Parallel()
	retrying := []string{"self-review-fix", "fix", "commit"}
	for _, id := range implHeavyBoth {
		wf := loadSystemFlow(t, id)
		for _, s := range wf.Steps {
			var got *workflow.Transition
			for _, e := range s.On {
				if e.Outcome == "invalid_output" {
					got = e.T
				}
			}
			want := slices.Contains(retrying, s.ID)
			isRetry := got != nil && got.Kind == workflow.TRetry
			if isRetry != want {
				t.Errorf("%s.%s: retry on invalid_output = %v, want %v", id, s.ID, isRetry, want)
			}
			if isRetry && (got.Retry != 1 || got.Exhausted == nil || got.Exhausted.Kind != workflow.TFail || got.Exhausted.Reason != "invalid_output") {
				t.Errorf("%s.%s: retry = %+v, want 1 retry exhausting into fail invalid_output", id, s.ID, got)
			}
		}
	}
}

// AC-e26cc66e・AC-f5d875a0: 両方の版で、implement の時間の上限は 150 分、quality は 60 分。ほかのステップの上限は変えない。
func TestImplHeavyStepTimeouts(t *testing.T) {
	t.Parallel()
	for _, id := range implHeavyBoth {
		wf := loadSystemFlow(t, id)
		if got := wf.Step("implement").Timeout; got != 150*time.Minute {
			t.Errorf("%s implement timeout = %v, want 150m", id, got)
		}
		if got := wf.Step("quality").Timeout; got != 60*time.Minute {
			t.Errorf("%s quality timeout = %v, want 60m", id, got)
		}
		for step, want := range map[string]time.Duration{"analyze": 20 * time.Minute, "self-review": 60 * time.Minute, "self-review-fix": 60 * time.Minute,
			"fix": 60 * time.Minute, "commit": 30 * time.Minute, "respond": 60 * time.Minute} {
			if got := wf.Step(step).Timeout; got != want {
				t.Errorf("%s %s timeout = %v, want %v", id, step, got, want)
			}
		}
	}
}

// AC-1c6c1c3b: commit の claude の起動は sonnet・low。ほかのステップのモデルと effort は変わらない。
func TestImplHeavyCommitUsesTheQuickModelAndOtherStepsKeepTheirs(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	id := f.startV2()
	f.reviewWait(id)
	for n, want := range []struct{ model, effort string }{{"opus", "xhigh"}, {"sonnet", "high"}, {"opus", "xhigh"}, {"sonnet", "low"}} { // analyze・implement・self-review・commit
		argv := f.claudeArgv(n + 1)
		if !hasPair(argv, "--model", want.model) || !hasPair(argv, "--effort", want.effort) {
			t.Errorf("claude call %d: argv %v, want --model %s --effort %s", n+1, argv, want.model, want.effort)
		}
	}
	_ = id
}

// AC-1c6c1c3b（Codex 版）: commit のターンは gpt-6.3-astra・low で、ほかのステップの effort は変わらない（analyze・self-review は high、implement は medium）。
func TestImplHeavyCodexCommitUsesTheQuickModelAndOtherStepsKeepTheirs(t *testing.T) {
	t.Parallel()
	c := newCodexTicketFixture(t)
	c.f.branch = v2Branch
	c.f.respond(1, claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5))
	c.respond(1, implHeavyCodexAnalyze())
	c.respond(2, implementResultV2(criteriaV2()))
	c.respond(3, implHeavyCodexReview("clean", "claude", "complete", ""))
	c.respond(4, ticketCommitPass())
	id := c.start("impl-heavy")
	c.waitReview(id)
	for n, want := range []string{"high", "medium", "high", "low"} { // analyze・implement・self-review・commit
		raw := c.call(n+1, "thread") + c.call(n+1, "turn")
		if !strings.Contains(raw, `"gpt-6.3-astra"`) || !strings.Contains(raw, `"`+want+`"`) {
			t.Errorf("codex call %d: want model gpt-6.3-astra and effort %s in:\n%s", n+1, want, raw)
		}
	}
	if raw := c.call(4, "thread") + c.call(4, "turn"); strings.Contains(raw, `"high"`) || strings.Contains(raw, `"medium"`) {
		t.Errorf("codex commit call still carries the main effort:\n%s", raw)
	}
	_ = id
}
