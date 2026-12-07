package invoker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/masanami/flywheel/internal/adapters/codex"
	"github.com/masanami/flywheel/internal/core"
)

func (l *Launcher) invokeCodexJudgment(ctx context.Context, in core.JudgmentLaunchInput) (core.JudgmentLaunchOutput, error) {
	failed := func(err error) (core.JudgmentLaunchOutput, error) {
		return core.JudgmentLaunchOutput{Result: core.RunResultLaunchFailed, ErrorSummary: err.Error()}, nil
	}
	bin, err := l.look("codex")
	if err != nil {
		return failed(err)
	}
	if err := os.MkdirAll(in.RunDir, 0755); err != nil {
		return failed(err)
	}
	prompt, err := buildCodexJudgmentStdin(in)
	if err != nil {
		return failed(err)
	}
	if err := os.WriteFile(filepath.Join(in.RunDir, "stdin.txt"), prompt, 0600); err != nil {
		return failed(err)
	}
	prices, err := codex.LoadPrices(in.Workspace)
	if err != nil {
		return failed(err)
	}
	workDir := in.WorkDir
	if workDir == "" {
		workDir = in.Workspace
	}
	log, err := os.Create(filepath.Join(in.RunDir, "stdout.jsonl"))
	if err != nil {
		return failed(err)
	}
	defer func() { _ = log.Close() }()
	stderr, err := os.Create(filepath.Join(in.RunDir, "stderr.txt"))
	if err != nil {
		return failed(err)
	}
	defer func() { _ = stderr.Close() }()
	c, err := codex.Start(bin, workDir, withoutDelegatedMarker(os.Environ()), stderr)
	if err != nil {
		return failed(err)
	}
	defer c.Close()
	timeout := in.TimeoutSec
	if timeout <= 0 {
		timeout = defaultInvokeTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	var previous *codex.Usage
	var resume string
	if in.IsResume {
		resume = in.SessionID
		var old codex.RunResult
		if json.Unmarshal([]byte(in.PreviousProviderUsage), &old) == nil {
			previous = old.UsageBaseline()
		}
	}
	enc := json.NewEncoder(log)
	result, runErr := c.Run(runCtx, codex.RunOptions{
		ThreadParams: codex.ReadOnlyThreadParams(workDir),
		ResumeID:     resume, Prompt: string(prompt), Schema: json.RawMessage(relaxAdvisorySchema(codexJudgmentSchema(in))), Prices: prices, BudgetUSD: in.MaxBudgetUSD, PreviousUsage: previous,
		OnThread: func(t codex.ThreadResponse) error {
			if in.OnProviderSession != nil {
				return in.OnProviderSession(t.Thread.ID)
			}
			return nil
		},
		OnEvent: func(m codex.Message) error {
			if codex.TelemetryEvent(m) {
				return enc.Encode(m)
			}
			// 道具の呼び出しは、種類と結果だけを残す（引数と結果にはワークスペースの内容が入りうる）。
			if t, ok := codex.ToolTelemetry(m); ok {
				return enc.Encode(t)
			}
			return nil
		},
	})
	out := core.JudgmentLaunchOutput{SessionIDReturned: result.Thread.Thread.ID}
	if t := result.Tools; t != nil {
		out.ToolCalls = &core.JudgmentToolCalls{Commands: t.Commands, Other: t.Other, Failed: t.Failed, Declined: t.Declined}
	}
	out.EstimatedCostUSD = result.FinalEstimateUSD()
	// Keep token counts and applied unit price, without repeating response text.
	meta := result.Metadata()
	if raw, err := json.Marshal(meta); err == nil {
		out.ProviderUsage = string(raw)
		_ = os.WriteFile(filepath.Join(in.RunDir, "provider-usage.json"), raw, 0600)
	}
	switch {
	case result.BudgetExceeded:
		out.Result = core.RunResultBudgetExhausted
		out.ErrorSummary = "Codex reached estimated budget"
	case errors.Is(runErr, context.DeadlineExceeded):
		out.Result = core.RunResultTimedOut
		out.ErrorSummary = runErr.Error()
	case errors.Is(runErr, context.Canceled):
		out.Result = core.RunResultInterrupted
		out.ErrorSummary = runErr.Error()
	case errors.Is(runErr, codex.ErrInvalidOutput):
		out.Result = core.RunResultInvalidOutput
		out.ErrorSummary = runErr.Error()
	case runErr != nil:
		out.Result = core.RunResultErrored
		out.ErrorSummary = runErr.Error()
		if result.Turn.Error != nil {
			switch string(result.Turn.Error.CodexErrorInfo) {
			case `"usageLimitExceeded"`, `"rateLimitExceeded"`:
				out.RateLimited = true
			case `"sessionBudgetExceeded"`:
				out.Result = core.RunResultBudgetExhausted
			}
		}
	case !json.Valid([]byte(result.Text)):
		out.Result = core.RunResultInvalidOutput
		out.ErrorSummary = "Codex final response is not valid JSON"
	default:
		out.Result = core.RunResultSucceeded
		out.StructuredOutput = []byte(result.Text)
	}
	if err := os.WriteFile(filepath.Join(in.RunDir, "stdout.json"), []byte(result.Text), 0600); err != nil {
		out.ErrorSummary += fmt.Sprintf("; cannot save final response: %v", err)
	}
	return out, nil
}

// codexJudgmentSchema は Codex と Claude へ渡す出力の型（Claude の経路でも上限つきの型だと出し直しになりうるため）。Codex の経路は返った出力を型の全体で検査するので、core が緩めた型を渡していればそれを使う。
func codexJudgmentSchema(in core.JudgmentLaunchInput) json.RawMessage {
	if len(in.LenientOutputSchema) > 0 {
		return in.LenientOutputSchema
	}
	return in.OutputSchema
}
