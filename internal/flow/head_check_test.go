package flow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #1528: head が品質ゲート（quality）を通らずに動いたとき、完了の検証の前に、その head で品質ゲートを回し直す。
// head が品質ゲートを通っていれば、余計に回さない。

// reviewWait は status が、レビュー待ちで止まるまで待つ。
func (f *fixture) reviewWait(id string) contractDoc {
	f.t.Helper()
	f.waitRunnerExit(id)
	d := waitEnd(f, id)
	if d.State != "waiting" || d.RequestedAction == nil || d.RequestedAction.Kind != "review" {
		f.dumpRun(id)
		f.t.Fatalf("state %s requested_action %+v (%s), want waiting at review", d.State, d.RequestedAction, d.Summary)
	}
	return d
}

func (f *fixture) respondByResume(id string) {
	f.t.Helper()
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "respond", HasInput: true, Note: "品質ゲートが head と合っていない", HasNote: true,
		PermissionMode: "auto", DelegatedRun: "R-resume"}); code != ExitOK {
		f.t.Fatalf("resume exit %d\n%s", code, errOut)
	}
}

// pushAsHuman は、人が PR のブランチへ 1 コミット push した状態を作る（別のクローンから origin へ）。PR の先頭の新しい値を返す。
func (f *fixture) pushAsHuman(file string) string {
	f.t.Helper()
	clone := filepath.Join(f.root, "human-"+file)
	git(f.t, f.root, "clone", "-q", "--branch", f.branch, f.origin, clone)
	writeFile(f.t, filepath.Join(clone, file), "by a human\n", 0o644)
	git(f.t, clone, "add", ".")
	git(f.t, clone, "commit", "-q", "-m", "human push")
	git(f.t, clone, "push", "-q", "origin", f.branch)
	return f.originHead()
}

func (f *fixture) qualityRuns(id string) int {
	f.t.Helper()
	return f.load(id).Unit(mainUnit).Attempts("quality")
}

func (f *fixture) lastQualitySHA(id string) string {
	f.t.Helper()
	g := f.status(id).QualityGate
	if g == nil {
		f.t.Fatal("the contract has no quality_gate")
	}
	return g.CommitSHA
}

// head が動いていなければ、respond が変更なしで返しても quality は回し直さず、レビュー待ちへ戻る。
func TestRespondNoChangeKeepsTheQualityRecordWhenTheHeadHasNotMoved(t *testing.T) {
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	head := f.originHead()
	f.setPR("OPEN", head, "")
	if f.qualityRuns(id) != 1 || f.lastQualitySHA(id) != head {
		t.Fatalf("before: quality ran %d times at %s, want once at %s", f.qualityRuns(id), f.lastQualitySHA(id), head)
	}
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "根拠を示した", "human_question": ""}, 0.5))
	f.respondByResume(id)
	f.reviewWait(id)

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"respond:no_change→head-check", "head-check:current→review"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	if n := f.qualityRuns(id); n != 1 {
		t.Errorf("quality ran %d times, want 1 (the head was already gated)", n)
	}
}

// 人がレビュー待ちの間に PR のブランチへ push して head が動いたあと、respond が変更なしで返したら、
// 作業ツリーをその head へ進めて quality を回し直し、記録の版が PR の head と一致する。
func TestRespondNoChangeAfterAHumanPushRerunsQualityOnTheNewHead(t *testing.T) {
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	moved := f.pushAsHuman("human.txt")
	f.setPR("OPEN", moved, "")
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "根拠を示した", "human_question": ""}, 0.5))
	f.respondByResume(id)
	f.reviewWait(id)

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"respond:no_change→head-check", "head-check:moved→quality", "quality:pass→publish", "publish:updated→ci", "ci:green→review"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	if n := f.qualityRuns(id); n != 2 {
		t.Errorf("quality ran %d times, want 2", n)
	}
	if got := f.lastQualitySHA(id); got != moved {
		t.Errorf("quality_gate.commit_sha = %s, want the PR head %s", got, moved)
	}
	if got := git(t, f.load(id).Unit(mainUnit).ActiveWorkspace(), "rev-parse", "HEAD"); got != moved {
		t.Errorf("the working tree is at %s, want the PR head %s", got, moved)
	}
}

// 統合の取り込み（land-sync → land-push）で head が動いたら、レビュー待ちへ戻る前に quality を回し直す。
func TestLandPushedMergeCommitIsGatedBeforeReturningToReview(t *testing.T) {
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	head := f.originHead()
	f.setPR("OPEN", head, "")
	// 宛先（main）が先へ進む。PR の先頭は宛先の最新を含まないので、land は behind になり、取り込んで push する。
	git(t, f.repo, "checkout", "-q", "main")
	writeFile(t, filepath.Join(f.repo, "other.txt"), "main moved\n", 0o644)
	git(t, f.repo, "add", ".")
	git(t, f.repo, "commit", "-q", "-m", "main moves")
	git(t, f.repo, "push", "-q", "origin", "main")
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")

	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head, PermissionMode: "auto", DelegatedRun: "R-land"}); code != ExitOK {
		t.Fatalf("resume exit %d\n%s", code, errOut)
	}
	f.reviewWait(id)

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"land:behind→land-sync", "land-sync:synced→land-push", "land-push:pushed→head-check", "head-check:moved→quality", "ci:green→review"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	merged := f.originHead()
	if merged == head {
		t.Fatal("the merge commit was not pushed")
	}
	if got := f.lastQualitySHA(id); got != merged {
		t.Errorf("quality_gate.commit_sha = %s, want the PR head %s", got, merged)
	}
	if n := f.qualityRuns(id); n != 2 {
		t.Errorf("quality ran %d times, want 2", n)
	}
}

// 作業ツリーが PR の head と枝分かれしている（手元にだけコミットがある）ときは、品質の根拠を黙って省かず、ステップの誤りで止まる。
func TestHeadCheckStopsWhenTheWorkingTreeHasUnpushedCommits(t *testing.T) {
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	head := f.originHead()
	f.setPR("OPEN", head, "")
	wt := f.load(id).Unit(mainUnit).ActiveWorkspace()
	writeFile(t, filepath.Join(wt, "local.txt"), "not pushed\n", 0o644)
	git(t, wt, "add", ".")
	git(t, wt, "commit", "-q", "-m", "local only")
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "x", "human_question": ""}, 0.5))
	f.respondByResume(id)
	f.waitRunnerExit(id)
	d := waitEnd(f, id)
	if d.State != "failed" {
		t.Fatalf("state = %s (%s), want failed", d.State, d.Summary)
	}
	b, _ := os.ReadFile(filepath.Join(runsDir(f.ws), id, "logs", "head-check.1.stderr"))
	if !strings.Contains(string(b), "not pushed") && !strings.Contains(string(b), "push") {
		t.Errorf("head-check stderr = %q", b)
	}
}
