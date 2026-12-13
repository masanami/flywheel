package flow

import (
	"slices"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// 失敗・中止で残った作業ツリーは、契約の出力の成果物（種類 other・役割 worktree）に出る。片付けた後・失敗でないときは出ない。
func TestContractArtifactsNameTheWorktreeLeftByAFailedRun(t *testing.T) {
	t.Parallel()
	want := artifact{Kind: artifactOther, Ref: "/wt/task-1", Role: roleWorktree}
	for _, tc := range []struct {
		status   string
		released bool
		has      bool
	}{
		{runstate.StatusFailed, false, true},
		{runstate.StatusCancelled, false, true},
		{runstate.StatusFailed, true, false},
		{runstate.StatusSucceeded, false, false},
	} {
		st := &runstate.State{Status: tc.status, Units: []*runstate.Unit{{Workspace: &runstate.Workspace{WorktreePath: "/wt/task-1", Branch: "b", Released: tc.released}}}}
		if got := slices.Contains(artifacts(st), want); got != tc.has {
			t.Errorf("%s released=%v: has worktree artifact = %v, want %v", tc.status, tc.released, got, tc.has)
		}
	}
}
