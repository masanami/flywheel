package core

import (
	"context"
	"encoding/json"
	"testing"
)

// 周の始めの手元の取得は、判断点を起動する前に行い、結果を作業ログに残す。

type orderFakeSync struct{ events *[]string }

func (o orderFakeSync) FetchOrigin(context.Context, string) error {
	*o.events = append(*o.events, "fetch")
	return nil
}
func (o orderFakeSync) CountBehind(context.Context, string, string) (int, error) { return 3, nil }
func (o orderFakeSync) FastForward(context.Context, string, string) error {
	*o.events = append(*o.events, "ff")
	return nil
}

func TestRunCycle_SyncsBaseClonesBeforeAnyJudgmentAndRecordsIt(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	f.create(t, "課題")
	var events []string
	inv := &cycleFakeInvoker{handle: func(_ cycleCall) JudgmentLaunchOutput {
		events = append(events, "judgment")
		return JudgmentLaunchOutput{Result: RunResultErrored}
	}}
	conn, err := parseConnectorsDeclaration([]byte(`{"version":1,"connectors":[{"id":"direct","form":"brief","permission_mode":"auto","operations":[{"id":"brief","interactive":false,"child_may_decide":true,"artifacts":"pr"}]}],
	"repos":[{"name":"r","remote":"o/r","default_branch":"main","connector":"direct","slots":{"provider":"worktree","base":"repos/r","count":1}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	f.conn = conn
	in := f.input(inv)
	in.BaseSync = orderFakeSync{events: &events}
	git := newFakeSlotGit()
	git.states[f.s.Workspace()+"/repos/r"] = SlotTreeState{Exists: true, PointerOK: true, Branch: "main", OriginURL: "https://github.com/o/r.git"}
	in.Git = git
	res := f.run(t, in)

	if len(events) < 3 || events[0] != "fetch" || events[1] != "ff" || events[2] != "judgment" {
		t.Fatalf("events = %v, want fetch, ff, then judgment", events)
	}
	var found bool
	for _, a := range backupActivities(t, f.s) {
		if a.Action != ActivityActionBaseSync {
			continue
		}
		found = true
		var after struct {
			Repos []BaseSyncItem `json:"repos"`
		}
		if err := json.Unmarshal(a.After, &after); err != nil {
			t.Fatal(err)
		}
		if a.EntityID != res.Cycle.ID || len(after.Repos) != 1 || after.Repos[0].Behind != 3 {
			t.Errorf("row = %+v / %+v", a, after)
		}
	}
	if !found {
		t.Error("no base_sync activity row")
	}
}
