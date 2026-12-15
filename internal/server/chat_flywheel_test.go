package server

import (
	"context"
	"reflect"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// docs/features/chat-speaks-first.md S1「flywheel の文」。

// AC-a13e3fc2・AC-c4e3d9b1: flywheel の文は GET …/chat の messages[] に role=flywheel で記録順に現れ、実行エンジンは起動しない。
// AC-d3ccb1cc（server 側）: 次のオーナーの発言のとき、実行エンジンへの入力に flywheel の文が記録した順で渡る。
func TestChat_FlywheelTextsAppearInOrderAndReachTheEngineOnlyWithTheNextOwnerMessage(t *testing.T) {
	e := newChatEnv(t)
	st, err := core.OpenWorkspace(e.ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"一つ目", "二つ目"} {
		if _, err := st.RecordChatFlywheelMessage(context.Background(), text, "claude"); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()

	got := getChat(t, e.port)
	if len(got.Messages) != 2 || got.Messages[0].Role != "flywheel" || got.Messages[0].Body != "一つ目" ||
		got.Messages[1].Role != "flywheel" || got.Messages[1].Body != "二つ目" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	if n := e.inv.starts(); n != 0 {
		t.Fatalf("StartConversation called %d times, want 0", n)
	}

	if code, body := sendChat(t, e.port, "はい"); code != 200 {
		t.Fatalf("POST = %d %s", code, body)
	}
	u := e.inv.conv(t, 0).waitSend(t)
	if u.Text != "はい" || !reflect.DeepEqual(u.FlywheelTexts, []string{"一つ目", "二つ目"}) {
		t.Errorf("utterance = %+v, want the owner text and both flywheel texts in order", u)
	}
}
