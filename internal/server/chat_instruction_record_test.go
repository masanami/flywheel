package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// 対話の AI への指示の変更の記録（docs/features/before-start-evaluation.md の「2. 変更の記録」）を、会話のプロセスを起動する
// 経路（chat_process.go の start）で確かめる。偽にするのは実行エンジンだけで、ストアは実物。

const (
	hashChatA = "c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0"
	hashChatB = "d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1"
)

// hashingChat は指示のハッシュを返す口（core.ChatInstructionHasher）を持つ対話の実行エンジンの偽。
type hashingChat struct {
	*fakeChat
	sha string
	err error
}

func (h *hashingChat) ChatInstructionSHA256() (string, error) { return h.sha, h.err }

func instructionChanges(t *testing.T, ws string) []string {
	t.Helper()
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	cs, err := st.ListInstructionChanges(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, c := range cs {
		p := ""
		if c.Path != nil {
			p = *c.Path
		}
		out = append(out, string(c.Target)+"/"+string(c.Kind)+"/"+p)
	}
	return out
}

// 新しい起動だけが記録する。動いているプロセスへ発言を送るだけのときは、指示の文書が変わっていても記録しない。
// 会話を閉じて起動し直すと、変わった文書が 1 件の変更として並ぶ。
func TestChatInstructionRecord_OnlyAStartRecords(t *testing.T) {
	e := newChatEnv(t)
	h := &hashingChat{fakeChat: e.inv, sha: hashChatA}
	e.s.SetChatInvoker(h)
	conv := e.send(t, 0, "1通目")
	conv.started()
	conv.reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	if got := instructionChanges(t, e.ws); len(got) != 0 {
		t.Fatalf("changes after the first start = %v, want none (the first records are not changes)", got)
	}

	// 動いているプロセスへ送るだけ: 文書を作っても、記録しない。
	if err := os.WriteFile(filepath.Join(e.ws, "CLAUDE.md"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := e.send(t, 0, "2通目"); got != conv {
		t.Fatal("the second message started another process")
	}
	conv.reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	if got := instructionChanges(t, e.ws); len(got) != 0 {
		t.Fatalf("changes after sending to the running process = %v, want none", got)
	}

	// 会話を閉じて起動し直す: 新しい起動で、作った文書と変わった指示が並ぶ。
	e.post(t, "/new", 204)
	h.sha = hashChatB
	next := e.send(t, 1, "3通目")
	next.started()
	next.reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	got := instructionChanges(t, e.ws)
	if len(got) != 2 || got[0] != "chat/flywheel_update/" || got[1] != "chat/user_document/CLAUDE.md" {
		t.Fatalf("changes = %v, want the created document and the changed flywheel instruction", got)
	}
}

// AC-08030378: ハッシュを取れない・文書が読めないときも、会話のプロセスは起動し、返事は記録できたときと同じに進む。
func TestChatInstructionRecord_FailuresDoNotStopTheChat(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, e *chatEnvT, h *hashingChat){
		"hash error": func(_ *testing.T, _ *chatEnvT, h *hashingChat) { h.err = errors.New("boom") },
		"unreadable document": func(t *testing.T, e *chatEnvT, _ *hashingChat) {
			if err := os.Mkdir(filepath.Join(e.ws, "CLAUDE.md"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"no hasher": func(*testing.T, *chatEnvT, *hashingChat) {},
	} {
		t.Run(name, func(t *testing.T) {
			e := newChatEnv(t)
			h := &hashingChat{fakeChat: e.inv, sha: hashChatA}
			if name == "no hasher" {
				e.s.SetChatInvoker(e.inv)
			} else {
				e.s.SetChatInvoker(h)
			}
			setup(t, e, h)
			conv := e.send(t, 0, "x")
			conv.started()
			conv.speech("返事")
			conv.reply(core.ChatStateDone, nil)
			if r := lastReply(waitReply(t, e.port)); r.State != "done" || r.Body != "返事" {
				t.Fatalf("reply = %+v", r)
			}
		})
	}
}

// 指示の文書の中身と絶対のパスは、記録に入らない。
func TestChatInstructionRecord_NoContentOrAbsolutePathInTheRows(t *testing.T) {
	e := newChatEnv(t)
	e.s.SetChatInvoker(&hashingChat{fakeChat: e.inv, sha: hashChatA})
	const marker = "CHAT-SECRET-MARKER-5b2e"
	if err := os.WriteFile(filepath.Join(e.ws, "CLAUDE.md"), []byte(marker), 0o644); err != nil {
		t.Fatal(err)
	}
	conv := e.send(t, 0, "x")
	conv.started()
	conv.reply(core.ChatStateDone, nil)
	waitReply(t, e.port)
	rows := coretest.DumpTables(t, e.ws, "instruction_record")
	if rows == "" || strings.Contains(rows, marker) || strings.Contains(rows, e.ws) {
		t.Fatalf("rows = %q", rows)
	}
}
