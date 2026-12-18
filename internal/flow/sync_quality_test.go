package flow

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// 取り込みの後の品質ゲート: レビュー待ちの後に宛先（統合ブランチ）の先頭を取り込み、衝突を直したとき、直したマージのコミットは
// 品質ゲート（quality）を通ってからでないと PR のブランチへ push されない。落ちたら直し（fix）へ進み、通った先頭だけが push される。

// installSwitchableQualityRunner は、品質ゲートの runner を、標識のファイルで結果を切り替えられるものにする。
// $FAKE_GH_DIR/quality-fail があれば fail を返す。quality-fail-once もあれば、1 回返したら両方を消す。
func (f *fixture) installSwitchableQualityRunner() {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.plugin, "scripts", "quality-check-runner.sh"), switchableQualityRunner, 0o755)
}

// installSwitchableQualityRunnerEverywhere は、プラグインの runner に加え、システムの資材の写し（scripts/lib/quality-check-runner.sh。
// 重い実装・標準の実装の品質ゲートが使う）も、同じ切り替えられる runner にする。
func (f *fixture) installSwitchableQualityRunnerEverywhere() {
	f.t.Helper()
	f.installSwitchableQualityRunner()
	f.rewriteBuiltin("scripts/lib/quality-check-runner.sh", switchableQualityRunner)
}

const switchableQualityRunner = `#!/bin/bash
if [ -e "$FAKE_GH_DIR/quality-fail" ]; then
  if [ -e "$FAKE_GH_DIR/quality-fail-once" ]; then rm -f "$FAKE_GH_DIR/quality-fail" "$FAKE_GH_DIR/quality-fail-once"; fi
  printf '%s\n' '{"result":"fail","auto_fix":{},"gates":{"test":{"status":"fail"}}}'
  exit 1
fi
printf '%s\n' '{"result":"pass","auto_fix":{},"gates":{"test":{"status":"pass"}}}'
`

// clashWithMain は、作業ブランチと宛先（main）が同じファイルを別の中身で足した状態にして、PR の先頭（作業ブランチの先頭）を返す。
func (f *fixture) clashWithMain(id string) string {
	f.t.Helper()
	wt := f.load(id).Unit(mainUnit).ActiveWorkspace()
	writeFile(f.t, filepath.Join(wt, "clash.txt"), "from the branch\n", 0o644)
	git(f.t, wt, "add", "clash.txt")
	git(f.t, wt, "commit", "-q", "-m", "branch side")
	git(f.t, wt, "push", "-q", "origin", "HEAD:"+f.branch)
	head := f.originHead()
	f.setPR("OPEN", head, "")
	git(f.t, f.repo, "checkout", "-q", "main")
	writeFile(f.t, filepath.Join(f.repo, "clash.txt"), "from main\n", 0o644)
	git(f.t, f.repo, "add", ".")
	git(f.t, f.repo, "commit", "-q", "-m", "main side")
	git(f.t, f.repo, "push", "-q", "origin", "main")
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	return head
}

// resolveClashAs は n 回目の claude の呼び出し（衝突を直すステップ）が、衝突を直してマージのコミットを作るようにする。
func (f *fixture) resolveClashAs(n int) {
	f.t.Helper()
	f.respond(n, syncResolved(0.2))
	writeFile(f.t, filepath.Join(f.fdir, "responses", fmt.Sprint(n)+".run"), "echo both > clash.txt && git add clash.txt && git commit -q --no-edit\n", 0o644)
}

func (f *fixture) landByResume(id, head string) {
	f.t.Helper()
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "land", HasInput: true, ApprovedRef: head, PermissionMode: "auto", DelegatedRun: "R-land"}); code != ExitOK {
		f.t.Fatalf("resume exit %d\n%s", code, errOut)
	}
}

// 衝突を直した後の取り込みのコミットで品質ゲートが落ちて、直しが失敗で返ったら、実行は失敗で終わり、取り込みのコミットは
// PR のブランチへ push されない（PR の先頭は、取り込む前のまま）。
func TestLandSyncConflictThenQualityFailureDoesNotPushTheSyncCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.installSwitchableQualityRunner()
	id := f.runToReview()
	head := f.clashWithMain(id)
	f.resolveClashAs(5)
	f.respond(6, claudeStructured(map[string]any{"outcome": "failure", "summary": "直せなかった", "deviation_report": ""}, 0.5))
	f.ghFile("quality-fail", "")
	f.landByResume(id, head)
	f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
	f.waitRunnerExit(id)
	d := waitEnd(f, id)
	if d.State != "failed" {
		f.dumpRun(id)
		t.Fatalf("state = %s (%s), want failed", d.State, d.Summary)
	}

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"land:behind→land-sync", "land-sync:conflict→land-sync-resolve", "land-sync-resolve:resolved→land-sync", "land-sync:synced→quality", "quality:fail→quality-failed", "quality-failed:fix→fix"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	for _, not := range []string{"land-push", "publish:updated"} {
		if strings.Contains(joined, not) {
			t.Errorf("%s ran after the sync although the quality gate failed: %s", not, joined)
		}
	}
	if got := f.originHead(); got != head {
		t.Errorf("the PR branch is at %s, want the unchanged head %s (the sync commit must not be pushed)", got, head)
	}
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times, want 0", n)
	}
}

// 衝突を直した後の取り込みのコミットで品質ゲートが落ちたら、直し（fix）へ進み、直した後に品質ゲートを通った先頭だけが push されて
// レビュー待ちへ戻る。品質ゲートの記録のコミットは、PR の先頭と一致する。
func TestLandSyncConflictThenQualityFailureIsFixedAndOnlyThePassingHeadIsPushed(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.installSwitchableQualityRunner()
	id := f.runToReview()
	head := f.clashWithMain(id)
	f.resolveClashAs(5)
	// 6: fix（書式を直したコミットを足す）→ 7: レビュー（clean）→ 8: commit。
	f.respond(6, claudeStructured(map[string]any{"outcome": "pass", "summary": "書式を直した", "deviation_report": ""}, 0.5))
	writeFile(t, filepath.Join(f.fdir, "responses", "6.run"), "echo formatted > formatted.txt && git add formatted.txt && git commit -q -m 'style: format'\n", 0o644)
	f.respond(7, claudeStructured(reviewResult("clean"), 0))
	f.respond(8, claudeStructured(map[string]any{"outcome": "committed", "commit_sha": "abc", "summary": "committed"}, 0.5))
	f.ghFile("quality-fail", "")
	f.ghFile("quality-fail-once", "")
	f.landByResume(id, head)
	f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
	f.reviewWait(id)

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"land-sync:synced→quality", "quality:fail→quality-failed", "quality-failed:fix→fix", "fix:pass→self-review", "quality:pass→publish", "publish:updated→ci", "linux-ci:not_needed→sync-ci"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "land-push") {
		t.Errorf("land-push ran: %s", joined)
	}
	pushed := f.originHead()
	if pushed == head {
		t.Fatal("the fixed sync commit was not pushed")
	}
	// 品質ゲートを通ったのは、直した後の先頭だけ。記録の版は PR の先頭と一致し、PR の先頭は取り込みのコミットと直しのコミットを含む。
	if got := f.lastQualitySHA(id); got != pushed {
		t.Errorf("quality_gate.commit_sha = %s, want the PR head %s", got, pushed)
	}
	git(t, f.origin, "merge-base", "--is-ancestor", head, pushed)
	if got := git(t, f.origin, "show", pushed+":formatted.txt"); strings.TrimSpace(got) != "formatted" {
		t.Errorf("the pushed head lacks the fix commit: %q", got)
	}
	if n := f.qualityRuns(id); n != 3 {
		t.Errorf("quality ran %d times, want 3 (the first, the failed one after the sync and the one after the fix)", n)
	}
}

// 取り込みで衝突が無くても（中身が変わったら）、品質ゲートを通ってから push する。落ちたら push しない。
func TestLandSyncWithoutConflictAlsoGatesBeforeThePush(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.installSwitchableQualityRunner()
	id := f.runToReview()
	head := f.originHead()
	f.setPR("OPEN", head, "")
	git(t, f.repo, "checkout", "-q", "main")
	writeFile(t, filepath.Join(f.repo, "other.txt"), "main moved\n", 0o644)
	git(t, f.repo, "add", ".")
	git(t, f.repo, "commit", "-q", "-m", "main moves")
	git(t, f.repo, "push", "-q", "origin", "main")
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	f.respond(5, claudeStructured(map[string]any{"outcome": "failure", "summary": "直せなかった", "deviation_report": ""}, 0.5))
	f.ghFile("quality-fail", "")
	f.landByResume(id, head)
	f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
	f.waitRunnerExit(id)
	if d := waitEnd(f, id); d.State != "failed" {
		f.dumpRun(id)
		t.Fatalf("state = %s (%s), want failed", d.State, d.Summary)
	}
	joined := strings.Join(f.lightEvents(id).all, " ")
	if !strings.Contains(joined, "land-sync:synced→quality quality:fail→quality-failed quality-failed:fix→fix") {
		t.Errorf("transitions: %s", joined)
	}
	if got := f.originHead(); got != head {
		t.Errorf("the PR branch is at %s, want the unchanged head %s", got, head)
	}
}

// 統合ブランチ宛て（merge-sync）でも同じ: 衝突を直した後の取り込みのコミットで品質ゲートが落ちたら、直しを経て、
// 通った先頭だけが push される。
func TestMergeSyncConflictThenQualityFailureIsFixedAndOnlyThePassingHeadIsPushed(t *testing.T) {
	t.Parallel()
	f, id, _ := mergeReviewRun(t)
	f.installSwitchableQualityRunner()
	wt := f.load(id).Unit(mainUnit).ActiveWorkspace()
	writeFile(t, filepath.Join(wt, "clash.txt"), "from the branch\n", 0o644)
	git(t, wt, "add", "clash.txt")
	git(t, wt, "commit", "-q", "-m", "branch side")
	git(t, wt, "push", "-q", "origin", "HEAD:"+f.branch)
	head := f.originHead()
	git(t, f.origin, "update-ref", "refs/pull/7/head", head)
	f.ghFile("pr-view.json", prViewJSON("OPEN", head, integrationBase, false))
	f.advanceBase("clash.txt", "from the base\n")
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	f.reviewMerge("approve", head)
	f.resolveClashAs(5)
	// 6: fix → 7: レビュー（clean）→ 8: commit。
	f.respond(6, claudeStructured(map[string]any{"outcome": "pass", "summary": "書式を直した", "deviation_report": ""}, 0.5))
	writeFile(t, filepath.Join(f.fdir, "responses", "6.run"), "echo formatted > formatted.txt && git add formatted.txt && git commit -q -m 'style: format'\n", 0o644)
	f.respond(7, claudeStructured(reviewResult("clean"), 0))
	f.respond(8, claudeStructured(map[string]any{"outcome": "committed", "commit_sha": "abc", "summary": "committed"}, 0.5))
	f.ghFile("quality-fail", "")
	f.ghFile("quality-fail-once", "")
	f.ready(id)
	// 品質ゲートが落ちて待ちが開いた時点では、取り込みのコミットは PR のブランチへ push されていない。
	f.waitGate(id, "quality-failed")
	if got := f.originHead(); got != head {
		t.Fatalf("the PR branch is at %s while quality-failed is open, want the unchanged head %s (the sync commit must not be pushed)", got, head)
	}
	f.sendQualityFailureToFix(id) // #1901: 落ちたら待ちで止まる。fix で直すステップへ回す
	f.reviewWait(id)

	f.assertPath(id, "merge-sync:conflict→merge-sync-resolve", "merge-sync:synced→quality", "quality:fail→quality-failed", "quality-failed:fix→fix", "quality:pass→publish", "publish:updated→ci", "linux-ci:not_needed→sync-ci")
	if strings.Contains(strings.Join(f.lightEvents(id).all, " "), "merge-push") {
		t.Error("merge-push ran after the sync")
	}
	pushed := f.originHead()
	if pushed == head {
		t.Fatal("the fixed sync commit was not pushed")
	}
	if got := f.lastQualitySHA(id); got != pushed {
		t.Errorf("quality_gate.commit_sha = %s, want the PR head %s", got, pushed)
	}
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times, want 0", n)
	}
}
