package codex

import (
	"context"
	"encoding/json"
	"io"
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
