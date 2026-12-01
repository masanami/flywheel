package invoker

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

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
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"turn-test","item":{"type":"commandExecution","id":"tool-1","command":"pwd","status":"completed"}}}'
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
	if len(entries) < 4 || entries[0].Kind != core.ChatTranscriptOwner || entries[len(entries)-1].Text != "done" {
		t.Fatalf("entries %+v", entries)
	}
}
