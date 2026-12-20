package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 標準の実装の Codex 版（impl-codex）が、Claude 版（impl）と同じく、宛先の宣言（.claude-harness/pr-check.json の where・skip_ci_on_push）を
// 効かせることを、偽の codex・claude・gh と実際の git（bare の origin）で通す（S2）。主の AI が Codex のワークスペースで impl を始める形で動かす。
// 宣言のファイルは実際に置き、scripts/pr-check-where.sh が出した値がそのまま後の段へ届く（値を手で差し込まない）。本物の GitHub は呼ばない。
//
// Codex の呼び出しの順は、実装(1)・レビュー(2)・[直し]・コミット。Claude は別系統のレビュー（peer-review）の 1 回だけ。

const implCodexMerge = "Merge remote-tracking branch 'origin/main'"

// implCodexRun は、impl-codex の 1 回の実行の用意。heavyRun と同じ形（mergeRev は使わない）。
type implCodexRun struct {
	*heavyRun
	c        *codexTicketFixture
	calls    int // レビュー待ちまでの Codex の起動の数（コミットまで）
	findings bool
}

func peerClean() string {
	return claudeStructured(map[string]any{"outcome": "reviewed", "summary": "0 件", "report": `{"findings":[],"unverified":[]}`}, 0.5)
}

// newImplCodexRun は、コミットのステップが file を足して msg でコミットする状態の実行を用意する。
// mode は "" / "advance"（実装の間に宛先が衝突なしで進む）/ "clash"（実装の間に宛先と衝突する）。findings なら、レビューが指摘ありで self-review-fix を通る。
func newImplCodexRun(t *testing.T, mode string, findings bool, file string) *implCodexRun {
	t.Helper()
	c := newImplCodexFixture(t)
	c.f.ghFile("checks", ciPass)
	c.respond(1, implementPass)
	c.f.respond(1, peerClean())
	r := &implCodexRun{c: c, findings: findings}
	commitN := 3
	if findings {
		c.respond(2, implCodexReview("findings", "claude", "complete", ""))
		c.respond(3, ticketFixPass())
		commitN = 4
	} else {
		c.respond(2, implCodexReview("clean", "claude", "complete", ""))
	}
	c.respond(commitN, ticketCommitPass())
	writeFile(t, filepath.Join(c.dir, fmt.Sprint(commitN)+".run"), commitScript(file, "feat: add the widget"), 0o644)
	r.calls = commitN
	switch mode {
	case "advance":
		writeFile(t, filepath.Join(c.dir, "1.run"), advanceScript(c.f), 0o644)
	case "clash":
		writeFile(t, filepath.Join(c.dir, "1.run"), clashScript(c.f), 0o644)
		r.resolve(commitN + 1)
	}
	r.heavyRun = &heavyRun{f: c.f,
		start: func(extra ...string) string {
			id := c.start("impl", extra...)
			c.waitReview(id)
			return id
		},
		resolve: r.resolve,
		afterFix: func(fixed string) {
			n := r.calls
			c.respond(n+1, ticketFixPass())
			c.respond(n+2, ticketCommitPass())
			writeFile(t, filepath.Join(c.dir, fmt.Sprint(n+2)+".run"), commitScript(fixed, "fix: repair the Linux failure"), 0o644)
		},
	}
	return r
}

func (r *implCodexRun) resolve(n int) {
	r.c.f.t.Helper()
	r.c.respond(n, map[string]any{"outcome": "resolved", "summary": "ok"})
	writeFile(r.c.f.t, filepath.Join(r.c.dir, fmt.Sprint(n)+".run"), clashResolveScript, 0o644)
}

func eachImplCodexRun(t *testing.T, mode string, findings bool, fn func(t *testing.T, r *implCodexRun)) {
	t.Helper()
	fn(t, newImplCodexRun(t, mode, findings, "widget.txt"))
}

// 宣言が真のとき、最初の publish が push する先頭のコミットのメッセージに [skip ci] があり、題名と本文はコミットのステップが書いたまま。
// 宣言が偽・無い・鍵なし・真偽値でない・知らない項目・壊れた JSON のときは付かない。where が local なら、品質ゲートの記録の先頭と push する先頭は同じ。
// どの道も commit → check-where → skip-ci-mark → sync と進む。（AC-066e2192・AC-68350a45・AC-4caf21c3）
func TestImplCodexMarksTheFirstPushedHeadOnlyWhenSkipCIOnPushIsTrue(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, decl, want string
	}{
		{"true", skipLocal, "feat: add the widget\n\n[skip ci]"},
		{"false", `{"where": "local", "skip_ci_on_push": false}`, "feat: add the widget"},
		{"no key", `{"where": "local"}`, "feat: add the widget"},
		{"no file", "", "feat: add the widget"},
		{"not a boolean", `{"where": "local", "skip_ci_on_push": "true"}`, "feat: add the widget"},
		{"unknown item", `{"where": "local", "skip_ci_on_push": true, "extra": 1}`, "feat: add the widget"},
		{"broken JSON", `{"where": "local", "skip_ci_on_push": tru`, "feat: add the widget"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eachImplCodexRun(t, "", false, func(t *testing.T, r *implCodexRun) {
				if tc.decl != "" {
					r.f.declarePRCheck(tc.decl, false)
				}
				id := r.start()
				if st := r.f.load(id); st.Workflow.ID != "impl-codex" {
					t.Fatalf("workflow = %q, want impl-codex", st.Workflow.ID)
				}
				mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "commit:committed→check-where", "check-where:ok→skip-ci-mark", "skip-ci-mark:ok→sync",
					"check-route:local→quality", "quality:pass→publish", "publish:opened→ci-decide")
				if got := r.f.originMessage(); got != tc.want {
					t.Errorf("the pushed head's message = %q, want %q", got, tc.want)
				}
				if got, want := r.f.lastQualitySHA(id), r.f.originHead(); got != want {
					t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, want)
				}
			})
		})
	}
}

// where が ci でも、宣言が真なら最初の push の先頭に印が付く（手元の品質ゲートは回さない）。
func TestImplCodexMarksTheFirstPushedHeadWhenWhereIsCI(t *testing.T) {
	t.Parallel()
	eachImplCodexRun(t, "", false, func(t *testing.T, r *implCodexRun) {
		r.f.declarePRCheck(skipCI, true)
		r.f.fakeCIAtTheBranchHead("success")
		id := r.start()
		mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "check-route:ci→publish", "ci:skipped→ci-head", "linux-ci:passed→review")
		if got := r.f.originMessage(); got != "feat: add the widget\n\n[skip ci]" {
			t.Errorf("the pushed head's message = %q", got)
		}
		if n := r.f.qualityRuns(id); n != 0 {
			t.Errorf("the local quality gate ran %d times, want 0", n)
		}
	})
}

// 直しのステップ（self-review-fix）の後に commit を通った 2 つ目のコミットも、where が local・ci のどちらでも印が付く。
func TestImplCodexMarksTheCommitAfterSelfReviewFix(t *testing.T) {
	t.Parallel()
	for name, decl := range map[string]string{"local": skipLocal, "ci": skipCI} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eachImplCodexRun(t, "", true, func(t *testing.T, r *implCodexRun) {
				r.f.declarePRCheck(decl, name == "ci")
				if name == "ci" {
					r.f.fakeCIAtTheBranchHead("success")
				}
				id := r.start()
				mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "self-review:findings→self-review-fix", "self-review-fix:pass→commit", "commit:committed→check-where", "skip-ci-mark:ok→sync")
				if got := r.f.originMessage(); got != "feat: add the widget\n\n[skip ci]" {
					t.Errorf("the pushed head's message = %q", got)
				}
			})
		})
	}
}

// 直しのステップ（fix。Linux の CI が 2 回落ちた後）の後に commit を通った 2 回目の push の先頭にも印が付く。1 回目に push 済みの先頭は書き換わらず親として残る。
func TestImplCodexMarksTheCommitAfterFixAndKeepsThePushedHead(t *testing.T) {
	t.Parallel()
	eachImplCodexRun(t, "", false, func(t *testing.T, r *implCodexRun) {
		r.f.declarePRCheck(skipCI, true)
		r.f.fakeCIAtTheBranchHead("failure", "failure", "success")
		r.afterFix("fix.txt")
		id := r.start()
		mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "linux-ci-red:failed→fix", "fix:pass→commit", "commit:committed→check-where", "skip-ci-mark:ok→sync", "linux-ci:passed→review")
		if got := r.f.originMessage(); got != "fix: repair the Linux failure\n\n[skip ci]" {
			t.Errorf("the pushed head's message = %q", got)
		}
		if got := git(t, r.f.origin, "log", "-1", "--format=%B", r.f.branch+"^"); got != "feat: add the widget\n\n[skip ci]" {
			t.Errorf("the first push's head = %q (it was pushed once and must stay as it was)", got)
		}
	})
}

// PR を出す前の取り込み: 宛先が実装の間に衝突なしで進んだとき、push する先頭は取り込みのマージのコミットで、宣言が真なら本文に [skip ci] があり、
// 題名は変わらない。偽・宣言なしなら本文は変わらない。衝突を解いたときも、真なら先頭に印がある。（AC-dc024050・AC-68350a45）
func TestImplCodexFirstPushAfterTheTargetAdvanced(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, mode, decl, msg string
	}{
		{"synced true", "advance", skipLocal, implCodexMerge + "\n\n[skip ci]"},
		{"synced false", "advance", `{"where": "local", "skip_ci_on_push": false}`, implCodexMerge},
		{"synced no file", "advance", "", implCodexMerge},
		{"synced not a boolean", "advance", `{"where": "local", "skip_ci_on_push": 1}`, implCodexMerge},
		{"synced broken JSON", "advance", `{"where": `, implCodexMerge},
		{"resolved true", "clash", skipLocal, "[skip ci]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eachImplCodexRun(t, tc.mode, false, func(t *testing.T, r *implCodexRun) {
				if tc.decl != "" {
					r.f.declarePRCheck(tc.decl, false)
				}
				id := r.start()
				joined := strings.Join(r.f.lightEvents(id).all, " ")
				if tc.mode == "clash" {
					mustContainAll(t, joined, "sync:conflict→sync-resolve", "sync-resolve:resolved→sync-resolved", "sync-resolved:synced→quality", "quality:pass→publish")
					if got := r.f.originMessage(); !strings.Contains(got, "[skip ci]") {
						t.Errorf("the resolved merge's message = %q, want [skip ci]", got)
					}
				} else {
					mustContainAll(t, joined, "sync:synced→check-route", "check-route:local→quality", "quality:pass→publish")
					if got := r.f.originMessage(); got != tc.msg {
						t.Errorf("the merge commit's message = %q, want %q", got, tc.msg)
					}
				}
				if q, h := r.f.lastQualitySHA(id), r.f.originHead(); q != h {
					t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", q, h)
				}
			})
		})
	}
}

// レビュー待ちの後の取り込み（land-sync）で中身が変わった（synced）とき、宣言が真なら、取り込みのマージのコミットに [skip ci] が付く。
// 衝突を解いた（land-sync-resolved）ときも、解いたマージのコミットに印がある。（AC-dc024050）
func TestImplCodexLandSyncMarksTheMergeCommit(t *testing.T) {
	t.Parallel()
	t.Run("synced", func(t *testing.T) {
		t.Parallel()
		eachImplCodexRun(t, "", false, func(t *testing.T, r *implCodexRun) {
			r.f.declarePRCheck(skipLocal, false)
			id := r.start()
			head := r.f.originHead()
			r.f.setPR("OPEN", head, "")
			_, base := r.f.moveMainWithoutConflict()
			r.f.ghFile("pr-head-ref", r.f.origin+"\nrefs/heads/"+r.f.branch+"\n")
			r.f.landByResume(id, head)
			r.f.reviewWait(id)
			mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "land:behind→land-sync", "land-sync:synced→check-route")
			pushed := r.f.originHead()
			if got, want := git(t, r.f.origin, "rev-list", "--parents", "-n", "1", pushed), pushed+" "+head+" "+base; got != want {
				t.Errorf("the pushed head and its parents = %q, want %q", got, want)
			}
			if got := git(t, r.f.origin, "log", "-1", "--format=%B", pushed); got != implCodexMerge+"\n\n[skip ci]" {
				t.Errorf("the merge commit's message = %q", got)
			}
			if got := r.f.lastQualitySHA(id); got != pushed {
				t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, pushed)
			}
		})
	})
	t.Run("resolved", func(t *testing.T) {
		t.Parallel()
		eachImplCodexRun(t, "", false, func(t *testing.T, r *implCodexRun) {
			r.f.declarePRCheck(skipLocal, false)
			id := r.start()
			head := r.f.clashWithMain(id)
			r.resolve(r.calls + 1)
			r.f.landByResume(id, head)
			r.f.reviewWait(id)
			mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "land:behind→land-sync", "land-sync:conflict→land-sync-resolve", "land-sync-resolve:resolved→land-sync-resolved", "land-sync-resolved:synced→quality", "quality:pass→publish")
			pushed := r.f.originHead()
			if got := git(t, r.f.origin, "log", "-1", "--format=%B", pushed); !strings.Contains(got, "[skip ci]") {
				t.Errorf("the resolved merge's message = %q, want [skip ci]", got)
			}
			if got := r.f.lastQualitySHA(id); got != pushed {
				t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, pushed)
			}
		})
	})
	t.Run("not a true declaration", func(t *testing.T) {
		t.Parallel()
		eachImplCodexRun(t, "", false, func(t *testing.T, r *implCodexRun) {
			r.f.declarePRCheck(`{"where": "local", "skip_ci_on_push": false}`, false)
			id := r.start()
			head := r.f.originHead()
			r.f.setPR("OPEN", head, "")
			r.f.moveMainWithoutConflict()
			r.f.ghFile("pr-head-ref", r.f.origin+"\nrefs/heads/"+r.f.branch+"\n")
			r.f.landByResume(id, head)
			r.f.reviewWait(id)
			if got := r.f.originMessage(); got != implCodexMerge {
				t.Errorf("the merge commit's message = %q, want it unchanged", got)
			}
		})
	})
}

// レビュー待ちの後の取り込みで何も変わらない（current）とき、push する先頭は変わらず、付いていた印も残る。
func TestImplCodexLandSyncKeepsTheMarkWhenNothingChanges(t *testing.T) {
	t.Parallel()
	eachImplCodexRun(t, "", false, func(t *testing.T, r *implCodexRun) {
		r.f.declarePRCheck(skipLocal, false)
		id := r.start()
		head := r.f.originHead()
		r.f.setPR("OPEN", head, "")
		old, _ := r.f.moveMainWithoutConflict()
		r.f.installBaseRewindHook(old)
		r.f.ghFile("pr-head-ref", r.f.origin+"\nrefs/heads/"+r.f.branch+"\n")
		r.f.landByResume(id, head)
		r.f.reviewWait(id)
		mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "land:behind→land-sync", "land-sync:current→land-push", "land-push:unchanged→review")
		if got := r.f.originHead(); got != head {
			t.Errorf("origin head = %s, want it unchanged %s", got, head)
		}
		if got := r.f.originMessage(); got != "feat: add the widget\n\n[skip ci]" {
			t.Errorf("the head land-push pushes has the message %q", got)
		}
	})
}

// 宛先へ入れる squash の題名と本文に、宣言が真でも [skip ci] を含めない（本文は明示して渡す。PR の題名に印があっても外す）。
// 宣言が真でないとき・読めないときは、渡す引数は変更の前と同じ（本文を足さず、題名はそのまま）。（AC-8a9cdd0e・AC-68350a45）
func TestImplCodexSquashToTheTargetNeverCarriesSkipCI(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, decl string
		marked     bool
	}{
		{"true", skipLocal, true},
		{"false", `{"where": "local", "skip_ci_on_push": false}`, false},
		{"no key", `{"where": "local"}`, false},
		{"no file", "", false},
		{"not a boolean", `{"where": "local", "skip_ci_on_push": "true"}`, false},
		{"unknown item", `{"where": "local", "skip_ci_on_push": true, "extra": 1}`, false},
		{"broken JSON", `{"where": "local", "skip_ci_on_push": tru`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eachImplCodexRun(t, "", false, func(t *testing.T, r *implCodexRun) {
				if tc.decl != "" {
					r.f.declarePRCheck(tc.decl, false)
				}
				id := r.start()
				head := r.f.originHead()
				r.f.setPR("OPEN", head, "")
				r.f.ghFile("pr-view.json", withTitle(prViewJSON("OPEN", head, "main", false)))
				r.f.ghFile("merge.then", withTitle(prViewJSON("MERGED", head, "main", false)))
				r.f.landByResume(id, head)
				r.f.waitState(id, "succeeded")
				r.f.waitRunnerExit(id)
				calls, err := os.ReadFile(filepath.Join(r.f.ghDir, "calls"))
				if err != nil {
					t.Fatal(err)
				}
				line := ""
				for _, l := range strings.Split(string(calls), "\n") {
					if strings.HasPrefix(l, "pr\tmerge\t") {
						line = l
					}
				}
				prefix := "pr\tmerge\t7\t--squash\t--match-head-commit\t" + head
				if tc.marked {
					if !strings.HasPrefix(line, prefix) || !strings.Contains(line, "\t--body\t") || !strings.Contains(line, "\t--subject\tfeat: add the widget (#7)") {
						t.Errorf("the squash call = %q, want an explicit body and the subject without [skip ci]", line)
					}
					if strings.Contains(line, "[skip ci]") {
						t.Errorf("the squash call carries [skip ci]: %q", line)
					}
					return
				}
				// 変更の前と同じ: 本文は足さず、題名は PR の題名のまま。
				if want := prefix + "\t--subject\tfeat: add the widget [skip ci] (#7)"; line != want {
					t.Errorf("the squash call = %q, want the unchanged %q", line, want)
				}
			})
		})
	}
}

// 宣言が真でも、レビュー対応（respond）が push したコミットに flywheel は印を付けない。quality → publish を通っても、push された先頭は変わらない。（AC-f4ee3b64）
func TestImplCodexDoesNotMarkTheCommitRespondPushes(t *testing.T) {
	t.Parallel()
	eachImplCodexRun(t, "", false, func(t *testing.T, r *implCodexRun) {
		r.f.declarePRCheck(skipLocal, false)
		id := r.start()
		before := r.f.originHead()
		r.f.setPR("OPEN", before, "")
		n := r.calls + 1
		r.c.respond(n, map[string]any{"outcome": "pushed", "summary": "直した", "human_question": ""})
		// respond が push した直後の SHA を、偽の codex の側で記録する（あとで書き換わっても検出できるように）。
		pushedFile := filepath.Join(r.c.dir, "respond-pushed.sha")
		writeFile(t, filepath.Join(r.c.dir, fmt.Sprint(n)+".run"),
			"echo responded > respond.txt && git add respond.txt && git commit -q -m 'fix: respond' && git push -q origin HEAD:"+r.f.branch+" && git rev-parse HEAD > "+pushedFile+"\n", 0o644)
		r.f.respondByResume(id)
		r.f.reviewWait(id)
		mustContainAll(t, strings.Join(r.f.lightEvents(id).all, " "), "review:respond→respond", "respond:pushed→quality", "quality:pass→publish", "publish:updated→ci-decide")
		raw, err := os.ReadFile(pushedFile)
		if err != nil {
			t.Fatalf("respond did not record its pushed SHA: %v", err)
		}
		pushed := strings.TrimSpace(string(raw))
		if pushed == "" || pushed == before {
			t.Fatalf("respond did not push (recorded %q, before %s)", pushed, before)
		}
		if got := r.f.originMessage(); got != "fix: respond" {
			t.Errorf("the respond commit's message = %q, want it unmarked", got)
		}
		if got := git(t, r.f.origin, "rev-parse", r.f.branch); got != pushed {
			t.Errorf("origin head = %s, want the respond commit %s", got, pushed)
		}
		if got := r.f.lastQualitySHA(id); got != pushed {
			t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, pushed)
		}
	})
}

// 組み込みの impl-codex と、それを何も変えずに写した定義が、flywheel flow check と同じ検査を通る。（AC-f3e08267）
func TestImplCodexAndItsCopyPassTheDefinitionCheck(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.4.0")
	if d := f.checkName("impl-codex"); !d.OK {
		t.Errorf("flow check impl-codex: %+v", d.Problems)
	}
	f.copyFlow("impl-codex", "impl-codex-copy")
	if d := f.checkName("impl-codex-copy"); !d.OK {
		t.Errorf("flow check impl-codex-copy: %+v", d.Problems)
	}
}
