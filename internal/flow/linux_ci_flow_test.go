package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #1536: フローが、レビュー待ちの前に Linux の CI のステップを通り、記録を契約の linux_ci に出す。偽の gh は本物の GitHub を呼ばない。
// 共通の偽の gh は CI の起動（gh workflow run）を知らない＝起動できない環境なので、当たる変更は Linux 未確認になる。

// 起動できる CI（workflow_dispatch を持つワークフロー）を宛先に足す。
func (f *fixture) addDispatchableCI() {
	f.t.Helper()
	writeFile(f.t, filepath.Join(f.repo, ".github", "workflows", "ci.yml"), linuxCIWorkflow, 0o644)
	git(f.t, f.repo, "add", ".")
	git(f.t, f.repo, "commit", "-q", "-m", "add ci")
	git(f.t, f.repo, "push", "-q", "origin", "main")
}

func TestLinuxCIRecordIsInTheContractAndAnUnverifiedRunDoesNotStopTheFlow(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.addDispatchableCI()
	id := f.runToReview()

	// 変更が当たらないので起動せず、not_needed の記録が PR の先頭の版で残る。
	head := f.originHead()
	g := f.status(id).LinuxCI
	if g == nil || g.Outcome != "not_needed" || g.Needed || g.CommitSHA != head {
		t.Fatalf("linux_ci = %+v, want not_needed at %s", g, head)
	}

	// 人が web/ の見た目を変える push をして head が動く。quality → publish → ci の後に linux-ci が当たりと判定する。
	moved := f.pushAsHuman("web/a.css")
	f.setPR("OPEN", moved, "")
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "根拠を示した", "human_question": ""}, 0.5))
	f.respondByResume(id)
	d := f.reviewWait(id) // 起動できなくても、実行は失敗にならず、レビュー待ちへ進む

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"ci:green→linux-ci", "linux-ci:unverified→sync-ci"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	g = d.LinuxCI
	if g == nil || g.Outcome != "unverified" || !g.Needed || g.CommitSHA != moved || !strings.Contains(g.Detail, "Linux 未確認") || g.Attempt != 2 {
		t.Fatalf("linux_ci = %+v, want unverified at %s (attempt 2)", g, moved)
	}
}

// 偽の Linux の CI を使う。run は 11 番から 1 回の起動ごとに 1 つ増え、結論は conclusions の順（起動の回ごと）。
// run の一覧は、起動の後の n 回目の読みで、そのときまでに起動した run をすべて返す（先頭は head）。
func (f *fixture) fakeLinuxCI(head string, conclusions ...string) {
	f.t.Helper()
	t := f.t
	f.setToolEnv("FAKE_GH_LINUX_CI", abs(t, "testdata/scripts/fake-gh-linux-ci.sh"))
	f.ghFile("run-list.before", `[]`)
	f.ghFile("run-log", "--- FAIL: TestPtyWidth\nwidth 80 != 79\n")
	for n := 1; n <= 2*len(conclusions)+2; n++ {
		started := (n + 1) / 2
		if started > len(conclusions) {
			started = len(conclusions)
		}
		runs := make([]string, 0, started)
		for r := started; r >= 1; r-- {
			runs = append(runs, fmt.Sprintf(`{"databaseId":%d,"headSha":%q,"status":"completed","conclusion":%q,"url":"https://github.com/o/r/actions/runs/%d"}`, 10+r, head, conclusions[r-1], 10+r))
		}
		f.ghFile(fmt.Sprintf("run-list.after.%d", n), "["+strings.Join(runs, ",")+"]")
	}
	for r, c := range conclusions {
		f.ghFile(fmt.Sprintf("run-view.%d", r+1), fmt.Sprintf(`{"status":"completed","conclusion":%q,"url":"https://github.com/o/r/actions/runs/%d","headSha":%q}`, c, 11+r, head))
	}
}

// 人の push で head が動き、当たる変更（web/ の CSS）が入ったところから、レビュー待ちへ戻るまでを進める。
func (f *fixture) humanPushThenRespond(file string) string {
	f.t.Helper()
	moved := f.pushAsHuman(file)
	f.setPR("OPEN", moved, "")
	f.respond(5, claudeStructured(map[string]any{"outcome": "no_change", "summary": "根拠を示した", "human_question": ""}, 0.5))
	return moved
}

// Linux の CI が落ちたら、失敗ログを fix へ渡し、直した後の新しい run を回し直して、通ればレビュー待ちへ進む。
func TestLinuxCIFailureGoesToFixAndTheNextRunPassesToReview(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.addDispatchableCI()
	id := f.runToReview()
	moved := f.humanPushThenRespond("web/a.css")
	f.fakeLinuxCI(moved, "failure", "success")
	f.respond(6, fixPass())
	f.respond(7, claudeStructured(reviewResult("clean"), 0))
	f.respond(8, commitOK())
	f.respondByResume(id)
	d := f.reviewWait(id)

	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, want := range []string{"linux-ci:failed→fix", "fix:pass→self-review", "ci:green→linux-ci", "linux-ci:passed→sync-ci"} {
		if !strings.Contains(joined, want) {
			t.Errorf("transitions lack %q: %s", want, joined)
		}
	}
	prompt, err := os.ReadFile(filepath.Join(f.fdir, "calls", "6.stdin"))
	if err != nil || !strings.Contains(string(prompt), "width 80 != 79") || !strings.Contains(string(prompt), "actions/runs/11") {
		t.Fatalf("fix did not receive the Linux CI failure log: %v\n%s", err, prompt)
	}
	g := d.LinuxCI
	if g == nil || g.Outcome != "passed" || g.RunURL != "https://github.com/o/r/actions/runs/12" || g.CommitSHA != moved || g.Conclusion != "success" || g.Attempt != 3 { // 1 回目は最初のレビュー待ちの前の not_needed
		t.Fatalf("linux_ci = %+v, want the second run passed at %s", g, moved)
	}
}

// 直しても Linux の CI が落ち続けたら、直しの回数の上限（rework）で、linux_ci_red として失敗で終える。
func TestLinuxCIFailureEndsTheRunWhenTheReworkLimitIsUsedUp(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	f.addDispatchableCI()
	id := f.runToReview()
	moved := f.humanPushThenRespond("web/a.css")
	f.fakeLinuxCI(moved, "failure", "failure", "failure", "failure", "failure")
	for r := 0; r < 4; r++ {
		f.respond(6+3*r, fixPass())
		f.respond(7+3*r, claudeStructured(reviewResult("clean"), 0))
		f.respond(8+3*r, commitOK())
	}
	f.respondByResume(id)
	f.waitRunnerExit(id)
	d := waitEnd(f, id)
	if d.State != "failed" || !strings.Contains(d.Summary, "linux_ci_red") {
		f.dumpRun(id)
		t.Fatalf("state %s summary %q, want failed with linux_ci_red", d.State, d.Summary)
	}
	if n := strings.Count(strings.Join(f.lightEvents(id).all, " "), "linux-ci:failed→fix"); n != 3 {
		t.Errorf("linux-ci went to fix %d times, want 3 (the rework limit)", n)
	}
	if g := d.LinuxCI; g == nil || g.Outcome != "failed" || g.Conclusion != "failure" {
		t.Errorf("linux_ci = %+v, want the last failed record", g)
	}
}
