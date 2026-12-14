package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ticket-light-v2 の絞った形（flywheel#1974）の進み方を、偽の claude・codex・gh で確かめる。本物の GitHub は呼ばない。
//   - 重い機械の検査は通常の道で 1 回。どこで回すかは、宛先の宣言 .claude-harness/pr-check.json で選ぶ（無ければ手元の品質ゲート）
//   - 手元の品質ゲートは、宣言が ci のとき、取り込みで衝突を解いた後だけ回る
//   - CI が落ちたら機械が 1 回は自分で回し直し、それでも落ちたら直すステップへ進む

// declareCheckInCI は、宛先（main）に「重い機械の検査は CI で回す」宣言と、PR では CI が走らない宣言と、手動で起動できる CI を置く
// （flywheel 自身と同じ形）。
func (f *fixture) declareCheckInCI() {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.repo, ".claude-harness", "pr-check.json"), `{"where": "ci"}`+"\n", 0o644)
	writeFile(f.t, filepath.Join(f.repo, ".claude-harness", "ci.json"), `{"trigger": "after-merge"}`+"\n", 0o644)
	writeFile(f.t, filepath.Join(f.repo, ".github", "workflows", "ci.yml"), linuxCIWorkflow, 0o644)
	git(f.t, f.repo, "add", ".")
	git(f.t, f.repo, "commit", "-q", "-m", "declare the check in CI")
	git(f.t, f.repo, "push", "-q", "origin", "main")
}

// fakeCIAtTheBranchHead は、偽の CI を置く。run の先頭は、起動の時点の作業ブランチの先頭（フローが作るコミットなので、前もっては分からない）。
func (f *fixture) fakeCIAtTheBranchHead(conclusions ...string) {
	f.t.Helper()
	f.fakeLinuxCI("@HEAD@", conclusions...)
	f.ghFile("run-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	f.setRunnerEnv("LINUX_CI_DISCOVER_TIMEOUT", "30")
}

// ciDispatches は、偽の gh が CI の起動（gh workflow run）を受けた回数。
func (f *fixture) ciDispatches() int {
	b, _ := os.ReadFile(filepath.Join(f.ghDir, "calls"))
	return strings.Count(string(b), "workflow\trun\tCI\t--ref\t"+f.branch+"\n")
}

// 通常の道（宣言が ci）: AI の呼び出しは 4 回（実装・Codex のレビュー・レビューの判断・コミット）、重い機械の検査は 1 回（PR の先頭の CI）。
// 手元の品質ゲートは回らない。変更が Linux で壊れうるものの規則に当たらなくても、CI は起動される。レビュー対応（respond）は通らない。
func TestTicketLightV2NormalPathMakesFourAICallsAndOneHeavyCheckInCI(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.declareCheckInCI()
	f.fakeCIAtTheBranchHead("success")
	id := lightV2ToReview(t, f, extra)

	l := f.lightEvents(id)
	joined := strings.Join(l.all, " ")
	mustContainAll(t, joined, "implement:pass→codex-review", "codex-review:reviewed→self-review", "self-review:clean→commit", "commit:committed→check-where",
		"check-where:ok→skip-ci-mark", "skip-ci-mark:ok→sync", "check-route:ci→publish", "publish:opened→ci", "ci:skipped→linux-ci", "linux-ci:passed→sync-ci")
	if n := f.calls(); n != 3 {
		t.Errorf("claude was started %d times, want 3 (implement, review, commit)", n)
	}
	if n := f.codexCalls(); n != 1 {
		t.Errorf("codex was started %d times, want 1", n)
	}
	if n := f.qualityRuns(id); n != 0 {
		t.Errorf("the local quality gate ran %d times, want 0 (the heavy check runs in CI)", n)
	}
	if n := f.ciDispatches(); n != 1 {
		t.Errorf("CI was dispatched %d times, want 1", n)
	}
	for _, step := range []string{"quality", "respond", "fix", "self-review-fix", "sync-resolve"} {
		if n := f.count(step, l.started); n != 0 {
			t.Errorf("%s started %d times on the normal path: %v", step, n, l.started)
		}
	}
	d := f.status(id)
	if g := d.LinuxCI; g == nil || g.Outcome != "passed" || !g.Needed || g.CommitSHA != f.originHead() || g.RunURL != "https://github.com/o/r/actions/runs/11" {
		t.Errorf("linux_ci = %+v, want passed at the PR head", g)
	}
	if d.QualityGate != nil {
		t.Errorf("quality_gate = %+v, want none (the step did not run)", d.QualityGate)
	}
}

// 宣言が無いとき（既定の local）: 手元の品質ゲートを PR の前に 1 回回す。CI は、変更が規則に当たらなければ起動しない（今までと同じ）。
func TestTicketLightV2WithoutTheDeclarationRunsTheLocalGateOnce(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.addDispatchableCI()
	id := lightV2ToReview(t, f, extra)

	mustContainAll(t, strings.Join(f.lightEvents(id).all, " "), "check-where:ok→skip-ci-mark", "skip-ci-mark:ok→sync", "check-route:local→quality", "quality:pass→publish", "ci:green→linux-ci", "linux-ci:not_needed→sync-ci")
	if n := f.qualityRuns(id); n != 1 {
		t.Errorf("the local quality gate ran %d times, want 1", n)
	}
	if n := f.ciDispatches(); n != 0 {
		t.Errorf("CI was dispatched %d times, want 0", n)
	}
	if n := f.calls(); n != 3 {
		t.Errorf("claude was started %d times, want 3", n)
	}
}

// 宣言が ci でも、宛先の取り込みで衝突を解いたとき（sync-resolve を通ったとき）は、解いた先頭を手元の品質ゲートに通してから PR を作る。
func TestTicketLightV2RunsTheLocalGateOnlyAfterResolvingAConflict(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.declareCheckInCI()
	f.fakeCIAtTheBranchHead("success")
	// 実装の間に、作業ブランチと宛先（main）が同じファイルを別の中身で足す。
	writeFile(t, filepath.Join(f.fdir, "responses", "1.run"), fmt.Sprintf(`set -e
echo "from the branch" > clash.txt && git add clash.txt && git commit -q -m "branch side"
cd %q
echo "from main" > clash.txt && git add clash.txt
git -c user.name=t -c user.email=t@example.com commit -q -m "main side" && git push -q origin main
`, f.repo), 0o644)
	f.resolveClashAs(4)
	id := lightV2ToReview(t, f, extra)

	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "sync:conflict→sync-resolve", "sync-resolve:resolved→sync-resolved", "sync-resolved:current→quality", "quality:pass→publish",
		"ci:skipped→linux-ci", "linux-ci:passed→sync-ci")
	if strings.Contains(strings.Join(l.all, " "), "check-route:") {
		t.Errorf("the conflict path went through check-route: %v", l.all)
	}
	if n := f.qualityRuns(id); n != 1 {
		t.Errorf("the local quality gate ran %d times, want 1 (after the conflict was resolved)", n)
	}
	if g := f.status(id).QualityGate; g == nil || g.CommitSHA != f.originHead() {
		t.Errorf("quality_gate = %+v, want a record at the PR head %s", g, f.originHead())
	}
	if n := f.calls(); n != 4 {
		t.Errorf("claude was started %d times, want 4 (implement, review, commit, resolve)", n)
	}
}

// CI が落ちたら、機械が 1 回は自分で回し直す。回し直しで通れば、直すステップ（AI）は呼ばずにレビュー待ちへ進む。
func TestTicketLightV2RerunsAFailedCIOnceBeforeAskingForAFix(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.declareCheckInCI()
	f.fakeCIAtTheBranchHead("failure", "success")
	id := lightV2ToReview(t, f, extra)

	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "linux-ci:failed→linux-ci", "linux-ci:passed→sync-ci")
	if n := f.ciDispatches(); n != 2 {
		t.Errorf("CI was dispatched %d times, want 2 (the run and one rerun)", n)
	}
	if n := f.count("fix", l.started); n != 0 {
		t.Errorf("fix started %d times, want 0", n)
	}
	if n := f.calls(); n != 3 {
		t.Errorf("claude was started %d times, want 3 (no AI call for the rerun)", n)
	}
	if g := f.status(id).LinuxCI; g == nil || g.Outcome != "passed" || g.RunURL != "https://github.com/o/r/actions/runs/12" {
		t.Errorf("linux_ci = %+v, want the rerun passed", g)
	}
}

// 回し直しても落ちたら、失敗ログを直すステップ（fix）へ渡す。直した後はレビューへ戻らずコミットへ進み、PR の先頭の CI を回し直して、通ればレビュー待ちへ進む。
func TestTicketLightV2SendsACIThatFailsTwiceToTheFixStep(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK(), fixPass(), commitOK())
	f.declareCheckInCI()
	f.fakeCIAtTheBranchHead("failure", "failure", "success")
	id := lightV2ToReview(t, f, extra)

	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "linux-ci:failed→linux-ci", "linux-ci:failed→linux-ci-red", "linux-ci-red:failed→fix", "fix:pass→commit", "linux-ci:passed→sync-ci")
	if n := f.count("self-review", l.started); n != 1 {
		t.Errorf("self-review started %d times, want 1 (no review after the fix): %v", n, l.started)
	}
	if n := f.count("fix", l.started); n != 1 {
		t.Errorf("fix started %d times, want 1: %v", n, l.started)
	}
	prompt, err := os.ReadFile(filepath.Join(f.fdir, "calls", "4.stdin"))
	if err != nil || !strings.Contains(string(prompt), "width 80 != 79") {
		t.Fatalf("fix did not receive the CI failure log: %v\n%s", err, prompt)
	}
	if n := f.qualityRuns(id); n != 0 {
		t.Errorf("the local quality gate ran %d times, want 0", n)
	}
	if n := f.calls(); n != 5 {
		t.Errorf("claude was started %d times, want 5 (implement, review, commit, fix, commit)", n)
	}
}

// 決まった形で返さなかったコミットのステップは、1 回だけやり直す（実装の会話の続きで、もう一度返させる）。2 回目が形に合えば先へ進む。
func TestTicketLightV2RetriesACommitStepThatReturnsAnInvalidOutputOnce(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5),
		claudeStructured(map[string]any{"outcome": "done"}, 0.1), commitOK())
	id := lightV2ToReview(t, f, extra)
	l := f.lightEvents(id)
	mustContainAll(t, strings.Join(l.all, " "), "commit:invalid_output→commit", "commit:committed→check-where")
	if n := f.count("commit", l.started); n != 2 {
		t.Errorf("commit started %d times, want 2: %v", n, l.started)
	}
}

// 衝突を解いて確かめた（sync-resolved）後に品質ゲートが落ち、直して（fix）コミットしてからもう一度 sync へ戻っても、
// 前回の sync の結果が conflict のままでも再入とみなされず（not_merge_only にならず）、通常の取り込みとして先へ進む（flywheel#2008）。
func TestTicketLightV2SyncAfterQualityFailureFollowingAResolvedConflictIsNotAReentry(t *testing.T) {
	t.Parallel()
	f, extra := newLightV2Fixture(t, claudeStructured(lightV2Review("clean", "codex", "complete", ""), 0.5), commitOK())
	f.qualityFails(false)
	writeFile(t, filepath.Join(f.fdir, "responses", "1.run"), fmt.Sprintf(`set -e
echo "from the branch" > clash.txt && git add clash.txt && git commit -q -m "branch side"
cd %q
echo "from main" > clash.txt && git add clash.txt
git -c user.name=t -c user.email=t@example.com commit -q -m "main side" && git push -q origin main
`, f.repo), 0o644)
	f.resolveClashAs(4)
	f.respond(5, fixPass())
	writeFile(t, filepath.Join(f.fdir, "responses", "5.run"), "echo fixed > after-gate.txt && git add after-gate.txt && git commit -q -m 'fix: after the gate'\n", 0o644)
	f.respond(6, commitOK())

	id := f.startV2Named("ticket-light-v2", extra...)
	f.sendQualityFailureToFix(id)
	w := waitEnd(f, id)
	if w.State != "waiting" || w.RequestedAction == nil || w.RequestedAction.Kind != "review" {
		f.dumpRun(id)
		t.Fatalf("state %s (%s), want waiting at review", w.State, w.Summary)
	}
	f.waitRunnerExit(id)
	joined := strings.Join(f.lightEvents(id).all, " ")
	mustContainAll(t, joined, "sync:conflict→sync-resolve", "sync-resolve:resolved→sync-resolved", "quality:fail→quality-failed", "quality-failed:fix→fix", "fix:pass→commit")
	if strings.Contains(joined, "not_merge_only") {
		t.Errorf("the second sync was treated as a reentry: %s", joined)
	}
}
