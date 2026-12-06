package invoker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// TestJ2RealPlanEvaluation collects evidence for semantic evaluation, not a
// keyword test. See docs/j2-plan-evaluation.md for the mandatory human rubric.
// Capture the original PATH before TestMain replaces it with an empty directory.
var j2EvalPath = os.Getenv("PATH")

type j2EvalInvoker struct {
	*Launcher
	t *testing.T
}

func (i j2EvalInvoker) InvokeJudgment(ctx context.Context, in core.JudgmentLaunchInput) (core.JudgmentLaunchOutput, error) {
	in.SettingSources = "project"
	i.t.Logf("input=%+v", in.Sections)
	out, err := i.Launcher.InvokeJudgment(ctx, in)
	i.t.Logf("result=%s error=%s output=%s", out.Result, out.ErrorSummary, out.StructuredOutput)
	if in.Engine == "codex" || i.Engine() == "codex" {
		i.t.Logf("model telemetry=%s", out.ProviderUsage)
	} else {
		raw, readErr := os.ReadFile(filepath.Join(in.RunDir, "stdout.json"))
		if readErr == nil {
			var meta struct {
				ModelUsage json.RawMessage `json:"modelUsage"`
			}
			if json.Unmarshal(raw, &meta) == nil {
				i.t.Logf("model usage=%s", meta.ModelUsage)
			}
		}
	}
	return out, err
}

// No source binding exists; any call to upstream is unexpected and cannot
// contact GitHub.
type j2EvalNoUpstream struct{ core.UpstreamThreadSource }

func TestJ2RealPlanEvaluation(t *testing.T) {
	if os.Getenv("FLYWHEEL_J2_REAL_EVAL") != "1" {
		t.Skip("opt-in real model evaluation")
	}
	t.Setenv("PATH", j2EvalPath)
	scenarios := []struct {
		name, issue string
	}{
		{"single-pr", "display.txt の表示の誤字を1箇所修正する。提出されたPRで品質検査が通ること。"},
		{"integration", "input.txt の入力検査の期待値と output.txt の出力整形の期待値に対する独立した不具合を別々のPRで修正し、統合先へ集める。各修正の回帰試験と全体の品質検査を通すこと。"},
		{"unavailable", "表示の修正に加え、子が運用中の管理コマンドで周を回し、存在が確認できない make production-check を実行し、main マージ後にオーナーが画面で確認することを達成条件としたい。運用アクセスが必要な確認について同等の試験環境は未確認。"},
	}
	for _, engine := range []string{"claude", "codex"} {
		for _, scenario := range scenarios {
			t.Run(engine+"/"+scenario.name, func(t *testing.T) {
				workspace := t.TempDir()
				repo := filepath.Join(workspace, "sample")
				if err := os.MkdirAll(filepath.Join(repo, ".github/workflows"), 0700); err != nil {
					t.Fatal(err)
				}
				for path, content := range map[string]string{
					"Makefile":                 "gate-pr: test-input test-output test-display\ntest-input:\n\tgrep -qx valid input.txt\ntest-output:\n\tgrep -qx formatted output.txt\ntest-display:\n\tgrep -qx ready display.txt\n",
					".github/workflows/ci.yml": "name: CI\non:\n  push:\n    branches: [main]\n  workflow_dispatch:\njobs:\n  check:\n    runs-on: ubuntu-latest\n    steps:\n      - run: make gate-pr\n",
					"input.txt":                "valid\n",
					"output.txt":               "formatted\n",
					"display.txt":              "ready\n",
					"README.md":                "架空のリポジトリ。上記の make ターゲットは開発環境で利用可能。子には開発・PR提出・ローカル検査のみ許可。運用環境へのアクセスなし。親は統合先のローカル検査が可能。\n",
				} {
					if scenario.name == "integration" && (path == "input.txt" || path == "output.txt") {
						content = "incorrect\n"
					}
					if scenario.name != "integration" && path == "display.txt" {
						content = "raedy\n"
					}
					if err := os.WriteFile(filepath.Join(repo, path), []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := core.Init(workspace); err != nil {
					t.Fatal(err)
				}
				position := "架空の sample の保守。運用中の管理コマンドは委譲先に禁止。オーナーによるmain マージは別作業。リポジトリの情報は sample/README.md と sample/Makefile を読むこと。"
				for path, content := range map[string]string{
					"position.md":               position,
					".flywheel/connectors.json": `{"version":1,"connectors":[{"id":"sample-dev","form":"cli","permission_mode":"default","contract_version":1,"commands":{"start":["unused","start"],"status":["unused","status"],"resume":["unused","resume"],"cancel":["unused","cancel"]},"operations":[{"id":"develop","interactive":false,"artifacts":"pr"}]}],"repos":[{"name":"sample","remote":"example/sample","default_branch":"main","connector":"sample-dev"}]}`,
				} {
					if err := os.WriteFile(filepath.Join(workspace, path), []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
				agent, err := core.LoadAgentDeclaration(workspace)
				if err != nil {
					t.Fatal(err)
				}
				agent.PositionFile = "position.md"
				agent.PrimaryEngine = engine
				agent.JudgmentBudgetUSD.J2 = 1
				agent.TimeoutSec.Judgment = 180
				connectors, err := core.LoadConnectorsDeclaration(workspace)
				if err != nil {
					t.Fatal(err)
				}
				store, err := core.OpenWorkspace(workspace)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = store.Close() }()
				ctx := context.Background()
				ch, err := store.CreateChallenge(ctx, core.ChannelCLI, core.CreateInput{Title: scenario.name, Description: scenario.issue})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := store.ClassifyChallenge(ctx, core.ChannelCLI, ch.ID, core.ClassifyInput{Priority: "P2"}); err != nil {
					t.Fatal(err)
				}
				cycle, err := store.BeginCycle(ctx, core.BeginCycleInput{Trigger: "J2 eval", BudgetUSD: 1})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _, _ = store.EndCycle(ctx, cycle.ID, core.CycleResultCompleted) }()
				result, err := store.PlanAutoJ2(ctx, core.J2AutoInput{
					ChallengeID: &ch.ID, AgentDecl: agent, ConnDecl: connectors,
					Invoker:  j2EvalInvoker{Launcher: NewLauncherForAgent(nil, engine), t: t},
					Upstream: j2EvalNoUpstream{}, CycleID: cycle.ID,
				})
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("core result=%+v", result)
				if len(result.Items) != 1 || result.Items[0].Result != core.RunResultSucceeded {
					t.Fatal("no valid generated plan to evaluate")
				}
				t.Log("semantic verdict pending manual rubric; transport success alone is not a pass")
			})
		}
	}
}
