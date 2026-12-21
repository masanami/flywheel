package invoker

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 出す側（埋め込みの指示文）が実際に出す形のハッシュを、core の指示の変更の記録へ入力する。

func TestInstructionHash_MatchesTheEmbeddedTextAndIsStable(t *testing.T) {
	l := NewLauncherWithLookPath(nil)
	j2, err := l.JudgmentInstructionSHA256(core.JudgmentJ2)
	if err != nil {
		t.Fatal(err)
	}
	text, err := Instructions(core.JudgmentJ2)
	if err != nil {
		t.Fatal(err)
	}
	if j2 != sha256Hex(text) || len(j2) != 64 {
		t.Fatalf("j2 hash = %q", j2)
	}
	if again, _ := l.JudgmentInstructionSHA256(core.JudgmentJ2); again != j2 {
		t.Fatal("the hash is not stable")
	}
	if other, _ := l.JudgmentInstructionSHA256(core.JudgmentJ1); other == j2 {
		t.Fatal("different instructions have the same hash")
	}
	if _, err := l.JudgmentInstructionSHA256(core.JudgmentPoint("nope")); err == nil {
		t.Fatal("an unknown judgment point must fail")
	}
	chat, err := l.ChatInstructionSHA256()
	if err != nil {
		t.Fatal(err)
	}
	whole, err := chatSystemPrompt()
	if err != nil {
		t.Fatal(err)
	}
	chatOnly, _ := ChatInstructions()
	if chat != sha256Hex(whole) || chat == sha256Hex(chatOnly) || chat == j2 {
		t.Fatalf("chat hash = %q must be the hash of the whole prompt (chat.md + chat_requirements.md)", chat)
	}
}

// 実際のハッシュを core の記録の口へ渡すと、同じ指示では変更が並ばず、指示が変わった（別のハッシュ）ときだけ 1 件並ぶ。
func TestInstructionHash_FeedsTheChangeRecord(t *testing.T) {
	ws := t.TempDir()
	if _, err := core.Init(ws); err != nil {
		t.Fatal(err)
	}
	s, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	l := NewLauncherWithLookPath(nil)
	var h core.ChatInstructionHasher = l
	sha, err := h.ChatInstructionSHA256()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.RecordChatInstructions(ctx, "claude", sha); err != nil {
			t.Fatal(err)
		}
	}
	if cs, err := s.ListInstructionChanges(ctx); err != nil || len(cs) != 0 {
		t.Fatalf("changes = %+v, err = %v, want none for an unchanged instruction", cs, err)
	}
	if err := os.WriteFile(filepath.Join(ws, "CLAUDE.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordChatInstructions(ctx, "claude", sha); err != nil {
		t.Fatal(err)
	}
	other, _ := l.JudgmentInstructionSHA256(core.JudgmentJ2)
	if err := s.RecordChatInstructions(ctx, "claude", other); err != nil {
		t.Fatal(err)
	}
	cs, err := s.ListInstructionChanges(ctx)
	if err != nil || len(cs) != 2 || cs[0].Kind != core.InstructionKindUserDocument || cs[1].Kind != core.InstructionKindFlywheelUpdate {
		t.Fatalf("changes = %+v, err = %v", cs, err)
	}
}
