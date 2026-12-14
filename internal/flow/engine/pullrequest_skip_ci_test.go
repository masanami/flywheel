package engine

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// flywheel#2010: 取り込み（sync）と入れる操作（land）の skip_ci。
// 取り込みのマージのコミットには、skip_ci が真のときだけ本文に [skip ci] の行を足す（題名は変えない）。
// land は、skip_ci が真のとき squash の本文を明示して渡し、題名にも本文にも [skip ci] を含めない。

const mergeSubject = "Merge remote-tracking branch 'origin/main'"

// 取り込みの action（sync）に skip_ci の真を渡して衝突なしで取り込むと、マージのコミットの題名はいまと同じで、メッセージは [skip ci] を含む。（AC-927e174c）
func TestSyncWithSkipCIAddsTheMarkerToTheMergeCommitAndKeepsTheSubject(t *testing.T) {
	p := newPREnv(t)
	p.advanceBase("other.txt", "x\n")
	st, _ := p.sync(map[string]any{"skip_ci": "true"})
	if st.Reason != "synced" {
		t.Fatalf("reason %s", st.Reason)
	}
	if got := rgit(t, p.repo, "log", "-1", "--format=%s"); got != mergeSubject {
		t.Errorf("subject = %q, want %q", got, mergeSubject)
	}
	if got := rgit(t, p.repo, "log", "-1", "--format=%b"); got != "[skip ci]" {
		t.Errorf("body = %q, want the marker line", got)
	}
}

// 衝突して、衝突を解いて git commit --no-edit でマージを終えたとき、そのマージのコミットのメッセージは [skip ci] を含む。（AC-d8d3850e）
func TestSyncWithSkipCIKeepsTheMarkerWhenAConflictIsResolvedWithCommitNoEdit(t *testing.T) {
	p := newPREnv(t)
	p.advanceBase("conflict.txt", "main side\n")
	commitFile(t, p.repo, "conflict.txt", "branch side\n", "feat: the same file")
	st, _ := p.sync(map[string]any{"skip_ci": "true"})
	if st.Status != runstate.StatusSucceeded || st.Reason != "synced" {
		t.Fatalf("status %s reason %s", st.Status, st.Reason)
	}
	if got := rgit(t, p.repo, "log", "-1", "--format=%s"); got != mergeSubject {
		t.Errorf("subject = %q", got)
	}
	if got := rgit(t, p.repo, "log", "-1", "--format=%B"); !strings.Contains(got, "[skip ci]") {
		t.Errorf("the resolved merge commit lost the marker: %q", got)
	}
}

// skip_ci を渡さない・偽を渡したとき、マージのコミットのメッセージはいまと同じで、[skip ci] を含まない。（AC-d279649d）
func TestSyncWithoutSkipCILeavesTheMergeCommitMessageAsItWas(t *testing.T) {
	for name, in := range map[string]map[string]any{"absent": {}, "false": {"skip_ci": "false"}} {
		t.Run(name, func(t *testing.T) {
			p := newPREnv(t)
			p.advanceBase("other.txt", "x\n")
			if st, _ := p.sync(in); st.Reason != "synced" {
				t.Fatalf("reason %s", st.Reason)
			}
			if got := rgit(t, p.repo, "log", "-1", "--format=%B"); got != mergeSubject {
				t.Errorf("message = %q, want only the subject %q", got, mergeSubject)
			}
		})
	}
}

// skip_ci が真偽の文字列でなければ、偽とは読まずに誤りにする（作る前に止まり、マージのコミットを作らない）。
func TestSyncRejectsASkipCIThatIsNotTrueOrFalse(t *testing.T) {
	p := newPREnv(t)
	p.advanceBase("other.txt", "x\n")
	st, _ := p.sync(map[string]any{"skip_ci": "yes"})
	if st.Status != runstate.StatusFailed || p.localHead() != p.head {
		t.Fatalf("status %s reason %s head %s", st.Status, st.Reason, p.localHead())
	}
}

func (p *prEnv) landSkipCI(skip string, title string) *runstate.State {
	p.t.Helper()
	view := p.openView()
	if title != "" {
		view = p.titled(view, title)
	}
	p.tl.write(p.tl.gh, "pr-view.json", view)
	merged := p.view("MERGED", p.head, "main", "squashed01", false)
	if title != "" {
		merged = p.titled(merged, title)
	}
	p.tl.write(p.tl.gh, "merge.then", merged)
	inputs := map[string]any{"json": `{"outcome":"back","detail":"x"}`, "pr": 7, "base": "main"}
	if skip != "" {
		inputs["skip_ci"] = skip
	}
	st, e := p.tl.start("pr-land", inputs)
	if st.Status != runstate.StatusWaiting {
		p.t.Fatalf("status %s", st.Status)
	}
	return mustResolve(p.t, e, Resolution{Input: "land", HasInput: true, ApprovedRef: p.head})
}

// land に skip_ci の真を渡して入れるとき、gh pr merge へ渡す題名と本文のどちらにも [skip ci] が無い。（AC-49518800）
// PR の題名に [skip ci] と書いてあっても、squash の題名へは写さない。
func TestLandWithSkipCIPassesNoMarkerInTheSubjectOrTheBody(t *testing.T) {
	for _, title := range []string{"feat: widget", "feat: widget [skip ci]"} {
		p := newPREnv(t)
		st := p.landSkipCI("true", title)
		if st.Reason != "landed" {
			t.Fatalf("title %q: status %s reason %s", title, st.Status, st.Reason)
		}
		if call := p.mergeCall(); call == "" || strings.Contains(call, "[skip ci]") {
			t.Errorf("title %q: merge call %q must not carry the marker", title, call)
		}
		if got := p.mergeCall(); !strings.Contains(got, "\t--subject\tfeat: widget (#7)") {
			t.Errorf("title %q: subject is not the PR title: %q", title, got)
		}
	}
}

// land に skip_ci の真を渡して入れるとき、gh pr merge へ本文が明示して渡される。（AC-70b9a034）
func TestLandWithSkipCIPassesAnExplicitBody(t *testing.T) {
	p := newPREnv(t)
	p.landSkipCI("true", "feat: widget")
	if call := p.mergeCall(); !strings.Contains(call, "\t--body\t") {
		t.Fatalf("merge call %q has no explicit --body", call)
	}
}

// land に skip_ci を渡さない・偽を渡したとき、gh pr merge へ渡す引数はいまと同じである。（AC-5cec48b3）
func TestLandWithoutSkipCIPassesTheSameArguments(t *testing.T) {
	for name, skip := range map[string]string{"absent": "", "false": "false"} {
		t.Run(name, func(t *testing.T) {
			p := newPREnv(t)
			p.landSkipCI(skip, "feat: widget")
			want := "pr\tmerge\t7\t--squash\t--match-head-commit\t" + p.head + "\t--subject\tfeat: widget (#7)"
			if got := p.mergeCall(); got != want {
				t.Fatalf("merge call = %q, want %q", got, want)
			}
		})
	}
}

// 宣言が真で、PR の先頭にチェックが 1 つも付かないとき、land はチェックが無いことを理由に blocked を返さない。（AC-69771505）
func TestLandWithSkipCIIsNotBlockedWhenNoChecksAreReported(t *testing.T) {
	p := newPREnv(t)
	p.tl.write(p.tl.gh, "checks.none", "")
	st := p.landSkipCI("true", "feat: widget")
	if st.Status != runstate.StatusSucceeded || st.Reason != "landed" {
		t.Fatalf("status %s reason %s output %v", st.Status, st.Reason, landOut(t, st))
	}
	if !strings.Contains(p.ghCalls(), "pr\tchecks\t7") {
		t.Errorf("the checks were not read:\n%s", p.ghCalls())
	}
}

// skip_ci が真偽の文字列でなければ、入れずに誤りにする。
func TestLandRejectsASkipCIThatIsNotTrueOrFalse(t *testing.T) {
	p := newPREnv(t)
	st := p.landSkipCI("yes", "feat: widget")
	if st.Status != runstate.StatusFailed || p.merges() != 0 {
		t.Fatalf("status %s reason %s merges %d", st.Status, st.Reason, p.merges())
	}
}
