package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ci-wait-once-before-main（S1）: 上げるフロー 2 本（reflect・reflect-codex）の、main に入れる前の Linux の CI（linux-ci）を、実ストア・手元の git・偽の gh で確かめる。
// 統合ブランチの先頭（gate.sh を含むので、パスの規則「*.sh」に当たり、Linux の CI を回す変更になる）。宛先 main に起動できる CI がある。

func newLinuxCIPromotionRun(t *testing.T, codex bool) *promotionRun {
	t.Helper()
	p := preparePromotionRunOn(t, codex, nil, func(f *fixture) { f.addDispatchableCI() })
	f := p.f
	f.setToolEnv("FAKE_GH_LINUX_CI", abs(t, "testdata/scripts/fake-gh-linux-ci.sh"))
	f.setRunnerEnv("LINUX_CI_DISCOVER_TIMEOUT", "30")
	f.setRunnerEnv("LINUX_CI_POLL_SLEEP", "0.05")
	return p
}

// armLinuxCI は、次の 1 回の起動で現れる run の結論を決める。prev は、これより前に起動した run（新しい順。結論）。
// 起動の前に見える一覧は prev だけ（起動していない状態に戻す）。起動の後は、新しい run（先頭は統合ブランチの今の先頭）と prev。
func (p *promotionRun) armLinuxCI(conclusion string, prev ...string) {
	p.t.Helper()
	f := p.f
	for _, n := range []string{"dispatched", "run-list.count", "run-view.count"} {
		_ = os.Remove(filepath.Join(f.ghDir, n))
	}
	run := func(id int, head, c string) string {
		return fmt.Sprintf(`{"databaseId":%d,"headSha":%q,"status":"completed","conclusion":%q,"url":"https://github.com/o/r/actions/runs/%d"}`, id, head, c, id)
	}
	var before, after []string
	for i, c := range prev { // prev[0] がいちばん新しい
		id := 10 + len(prev) - i
		before = append(before, run(id, p.head, c))
		after = append(after, run(id, p.head, c))
	}
	newID := 11 + len(prev)
	after = append([]string{run(newID, "@HEAD@", conclusion)}, after...)
	f.ghFile("run-list.before", "["+strings.Join(before, ",")+"]")
	f.ghFile("run-list.after", "["+strings.Join(after, ",")+"]")
	f.ghFile("run-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	f.ghFile("run-view.json", fmt.Sprintf(`{"status":"completed","conclusion":%q,"url":"https://github.com/o/r/actions/runs/%d"}`, conclusion, newID))
	f.ghFile("run-log", "--- FAIL: TestPtyWidth\nwidth 80 != 79\n")
}

func (p *promotionRun) dispatches() int {
	p.t.Helper()
	b, _ := os.ReadFile(filepath.Join(p.f.ghDir, "calls"))
	return strings.Count(string(b), "workflow\trun\tCI\t--ref\t"+p.f.branch+"\n")
}

func (p *promotionRun) path() string { return strings.Join(p.f.lightEvents(p.id).all, " ") }

func (p *promotionRun) passGate() { writeFile(p.t, filepath.Join(p.f.ghDir, "gate-ok"), "", 0o644) }

// 統合ブランチの先頭で Linux の CI を 1 回回して終わりを待ち、通ればレビュー待ちへ進む。記録は契約の linux_ci に、統合ブランチを対象にした版で出る。
func TestReflectRunsLinuxCIOnceBeforeTheReviewWait(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name, func(t *testing.T) {
			p := newLinuxCIPromotionRun(t, fl.codex)
			p.passGate()
			p.armLinuxCI("success")
			p.start()
			p.f.waitGate(p.id, "review")
			for _, want := range []string{"promotion-gate:pass→promotion-push", "promotion-push:unchanged→ci-route", "ci-route:integration→merge-only", "merge-only:unknown→linux-ci", "linux-ci:passed→review"} {
				if !strings.Contains(p.path(), want) {
					t.Errorf("transitions lack %q: %s", want, p.path())
				}
			}
			if n := p.dispatches(); n != 1 {
				t.Errorf("CI dispatched %d times at the integration branch, want 1", n)
			}
			g := p.f.status(p.id).LinuxCI
			if g == nil || g.Outcome != "passed" || g.CommitSHA != p.head || g.RunURL != "https://github.com/o/r/actions/runs/11" || g.Conclusion != "success" {
				t.Fatalf("linux_ci = %+v, want passed at %s (run 11)", g, p.head)
			}
			if p.f.merges() != 0 {
				t.Error("merged before the review answer")
			}
		})
	}
}

// 宛先の linux-ci.json の無効の宣言は、上げるフローの Linux の CI にも効く（起動せず、disabled の記録でレビュー待ちへ）。
func TestReflectLinuxCIHonorsTheTargetDeclaration(t *testing.T) {
	p := preparePromotionRunOn(t, false, nil, func(f *fixture) {
		f.addDispatchableCI()
		writeFile(f.t, filepath.Join(f.repo, ".claude-harness", "linux-ci.json"), `{"enabled": false}`, 0o644)
		git(f.t, f.repo, "add", ".")
		git(f.t, f.repo, "commit", "-q", "-m", "disable linux ci")
		git(f.t, f.repo, "push", "-q", "origin", "main")
	})
	p.f.setToolEnv("FAKE_GH_LINUX_CI", abs(t, "testdata/scripts/fake-gh-linux-ci.sh"))
	p.passGate()
	p.armLinuxCI("failure")
	p.start()
	p.f.waitGate(p.id, "review")
	if g := p.f.status(p.id).LinuxCI; g == nil || g.Outcome != "disabled" || !g.Needed {
		t.Fatalf("linux_ci = %+v, want disabled (needed)", g)
	}
	if n := p.dispatches(); n != 0 {
		t.Errorf("CI dispatched %d times although the declaration disables it", n)
	}
}

// PR の URL を受けた上げる実行は、Linux の CI のステップを通らず、いまの順のままレビュー待ちへ進む（起動もしない）。
func TestReflectGivenAPullRequestURLSkipsLinuxCI(t *testing.T) {
	p := newLinuxCIPromotionRun(t, false)
	f := p.f
	p.passGate()
	p.armLinuxCI("failure")
	artifact := "https://github.com/o/r/pull/7"
	f.ghFile("adopt.json", fmt.Sprintf(`{"number":7,"url":%q,"state":"OPEN","baseRefName":"main","headRefName":%q,"headRefOid":%q,"isCrossRepository":false,"isDraft":false}`, artifact, f.branch, p.head))
	env, out, errb := f.env()
	code := Start(env, StartOptions{Name: "merge-to-default", PermissionMode: "auto", DelegatedRun: "R-1", Inputs: []string{"artifact_ref=" + artifact}})
	d := decodeDoc(t, out.String())
	if code != ExitOK || d.RunID == nil {
		t.Fatalf("start %d: %s\n%s", code, out, errb)
	}
	p.id = *d.RunID
	f.waitGate(p.id, "review")
	for _, want := range []string{"promotion-push:", "ci-route:pr→review"} {
		if !strings.Contains(p.path(), want) {
			t.Errorf("transitions lack %q: %s", want, p.path())
		}
	}
	for _, not := range []string{"merge-only", "linux-ci"} {
		if strings.Contains(p.path(), not) {
			t.Errorf("a pull request run went through %s: %s", not, p.path())
		}
	}
	if n := p.dispatches(); n != 0 {
		t.Errorf("CI dispatched %d times for a pull request run", n)
	}
	if g := f.status(p.id).LinuxCI; g != nil {
		t.Errorf("linux_ci = %+v, want none", g)
	}
}

// 落ちたら、機械で回し直さず、待ち（linux-ci-failed）で止まる。待ちの詳細に run の URL と失敗したログの末尾が載る。入れない。
// 回し直し（rerun）は、落ちた run を使い回さず新しく起動する。上限は 2 回で、尽きた後の rerun は main へ入れずに失敗で終える。
func TestReflectLinuxCIFailureWaitsAndRerunStartsANewRun(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name, func(t *testing.T) {
			p := newLinuxCIPromotionRun(t, fl.codex)
			f := p.f
			p.passGate()
			p.armLinuxCI("failure")
			p.start()
			detail := f.waitGate(p.id, "linux-ci-failed")
			for _, want := range []string{"https://github.com/o/r/actions/runs/11", "width 80 != 79"} {
				if !strings.Contains(detail, want) {
					t.Fatalf("the wait detail lacks %q: %q", want, detail)
				}
			}
			if p.dispatches() != 1 {
				t.Fatalf("dispatches = %d before an answer, want 1 (no machine rerun)", p.dispatches())
			}
			if f.merges() != 0 {
				t.Fatal("merged with a failing Linux CI")
			}

			// 1 回目の rerun: 新しく起動する（落ちた run 11 を使い回さない）。通れば、レビュー待ちへ。
			p.armLinuxCI("success", "failure")
			p.answer("rerun")
			f.waitGate(p.id, "review")
			if p.dispatches() != 2 {
				t.Fatalf("dispatches = %d after a rerun, want 2 (a new run, not the failed one)", p.dispatches())
			}
			if g := f.status(p.id).LinuxCI; g == nil || g.Outcome != "passed" || g.RunURL != "https://github.com/o/r/actions/runs/12" {
				t.Fatalf("linux_ci = %+v, want passed with the new run 12", g)
			}
		})
	}
}

func TestReflectLinuxCIRerunLimitEndsTheRunWithoutMerging(t *testing.T) {
	p := newLinuxCIPromotionRun(t, false)
	f := p.f
	p.passGate()
	p.armLinuxCI("failure")
	p.start()
	prev := []string{}
	for i := 1; i <= 2; i++ {
		f.waitGate(p.id, "linux-ci-failed")
		prev = append([]string{"failure"}, prev...)
		p.armLinuxCI("failure", prev...)
		p.answer("rerun")
		f.waitState(p.id, "waiting")
		f.waitRunnerExit(p.id)
	}
	f.waitGate(p.id, "linux-ci-failed")
	p.answer("rerun") // 3 回目: 上限が尽きている
	if d := waitEnd(f, p.id); d.State != "failed" {
		t.Fatalf("state = %s, want failed", d.State)
	}
	if r := p.reason(); r != "linux_ci_rerun_exhausted" {
		t.Fatalf("reason = %q, want linux_ci_rerun_exhausted", r)
	}
	if p.dispatches() != 3 {
		t.Errorf("dispatches = %d, want 3 (the first and two reruns)", p.dispatches())
	}
	if f.merges() != 0 || strings.Contains(p.path(), "→review") {
		t.Errorf("the failed run reached the review wait or merged: merges=%d path=%s", f.merges(), p.path())
	}
}

// 落ちたログを付けて promotion-fix へ回し、直した後は promotion-gate → promotion-push → linux-ci と進む。前の先頭から取り込みだけではない
// （直したコミットがある）ので、merge-only は linux-ci へ回す。通れば、直した先頭の記録でレビュー待ちへ。
func TestReflectLinuxCIFixGoesThroughTheGateAndTheCIAgain(t *testing.T) {
	for _, fl := range promotionFlows() {
		t.Run(fl.name, func(t *testing.T) {
			p := newLinuxCIPromotionRun(t, fl.codex)
			f := p.f
			p.passGate()
			p.fixer(1, false)
			p.armLinuxCI("failure")
			p.start()
			f.waitGate(p.id, "linux-ci-failed")
			p.armLinuxCI("success", "failure")
			p.answer("fix")
			f.waitGate(p.id, "review")
			if got := p.fixPrompt(1); !strings.Contains(got, "width 80 != 79") || !strings.Contains(got, "actions/runs/11") {
				t.Errorf("the fix step was not given the failing Linux CI log:\n%s", got)
			}
			fixed := f.originHead()
			if fixed == p.head {
				t.Fatal("the fixed commit was not pushed")
			}
			for _, want := range []string{"linux-ci:failed→linux-ci-failed", "linux-ci-failed:fix→promotion-fix", "promotion-fix:fixed→promotion-gate", "promotion-gate:pass→promotion-push", "promotion-push:pushed→ci-route", "merge-only:not_merge_only→linux-ci", "linux-ci:passed→review"} {
				if !strings.Contains(p.path(), want) {
					t.Errorf("transitions lack %q: %s", want, p.path())
				}
			}
			if g := f.status(p.id).LinuxCI; g == nil || g.Outcome != "passed" || g.CommitSHA != fixed {
				t.Fatalf("linux_ci = %+v, want passed at the fixed head %s", g, fixed)
			}
			if p.dispatches() != 2 {
				t.Errorf("dispatches = %d, want 2", p.dispatches())
			}
		})
	}
}

// fix の上限は、昇格前の検査の直しと合計で 2 回。1 回目は昇格前の検査の待ち、2 回目は Linux の CI の待ちで使うと、3 回目（Linux の CI の待ち）は
// main へ入れずに失敗で終わる。やめる（abort）も、main へ入れずに失敗で終わる。
func TestReflectLinuxCIFixLimitIsSharedWithThePromotionGateAndAbortFails(t *testing.T) {
	t.Run("fix limit", func(t *testing.T) {
		p := newLinuxCIPromotionRun(t, false)
		f := p.f
		p.fixer(1, true) // 昇格前の検査の直し（検査が通る）
		p.fixer(2, false)
		p.start()
		p.failedWait()
		p.armLinuxCI("failure")
		p.answer("fix") // 累計 1 回目（昇格前の検査の待ち）
		f.waitGate(p.id, "linux-ci-failed")
		p.armLinuxCI("failure", "failure")
		p.answer("fix") // 累計 2 回目（Linux の CI の待ち）
		f.waitState(p.id, "waiting")
		f.waitRunnerExit(p.id)
		f.waitGate(p.id, "linux-ci-failed")
		p.answer("fix") // 3 回目: 累計の上限が尽きている
		if d := waitEnd(f, p.id); d.State != "failed" {
			t.Fatalf("state = %s, want failed", d.State)
		}
		if r := p.reason(); r != "linux_ci_red" {
			t.Fatalf("reason = %q, want linux_ci_red", r)
		}
		if n := p.started("promotion-fix"); n != 2 {
			t.Errorf("promotion-fix started %d times, want 2", n)
		}
		if f.merges() != 0 || strings.Contains(strings.Join(f.lightEvents(p.id).all, " "), "review:land") {
			t.Errorf("the failed run merged or reached land: merges=%d", f.merges())
		}
	})
	t.Run("abort", func(t *testing.T) {
		p := newLinuxCIPromotionRun(t, false)
		f := p.f
		p.passGate()
		p.armLinuxCI("failure")
		p.start()
		f.waitGate(p.id, "linux-ci-failed")
		p.answer("abort")
		if d := waitEnd(f, p.id); d.State != "failed" {
			t.Fatalf("state = %s, want failed", d.State)
		}
		if r := p.reason(); r != "linux_ci_red" {
			t.Fatalf("reason = %q, want linux_ci_red", r)
		}
		if f.merges() != 0 {
			t.Fatal("merged after abort")
		}
	})
}

// 宛先の linux-ci.json の規則・workflow は、上げるフローの Linux の CI にも同じに効く。
// 規則を空にすれば当たらず（累積の差分に gate.sh があっても）起動せず not_needed。追加規則（paths）と指定の workflow なら、その workflow を起動する。
func TestReflectLinuxCIHonorsTheTargetRulesAndWorkflow(t *testing.T) {
	declare := func(decl string, extraWorkflow string) func(*fixture) {
		return func(f *fixture) {
			f.addDispatchableCI()
			if extraWorkflow != "" {
				writeFile(f.t, filepath.Join(f.repo, ".github", "workflows", "other.yml"), extraWorkflow, 0o644)
			}
			writeFile(f.t, filepath.Join(f.repo, ".claude-harness", "linux-ci.json"), decl, 0o644)
			git(f.t, f.repo, "add", ".")
			git(f.t, f.repo, "commit", "-q", "-m", "declare linux ci")
			git(f.t, f.repo, "push", "-q", "origin", "main")
		}
	}
	for _, fl := range promotionFlows() {
		t.Run(fl.name+"/no rule matches", func(t *testing.T) {
			p := preparePromotionRunOn(t, fl.codex, nil, declare(`{"paths":[],"diff_patterns":[],"diff_patterns_non_test":[]}`, ""))
			p.f.setToolEnv("FAKE_GH_LINUX_CI", abs(t, "testdata/scripts/fake-gh-linux-ci.sh"))
			p.passGate()
			p.armLinuxCI("failure")
			p.start()
			p.f.waitGate(p.id, "review")
			if g := p.f.status(p.id).LinuxCI; g == nil || g.Outcome != "not_needed" || g.Needed {
				t.Fatalf("linux_ci = %+v, want not_needed", g)
			}
			if n := p.dispatches(); n != 0 {
				t.Errorf("CI dispatched %d times although no rule matches", n)
			}
		})
		t.Run(fl.name+"/extra rule and named workflow", func(t *testing.T) {
			p := preparePromotionRunOn(t, fl.codex, nil, declare(`{"workflow":"Other","paths":["gate.sh"],"diff_patterns":[],"diff_patterns_non_test":[]}`, linuxCIWorkflowNamed("Other")))
			p.f.setToolEnv("FAKE_GH_LINUX_CI", abs(t, "testdata/scripts/fake-gh-linux-ci.sh"))
			p.f.setRunnerEnv("LINUX_CI_DISCOVER_TIMEOUT", "30")
			p.passGate()
			p.armLinuxCI("success")
			p.start()
			p.f.waitGate(p.id, "review")
			b, _ := os.ReadFile(filepath.Join(p.f.ghDir, "calls"))
			if !strings.Contains(string(b), "workflow\trun\tOther\t--ref\t"+p.f.branch+"\n") {
				t.Errorf("the declared workflow was not dispatched:\n%s", b)
			}
			if g := p.f.status(p.id).LinuxCI; g == nil || g.Outcome != "passed" || g.Workflow != "Other" {
				t.Fatalf("linux_ci = %+v, want passed on workflow Other", g)
			}
		})
	}
}
