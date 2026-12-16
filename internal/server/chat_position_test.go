package server

import (
	"encoding/json"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/view"
)

// 問いが返事のどこで出たかの口（docs/features/chat-session.md の S3。AC-75188a2a）。GET …/chat は、問いの position に、
// 問いより前の本文の文字数と道具の数を返し、messages[] の body・activity[]・prompts[] と選択肢の label は返事 1 回の全部のまま返す。
func TestChat_GetReturnsThePositionOfAQuestionAndKeepsTheWholeReply(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "やって")
	conv.started()
	conv.speech("確かめます。") // 6 文字
	conv.emit(func(ev core.ChatConversationEvents) {
		ev.ToolStarted(core.ChatToolUse{ID: "t1", Tool: "Bash", Target: "flywheel status"})
	})
	req := questionPromptReq("r1")
	req.Questions[0].Options[0].Label = "案A（推奨）"
	conv.prompt(req)
	p := onlyPrompt(t, e.port)
	if p.Position == nil || *p.Position != (view.ChatPromptPosition{BodyChars: 6, ActivityCount: 1}) {
		t.Fatalf("position = %+v, want {BodyChars:6 ActivityCount:1}", p.Position)
	}

	if code, body := e.answer(t, p.ID, `{"answers":{"どちらにする？":"案A（推奨）"}}`); code != 204 {
		t.Fatalf("answer = %d %s", code, body)
	}
	conv.speech("続きです。")
	conv.emit(func(ev core.ChatConversationEvents) {
		ev.ToolStarted(core.ChatToolUse{ID: "t2", Tool: "Read", Target: "f"})
		ev.ToolFinished("t1", true)
	})
	conv.reply(core.ChatStateDone, nil)
	r := lastReply(waitReply(t, e.port))
	if r.Body != "確かめます。\n\n続きです。" || len(r.Activity) != 2 || len(r.Prompts) != 1 {
		t.Fatalf("reply = %+v, want the whole body, both tools and the prompt", r)
	}
	got := r.Prompts[0]
	if got.Position == nil || *got.Position != (view.ChatPromptPosition{BodyChars: 6, ActivityCount: 1}) {
		t.Errorf("position after the reply grew = %+v, want {BodyChars:6 ActivityCount:1}", got.Position)
	}
	if got.State != "answered" || got.Questions[0].Options[0].Label != "案A（推奨）" {
		t.Errorf("prompt = %+v, want an answered prompt with the original label", got)
	}
}

// 許可の確認・返事の合間に断った確認・位置の列を書かずに入れた行（前の版の行）は、position のキーがあり値が null。
func TestChat_PositionIsNullForPermissionsDeniedAndOlderRows(t *testing.T) {
	e := newChatEnv(t)
	conv := e.send(t, 0, "やって")
	conv.started()
	conv.speech("本文")
	conv.prompt(permissionPrompt("r1"))
	conv.reply(core.ChatStateDone, nil)
	conv.prompt(questionPromptReq("late")) // 返事の合間。断って、位置を持たない
	waitReply(t, e.port)
	coretest.Exec(t, e.ws, `INSERT INTO chat_prompt (message_id, request_id, kind, tool, target, state, created_at)
		SELECT id, 'old', 'permission', 'Bash', 'ls', 'allowed', '2026-11-22T00:00:00.000Z' FROM chat_message WHERE role = 'orchestrator'`)

	code, body := apiGet(t, e.port, chatBase)
	if code != 200 {
		t.Fatalf("GET chat = %d %s", code, body)
	}
	var raw struct {
		Messages []struct {
			Prompts []map[string]json.RawMessage `json:"prompts"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	prompts := raw.Messages[len(raw.Messages)-1].Prompts
	if len(prompts) != 3 {
		t.Fatalf("prompts = %v, want 3", prompts)
	}
	for _, p := range prompts {
		if v, ok := p["position"]; !ok || string(v) != "null" {
			t.Errorf("prompt %s: position = %q (present %v), want the key with null", p["id"], v, ok)
		}
	}
}
