package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// startStopping は「pull-request のステップに入る前で止める」指定を付けて run を始め、最初のゲートか終端まで進める。
func startStopping(t *testing.T, name string, inputs map[string]any) (*runstate.State, *Engine) {
	t.Helper()
	scripts := testdata(t, "scripts")
	wf, err := workflow.LoadAndValidate(testdata(t, "workflows", name+".yaml"), workflow.Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	raw := map[string]json.RawMessage{}
	for k, v := range inputs {
		b, _ := json.Marshal(v)
		raw[k] = b
	}
	e, err := Start(StartParams{RunsDir: t.TempDir(), WF: wf, Inputs: raw, ScriptsDir: scripts, WorkflowDir: testdata(t, "workflows"), Cwd: t.TempDir(), Origin: "test",
		StopBeforePullRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	e.KillGrace, e.PollInterval = time.Second, 20*time.Millisecond
	st, err := e.Loop(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st, e
}

func assertStoppedBeforePullRequest(t *testing.T, st *runstate.State, wantSteps string) {
	t.Helper()
	if st.Status != runstate.StatusSucceeded || st.Reason != ReasonStoppedBeforePullRequest {
		t.Fatalf("status = %s (%s), want succeeded (%s)", st.Status, st.Reason, ReasonStoppedBeforePullRequest)
	}
	if got := strings.Join(steps(st), " "); got != wantSteps {
		t.Errorf("steps = %q, want %q", got, wantSteps)
	}
}

// 定義の最初のステップが pull-request でも、始めずに終える。
func TestStopBeforePullRequestAtTheEntryStep(t *testing.T) {
	st, _ := startStopping(t, "pr-ensure-base", map[string]any{"branch": "integration/c-1", "from": "main"})
	assertStoppedBeforePullRequest(t, st, "")
}

// 定義の並びで先に pull-request のステップがあっても、遷移で入ろうとしなければ止めず、定義の終わりまで回る。
func TestStopBeforePullRequestLetsARunThatNeverEntersOneFinish(t *testing.T) {
	st, _ := startStopping(t, "pr-stop", map[string]any{"json": `{"outcome":"ok","choice":"left"}`, "branch": "integration/c-1", "from": "main"})
	if st.Status != runstate.StatusSucceeded || st.Reason != "finished" {
		t.Fatalf("status = %s (%s), want succeeded (finished)", st.Status, st.Reason)
	}
	if got, want := strings.Join(steps(st), " "), "route:ok pick:left work:ok"; got != want {
		t.Errorf("steps = %q, want %q", got, want)
	}
}

// 指定は実行の記録に残るので、記録から開き直した（ゲートを解決して再開した）実行でも止まる。
func TestStopBeforePullRequestHoldsAfterReopen(t *testing.T) {
	st, e := startStopping(t, "pr-stop", map[string]any{"json": `{"outcome":"ok","choice":"right"}`, "branch": "integration/c-1", "from": "main"})
	if st.Status != runstate.StatusWaiting {
		t.Fatalf("status = %s (%s), want waiting", st.Status, st.Reason)
	}
	loaded, _, err := e.Run.Load()
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := Reopen(e.Run, loaded)
	if err != nil {
		t.Fatal(err)
	}
	st, err = reopened.Resolve(context.Background(), Resolution{Actor: "resume", Channel: "non-tty", Input: "go", HasInput: true})
	if err != nil {
		t.Fatal(err)
	}
	assertStoppedBeforePullRequest(t, st, "route:ok pick:right")
}
