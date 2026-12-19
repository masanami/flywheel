package flow

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
)

// ticket-v2 の止める道・直しの道・入れる道・起動の引数・E2E のコミット・未検証の記録・写した定義を、偽の claude・gh・git で確かめる。
// ticket の同じ道の既存の試験（approve_test.go・flow_test.go・head_check_test.go・self_review_test.go・merge_review_test.go・copy_run_test.go）の形にそろえる。
// 偽の claude の応答は呼び出しの番号で並べる。待ち合わせは、実行の状態（waiting・failed・succeeded）を読んで行う。

func implementDeviationV2(report string) string {
	r := implementResultV2(criteriaV2())
	r["outcome"], r["deviation_report"] = "deviation", report
	return claudeStructured(r, 1.0)
}

func implementFailureV2() string {
	r := implementResultV2(criteriaV2())
	r["outcome"] = "failure"
	return claudeStructured(r, 1.0)
}

func fixDeviationV2(report string) string {
	return claudeStructured(map[string]any{"outcome": "deviation", "summary": "stopped", "deviation_report": report}, 0.5)
}

func e2eFailV2(summary string) string {
	return claudeStructured(map[string]any{"outcome": "fail", "failure_summary": summary, "scenarios": []string{"s1"}, "traceability": "| c | s1 |"}, 0.5)
}

func reviewCleanV2() string { return claudeStructured(reviewResult("clean"), 0.5) }

// qualityFails は品質の検査の runner を、always なら毎回、そうでなければ 1 回だけ fail にする。ticket は偽のプラグインの runner、
// ticket-v2 はシステムの資材の写し（scripts/lib/quality-check-runner.sh。プラグインに頼らない）を、同じ偽の runner に置き換える。
func (f *fixture) qualityFails(always bool) {
	f.t.Helper()
	once := `if [ ! -e "` + filepath.Join(f.root, "quality-count") + `" ]; then
  : > "` + filepath.Join(f.root, "quality-count") + `"
  echo "FAILED-GATE-OUTPUT-MARKER" >&2
  printf '%s\n' '{"result":"fail","auto_fix":{},"gates":{"test":{"status":"fail"}}}'
  exit 1
fi
`
	if always {
		once = `printf '%s\n' '{"result":"fail","auto_fix":{},"gates":{"test":{"status":"fail"}}}'
exit 1
`
	}
	runner := "#!/bin/bash\n" + once + `printf '%s\n' '{"result":"pass","auto_fix":{},"gates":{"test":{"status":"pass"}}}'` + "\n"
	writeFile(f.t, filepath.Join(f.plugin, "scripts", "quality-check-runner.sh"), runner, 0o755)
	f.rewriteBuiltin("scripts/lib/quality-check-runner.sh", runner)
}

func (f *fixture) count(step string, started []string) int {
	n := 0
	for _, s := range started {
		if s == step {
			n++
		}
	}
	return n
}

// v2ToReview は ticket-v2 をレビュー待ちまで進める（分析・実装・レビュー・コミットの順。応答は 4 回分）。
func v2ToReview(t *testing.T, extra ...string) (*fixture, string) {
	t.Helper()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	id := f.startV2(extra...)
	f.reviewWait(id)
	return f, id
}

// 止める道。AC-f32e8c0b・AC-41a2927f・AC-5997832b: implement・fix・self-review-fix が deviation を返すと、design-deviation の人の判断待ちで止まる。
// 報告は判断待ちの requested_action に載り、続きのステップ（e2e・self-review・commit 以降）は始まらない。
func TestTicketV2DeviationStopsAtDesignDeviation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, step string
		responses  []string
		calls      int
		notStarted []string
	}{
		{"implement", "implement", []string{analyzeV2("no", "no"), implementDeviationV2("implement の報告")}, 2, []string{"e2e", "self-review", "commit"}},
		{"fix", "fix", []string{analyzeV2("no", "yes"), implementOKV2(), e2eFailV2("壊れた"), fixDeviationV2("fix の報告")}, 4, []string{"self-review", "commit"}},
		{"self-review-fix", "self-review-fix", []string{analyzeV2("no", "no"), implementOKV2(), claudeStructured(reviewResult("findings"), 0.5), fixDeviationV2("self-review-fix の報告")}, 4, []string{"commit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newV2Fixture(t, tc.responses...)
			id := f.startV2()
			w := waitEnd(f, id)
			report := tc.step + " の報告"
			if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "approve" || !strings.Contains(w.RequestedAction.Text, report) {
				t.Fatalf("state %s (%s) action %+v, want waiting at the approve gate with %q", w.State, w.Summary, w.RequestedAction, report)
			}
			if g := f.load(id).Unit(mainUnit).Gate; g == nil || g.Gate != "design-deviation" {
				t.Fatalf("gate = %+v, want design-deviation", g)
			}
			l := f.lightEvents(id)
			mustContainAll(t, strings.Join(l.all, " "), tc.step+":deviation→design-deviation")
			for _, s := range tc.notStarted {
				if slices.Contains(l.started, s) {
					t.Errorf("%s was started after the deviation: %v", s, l.started)
				}
			}
			if n := f.calls(); n != tc.calls {
				t.Errorf("claude was started %d times, want %d", n, tc.calls)
			}
		})
	}
}

// 止める道。AC-71e59d51: implement が failure を返すと、フローは失敗（quality_gate）で終わり、先のステップへ進まない。
func TestTicketV2ImplementFailureFailsTheRun(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementFailureV2())
	id := f.startV2()
	w := waitEnd(f, id)
	if st := f.load(id); w.State != "failed" || st.Reason != "quality_gate" {
		t.Fatalf("state %s reason %s (%s), want failed with quality_gate", w.State, st.Reason, w.Summary)
	}
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "implement:failure→")
	for _, s := range []string{"e2e", "self-review", "commit", "publish"} {
		if slices.Contains(l.started, s) {
			t.Errorf("%s was started after the failure: %v", s, l.started)
		}
	}
	if n := f.calls(); n != 2 {
		t.Errorf("claude was started %d times, want 2 (analyze, implement)", n)
	}
}

// 止める道。AC-a4da2533: design-deviation の判断待ちで止めた後に再開（follow-decision）すると、止まったステップの続き（fix）から進む。
// analyze・implement はやり直さず、fix は実装のセッションを引き継ぎ、渡した添え書きを受ける。abort は失敗（aborted_by_human）で終わる。
func TestTicketV2ResumeAfterDesignDeviationContinuesFromTheStoppedStep(t *testing.T) {
	t.Parallel()
	stopped := func(f *fixture) string {
		id := f.startV2()
		w := waitEnd(f, id)
		if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "approve" {
			t.Fatalf("state %s (%s), want waiting at the approve gate", w.State, w.Summary)
		}
		return id
	}
	t.Run("follow-decision", func(t *testing.T) {
		f := newV2Fixture(t, analyzeV2("no", "no"), implementDeviationV2("範囲を超える"), fixPass(), reviewCleanV2(), commitOK())
		id := stopped(f)
		env, _, errb := f.env()
		code, err := Approve(env, ApproveOptions{ID: id, Unit: "main", Input: "follow-decision", HasInput: true, Note: "決定に従う", HasNote: true, Confirm: confirmAs("owner")})
		if err != nil || code != ExitOK {
			t.Fatalf("approve code %d err %v\n%s", code, err, errb)
		}
		f.reviewWait(id)
		l := f.lightEvents(id)
		mustContainAll(t, strings.Join(l.all, " "), "implement:deviation→design-deviation", "design-deviation:follow-decision→fix", "fix:pass→e2e-route", "e2e-route:no→self-review", "self-review:clean→commit")
		if f.count("analyze", l.started) != 1 || f.count("implement", l.started) != 1 || f.count("fix", l.started) != 1 {
			t.Errorf("analyze・implement・fix started %d・%d・%d times, want 1 each: %v", f.count("analyze", l.started), f.count("implement", l.started), f.count("fix", l.started), l.started)
		}
		if got := f.callStdin(3); !strings.Contains(got, "決定に従う") {
			t.Errorf("fix was not given the note:\n%s", got)
		}
		// fix は止まった implement のセッションを引き継ぐ。
		implementArgs := f.claudeArgv(2)
		sessionIdx := slices.Index(implementArgs, "--session-id")
		if sessionIdx < 0 || !hasPair(f.claudeArgv(3), "--resume", implementArgs[sessionIdx+1]) {
			t.Errorf("fix did not continue the implement session: %v / %v", implementArgs, f.claudeArgv(3))
		}
	})
	t.Run("abort", func(t *testing.T) {
		f := newV2Fixture(t, analyzeV2("no", "no"), implementDeviationV2("範囲を超える"))
		id := stopped(f)
		env, _, errb := f.env()
		code, err := Approve(env, ApproveOptions{ID: id, Unit: "main", Input: "abort", HasInput: true, Confirm: confirmAs("owner")})
		if err != nil || code != ExitOK {
			t.Fatalf("approve code %d err %v\n%s", code, err, errb)
		}
		if w := waitEnd(f, id); w.State != "failed" || !strings.Contains(w.Summary, "aborted_by_human") {
			t.Fatalf("state %s (%s), want failed with aborted_by_human", w.State, w.Summary)
		}
		if n := f.calls(); n != 2 {
			t.Errorf("claude was started %d times, want 2", n)
		}
	})
}

// 直しの道。AC-5713f833・AC-ec3cc1be: e2e が fail を返すと fix へ戻る。fix の pass は e2e_target に従って e2e（yes）か self-review（no）へ戻り、commit へ直接は進まない。
// e2e_target が yes の経路は e2e の fail から、no の経路は quality の fail の待ち（quality-failed）で fix を渡して fix へ入れる。fix は失敗の内容を受ける。
func TestTicketV2FixPassReturnsByE2ETargetAndNeverToCommit(t *testing.T) {
	t.Parallel()
	t.Run("yes", func(t *testing.T) {
		f := newV2Fixture(t, analyzeV2("no", "yes"), implementOKV2(), e2eFailV2("ボタンが押せない"), fixPass(), e2ePassV2(), reviewCleanV2(), commitOK())
		id := f.startV2()
		f.reviewWait(id)
		joined := strings.Join(f.lightEvents(id).all, " ")
		mustContainAll(t, joined, "e2e:fail→fix", "fix:pass→e2e-route", "e2e-route:yes→e2e", "e2e:pass→self-review", "self-review:clean→commit")
		if strings.Contains(joined, "fix:pass→commit") {
			t.Errorf("fix went to commit directly: %s", joined)
		}
		if got := f.callStdin(4); !strings.Contains(got, "ボタンが押せない") {
			t.Errorf("fix was not given the e2e failure:\n%s", got)
		}
	})
	t.Run("no", func(t *testing.T) {
		f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK(), fixPass(), reviewCleanV2(), commitOK())
		f.qualityFails(false)
		id := f.startV2()
		f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
		f.reviewWait(id)
		joined := strings.Join(f.lightEvents(id).all, " ")
		mustContainAll(t, joined, "quality:fail→quality-failed", "quality-failed:fix→fix", "fix:pass→e2e-route", "e2e-route:no→self-review", "quality:pass→publish")
		if strings.Contains(joined, "fix:pass→commit") || strings.Contains(joined, "e2e:") {
			t.Errorf("unexpected path: %s", joined)
		}
	})
}

// 直しの道。AC-6fae0d5a: e2e が fail を返し、rework の上限（3）を使い切っていると、フローは失敗（e2e）で終わる。
func TestTicketV2E2EFailWithReworkExhaustedFailsWithE2E(t *testing.T) {
	t.Parallel()
	responses := []string{analyzeV2("no", "yes"), implementOKV2()}
	for i := 0; i < 3; i++ {
		responses = append(responses, e2eFailV2("まだ壊れている"), fixPass())
	}
	responses = append(responses, e2eFailV2("まだ壊れている"))
	f := newV2Fixture(t, responses...)
	id := f.startV2()
	w := waitEnd(f, id)
	if st := f.load(id); w.State != "failed" || st.Reason != "e2e" {
		t.Fatalf("state %s reason %s (%s), want failed with e2e", w.State, st.Reason, w.Summary)
	}
	l := f.lightEvents(id)
	if f.count("fix", l.started) != 3 || f.count("e2e", l.started) != 4 {
		t.Errorf("fix started %d times and e2e %d times, want 3 and 4: %v", f.count("fix", l.started), f.count("e2e", l.started), l.started)
	}
	if slices.Contains(l.started, "self-review") {
		t.Errorf("the run went on to the review: %v", l.started)
	}
}

// 直しの道。AC-b6581d75: quality が失敗し、直す上限（rework）まで直しても通らないと、フローは失敗（quality_gate_red）で終わる。
// 直しの回数は e2e の失敗と quality の失敗で 1 つの rework を数える: e2e の失敗で 2 回、quality の失敗で 1 回直した後の quality の失敗が、上限を使い切った失敗になる。
// quality の失敗は待ち（quality-failed）で止まり、そのつど fix を渡す（#1901）。上限を使い切った後の fix は、直すステップへ進まずに失敗で終わる。
func TestTicketV2QualityFailWithReworkExhaustedFailsWithQualityGateRedSharingTheE2ECount(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "yes"), implementOKV2(),
		e2eFailV2("1 回目"), fixPass(), e2eFailV2("2 回目"), fixPass(), e2ePassV2(), reviewCleanV2(), commitOK(), // 直した回数は 2（e2e の失敗）
		fixPass(), e2ePassV2(), reviewCleanV2(), commitOK()) // quality の 1 回目の失敗で 3 回目の直し
	f.qualityFails(true)
	id := f.startV2()
	f.sendQualityFailureToFix(id) // 3 回目の直しへ
	f.waitGate(id, "quality-failed")
	f.resumeAs(id, "fix") // 上限を使い切っている
	f.waitState(id, "failed")
	w := waitEnd(f, id)
	if st := f.load(id); w.State != "failed" || st.Reason != "quality_gate_red" {
		t.Fatalf("state %s reason %s (%s), want failed with quality_gate_red", w.State, st.Reason, w.Summary)
	}
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "quality:fail→quality-failed", "quality-failed:fix→fix", "fix:pass→e2e-route")
	if f.count("fix", l.started) != 3 || f.count("quality", l.started) != 2 {
		t.Errorf("fix started %d times and quality %d times, want 3 and 2: %v", f.count("fix", l.started), f.count("quality", l.started), l.started)
	}
	if slices.Contains(l.started, "publish") {
		t.Errorf("the run published the PR: %v", l.started)
	}
}

// 入れる道。AC-caf077c6・AC-b8e679a1・AC-75b2ece2: レビュー待ちで land を渡すと、通した中身と PR の先頭が一致しなければ入れず（レビュー待ちへ戻る）、
// 宛先の最新を含まなければ入れずに取り込んで push し（レビュー待ちへ戻る）、確かめが通れば入れて cleanup で終わる。
func TestTicketV2Land(t *testing.T) {
	t.Parallel()
	t.Run("mismatched head", func(t *testing.T) {
		f, id := v2ToReview(t)
		head := f.originHead()
		f.setPR("OPEN", head, "")
		if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: strings.Repeat("a", 40)}); code != ExitOK {
			t.Fatalf("resume exit %d\n%s", code, errOut)
		}
		f.reviewWait(id)
		if n := f.merges(); n != 0 {
			t.Errorf("gh pr merge was called %d times though the approved head did not match", n)
		}
		mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "land:mismatch→review")
	})
	t.Run("the base has moved", func(t *testing.T) {
		f, id := v2ToReview(t)
		head := f.originHead()
		f.setPR("OPEN", head, "")
		git(t, f.repo, "checkout", "-q", "main")
		writeFile(t, filepath.Join(f.repo, "other.txt"), "main moved\n", 0o644)
		git(t, f.repo, "add", ".")
		git(t, f.repo, "commit", "-q", "-m", "main moves")
		git(t, f.repo, "push", "-q", "origin", "main")
		mainHead := git(t, f.repo, "rev-parse", "HEAD")
		f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
		if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head}); code != ExitOK {
			t.Fatalf("resume exit %d\n%s", code, errOut)
		}
		f.reviewWait(id)
		mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "land:behind→land-sync", "land-sync:synced→check-route", "check-route:local→quality", "quality:pass→publish", "publish:updated→ci-decide", "ci-decide:")
		if strings.Contains(strings.Join(f.lightEvents(id).all, " "), "land-push") {
			t.Error("land-push ran although the sync changed the content (the quality gate must come before the push)")
		}
		if n := f.merges(); n != 0 {
			t.Errorf("gh pr merge was called %d times though the head did not contain the base", n)
		}
		git(t, f.origin, "merge-base", "--is-ancestor", mainHead, f.originHead())
	})
	t.Run("landed", func(t *testing.T) {
		f, id := v2ToReview(t)
		head := f.originHead()
		f.setPR("OPEN", head, "")
		f.ghFile("merge.then", `{"state":"MERGED","headRefOid":"`+head+`","baseRefName":"main","mergeCommit":{"oid":"squashed0000000000000000000000000000000000"},"isDraft":false}`)
		if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head}); code != ExitOK {
			t.Fatalf("resume exit %d\n%s", code, errOut)
		}
		f.waitState(id, "succeeded")
		f.waitRunnerExit(id)
		l := f.lightEvents(id)
		mustContainAll(t, strings.Join(l.all, " "), "land:landed→cleanup")
		if l.started[len(l.started)-1] != "cleanup" {
			t.Errorf("the run did not end at cleanup: %v", l.started)
		}
		if n := f.merges(); n != 1 {
			t.Errorf("gh pr merge was called %d times, want 1", n)
		}
	})
}

// 入れる道。AC-be3734b9: レビュー待ちで respond を渡し、respond が push すると、quality → publish → ci → linux-ci を通ってレビュー待ちへ戻る。
// 品質ゲートは push した先頭で回り直す。
func TestTicketV2RespondPushRunsQualityPublishAndCIThenReturnsToReview(t *testing.T) {
	t.Parallel()
	f, id := v2ToReview(t)
	before := f.originHead()
	f.setPR("OPEN", before, "")
	f.respond(5, claudeStructured(map[string]any{"outcome": "pushed", "summary": "直した", "human_question": ""}, 0.5))
	writeFile(t, filepath.Join(f.fdir, "responses", "5.run"),
		"echo responded > respond.txt && git add respond.txt && git commit -q -m 'fix: respond' && git push -q origin HEAD:"+f.branch+"\n", 0o644)
	f.respondByResume(id)
	f.reviewWait(id)
	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "review:respond→respond", "respond:pushed→quality", "quality:pass→publish", "publish:updated→ci-decide", "ci:green→ci-head", "linux-ci:not_needed→review")
	pushed := f.originHead()
	if pushed == before {
		t.Fatal("respond did not push")
	}
	if n := f.qualityRuns(id); n != 2 {
		t.Errorf("quality ran %d times, want 2", n)
	}
	if got := f.lastQualitySHA(id); got != pushed {
		t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, pushed)
	}
}

// denyList は --disallowedTools の後ろの値（次の --フラグまで）。
func denyList(argv []string) []string {
	i := slices.Index(argv, "--disallowedTools")
	if i < 0 {
		return nil
	}
	var out []string
	for _, a := range argv[i+1:] {
		if strings.HasPrefix(a, "--") {
			break
		}
		out = append(out, a)
	}
	return out
}

func flagValue(argv []string, flag string) string {
	i := slices.Index(argv, flag)
	if i < 0 || i+1 >= len(argv) {
		return ""
	}
	return argv[i+1]
}

// stepArgv は implement・self-review-fix・fix を 1 回ずつ起動した ticket か ticket-v2 の実行から、ステップごとの claude の argv を返す。
// 呼び出しの順は 1 analyze・2 implement・3 review（指摘あり）・4 self-review-fix・5 review・6 commit・（品質の失敗）7 fix・8 review・9 commit。
func stepArgv(t *testing.T, v2 bool) map[string][]string {
	t.Helper()
	var f *fixture
	findings := claudeStructured(reviewResult("findings"), 1.0)
	if v2 {
		f = newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), findings, fixPass(), reviewCleanV2(), commitOK(), fixPass(), reviewCleanV2(), commitOK())
	} else {
		f = newFixture(t, "5.4.0")
		for n, r := range []string{claudeStructured(map[string]any{"outcome": "ok", "e2e_target": "no", "e2e_reason": "r", "branch": f.branch, "critical_design": ""}, 0.3),
			claudeStructured(implementPass, 4.0), findings, fixPass(), reviewCleanV2(), commitOK(), fixPass(), reviewCleanV2(), commitOK()} {
			f.respond(n+1, r)
		}
	}
	f.qualityFails(false)
	// #1901: どちらも、品質ゲートが落ちたら待ちで止まる。fix で直すステップへ回す。
	if v2 {
		id := f.startV2()
		f.sendQualityFailureToFix(id)
		f.reviewWait(id)
	} else {
		f.runToReviewFixingQuality()
	}
	return map[string][]string{"implement": f.claudeArgv(2), "self-review-fix": f.claudeArgv(4), "fix": f.claudeArgv(7)}
}

// 起動の引数。AC-712b240f・AC-320958be・AC-45f9c041・AC-be331c28・AC-ebe5d22b・AC-20cc8502・AC-e8efe179・AC-175c8207・AC-95ffc518・AC-e22a3789・AC-57deb366・AC-d53ee0b5・
// AC-9945686c・AC-d27acb42・AC-65bb86ef・AC-0f858710・AC-109988cd・AC-355ae94b・AC-4ccbab89・AC-3819e025・AC-54cf53ba:
// implement・fix・self-review-fix の claude の起動には --agent が無く、--model sonnet・--effort high がある。--disallowedTools（gh pr merge の拒否と既定ブランチへの
// git push の拒否）と --permission-mode は ticket の同じステップと同じで、--max-budget-usd は定義のステップの上限になる。
func TestTicketV2ImplementationStepsLaunchWithTheSameFencesAsTicket(t *testing.T) {
	t.Parallel()
	ticket := stepArgv(t, false)
	v2 := stepArgv(t, true)
	d := loadV2Definition(t)
	for _, step := range []string{"implement", "fix", "self-review-fix"} {
		t.Run(step, func(t *testing.T) {
			argv, base := v2[step], ticket[step]
			if slices.Contains(argv, "--agent") {
				t.Errorf("argv has --agent: %v", argv)
			}
			if !hasPair(argv, "--model", "sonnet") || !hasPair(argv, "--effort", "high") {
				t.Errorf("argv lacks --model sonnet or --effort high: %v", argv)
			}
			deny := denyList(argv)
			if !slices.Contains(deny, denyMergeRule) || !slices.Contains(deny, denyPushRule) {
				t.Errorf("the deny rules lack %s or %s: %v", denyMergeRule, denyPushRule, deny)
			}
			if want := denyList(base); len(want) == 0 || !slices.Equal(deny, want) {
				t.Errorf("deny rules differ from ticket's %s step:\nv2     %v\nticket %v", step, deny, want)
			}
			if mode := flagValue(argv, "--permission-mode"); mode == "" || mode != flagValue(base, "--permission-mode") {
				t.Errorf("--permission-mode = %q, ticket's %s step has %q", mode, step, flagValue(base, "--permission-mode"))
			}
			budget, err := strconv.ParseFloat(flagValue(argv, "--max-budget-usd"), 64)
			if err != nil || budget <= 0 || budget != d.WF.Step(step).BudgetUSD {
				t.Errorf("--max-budget-usd = %q, want the step's budget_usd %v", flagValue(argv, "--max-budget-usd"), d.WF.Step(step).BudgetUSD)
			}
		})
	}
}

func loadV2Definition(t *testing.T) *definition {
	t.Helper()
	f := newFixture(t, "5.3.0")
	env, _, _ := f.env()
	layout, err := ensureAssets(env)
	if err != nil {
		t.Fatal(err)
	}
	d, err := resolveDefinition(f.ws, "impl-heavy", layout.WorkflowDir, filepath.Join(f.plugin, "scripts"), t.TempDir())
	if err != nil || !d.ok() {
		t.Fatalf("definition %v, %v", d, err)
	}
	t.Cleanup(d.cleanup)
	return d
}

// 起動の引数。AC-619f851f・AC-add9849f: 統合ブランチ宛ての ticket-v2 を ready で merge まで進めると、claude を起動した llm のステップのすべて
// （merge-review を含む）の引数に gh pr merge の拒否と既定ブランチへの git push の拒否がある。merge は llm のステップではなく（claude を起動せず、
// 起動の引数が無い）、gh pr merge は merge のステップだけが 1 回呼ぶ（先頭が確かめた PR の先頭と同じときだけ）。
func TestTicketV2OnlyTheMachineMergeStepMergesAndEveryLLMStepDeniesIt(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	id := f.startV2("uses_integration=true", "challenge_id=C-1")
	f.reviewWait(id)
	head := f.originHead()
	git(t, f.origin, "update-ref", "refs/pull/7/head", head)
	f.ghFile("pr-view.json", prViewJSON("OPEN", head, integrationBase, false))
	f.respond(5, claudeStructured(map[string]any{"outcome": "approve", "summary": "確かめた", "reviewed_head": head}, 0.5))
	f.ghFile("merge.then", prViewJSON("MERGED", head, integrationBase, false))
	f.ready(id)
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)
	f.assertPath(id, "merge-route:integration→merge-review", "merge-review:approve→merge", "merge:landed→cleanup")

	d := loadV2Definition(t)
	if s := d.WF.Step("merge"); s == nil || s.Kind == "llm" || s.AllowPRMerge {
		t.Fatalf("merge is not a machine step without allow_pr_merge: %+v", s)
	}
	llm := 0
	for _, step := range f.lightEvents(id).started {
		if s := d.WF.Step(step); s != nil && s.Kind == "llm" {
			llm++
			assertDenied(t, step, f.claudeArgvForStep(id, step), true)
		}
	}
	if got := f.claudeCalls(); got != llm || llm == 0 {
		t.Errorf("claude was started %d times for %d llm steps", got, llm)
	}
	if n := f.merges(); n != 1 {
		t.Fatalf("gh pr merge was called %d times, want 1", n)
	}
	calls, _ := os.ReadFile(filepath.Join(f.ghDir, "calls"))
	if want := "pr\tmerge\t7\t--squash\t--match-head-commit\t" + head; !strings.Contains(string(calls), want) {
		t.Errorf("gh calls lack %q:\n%s", want, calls)
	}
}

// E2E のコミット。AC-4fbae958・AC-5c2ee82e: e2e が pass で終わった時点でコミットされていない E2E のテストは、後の commit のステップでコミットされ、
// その後の quality は未コミットの変更を理由に止まらず、PR のブランチにそのテストが載る。commit がコミットしなければ、quality は未コミットの変更で止まり、待ち（quality-stalled）になる（対照）。
func TestTicketV2UncommittedE2ETestIsCommittedByCommitStep(t *testing.T) {
	t.Parallel()
	const e2eFile = "e2e/widget.spec.txt"
	arrange := func(commitScript string) *fixture {
		f := newV2Fixture(t, analyzeV2("no", "yes"), implementOKV2(), e2ePassV2(), reviewCleanV2(), commitOK())
		writeFile(t, filepath.Join(f.fdir, "responses", "3.run"), "mkdir -p e2e && echo test > "+e2eFile+"\n", 0o644)
		if commitScript != "" {
			writeFile(t, filepath.Join(f.fdir, "responses", "5.run"), commitScript, 0o644)
		}
		return f
	}
	t.Run("committed by commit", func(t *testing.T) {
		f := arrange("git status --porcelain > \"$FAKE_CLAUDE_DIR/status-before-commit\"\ngit add -A && git commit -q -m 'feat: widget と E2E'\n")
		id := f.startV2()
		f.reviewWait(id)
		mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "e2e:pass→self-review", "commit:committed→check-where", "quality:pass→publish", "publish:opened→ci-decide")
		// commit の始まりの時点では、E2E のテストは追跡していないファイルだった。
		if b, _ := os.ReadFile(filepath.Join(f.fdir, "status-before-commit")); !strings.Contains(string(b), "?? e2e/") {
			t.Errorf("the E2E test was not uncommitted before commit: %q", b)
		}
		if tree := git(t, f.repo, "ls-tree", "-r", "--name-only", "origin/"+f.branch); !strings.Contains(tree, e2eFile) {
			// origin のブランチを読む（手元のクローンの追跡の参照を更新してから）。
			git(t, f.repo, "fetch", "-q", "origin")
			if tree = git(t, f.repo, "ls-tree", "-r", "--name-only", "origin/"+f.branch); !strings.Contains(tree, e2eFile) {
				t.Errorf("the PR branch lacks %s:\n%s", e2eFile, tree)
			}
		}
		if st := git(t, f.load(id).Unit(mainUnit).ActiveWorkspace(), "status", "--porcelain", "--untracked-files=all"); st != "" {
			t.Errorf("the working tree is not clean: %s", st)
		}
	})
	t.Run("not committed", func(t *testing.T) {
		f := arrange("")
		id := f.startV2()
		// #1901: quality が結果を返さずに止まる（step_error）と、実行は失敗で終わらず、待ち（quality-stalled）で止まる。
		f.waitGate(id, "quality-stalled")
		f.assertPath(id, "quality:step_error→quality-stalled")
		if l := f.lightEvents(id); !slices.Contains(l.started, "quality") || slices.Contains(l.started, "publish") {
			t.Errorf("quality did not stop the run on the uncommitted test: %v", l.started)
		}
		f.resumeAs(id, "abort")
		f.waitState(id, "failed")
		f.waitRunnerExit(id)
		if got := f.load(id).Reason; got != "quality_gate_stalled" {
			t.Errorf("failure reason = %q, want quality_gate_stalled", got)
		}
	})
}

// 未検証の記録。AC-5478dc47・AC-91b5485e: implement が unverified に事項を返して pass で終わっても、フローは止まらずレビュー待ちまで進み、
// その事項は PR の本文の「未検証」の節に載る（空なら節は無い）。
func TestTicketV2UnverifiedFromImplementDoesNotStopTheFlowAndIsInThePRBody(t *testing.T) {
	t.Parallel()
	result := implementResultV2(criteriaV2())
	result["unverified"] = []string{"design-deviation-verifier を呼べなかった（クリティカル設計との整合は未確認）", "linux での実行は未確認"}
	f := newV2Fixture(t, analyzeV2("no", "no"), claudeStructured(result, 2.0), reviewCleanV2(), commitOK())
	id := f.startV2()
	f.reviewWait(id)
	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "implement:pass→e2e-route", "self-review:clean→commit", "publish:opened→ci-decide")
	body := f.prBody()
	i := strings.Index(body, "## 未検証")
	if i < 0 {
		t.Fatalf("the PR body has no unverified section:\n%s", body)
	}
	section := body[i:]
	if j := strings.Index(section[len("## 未検証"):], "\n## "); j >= 0 {
		section = section[:len("## 未検証")+j]
	}
	for _, want := range []string{"- design-deviation-verifier を呼べなかった（クリティカル設計との整合は未確認）", "- linux での実行は未確認"} {
		if !strings.Contains(section, want) {
			t.Errorf("the unverified section lacks %q:\n%s", want, section)
		}
	}
}

// editCopy は ticket-v2 を写して（写す口）できたフォルダーの flow.yaml に edit を当てる。
func (f *fixture) editCopy(edit func(yaml string) string) (name, dir string) {
	f.t.Helper()
	return f.editCopyOf("impl-heavy", edit)
}

// editCopyOf は editCopy の、写す元を選べる版。
func (f *fixture) editCopyOf(source string, edit func(yaml string) string) (name, dir string) {
	f.t.Helper()
	dir = f.copyFlow(source, "")
	name = filepath.Base(dir)
	path := filepath.Join(dir, "flow.yaml")
	b, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	if edit != nil {
		writeFile(f.t, path, edit(string(b)), 0o644)
	}
	return name, dir
}

func (f *fixture) checkPasses(name string) {
	f.t.Helper()
	env, out, errb := f.env()
	if code := Check(env, CheckOptions{Names: []string{name}}); code != ExitOK {
		f.t.Fatalf("flow check %s exit %d\n%s\n%s", name, code, out, errb)
	}
}

// replaceOnce は s の from を to に 1 か所だけ置き換える（無ければ試験の誤り）。
func replaceOnce(t *testing.T, s, from, to string) string {
	t.Helper()
	if strings.Count(s, from) != 1 {
		t.Fatalf("%q appears %d times in the definition, want 1", from, strings.Count(s, from))
	}
	return strings.Replace(s, from, to, 1)
}

// 写した定義。AC-32b9e8b1: 写す口で ticket-v2 をワークスペースへ写し、何も変えずに flow check にかけると通る。
func TestTicketV2CopyPassesCheckWithoutChanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	name, dir := f.editCopy(nil)
	f.checkPasses(name)
	if _, err := os.Stat(filepath.Join(dir, "prompts", "ticket-v2-implement.md")); err != nil {
		t.Errorf("the copy lacks the implement prompt: %v", err)
	}
}

// 写した定義。AC-66dda6ed・AC-81db86d7: 写した定義の implement の prompt: を prompts/ticket-v2-implement-acceptance-only.md に替えると flow check を通り、
// その定義で始めた実行の implement は、その指示文で起動する（ほかのステップは変わらない）。写しの指示文はフォルダーの prompts/ だけから読むので、
// 組み込みの指示文はそこへ置く。
func TestTicketV2CopyWithTheAcceptanceOnlyPromptRunsItAtImplement(t *testing.T) {
	t.Parallel()
	const marker = "受入基準の試験を先に書いて Green にするまで実装する。受入基準の試験より細かい新しい試験は書かない。"
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	name, dir := f.editCopy(func(y string) string {
		return replaceOnce(t, y, "prompt: prompts/ticket-v2-implement.md", "prompt: prompts/ticket-v2-implement-acceptance-only.md")
	})
	prompt, err := fs.ReadFile(assets.FS, "workflows/prompts/ticket-v2-implement-acceptance-only.md")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "prompts", "ticket-v2-implement-acceptance-only.md"), string(prompt), 0o644)
	f.checkPasses(name)

	id := f.startV2Named(name)
	f.reviewWait(id)
	if got := f.callStdin(2); !strings.Contains(got, marker) {
		t.Errorf("implement was not launched with the acceptance-only prompt:\n%s", got)
	}
	if got := f.callStdin(1); strings.Contains(got, marker) {
		t.Errorf("analyze was given the implement prompt:\n%s", got)
	}
	if st := f.load(id); st.Definition == nil || st.Definition.Path != filepath.Join(dir, "flow.yaml") {
		t.Errorf("the run did not start from the copy: %+v", st.Definition)
	}
	// 組み込みの指示文（既定）の実装の指示文は、細かい試験を 1 つずつ進める版。
	def, err := fs.ReadFile(assets.FS, "workflows/prompts/ticket-v2-implement.md")
	if err != nil || strings.Contains(string(def), marker) || !strings.Contains(string(prompt), marker) {
		t.Fatalf("the two implement prompts do not differ as the test assumes (%v)", err)
	}
}

// dropQualityFromCopy は、写した定義から quality を外し、quality へ入っていた遷移を先へつなぎ直す（重い実装の両方の版で同じ形）。
func dropQualityFromCopy(t *testing.T, y string) string {
	t.Helper()
	start := strings.Index(y, "\n  quality:")
	end := strings.Index(y, "\n  publish:")
	if start < 0 || end < start {
		t.Fatal("flow.yaml has no quality step before publish")
	}
	y = y[:start] + y[end:]
	// 衝突を解いた後の確かめ（sync-resolved・land-sync-resolved・merge-sync-resolved）の 3 か所。
	const intoQuality = "      current: quality\n      synced:  quality\n"
	if n := strings.Count(y, intoQuality); n != 3 {
		t.Fatalf("the definition has %d sync-resolved steps going into quality, want 3", n)
	}
	y = strings.ReplaceAll(y, intoQuality, "      current: publish\n      synced:  publish\n")
	y = replaceOnce(t, y, "on: { ci: publish, local: quality }", "on: { ci: publish, local: publish }")
	y = replaceOnce(t, y, "      pushed:      quality ", "      pushed:      ci ")
	y = replaceOnce(t, y, "      moved:   quality ", "      moved:   publish ")
	// 付け替えの宣言（overridable）が外した quality を挙げたままだと検査が通らないので、quality を挙げた行を外す。
	var kept []string
	for _, line := range strings.Split(y, "\n") {
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "check-route.local:") || strings.HasPrefix(t, "sync-resolved.current:") || strings.HasPrefix(t, "sync-resolved.synced:") ||
			strings.HasPrefix(t, "land-sync-resolved.current:") || strings.HasPrefix(t, "land-sync-resolved.synced:") ||
			strings.HasPrefix(t, "merge-sync-resolved.current:") || strings.HasPrefix(t, "merge-sync-resolved.synced:") ||
			strings.HasPrefix(t, "respond.pushed:") || strings.HasPrefix(t, "head-check.moved:") || strings.HasPrefix(t, "skips: [quality]") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// 写した定義。AC-98edc7e1: 写した定義から quality を外し、sync の後を publish へつなぐと flow check を通り、その定義の実行は quality を回さずに publish へ進む。
// 品質ゲートを回す 3 つの入口（sync・respond の push の後・head-check の moved）も、quality の無いほうへつなぐ。
func TestTicketV2CopyWithoutQualityPassesCheckAndSkipsIt(t *testing.T) {
	t.Parallel()
	f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
	name, _ := f.editCopy(func(y string) string { return dropQualityFromCopy(t, y) })
	f.checkPasses(name)

	id := f.startV2Named(name)
	f.reviewWait(id)
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "commit:committed→check-where", "check-route:local→publish", "publish:opened→ci-decide")
	if got := l.transitions["sync"]; got != "current→check-route" && got != "synced→check-route" {
		t.Errorf("sync: %s, want it to go to check-route", got)
	}
	if slices.Contains(l.started, "quality") {
		t.Errorf("quality was started: %v", l.started)
	}
}

// AC-74b61e30（impl-heavy-codex）: 写した定義から quality を外し、つなぎ直した定義も flow check を通る。
func TestImplHeavyCodexCopyWithoutQualityPassesCheck(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	name, _ := f.editCopyOf("impl-heavy-codex", func(y string) string { return dropQualityFromCopy(t, y) })
	f.checkPasses(name)
}
