package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/masanami/flywheel/internal/adapters/codex"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

func (e *Engine) executeCodex(ctx context.Context, st *runstate.State, u *runstate.Unit, step *workflow.Step, attempt int) result {
	started := &runstate.StepStarted{Unit: u.Key, Step: step.ID, Attempt: attempt, Engine: "codex"}
	record := func() error {
		_, err := e.Run.Append(runstate.Event{Type: runstate.EvStepStarted, StepStarted: started})
		return err
	}
	notStarted := func(outcome, msg string) result {
		if err := record(); err != nil {
			return result{err: err}
		}
		return result{outcome: outcome, reserved: true, errText: msg}
	}
	if step.Model != "" {
		started.Model = e.Models[step.Model]
		if started.Model == "" {
			return notStarted("step_error", "no resolved model")
		}
	}
	if step.Effort != "" {
		started.Effort = e.Efforts[step.Effort]
		if started.Effort == "" {
			return notStarted("step_error", "no resolved effort")
		}
	}
	if u.Budget == nil {
		return notStarted("step_error", "no unit budget")
	}
	g, floor, ok := grant(step, u.Budget)
	if !ok {
		r := notStarted(outcomeBudgetExhausted, fmt.Sprintf("remaining estimated budget is below %g USD", floor))
		if r.err == nil && e.waitsOnBudget(step) {
			r.budgetStop = &runstate.BudgetStop{Step: step.ID, LimitUSD: step.BudgetUSD, SuggestedUSD: suggestedLimit(step.BudgetUSD, 0, false), RunSpentUSD: u.Budget.SpentUSD, RunLimitUSD: u.Budget.LimitUSD}
		}
		return r
	}
	if sid := stoppedSession(u, step.ID); sid != "" {
		started.SessionID, started.Resume = sid, true
	} else if step.Session == "continue" {
		sid := u.LastSession(step.SessionFrom)
		if sid == "" {
			return notStarted("step_error", "no Codex session to continue")
		}
		started.SessionID, started.Resume = sid, true
	}
	schema, err := codexSchemaArg(step.OutputSchema.Path)
	if err != nil {
		return notStarted("step_error", err.Error())
	}
	prompt, err := e.prompt(st, u, step, attempt, g)
	if err != nil {
		return notStarted("step_error", err.Error())
	}
	prompt = append(prompt, fenceNotice(mayMergePR(st, step))...)
	if _, err := addDirValues(st, u, step); err != nil {
		return notStarted("step_error", err.Error())
	}
	// Spec drafting differs from development: the model must not write to the
	// shared drafts directory. The runtime applies only validated draft text.
	isSpecDraft := st.NameOrLineage(isSpecDraftCodex)
	var draft *draftSnapshot
	if isSpecDraft {
		draft, err = snapshotDraft(e.dirFor(u), st.Inputs["draft_file"])
		if err != nil {
			return notStarted("step_error", err.Error())
		}
		defer draft.close()
		if err := draft.snapshotBase(st.Inputs["repo_dir"], st.Inputs["base_path"]); err != nil {
			return notStarted("step_error", err.Error())
		}
		version := draft.version()
		if u.SpecDraftVersion != nil {
			if version != *u.SpecDraftVersion {
				return notStarted("step_error", "specification or draft changed between Codex steps; refusing stale review")
			}
		} else if step.ID != "write" || attempt != 1 {
			return notStarted("step_error", "spec draft version is missing; start a fresh draft run")
		}
		// Record even before starting the provider, to survive interruption.
		started.SpecDraftVersion = &version
		if step.ID != "write" && draft.info == nil {
			return notStarted("step_error", "draft_file is missing")
		}
	}
	prices, err := codex.LoadPrices(e.Workspace)
	if err != nil {
		return notStarted("step_error", err.Error())
	}
	base := fmt.Sprintf("%s.%d", step.ID, attempt)
	started.PromptLog = filepath.Join(runstate.LogsDir, base+".prompt.md")
	started.StdoutLog = filepath.Join(runstate.LogsDir, base+".stdout")
	started.StderrLog = filepath.Join(runstate.LogsDir, base+".stderr")
	if err := os.WriteFile(filepath.Join(e.Run.Dir, started.PromptLog), prompt, 0600); err != nil {
		return result{err: err}
	}
	stdout, err := os.Create(filepath.Join(e.Run.Dir, started.StdoutLog))
	if err != nil {
		return result{err: err}
	}
	defer func() { _ = stdout.Close() }()
	stderr, err := os.Create(filepath.Join(e.Run.Dir, started.StderrLog))
	if err != nil {
		return result{err: err}
	}
	defer func() { _ = stderr.Close() }()
	bin := e.CodexBin
	if bin == "" {
		bin = "codex"
	}
	started.Argv = []string{bin, "app-server", "--listen", "stdio://"}
	started.BudgetGrantedUSD = &g
	dir := e.dirFor(u)
	trusted, err := e.probeCodexFence(ctx, bin, dir, u, st, step, stderr)
	if err != nil {
		return notStarted("step_error", err.Error())
	}
	started.Argv = append(started.Argv, trusted.Args()...)
	if err := record(); err != nil {
		return result{err: err}
	}
	c, err := codex.StartTrusted(bin, dir, e.claudeEnv(), stderr, trusted)
	if err != nil {
		return result{outcome: "step_error", reserved: true, errText: err.Error()}
	}
	defer c.Close()
	if _, err := e.Run.Append(runstate.Event{Type: runstate.EvStepProcess, StepProcess: &runstate.StepProcess{Unit: u.Key, Step: step.ID, Attempt: attempt, PID: c.PID()}}); err != nil {
		return result{err: err}
	}
	var runCtx context.Context
	var cancel context.CancelFunc
	if step.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, step.Timeout)
	} else {
		runCtx, cancel = context.WithCancel(ctx)
	}
	defer cancel()
	// Cancellation is also signalled by the existing run cancellation file.
	pollDone := make(chan struct{})
	defer close(pollDone)
	go func() {
		t := time.NewTicker(e.poll())
		defer t.Stop()
		for {
			select {
			case <-pollDone:
				return
			case <-runCtx.Done():
				return
			case <-t.C:
				if e.cancelRequested(ctx) {
					cancel()
					return
				}
			}
		}
	}()
	var previous *codex.Usage
	if started.Resume {
		previous = previousCodexUsage(u, started.SessionID)
	}
	enc := json.NewEncoder(stdout)
	params := map[string]any{"cwd": e.dirFor(u)}
	if isSpecDraft || st.NameOrLineage(isSpecDraftClaude) {
		params = codex.ReadOnlyThreadParams(e.dirFor(u))
	}
	// Keep Codex's configured sandbox and approval policy. The unattended
	// adapter declines any permission requests; it never widens permissions.
	r, runErr := c.Run(runCtx, codex.RunOptions{ThreadParams: params, ResumeID: started.SessionID, Prompt: string(prompt), Model: started.Model, Effort: started.Effort, Schema: json.RawMessage(schema), Prices: prices, BudgetUSD: g, PreviousUsage: previous,
		OnThread: func(t codex.ThreadResponse) error {
			_, err := e.Run.Append(runstate.Event{Type: runstate.EvStepSession, StepSession: &runstate.StepSession{Unit: u.Key, Step: step.ID, Attempt: attempt, SessionID: t.Thread.ID}})
			return err
		},
		OnEvent: func(m codex.Message) error {
			if codex.TelemetryEvent(m) {
				return enc.Encode(m)
			}
			return nil
		},
	})
	meta := r.Metadata()
	raw, _ := json.Marshal(meta)
	res := result{sessionID: r.Thread.Thread.ID, providerUsage: string(raw), costUSD: &g, costUnknown: true}
	if r.Thread.Model != "" {
		res.modelsUsed = []string{r.Thread.Model}
	}
	if cost := r.FinalEstimateUSD(); cost != nil {
		res.costUSD, res.costUnknown, res.costEstimated = cost, false, true
	} else if r.Estimate != nil && r.Estimate.USD != nil && *r.Estimate.USD > g {
		// Interim observations can raise the conservative charge, but never lower it.
		res.costUSD = r.Estimate.USD
	}
	fail := func(outcome, msg string) result {
		res.outcome, res.reserved, res.errText = outcome, true, msg
		return res
	}
	if errors.Is(runErr, context.Canceled) && e.cancelRequested(ctx) {
		res.cancelled = true
		return res
	}
	if r.BudgetExceeded {
		if e.waitsOnBudget(step) {
			res.budgetStop = &runstate.BudgetStop{Step: step.ID, SpentUSD: *res.costUSD, LimitUSD: step.BudgetUSD, StepCapped: g >= step.BudgetUSD, SuggestedUSD: suggestedLimit(step.BudgetUSD, *res.costUSD, g >= step.BudgetUSD), RunSpentUSD: u.Budget.SpentUSD + *res.costUSD, RunLimitUSD: u.Budget.LimitUSD, SessionID: res.sessionID}
		}
		return fail(outcomeBudgetExhausted, "Codex reached estimated budget")
	}
	if errors.Is(runErr, context.DeadlineExceeded) {
		return fail("step_timeout", runErr.Error())
	}
	if errors.Is(runErr, codex.ErrInvalidOutput) {
		return fail("invalid_output", runErr.Error())
	}
	if runErr != nil {
		return fail("step_error", runErr.Error())
	}
	output, outcome, err := validateOutput(step, []byte(r.Text))
	if err != nil {
		return fail("invalid_output", err.Error())
	}
	if isSpecDraft {
		if err := draft.unchanged(); err != nil {
			return fail("step_error", err.Error())
		}
		if outcome == "ok" && (step.ID == "write" || step.ID == "fix") {
			if err := draft.save(output); err != nil {
				return fail("step_error", err.Error())
			}
		}
		if outcome == "ok" {
			version := draft.version()
			res.specDraftVersion = &version
		}
	}
	code := 0
	res.outcome, res.output, res.exitCode = outcome, output, &code
	return res
}
func previousCodexUsage(u *runstate.Unit, sid string) *codex.Usage {
	for i := len(u.Rounds) - 1; i >= 0; i-- {
		round := u.Rounds[i]
		for j := len(round.Steps) - 1; j >= 0; j-- {
			x := round.Steps[j]
			if x.ReportedSessionID != sid && x.SessionID != sid {
				continue
			}
			var r codex.RunResult
			if json.Unmarshal([]byte(x.ProviderUsage), &r) == nil {
				return r.UsageBaseline()
			}
			return nil
		}
	}
	return nil
}

// probeCodexFence は、gh pr merge と既定ブランチへの git push を止めるフック（fence.go）を載せた確認用の app-server を起動して、
// 本番の起動に足す引数（フックと、その信頼済みの指定）を作る。フックの入口が分からなければ失敗にする（柵なしでは起動しない）。
func (e *Engine) probeCodexFence(ctx context.Context, bin, dir string, u *runstate.Unit, st *runstate.State, step *workflow.Step, stderr io.Writer) (*codex.TrustedFence, error) {
	if e.CodexFenceExe == "" {
		return nil, errors.New("cannot start Codex without the command fence: the flywheel executable is unknown")
	}
	fence := codex.HookFence{Command: FenceHookCommandDenyPush(e.CodexFenceExe, mayMergePR(st, step), mustNotPush(step), e.defaultBranch(u, dir))}
	ctx, cancel := context.WithTimeout(ctx, codexFenceStartTimeout)
	defer cancel()
	return codex.ProbeFence(ctx, bin, dir, e.claudeEnv(), stderr, fence)
}

// codexFenceStartTimeout は、確認用のプロセスでフックを読み取るまでの待ち時間の上限。
const codexFenceStartTimeout = 60 * time.Second
