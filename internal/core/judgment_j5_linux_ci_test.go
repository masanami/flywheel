package core

import (
	"strings"
	"testing"
)

// #1536: 完了の検証（J5）の入力の「照合の結果」に、フローの Linux の CI の記録を、検証する版（PR の head）と照らして載せる。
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
