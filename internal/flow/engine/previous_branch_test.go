package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// previous_branch があれば提案のブランチ名を使わない。前の実行の所有の印がある作業ツリーは引き継いで、release が片付ける。
// 印の無い（人が作った）作業ツリーは自分のものにしない。
func TestWorkspaceAcquireTakesOverThePreviousRunsWorktree(t *testing.T) {
	for _, tc := range []struct {
		name, mark, reason string
	}{
		{"left by a previous run", "20260101-000000-prev main\n", "released"},
		{"not created by a run", "", "kept"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tl := newTools(t)
			gitdir := filepath.Join(tl.wt, "wt", ".fake-gitdir")
			if err := os.MkdirAll(gitdir, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.mark != "" {
				tl.write(gitdir, ownerFile, tc.mark)
			}
			st, _ := tl.start("ws-previous", map[string]any{"previous_branch": "fix/task-7-first"})
			if st.Status != runstate.StatusSucceeded || st.Reason != tc.reason {
				t.Fatalf("status %s reason %s, want %s: %v", st.Status, st.Reason, tc.reason, steps(st))
			}
			if got := strings.TrimSpace(tl.read(tl.wt, "setup.calls")); got != "7 fix/task-7-first main" {
				t.Errorf("worktree-setup args = %q", got)
			}
		})
	}
}

func TestWorkspaceAcquireWithoutPreviousBranchKeepsTheProposedName(t *testing.T) {
	tl := newTools(t)
	st, _ := tl.start("ws-previous", nil)
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status %s: %v", st.Status, steps(st))
	}
	if got := strings.TrimSpace(tl.read(tl.wt, "setup.calls")); got != "7 feature/issue-7-new-name main" {
		t.Errorf("worktree-setup args = %q", got)
	}
}
