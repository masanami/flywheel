package invoker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/masanami/flywheel/internal/adapters/codex"
	"github.com/masanami/flywheel/internal/core"
)

type codexChatMeta struct {
	ThreadID          string             `json:"thread_id"`
	Usage             codex.Usage        `json:"usage"`
	Cost              float64            `json:"estimated_total_usd"`
	CostKnown         bool               `json:"cost_known"`
	Estimate          *codex.Estimate    `json:"last_estimate,omitempty"`
	Settings          *core.ChatSettings `json:"settings,omitempty"`
	ResolvedModel     string             `json:"resolved_model,omitempty"`
	ResolvedEffort    string             `json:"resolved_effort,omitempty"`
	UsageBaselineLost bool               `json:"usage_baseline_lost,omitempty"`
	TurnPending       bool               `json:"turn_pending,omitempty"`
}

func codexChatPath(workDir, sessionID string) string {
	if workDir == "" || !safeSessionID.MatchString(sessionID) {
		return ""
	}
	return filepath.Join(workDir, ".flywheel", "runs", "codex-chat", sessionID)
}

func writeChatMeta(dir string, meta codexChatMeta) error {
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".metadata-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	_, err = f.Write(raw)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp, filepath.Join(dir, "session.json"))
}

type codexChatRequest struct {
	id        json.RawMessage
	questions map[string]string // display question -> provider question id
}

type codexChat struct {
	client   *codex.Client
	events   core.ChatConversationEvents
	thread   codex.ThreadResponse
	dir      string
	log      *os.File
	prices   codex.PriceTable
	done     chan struct{}
	stopOnce sync.Once
	sendMu   sync.Mutex
	mu       sync.Mutex
	meta     codexChatMeta
	active   bool
	turnID   string
	model    string
	effort   string
	usage    *codex.TokenUsage
	rerouted bool
	pending  map[string]codexChatRequest
	tools    map[string]string
}

func (l *Launcher) startCodexConversation(ctx context.Context, in core.ChatStartInput, ev core.ChatConversationEvents) (core.ChatConversation, error) {
	bin, err := l.look("codex")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrChatEngineNotFound, err)
	}
	dir := codexChatPath(in.WorkDir, in.SessionID)
	if dir == "" {
		return nil, errors.New("invalid Codex chat session ID")
	}
	if err := ensureRunsGitignoreEntry(in.WorkDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	meta := codexChatMeta{CostKnown: true}
	raw, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err == nil {
		if err = json.Unmarshal(raw, &meta); err != nil || meta.ThreadID == "" {
			return nil, core.ErrChatTranscriptUnavailable
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	} else if in.Resume {
		return nil, core.ErrChatTranscriptUnavailable
	}
	if meta.TurnPending {
		meta.UsageBaselineLost = true
		meta.CostKnown = false
	}
	prices, err := codex.LoadPrices(in.WorkDir)
	if err != nil {
		return nil, err
	}
	instructions, err := chatSystemPrompt()
	if err != nil {
		return nil, err
	}
	c, err := codex.Start(bin, in.WorkDir, chatEnv(os.Environ(), in.Env), io.Discard)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			c.Close()
		}
	}()
	startCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := c.Initialize(startCtx); err != nil {
		return nil, err
	}
	params := map[string]any{"cwd": in.WorkDir, "developerInstructions": instructions}
	model, effort := in.Settings.Model, in.Settings.Effort
	// An unchanged default selection keeps the effective setting of this chat.
	// Only an explicitly cleared override (or old metadata) resolves a new default.
	if meta.Settings != nil {
		if model == "" && meta.Settings.Model == "" {
			model = meta.ResolvedModel
		}
		if effort == "" && meta.Settings.Effort == "" {
			effort = meta.ResolvedEffort
		}
	}
	if meta.ThreadID != "" && (model == "" || effort == "") {
		// A resumed thread may retain turn overrides. Resolve workspace
		// defaults explicitly when the user clears a selection.
		defaults, err := c.ReadWorkspaceDefaults(startCtx, in.WorkDir)
		if err != nil {
			return nil, err
		}
		if model == "" {
			model = defaults.Model
		}
		if effort == "" {
			effort = defaults.Effort
		}
		if model == "" || effort == "" {
			var list struct {
				Data []struct {
					Model     string `json:"model"`
					IsDefault bool   `json:"isDefault"`
					Effort    string `json:"defaultReasoningEffort"`
				} `json:"data"`
			}
			if err := c.Call(startCtx, "model/list", map[string]any{}, &list); err != nil {
				return nil, err
			}
			for _, m := range list.Data {
				if (model == "" && m.IsDefault) || m.Model == model {
					if model == "" {
						model = m.Model
					}
					if effort == "" {
						effort = m.Effort
					}
					break
				}
			}
		}
	}
	if model != "" {
		params["model"] = model
	}
	if effort != "" {
		params["config"] = map[string]any{"model_reasoning_effort": effort}
	}
	thread, err := c.OpenThread(startCtx, params, meta.ThreadID)
	if errors.Is(err, codex.ErrThreadLost) {
		return nil, fmt.Errorf("%w: %w", core.ErrChatTranscriptUnavailable, err)
	}
	if err != nil {
		return nil, err
	}
	meta.ThreadID = thread.Thread.ID
	meta.Settings = &in.Settings
	meta.ResolvedModel = model
	if thread.Model != "" {
		meta.ResolvedModel = thread.Model
	}
	meta.ResolvedEffort = effort
	if thread.ReasoningEffort != nil {
		meta.ResolvedEffort = *thread.ReasoningEffort
	}
	if err := writeChatMeta(dir, meta); err != nil {
		return nil, err
	}
	log, err := os.OpenFile(filepath.Join(dir, "transcript.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	conv := &codexChat{client: c, events: ev, thread: thread, dir: dir, log: log, prices: prices, done: make(chan struct{}), meta: meta, pending: map[string]codexChatRequest{}, tools: map[string]string{}}
	ok = true
	go conv.read()
	return conv, nil
}

func (c *codexChat) Send(ctx context.Context, u core.ChatUtterance) error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.mu.Lock()
	if c.active {
		c.mu.Unlock()
		return errors.New("codex turn is already active")
	}
	c.active = true
	c.turnID = ""
	c.usage = nil
	c.rerouted = false
	c.model = u.Settings.Model
	if c.model == "" {
		c.model = c.meta.ResolvedModel
	}
	c.effort = u.Settings.Effort
	if c.effort == "" {
		c.effort = c.meta.ResolvedEffort
	}
	c.meta.Settings = &u.Settings
	c.meta.ResolvedModel, c.meta.ResolvedEffort = c.model, c.effort
	// Persist the in-flight marker before sending so a process or host crash
	// cannot leave an apparently complete cumulative usage baseline.
	c.meta.TurnPending = true
	if err := writeChatMeta(c.dir, c.meta); err != nil {
		c.active = false
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	if err := c.record(core.ChatTranscriptEntry{Kind: core.ChatTranscriptOwner, Text: u.Text, At: time.Now()}); err != nil {
		return err
	}
	startCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	turn, err := c.client.StartTurn(startCtx, c.thread.Thread.ID, chatUtteranceText(u.Text, u.Viewing, u.FlywheelTexts), c.model, c.effort, nil)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.active && c.turnID == "" {
		c.turnID = turn.ID
	}
	c.mu.Unlock()
	return nil
}

// Compact は core.ChatConversation の実装。Codex の会話は圧縮に対応しない（サーバが先に断る）ので、何も渡さずに
// core.ErrChatCompactUnsupported を返す。
func (c *codexChat) Compact(context.Context, string) error { return core.ErrChatCompactUnsupported }

// Steer は core.ChatConversation の実装。進行中のターンへ turn/steer で追加の指示を渡す（ターンの識別を前提に
// 付けるので、別のターンへは入らない）。ターンが無い・識別がまだ分からない・app-server が断った（終わった・別の
// ターン・追加を受けない種類のターン）ときは core.ErrChatSteerUnavailable。通信の失敗・時間切れは、渡ったかが
// 分からないので、そのまま誤りで返す。
func (c *codexChat) Steer(ctx context.Context, a core.ChatAddition) (core.ChatSteerOutcome, error) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.mu.Lock()
	active, turnID := c.active, c.turnID
	c.mu.Unlock()
	if !active || turnID == "" {
		return "", core.ErrChatSteerUnavailable
	}
	steerCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := c.client.SteerTurn(steerCtx, c.thread.Thread.ID, turnID, chatUtteranceText(a.Text, a.Viewing, nil)); err != nil {
		var rpc *codex.RPCError
		if errors.As(err, &rpc) {
			return "", fmt.Errorf("%w: %w", core.ErrChatSteerUnavailable, err)
		}
		return "", err
	}
	_ = c.record(core.ChatTranscriptEntry{Kind: core.ChatTranscriptOwner, Text: a.Text, At: time.Now()})
	return core.ChatSteerApplied, nil
}

func (c *codexChat) record(e core.ChatTranscriptEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return json.NewEncoder(c.log).Encode(e)
}

func (c *codexChat) Answer(ctx context.Context, requestID string, answer core.ChatPromptAnswer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	req, ok := c.pending[requestID]
	c.mu.Unlock()
	if !ok {
		return errors.New("unknown Codex approval request")
	}
	var response any
	if req.questions != nil {
		values := map[string]any{}
		for q, id := range req.questions {
			if value, ok := answer.Answers[q]; ok {
				values[id] = map[string][]string{"answers": {value}}
			}
		}
		response = map[string]any{"answers": values}
	} else {
		decision := "decline"
		if answer.Decision == core.ChatDecisionAllow {
			decision = "accept"
		}
		response = map[string]string{"decision": decision}
	}
	if err := c.client.Answer(req.id, response); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.pending, requestID)
	c.mu.Unlock()
	return nil
}

func (c *codexChat) Stop(ctx context.Context) error {
	c.stopOnce.Do(func() { go c.client.Close() })
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *codexChat) read() {
	defer close(c.done)
	defer func() { _ = c.log.Close() }()
	if c.events.Started != nil {
		c.events.Started()
	}
	for m := range c.client.Events() {
		if len(m.ID) > 0 {
			c.request(m)
			continue
		}
		c.handle(m)
	}
	// The process may disappear before its final usage event. Preserve the
	// telemetry observed so far, but do not claim a complete dollar amount.
	c.mu.Lock()
	active, turnID := c.active, c.turnID
	c.mu.Unlock()
	if active {
		c.finishTurn(codex.Turn{ID: turnID, Status: "failed"}, false)
	}
	c.mu.Lock()
	pending := c.pending
	c.pending = map[string]codexChatRequest{}
	c.mu.Unlock()
	for id := range pending {
		if c.events.PromptCancelled != nil {
			c.events.PromptCancelled(id)
		}
	}
	if c.events.Exited != nil {
		err := c.client.Err()
		msg := ""
		if err != nil && !errors.Is(err, io.EOF) {
			msg = err.Error()
		}
		c.events.Exited(core.ChatExit{ErrorSummary: msg})
	}
}

type chatCodexEvent struct {
	codex.TurnEvent
	Item struct {
		ID               string          `json:"id"`
		Type             string          `json:"type"`
		Text             string          `json:"text"`
		Phase            string          `json:"phase"`
		Command          string          `json:"command"`
		Status           string          `json:"status"`
		AggregatedOutput *string         `json:"aggregatedOutput"`
		Result           json.RawMessage `json:"result"`
		Error            json.RawMessage `json:"error"`
		ContentItems     json.RawMessage `json:"contentItems"`
		Results          json.RawMessage `json:"results"`
		Changes          []struct {
			Path string `json:"path"`
		} `json:"changes"`
		Name string `json:"name"`
		Tool string `json:"tool"`
	} `json:"item"`
	RequestID json.RawMessage `json:"requestId"`
}

func (c *codexChat) handle(m codex.Message) {
	var e chatCodexEvent
	if json.Unmarshal(m.Params, &e) != nil || e.ThreadID != c.thread.Thread.ID {
		return
	}
	c.mu.Lock()
	active := c.active && (c.turnID == "" || e.TurnID == "" || c.turnID == e.TurnID)
	c.mu.Unlock()
	if !active {
		return
	}
	switch m.Method {
	case "turn/started":
		c.mu.Lock()
		c.turnID = e.Turn.ID
		c.mu.Unlock()
	case "thread/tokenUsage/updated":
		c.mu.Lock()
		u := e.TokenUsage
		c.usage = &u
		c.mu.Unlock()
	case "model/rerouted":
		c.mu.Lock()
		c.rerouted = true
		c.mu.Unlock()
	case "item/started":
		if e.Item.Type == "collabToolCall" {
			c.mu.Lock()
			c.rerouted = true
			c.mu.Unlock()
		}
		tool, target := codexChatTool(e)
		if tool != "" {
			c.tools[e.Item.ID] = target
			_ = c.record(core.ChatTranscriptEntry{Kind: core.ChatTranscriptToolUse, Tool: tool, Text: target, At: time.Now()})
			if c.events.ToolStarted != nil {
				c.events.ToolStarted(core.ChatToolUse{ID: e.Item.ID, Tool: tool, Target: target})
			}
		}
	case "item/completed":
		if e.Item.Type == "agentMessage" && e.Item.Text != "" {
			_ = c.record(core.ChatTranscriptEntry{Kind: core.ChatTranscriptAssistant, Text: e.Item.Text, At: time.Now()})
			if c.events.Speech != nil {
				c.events.Speech(e.Item.Text)
			}
		} else if tool, _ := codexChatTool(e); tool != "" {
			delete(c.tools, e.Item.ID)
			result := codexChatToolResult(e)
			cut := cutTranscriptResult(result)
			_ = c.record(core.ChatTranscriptEntry{Kind: core.ChatTranscriptToolResult, Tool: tool, Text: cut, Truncated: len(cut) < len(result), At: time.Now()})
			if c.events.ToolFinished != nil {
				c.events.ToolFinished(e.Item.ID, e.Item.Status == "completed")
			}
		}
	case "serverRequest/resolved":
		id := string(e.RequestID)
		c.mu.Lock()
		_, exists := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if exists && c.events.PromptCancelled != nil {
			c.events.PromptCancelled(id)
		}
	case "turn/completed":
		c.finish(e.Turn)
	}
}

func codexChatToolResult(e chatCodexEvent) string {
	if e.Item.AggregatedOutput != nil {
		return *e.Item.AggregatedOutput
	}
	for _, raw := range []json.RawMessage{e.Item.Result, e.Item.Error, e.Item.ContentItems, e.Item.Results} {
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var str string
		if json.Unmarshal(raw, &str) == nil {
			return str
		}
		return string(raw)
	}
	return e.Item.Status
}

func codexChatTool(e chatCodexEvent) (string, string) {
	switch e.Item.Type {
	case "commandExecution":
		return "Bash", e.Item.Command
	case "fileChange":
		paths := []string{}
		for _, p := range e.Item.Changes {
			paths = append(paths, p.Path)
		}
		return "Edit", strings.Join(paths, ", ")
	case "mcpToolCall", "dynamicToolCall", "webSearch", "collabToolCall":
		return e.Item.Type, e.Item.Tool + e.Item.Name
	}
	return "", ""
}

func (c *codexChat) request(m codex.Message) {
	var e struct {
		ThreadID  string `json:"threadId"`
		ItemID    string `json:"itemId"`
		Command   string `json:"command"`
		Reason    string `json:"reason"`
		Questions []struct {
			ID       string                    `json:"id"`
			Question string                    `json:"question"`
			IsSecret bool                      `json:"isSecret"`
			Options  []core.ChatQuestionOption `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(m.Params, &e) != nil || e.ThreadID != c.thread.Thread.ID {
		_ = c.client.Reject(m.ID)
		return
	}
	id := string(m.ID)
	req := core.ChatPromptRequest{RequestID: id}
	pending := codexChatRequest{id: m.ID}
	switch m.Method {
	case "item/commandExecution/requestApproval":
		req.Kind, req.Tool, req.Target = core.ChatPromptPermission, "Bash", e.Command
	case "item/fileChange/requestApproval":
		req.Kind, req.Tool, req.Target = core.ChatPromptPermission, "Edit", c.tools[e.ItemID]
	case "item/tool/requestUserInput":
		req.Kind = core.ChatPromptQuestion
		req.Tool = "request_user_input"
		pending.questions = map[string]string{}
		for _, q := range e.Questions {
			if q.IsSecret || q.ID == "" || q.Question == "" {
				_ = c.client.Reject(m.ID)
				return
			}
			pending.questions[q.Question] = q.ID
			req.Questions = append(req.Questions, core.ChatQuestion{Question: q.Question, Options: q.Options})
		}
	default:
		_ = c.client.Reject(m.ID)
		return
	}
	if req.Kind == core.ChatPromptPermission {
		if req.Target == "" {
			req.Target = c.tools[e.ItemID]
		}
		if req.Target == "" {
			_ = c.client.Answer(m.ID, map[string]string{"decision": "decline"})
			return
		}
	}
	if c.events.Prompt == nil {
		_ = c.client.Reject(m.ID)
		return
	}
	c.mu.Lock()
	c.pending[id] = pending
	c.mu.Unlock()
	c.events.Prompt(req)
}

func (c *codexChat) finish(turn codex.Turn) {
	c.finishTurn(turn, true)
}

type codexChatTurnUsage struct {
	TurnID    string            `json:"turn_id"`
	Model     string            `json:"model"`
	Effort    string            `json:"effort"`
	Completed bool              `json:"turn_completed"`
	Usage     *codex.TokenUsage `json:"usage,omitempty"`
	Estimate  *codex.Estimate   `json:"estimate,omitempty"`
	CostKnown bool              `json:"cost_known"`
	At        time.Time         `json:"at"`
}

func appendChatUsage(dir string, u codexChatTurnUsage) error {
	f, err := os.OpenFile(filepath.Join(dir, "usage.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(u)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (c *codexChat) finishTurn(turn codex.Turn, completed bool) {
	c.mu.Lock()
	if !c.active || (c.turnID != "" && c.turnID != turn.ID) {
		c.mu.Unlock()
		return
	}
	c.active = false
	c.turnID = ""
	end := core.ChatReplyEnd{State: core.ChatStateDone}
	switch turn.Status {
	case "completed":
	case "interrupted":
		end.State = core.ChatStateStopped
	default:
		end.State = core.ChatStateFailed
	}
	if turn.Error != nil {
		end.ErrorSummary = turn.Error.Message
		switch string(turn.Error.CodexErrorInfo) {
		case `"usageLimitExceeded"`, `"rateLimitExceeded"`:
			end.State = core.ChatStateRateLimited
		}
	}
	known := false
	c.meta.Estimate = nil
	if c.usage != nil {
		u := c.usage
		contextWindow := int64(0)
		if u.ModelContextWindow != nil {
			contextWindow = *u.ModelContextWindow
		}
		// 最新の使用量の入力が 0 以下のとき（圧縮の後など）は、主会話の API 入力を表さないので、値を渡さない
		// （前の値を残すのは core）。窓が無いときは 0 を渡し、実行モデルと effort だけが新しくなる。
		if u.Last.Input > 0 {
			end.Usage = &core.ChatUsage{Model: c.model, Effort: c.effort, InputTokens: u.Last.Input, ContextWindow: contextWindow, MeasuredAt: time.Now()}
		}
		delta, valid := u.Total.Delta(c.meta.Usage)
		valid = valid && !c.meta.UsageBaselineLost && !c.rerouted && (c.thread.ServiceTier == nil || *c.thread.ServiceTier == "" || *c.thread.ServiceTier == "default" || *c.thread.ServiceTier == "standard")
		c.meta.Usage = u.Total
		if valid {
			est := c.prices.EstimateStandard(c.model, delta)
			c.meta.Estimate = &est
			if completed && est.USD != nil {
				c.meta.Cost += *est.USD
				known = true
			}
		}
	}
	c.meta.UsageBaselineLost = !completed || c.usage == nil || !c.usage.Total.Valid()
	c.meta.TurnPending = false
	if !known {
		c.meta.CostKnown = false
	}
	// The cumulative total contains known charges only; the store keeps the
	// session's unknown-cost flag sticky independently of this turn.
	if known {
		v := c.meta.Cost
		end.CostTotalUSD = &v
	}
	evidence := codexChatTurnUsage{TurnID: turn.ID, Model: c.model, Effort: c.effort, Completed: completed, Usage: c.usage, Estimate: c.meta.Estimate, CostKnown: known, At: time.Now()}
	if err := appendChatUsage(c.dir, evidence); err != nil {
		end.ErrorSummary += "; cannot save Codex turn usage"
		c.meta.CostKnown = false
		end.CostTotalUSD = nil
	}
	if err := writeChatMeta(c.dir, c.meta); err != nil {
		end.ErrorSummary += "; cannot save Codex usage"
		end.CostTotalUSD = nil
	}
	pending := c.pending
	c.pending = map[string]codexChatRequest{}
	c.mu.Unlock()
	for id := range pending {
		if c.events.PromptCancelled != nil {
			c.events.PromptCancelled(id)
		}
	}
	if c.events.ReplyEnded != nil {
		c.events.ReplyEnded(end)
	}
}

func readCodexTranscript(ctx context.Context, path string) ([]core.ChatTranscriptEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, core.ErrChatTranscriptUnavailable
	}
	defer func() { _ = f.Close() }()
	out := []core.ChatTranscriptEntry{}
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64<<10), 16<<20)
	for s.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var entry core.ChatTranscriptEntry
		if json.Unmarshal(s.Bytes(), &entry) == nil {
			out = append(out, entry)
		}
	}
	return out, s.Err()
}
