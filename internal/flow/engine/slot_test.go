package engine

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// slotWaitLimit は、試験が合図（印のファイル・記録のイベント）を待つ上限。待つ相手が止まらないときの打ち切りだけが目的で、
// 通常は合図が来た時点で返る（混んだ機械でも落ちないよう長くしてある）。
const slotWaitLimit = 3 * time.Minute

// slotRun は枠の試験の 1 本の実行。
type slotRun struct {
	e       *Engine
	started string
	release string
	done    chan *runstate.State
}

// slotRepo は、枠の宣言を置いた作業ディレクトリを作る（decl が空なら宣言を置かない）。
func slotRepo(t *testing.T, decl string) string {
	t.Helper()
	dir := t.TempDir()
	if decl != "" {
		if err := os.MkdirAll(filepath.Join(dir, ".claude-harness"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".claude-harness", "slots.json"), []byte(decl), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// startSlotRun は、枠の試験の定義 name を cwd で始め、Loop を背後で回す。
func startSlotRun(t *testing.T, name, cwd string) *slotRun {
	t.Helper()
	scripts := testdata(t, "scripts")
	wf, err := workflow.LoadAndValidate(testdata(t, "workflows", name+".yaml"), workflow.Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	r := &slotRun{started: filepath.Join(tmp, "started"), release: filepath.Join(tmp, "release"), done: make(chan *runstate.State, 1)}
	in := map[string]json.RawMessage{}
	for k, v := range map[string]string{"started": r.started, "release": r.release} {
		b, _ := json.Marshal(v)
		in[k] = b
	}
	e, err := Start(StartParams{RunsDir: t.TempDir(), WF: wf, Inputs: in, ScriptsDir: scripts, WorkflowDir: testdata(t, "workflows"), Cwd: cwd, Origin: "test"})
	if err != nil {
		t.Fatal(err)
	}
	e.KillGrace, e.PollInterval, e.SlotPollInterval = time.Second, 20*time.Millisecond, 20*time.Millisecond
	r.e = e
	go func() {
		st, err := e.Loop(context.Background())
		if err != nil {
			t.Error(err)
		}
		r.done <- st
	}()
	// 試験が途中で落ちても、子のスクリプトを残さない。
	t.Cleanup(func() { _ = os.WriteFile(r.release, nil, 0o644) })
	return r
}

func (r *slotRun) finish(t *testing.T) *runstate.State {
	t.Helper()
	if err := os.WriteFile(r.release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return r.wait(t)
}

func (r *slotRun) wait(t *testing.T) *runstate.State {
	t.Helper()
	select {
	case st := <-r.done:
		return st
	case <-time.After(slotWaitLimit):
		t.Fatal("the run did not end")
		return nil
	}
}

// eventTypes は、実行の記録のイベントの種類を、書かれた順に返す。
func eventTypes(t *testing.T, e *Engine) []string {
	t.Helper()
	evs, _, err := runstate.ReadEvents(filepath.Join(e.Run.Dir, runstate.EventsFile))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, ev := range evs {
		out = append(out, ev.Type)
	}
	return out
}

// waitEvent は、実行の記録に種類 typ のイベントが現れるまで待つ。
func waitEvent(t *testing.T, e *Engine, typ string) {
	t.Helper()
	deadline := time.Now().Add(slotWaitLimit)
	for time.Now().Before(deadline) {
		for _, got := range eventTypes(t, e) {
			if got == typ {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("event %s did not appear", typ)
}

func slotExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func slotIndexOf(xs []string, x string) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

// 同じ枠のステップは、宣言された本数（1 本）までしか同時に動かない。2 本目は 1 本目が終わるまで始まらず、待ちは記録と状態に出て、
// 明けてからステップを始める（待ちの後に step_started が来るので、待ちはステップの timeout に数えられない）。
// 枠は、定義の slot でも、宣言の commands（run の名前）でも付く。
func TestSlotSecondStepWaitsUntilTheFirstEnds(t *testing.T) {
	for _, tc := range []struct{ name, flow, decl string }{
		{"slot in the definition", "slot", `{"slots": {"heavy": 1}}`},
		{"slot by the command name", "slot-by-command", `{"slots": {"checks": 1}, "commands": {"gated": "checks"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(SlotsDirEnv, t.TempDir())
			repo := slotRepo(t, tc.decl)
			a := startSlotRun(t, tc.flow, repo)
			waitFile(t, a.started)
			b := startSlotRun(t, tc.flow, repo)
			waitEvent(t, b.e, runstate.EvSlotWaiting)
			if slotExists(b.started) {
				t.Fatal("the second step started while the first one held the slot")
			}
			st, _, err := b.e.Run.Load()
			if err != nil {
				t.Fatal(err)
			}
			if w := st.Unit(MainUnit).SlotWait; w == nil || w.Step != "work" || w.Limit != 1 || w.Slot == "" {
				t.Fatalf("slot wait in the state = %+v", w)
			}
			if got := eventTypes(t, a.e); slotIndexOf(got, runstate.EvSlotWaiting) >= 0 {
				t.Fatalf("the first run recorded a wait although the slot was free: %v", got)
			}
			if st := a.finish(t); st.Status != runstate.StatusSucceeded {
				t.Fatalf("first run = %s (%s)", st.Status, st.Reason)
			}
			waitFile(t, b.started)
			st = b.finish(t)
			if st.Status != runstate.StatusSucceeded {
				t.Fatalf("second run = %s (%s)", st.Status, st.Reason)
			}
			if st.Unit(MainUnit).SlotWait != nil {
				t.Fatalf("slot wait remains in the state: %+v", st.Unit(MainUnit).SlotWait)
			}
			got := eventTypes(t, b.e)
			w, q, s := slotIndexOf(got, runstate.EvSlotWaiting), slotIndexOf(got, runstate.EvSlotAcquired), slotIndexOf(got, runstate.EvStepStarted)
			if w < 0 || w >= q || q >= s {
				t.Fatalf("events = %v, want slot_waiting, slot_acquired, step_started in this order", got)
			}
		})
	}
}

// 待っている間の取り消しは効き、列から抜ける（後ろの実行を止めない）。ステップは 1 度も始まらない。
func TestSlotCancelWhileWaitingLeavesTheQueue(t *testing.T) {
	root := t.TempDir()
	t.Setenv(SlotsDirEnv, root)
	repo := slotRepo(t, `{"slots": {"heavy": 1}}`)
	a := startSlotRun(t, "slot", repo)
	waitFile(t, a.started)
	b := startSlotRun(t, "slot", repo)
	waitEvent(t, b.e, runstate.EvSlotWaiting)
	if err := os.WriteFile(filepath.Join(b.e.Run.Dir, runstate.CancelFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	st := b.wait(t)
	if st.Status != runstate.StatusCancelled {
		t.Fatalf("status = %s (%s)", st.Status, st.Reason)
	}
	if slotExists(b.started) || slotIndexOf(eventTypes(t, b.e), runstate.EvStepStarted) >= 0 {
		t.Fatal("the cancelled run started its step")
	}
	var state slotState
	data, err := os.ReadFile(filepath.Join(root, "heavy", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Queue) != 0 || len(state.Holders) != 1 {
		t.Fatalf("slot state after the cancel = %s", data)
	}
	if st := a.finish(t); st.Status != runstate.StatusSucceeded {
		t.Fatalf("first run = %s (%s)", st.Status, st.Reason)
	}
}

// 枠の持ち主と、列の前に居た者のプロセスが居なくなっていたら、枠は埋まったままにならない（落ちた・取り消された・再起動した後）。
func TestSlotHeldByADeadProcessIsFreed(t *testing.T) {
	root := t.TempDir()
	t.Setenv(SlotsDirEnv, root)
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	dead := slotEntry{Token: "dead", PID: gone.Process.Pid, Since: "2026-01-01T00:00:00Z"}
	data, _ := json.Marshal(slotState{Holders: []slotEntry{dead}, Queue: []slotEntry{{Token: "dead-waiter", PID: gone.Process.Pid, Since: "2026-01-01T00:00:00Z"}}})
	if err := os.MkdirAll(filepath.Join(root, "heavy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "heavy", "state.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	a := startSlotRun(t, "slot", slotRepo(t, `{"slots": {"heavy": 1}}`))
	waitFile(t, a.started)
	if st := a.finish(t); st.Status != runstate.StatusSucceeded {
		t.Fatalf("run = %s (%s)", st.Status, st.Reason)
	}
	if got := eventTypes(t, a.e); slotIndexOf(got, runstate.EvSlotWaiting) >= 0 {
		t.Fatalf("the run waited for a slot held by a dead process: %v", got)
	}
}

// 宣言が無い・枠の本数が無い・宣言が読めないときは、制限しない（今までどおり。枠の置き場にも触れない）。
func TestSlotWithoutADeclaredLimitDoesNotLimit(t *testing.T) {
	for _, tc := range []struct{ name, decl string }{
		{"no declaration", ""},
		{"no limit for the slot", `{"slots": {"other": 1}}`},
		{"zero", `{"slots": {"heavy": 0}}`},
		{"broken declaration", `{"slots": `},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "slots")
			t.Setenv(SlotsDirEnv, root)
			repo := slotRepo(t, tc.decl)
			a := startSlotRun(t, "slot", repo)
			b := startSlotRun(t, "slot", repo)
			waitFile(t, a.started)
			waitFile(t, b.started)
			for _, r := range []*slotRun{a, b} {
				if st := r.finish(t); st.Status != runstate.StatusSucceeded {
					t.Fatalf("run = %s (%s)", st.Status, st.Reason)
				}
			}
			if slotExists(root) {
				t.Fatal("the slots directory was created although nothing is limited")
			}
		})
	}
}

// 本数が 2 の枠は、2 本まで同時に動き、3 本目が待つ。
func TestSlotLimitOfTwoRunsTwoAtATime(t *testing.T) {
	t.Setenv(SlotsDirEnv, t.TempDir())
	repo := slotRepo(t, `{"slots": {"heavy": 2}}`)
	a := startSlotRun(t, "slot", repo)
	b := startSlotRun(t, "slot", repo)
	waitFile(t, a.started)
	waitFile(t, b.started)
	c := startSlotRun(t, "slot", repo)
	waitEvent(t, c.e, runstate.EvSlotWaiting)
	if slotExists(c.started) {
		t.Fatal("the third step started while two held the slot")
	}
	a.finish(t)
	waitFile(t, c.started)
	b.finish(t)
	if st := c.finish(t); st.Status != runstate.StatusSucceeded {
		t.Fatalf("third run = %s (%s)", st.Status, st.Reason)
	}
}
