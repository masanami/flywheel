package flow

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

func linuxCIOutput(outcome, sha, conclusion string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"outcome":%q,"needed":true,"commit_sha":%q,"base":"main","branch":"feat","workflow":"CI","run_id":"42",`+
		`"run_url":"https://github.com/o/r/actions/runs/42","conclusion":%q,"workflow_changed":true,"declaration_changed":true,"reasons":["パス: web/a.css（規則 web/）"],"detail":"d","failure_log_excerpt":""}`, outcome, sha, conclusion))
}

// まだ出力を返していなければ、欄を出さない（キーも出さない）。
func TestContractLinuxCIIsAbsentUntilTheStepReturnsOutput(t *testing.T) { // #1536
	t.Parallel()
	l := newEvlog(t, "analyze")
	l.start("analyze", 1)
	l.finish(runstate.StepFinished{Step: "analyze", Attempt: 1, Outcome: "ok"})
	l.goTo("analyze", "linux-ci")
	l.start("linux-ci", 1)
	d := l.doc()
	if d.LinuxCI != nil {
		t.Fatalf("linux_ci = %+v, want nil while the step is running", d.LinuxCI)
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "linux_ci") {
		t.Errorf("linux_ci key must be omitted: %s", b)
	}
}

// 最後に終わった実行の記録（結果・run の URL・結論・コミット）を、そのまま写す。
func TestContractLinuxCICarriesTheLastFinishedRunsRecord(t *testing.T) { // #1536
	t.Parallel()
	l := newEvlog(t, "linux-ci")
	l.start("linux-ci", 1)
	l.finish(runstate.StepFinished{Step: "linux-ci", Attempt: 1, Outcome: "failed", Output: linuxCIOutput("failed", "aaa111", "failure")})
	l.goTo("linux-ci", "linux-ci")
	l.start("linux-ci", 2)
	l.finish(runstate.StepFinished{Step: "linux-ci", Attempt: 2, Outcome: "passed", Output: linuxCIOutput("passed", "bbb222", "success")})
	g := l.doc().LinuxCI
	if g == nil {
		t.Fatal("linux_ci is missing")
	}
	want := contractLinuxCI{Attempt: 2, CommitSHA: "bbb222", Conclusion: "success", Detail: "d", Needed: true, Outcome: "passed",
		RunURL: "https://github.com/o/r/actions/runs/42", Workflow: "CI", WorkflowChanged: true, DeclarationChanged: true}
	if *g != want {
		t.Fatalf("linux_ci = %+v, want %+v", *g, want)
	}
	b, err := json.Marshal(l.doc())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"linux_ci":{"attempt":2,"commit_sha":"bbb222","conclusion":"success"`) {
		t.Errorf("linux_ci is not in the contract JSON in the sorted form: %s", b)
	}
}

// 最後の実行の出力が読めないときは、前の実行へ遡らない。終わっていない実行は数えない。
func TestContractLinuxCIDoesNotFallBackWhenTheLastIsUnreadable(t *testing.T) { // #1536
	t.Parallel()
	l := newEvlog(t, "linux-ci")
	l.start("linux-ci", 1)
	l.finish(runstate.StepFinished{Step: "linux-ci", Attempt: 1, Outcome: "passed", Output: linuxCIOutput("passed", "aaa111", "success")})
	l.goTo("linux-ci", "linux-ci")
	l.start("linux-ci", 2)
	if g := l.doc().LinuxCI; g == nil || g.CommitSHA != "aaa111" {
		t.Fatalf("linux_ci = %+v, want the finished run's record", g)
	}
	l.finish(runstate.StepFinished{Step: "linux-ci", Attempt: 2, Outcome: "error", Output: json.RawMessage(`{"outcome":7}`)})
	if g := l.doc().LinuxCI; g != nil {
		t.Fatalf("linux_ci = %+v, want none", g)
	}
}
