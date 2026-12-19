package flow

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/assets"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// システムの定義で、統合ブランチ宛ての PR をレビュー待ちの ready から入れる道（merge-review → merge）。
// gh は偽物、origin は手元の Git リポジトリ。

const integrationBase = "integration/c-1"

// mergeReviewRun はシステムの ticket-light を統合ブランチ宛てでレビュー待ちまで進め、PR が開いている状態を偽の gh に置く。
// 返す head は PR の先頭。claude の 1〜3 回目は実装・レビュー・コミットで、4 回目が merge-review になる。
func mergeReviewRun(t *testing.T) (f *fixture, id, head string) {
	t.Helper()
	f, extra := newLightFixture(t)
	id = f.startLight(append(extra, "uses_integration=true", "challenge_id=C-1")...)
	f.reviewWait(id)
	head = f.originHead()
	git(t, f.origin, "update-ref", "refs/pull/7/head", head)
	f.ghFile("pr-view.json", prViewJSON("OPEN", head, integrationBase, false))
	return f, id, head
}

func prViewJSON(state, head, base string, draft bool) string {
	d := "false"
	if draft {
		d = "true"
	}
	mc := "null"
	if state == "MERGED" {
		mc = `{"oid":"squashed0000000000000000000000000000000000"}`
	}
	return `{"state":"` + state + `","headRefOid":"` + head + `","baseRefName":"` + base + `","mergeCommit":` + mc + `,"isDraft":` + d + `}`
}

func (f *fixture) reviewMerge(outcome, reviewedHead string) {
	f.t.Helper()
	f.respond(4, claudeStructured(map[string]any{"outcome": outcome, "summary": "確かめの結果: " + outcome, "reviewed_head": reviewedHead}, 0.5))
}

func (f *fixture) ready(id string) {
	f.t.Helper()
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "ready", HasInput: true}); code != ExitOK {
		f.t.Fatalf("resume exit %d: %s", code, errOut)
	}
}

// waitGate は実行が gate で待つまで待ち、そのゲートの添え書き（detail）を返す。
func (f *fixture) waitGate(id, gate string) string {
	f.t.Helper()
	f.waitState(id, "waiting")
	f.waitRunnerExit(id)
	u := f.load(id).Unit(mainUnit)
	if u.Gate == nil || u.Gate.Gate != gate {
		f.dumpRun(id)
		f.t.Fatalf("gate = %+v, want %s", u.Gate, gate)
	}
	return u.Gate.Detail
}

func (f *fixture) assertPath(id string, want ...string) {
	f.t.Helper()
	joined := strings.Join(f.lightEvents(id).all, " ")
	for _, w := range want {
		if !strings.Contains(joined, w) {
			f.t.Errorf("transitions lack %q: %s", w, joined)
		}
	}
}

func TestReadyIntoTheIntegrationBranchReviewsThenLandsByTheMachineStep(t *testing.T) {
	t.Parallel()
	f, id, head := mergeReviewRun(t)
	f.reviewMerge("approve", head)
	f.ghFile("merge.then", prViewJSON("MERGED", head, integrationBase, false))
	f.ready(id)
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)

	f.assertPath(id, "review:ready→merge-route", "merge-route:integration→merge-review", "merge-review:approve→merge", "merge:landed→cleanup")
	if n := f.merges(); n != 1 {
		t.Fatalf("gh pr merge was called %d times, want 1", n)
	}
	calls, err := os.ReadFile(filepath.Join(f.ghDir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	// 入れ方は squash で、確かめた先頭と一致するときだけ。作業ブランチは消さない。
	if want := "pr\tmerge\t7\t--squash\t--match-head-commit\t" + head; !strings.Contains(string(calls), want) {
		t.Errorf("gh calls lack %q:\n%s", want, calls)
	}
	if strings.Contains(string(calls), "--delete-branch") {
		t.Errorf("land deleted the branch:\n%s", calls)
	}
	assertDenied(t, "merge-review", f.claudeArgvForStep(id, "merge-review"), true)
}

func TestMergeReviewBlockedStopsAtTheHumanGateWithoutLanding(t *testing.T) {
	t.Parallel()
	f, id, head := mergeReviewRun(t)
	f.reviewMerge("blocked", head)
	f.ready(id)
	if detail := f.waitGate(id, "review-human"); !strings.Contains(detail, "確かめの結果: blocked") {
		t.Errorf("detail = %q, want the summary of merge-review", detail)
	}
	if got := f.load(id).Unit(mainUnit).Attempts("merge"); got != 0 {
		t.Errorf("merge ran %d times", got)
	}
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times", n)
	}
}

// merge は確かめを満たさなければ入れない（未完了のチェックだけでは止めない）。レビュー待ちへ戻す結果は review-human で止まり、ほかは失敗で終わる。
func TestMergeStepDoesNotLandWhenACheckFails(t *testing.T) {
	t.Parallel()
	otherHead := strings.Repeat("a", 40)
	for _, c := range []struct {
		name     string
		reviewed string // 空なら PR の先頭
		arrange  func(f *fixture, head string)
		outcome  string
		gate     bool   // review-human で止まる
		reason   string // 失敗の理由
		merges   int
	}{
		{name: "the head differs from the reviewed head", reviewed: otherHead, outcome: "mismatch", gate: true},
		{name: "no reviewed head", reviewed: "-", outcome: "mismatch", gate: true},
		{name: "draft", arrange: func(f *fixture, head string) {
			f.ghFile("pr-view.json", prViewJSON("OPEN", head, integrationBase, true))
		}, outcome: "blocked", gate: true},
		{name: "the base of the PR differs", arrange: func(f *fixture, head string) {
			f.ghFile("pr-view.json", prViewJSON("OPEN", head, "integration/other", false))
		}, outcome: "base_changed", reason: "pr_base_changed"},
		{name: "retargeted to the default branch", arrange: func(f *fixture, head string) { f.ghFile("pr-view.json", prViewJSON("OPEN", head, "main", false)) }, outcome: "blocked", gate: true},
		{name: "a failed check", arrange: func(f *fixture, _ string) {
			f.ghFile("checks", `[{"name":"test","state":"FAILURE","bucket":"fail"}]`)
		}, outcome: "blocked", gate: true},
		{name: "a cancelled check", arrange: func(f *fixture, _ string) {
			f.ghFile("checks", `[{"name":"test","state":"CANCELLED","bucket":"cancel"}]`)
		}, outcome: "blocked", gate: true},
		// 未完了のチェックだけでは止めない（待つかは core が決め終えている）。入れる命令まで進み、読み直しで入ったと確かめられなければ not_confirmed。
		{name: "a pending check does not stop the merge command", arrange: func(f *fixture, _ string) {
			f.ghFile("checks", `[{"name":"test","state":"PENDING","bucket":"pending"}]`)
		}, outcome: "not_confirmed", reason: "merge_not_confirmed", merges: 1},
		{name: "GitHub refuses the merge", arrange: func(f *fixture, _ string) {
			f.ghFile("merge.code", "1")
			f.ghFile("merge.err", "GraphQL: Base branch was modified (mergePullRequest)\n")
		}, outcome: "blocked", gate: true, merges: 1},
		// 入れる命令は通るが、読み直した PR が開いたまま（merge.then を置かない）。
		{name: "not merged after the command", outcome: "not_confirmed", reason: "merge_not_confirmed", merges: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, id, head := mergeReviewRun(t)
			reviewed := c.reviewed
			switch reviewed {
			case "":
				reviewed = head
			case "-":
				reviewed = ""
			}
			f.reviewMerge("approve", reviewed)
			if c.arrange != nil {
				c.arrange(f, head)
			}
			f.ready(id)
			if c.gate {
				if detail := f.waitGate(id, "review-human"); detail == "" {
					t.Error("the gate has no detail")
				}
				f.assertPath(id, "merge:"+c.outcome+"→review-human")
			} else {
				f.waitState(id, "failed")
				f.waitRunnerExit(id)
				if st := f.load(id); st.Reason != c.reason {
					t.Errorf("reason = %s, want %s", st.Reason, c.reason)
				}
				f.assertPath(id, "merge:"+c.outcome+"→")
			}
			if n := f.merges(); n != c.merges {
				t.Errorf("gh pr merge was called %d times, want %d", n, c.merges)
			}
		})
	}
}

// advanceBase は origin の統合ブランチに 1 コミット足し、その先頭を返す。
func (f *fixture) advanceBase(file, content string) string {
	f.t.Helper()
	clone := filepath.Join(f.root, "base-"+file)
	git(f.t, f.root, "clone", "-q", "--branch", integrationBase, f.origin, clone)
	writeFile(f.t, filepath.Join(clone, file), content, 0o644)
	git(f.t, clone, "add", ".")
	git(f.t, clone, "commit", "-q", "-m", "the base moves")
	git(f.t, clone, "push", "-q", "origin", integrationBase)
	return git(f.t, clone, "rev-parse", "HEAD")
}

// behind なら、宛先の最新をマージのコミットで取り込み、品質ゲート（quality）を通して push し、レビュー待ちへ戻る。rebase も強制 push もしない
// （元の先頭が、新しい先頭の 1 つ目の親として残る）。origin は強制 push を拒む。
func TestMergeBehindSyncsWithAMergeCommitAndReturnsToReview(t *testing.T) {
	t.Parallel()
	f, id, head := mergeReviewRun(t)
	git(t, f.origin, "config", "receive.denyNonFastForwards", "true")
	baseHead := f.advanceBase("other.txt", "base moved\n")
	f.ghFile("pr-head-ref", f.origin+"\nrefs/heads/"+f.branch+"\n")
	f.reviewMerge("approve", head)
	f.ready(id)
	f.reviewWait(id)

	f.assertPath(id, "merge:behind→merge-sync", "merge-sync:synced→quality", "quality:pass→publish", "publish:updated→ci", "linux-ci:not_needed→sync-ci")
	if n := f.merges(); n != 0 {
		t.Errorf("gh pr merge was called %d times", n)
	}
	pushed := f.originHead()
	if got, want := git(t, f.origin, "rev-list", "--parents", "-n", "1", pushed), pushed+" "+head+" "+baseHead; got != want {
		t.Errorf("the pushed head and its parents = %q, want %q (a merge commit on top of the reviewed head)", got, want)
	}
	if got := f.lastQualitySHA(id); got != pushed {
		t.Errorf("quality_gate.commit_sha = %s, want the pushed PR head %s", got, pushed)
	}
}

// 取り込みが衝突したら merge-sync-resolve が直し、直したマージのコミットも品質ゲートを通してから push してレビュー待ちへ戻る
// （衝突を直した後の再入の取り込みは synced で返る）。
func TestMergeSyncConflictIsResolvedByTheResolveStep(t *testing.T) {
	t.Parallel()
	f, id, _ := mergeReviewRun(t)
	wt := f.load(id).Unit(mainUnit).ActiveWorkspace()
	// 作業ブランチと宛先が同じファイルを別の中身で足す。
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
	f.respond(5, syncResolved(0.2))
	writeFile(t, filepath.Join(f.fdir, "responses", "5.run"), "echo both > clash.txt && git add clash.txt && git commit -q --no-edit\n", 0o644)
	f.ready(id)
	f.reviewWait(id)

	f.assertPath(id, "merge:behind→merge-sync", "merge-sync:conflict→merge-sync-resolve", "merge-sync-resolve:resolved→merge-sync", "merge-sync:synced→quality", "quality:pass→publish", "linux-ci:not_needed→sync-ci")
	git(t, f.origin, "merge-base", "--is-ancestor", head, f.originHead())
	if got := f.lastQualitySHA(id); got != f.originHead() {
		t.Errorf("quality_gate.commit_sha = %s, want the pushed PR head %s", got, f.originHead())
	}
}

// merge-review の後、入れている間に runner が居なくなったら、別の待ちへ移らずに失敗で終える。
func TestRunnerLostWhileLandingAfterMergeReviewFailsTheRun(t *testing.T) {
	t.Parallel()
	f, id, head := mergeReviewRun(t)
	f.reviewMerge("approve", head)
	f.ghFile("merge.kill", "")
	f.ready(id)
	f.waitRunnerExit(id)
	d := waitEnd(f, id)
	st := f.load(id)
	if d.State != "failed" || st.Reason != "interrupted_after_land" {
		t.Fatalf("state %s reason %s, want failed interrupted_after_land", d.State, st.Reason)
	}
	if n := f.merges(); n != 1 {
		t.Errorf("gh pr merge was called %d times, want 1", n)
	}
}

// merge-review が予算の上限で止まり、上げて続けた後も、入れている間に runner が居なくなれば失敗で終える。
func TestRunnerLostAfterRaisingTheBudgetOfMergeReviewStillFailsTheRun(t *testing.T) {
	t.Parallel()
	f, id, head := mergeReviewRun(t)
	overBudget := strings.Replace(claudeStructured(map[string]any{}, 3.1),
		`"subtype":"success","is_error":false`, `"subtype":"error_max_budget_usd","is_error":true`, 1)
	writeFile(t, filepath.Join(f.fdir, "responses", "4"), "1\n"+overBudget+"\n", 0o644)
	f.ready(id)
	f.waitGate(id, workflow.BudgetGate)

	f.respond(5, claudeStructured(map[string]any{"outcome": "approve", "summary": "ok", "reviewed_head": head}, 0.5))
	f.ghFile("merge.kill", "")
	if _, errOut, code := f.resume(ResumeOptions{ID: id, Unit: mainUnit, Input: "raise", HasInput: true}); code != ExitOK {
		t.Fatalf("resume exit %d: %s", code, errOut)
	}
	f.waitRunnerExit(id)
	d := waitEnd(f, id)
	if st := f.load(id); d.State != "failed" || st.Reason != "interrupted_after_land" {
		f.dumpRun(id)
		t.Fatalf("state %s reason %s, want failed interrupted_after_land", d.State, st.Reason)
	}
}

// 前に始めた実行（記録した定義の merge が llm で allow_pr_merge: true）は、再開しても始めたときの定義の写しで動き、
// merge のステップには gh pr merge の拒否を渡さない。
func TestRunStartedWithTheLLMMergeStepResumesWithItsOwnDefinition(t *testing.T) {
	t.Parallel()
	f, id, _ := mergeReviewRun(t)
	f.rewriteRecordedDefinition(id, "ticket-light", filepath.Join("testdata", "pre-merge-review", "ticket-light.yaml"))
	f.respond(4, claudeStructured(map[string]any{"outcome": "merged", "summary": "merged"}, 0.5))
	f.ready(id)
	f.waitState(id, "succeeded")
	f.waitRunnerExit(id)

	f.assertPath(id, "merge-route:integration→merge", "merge:merged→cleanup")
	assertDenied(t, "merge", f.claudeArgvForStep(id, "merge"), false)
	if got := f.load(id).Unit(mainUnit).Attempts("merge-review"); got != 0 {
		t.Errorf("merge-review ran %d times in a run started without it", got)
	}
}

// Codex の版には、宣言の無い merge を許す移行の扱いが当たらないので、柵が gh pr merge を許すか（--allow-merge）は
// 記録した定義の allow_pr_merge だけで決まる。前に始めた実行の merge には許し、いまの定義の merge-review には許さない。
func TestCodexFenceAllowsMergeOnlyInRunsStartedWithTheLLMMergeStep(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, step, state string
		old               bool
		output            map[string]any
	}{
		{name: "merge of a run started with the llm merge step", step: "merge", state: "succeeded", old: true,
			output: map[string]any{"outcome": "merged", "summary": "merged"}},
		{name: "merge-review of the built-in definition", step: "merge-review", state: "waiting",
			output: map[string]any{"outcome": "blocked", "summary": "止めた", "reviewed_head": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCodexTicketFixture(t)
			c.analyze("no")
			c.respond(3, ticketReview("clean", ""))
			c.respond(4, ticketVerifiedReview("clean", ""))
			c.respond(5, ticketCommitPass())
			c.respond(6, tc.output)
			id := c.start("ticket-codex", "uses_integration=true", "challenge_id=C-1")
			c.waitReview(id)
			if tc.old {
				c.f.rewriteRecordedDefinition(id, "ticket-codex", filepath.Join("testdata", "pre-merge-review", "ticket-codex.yaml"))
			}
			c.f.ready(id)
			c.f.waitState(id, tc.state)
			c.f.waitRunnerExit(id)

			// 6 回目の Codex の起動が、確かめるステップのもの。
			if turn := c.call(6, "turn"); !strings.Contains(turn, "（"+tc.step+"）") {
				t.Fatalf("codex call 6 is not the %s step: %s", tc.step, turn)
			}
			args := c.call(6, "args")
			if !strings.Contains(args, "__codex-fence") {
				t.Fatalf("%s has no fence: %s", tc.step, args)
			}
			if got := strings.Contains(args, "--allow-merge"); got != tc.old {
				t.Errorf("%s: --allow-merge = %v, want %v: %s", tc.step, got, tc.old, args)
			}
		})
	}
}

// rewriteRecordedDefinition は、実行が記録した定義を old の中身に差し替える（その定義で始めた実行を作る）。指示文と出力の型は
// いまのシステムの写し（前の指示文と型も残っている）。
func (f *fixture) rewriteRecordedDefinition(id, name, old string) {
	f.t.Helper()
	st := f.load(id)
	dir := filepath.Join(f.root, "recorded-definition")
	sub, err := fs.Sub(assets.FS, "workflows")
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.CopyFS(dir, sub); err != nil {
		f.t.Fatal(err)
	}
	data, err := os.ReadFile(old)
	if err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(dir, name+".yaml")
	if err := os.Chmod(path, 0o644); err != nil {
		f.t.Fatal(err)
	}
	writeFile(f.t, path, string(data), 0o644)
	wf, err := workflow.LoadAndValidate(path, workflow.Options{ScriptsDir: st.ScriptsDir})
	if err != nil {
		f.t.Fatal(err)
	}
	events := filepath.Join(runsDir(f.ws), id, runstate.EventsFile)
	b, err := os.ReadFile(events)
	if err != nil {
		f.t.Fatal(err)
	}
	if !strings.Contains(string(b), st.Workflow.Path) || !strings.Contains(string(b), st.Workflow.Hash) {
		f.t.Fatal("the events do not record the definition's path and hash")
	}
	out := strings.ReplaceAll(string(b), `"`+st.Workflow.Path+`"`, `"`+path+`"`)
	out = strings.ReplaceAll(out, st.Workflow.Hash, wf.Hash)
	writeFile(f.t, events, out, 0o644)
	if got := f.load(id).Workflow; got.Path != path || got.Hash != wf.Hash {
		f.t.Fatalf("recorded definition = %+v", got)
	}
}

// ワークスペースに定義を置かずに、システムの ticket 系の名前を渡した検査は通る。
func TestCheckPassesForEveryBuiltinTicketFlow(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "5.3.0")
	if _, err := os.Stat(FlowsDir(f.ws)); !os.IsNotExist(err) {
		t.Fatalf("the workspace has definitions: %v", err)
	}
	for _, name := range []string{"ticket", "ticket-light", "ticket-codex", "ticket-codex-claude-review",
		"ticket-light-codex", "ticket-light-codex-claude-review"} {
		env, out, errb := f.env()
		if code := Check(env, CheckOptions{Names: []string{name}}); code != ExitOK {
			t.Errorf("flow check %s exit %d\n%s\n%s", name, code, out, errb)
		}
	}
}
