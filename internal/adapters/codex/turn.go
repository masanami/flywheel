package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Thread is the provider-issued conversation identity.
type Thread struct {
	ID string `json:"id"`
}

// ThreadResponse reports the resolved model, policy, and conversation.
type ThreadResponse struct {
	Thread          Thread          `json:"thread"`
	Model           string          `json:"model"`
	ModelProvider   string          `json:"modelProvider"`
	ServiceTier     *string         `json:"serviceTier"`
	ReasoningEffort *string         `json:"reasoningEffort"`
	Sandbox         json.RawMessage `json:"sandbox"`
	ApprovalPolicy  json.RawMessage `json:"approvalPolicy"`
}

// Turn represents a single inference turn and its terminal status.
type Turn struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  *struct {
		Message        string          `json:"message"`
		CodexErrorInfo json.RawMessage `json:"codexErrorInfo"`
	} `json:"error"`
}

// TurnResponse is the result of starting a turn.
type TurnResponse struct {
	Turn Turn `json:"turn"`
}

// TokenUsage holds the latest and cumulative provider token counts.
type TokenUsage struct {
	Last               Usage  `json:"last"`
	Total              Usage  `json:"total"`
	ModelContextWindow *int64 `json:"modelContextWindow"`
}

// TurnEvent represents event fields used by the shared turn runner.
type TurnEvent struct {
	ThreadID   string     `json:"threadId"`
	TurnID     string     `json:"turnId"`
	Turn       Turn       `json:"turn"`
	TokenUsage TokenUsage `json:"tokenUsage"`
	Item       struct {
		Type  string `json:"type"`
		Text  string `json:"text"`
		Phase string `json:"phase"`
	} `json:"item"`
	ToModel string `json:"toModel"`
}

// ErrThreadLost means the provider confirmed that the requested thread no longer exists.
var ErrThreadLost = errors.New("codex thread unavailable")

// ErrInvalidOutput identifies a completed response that violates the output schema.
var ErrInvalidOutput = errors.New("codex invalid structured output")

// OpenThread starts or resumes the specified provider thread.
func (c *Client) OpenThread(ctx context.Context, params map[string]any, resumeID string) (ThreadResponse, error) {
	var out ThreadResponse
	method := "thread/start"
	if resumeID != "" {
		method = "thread/resume"
		params["threadId"] = resumeID
	}
	err := c.Call(ctx, method, params, &out)
	if resumeID != "" {
		var rpc *RPCError
		if errors.As(err, &rpc) && (rpc.Code == -32600 || rpc.Code == -32602) {
			msg := strings.TrimSpace(rpc.Message)
			if msg == "no rollout found for thread id "+resumeID || msg == "thread not found: "+resumeID {
				return out, fmt.Errorf("%w: %w", ErrThreadLost, err)
			}
		}
	}
	if err == nil && (out.Thread.ID == "" || (resumeID != "" && out.Thread.ID != resumeID)) {
		err = errors.New("codex: missing or mismatched thread ID")
	}
	return out, err
}

// StartTurn sends one user input with optional model, effort and output schema.
func (c *Client) StartTurn(ctx context.Context, threadID, text, model, effort string, schema json.RawMessage) (Turn, error) {
	params := map[string]any{"threadId": threadID, "input": []map[string]string{{"type": "text", "text": text}}}
	if model != "" {
		params["model"] = model
	}
	if effort != "" {
		params["effort"] = effort
	}
	if len(schema) > 0 {
		params["outputSchema"] = schema
	}
	var out TurnResponse
	err := c.Call(ctx, "turn/start", params, &out)
	if err == nil && out.Turn.ID == "" {
		err = errors.New("codex: missing turn ID")
	}
	return out.Turn, err
}

// SteerTurn adds user input to the active turn expectedTurnID without
// starting a new turn or changing the model or effort (turn/steer). The app
// server rejects it with an RPC error when no turn is active, a different turn
// is active, or the active turn cannot be steered; then nothing was added.
func (c *Client) SteerTurn(ctx context.Context, threadID, expectedTurnID, text string) error {
	params := map[string]any{"threadId": threadID, "expectedTurnId": expectedTurnID, "input": []map[string]string{{"type": "text", "text": text}}}
	var out struct {
		TurnID string `json:"turnId"`
	}
	if err := c.Call(ctx, "turn/steer", params, &out); err != nil {
		return err
	}
	if out.TurnID != expectedTurnID {
		return fmt.Errorf("codex: turn/steer answered for turn %q, want %q", out.TurnID, expectedTurnID)
	}
	return nil
}

// Interrupt requests cancellation of the active turn.
func (c *Client) Interrupt(ctx context.Context, threadID, turnID string) error {
	return c.Call(ctx, "turn/interrupt", map[string]string{"threadId": threadID, "turnId": turnID}, nil)
}

// RunOptions is for unattended single-turn work. Server requests are declined;
// a caller needing human approval should use the conversation interface instead.
type RunOptions struct {
	ThreadParams map[string]any
	ResumeID     string
	Prompt       string
	Model        string
	Effort       string
	Schema       json.RawMessage
	Prices       PriceTable
	BudgetUSD    float64
	// PreviousUsage is the last cumulative count for this thread if resuming.
	PreviousUsage *Usage
	// OnThread persists the provider-issued thread ID before sending a turn.
	OnThread func(ThreadResponse) error
	// OnEvent receives raw notifications for audit logging.
	OnEvent func(Message) error
}

// RunResult contains the actual thread, usage, structured response and outcome.
type RunResult struct {
	Thread         ThreadResponse `json:"thread"`
	Turn           Turn           `json:"turn"`
	Text           string         `json:"text"`
	Usage          *TokenUsage    `json:"usage,omitempty"`
	Estimate       *Estimate      `json:"estimate,omitempty"`
	TurnCompleted  bool           `json:"turn_completed"`
	BudgetExceeded bool           `json:"budget_exceeded"`
	// Tools counts the tool calls the model made in this turn (types and outcomes only, never arguments or results).
	// It is always set after a turn starts, so zero calls is distinguishable from "not measured".
	Tools *ToolCalls `json:"tools,omitempty"`
}

// ToolCalls summarizes the tool calls of one turn. Commands are shell command executions, the only way a read-only
// Codex thread can read or search workspace files; Other covers every other tool (MCP resource listing, web search, ...).
// Failed counts calls that ended failed, were declined, or exited with a non-zero code. Under a read-only sandbox with
// approvalPolicy never, a write or network attempt fails inside the sandbox rather than being declined, so Declined (a
// subset of Failed) is expected to stay near zero.
type ToolCalls struct {
	Commands int `json:"commands"`
	Other    int `json:"other"`
	Failed   int `json:"failed"`
	Declined int `json:"declined"`
}

// Total is the number of tool calls of every kind.
func (t ToolCalls) Total() int { return t.Commands + t.Other }

// toolItemTypes are the item types that are tool calls (the others are messages and reasoning).
var toolItemTypes = map[string]bool{
	"commandExecution": true, "fileChange": true, "mcpToolCall": true, "dynamicToolCall": true,
	"collabToolCall": true, "webSearch": true, "imageView": true, "imageGeneration": true,
}

// toolEvent is a completed tool call reduced to its type and outcome.
type toolEvent struct {
	ThreadID, TurnID, Type, Status string
	ExitCode                       *int
}

// decodeToolEvent reads an item/completed event leniently: a status or exit code in an unexpected shape only loses
// that field (the call is still counted), and never stops the run.
func decodeToolEvent(m Message) (toolEvent, bool) {
	var raw struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		Item     struct {
			Type     json.RawMessage `json:"type"`
			Status   json.RawMessage `json:"status"`
			ExitCode json.RawMessage `json:"exitCode"`
		} `json:"item"`
	}
	if m.Method != "item/completed" || json.Unmarshal(m.Params, &raw) != nil {
		return toolEvent{}, false
	}
	ev := toolEvent{ThreadID: raw.ThreadID, TurnID: raw.TurnID}
	if json.Unmarshal(raw.Item.Type, &ev.Type) != nil || !toolItemTypes[ev.Type] {
		return toolEvent{}, false
	}
	_ = json.Unmarshal(raw.Item.Status, &ev.Status)
	// null は int へ読んでもエラーにならず 0 になるので、値があるときだけ読む（null を exitCode 0 と記録しない）。
	if len(raw.Item.ExitCode) > 0 && string(raw.Item.ExitCode) != "null" {
		var code int
		if json.Unmarshal(raw.Item.ExitCode, &code) == nil {
			ev.ExitCode = &code
		}
	}
	return ev, true
}

// ToolTelemetry returns a copy of a completed tool call event reduced to its type and outcome. Arguments and results can
// contain sensitive workspace data, so they are dropped.
func ToolTelemetry(m Message) (Message, bool) {
	ev, ok := decodeToolEvent(m)
	if !ok {
		return Message{}, false
	}
	item := map[string]any{"type": ev.Type, "status": ev.Status}
	if ev.ExitCode != nil {
		item["exitCode"] = *ev.ExitCode
	}
	params, err := json.Marshal(map[string]any{"threadId": ev.ThreadID, "turnId": ev.TurnID, "item": item})
	if err != nil {
		return Message{}, false
	}
	return Message{Method: m.Method, Params: params}, true
}

func (t *ToolCalls) add(ev toolEvent) {
	if ev.Type == "commandExecution" {
		t.Commands++
	} else {
		t.Other++
	}
	if ev.Status == "declined" {
		t.Declined++
	}
	if ev.Status == "declined" || ev.Status == "failed" || (ev.ExitCode != nil && *ev.ExitCode != 0) {
		t.Failed++
	}
}

// Run performs unattended structured work, preserving terminal status and accounting.
func (c *Client) Run(ctx context.Context, opt RunOptions) (RunResult, error) {
	var r RunResult
	prepared, err := prepareSchema(opt.Schema)
	if err != nil {
		return r, fmt.Errorf("codex output schema: %w", err)
	}
	if err := c.Initialize(ctx); err != nil {
		return r, err
	}
	if err := c.checkFence(ctx); err != nil {
		return r, err
	}
	params := opt.ThreadParams
	if params == nil {
		params = map[string]any{}
	}
	if opt.Model != "" {
		params["model"] = opt.Model
	}
	if params["sandbox"] == "read-only" {
		if err := c.restrictReadOnlyTools(ctx, params); err != nil {
			return r, err
		}
	}
	if opt.Effort != "" {
		config, ok := params["config"].(map[string]any)
		if !ok {
			config = map[string]any{}
		}
		config["model_reasoning_effort"] = opt.Effort
		params["config"] = config
	}
	thread, err := c.OpenThread(ctx, params, opt.ResumeID)
	if err != nil {
		return r, err
	}
	r.Thread = thread
	if params["sandbox"] == "read-only" {
		var effective struct {
			Type          string `json:"type"`
			NetworkAccess bool   `json:"networkAccess"`
		}
		if json.Unmarshal(thread.Sandbox, &effective) != nil || effective.Type != "readOnly" || effective.NetworkAccess || string(thread.ApprovalPolicy) != `"never"` {
			return r, errors.New("codex did not apply the requested read-only sandbox and permission policy")
		}
	}
	if opt.OnThread != nil {
		if err := opt.OnThread(thread); err != nil {
			return r, err
		}
	}
	var wire json.RawMessage
	if prepared != nil {
		wire = prepared.wire
	}
	turn, err := c.StartTurn(ctx, thread.Thread.ID, opt.Prompt, opt.Model, opt.Effort, wire)
	if err != nil {
		return r, err
	}
	r.Turn = turn
	r.Tools = &ToolCalls{}
	model := thread.Model
	knownModel := model != "" && (thread.ServiceTier == nil || *thread.ServiceTier == "" || *thread.ServiceTier == "default" || *thread.ServiceTier == "standard")
	activeCtx := ctx
	stopResult := make(chan error, 1)
	for {
		select {
		case <-activeCtx.Done():
			return r, activeCtx.Err()
		case err := <-stopResult:
			if err != nil {
				return r, fmt.Errorf("codex: interrupt: %w", err)
			}
		case m, ok := <-c.Events():
			if !ok {
				return r, c.Err()
			}
			if opt.OnEvent != nil {
				if err := opt.OnEvent(m); err != nil {
					return r, err
				}
			}
			if len(m.ID) > 0 {
				switch m.Method {
				case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
					err = c.Answer(m.ID, map[string]string{"decision": "decline"})
				default:
					err = c.Reject(m.ID)
				}
				if err != nil {
					return r, err
				}
				continue
			}
			var ev TurnEvent
			if err := json.Unmarshal(m.Params, &ev); err != nil {
				if m.Method == "thread/tokenUsage/updated" || m.Method == "turn/completed" || m.Method == "item/completed" {
					return r, err
				}
				continue
			}
			if ev.ThreadID != thread.Thread.ID || (ev.TurnID != "" && ev.TurnID != turn.ID) {
				continue
			}
			switch m.Method {
			case "model/rerouted":
				// Cumulative usage is no longer attributable to one model.
				knownModel = false
				r.Estimate = nil
			case "thread/tokenUsage/updated":
				r.Usage = &ev.TokenUsage
				if knownModel {
					u := ev.TokenUsage.Total
					valid := u.Valid()
					if opt.ResumeID != "" {
						if opt.PreviousUsage == nil {
							valid = false
						} else {
							u, valid = u.Delta(*opt.PreviousUsage)
						}
					}
					if valid {
						e := opt.Prices.EstimateStandard(model, u)
						r.Estimate = &e
					} else {
						r.Estimate = nil
					}
				}
				if !r.BudgetExceeded && opt.BudgetUSD > 0 && r.Estimate != nil && r.Estimate.USD != nil && *r.Estimate.USD >= opt.BudgetUSD {
					r.BudgetExceeded = true
					interruptCtx, stopCancel := context.WithTimeout(ctx, 15*time.Second)
					defer stopCancel()
					activeCtx = interruptCtx
					go func() { stopResult <- c.Interrupt(interruptCtx, thread.Thread.ID, turn.ID) }()
				}
			case "item/completed":
				if te, ok := decodeToolEvent(m); ok {
					r.Tools.add(te)
				}
				if ev.Item.Type == "collabToolCall" {
					// Child thread usage is not attributable to the root estimate.
					knownModel = false
					r.Estimate = nil
				}
				if ev.Item.Type == "agentMessage" && (ev.Item.Phase == "final_answer" || ev.Item.Phase == "") {
					r.Text = ev.Item.Text
				}
			case "turn/completed":
				if ev.Turn.ID != turn.ID {
					continue
				}
				r.Turn = ev.Turn
				r.TurnCompleted = true
				if ev.Turn.Status != "completed" && !r.BudgetExceeded {
					if ev.Turn.Error != nil {
						return r, errors.New(ev.Turn.Error.Message)
					}
					return r, fmt.Errorf("codex turn ended: %s", ev.Turn.Status)
				}
				if prepared != nil && !r.BudgetExceeded {
					text, err := prepared.normalizeAndCheck(r.Text)
					if err != nil {
						return r, fmt.Errorf("%w: %w", ErrInvalidOutput, err)
					}
					r.Text = text
				}
				return r, nil
			}
		}
	}
}

// TelemetryEvent only retains usage and turn lifecycle information. Tool
// arguments and tool results can contain sensitive workspace data.
func TelemetryEvent(m Message) bool {
	switch m.Method {
	case "thread/tokenUsage/updated", "model/rerouted", "turn/started", "turn/completed":
		return true
	default:
		return false
	}
}

// Metadata excludes the user/model text and error payload. The structured
// output and error are recorded separately by the caller.
func (r RunResult) Metadata() RunResult {
	r.Text = ""
	r.Turn.Error = nil
	r.Thread.Sandbox = nil
	r.Thread.ApprovalPolicy = nil
	return r
}

// FinalEstimateUSD excludes interim telemetry from unfinished turns.
func (r RunResult) FinalEstimateUSD() *float64 {
	if !r.TurnCompleted || r.Estimate == nil {
		return nil
	}
	return r.Estimate.USD
}

// UsageBaseline returns a cumulative snapshot only after a confirmed turn end.
func (r RunResult) UsageBaseline() *Usage {
	if !r.TurnCompleted || r.Usage == nil || !r.Usage.Total.Valid() {
		return nil
	}
	return &r.Usage.Total
}
