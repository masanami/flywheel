package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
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
	t.Parallel()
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
	t.Parallel()
	f := newFixture(t, "5.3.0")
	id := f.runToReview()
	moved := f.pushAsHuman("human.txt")
	f.setPR("OPEN", moved, "")
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "根拠を示した", "human_question": ""}, 0.5))
	f.respondByResume(id)
	f.reviewWait(id)

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"respond:no_change→head-check", "head-check:moved→quality", "quality:pass→publish", "publish:updated→ci", "ci:green→linux-ci", "linux-ci:not_needed→sync-ci"} {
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

	// quality を通して出し直した head が、次の比べる版になる（publish の head_sha が新しい head に変わる）。
	// もう一度 respond が変更なしで返したときは、head は同じなので quality を回さない。
	f.respond(6, claudeStructured(map[string]any{"outcome": "no_change", "summary": "もう一度、根拠を示した", "human_question": ""}, 0.5))
	f.respondByResume(id)
	f.reviewWait(id)
	if n := f.qualityRuns(id); n != 2 {
		t.Errorf("after a second no_change quality ran %d times, want 2 (the head was gated by the first rerun)", n)
	}
	if got := f.lightEvents(id).transitions["head-check"]; got != "current→review" {
		t.Errorf("the second head-check = %q, want current→review", got)
	}
}

// 統合の取り込み（land-sync）で中身が変わった（synced）ときは、取り込んだ先頭に品質ゲート（quality）を通し、通ったときだけ
// publish（既存の PR なので updated）が push して、ci・linux-ci を経てレビュー待ちへ戻る（land-push は通らない）。
// 品質ゲートの記録の版と publish が出した先頭（head-check が比べる値）は、取り込んだ先頭になるので、完了の検証の差し戻しの
// respond が変更なしで返しても、head-check は current でレビュー待ちへ戻り、quality を回し直さない。
// land の goto の interrupted の印が効く区間（land から始まるラウンド）は、レビュー待ちへ戻って終わるまで、この全部を含む。
func TestLandBehindSyncPassesTheQualityGateThenPushesAndHeadCheckStaysCurrent(t *testing.T) {
	t.Parallel()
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
	for _, want := range []string{"land:behind→land-sync", "land-sync:synced→quality", "quality:pass→publish", "publish:updated→ci", "ci:green→linux-ci", "linux-ci:not_needed→sync-ci"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "land-push") || strings.Contains(joined, "head-check") {
		t.Errorf("land-push or head-check ran in the land round: %s", joined)
	}
	if n := f.qualityRuns(id); n != 2 {
		t.Errorf("quality ran %d times, want 2 (the first one and the one after the sync)", n)
	}
	merged := f.originHead()
	if merged == head {
		t.Fatal("the merge commit was not pushed")
	}
	if got := f.lastQualitySHA(id); got != merged {
		t.Errorf("quality_gate.commit_sha = %s, want the pushed PR head %s", got, merged)
	}
	// 宛先へは入れていない（merge の呼び出しは無い）。
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times, want 0", n)
	}
	// 印（interrupted_after_land）が効くのは land から始まるラウンドで、レビュー待ちへ戻って終わる。取り込みの後の品質ゲートも、このラウンドの中。
	inLandRound := map[string]bool{}
	for _, r := range f.load(id).Unit(mainUnit).Rounds {
		for _, x := range r.Steps {
			if r.Trigger.Interrupted == "interrupted_after_land" {
				inLandRound[x.Step] = true
			}
			if x.Step == "land" && r.Trigger.Interrupted != "interrupted_after_land" {
				t.Errorf("step land ran in a round with the mark %q, want interrupted_after_land", r.Trigger.Interrupted)
			}
		}
	}
	for _, step := range []string{"land", "land-sync", "quality", "publish", "ci", "linux-ci"} {
		if !inLandRound[step] {
			t.Errorf("step %s did not run in the interrupted_after_land round", step)
		}
	}

	// 完了の検証の差し戻し（respond）が変更なしで返す → head-check は、head が品質ゲートを通した版のままなので current。
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "根拠を示した", "human_question": ""}, 0.5))
	f.respondByResume(id)
	f.reviewWait(id)
	if got := f.lightEvents(id).transitions["head-check"]; got != "current→review" {
		t.Errorf("head-check = %q, want current→review (publish recorded the pushed head)", got)
	}
	if n := f.qualityRuns(id); n != 2 {
		t.Errorf("quality ran %d times after the no_change, want 2", n)
	}
}

// exportTicketWithLandSyncToLandPush は、システムの ticket をワークスペースへ写し、land-sync の synced の行き先だけを land-push にする
// （品質ゲートを省く上書きと同じ遷移。システムの定義では synced は quality へ進み、land-push・land-ci は取り込みで中身が変わらなかった
// current の道でだけ通る）。edit が nil でなければ、写した定義をさらに書き換える。
func exportTicketWithLandSyncToLandPush(t *testing.T, f *fixture, edit func(string) string) {
	t.Helper()
	var out, errb bytes.Buffer
	if code := Export(Env{Workspace: f.ws, Stdout: &out, Stderr: &errb}, "ticket"); code != ExitOK {
		t.Fatalf("export exit %d: %s", code, errb.String())
	}
	dst := filepath.Join(FlowsDir(f.ws), "ticket.yaml")
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	def := string(b)
	const from = "      synced:  quality                              # 取り込みで中身が変わった"
	if strings.Count(def, from) != 1 {
		t.Fatal("the land-sync.synced line of ticket.yaml was not found")
	}
	def = strings.Replace(def, from, "      synced:  land-push                            # 取り込みで中身が変わった", 1)
	if edit != nil {
		def = edit(def)
	}
	writeFile(t, dst, def, 0o644)
}

// flywheel#1915: 取り込みの push で PR の先頭が動いた後、取り込む前の先頭に手動で起動した CI の run があれば、フローが新しい先頭でも
// 同じ CI を作業ブランチで起動してから（結果は待たない）、取り込みの説明を添えてレビュー待ちへ戻る。品質ゲートは回し直さない。
// システムの定義では、中身が変わる取り込み（synced）は quality へ進むので、land-sync の synced を land-push へ向けた定義で確かめる。
func TestLandPushDispatchesCIAtTheNewHeadWhenThePreviousHeadHadARun(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	exportTicketWithLandSyncToLandPush(t, f, nil)
	id := f.runToReview()
	head := f.originHead()
	f.setPR("OPEN", head, "")
	git(t, f.repo, "checkout", "-q", "main")
	writeFile(t, filepath.Join(f.repo, "other.txt"), "main moved\n", 0o644)
	git(t, f.repo, "add", ".")
	git(t, f.repo, "commit", "-q", "-m", "main moves")
	git(t, f.repo, "push", "-q", "origin", "main")
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	// 取り込む前の先頭には、人が手動で起動した run がある。起動の後の一覧には、取り込みの後の先頭（@HEAD@）の run が現れる。
	f.setToolEnv("FAKE_GH_LINUX_CI", abs(t, "testdata/scripts/fake-gh-linux-ci.sh"))
	f.setRunnerEnv("LINUX_CI_DISCOVER_TIMEOUT", "30")
	old := fmt.Sprintf(`{"databaseId":21,"headSha":%q,"status":"completed","conclusion":"success","url":"https://github.com/o/r/actions/runs/21"}`, head)
	f.ghFile("run-list.before", "["+old+"]")
	f.ghFile("run-list.after", `[{"databaseId":22,"headSha":"@HEAD@","status":"queued","conclusion":"","url":"https://github.com/o/r/actions/runs/22"},`+old+"]")
	f.ghFile("run-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")

	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head, PermissionMode: "auto", DelegatedRun: "R-land"}); code != ExitOK {
		t.Fatalf("resume exit %d\n%s", code, errOut)
	}
	f.reviewWait(id)

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"land-sync:synced→land-push", "land-push:pushed→land-ci", "land-ci:started→review"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	calls, _ := os.ReadFile(filepath.Join(f.ghDir, "calls"))
	if !strings.Contains(string(calls), "workflow\trun\tCI\t--ref\t"+f.branch+"\n") {
		t.Errorf("CI was not dispatched at the work branch:\n%s", calls)
	}
	if n := f.qualityRuns(id); n != 1 {
		t.Errorf("quality ran %d times, want 1 (the land round does not rerun it)", n)
	}
	merged := f.originHead()
	var out struct {
		Outcome     string `json:"outcome"`
		CommitSHA   string `json:"commit_sha"`
		PreviousSHA string `json:"previous_sha"`
	}
	u := f.load(id).Unit(mainUnit)
	if err := json.Unmarshal(u.Outputs["land-ci"], &out); err != nil || out.Outcome != "started" || out.CommitSHA != merged || out.PreviousSHA != head || merged == head {
		t.Fatalf("land-ci output = %s (%v), want started at the merged head %s after %s", u.Outputs["land-ci"], err, merged, head)
	}
	if u.Gate == nil || u.Gate.Gate != "review" || !strings.Contains(u.Gate.Detail, "宛先へは入れていない") {
		t.Fatalf("the review wait after the land-ci = %+v, want the land-push detail", u.Gate)
	}
}

// flywheel#1915: land-ci が時間切れ・0 以外の終了・型に合わない出力で終わっても、push まで済んだ実行を失敗で終えず、取り込みの説明を添えて
// レビュー待ちへ戻る（予約の結果 step_timeout・step_error・invalid_output）。時間切れは、システムの定義をワークスペースへ写して
// land-ci の時間の上限だけを短くした定義で確かめる（land-ci の行き先はシステムの定義のまま）。どの場合も、land-sync の synced を
// land-push へ向けた定義で確かめる（システムの定義では、中身が変わる取り込みは quality へ進む）。
func TestLandCIThatBreaksStillReturnsToTheReviewWait(t *testing.T) {
	t.Parallel()
	realJQ, err := exec.LookPath("jq")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ mode, want string }{
		{"garbage", "invalid_output"},
		{"kill", "step_error"},
		{"hang", "step_timeout"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			f := newFixture(t, "5.3.0")
			exportTicketWithLandSyncToLandPush(t, f, func(def string) string {
				if tc.mode != "hang" {
					return def
				}
				const before = "    outcome_field: outcome\n    timeout: 5m\n    on:                                             # どの結果でも、取り込みの説明"
				if strings.Count(def, before) != 1 {
					t.Fatal("the land-ci timeout line of ticket.yaml was not found")
				}
				return strings.Replace(def, before, strings.Replace(before, "timeout: 5m", "timeout: 1s", 1), 1)
			})
			id := f.runToReview()
			head := f.originHead()
			f.setPR("OPEN", head, "")
			git(t, f.repo, "checkout", "-q", "main")
			writeFile(t, filepath.Join(f.repo, "other.txt"), "main moved\n", 0o644)
			git(t, f.repo, "add", ".")
			git(t, f.repo, "commit", "-q", "-m", "main moves")
			git(t, f.repo, "push", "-q", "origin", "main")
			f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
			// land-ci.sh の出力の組み立てだけを壊す jq の包みを、PATH の先頭に置く。
			jqBin := filepath.Join(f.root, "jqbin")
			if err := os.MkdirAll(jqBin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(abs(t, "testdata/scripts/fake-jq-land-ci.sh"), filepath.Join(jqBin, "jq")); err != nil {
				t.Fatal(err)
			}
			f.setEnv("FAKE_JQ_REAL", realJQ)
			f.setEnv("PATH", jqBin+string(os.PathListSeparator)+f.envOver["PATH"])
			f.ghFile("land-ci.jq", tc.mode)

			if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: "main", Input: "land", HasInput: true, ApprovedRef: head, PermissionMode: "auto", DelegatedRun: "R-land"}); code != ExitOK {
				t.Fatalf("resume exit %d\n%s", code, errOut)
			}
			f.reviewWait(id) // 実行は失敗で終わらず、レビュー待ちへ戻る

			joined := strings.Join(f.lightEvents(id).all, " ")
			for _, want := range []string{"land-push:pushed→land-ci", "land-ci:" + tc.want + "→review"} {
				if !strings.Contains(joined, want) {
					t.Errorf("transitions lack %q: %s", want, joined)
				}
			}
			if f.originHead() == head {
				t.Error("the merge commit was not pushed")
			}
			u := f.load(id).Unit(mainUnit)
			if u.Gate == nil || u.Gate.Gate != "review" || !strings.Contains(u.Gate.Detail, "宛先へは入れていない") {
				t.Fatalf("the review wait after the broken land-ci = %+v, want the land-push detail", u.Gate)
			}
		})
	}
}

// 統合の取り込み（land-sync → land-push）の後は、これまでどおり、取り込みの説明（detail）を添えてレビュー待ちへ戻る
// （land の goto の interrupted の印が効く区間は変えない: head-check・quality はこの区間に入らない）。head は quality を通って
// origin・gh へ届かない（PR が読めない）ときは、何も変えず、取り込めなかった理由を添えてレビュー待ちへ戻る（失敗にしない）。
func TestHeadCheckReturnsToReviewWhenThePRCannotBeRead(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.setRunnerEnv("HEAD_CHECK_RETRY_SLEEP", "0")
	id := f.runToReview()
	f.ghFile("pr-missing", "")
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "x", "human_question": ""}, 0.5))
	f.respondByResume(id)
	f.reviewWait(id)
	if got := f.lightEvents(id).transitions["head-check"]; got != "unavailable→review" {
		t.Errorf("head-check = %q, want unavailable→review", got)
	}
	if n := f.qualityRuns(id); n != 1 {
		t.Errorf("quality ran %d times, want 1", n)
	}
	if u := f.load(id).Unit(mainUnit); u.Gate == nil || !strings.Contains(u.Gate.Detail, "PR #7") {
		t.Errorf("the review wait = %+v, want a detail that names the PR", u.Gate)
	}
}

// 作業ツリーが PR の head と枝分かれしている（手元にだけコミットがある）ときは、品質の根拠を黙って省かず、ステップの誤りで止まる。
func TestHeadCheckStopsWhenTheWorkingTreeHasUnpushedCommits(t *testing.T) {
	t.Parallel()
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
	if !strings.Contains(string(b), "is not behind the PR head") || !strings.Contains(string(b), "not pushed") {
		t.Errorf("head-check stderr = %q, want the unpushed-commits reason", b)
	}
}

// 品質ゲートを省く 4 行の上書き（head-check.moved: publish を含む）と同じ遷移の定義では、head が動いても quality は回らず、
// publish（既存の PR なので updated）→ ci → レビュー待ちへ進む。flow start は上書きを重ねないので、システムの定義を複製し、
// head-check の moved の行き先だけを publish にした、ワークスペースの定義で確かめる。
func TestHeadCheckMovedGoesToPublishWhenTheDefinitionSkipsQuality(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	// ticket は引退した（flywheel#1867）。試験の資材の写し（testdata/retired）を、本物の資材に重ねて置く。
	var err error
	for _, root := range []string{"assets/files/workflows", "testdata/retired/workflows"} {
		err = errors.Join(err, filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			if strings.HasPrefix(rel, "scripts"+string(filepath.Separator)) || strings.HasPrefix(rel, "schemas"+string(filepath.Separator)) {
				return nil // 出力の型とつなぎのスクリプトは、ワークスペースに置かず、システムのものを名前で指す
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if rel == "ticket.yaml" {
				s := strings.Replace(string(b), "id: ticket\n", "id: ticket-nq\n", 1)
				from := "      moved:   quality "
				if !strings.Contains(s, from) {
					t.Fatal("ticket.yaml has no head-check.moved line")
				}
				s = strings.Replace(s, from, "      moved:   publish ", 1)
				rel, b = "ticket-nq.yaml", []byte(s)
			}
			writeFile(t, filepath.Join(FlowsDir(f.ws), rel), string(b), 0o644)
			return nil
		}))
	}
	if err != nil {
		t.Fatal(err)
	}
	env, out, errb := f.env()
	if code := Start(env, StartOptions{Name: "ticket-nq", PermissionMode: "auto", DelegatedRun: "R-nq", Inputs: []string{"issue=42"}}); code != ExitOK {
		t.Fatalf("start exit %d\n%s", code, errb)
	}
	d := decodeDoc(t, out.String())
	if d.RunID == nil {
		t.Fatalf("no run id: %+v", d)
	}
	id := *d.RunID
	f.reviewWait(id)
	moved := f.pushAsHuman("human.txt")
	f.setPR("OPEN", moved, "")
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "根拠を示した", "human_question": ""}, 0.5))
	f.respondByResume(id)
	f.reviewWait(id)

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"head-check:moved→publish", "publish:updated→ci", "ci:green→linux-ci", "linux-ci:not_needed→sync-ci"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	if n := f.qualityRuns(id); n != 1 {
		t.Errorf("quality ran %d times, want 1 (the definition skips it after a head move)", n)
	}
	if got := git(t, f.load(id).Unit(mainUnit).ActiveWorkspace(), "rev-parse", "HEAD"); got != moved {
		t.Errorf("the working tree is at %s, want the PR head %s", got, moved)
	}
}
