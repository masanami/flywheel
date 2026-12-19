package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 重い実装（impl-heavy・impl-heavy-codex）が、標準の実装と同じく、宛先の宣言（.claude-harness/pr-check.json の where・skip_ci_on_push）を効かせることを、
// 偽の claude・codex・gh と実際の git（bare の origin）で、両方の版について確かめる（S6）。本物の GitHub は呼ばない。

// heavyRun は、重い実装の 1 つの版の実行。
type heavyRun struct {
	f        *fixture
	start    func(extra ...string) string // 始めて、レビュー待ちまで進める
	mergeRev func(head string)            // 統合ブランチへ入れる確かめ（merge-review）が approve を返すようにする
	resolve  func(n int)                  // n 回目の AI の呼び出し（衝突を解くステップ）が、衝突を解いてマージのコミットを作るようにする
	afterFix func(file string)            // Linux の CI が落ちて fix へ進んだ後の応答（直す・レビュー・コミット）を足す。コミットは file を足す
}

func commitScript(file, msg string) string {
	return fmt.Sprintf("mkdir -p $(dirname %s) && echo %s > %s && git add %s && git commit -q -m %q\n", file, file, file, file, msg)
}

// clashScript は、実装のステップが作業ブランチと宛先（main）が同じファイルを別の中身で足す状態を作る。
func clashScript(f *fixture) string {
	return fmt.Sprintf(`set -e
echo "from the branch" > clash.txt && git add clash.txt && git commit -q -m "branch side"
cd %q
echo "from main" > clash.txt && git add clash.txt
git -c user.name=t -c user.email=t@example.com commit -q -m "main side" && git push -q origin main
`, f.repo)
}

// advanceScript は、実装のステップの間に宛先（main）が衝突しない変更で進む状態を作る（sync は synced になる）。
func advanceScript(f *fixture) string {
	return fmt.Sprintf(`set -e
cd %q
echo "main moved" > other.txt && git add other.txt
git -c user.name=t -c user.email=t@example.com commit -q -m "main moves" && git push -q origin main
`, f.repo)
}

const clashResolveScript = "echo both > clash.txt && git add clash.txt && git commit -q --no-edit\n"

var heavyVariants = []string{"impl-heavy", "impl-heavy-codex"}

// newHeavyRun は、コミットのステップがファイル widget.txt を足して feat: add the widget でコミットする状態の実行を用意する。clash なら、
// 実装の間に宛先と衝突し、取り込みの衝突を直すステップが直す。
func newHeavyRun(t *testing.T, variant string, mode string) *heavyRun {
	t.Helper()
	return newHeavyRunFile(t, variant, mode, "widget.txt")
}

// newHeavyRunFile は newHeavyRun の、コミットが足すファイルを選べる版（Linux で壊れうる規則に当たるパスを足したいとき）。
func newHeavyRunFile(t *testing.T, variant string, mode string, file string) *heavyRun {
	t.Helper()
	if variant == "impl-heavy" {
		f := newV2Fixture(t, analyzeV2("no", "no"), implementOKV2(), reviewCleanV2(), commitOK())
		f.branch = v2Branch
		f.commitsAs(4, file, "feat: add the widget")
		switch mode {
		case "clash":
			writeFile(t, filepath.Join(f.fdir, "responses", "2.run"), clashScript(f), 0o644)
			f.resolveClashAs(5)
		case "advance":
			writeFile(t, filepath.Join(f.fdir, "responses", "2.run"), advanceScript(f), 0o644)
		}
		return &heavyRun{f: f,
			start: func(extra ...string) string {
				id := f.startV2(extra...)
				f.reviewWait(id)
				return id
			},
			mergeRev: func(head string) {
				f.respond(5, claudeStructured(map[string]any{"outcome": "approve", "summary": "確かめの結果: approve", "reviewed_head": head}, 0.5))
			},
			resolve: f.resolveClashAs,
			afterFix: func(fixed string) {
				f.respond(5, fixPass())
				f.respond(6, reviewCleanV2())
				f.respond(7, commitOK())
				f.commitsAs(7, fixed, "fix: repair the Linux failure")
			},
		}
	}
	c := newCodexTicketFixture(t)
	c.f.branch = v2Branch
	c.f.ghFile("checks", ciPass)
	c.respond(1, implHeavyCodexAnalyze())
	c.respond(2, implementResultV2(criteriaV2()))
	c.f.respond(1, claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5))
	c.respond(3, implHeavyCodexReview("clean", "claude", "complete", ""))
	c.respond(4, ticketCommitPass())
	writeFile(t, filepath.Join(c.dir, "4.run"), commitScript(file, "feat: add the widget"), 0o644)
	if mode == "advance" {
		writeFile(t, filepath.Join(c.dir, "2.run"), advanceScript(c.f), 0o644)
	}
	if mode == "clash" {
		writeFile(t, filepath.Join(c.dir, "2.run"), clashScript(c.f), 0o644)
		c.respond(5, map[string]any{"outcome": "resolved", "summary": "ok"})
		writeFile(t, filepath.Join(c.dir, "5.run"), clashResolveScript, 0o644)
	}
	return &heavyRun{f: c.f,
		start: func(extra ...string) string {
			id := c.start("impl-heavy", extra...)
			c.waitReview(id)
			return id
		},
		mergeRev: func(head string) {
			c.respond(5, map[string]any{"outcome": "approve", "summary": "確かめの結果: approve", "reviewed_head": head})
		},
		resolve: func(n int) {
			c.respond(n, map[string]any{"outcome": "resolved", "summary": "ok"})
			writeFile(t, filepath.Join(c.dir, fmt.Sprint(n)+".run"), clashResolveScript, 0o644)
		},
		afterFix: func(fixed string) {
			c.respond(5, map[string]any{"outcome": "pass", "summary": "fixed", "deviation_report": ""})
			c.f.respond(2, claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5))
			c.respond(6, implHeavyCodexReview("clean", "claude", "complete", ""))
			c.respond(7, ticketCommitPass())
			writeFile(t, filepath.Join(c.dir, "7.run"), commitScript(fixed, "fix: repair the Linux failure"), 0o644)
		},
	}
}

// withTitle は、題名に [skip ci] を含む PR の gh pr view の応答にする（squash の題名から印が除かれることを見るため）。
func withTitle(view string) string {
	return strings.Replace(view, `{"state"`, `{"title":"feat: add the widget [skip ci]","state"`, 1)
}

func eachHeavy(t *testing.T, fn func(t *testing.T, variant string)) {
	t.Helper()
	for _, v := range heavyVariants {
		t.Run(v, func(t *testing.T) {
			t.Parallel()
			fn(t, v)
		})
	}
}

// skip_ci_on_push が真のとき、最初の publish が push する先頭のコミットのメッセージに [skip ci] がある。偽・宣言なし・読めないときは付かない。
// where が local なら手元の品質ゲートが記録した先頭と push する先頭は同じ。（AC-428aad2f・AC-ef266c8e）
func TestImplHeavyMarksTheFirstPushedHeadOnlyWhenSkipCIOnPushIsTrue(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, decl, want string
	}{
		{"true", skipLocal, "feat: add the widget\n\n[skip ci]"},
		{"false", `{"where": "local", "skip_ci_on_push": false}`, "feat: add the widget"},
		{"no key", `{"where": "local"}`, "feat: add the widget"},
		{"no file", "", "feat: add the widget"},
		{"broken JSON", `{"where": "local", "skip_ci_on_push": tru`, "feat: add the widget"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			eachHeavy(t, func(t *testing.T, variant string) {
				r := newHeavyRun(t, variant, "")
				if c.decl != "" {
					r.f.declarePRCheck(c.decl, false)
				}
				id := r.start()
				mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "commit:committed→check-where", "check-where:ok→skip-ci-mark", "skip-ci-mark:ok→sync",
					"check-route:local→quality", "quality:pass→publish", "publish:opened→ci-decide")
				if got := r.f.originMessage(); got != c.want {
					t.Errorf("the pushed head's message = %q, want %q", got, c.want)
				}
				if got, want := r.f.lastQualitySHA(id), r.f.originHead(); got != want {
					t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, want)
				}
			})
		})
	}
}

// where が ci で衝突なしなら、手元の品質ゲートを回さずに PR を出す。where が local・宣言なし・読めないときは、PR の前に手元の品質ゲートを回す。
// （AC-a8929760・AC-c1f9d641）
func TestImplHeavyRunsTheLocalGateBeforeThePRUnlessWhereIsCI(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, decl string
		ci         bool // true なら where: ci（手動で起動できる CI と、PR では CI が走らない宣言も置く）
		route      string
		gateRuns   int
	}{
		{"ci", `{"where": "ci"}`, true, "check-route:ci→publish", 0},
		{"local", `{"where": "local"}`, false, "check-route:local→quality", 1},
		{"unknown value", `{"where": "elsewhere"}`, false, "check-route:local→quality", 1},
		{"no declaration", "", false, "check-route:local→quality", 1},
		{"broken JSON", `{"where": "ci"`, false, "check-route:local→quality", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			eachHeavy(t, func(t *testing.T, variant string) {
				r := newHeavyRun(t, variant, "")
				if c.decl != "" {
					r.f.declarePRCheck(c.decl, c.ci)
				}
				if c.ci {
					r.f.fakeCIAtTheBranchHead("success")
				}
				id := r.start()
				mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "sync:current→check-route", c.route, "publish:opened→ci-decide")
				// 待つ作業は、ci・linux-ci を通ってからレビュー待ちに入る（where: ci で品質ゲートが 0 回でも同じ）
				assertOrdered(t, strings.Join(r.f.lightEvents(id).all, " "), "publish:opened→ci-decide", "ci-decide:wait→ci", "ci-head:ok→linux-ci", "linux-ci:", "→review")
				if n := r.f.qualityRuns(id); n != c.gateRuns {
					t.Errorf("the local quality gate ran %d times, want %d", n, c.gateRuns)
				}
			})
		})
	}
}

// 取り込みで衝突を解いたときは、where が ci でも、PR の前に手元の品質ゲートを回す（sync-resolved を通り、check-route は通らない）。（AC-c450540e）
func TestImplHeavyRunsTheLocalGateAfterResolvingAConflictEvenWhenWhereIsCI(t *testing.T) {
	t.Parallel()
	eachHeavy(t, func(t *testing.T, variant string) {
		r := newHeavyRun(t, variant, "clash")
		r.f.declareCheckInCI()
		r.f.fakeCIAtTheBranchHead("success")
		id := r.start()
		joined := strings.Join(r.f.lightEvents(id).all, " ")
		mustContainAll(t, joined, "sync:conflict→sync-resolve", "sync-resolve:resolved→sync-resolved", "sync-resolved:synced→quality", "quality:pass→publish")
		if strings.Contains(joined, "check-route:") {
			t.Errorf("the conflict path went through check-route: %s", joined)
		}
		if n := r.f.qualityRuns(id); n != 1 {
			t.Errorf("the local quality gate ran %d times, want 1", n)
		}
	})
}

// where が ci なのに PR で CI が走らない（none・skipped）とき、Linux で壊れうる変更かどうかに関わらず、linux-ci が PR の先頭で CI を起動する。
// where が local のとき、または PR の CI が通った（green）ときは、規則に当たらなければ起動しない。（AC-cbc34dda）
func TestImplHeavyStartsCIOnlyWhenWhereIsCIAndThePRRunsNone(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, decl  string
		afterMerge  bool // PR では CI が走らない宣言（ci: skipped）
		ciDispatchs int
		want        string
	}{
		{"ci and skipped", `{"where": "ci"}`, true, 1, "ci:skipped→ci-head"},
		{"local and skipped", `{"where": "local"}`, true, 0, "ci:skipped→ci-head"},
		{"ci and green", `{"where": "ci"}`, false, 0, "ci:green→ci-head"},
		{"local and green", `{"where": "local"}`, false, 0, "ci:green→ci-head"},
		{"ci and none", `{"where": "ci"}`, false, 1, "ci:none→ci-head"},
		{"local and none", `{"where": "local"}`, false, 0, "ci:none→ci-head"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			eachHeavy(t, func(t *testing.T, variant string) {
				r := newHeavyRun(t, variant, "")
				r.f.declarePRCheck(c.decl, c.afterMerge)
				if !c.afterMerge {
					r.f.addDispatchableCI()
				}
				r.f.fakeCIAtTheBranchHead("success")
				if strings.HasSuffix(c.name, "none") { // PR にチェックが現れない（CI 未設定）。待ちは偽の sleep で飛ばす
					r.f.ghFile("checks", ciNone)
					r.f.setRunnerEnv("POLL_SLEEP_CMD", "true")
				}
				id := r.start()
				mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), c.want)
				if n := r.f.ciDispatches(); n != c.ciDispatchs {
					t.Errorf("CI was dispatched %d times, want %d", n, c.ciDispatchs)
				}
			})
		})
	}
}

// 宛先へ入れる squash（レビュー待ちの land と、統合ブランチ宛ての ready からの merge）の題名と本文に、skip_ci_on_push が真でも [skip ci] を含めない。
// （AC-7bd583c6）
func TestImplHeavySquashToTheTargetNeverCarriesSkipCI(t *testing.T) {
	t.Parallel()
	mergeLine := func(t *testing.T, f *fixture) string {
		t.Helper()
		calls, err := os.ReadFile(filepath.Join(f.ghDir, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(string(calls), "\n") {
			if strings.HasPrefix(l, "pr\tmerge\t") {
				return l
			}
		}
		t.Fatalf("gh pr merge was not called:\n%s", calls)
		return ""
	}
	t.Run("land", func(t *testing.T) {
		t.Parallel()
		eachHeavy(t, func(t *testing.T, variant string) {
			r := newHeavyRun(t, variant, "")
			r.f.declarePRCheck(skipLocal, false)
			id := r.start()
			head := r.f.originHead()
			if got := r.f.originMessage(); !strings.Contains(got, "[skip ci]") {
				t.Fatalf("the pushed head's message = %q, want [skip ci]", got)
			}
			r.f.setPR("OPEN", head, "")
			r.f.ghFile("pr-view.json", withTitle(prViewJSON("OPEN", head, "main", false)))
			r.f.ghFile("merge.then", withTitle(prViewJSON("MERGED", head, "main", false)))
			r.f.landByResume(id, head)
			r.f.waitState(id, "succeeded")
			r.f.waitRunnerExit(id)
			line := mergeLine(t, r.f)
			if !strings.HasPrefix(line, "pr\tmerge\t7\t--squash\t--match-head-commit\t"+head) || !strings.Contains(line, "\t--body\t") || !strings.Contains(line, "\t--subject\tfeat: add the widget (#7)") {
				t.Errorf("the squash call = %q, want an explicit body and the subject without [skip ci]", line)
			}
			if strings.Contains(line, "[skip ci]") {
				t.Errorf("the squash call carries [skip ci]: %q", line)
			}
		})
	})
	t.Run("merge", func(t *testing.T) {
		t.Parallel()
		eachHeavy(t, func(t *testing.T, variant string) {
			r := newHeavyRun(t, variant, "")
			r.f.declarePRCheck(skipLocal, false)
			id := r.start("uses_integration=true", "challenge_id=C-1")
			head := r.f.originHead()
			git(t, r.f.origin, "update-ref", "refs/pull/7/head", head)
			r.f.ghFile("pr-view.json", withTitle(prViewJSON("OPEN", head, integrationBase, false)))
			r.mergeRev(head)
			r.f.ghFile("merge.then", withTitle(prViewJSON("MERGED", head, integrationBase, false)))
			r.f.ready(id)
			r.f.waitState(id, "succeeded")
			r.f.waitRunnerExit(id)
			r.f.assertPath(id, "merge-route:integration→merge-review", "merge-review:approve→merge", "merge:landed→cleanup")
			line := mergeLine(t, r.f)
			if !strings.HasPrefix(line, "pr\tmerge\t7\t--squash\t--match-head-commit\t"+head) || !strings.Contains(line, "\t--body\t") || !strings.Contains(line, "\t--subject\tfeat: add the widget (#7)") {
				t.Errorf("the squash call = %q, want an explicit body and the subject without [skip ci]", line)
			}
			if strings.Contains(line, "[skip ci]") {
				t.Errorf("the squash call carries [skip ci]: %q", line)
			}
		})
	})
}

// レビュー待ちの後の取り込み（land-sync）で中身が変わったとき、skip_ci_on_push が真なら、取り込みのマージのコミットに [skip ci] が付く。
// 取り込んだ後の先頭を手元の品質ゲートに通す道は impl_heavy_land_sync_test.go が確かめる（publish は同じマージのコミットを push する）。
func TestImplHeavyLandSyncMarksTheMergeCommitWhenSkipCIOnPushIsTrue(t *testing.T) {
	t.Parallel()
	eachHeavy(t, func(t *testing.T, variant string) {
		r := newHeavyRun(t, variant, "")
		r.f.declarePRCheck(skipLocal, false)
		id := r.start()
		head := r.f.originHead()
		r.f.setPR("OPEN", head, "")
		_, base := r.f.moveMainWithoutConflict()
		r.f.ghFile("pr-head-ref", r.f.origin+"\nrefs/heads/"+r.f.branch+"\n")
		r.f.landByResume(id, head)
		r.f.reviewWait(id)
		mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "land:behind→land-sync")
		pushed := r.f.originHead()
		if got, want := git(t, r.f.origin, "rev-list", "--parents", "-n", "1", pushed), pushed+" "+head+" "+base; got != want {
			t.Errorf("the pushed head and its parents = %q, want %q", got, want)
		}
		if got := git(t, r.f.origin, "log", "-1", "--format=%B", pushed); got != "Merge remote-tracking branch 'origin/main'\n\n[skip ci]" {
			t.Errorf("the merge commit's message = %q", got)
		}
	})
}

// 宛先が実装の間に衝突なしで進んだ（sync が synced）とき、最初の publish が push する先頭は取り込みのマージのコミットで、
// skip_ci_on_push が真なら本文に [skip ci] があり、偽・宣言なしなら無い。where が local なら取り込んだ先頭を手元の品質ゲートに通し、ci なら通さない。
// 衝突を解いた（sync-resolved）ときも、真なら先頭に [skip ci] があり、品質ゲートを回す。（AC-428aad2f・AC-ef266c8e・AC-a8929760・AC-c1f9d641・AC-c450540e）
func TestImplHeavyFirstPushAfterTheTargetAdvancedByDeclaration(t *testing.T) {
	t.Parallel()
	const merge = "Merge remote-tracking branch 'origin/main'"
	cases := []struct {
		name, mode, decl, route, msg string
		gate                         int
	}{
		{"synced local skip", "advance", skipLocal, "sync:synced→check-route check-route:local→quality", merge + "\n\n[skip ci]", 1},
		{"synced local no skip", "advance", `{"where": "local", "skip_ci_on_push": false}`, "check-route:local→quality", merge, 1},
		{"synced no declaration", "advance", "", "check-route:local→quality", merge, 1},
		{"synced ci skip", "advance", skipCI, "check-route:ci→publish", merge + "\n\n[skip ci]", 0},
		{"synced ci no skip", "advance", `{"where": "ci"}`, "check-route:ci→publish", merge, 0},
		{"resolved ci skip", "clash", skipCI, "sync-resolved:synced→quality", "Merge remote-tracking branch 'origin/main'", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			eachHeavy(t, func(t *testing.T, variant string) {
				r := newHeavyRun(t, variant, c.mode)
				if c.decl != "" {
					r.f.declarePRCheck(c.decl, strings.Contains(c.decl, `"ci"`))
				}
				if c.gate == 0 {
					r.f.fakeCIAtTheBranchHead("success")
				}
				id := r.start()
				joined := strings.Join(r.f.lightEvents(id).all, " ")
				mustContainAll(t, joined, strings.Fields(c.route)...)
				if n := r.f.qualityRuns(id); n != c.gate {
					t.Errorf("the local quality gate ran %d times, want %d", n, c.gate)
				}
				got := r.f.originMessage()
				if c.mode == "clash" { // 衝突を解いたマージの題名は git が残した文面。本文の印の有無だけを見る
					if !strings.Contains(got, "[skip ci]") {
						t.Errorf("the resolved merge's message = %q, want [skip ci]", got)
					}
					return
				}
				if got != c.msg {
					t.Errorf("the pushed head's message = %q, want %q", got, c.msg)
				}
				if c.gate == 1 {
					if q, h := r.f.lastQualitySHA(id), r.f.originHead(); q != h {
						t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", q, h)
					}
				}
			})
		})
	}
}
