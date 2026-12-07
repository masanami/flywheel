package invoker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

// Codex の turn/steer（flywheel#1475）。形は codex-cli 0.172.0 の app-server で確かめた: 進行中のターンの識別を
// expectedTurnId に付けると {"turnId": ...} が返り、ターンが無い・識別が違うと code -32600 の誤りが返る。
func TestCodexChatSteer(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".flywheel"), 0700); err != nil {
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
printf '%s\n' '{"id":2,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol","reasoningEffort":"medium"}}'
read -r turn
printf '%s\n' '{"id":3,"result":{"turn":{"id":"turn-test","status":"inProgress"}}}'
read -r steer
case "$steer" in *'"method":"turn/steer"'*'"expectedTurnId":"turn-test"'*) ;; *) exit 9;; esac
case "$steer" in *'"model"'*|*'"effort"'*) exit 10;; esac
printf '%s\n' '{"id":4,"result":{"turnId":"turn-test"}}'
read -r rejected
printf '%s\n' '{"id":5,"error":{"code":-32600,"message":"no active turn to steer"}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-test","turn":{"id":"turn-test","status":"completed"}}}'
read -r finish
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	l := NewLauncherWithLookPath(func(string) (string, error) { return bin, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ends := make(chan core.ChatReplyEnd, 2)
	conv, err := l.StartConversation(ctx, core.ChatStartInput{Engine: "codex", SessionID: "session-test", WorkDir: dir}, core.ChatConversationEvents{
		ReplyEnded: func(e core.ChatReplyEnd) { ends <- e },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conv.Stop(ctx) }()
	if _, err := conv.Steer(ctx, core.ChatAddition{Ref: "r0", Text: "too early"}); !errors.Is(err, core.ErrChatSteerUnavailable) {
		t.Fatalf("Steer without a turn = %v", err)
	}
	if err := conv.Send(ctx, core.ChatUtterance{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if got, err := conv.Steer(ctx, core.ChatAddition{Ref: "r1", Text: "also this"}); err != nil || got != core.ChatSteerApplied {
		t.Fatalf("Steer = %q, %v", got, err)
	}
	// app-server が断ったら（終わりかけのターンなど）、渡していないと分かる。
	if _, err := conv.Steer(ctx, core.ChatAddition{Ref: "r1b", Text: "rejected"}); !errors.Is(err, core.ErrChatSteerUnavailable) {
		t.Fatalf("rejected Steer = %v", err)
	}
	select {
	case <-ends:
	case <-ctx.Done():
		t.Fatal("no reply end")
	}
	// ターンが終わった後は、ローカルの状態で受けられないと分かる（app-server へ送らない）。
	if _, err := conv.Steer(ctx, core.ChatAddition{Ref: "r2", Text: "late"}); !errors.Is(err, core.ErrChatSteerUnavailable) {
		t.Fatalf("Steer after the turn = %v", err)
	}
	entries, err := l.ReadTranscript(ctx, core.ChatTranscriptRef{WorkDir: dir, SessionID: "session-test"})
	if err != nil {
		t.Fatal(err)
	}
	var owners []string
	for _, e := range entries {
		if e.Kind == core.ChatTranscriptOwner {
			owners = append(owners, e.Text)
		}
	}
	if len(owners) != 2 || owners[1] != "also this" {
		t.Errorf("owner entries = %q", owners)
	}
}
