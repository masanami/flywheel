package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/flow"
	"github.com/masanami/flywheel/internal/flow/engine"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
	"github.com/masanami/flywheel/internal/invoker"
)

func gateFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// 関門の直前までを recorder で代用し、関門の生成と記録は engine に任せる。
func gateEngine(t *testing.T, ws string, gate *workflow.Step) *engine.Engine {
	t.Helper()
	dir, err := filepath.Abs("../flow/engine/testdata")
	if err != nil {
		t.Fatal(err)
	}
	scripts := filepath.Join(dir, "scripts")
	name := "gate-ref"
	if gate == nil {
		name = "llm"
	}
	w, err := workflow.LoadAndValidate(filepath.Join(dir, "workflows", name+".yaml"), workflow.Options{ScriptsDir: scripts})
	if err != nil {
		t.Fatal(err)
	}
	if gate != nil {
		record := w.Step("record")
		record.OnFor("pass").Target = gate.ID
		w.Steps = []*workflow.Step{record, gate}
	}
	e, err := engine.Start(engine.StartParams{RunsDir: filepath.Join(ws, ".flywheel/flow/runs"), WF: w, Cwd: ws, ScriptsDir: scripts, WorkflowDir: w.Dir,
		Inputs: map[string]json.RawMessage{"log": json.RawMessage(`"log"`), "issue": json.RawMessage("1")}})
	if err != nil {
		t.Fatal(err)
	}
	e.ClaudeBin = filepath.Join(scripts, "fake-claude.sh")
	return e
}

// status の標準出力を接続ツールと同じ経路で復号し、記録値と保存結果を照合する。
func checkStoredGate(t *testing.T, ws string, run *runstate.Run, name, title string) {
	t.Helper()
	gateFile(t, filepath.Join(ws, ".claude-plugin/plugin.json"), `{"version":"5.3.0"}`)
	launcher := gateFile(t, filepath.Join(ws, "launcher"), "#!/bin/sh\ndirname \"$0\"\n")
	var stdout, stderr bytes.Buffer
	env := flow.Env{Workspace: ws, Stdout: &stdout, Stderr: &stderr, LookPath: func(string) (string, error) { return launcher, nil }}
	if code := flow.Status(env, run.ID); code != flow.ExitOK {
		t.Fatal(code, stderr.String())
	}
	st, _, err := run.Load()
	if err != nil {
		t.Fatal(err)
	}
	g := st.Unit(engine.MainUnit).Gate
	if g == nil || g.Gate != name {
		t.Fatalf("gate=%+v status=%s", g, stdout.String())
	}
	path := gateFile(t, filepath.Join(ws, "status.json"), stdout.String())
	a, h := storeGate(t, path)
	if !slices.Equal(a.Options, g.Inputs) || !strings.Contains(a.Text, g.RequestedAction) {
		t.Fatalf("gate=%+v action=%+v", g, a)
	}
	if name == "quality-failed" && (a.Text != "表示時間を決めてください [gate quality-failed, unit main; choices: a|b]" || !slices.Equal(a.Options, []string{"a", "b"})) {
		t.Fatalf("user gate action=%+v", a)
	}
	if title != "" {
		if string(g.QuestionTitle) != title || a.QuestionTitle != title {
			t.Fatalf("gate=%+v action=%+v want=%q", g, a, title)
		}
	} else {
		title = "委譲先の問いにどう答えるか"
	}
	if h.QuestionTitle == nil || *h.QuestionTitle != title {
		t.Fatalf("hold=%+v want title=%q", h, title)
	}
	body, options := a.Text, g.Inputs
	if name == workflow.BudgetGate {
		body = "止まったステップ: implement。このステップで使った額: 2.56 USD。ステップの上限: 2 USD"
		options = []string{"上限を 6 USD に上げて続ける", "やめる"}
	}
	var labels []string
	for _, o := range h.Options {
		labels = append(labels, o.Label)
	}
	if !strings.Contains(h.Question, body) || !slices.Equal(labels, options) {
		t.Fatalf("question=%q labels=%v want body=%q options=%v", h.Question, labels, body, options)
	}
}

// AC-72a318db、AC-433f26ae、AC-9d1ec532
func TestGateQuestionTitleGeneratedAndStored(t *testing.T) {
	t.Run("review-human", func(t *testing.T) {
		w, err := workflow.Load("../flow/assets/files/workflows/impl-codex.yaml")
		if err != nil {
			t.Fatal(err)
		}
		ws := t.TempDir()
		e := gateEngine(t, ws, w.Step("review-human"))
		if _, err := e.Loop(t.Context()); err != nil {
			t.Fatal(err)
		}
		checkStoredGate(t, ws, e.Run, "review-human", "レビューへの対応をどう進めるか")
	})
	t.Run("interrupted", func(t *testing.T) {
		ws := t.TempDir()
		e := gateEngine(t, ws, nil)
		if _, err := e.Run.Append(runstate.Event{Type: runstate.EvRunnerStarted, RunnerStarted: &runstate.RunnerStarted{PID: 99999999, Command: "test"}}); err != nil {
			t.Fatal(err)
		}
		checkStoredGate(t, ws, e.Run, workflow.InterruptedGate, "中断した処理を再実行するか")
	})
	t.Run("budget", func(t *testing.T) {
		ws := t.TempDir()
		t.Setenv("FAKE_CLAUDE_DIR", ws)
		gateFile(t, filepath.Join(ws, "responses/1"), `1
{"type":"result","subtype":"error_max_budget_usd","is_error":true,"session_id":"@SID@","total_cost_usd":2.56}
`)
		e := gateEngine(t, ws, nil)
		if _, err := e.Loop(t.Context()); err != nil {
			t.Fatal(err)
		}
		checkStoredGate(t, ws, e.Run, workflow.BudgetGate, "予算の上限を引き上げるか")
	})
}

// AC-9763779f、AC-cfd01918、AC-86f4130c、AC-d7540ea9
func TestGateQuestionTitleRestoredAndStored(t *testing.T) {
	const definition = `schema: harness.workflow/v1
id: user
steps:
  quality-failed:
    kind: gate
    type: input
    decider: any
    requested_action: 表示時間を決めてください
    inputs: [a, b]
    on: {a: done, b: done}
`
	for _, tc := range []struct{ name, raw, title string }{
		{"legacy GateOpened", "", ""},
		{"valid", `"独自検査を続けるか"`, "独自検査を続けるか"},
		{"blank", `"　 "`, ""},
		{"newline", `"表示を\n続けるか"`, ""},
		{"too long", `"` + strings.Repeat("あ", 61) + `"`, ""},
		{"same as body", `"　表示時間を決めてください　"`, ""},
		{"number", "123", ""},
		{"array", `["案"]`, ""},
	} {
		t.Run("definition/"+tc.name, func(t *testing.T) {
			src := definition
			if tc.raw != "" {
				src += "    question_title: " + tc.raw + "\n"
			}
			ws := t.TempDir()
			e := openUserGate(t, ws, src)
			checkStoredGate(t, ws, e.Run, "quality-failed", tc.title)
		})
		t.Run("record/"+tc.name, func(t *testing.T) {
			ws := t.TempDir()
			e := openUserGate(t, ws, definition)
			// タイトル欄のない旧記録と、型の異なる値も含めた記録を status に直接読ませる。
			path := filepath.Join(e.Run.Dir, runstate.EventsFile)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			const prefix = `"gate_opened":{`
			if bytes.Count(data, []byte(prefix)) != 1 || bytes.Contains(data, []byte(`"question_title"`)) {
				t.Fatalf("unexpected events: %s", data)
			}
			if tc.raw != "" {
				data = bytes.Replace(data, []byte(prefix), []byte(prefix+`"question_title":`+tc.raw+","), 1)
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			checkStoredGate(t, ws, e.Run, "quality-failed", tc.title)
		})
	}
}

func openUserGate(t *testing.T, ws, src string) *engine.Engine {
	t.Helper()
	w, err := workflow.Parse("user.yaml", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	e := gateEngine(t, ws, w.Step("quality-failed"))
	if _, err := e.Loop(t.Context()); err != nil {
		t.Fatal(err)
	}
	return e
}

// storeGate は関門の契約出力を start の応答として読み、一時ストアにできた保留を返す。
func storeGate(t *testing.T, path string) (*core.ContractRequestedAction, core.UnansweredHold) {
	t.Helper()
	ws := initializedWorkspace(t)
	coretest.InsertChallenge(t, ws, "関門")
	coretest.InsertApprovedPlan(t, ws, 1, "計画", `{"tasks":[{"key":"a","title":"実装","body":"作業","done_criteria":"完了","repo":"main-repo","operation":"impl"}]}`)
	cycle := coretest.InsertCycle(t, ws, "manual", 300_000_000, nowStamp())
	s, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	agent, err := core.LoadAgentDeclaration(ws)
	if err != nil {
		t.Fatal(err)
	}
	agent.Supervisor = false
	conn := &core.ConnectorsDeclaration{Version: 1, Connectors: []core.Connector{{
		ID: "tool", Form: core.ConnectorFormCLI, Operations: []core.ConnectorOperation{{ID: "impl", ChildMayDecide: true, Artifacts: "pr"}},
		Commands: &core.CLICommands{Start: []string{"cat", path}, Resume: []string{"tool", "resume", "{run_id}", "{answer}"}},
	}}}
	rep, err := s.StartContractDelegation(t.Context(), core.ContractStartInput{
		WorkDir: ws, ChallengeID: "C-1", ConnectorID: "tool", AgentDecl: agent, ConnDecl: conn, Client: invoker.NewLauncher(),
		CycleID: fmt.Sprintf("Y-%d", cycle), MaxBudgetUSD: 5,
	})
	if err != nil || rep == nil || !rep.Held || rep.RequestedAction == nil {
		t.Fatalf("report=%+v err=%v", rep, err)
	}
	holds, err := s.ListUnansweredHolds(t.Context())
	if err != nil || len(holds) != 1 {
		t.Fatalf("holds=%+v err=%v", holds, err)
	}
	return rep.RequestedAction, holds[0]
}
