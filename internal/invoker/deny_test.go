package invoker

import (
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// disallowedValues は --disallowedTools に並ぶ値（次のフラグの手前まで）。
func disallowedValues(t *testing.T, args []string) []string {
	t.Helper()
	i := slices.Index(args, "--disallowedTools")
	if i < 0 {
		t.Fatalf("no --disallowedTools in %q", args)
	}
	var out []string
	for _, a := range args[i+1:] {
		if strings.HasPrefix(a, "--") {
			break
		}
		out = append(out, a)
	}
	return out
}

// 委譲の子には、新規も再開も、gh pr merge と既定ブランチへの git push の拒否を渡す。作業ブランチへの push は拒否しない。
func TestDelegateArgsDenyMergeAndDefaultBranchPush(t *testing.T) {
	for _, resume := range []bool{false, true} {
		got := disallowedValues(t, buildDelegateArgs(core.DelegateLaunchInput{DefaultBranch: "trunk", IsResume: resume}))
		want := []string{"Bash(flywheel:*)", "Bash(gh pr merge:*)",
			"Bash(git push *--all*)", "Bash(git push *--branches*)", "Bash(git push *--mirror*)"}
		for _, b := range []string{"main", "trunk"} {
			for _, ref := range []string{"* " + b, "* +" + b, "* refs/heads/" + b, "* +refs/heads/" + b, "*:" + b, "*:refs/heads/" + b} {
				want = append(want, "Bash(git push "+ref+")", "Bash(git push "+ref+" *)")
			}
		}
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("resume=%v: missing %q in %q", resume, w, got)
			}
		}
		for _, bad := range []string{"Bash(git push:*)", "Bash(git push *)", "Bash(git:*)"} {
			if slices.Contains(got, bad) {
				t.Errorf("resume=%v: %q would block pushing the work branch", resume, bad)
			}
		}
		if got[0] != "Bash(flywheel:*)" {
			t.Errorf("first value = %q", got[0])
		}
	}
}

// 既定ブランチが main のときは重ねて並べず、分からないときも main は拒否する。
func TestDelegateArgsDefaultBranchMainOrUnknown(t *testing.T) {
	for _, def := range []string{"main", ""} {
		got := disallowedValues(t, buildDelegateArgs(core.DelegateLaunchInput{DefaultBranch: def}))
		n := 0
		for _, v := range got {
			if v == "Bash(git push * main)" {
				n++
			}
			if v == "Bash(git push * )" {
				t.Errorf("empty branch rule: %q", got)
			}
		}
		if n != 1 {
			t.Errorf("default %q: main rule count = %d", def, n)
		}
		// 分からないときは main と master を拒否する（フローの側と同じ）。
		if master := slices.Contains(got, "Bash(git push * master)"); master != (def == "") {
			t.Errorf("default %q: master denied = %v", def, master)
		}
	}
}
