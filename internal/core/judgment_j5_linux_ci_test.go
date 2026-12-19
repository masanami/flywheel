package core

import (
	"context"
	"strings"
	"testing"
)

// #1536: 完了の検証（J5）の入力の「照合の結果」に、フローの Linux の CI の記録を、検証する版（PR の head）と突き合わせて載せる。
// intakeFixture の PR の head は prChecks の "abc123"。

// linuxCIOut は、フロー flow の契約の出力。steps に Linux の CI のステップ（linux-ci）があるのは withStep のとき。
func linuxCIOut(rec *ContractLinuxCI, withStep bool) ContractLaunchOutput {
	out := intakeOut(intakeOptsWithLand, intakeArtsOK, intakeFactsMet)
	flow := "quick-build"
	out.Status.Flow = &flow
	out.Status.Steps = []ContractStep{{Seq: 1, Step: "implement", Kind: "llm", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:00:00Z", ModelsUsed: []string{}}}
	if withStep {
		out.Status.Steps = append(out.Status.Steps, ContractStep{Seq: 2, Step: "linux-ci", Kind: "command", Attempt: 1, State: "finished", StartedAt: "2026-12-01T00:01:00Z", ModelsUsed: []string{}})
	}
	out.Status.LinuxCI = rec
	return out
}

func linuxCIRecord(sha, outcome, conclusion, detail string) *ContractLinuxCI {
	return &ContractLinuxCI{Attempt: 1, CommitSHA: sha, Conclusion: conclusion, Detail: detail, Needed: outcome != "not_needed", Outcome: outcome,
		RunURL: "https://github.com/o/r/actions/runs/9", Workflow: "CI"}
}

func TestJ5Input_LinuxCIPassedOnTheHead(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, linuxCIOut(linuxCIRecord("abc123", "passed", "success", ""), true))
	for _, want := range []string{"フローの Linux の CI の記録", "passed（成功）", "abc123", "https://github.com/o/r/actions/runs/9", "結論: success", "head と一致する", "Linux の CI は成功した"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	rec := in[strings.Index(in, "## 照合の結果\n"):]
	rec = rec[:strings.Index(rec[3:], "\n## ")+3]
	if !strings.Contains(rec, "フローの Linux の CI の記録") {
		t.Errorf("the record is not in the 照合の結果 section:\n%s", rec)
	}
}

func TestJ5Input_LinuxCIOfAnotherCommitIsNotEvidenceForTheHead(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, linuxCIOut(linuxCIRecord("0ld9999", "passed", "success", ""), true))
	for _, want := range []string{"0ld9999", "head（abc123）と一致しない", "Linux 未確認"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "Linux の CI は成功した") {
		t.Errorf("a record of another commit must not read as passed:\n%s", in)
	}
}

func TestJ5Input_LinuxCIFailedOnTheHeadIsShown(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, linuxCIOut(linuxCIRecord("abc123", "failed", "failure", ""), true))
	if !strings.Contains(in, "Linux の CI は落ちた") || strings.Contains(in, "Linux の CI は成功した") {
		t.Errorf("failed must read as failed:\n%s", in)
	}
}

// Linux 未確認は、満たしたものとして扱わず、理由（記録の説明）を載せる。
func TestJ5Input_LinuxCIUnverifiedIsNotAPass(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, linuxCIOut(linuxCIRecord("abc123", "unverified", "", "Linux 未確認: gh workflow run に失敗した"), true))
	for _, want := range []string{"unverified（Linux 未確認）", "満たしたものとして扱わない", "gh workflow run に失敗した"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "Linux の CI は成功した") {
		t.Errorf("unverified must not read as passed:\n%s", in)
	}
}

// 当たらない変更は、回す必要が無いという記録で、未確認ではない。
func TestJ5Input_LinuxCINotNeededIsNotUnverified(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, linuxCIOut(linuxCIRecord("abc123", "not_needed", "", ""), true))
	if !strings.Contains(in, "回す必要が無いという記録で、未確認ではない") || strings.Contains(in, "Linux の CI は成功した") {
		t.Errorf("not_needed must say no run was needed:\n%s", in)
	}
}

func TestJ5Input_LinuxCIStepWithoutARecordIsUnverified(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, linuxCIOut(nil, true))
	for _, want := range []string{"結果はまだ記録されていない", "Linux 未確認"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
}

// Linux の CI を回さない作りのフロー（ステップが無い）は、区画に何も足さない。
func TestJ5Input_FlowWithoutALinuxCIStepAddsNothing(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, linuxCIOut(nil, false))
	if strings.Contains(in, "フローの Linux の CI の記録") {
		t.Errorf("a flow without the linux-ci step must add nothing:\n%s", in)
	}
}

// 当たったのに起動できる CI が無い（skipped_no_ci）ときは、Linux で確かめていないものとして、問いを示す。成功とも未確認ではないとも言わない。
func TestJ5Input_LinuxCISkippedNoCIIsNotChecked(t *testing.T) {
	t.Parallel()
	rec := linuxCIRecord("abc123", "skipped_no_ci", "", "起動できる CI が無い")
	in := j5InputAfter(t, linuxCIOut(rec, true))
	for _, want := range []string{"skipped_no_ci（当たったが、起動できる CI が無く、起動していない）", "Linux 未確認と同じ扱い", "「Linux 未確認のまま入れるか」"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	for _, bad := range []string{"Linux の CI は成功した", "未確認ではない"} {
		if strings.Contains(in, bad) {
			t.Errorf("skipped_no_ci must not read as %q:\n%s", bad, in)
		}
	}
}

// 宣言で外してある（disabled）ときは、宣言した人の決めとして示し、満たしていない・判断できないの理由にしない。
func TestJ5Input_LinuxCIDisabledIsTheDeclarersDecision(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, linuxCIOut(linuxCIRecord("abc123", "disabled", "", "宛先の宣言が enabled: false"), true))
	for _, want := range []string{"disabled（当たったが、宣言で外してあり、起動していない）", "宣言した人の決めなので", "「宣言で無効」"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "Linux の CI は成功した") {
		t.Errorf("disabled must not read as passed:\n%s", in)
	}
}

// PR が .github/workflows/ を変えているときは、成功しても、PR が変えた定義で走った成功なので、成功の根拠にしない。
func TestJ5Input_LinuxCIPassedOnAChangedWorkflowIsNotEvidence(t *testing.T) {
	t.Parallel()
	rec := linuxCIRecord("abc123", "passed", "success", "")
	rec.WorkflowChanged = true
	in := j5InputAfter(t, linuxCIOut(rec, true))
	for _, want := range []string{"PR が変えたワークフローの定義で走った", "成功の根拠にしない（Linux 未確認と同じ扱い）", "「Linux 未確認のまま入れるか」"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	// 結果の札は「成功」と言わない。検証役が、成功の行だけ拾って満たしているとしないため。
	for _, bad := range []string{"passed（成功）", "Linux の CI は成功した"} {
		if strings.Contains(in, bad) {
			t.Errorf("a pass on a changed workflow must not read as %q:\n%s", bad, in)
		}
	}
}

// 落ちたがログが取れない（failed_no_log）は、差し戻しでは直らないので、判断できないにして、回し直すかを問う。
func TestJ5Input_LinuxCIFailedWithoutALogAsksWhetherToRerun(t *testing.T) {
	t.Parallel()
	in := j5InputAfter(t, linuxCIOut(linuxCIRecord("abc123", "failed_no_log", "failure", ""), true))
	for _, want := range []string{"failed_no_log（失敗。失敗ログは取れなかった）", "差し戻しでは直らない", "判断できないを選び", "「Linux の CI が落ちたが、ログが取れない。このまま入れるか、回し直すか」"} {
		if !strings.Contains(in, want) {
			t.Errorf("input lacks %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "満たしていないを選") || strings.Contains(in, "Linux の CI は成功した") {
		t.Errorf("failed_no_log must not read as unmet or passed:\n%s", in)
	}
}

// 宣言ファイルを変える PR は、どの結果でも、宣言の変更を含むとして、人に確かめるものにする。落ちたときは満たしていないのまま。
func TestJ5Input_LinuxCIDeclarationChangeIsForAHumanToConfirm(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"passed", "disabled", "unverified"} {
		rec := linuxCIRecord("abc123", outcome, "", "")
		rec.DeclarationChanged = true
		in := j5InputAfter(t, linuxCIOut(rec, true))
		for _, want := range []string{"宣言の変更を含む。人に確かめる", "判断できないを選び", "「Linux の確認の規則を変える宣言の変更を、このまま入れるか」"} {
			if !strings.Contains(in, want) {
				t.Errorf("%s: input lacks %q:\n%s", outcome, want, in)
			}
		}
		if strings.Contains(in, "Linux の CI は成功した") || strings.Contains(in, "判断できないにはしない") {
			t.Errorf("%s: a declaration change must not read as a plain pass or as the declarer's decision:\n%s", outcome, in)
		}
	}
	rec := linuxCIRecord("abc123", "failed", "failure", "")
	rec.DeclarationChanged = true
	in := j5InputAfter(t, linuxCIOut(rec, true))
	if !strings.Contains(in, "Linux の CI は落ちた") || strings.Contains(in, "宣言の変更を含む") {
		t.Errorf("a failure stays a failure:\n%s", in)
	}
}

// 記録のコミットから PR の head までが衝突の無い取り込みだけなら、その記録を今の head の記録として読む。それ以外は別の版として扱う。
// タスクの検証だけに閉じない関数（readLinuxCIRecordedHead・markMergedIn）で確かめる。
func TestLinuxCIRecordedHead_MergeInOnlyReadsAsTheCurrentHead(t *testing.T) {
	t.Parallel()
	const recorded, head = "r0", "r1"
	pr := UpstreamPullRequestChecks{URL: "https://github.com/o/r/pull/1", Base: "main", HeadSHA: head}
	mergeIn := func(c *fakeCompare) {
		c.set(recorded, head, withFiles(ahead(commit("m-"+head, "main", "m0"), commit(head, "Merge", recorded, "m-"+head)), UpstreamFile{Filename: "a", Patch: "p"}))
		c.set("main", head, ahead(commit(recorded, "fix", "p0"), commit(head, "Merge", recorded, "m-"+head)))
		c.set("m-"+head, head, ahead(commit(recorded, "fix", "p0")))
	}
	conflictFix := func(c *fakeCompare) {
		c.set(recorded, head, withFiles(ahead(commit("m-"+head, "main", "m0"), commit(head, "Merge", recorded, "m-"+head)), UpstreamFile{Filename: "a.go", Patch: "RESOLVED"}))
		c.set("main", head, ahead(commit(recorded, "fix", "p0"), commit(head, "Merge", recorded, "m-"+head)))
		c.set("m-"+head, head, withFiles(ahead(commit(recorded, "fix", "p0")), UpstreamFile{Filename: "a.go", Patch: "RESOLVED"}))
	}
	otherChange := func(c *fakeCompare) {
		c.set(recorded, head, ahead(commit(head, "new work", recorded)))
		c.set("main", head, ahead(commit(recorded, "fix", "p0"), commit(head, "new work", recorded)))
	}
	cases := []struct {
		name  string
		setup func(*fakeCompare) UpstreamCompareSource
		want  linuxCIHeadReading
	}{
		{"merge-in only", func(c *fakeCompare) UpstreamCompareSource { mergeIn(c); return c }, linuxCIHeadMergedIn},
		{"merge-in that fixed a conflict", func(c *fakeCompare) UpstreamCompareSource { conflictFix(c); return c }, linuxCIHeadOtherVersion},
		{"another change", func(c *fakeCompare) UpstreamCompareSource { otherChange(c); return c }, linuxCIHeadOtherVersion},
		{"comparison unreadable", func(c *fakeCompare) UpstreamCompareSource { return c }, linuxCIHeadOtherVersion},
		{"no comparison source", func(*fakeCompare) UpstreamCompareSource { return nil }, linuxCIHeadOtherVersion},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := readLinuxCIRecordedHead(context.Background(), tc.setup(newFakeCompare()), recorded, pr); got != tc.want {
				t.Fatalf("reading = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("the same commit needs no comparison", func(t *testing.T) {
		c := newFakeCompare()
		same := pr
		same.HeadSHA = recorded
		if got := readLinuxCIRecordedHead(context.Background(), c, recorded, same); got != linuxCIHeadSame || len(c.calls) != 0 {
			t.Fatalf("reading = %v, comparisons = %v", got, c.calls)
		}
	})

	// 入力の文面: 取り込みだけなら今の head の記録として、結果の種類ごとの読み方（成功・失敗）を出す。別の版は「一致しない」のまま。
	section := func(outcome string, setup func(*fakeCompare)) string {
		c := newFakeCompare()
		setup(c)
		rec := &j5LinuxCIRecord{HasStep: true, Record: linuxCIRecord(recorded, outcome, "success", "")}
		rec.markMergedIn(context.Background(), c, []UpstreamPullRequestChecks{pr})
		return formatLinuxCISection(rec, []UpstreamPullRequestChecks{pr})
	}
	if got := section("passed", mergeIn); !strings.Contains(got, "衝突の無い取り込みだけなので、今の head の記録として読む") || !strings.Contains(got, "Linux の CI は成功した") || strings.Contains(got, "一致しない") {
		t.Errorf("passed after a merge-in:\n%s", got)
	}
	if got := section("failed", mergeIn); !strings.Contains(got, "今の head の記録として読む") || !strings.Contains(got, "Linux の CI は落ちた") {
		t.Errorf("failed after a merge-in:\n%s", got)
	}
	if got := section("passed", conflictFix); !strings.Contains(got, "一致しない") || strings.Contains(got, "Linux の CI は成功した") {
		t.Errorf("passed before a conflict-fixing merge-in:\n%s", got)
	}
	// 記録が先頭と一致するときは、比べない。
	c := newFakeCompare()
	rec := &j5LinuxCIRecord{HasStep: true, Record: linuxCIRecord(head, "passed", "success", "")}
	rec.markMergedIn(context.Background(), c, []UpstreamPullRequestChecks{pr})
	if len(c.calls) != 0 || len(rec.MergedIn) != 0 {
		t.Errorf("a matching record was compared: calls %v, merged-in %v", c.calls, rec.MergedIn)
	}
}
