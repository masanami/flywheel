package invoker

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/adapters/codex"
	"github.com/masanami/flywheel/internal/core"
)

func TestCodexChatPermissionUsageAndResume(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".flywheel"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".flywheel", ".gitignore"), []byte("runs/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "codex")
	script := `#!/bin/sh
set -eu
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r thread
case "$thread" in
 *'"method":"thread/resume"'*'"threadId":"thread-test"'*) count=2000; output=200; total=2200;;
 *'"method":"thread/start"'*) count=1000; output=100; total=1100;;
 *) exit 8;;
esac
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol","reasoningEffort":"medium"}}'
read -r turn
case "$turn" in *'"effort":"medium"'*'"model":"gpt-6.2-sol"'*) ;; *) exit 9;; esac
printf '%s\n' '{"id":3,"result":{"turn":{"id":"turn-test","status":"inProgress"}}}'
printf '%s\n' '{"method":"item/started","params":{"threadId":"thread-test","turnId":"turn-test","item":{"type":"commandExecution","id":"tool-1","command":"pwd","status":"inProgress"}}}'
printf '%s\n' '{"id":"approval-1","method":"item/commandExecution/requestApproval","params":{"threadId":"thread-test","turnId":"turn-test","itemId":"tool-1","command":"pwd"}}'
read -r answer
case "$answer" in *'"id":"approval-1"'*'"decision":"accept"'*) ;; *) exit 10;; esac
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"turn-test","item":{"type":"commandExecution","id":"tool-1","command":"pwd","status":"completed","aggregatedOutput":"command result"}}}'
printf '%s\n' '{"id":"question-1","method":"item/tool/requestUserInput","params":{"threadId":"thread-test","turnId":"turn-test","questions":[{"id":"answer","question":"Proceed?","options":[{"label":"yes","description":"continue"}]}]}}'
read -r question
case "$question" in *'"id":"question-1"'*'"answer":{"answers":["yes"]}'*) ;; *) exit 11;; esac
printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-test","turnId":"turn-test","tokenUsage":{"total":{"inputTokens":%s,"cachedInputTokens":0,"outputTokens":%s,"reasoningOutputTokens":0,"totalTokens":%s},"last":{"inputTokens":1000,"outputTokens":100,"totalTokens":1100},"modelContextWindow":10000}}}\n' "$count" "$output" "$total"
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"turn-test","item":{"type":"agentMessage","id":"speech-1","text":"done","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-test","turn":{"id":"turn-test","status":"completed"}}}'
read -r finish
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	l := NewLauncherWithLookPath(func(name string) (string, error) {
		if name != "codex" {
			t.Fatalf("unexpected engine %s", name)
		}
		return bin, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	settings := core.ChatSettings{Model: "gpt-6.2-sol", Effort: "medium"}
	for _, resume := range []bool{false, true} {
		prompts := make(chan core.ChatPromptRequest, 1)
		ends := make(chan core.ChatReplyEnd, 1)
		speech := make(chan string, 1)
		conv, err := l.StartConversation(ctx, core.ChatStartInput{Engine: "codex", SessionID: "session-test", WorkDir: dir, Resume: resume, Settings: settings}, core.ChatConversationEvents{
			Prompt:     func(p core.ChatPromptRequest) { prompts <- p },
			ReplyEnded: func(e core.ChatReplyEnd) { ends <- e },
			Speech:     func(s string) { speech <- s },
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := conv.Send(ctx, core.ChatUtterance{Text: "hello", Settings: settings}); err != nil {
			t.Fatal(err)
		}
		select {
		case req := <-prompts:
			if req.Kind != core.ChatPromptPermission || req.Target != "pwd" {
				t.Fatalf("prompt %+v", req)
			}
			if err := conv.Answer(ctx, req.RequestID, core.ChatPromptAnswer{Decision: core.ChatDecisionAllow}); err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("no approval")
		}
		select {
		case req := <-prompts:
			if req.Kind != core.ChatPromptQuestion || req.Tool == "" || len(req.Questions) != 1 {
				t.Fatalf("question %+v", req)
			}
			if err := conv.Answer(ctx, req.RequestID, core.ChatPromptAnswer{Answers: map[string]string{"Proceed?": "yes"}}); err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("no question")
		}
		select {
		case end := <-ends:
			want := 0.003
			if resume {
				want = 0.006
			}
			if end.State != core.ChatStateDone || end.CostTotalUSD == nil || math.Abs(*end.CostTotalUSD-want) > 1e-9 || end.Usage == nil || end.Usage.ContextWindow != 10000 {
				t.Fatalf("reply %+v, want %g", end, want)
			}
		case <-ctx.Done():
			t.Fatal("no reply")
		}
		select {
		case got := <-speech:
			if got != "done" {
				t.Fatalf("speech %q", got)
			}
		case <-ctx.Done():
			t.Fatal("no speech")
		}
		if err := conv.Stop(ctx); err != nil {
			t.Fatal(err)
		}
	}
	ref := core.ChatTranscriptRef{WorkDir: dir, SessionID: "session-test"}
	if !l.HasTranscript(ctx, ref) {
		t.Fatal("no transcript")
	}
	entries, err := l.ReadTranscript(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		if entry.Kind == core.ChatTranscriptToolResult && entry.Text == "command result" {
			found = true
		}
	}
	if !found {
		t.Errorf("missing tool result: %+v", entries)
	}
	if len(entries) < 4 || entries[0].Kind != core.ChatTranscriptOwner || entries[len(entries)-1].Text != "done" {
		t.Fatalf("entries %+v", entries)
	}
}

// AC-5f5cacce: スレッドを開く引数（新しい会話と続きの両方）の developerInstructions に、chat.md に続けて要求づくりの手順が入る。
func TestCodexChatDeveloperInstructionsCarryTheRequirementsProcedure(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".flywheel"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".flywheel", ".gitignore"), []byte("runs/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	threadLog := filepath.Join(dir, "thread.log")
	t.Setenv("THREAD_LOG", threadLog)
	bin := filepath.Join(dir, "codex")
	script := `#!/bin/sh
set -eu
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r thread
printf '%s\n' "$thread" >> "$THREAD_LOG"
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol","reasoningEffort":"medium"}}'
read -r finish
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	l := NewLauncherWithLookPath(func(string) (string, error) { return bin, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	in := core.ChatStartInput{Engine: "codex", SessionID: "instructions", WorkDir: dir, Settings: core.ChatSettings{Model: "gpt-6.2-sol", Effort: "medium"}}
	for _, resume := range []bool{false, true} {
		in.Resume = resume
		conv, err := l.StartConversation(ctx, in, core.ChatConversationEvents{})
		if err != nil {
			t.Fatal(err)
		}
		if err := conv.Stop(ctx); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(threadLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("opened %d threads, want 2: %q", len(lines), lines)
	}
	for i, method := range []string{"thread/start", "thread/resume"} {
		var req struct {
			Method string `json:"method"`
			Params struct {
				DeveloperInstructions string `json:"developerInstructions"`
			} `json:"params"`
		}
		if err := json.Unmarshal([]byte(lines[i]), &req); err != nil {
			t.Fatal(err)
		}
		if req.Method != method {
			t.Errorf("request %d is %q, want %q", i, req.Method, method)
		}
		requireChatThenRequirements(t, method+": developerInstructions", req.Params.DeveloperInstructions)
	}
}

func TestCodexChatKnownCostAfterUnknown(t *testing.T) {
	dir := t.TempDir()
	var ends []core.ChatReplyEnd
	c := &codexChat{dir: dir, prices: codex.PriceTable{Models: map[string]codex.Rate{"known": {Input: 2, Cached: 0.1, CacheWrite: 2.5, Output: 10}}}, meta: codexChatMeta{CostKnown: true}, events: core.ChatConversationEvents{ReplyEnded: func(e core.ChatReplyEnd) { ends = append(ends, e) }}}
	for i, model := range []string{"unknown", "known"} {
		c.model = model
		c.active = true
		c.usage = &codex.TokenUsage{Total: codex.Usage{Input: int64((i + 1) * 1000), Output: int64((i + 1) * 100), Total: int64((i + 1) * 1100)}}
		c.finish(codex.Turn{ID: model, Status: "completed"})
	}
	if len(ends) != 2 || ends[0].CostTotalUSD != nil || ends[1].CostTotalUSD == nil || math.Abs(*ends[1].CostTotalUSD-0.003) > 1e-9 || c.meta.CostKnown {
		t.Fatalf("ends=%+v, meta=%+v", ends, c.meta)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "usage.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if err != nil || len(lines) != 2 {
		t.Fatalf("usage evidence: %q %v", raw, err)
	}
	for i, line := range lines {
		var u codexChatTurnUsage
		if err := json.Unmarshal([]byte(line), &u); err != nil || !u.Completed || u.Usage == nil || u.Estimate == nil || u.CostKnown != (i == 1) || (i == 1 && (u.Estimate.Rate == nil || u.Estimate.USD == nil)) {
			t.Fatalf("turn evidence %s: %+v %v", line, u, err)
		}
	}
}

func TestCodexChatResumeDefaultsAndMissingThread(t *testing.T) {
	for _, mode := range []string{"same", "cleared", "missing", "temporary"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, ".flywheel"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".flywheel", ".gitignore"), []byte("runs/\n"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CHAT_MODE", mode)
			bin := filepath.Join(dir, "codex")
			script := `#!/bin/sh
set -eu
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r thread
id=2
if test "$CHAT_MODE" = cleared; then
 case "$thread" in
 *'"method":"config/read"'*)
  printf '%s\n' '{"id":2,"result":{"config":{"model":"gpt-6.2-astra","model_reasoning_effort":"high"}}}'
  read -r thread
  id=3
  case "$thread" in *'"model_reasoning_effort":"high"'*'"model":"gpt-6.2-astra"'*) ;; *) exit 12;; esac;;
 esac
fi
case "$thread" in
 *'"method":"thread/start"'*) ;;
 *'"method":"thread/resume"'*)
   case "$CHAT_MODE" in
    missing) printf '%s\n' '{"id":2,"error":{"code":-32600,"message":"no rollout found for thread id thread-test"}}'; exit 0;;
    temporary) printf '%s\n' '{"id":2,"error":{"code":-32603,"message":"temporary failure"}}'; exit 0;;
   esac
   if test "$CHAT_MODE" != cleared; then
    case "$thread" in *'"model_reasoning_effort":"medium"'*'"model":"gpt-6.2-sol"'*) ;; *) exit 9;; esac
   fi;;
 *) exit 8;;
esac
if test "$id" = 3; then
 printf '%s\n' '{"id":3,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-astra","reasoningEffort":"high"}}'
else
 printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol","reasoningEffort":"medium"}}'
fi
read -r finish
`
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			l := NewLauncherWithLookPath(func(string) (string, error) { return bin, nil })
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			in := core.ChatStartInput{Engine: "codex", SessionID: "defaults", WorkDir: dir}
			if mode == "cleared" {
				in.Settings = core.ChatSettings{Model: "gpt-6.2-sol", Effort: "medium"}
			}
			conv, err := l.StartConversation(ctx, in, core.ChatConversationEvents{})
			if err != nil {
				t.Fatal(err)
			}
			if err = conv.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			in.Resume = true
			if mode == "cleared" {
				in.Settings = core.ChatSettings{}
			} else if mode != "same" {
				in.Settings = core.ChatSettings{Model: "gpt-6.2-sol", Effort: "medium"}
			}
			conv, err = l.StartConversation(ctx, in, core.ChatConversationEvents{})
			switch mode {
			case "same", "cleared":
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conv.Stop(ctx) }()
			case "missing":
				if !errors.Is(err, core.ErrChatTranscriptUnavailable) {
					t.Fatalf("missing thread: %v", err)
				}
			case "temporary":
				if err == nil || errors.Is(err, core.ErrChatTranscriptUnavailable) {
					t.Fatalf("temporary error: %v", err)
				}
			}
			raw, err := os.ReadFile(filepath.Join(codexChatPath(dir, in.SessionID), "session.json"))
			if err != nil || !json.Valid(raw) {
				t.Fatalf("metadata: %s %v", raw, err)
			}
			if mode == "cleared" {
				var meta codexChatMeta
				if err := json.Unmarshal(raw, &meta); err != nil || meta.ResolvedModel != "gpt-6.2-astra" || meta.ResolvedEffort != "high" {
					t.Fatalf("cleared defaults: %+v %v", meta, err)
				}
			}
		})
	}
}

func TestCodexChatIncompleteUsageDoesNotLeakIntoNextTurn(t *testing.T) {
	dir := t.TempDir()
	var ends []core.ChatReplyEnd
	c := &codexChat{dir: dir, model: "known", prices: codex.PriceTable{Models: map[string]codex.Rate{"known": {Input: 2, Cached: 0.1, CacheWrite: 2.5, Output: 10}}}, meta: codexChatMeta{CostKnown: true}, events: core.ChatConversationEvents{ReplyEnded: func(e core.ChatReplyEnd) { ends = append(ends, e) }}}
	for i := 1; i <= 3; i++ {
		c.active = true
		c.usage = &codex.TokenUsage{Total: codex.Usage{Input: int64(i * 1000), Output: int64(i * 100), Total: int64(i * 1100)}}
		c.finishTurn(codex.Turn{Status: "completed"}, i != 1)
	}
	if ends[0].CostTotalUSD != nil || ends[1].CostTotalUSD != nil || ends[2].CostTotalUSD == nil || math.Abs(*ends[2].CostTotalUSD-0.003) > 1e-9 {
		t.Fatalf("costs: %+v", ends)
	}
}

func TestCodexChatToolResultTruncated(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "transcript")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	c := &codexChat{log: f, active: true, thread: codex.ThreadResponse{Thread: codex.Thread{ID: "thread"}}}
	long := strings.Repeat("字", chatTranscriptResultLimit+1)
	raw, err := json.Marshal(map[string]any{"threadId": "thread", "item": map[string]any{"id": "tool", "type": "commandExecution", "aggregatedOutput": long}})
	if err != nil {
		t.Fatal(err)
	}
	c.handle(codex.Message{Method: "item/completed", Params: raw})
	entries, err := readCodexTranscript(context.Background(), f.Name())
	if err != nil || len(entries) != 1 || entries[0].Kind != core.ChatTranscriptToolResult || !entries[0].Truncated || entries[0].Text != strings.Repeat("字", chatTranscriptResultLimit) {
		t.Fatalf("entries=%+v %v", entries, err)
	}
}

// Codex の返事の終わりの値: 最新の使用量の入力が 0 のとき（圧縮の後など）は値を渡さず（前の値を残すのは core）、
// 窓が無いときは窓 0 で実行モデルと effort だけを渡す。
func TestCodexChatEndValuesFollowWhatWasMeasured(t *testing.T) {
	for name, tc := range map[string]struct {
		lastInput, window string
		want              *core.ChatUsage
	}{
		"input is zero":  {"0", `,"modelContextWindow":10000`, nil},
		"no window":      {"1000", ``, &core.ChatUsage{Model: "gpt-6.2-sol", Effort: "medium", InputTokens: 1000}},
		"all measured":   {"1000", `,"modelContextWindow":10000`, &core.ChatUsage{Model: "gpt-6.2-sol", Effort: "medium", InputTokens: 1000, ContextWindow: 10000}},
		"no usage event": {"", ``, nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, ".flywheel"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".flywheel", ".gitignore"), []byte("runs/\n"), 0600); err != nil {
				t.Fatal(err)
			}
			usage := ""
			if tc.lastInput != "" {
				usage = `printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-test","turnId":"turn-test","tokenUsage":{"total":{"inputTokens":1000,"cachedInputTokens":0,"outputTokens":100,"reasoningOutputTokens":0,"totalTokens":1100},"last":{"inputTokens":` + tc.lastInput + `,"outputTokens":100,"totalTokens":1100}` + tc.window + `}}}'`
			}
			script := `#!/bin/sh
set -eu
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r thread
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol","reasoningEffort":"medium"}}'
read -r turn
printf '%s\n' '{"id":3,"result":{"turn":{"id":"turn-test","status":"inProgress"}}}'
` + usage + `
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-test","turn":{"id":"turn-test","status":"completed"}}}'
read -r finish
`
			bin := filepath.Join(dir, "codex")
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			l := NewLauncherWithLookPath(func(string) (string, error) { return bin, nil })
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ends := make(chan core.ChatReplyEnd, 1)
			settings := core.ChatSettings{Model: "gpt-6.2-sol", Effort: "medium"}
			conv, err := l.StartConversation(ctx, core.ChatStartInput{Engine: "codex", SessionID: "end-values", WorkDir: dir, Settings: settings}, core.ChatConversationEvents{
				ReplyEnded: func(e core.ChatReplyEnd) { ends <- e },
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conv.Stop(ctx) }()
			if err := conv.Send(ctx, core.ChatUtterance{Text: "hello", Settings: settings}); err != nil {
				t.Fatal(err)
			}
			select {
			case end := <-ends:
				got := end.Usage
				if got != nil {
					if got.MeasuredAt.IsZero() {
						t.Error("usage has no measurement time")
					}
					c := *got
					c.MeasuredAt = time.Time{}
					got = &c
				}
				if !reflect.DeepEqual(got, tc.want) {
					t.Errorf("usage = %+v, want %+v", got, tc.want)
				}
			case <-ctx.Done():
				t.Fatal("no reply")
			}
		})
	}
}

// Codex の枠の各要素に、枠の値が返った時刻（呼び出しの前に決めた時刻ではない）が入る。
func TestCodexRuntimeInfoLimitsCarryTheTimeTheyWereRead(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	script := `#!/bin/sh
set -eu
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r models
printf '%s\n' '{"id":2,"result":{"data":[],"nextCursor":""}}'
read -r limits
printf '%s\n' '{"id":3,"result":{"rateLimits":{"primary":{"usedPercent":12,"resetsAt":1800000000,"windowDurationMins":300},"secondary":{"usedPercent":40,"windowDurationMins":10080}},"rateLimitsByLimitId":{"other":{"primary":{"usedPercent":7}}}}}'
read -r finish || true
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	l := NewLauncherWithLookPath(func(string) (string, error) { return bin, nil })
	info, err := l.codexRuntimeInfo(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{}
	for _, limit := range info.RateLimits {
		kinds = append(kinds, limit.Kind)
		if limit.MeasuredAt.IsZero() || limit.MeasuredAt.Before(info.MeasuredAt) {
			t.Errorf("%s: MeasuredAt = %v, want a time after the call started (%v)", limit.Kind, limit.MeasuredAt, info.MeasuredAt)
		}
	}
	if !reflect.DeepEqual(kinds, []string{"session", "weekly_all", "other:primary"}) {
		t.Errorf("kinds = %v", kinds)
	}
}
