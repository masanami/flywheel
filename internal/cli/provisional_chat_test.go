package cli

import (
	"context"
	"strconv"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

func TestChatMark_ProvisionalCorrect(t *testing.T) {
	if !needsChatMarkCheck(Command{Path: []string{"provisional", "correct"}}, Args{}) {
		t.Error("provisional correct must check the chat mark")
	}
}

// 偽の実行エンジンが、戻ったときの文への答えを受け、欄の印を付けて CLI を呼ぶ。
func TestProvisionalChat_FirstDecision(t *testing.T) {
	for _, tc := range []struct {
		status, reply, action, want, effect string
	}{
		{"in_progress", "はい", "confirm", "confirmed", ""},
		{"in_progress", "正しくは B", "correct", "corrected", "replan"},
		{"done", "正しくは B", "correct", "corrected", "new_challenge"},
		{"withdrawn", "正しくは B", "correct", "corrected", "none"},
	} {
		t.Run(tc.action+"/"+tc.status, func(t *testing.T) {
			ws := pdWorkspaceIn(t, 2, tc.status)
			s, err := core.OpenWorkspace(ws)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			const question = "未確認の仮決めが 2 件あります。1 件目は PD-1。認めるか、直す文で答えてください。"
			if _, err := s.RecordChatFlywheelMessage(context.Background(), question, "claude"); err != nil {
				t.Fatal(err)
			}
			turn, err := s.PostChatMessageWithEngine(context.Background(), tc.reply, nil, nil, "claude")
			if err != nil {
				t.Fatal(err)
			}
			if len(turn.FlywheelTexts) != 1 || turn.FlywheelTexts[0] != question {
				t.Fatalf("flywheel texts = %v, want the first question", turn.FlywheelTexts)
			}
			t.Setenv(core.ChatEnvSession, turn.EngineSession)
			t.Setenv(core.ChatEnvMessage, strconv.FormatInt(turn.OwnerMessageID, 10))
			args := []string{"provisional", tc.action, "PD-1"}
			if tc.action == "correct" {
				args = append(args, "--text", tc.reply)
			}
			if code, _, stderr := chatRun(t, ws, args...); code != 0 {
				t.Fatalf("%v: exit=%d stderr=%q", args, code, stderr)
			}
			got := pdElement(t, ws, "PD-1")
			if got["status"] != tc.want || got["confirmed_route"] != "chat" || got["confirmed_quote"] != tc.reply {
				t.Errorf("PD-1 = %v, want %s via chat with quote %q", got, tc.want, tc.reply)
			}
			if tc.action == "correct" && (got["correction_text"] != tc.reply || got["correction_effect"] != tc.effect) {
				t.Errorf("PD-1 = %v, want correction %q with effect %s", got, tc.reply, tc.effect)
			}
			if pending := pdList(t, ws); len(pending) != 1 || pending[0]["id"] != "PD-2" {
				t.Errorf("pending = %v, want only PD-2", pending)
			}
		})
	}
}
