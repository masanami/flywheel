package codex

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestRunUsesProviderThreadAndTypedOutput(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r start
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-1"},"model":"m"}}'
read -r turn
printf '%s\n' '{"id":3,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}'
printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-1","turnId":"turn-1","tokenUsage":{"total":{"inputTokens":1000000,"outputTokens":100000,"cachedInputTokens":500000,"reasoningOutputTokens":5000,"totalTokens":1100000},"last":{"inputTokens":1000000,"outputTokens":100000,"cachedInputTokens":500000,"reasoningOutputTokens":5000,"totalTokens":1100000}}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"agentMessage","text":"{\"answer\":\"ok\"}","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}'
read -r finish
`)
	c, err := Start(bin, t.TempDir(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	thread := ""
	p := PriceTable{Models: map[string]Rate{"m": {Input: 2, Cached: 0.1, CacheWrite: 2.5, Output: 10}}}
	r, err := c.Run(ctx, RunOptions{Prompt: "output", Prices: p, Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"answer":{"type":"string"}},"required":["answer"]}`), OnThread: func(t ThreadResponse) error { thread = t.Thread.ID; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if thread != "thread-1" || r.Text != `{"answer":"ok"}` || r.Estimate == nil || r.Estimate.USD == nil || *r.Estimate.USD != 2.05 {
		t.Fatalf("unexpected result %#v", r)
	}
}

func TestRunBudgetInterruptStopsTurn(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r start
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-1"},"model":"m"}}'
read -r turn
printf '%s\n' '{"id":3,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}'
printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-1","turnId":"turn-1","tokenUsage":{"total":{"inputTokens":1000000,"outputTokens":0,"cachedInputTokens":0,"reasoningOutputTokens":0,"totalTokens":1000000}}}}'
read -r interrupt
case "$interrupt" in *'"method":"turn/interrupt"'*) ;; *) exit 8;; esac
printf '%s\n' '{"id":4,"result":{}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"interrupted"}}}'
read -r finish
`)
	c, err := Start(bin, t.TempDir(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	p := PriceTable{Models: map[string]Rate{"m": {Input: 2, Cached: 0.1, CacheWrite: 2.5, Output: 10}}}
	r, err := c.Run(ctx, RunOptions{Prompt: "output", Prices: p, BudgetUSD: 1})
	if err != nil || !r.BudgetExceeded || r.Turn.Status != "interrupted" || r.Estimate == nil || r.Estimate.USD == nil || *r.Estimate.USD != 2 {
		t.Fatalf("result: %+v, %v", r, err)
	}
}

func TestReadOnlyRunDisablesConfiguredExternalTools(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r config
case "$config" in *'"method":"config/read"'*) ;; *) exit 9;; esac
printf '%s\n' '{"id":2,"result":{"config":{"mcp_servers":{"external":{}}}}}'
read -r start
case "$start" in *'"apps":false'*'"external":{"enabled":false}'*'"web_search":"disabled"'*'"sandbox":"read-only"'*) ;; *) exit 8;; esac
printf '%s\n' '{"id":3,"result":{"thread":{"id":"thread-1"},"model":"m","sandbox":{"type":"readOnly","networkAccess":false},"approvalPolicy":"never"}}'
read -r turn
printf '%s\n' '{"id":4,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"agentMessage","text":"ok","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}'
read -r finish
`)
	dir := t.TempDir()
	c, err := Start(bin, dir, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r, err := c.Run(ctx, RunOptions{ThreadParams: ReadOnlyThreadParams(dir), Prompt: "read"})
	if err != nil || r.Text != "ok" {
		t.Fatalf("result %+v, %v", r, err)
	}
}

// 道具の呼び出しは、種類と結果だけを数える（引数・結果の中身は持たない）。数えた結果は、0 件でも nil にならない。
func TestRunCountsToolCallsByKindAndOutcome(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r start
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-1"},"model":"m"}}'
read -r turn
printf '%s\n' '{"id":3,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"mcpToolCall","status":"completed","tool":"list_mcp_resources","arguments":{}}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"commandExecution","status":"completed","exitCode":0,"command":"cat secret.md","aggregatedOutput":"SECRET"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"commandExecution","status":"completed","exitCode":1,"command":"cat missing.md"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"commandExecution","status":"declined","command":"rm -rf x"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"reasoning"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"agentMessage","text":"{}","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}'
read -r finish
`)
	c, err := Start(bin, t.TempDir(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var telemetry []Message
	r, err := c.Run(ctx, RunOptions{Prompt: "output", Prices: PriceTable{}, OnEvent: func(m Message) error {
		if tm, ok := ToolTelemetry(m); ok {
			telemetry = append(telemetry, tm)
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if want := (ToolCalls{Commands: 3, Other: 1, Failed: 2, Declined: 1}); r.Tools == nil || *r.Tools != want {
		t.Fatalf("tools = %+v, want %+v", r.Tools, want)
	}
	if len(telemetry) != 4 {
		t.Fatalf("tool telemetry events = %d, want 4 (reasoning and agent messages are not tool calls)", len(telemetry))
	}
	for _, m := range telemetry {
		if s := string(m.Params); strings.Contains(s, "SECRET") || strings.Contains(s, "cat ") || strings.Contains(s, "rm -rf") {
			t.Errorf("tool telemetry kept arguments or results: %s", s)
		}
	}
	if s := string(telemetry[2].Params); !strings.Contains(s, `"exitCode":1`) {
		t.Errorf("tool telemetry lost the exit code: %s", s)
	}
}

// 道具を 1 回も呼ばなかったターンは、0 件を数えた結果（nil ではない）になる。「数えなかった」と区別するため。
func TestRunReportsZeroToolCallsAsAMeasurement(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r start
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-1"},"model":"m"}}'
read -r turn
printf '%s\n' '{"id":3,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"agentMessage","text":"{}","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}'
read -r finish
`)
	c, err := Start(bin, t.TempDir(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r, err := c.Run(ctx, RunOptions{Prompt: "output", Prices: PriceTable{}})
	if err != nil || r.Tools == nil || r.Tools.Total() != 0 {
		t.Fatalf("tools = %+v, %v; want a zero measurement", r.Tools, err)
	}
}

// 状態・終了コードが想定外の形でも、実行は止めず、その呼び出しは数える（集計の項目だけを飛ばす）。
func TestRunToleratesUnexpectedToolOutcomeShapes(t *testing.T) {
	bin := fakeServer(t, `
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r start
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-1"},"model":"m"}}'
read -r turn
printf '%s\n' '{"id":3,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"commandExecution","status":{"x":1},"exitCode":"zero"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"agentMessage","text":"{}","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}'
read -r finish
`)
	c, err := Start(bin, t.TempDir(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r, err := c.Run(ctx, RunOptions{Prompt: "output", Prices: PriceTable{}})
	if err != nil || r.Tools == nil || *r.Tools != (ToolCalls{Commands: 1}) {
		t.Fatalf("tools = %+v, %v; want the call counted without an outcome", r.Tools, err)
	}
}

// 終了コードが null の呼び出しは、exitCode 0 と記録しない（項目ごと無い扱い）。
func TestToolTelemetryDoesNotRecordANullExitCodeAsZero(t *testing.T) {
	t.Parallel()
	m := Message{Method: "item/completed", Params: json.RawMessage(`{"threadId":"t","turnId":"u","item":{"type":"commandExecution","status":"inProgress","exitCode":null}}`)}
	ev, ok := decodeToolEvent(m)
	if !ok || ev.ExitCode != nil {
		t.Fatalf("decoded = %+v, %v; want no exit code", ev, ok)
	}
	tm, ok := ToolTelemetry(m)
	if !ok || strings.Contains(string(tm.Params), "exitCode") {
		t.Errorf("telemetry = %s, %v; want no exitCode", tm.Params, ok)
	}
	var c ToolCalls
	c.add(ev)
	if c.Failed != 0 || c.Commands != 1 {
		t.Errorf("counts = %+v", c)
	}
}
