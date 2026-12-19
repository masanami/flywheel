package flow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 重い実装（impl-heavy・impl-heavy-codex）の、レビュー待ちの後に宛先を取り込んだコミットの扱い（S6。docs/features/ticket-v2.md）を、偽の claude・codex・gh と
// 実際の git（bare の origin）で、両方の版・2 つの道（land と、統合ブランチ宛ての ready から merge へ進む道）について確かめる。本物の GitHub は呼ばない。
//   - 衝突なしで中身が変わったとき: 宣言が local・無い・読めないなら、品質ゲートを通るまで PR のブランチへ push しない。ci なら品質ゲートを回さずに push する
//   - 衝突を解いたとき: 宣言に関わらず、品質ゲートを通るまで push しない
//   - どの道も、宛先へは入れずにレビュー待ちへ戻る

// syncRoute は、レビュー待ちの後の取り込みの道。
type syncRoute struct {
	name          string
	resolveCall   int    // 衝突を解くステップが何回目の AI の呼び出しか（merge は merge-review が 5 回目）
	sync, resolve string // 取り込みと、衝突を解く・解いた後の確かめのステップ
	resolved      string
	pushStep      string // 何も変わらないときの push のステップ（通らないことを見る）
}

var (
	landRoute  = syncRoute{"land", 5, "land-sync", "land-sync-resolve", "land-sync-resolved", "land-push"}
	mergeRoute = syncRoute{"merge", 6, "merge-sync", "merge-sync-resolve", "merge-sync-resolved", "merge-push"}
)

// withPRNumber は、偽の gh の pr-view.json に PR の番号と URL を足す（where が ci のとき、取り込みの後の ci のステップが gh pr view で番号を読む）。
func (f *fixture) withPRNumber() {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.ghDir, "pr-view.json"))
	if err != nil {
		f.t.Fatal(err)
	}
	f.ghFile("pr-view.json", strings.Replace(string(b), `{"state"`, `{"number":7,"url":"https://github.com/o/r/pull/7","state"`, 1))
}

// toReviewBehind は、道の入口まで進める: 実行をレビュー待ちまで進め、宛先が進んだ（clash なら、作業ブランチと同じファイルを別の中身で足した）状態にして、
// PR の先頭（取り込む前）と、取り込む前の宛先の先頭を返す。入れる操作（land・ready）はまだ呼ばない。
func (r *heavyRun) toReviewBehind(t *testing.T, route syncRoute, clash bool) (id, head, base string) {
	t.Helper()
	f := r.f
	if route.name == "land" {
		id = r.start()
		if clash {
			head = f.clashWithMain(id)
			f.withPRNumber()
			return id, head, git(t, f.origin, "rev-parse", "main")
		}
		head = f.originHead()
		f.setPR("OPEN", head, "")
		_, base = f.moveMainWithoutConflict()
		f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
		f.withPRNumber()
		return id, head, base
	}
	id = r.start("uses_integration=true", "challenge_id=C-1")
	if clash {
		wt := f.load(id).Unit(mainUnit).ActiveWorkspace()
		writeFile(t, filepath.Join(wt, "clash.txt"), "from the branch\n", 0o644)
		git(t, wt, "add", "clash.txt")
		git(t, wt, "commit", "-q", "-m", "branch side")
		git(t, wt, "push", "-q", "origin", "HEAD:"+f.branch)
	}
	head = f.originHead()
	git(t, f.origin, "update-ref", "refs/pull/7/head", head)
	f.ghFile("pr-view.json", prViewJSON("OPEN", head, integrationBase, false))
	if clash {
		base = f.advanceBase("clash.txt", "from the base\n")
	} else {
		base = f.advanceBase("other.txt", "base moved\n")
	}
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	f.withPRNumber()
	return id, head, base
}

// enter は、道の入口（land の resume・merge-review が approve を返す ready）を呼ぶ。
func (r *heavyRun) enter(route syncRoute, id, head string) {
	r.f.t.Helper()
	if route.name == "land" {
		r.f.landByResume(id, head)
		return
	}
	r.mergeRev(head)
	r.f.ready(id)
}

// syncCase は、検査の場所の宣言（decl が空なら宣言のファイルを置かない）。
type syncCase struct {
	name, decl string
	ci         bool // 宣言が where: ci（手動で起動できる CI と、PR では CI が走らない宣言も置く）
	skip       bool // skip_ci_on_push が真
}

var (
	localSkip    = syncCase{"local skip", skipLocal, false, true}
	localNoSkip  = syncCase{"local no skip", `{"where": "local", "skip_ci_on_push": false}`, false, false}
	noDecl       = syncCase{"no declaration", "", false, false}
	brokenDecl   = syncCase{"broken JSON", `{"where": "local", "skip_ci_on_push": tru`, false, false}
	ciSkip       = syncCase{"ci skip", skipCI, true, true}
	ciNoSkip     = syncCase{"ci no skip", `{"where": "ci"}`, true, false}
	noConflictAt = map[string][]syncCase{
		"land":  {localSkip, localNoSkip, noDecl, brokenDecl, ciSkip, ciNoSkip},
		"merge": {localSkip, noDecl, ciSkip},
	}
)

func (r *heavyRun) declare(c syncCase) {
	r.f.t.Helper()
	if c.decl != "" {
		r.f.declarePRCheck(c.decl, c.ci)
	}
	if c.ci { // 最初の publish と、取り込みの後の publish の 2 回分の CI
		r.f.fakeCIAtTheBranchHead("success", "success")
	}
}

const mergeMessage = "Merge remote-tracking branch 'origin/"

// afterPushSteps は、取り込みの後の push（publish が updated）から後の、CI を待つかの決めるステップと CI の道のステップ。
var afterPushSteps = []string{"ci-decide", "ci", "linux-ci"}

// attemptsOf は、ステップを始めた回数（取り込みの前後で比べる。最初の PR の前の道の回数と区別するため）。
func (f *fixture) attemptsOf(id string, steps ...string) map[string]int {
	f.t.Helper()
	out := map[string]int{}
	for _, st := range steps {
		out[st] = f.load(id).Unit(mainUnit).Attempts(st)
	}
	return out
}

// lastLinuxCIOutcome は、同じ実行で最後に終わった linux-ci の結果（無ければ空）。
func (f *fixture) lastLinuxCIOutcome(id string) string {
	f.t.Helper()
	var out struct {
		Outcome string `json:"outcome"`
	}
	if raw := f.load(id).Unit(mainUnit).Outputs["linux-ci"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			f.t.Fatal(err)
		}
	}
	return out.Outcome
}

// expectWaitAfterCleanMerge は、衝突の無い取り込みの後に ci・linux-ci を通り直すか。前に Linux の CI を確かめた結果が passed・not_needed・disabled なら通り直さない
// （decide が merge_only で待たない）。ほかの結果（failed・unverified・failed_no_log・skipped_no_ci）や記録なしなら待ち直す。
func expectWaitAfterCleanMerge(prevOutcome string) bool {
	switch prevOutcome {
	case "passed", "not_needed", "disabled":
		return false
	}
	return true
}

// waitAfterSync は、取り込みの後に待つか。統合ブランチ宛て（merge の道）で where: ci でなければ、作業ごとの CI は宣言されていないので
// main の前にまとめて確かめる側へ回り（AC-51e7621a）、取り込みの種類に関わらず待たない。それ以外は defaultWait（前の結果で決まる）に従う。
func waitAfterSync(route syncRoute, c syncCase, defaultWait bool) bool {
	if route.name == "merge" && !c.ci {
		return false
	}
	return defaultWait
}

// assertCIPathAfterSync は、取り込みの前後で、決めるステップ（ci-decide）がちょうど 1 回増え、最後の publish:updated の後が次のどちらかであることを確かめる。
//   - wait: ci-decide:wait→ci の後に ci → ci-head → linux-ci → レビュー待ちの順で並び、ci・linux-ci がそれぞれちょうど 1 回増える
//   - skip（衝突の無い取り込みだけ）: ci-decide:skip→review でレビュー待ちへ戻り、ci・linux-ci は増えない
func assertCIPathAfterSync(t *testing.T, f *fixture, id string, before map[string]int, wait bool) {
	t.Helper()
	after := f.attemptsOf(id, afterPushSteps...)
	wantMore := map[string]int{"ci-decide": 1, "ci": 0, "linux-ci": 0}
	if wait {
		wantMore["ci"], wantMore["linux-ci"] = 1, 1
	}
	for _, st := range afterPushSteps {
		if after[st] != before[st]+wantMore[st] {
			t.Errorf("%s started %d times after the sync, want %d more than the %d before (wait=%v)", st, after[st], wantMore[st], before[st], wait)
		}
	}
	joined := strings.Join(f.lightEvents(id).all, " ")
	i := strings.LastIndex(joined, "publish:updated→ci-decide")
	if i < 0 {
		t.Fatalf("no publish:updated→ci-decide: %s", joined)
	}
	rest := joined[i:]
	if !wait {
		if !strings.Contains(rest, "ci-decide:skip→review") || strings.Contains(rest, "ci-decide:wait") {
			t.Errorf("after the push, want ci-decide:skip→review (a clean merge is not waited on again): %s", rest)
		}
		return
	}
	prev := 0
	for _, w := range []string{"ci-decide:wait→ci", "ci:", "ci-head:ok→linux-ci", "linux-ci:", "→review"} {
		j := strings.Index(rest[prev:], w)
		if j < 0 {
			t.Errorf("after the push, %q does not follow in order: %s", w, rest)
			return
		}
		prev += j + len(w)
	}
}

// assertPushedSyncHead は、取り込んだコミットが push された PR の先頭であることを確かめる: 取り込む前の先頭と宛先の先頭を親に持ち、
// メッセージの [skip ci] の有無が宣言のとおりで、宛先へは入れていない。
func assertPushedSyncHead(t *testing.T, f *fixture, head, base string, skip bool) {
	t.Helper()
	pushed := f.originHead()
	if pushed == head {
		t.Fatal("the sync commit was not pushed")
	}
	if got, want := git(t, f.origin, "rev-list", "--parents", "-n", "1", pushed), pushed+" "+head+" "+base; got != want {
		t.Errorf("the pushed head and its parents = %q, want %q", got, want)
	}
	msg := git(t, f.origin, "log", "-1", "--format=%B", pushed)
	if !strings.HasPrefix(msg, mergeMessage) {
		t.Errorf("the pushed head's message = %q, want a merge commit", msg)
	}
	if got := strings.Contains(msg, "[skip ci]"); got != skip {
		t.Errorf("the pushed head's message = %q, [skip ci] = %v, want %v", msg, got, skip)
	}
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times, want 0 (the PR is not landed after a sync)", n)
	}
}

// AC-8c28bfc2・AC-95542eaf・AC-428aad2f: 衝突なしで取り込んで中身が変わったとき、local・宣言なし・読めない宣言なら、取り込んだコミットを手元の品質ゲートに通してから push する。
// ci なら品質ゲートを回さずに push し、ci・linux-ci を経てレビュー待ちへ戻る。どちらも宛先へは入れない。skip_ci_on_push が真なら、push する先頭に [skip ci] がある。
func TestImplHeavySyncAfterReviewWithoutConflictRoutesByWhere(t *testing.T) {
	t.Parallel()
	for _, route := range []syncRoute{landRoute, mergeRoute} {
		for _, c := range noConflictAt[route.name] {
			t.Run(route.name+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				eachHeavy(t, func(t *testing.T, variant string) {
					r := newHeavyRun(t, variant, "")
					r.f.installSwitchableQualityRunnerEverywhere()
					r.declare(c)
					id, head, base := r.toReviewBehind(t, route, false)
					gateBefore := r.f.qualityRuns(id)
					ciBefore := r.f.attemptsOf(id, afterPushSteps...)
					prevOutcome := r.f.lastLinuxCIOutcome(id)
					r.enter(route, id, head)
					r.f.reviewWait(id)

					want := []string{route.sync + ":synced→check-route", "publish:updated→ci-decide"}
					if c.ci {
						want = append(want, "check-route:ci→publish")
					} else {
						want = append(want, "check-route:local→quality", "quality:pass→publish")
					}
					r.f.assertPath(id, want...)
					assertCIPathAfterSync(t, r.f, id, ciBefore, waitAfterSync(route, c, expectWaitAfterCleanMerge(prevOutcome)))
					joined := strings.Join(r.f.lightEvents(id).all, " ")
					if strings.Contains(joined, route.pushStep) {
						t.Errorf("%s ran although the sync changed the content: %s", route.pushStep, joined)
					}
					wantRuns := gateBefore
					if !c.ci {
						wantRuns++
					}
					if n := r.f.qualityRuns(id); n != wantRuns {
						t.Errorf("the local quality gate ran %d times, want %d", n, wantRuns)
					}
					assertPushedSyncHead(t, r.f, head, base, c.skip)
					if !c.ci {
						if got, want := r.f.lastQualitySHA(id), r.f.originHead(); got != want {
							t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, want)
						}
					}
				})
			})
		}
	}
}

// AC-f2bb296f・AC-428aad2f: 衝突を解いたコミットは、where に関わらず（ci でも）、手元の品質ゲートを通ってから push する（解いた後の確かめ → quality）。
// skip_ci_on_push が真なら、解いた後に push する先頭にも [skip ci] がある。
func TestImplHeavySyncAfterReviewWithAResolvedConflictAlwaysRunsTheGate(t *testing.T) {
	t.Parallel()
	for _, route := range []syncRoute{landRoute, mergeRoute} {
		for _, c := range []syncCase{ciSkip, ciNoSkip, localSkip, localNoSkip} {
			t.Run(route.name+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				eachHeavy(t, func(t *testing.T, variant string) {
					r := newHeavyRun(t, variant, "")
					r.f.installSwitchableQualityRunnerEverywhere()
					r.declare(c)
					r.resolve(route.resolveCall)
					id, head, _ := r.toReviewBehind(t, route, true)
					gateBefore := r.f.qualityRuns(id)
					ciBefore := r.f.attemptsOf(id, afterPushSteps...)
					r.enter(route, id, head)
					r.f.reviewWait(id)

					r.f.assertPath(id, route.sync+":conflict→"+route.resolve, route.resolve+":resolved→"+route.resolved, route.resolved+":synced→quality", "quality:pass→publish", "publish:updated→ci-decide")
					assertCIPathAfterSync(t, r.f, id, ciBefore, waitAfterSync(route, c, true))
					joined := strings.Join(r.f.lightEvents(id).all, " ")
					if strings.Contains(joined, "check-route:") && strings.Contains(joined, route.resolved+":synced→check-route") {
						t.Errorf("the resolved path went through check-route: %s", joined)
					}
					if strings.Contains(joined, route.pushStep) {
						t.Errorf("%s ran after the conflict was resolved: %s", route.pushStep, joined)
					}
					if n := r.f.qualityRuns(id); n != gateBefore+1 {
						t.Errorf("the local quality gate ran %d times, want %d (a resolved conflict always runs it)", n, gateBefore+1)
					}
					pushed := r.f.originHead()
					if pushed == head {
						t.Fatal("the resolved merge was not pushed")
					}
					if got := r.f.lastQualitySHA(id); got != pushed {
						t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, pushed)
					}
					if g := r.f.status(id).LinuxCI; waitAfterSync(route, c, true) && (g == nil || g.CommitSHA != pushed) {
						t.Errorf("linux_ci = %+v, want commit_sha = the pushed head %s (a conflict fix is waited on again)", g, pushed)
					}
					git(t, r.f.origin, "merge-base", "--is-ancestor", head, pushed)
					if msg := git(t, r.f.origin, "log", "-1", "--format=%B", pushed); strings.Contains(msg, "[skip ci]") != c.skip {
						t.Errorf("the resolved merge's message = %q, [skip ci] want %v", msg, c.skip)
					}
					if n := r.f.merges(); n != 0 {
						t.Errorf("gh pr merge was called %d times, want 0", n)
					}
				})
			})
		}
	}
}

// 品質ゲートが落ちて待ち（quality-failed）で止まっている間、origin の PR のブランチは取り込む前の先頭のままで、gh pr merge は呼ばれず、
// push のステップ（land-push・merge-push・publish の updated）も通らない。衝突なし（where が local）と、衝突を解いた後（where が ci）の両方。
// 待ちと回数の上限は最初の PR の前と同じものを使う。
func TestImplHeavySyncAfterReviewDoesNotPushWhileTheGateIsFailing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		clash bool
		c     syncCase
	}{
		{"no conflict, local", false, localSkip},
		{"resolved conflict, ci", true, ciSkip},
	}
	for _, route := range []syncRoute{landRoute, mergeRoute} {
		for _, k := range cases {
			t.Run(route.name+"/"+k.name, func(t *testing.T) {
				t.Parallel()
				eachHeavy(t, func(t *testing.T, variant string) {
					r := newHeavyRun(t, variant, "")
					r.f.installSwitchableQualityRunnerEverywhere()
					r.declare(k.c)
					if k.clash {
						r.resolve(route.resolveCall)
					}
					id, head, _ := r.toReviewBehind(t, route, k.clash)
					r.f.ghFile("quality-fail", "")
					r.enter(route, id, head)
					r.f.waitGate(id, "quality-failed")

					if got := r.f.originHead(); got != head {
						t.Errorf("the PR branch is at %s while quality-failed is open, want the unchanged head %s", got, head)
					}
					if n := r.f.merges(); n != 0 {
						t.Errorf("gh pr merge was called %d times, want 0", n)
					}
					r.f.assertPath(id, "quality:fail→quality-failed")
					joined := strings.Join(r.f.lightEvents(id).all, " ")
					for _, not := range []string{route.pushStep, "publish:updated"} {
						if strings.Contains(joined, not) {
							t.Errorf("%s ran although the quality gate failed: %s", not, joined)
						}
					}
				})
			})
		}
	}
}

// AC-b9c704b2: 重い実装の両方の版の組み込みの定義と、それを何も変えずに写した定義は、定義の検査（flow check）を通る。
func TestImplHeavyBuiltinAndCopyPassCheck(t *testing.T) {
	t.Parallel()
	for _, v := range heavyVariants {
		t.Run(v, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "5.3.0")
			f.checkPasses(v)
			name, _ := f.editCopyOf(v, nil)
			f.checkPasses(name)
		})
	}
}

// 重い実装の両方の版の組み込みの定義では、レビュー待ちの後の取り込みで何も変わらないとき（current）は push の段（land-push・merge-push）のまま。
// 中身が変わったとき（synced）だけが検査の道へ向かう。
func TestImplHeavyUnchangedSyncStillGoesToThePushStep(t *testing.T) {
	t.Parallel()
	for _, v := range heavyVariants {
		t.Run(v, func(t *testing.T) {
			t.Parallel()
			wf := loadSystemFlow(t, v)
			for step, want := range map[string]string{"land-sync": "land-push", "merge-sync": "merge-push"} {
				got := fullTransitionsOf(stepByID(wf, step))
				if got["current"] != "step:"+want {
					t.Errorf("%s.current = %q, want step:%s", step, got["current"], want)
				}
				if got["synced"] != "step:check-route" {
					t.Errorf("%s.synced = %q, want step:check-route", step, got["synced"])
				}
			}
		})
	}
}
