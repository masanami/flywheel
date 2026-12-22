package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/invoker"
)

// 上げるフローが失敗で終わったときの契約の出力（internal/flow/testdata/failed_contract/*.json。フローが実際に出した JSON を
// internal/flow/reflect_failure_golden_test.go が固定したもの）を、invoker の実際の Launcher（Status）で読み、実ストアの
// core.PollContractRuns に通して、ContractRunReport.Failure に失敗の識別と理由が届くことを確かめる。
// flow は core・invoker を import できないので、3 つをつなぐ試験はここに置く。

const failedContractDir = "../flow/testdata/failed_contract"

const failureChainConnectors = `{
  "version": 1,
  "human_question_kinds": [],
  "connectors": [
    {"id": "tool", "form": "cli", "permission_mode": "default",
     "commands": {
       "start": ["tool", "start", "--challenge", "{challenge_id}"],
       "status": ["tool", "status", "{run_id}"],
       "resume": ["tool", "resume", "{run_id}", "--answer", "{answer}"],
       "cancel": ["tool", "cancel", "{run_id}"]
     },
     "contract_version": 1,
     "operations": [{"id": "impl", "interactive": false, "child_may_decide": true, "artifacts": "pr"}]}
  ],
  "repos": [
    {"name": "main-repo", "remote": "o/r", "default_branch": "main", "connector": "tool", "slots": {"provider": "clone", "paths": ["slot1"]}}
  ]
}`

const failureChainAIReason = "版の衝突はどちらを採るか仕様で決める必要がある"

// failureChainCase は、golden のファイル名（ケース名の「/」を「_」にしたもの）・失敗の識別・理由が届くべきか・出力の末尾に含む語。
type failureChainCase struct {
	file, reason string
	wantSummary  bool
	wantTail     string
}

var failureChainCases = []failureChainCase{
	{"promotion_gate_red_abort.json", "promotion_gate_red", false, "promotion-red-output"},
	{"promotion_gate_red_fix-failure.json", "promotion_gate_red", true, "promotion-red-output"},
	{"promotion_gate_rerun_exhausted.json", "promotion_gate_rerun_exhausted", false, "promotion-red-output"},
	{"linux_ci_red.json", "linux_ci_red", false, "width 80 != 79"},
	{"linux_ci_rerun_exhausted.json", "linux_ci_rerun_exhausted", false, "width 80 != 79"},
	{"sync_conflict.json", "sync_conflict", true, ""},
}

// delegatingStatusClient は、Status だけを実際の Launcher に渡す ContractClient（他のメソッドは PollContractRuns の状態の読みでは使われない）。
// 宣言のコマンドの代わりに、`cat <ファイル>` を実際の Launcher に起動させる（シェルを介さない argv）。
type delegatingStatusClient struct {
	core.ContractClient
	launcher *invoker.Launcher
	file     string
	got      *core.ContractLaunchOutput
}

func (c *delegatingStatusClient) Status(ctx context.Context, in core.ContractLaunchInput) (core.ContractLaunchOutput, error) {
	in.Command = []string{"cat", c.file}
	out, err := c.launcher.Status(ctx, in)
	c.got = &out
	return out, err
}

func absGolden(t *testing.T, name string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join(failedContractDir, name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("golden %s: %v", name, err)
	}
	return p
}

// pollFailedRun は file を commands.status の出力として、実ストアの終わっていない契約の run を 1 回読み、報告を返す。
func pollFailedRun(t *testing.T, file string) (core.ContractRunReport, core.ContractLaunchOutput) {
	t.Helper()
	// 記録する契約の実行の ID は、出力の run_id と一致させる（一致しない出力を core は読まない）。
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var head struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(data, &head); err != nil || head.RunID == "" {
		t.Fatalf("run_id of %s: %q, %v", file, head.RunID, err)
	}
	ws := initializedWorkspace(t)
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "connectors.json"), []byte(failureChainConnectors), 0o644); err != nil {
		t.Fatal(err)
	}
	id := createForCase(t, ws)
	cid := challengeIDToInternalID(t, id)
	coretest.SetChallengeStatus(t, ws, cid, "in_progress")
	coretest.InsertContractRun(t, ws, cid, "tool", head.RunID, "running")

	conn, err := core.LoadConnectorsDeclaration(ws)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := core.LoadAgentDeclaration(ws)
	if err != nil {
		t.Fatal(err)
	}
	s, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cycle, err := s.BeginCycle(context.Background(), core.BeginCycleInput{Trigger: "run", BudgetUSD: 300})
	if err != nil {
		t.Fatal(err)
	}
	client := &delegatingStatusClient{launcher: invoker.NewLauncher(), file: file}
	reps, err := s.PollContractRuns(context.Background(), core.ContractPollInput{AgentDecl: agent, ConnDecl: conn, Client: client, CycleID: cycle.ID})
	if err != nil {
		t.Fatalf("PollContractRuns: %v", err)
	}
	if len(reps) != 1 || client.got == nil {
		t.Fatalf("reports = %+v, status calls recorded = %v", reps, client.got != nil)
	}
	return reps[0], *client.got
}

func TestReflectFailureChain_RealOutputReachesTheCoreReport(t *testing.T) {
	for _, c := range failureChainCases {
		t.Run(strings.TrimSuffix(c.file, ".json"), func(t *testing.T) {
			rep, out := pollFailedRun(t, absGolden(t, c.file))
			// (i) invoker の実際の読み取り。
			if out.Result != core.RunResultSucceeded || out.Status == nil || out.Status.State != core.ContractStateFailed {
				t.Fatalf("launcher output = %+v", out)
			}
			if f := out.Status.Failure; f == nil || f.Reason != c.reason {
				t.Fatalf("launcher read failure = %+v, want reason %s", f, c.reason)
			}
			// (ii) core の記録（ContractRunReport）。
			if rep.State != core.ContractStateFailed {
				t.Fatalf("report state = %s, want failed", rep.State)
			}
			f := rep.Failure
			if f == nil || f.Reason != c.reason {
				t.Fatalf("report failure = %+v, want reason %s", f, c.reason)
			}
			if !reflect.DeepEqual(f, out.Status.Failure) {
				t.Errorf("report failure %+v differs from the launcher's %+v", f, out.Status.Failure)
			}
			if c.wantSummary != (f.StepSummary == failureChainAIReason) {
				t.Errorf("step_summary = %q, want the AI's reason: %v", f.StepSummary, c.wantSummary)
			}
			if c.wantTail != "" && !strings.Contains(f.OutputTail, c.wantTail) {
				t.Errorf("output_tail = %q, want it to contain %q", f.OutputTail, c.wantTail)
			}
			if c.wantTail == "" && f.OutputTail != "" {
				t.Errorf("output_tail = %q, want empty", f.OutputTail)
			}
		})
	}
}

// failure 欄の無い古い形の出力（golden から failure を取り除いたもの）も同じ道で読め、Failure は nil のまま。
func TestReflectFailureChain_OutputWithoutTheFailureFieldIsReadTheSame(t *testing.T) {
	for _, c := range failureChainCases {
		t.Run(strings.TrimSuffix(c.file, ".json"), func(t *testing.T) {
			raw, err := os.ReadFile(absGolden(t, c.file))
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]json.RawMessage
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			if _, ok := doc["failure"]; !ok {
				t.Fatalf("golden %s has no failure field", c.file)
			}
			delete(doc, "failure")
			old, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "old.json")
			if err := os.WriteFile(path, old, 0o644); err != nil {
				t.Fatal(err)
			}
			rep, out := pollFailedRun(t, path)
			if out.Result != core.RunResultSucceeded || out.Status == nil || out.Status.Failure != nil {
				t.Fatalf("launcher output = %+v", out)
			}
			if rep.State != core.ContractStateFailed || rep.Failure != nil {
				t.Fatalf("report = state %s, failure %+v; want failed with no failure", rep.State, rep.Failure)
			}
		})
	}
}
