package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/masanami/flywheel/next/internal/attempt"
)

// Demo は試験用の代役との接続。AI は呼ばず、この実行ファイル自身の __demo-ai を同じ仕組みで動かす。
type Demo struct{}

func (Demo) Name() string { return "demo" }

func (Demo) Available(cfg Config) error { return available("demo", cfg) }

func (Demo) Spec(req Request) (attempt.Spec, error) {
	exe, err := executable("demo", req.Config)
	if err != nil {
		return attempt.Spec{}, err
	}
	if _, err := writePrompt(req); err != nil {
		return attempt.Spec{}, err
	}
	task := filepath.Join(req.Dir, "task.json")
	if err := os.WriteFile(task, req.Task, 0o600); err != nil {
		return attempt.Spec{}, err
	}
	return attempt.Spec{AttemptID: req.AttemptID, Env: append(demoEnv(req.Env), "FLYWHEEL_DEMO_MODEL="+req.Model), StdinFile: task, TimeoutS: req.TimeoutS,
		Commands: []attempt.Command{{Label: "demo", Argv: []string{exe, "__demo-ai"}, Dir: req.WorkDir}}}, nil
}

func demoEnv(env []string) []string {
	env = append([]string{}, env...)
	if d := os.Getenv("FLYWHEEL_DEMO_DELAY_MS"); d != "" {
		env = append(env, "FLYWHEEL_DEMO_DELAY_MS="+d)
	}
	return env
}

func (Demo) Parse(req Request, res attempt.Result) Outcome {
	// 使用量は測っていないので、未計測のまま返す。
	out := Outcome{SessionID: req.SessionID, ModelActual: req.Model}
	if out.Error = statusError(res); out.Error != nil {
		return out
	}
	raw := json.RawMessage(readCapped(filepath.Join(req.Dir, stdoutFile)))
	if res.ExitCode != 0 {
		out.Error = classify(0, strings.TrimSpace(string(readCapped(filepath.Join(req.Dir, stderrFile)))), res.EndedAt)
		return out
	}
	if err := ValidateOutput(req.Schema, raw); err != nil {
		out.Error = &Failure{Kind: "schema", Message: clip("出力がスキーマに合いません: "+err.Error(), 2000)}
		return out
	}
	out.Output = raw
	return out
}

func (Demo) Limits(Config) (enforced, notEnforced []string) {
	return []string{"決まった題材（limit.py の境界値）だけを扱う"}, []string{"実際のモデルの能力や使用量は確かめられない"}
}
