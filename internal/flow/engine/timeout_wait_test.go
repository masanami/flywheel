package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// llm のステップの時間切れを待ちへ送ると、実行は失敗で終わらずに待ちで止まる。待ちから同じステップへ戻ると、
// 時間切れになった実行の会話を引き継ぎ（--resume）、続きの実行であることを指示文の先頭で伝える（#1901）。
func TestATimedOutLLMStepWaitsAndContinuesTheSameSession(t *testing.T) {
	f := newFake(t)
	if err := os.WriteFile(filepath.Join(f.dir, "responses", "1.sleep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.respond(2, 0, claudeResult("pass", 0.5))
	st, e := start(t, "llm-timeout-wait", nil)
	u := st.Unit(MainUnit)
	if st.Status != runstate.StatusWaiting || u.Gate == nil || u.Gate.Gate != "implement-stalled" {
		t.Fatalf("status = %s (%s) gate = %+v; want waiting at implement-stalled", st.Status, st.Reason, u.Gate)
	}
	st = mustResolve(t, e, Resolution{Input: "continue", HasInput: true})
	if st.Status != runstate.StatusSucceeded {
		t.Fatalf("status = %s (%s); want the continued step to finish the run", st.Status, st.Reason)
	}
	sid, _ := flag(f.argv(1), "--session-id")
	if sid == "" {
		t.Fatal("the first execution had no --session-id")
	}
	if got, _ := flag(f.argv(2), "--resume"); got != sid {
		t.Fatalf("--resume = %q, want the timed-out session %q", got, sid)
	}
	if _, fresh := flag(f.argv(2), "--session-id"); fresh {
		t.Fatal("the continued execution started a new session")
	}
	x := st.Unit(MainUnit).CurrentRound().Steps[0]
	prompt, err := os.ReadFile(filepath.Join(e.Run.Dir, x.PromptLog))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(prompt), "【続きの実行】") {
		t.Fatalf("the continued prompt does not start with the note:\n%.200s", prompt)
	}
	first, err := os.ReadFile(filepath.Join(e.Run.Dir, st.Unit(MainUnit).Rounds[0].Steps[0].PromptLog))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(first), "【続きの実行】") {
		t.Fatal("the first execution must not carry the note")
	}
}

// 回数の上限が尽きたら、実行を失敗で終える（待ちを繰り返さない）。
func TestContinuingATimedOutStepIsLimited(t *testing.T) {
	f := newFake(t)
	for _, n := range []string{"1.sleep", "2.sleep"} {
		if err := os.WriteFile(filepath.Join(f.dir, "responses", n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, e := start(t, "llm-timeout-wait", nil)
	st := mustResolve(t, e, Resolution{Input: "continue", HasInput: true})
	if u := st.Unit(MainUnit); st.Status != runstate.StatusWaiting || u.Gate == nil || u.Gate.Gate != "implement-stalled" {
		t.Fatalf("status = %s (%s); want waiting again after the second timeout", st.Status, st.Reason)
	}
	st = mustResolve(t, e, Resolution{Input: "continue", HasInput: true})
	if st.Status != runstate.StatusFailed || st.Reason != "implement_timeout" {
		t.Fatalf("status = %s (%s); want failed (implement_timeout) once the limit is used up", st.Status, st.Reason)
	}
	if f.calls() != 2 {
		t.Fatalf("claude was launched %d times, want 2", f.calls())
	}
}

// 時間切れでない戻り（差し戻しなど）や、起動していない実行の後は、会話を引き継がない。
func TestTimedOutSessionOnlyAfterATimeoutOfTheSameStep(t *testing.T) {
	round := func(trigger string, steps ...*runstate.StepExecution) *runstate.Round {
		return &runstate.Round{Trigger: runstate.Trigger{Kind: trigger}, Steps: steps}
	}
	timedOut := &runstate.StepExecution{Step: "implement", Outcome: "step_timeout", Reserved: true, PID: 1, SessionID: "s1"}
	for name, c := range map[string]struct {
		rounds []*runstate.Round
		step   string
		want   string
	}{
		"after its own timeout":      {[]*runstate.Round{round("start", timedOut), round("gate")}, "implement", "s1"},
		"another step":               {[]*runstate.Round{round("start", timedOut), round("gate")}, "respond", ""},
		"not the first in the round": {[]*runstate.Round{round("start", timedOut), round("gate", &runstate.StepExecution{Step: "x"})}, "implement", ""},
		"the previous step passed":   {[]*runstate.Round{round("start", &runstate.StepExecution{Step: "implement", Outcome: "pass", PID: 1, SessionID: "s1"}), round("gate")}, "implement", ""},
		"never launched":             {[]*runstate.Round{round("start", &runstate.StepExecution{Step: "implement", Outcome: "step_timeout", Reserved: true, SessionID: "s1"}), round("gate")}, "implement", ""},
		"the first round":            {[]*runstate.Round{round("start")}, "implement", ""},
	} {
		if got := timedOutSession(&runstate.Unit{Rounds: c.rounds}, c.step); got != c.want {
			t.Errorf("%s: timedOutSession = %q, want %q", name, got, c.want)
		}
	}
}
