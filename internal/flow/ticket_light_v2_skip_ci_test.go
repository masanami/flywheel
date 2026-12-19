package flow

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// ticket-light-v2 の PR の push で CI を走らせない宣言（pr-check.json の skip_ci_on_push。flywheel#2010）を、偽の claude・codex・gh と
// 実際の git（bare の origin）で通す。本物の GitHub は呼ばない。確かめるのは、flywheel が push する先頭のコミットのメッセージに [skip ci] が入ること。

// declarePRCheck は、宛先（main）の .claude-harness/pr-check.json に decl を置く。ci が真なら、PR では CI が走らない宣言と、手動で起動できる CI も置く
// （where: ci の道の準備。declareCheckInCI と同じ）。
func (f *fixture) declarePRCheck(decl string, withCI bool) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.repo, ".claude-harness", "pr-check.json"), decl+"\n", 0o644)
	if withCI {
		writeFile(f.t, filepath.Join(f.repo, ".claude-harness", "ci.json"), `{"trigger": "after-merge"}`+"\n", 0o644)
		writeFile(f.t, filepath.Join(f.repo, ".github", "workflows", "ci.yml"), linuxCIWorkflow, 0o644)
	}
	git(f.t, f.repo, "add", ".")
	git(f.t, f.repo, "commit", "-q", "-m", "declare the pr check")
	git(f.t, f.repo, "push", "-q", "origin", "main")
}

// commitsAs は n 回目の claude の呼び出し（コミットのステップ）が、作業ツリーに file を足して msg でコミットするようにする
// （偽の claude は、コミットを作らない。実物のコミットのステップと同じく、印は付けない）。
func (f *fixture) commitsAs(n int, file, msg string) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.fdir, "responses", fmt.Sprint(n)+".run"),
		fmt.Sprintf("echo %s > %s && git add %s && git commit -q -m %q\n", file, file, file, msg), 0o644)
}

func (f *fixture) originMessage() string {
	f.t.Helper()
	return git(f.t, f.origin, "log", "-1", "--format=%B", f.branch)
}

const (
	skipLocal = `{"where": "local", "skip_ci_on_push": true}`
	skipCI    = `{"where": "ci", "skip_ci_on_push": true}`
)

// 宣言が真で通常の道を通った実行で、publish が push する先頭のコミットのメッセージは [skip ci] を含み、題名は変わらない。
// where が local なら、手元の品質ゲートが記録した先頭と publish が push する先頭は同じ。（AC-1c4ac616・AC-af1e2408）
func TestTicketLightV2SkipCIMarksTheHeadPublishPushes(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.declarePRCheck(skipLocal, false)
	f.commitsAs(3, "widget.txt", "feat: add the widget")
	id := lightV2ToReview(t, f, extra)

	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "commit:committed→check-where", "check-where:ok→skip-ci-mark", "skip-ci-mark:ok→sync",
		"check-route:local→quality", "quality:pass→publish", "publish:opened→ci-decide")
	if got := f.originMessage(); got != "feat: add the widget\n\n[skip ci]" {
		t.Errorf("the pushed head's message = %q", got)
	}
	if got, want := f.lastQualitySHA(id), f.originHead(); got != want {
		t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, want)
	}
}

// 宣言が無いとき・偽のとき、先頭のコミットのメッセージは変わらない（いまと同じ）。
func TestTicketLightV2WithoutSkipCIDoesNotTouchTheCommitMessage(t *testing.T) {
	t.Parallel()
	for name, decl := range map[string]string{"no declaration": "", "false": `{"where": "local", "skip_ci_on_push": false}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
			if decl != "" {
				f.declarePRCheck(decl, false)
			}
			f.commitsAs(3, "widget.txt", "feat: add the widget")
			id := lightV2ToReview(t, f, extra)
			mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "check-where:ok→skip-ci-mark", "skip-ci-mark:ok→sync")
			if got := f.originMessage(); got != "feat: add the widget" {
				t.Errorf("the pushed head's message = %q, want it unchanged", got)
			}
		})
	}
}

// 宣言が真で where が ci でも止めない。コミットの印は同じ。
func TestTicketLightV2SkipCIWithWhereCIMarksTheHeadToo(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.declarePRCheck(skipCI, true)
	f.fakeCIAtTheBranchHead("success")
	f.commitsAs(3, "widget.txt", "feat: add the widget")
	id := lightV2ToReview(t, f, extra)
	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "check-route:ci→publish", "ci:skipped→ci-head", "linux-ci:passed→review")
	if got := f.originMessage(); got != "feat: add the widget\n\n[skip ci]" {
		t.Errorf("the pushed head's message = %q", got)
	}
}

// 宣言が真で、直しのステップ（self-review-fix）の後に commit を通った実行でも、publish が push する先頭のコミットのメッセージは [skip ci] を含む。（AC-637fec28）
func TestTicketLightV2SkipCIMarksTheCommitAfterSelfReviewFix(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("findings", "codex", "complete", ""), 0.5), fixPass(), commitOK())
	f.declarePRCheck(skipLocal, false)
	f.commitsAs(4, "widget.txt", "feat: add the widget")
	id := lightV2ToReview(t, f, extra)
	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "self-review:findings→self-review-fix", "self-review-fix:pass→commit", "commit:committed→check-where",
		"skip-ci-mark:ok→sync", "publish:opened→ci-decide")
	if got := f.originMessage(); got != "feat: add the widget\n\n[skip ci]" {
		t.Errorf("the pushed head's message = %q", got)
	}
}

// 宣言が真で、直しのステップ（fix。CI が 2 回落ちた後）の後に commit を通った実行でも、2 回目の push の先頭のコミットのメッセージは [skip ci] を含む。
// 1 回目に push 済みの先頭は書き換えない（親として残る）。（AC-637fec28）
func TestTicketLightV2SkipCIMarksTheCommitAfterFix(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK(), fixPass(), commitOK())
	f.declarePRCheck(skipCI, true)
	f.fakeCIAtTheBranchHead("failure", "failure", "success")
	f.commitsAs(3, "widget.txt", "feat: add the widget")
	f.commitsAs(5, "fix.txt", "fix: the CI failure")
	id := lightV2ToReview(t, f, extra)

	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "linux-ci-red:failed→fix", "fix:pass→commit", "commit:committed→check-where", "skip-ci-mark:ok→sync", "linux-ci:passed→review")
	if got := f.originMessage(); got != "fix: the CI failure\n\n[skip ci]" {
		t.Errorf("the pushed head's message = %q", got)
	}
	if got := git(t, f.origin, "log", "-1", "--format=%B", f.branch+"^"); got != "feat: add the widget\n\n[skip ci]" {
		t.Errorf("the first push's head = %q (it was pushed once and must stay as it was)", got)
	}
}

// installBaseRewindHook は、元のクローンの reference-transaction フックで、作業ツリーが最初に宛先の ref（refs/remotes/origin/main）を更新した直後に、
// origin の main を old へ巻き戻す（land の最初の fetch の後で宛先が戻ったことにする。land が behind を見た後の取り込みが、何も変えない current になる）。
func (f *fixture) installBaseRewindHook(old string) {
	f.t.Helper()
	// moveMainWithoutConflict の push が、元のクローン（作業ツリーと共有）の origin/main を進めてしまっているので、land の最初の fetch が更新になるよう、古い先頭へ戻しておく。
	git(f.t, f.repo, "update-ref", "refs/remotes/origin/main", old)
	mark := filepath.Join(f.root, "rewind.done")
	writeFile(f.t, filepath.Join(f.repo, ".git", "hooks", "reference-transaction"), fmt.Sprintf(`#!/bin/sh
[ "$1" = committed ] || exit 0
[ -e %q ] && exit 0
if grep -q 'refs/remotes/origin/main'; then
  : > %q
  unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
  git --git-dir=%q update-ref refs/heads/main %q
fi
`, mark, mark, f.origin, old), 0o755)
}

// moveMainWithoutConflict は、宛先（main）に衝突しないコミットを足して push し、足す前の先頭と足した後の先頭を返す。
func (f *fixture) moveMainWithoutConflict() (before, after string) {
	f.t.Helper()
	git(f.t, f.repo, "checkout", "-q", "main")
	before = git(f.t, f.repo, "rev-parse", "HEAD")
	writeFile(f.t, filepath.Join(f.repo, "other.txt"), "main moved\n", 0o644)
	git(f.t, f.repo, "add", ".")
	git(f.t, f.repo, "commit", "-q", "-m", "main moves")
	git(f.t, f.repo, "push", "-q", "origin", "main")
	return before, git(f.t, f.repo, "rev-parse", "HEAD")
}

// 宣言が真で land-sync が衝突なしで取り込み、中身が変わった（synced）とき、publish が push する先頭のコミットのメッセージは [skip ci] を含む。
// 取り込みのマージのコミットは、題名がいまと同じで、先頭と宛先の先頭を親に持つ。（AC-984fc56d）
func TestTicketLightV2SkipCIMarksTheMergeCommitOfALandSync(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.declarePRCheck(skipLocal, false)
	f.commitsAs(3, "widget.txt", "feat: add the widget")
	id := lightV2ToReview(t, f, extra)
	head := f.originHead()
	f.setPR("OPEN", head, "")
	_, base := f.moveMainWithoutConflict()
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	f.landByResume(id, head)
	f.reviewWait(id)

	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "land:behind→land-sync", "land-sync:synced→check-route", "check-route:local→quality", "quality:pass→publish", "publish:updated→ci-decide")
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times", n)
	}
	pushed := f.originHead()
	if got, want := git(t, f.origin, "rev-list", "--parents", "-n", "1", pushed), pushed+" "+head+" "+base; got != want {
		t.Errorf("the pushed head and its parents = %q, want %q", got, want)
	}
	if got := git(t, f.origin, "log", "-1", "--format=%B", pushed); got != "Merge remote-tracking branch 'origin/main'\n\n[skip ci]" {
		t.Errorf("the merge commit's message = %q", got)
	}
	if got := f.lastQualitySHA(id); got != pushed {
		t.Errorf("quality_gate.commit_sha = %s, want the pushed head %s", got, pushed)
	}
}

// 宣言が真で land-sync が取り込んで何も変わらなかった（current）とき、land-push が push する先頭のコミットのメッセージは [skip ci] を含む。（AC-0408636b）
// land が behind を見た後、取り込みの fetch で宛先が戻っていた（先頭はすでに宛先を含む）状態を、フックで作る。
func TestTicketLightV2SkipCIKeepsTheMarkOnTheHeadLandPushPushes(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.declarePRCheck(skipLocal, false)
	f.commitsAs(3, "widget.txt", "feat: add the widget")
	id := lightV2ToReview(t, f, extra)
	head := f.originHead()
	f.setPR("OPEN", head, "")
	old, _ := f.moveMainWithoutConflict()
	f.installBaseRewindHook(old)
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	f.landByResume(id, head)
	f.reviewWait(id)

	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "land:behind→land-sync", "land-sync:current→land-push", "land-push:unchanged→review")
	if got := f.originHead(); got != head {
		t.Errorf("origin head = %s, want it unchanged %s", got, head)
	}
	if got := f.originMessage(); got != "feat: add the widget\n\n[skip ci]" {
		t.Errorf("the head land-push pushes has the message %q", got)
	}
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times", n)
	}
}
