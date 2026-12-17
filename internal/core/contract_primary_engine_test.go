package core

import (
	"slices"
	"testing"
)

// AC-8adf38a1: form: flow の開始（タスクの委譲・反映の依頼・仕様の下書き）と確かめは、サイクルの始めに読んだ主の AI を
// `--primary-engine` で渡す。渡さない（空の）ときは引数を足さない。
func TestFlowCommandArgs_PassesThePrimaryEngineToEveryStart(t *testing.T) {
	t.Parallel()
	s := &Store{workspace: "/ws", flowExecutable: "/bin/flywheel"}
	c := &Connector{ID: "flywheel-flow", Form: ConnectorFormFlow, PermissionMode: PermissionModeAuto}
	fills := map[string]struct {
		cmd  contractCmd
		fill contractFill
	}{
		"task":    {contractCmdStart, contractFill{ChallengeID: "C-1", TaskID: "T-1", Flow: "ticket"}},
		"reflect": {contractCmdReflect, contractFill{ChallengeID: "C-1", ArtifactRef: "ref"}},
		"spec":    {contractCmdSpec, contractFill{ChallengeID: "C-1", Spec: &specContractFill{DraftFile: "d.md", BriefFile: "b", BriefDir: "d", RepoDir: "r", BudgetMicros: 1_000_000}}},
	}
	for name, c0 := range fills {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := c0.fill
			without, err := s.flowCommandArgs(c, c0.cmd, f)
			if err != nil || slices.Contains(without, "--primary-engine") {
				t.Fatalf("without engine: %q, %v; want no --primary-engine", without, err)
			}
			for _, engine := range []string{"claude", "codex"} {
				f.PrimaryEngine = engine
				got, err := s.flowCommandArgs(c, c0.cmd, f)
				if err != nil {
					t.Fatal(err)
				}
				i := slices.Index(got, "--primary-engine")
				if i < 0 || got[i+1] != engine || i+2 >= len(got) {
					t.Fatalf("args = %q, want --primary-engine %s before the flow name", got, engine)
				}
				// フローの名前が最後のまま、ほかの引数は変わらない。
				if !slices.Equal(slices.Delete(slices.Clone(got), i, i+2), without) {
					t.Errorf("args = %q, differ from %q beyond --primary-engine", got, without)
				}
			}
		})
	}
}

func TestFlowCheckCommand_PrimaryEngine(t *testing.T) {
	t.Parallel()
	s := &Store{flowExecutable: "/bin/flywheel"}
	got, err := s.flowCheckCommand("/ws", "ticket", "codex")
	want := []string{"/bin/flywheel", "flow", "check", "--workspace", "/ws", "--json", "--primary-engine", "codex", "ticket"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	got, _ = s.flowCheckCommand("/ws", "ticket", "")
	if slices.Contains(got, "--primary-engine") {
		t.Errorf("got %q, want no --primary-engine", got)
	}
}
