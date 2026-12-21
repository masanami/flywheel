package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// composedOwnerNoteGolden は、core が組み立てる owner_note の形の固定した見本（internal/flow/testdata/owner-note-composed.txt）。
// flow は core を import できないので、flow の試験（TestComposedOwnerNoteReachesTheFixSteps）はこの見本を owner_note の入力にして、
// 衝突を直すステップと検査の失敗を直すステップの入力に届くことを確かめる。FLYWHEEL_UPDATE_GOLDEN=1 で書き直す。
func TestOwnerNote_TheComposedShapeMatchesTheGoldenTheFlowTestsUse(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC)
	items := []ownerNoteItem{
		{ref: "H-3", raisedAt: at, answeredAt: at.Add(time.Hour), option: "保留への回答", answer: "衝突は main の版を採る。\n\"quote\" と 'quote' と `cmd` はそのまま扱う", ownerRoute: true,
			question: "統合先からマージ先へ上げる依頼が終わった。\nログ: version.txt が衝突した", source: "答えた者: alice・経路: cli・本人確認: tty_confirm"},
		{ref: "OP-7", raisedAt: at.Add(2 * time.Hour), answeredAt: at.Add(3 * time.Hour), option: "回答を付けて上げ直す", answer: "テストの期待値は変えず、実装を直す", ownerRoute: true,
			question: "上げる依頼が、main に入れる前の検査が落ちたまま終わりました（失敗の識別: promotion_gate_red）。", source: "答えた者: alice・経路: cli・本人確認: tty_confirm"},
	}
	got, err := renderOwnerNote(items)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("..", "flow", "testdata", "owner-note-composed.txt")
	if os.Getenv("FLYWHEEL_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("the composed owner_note differs from %s (rerun with FLYWHEEL_UPDATE_GOLDEN=1 to rewrite it):\n%s", path, got)
	}
}
