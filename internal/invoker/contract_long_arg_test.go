package invoker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 上げる依頼の開始の引数（--input owner_note=<文>）は、core が組み立てた文の長さの上限（internal/core の ownerNoteMaxBytes と同じ 48 KiB）まで、
// 実際の起動の道（シェルを介さない argv）で 1 バイトも切れずに子のコマンドへ届く。改行・引用符・日本語・`$` を含んでも壊れない。
// 上限を超えうる文は core が起動の前に断る（internal/core の owner_note の試験）ので、ここでは上限ちょうどの長さを確かめる。
func TestStartPassesAnOwnerNoteOfTheLimitIntactThroughTheRealLaunchPath(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "child.sh")
	// 受け取った --input の値を、2 つ目の引数のファイルへそのまま書き出す（シェルの組み込みだけを使う）。
	body := "#!/bin/sh\nprintf '%s' \"$2\" > \"$3\"\nprintf '{\"contract_version\":1,\"run_id\":\"r\",\"state\":\"running\",\"summary\":\"ok\"}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	const limit = 48 * 1024
	unit := "行\n\"引用\" '符' $HOME `cmd`\n"
	note := "owner_note=" + strings.Repeat(unit, limit/len(unit)+1)
	note = note[:len("owner_note=")+limit]
	for len(note) > 0 && note[len(note)-1]&0xC0 == 0x80 { // 日本語の途中で切らない
		note = note[:len(note)-1]
	}
	ws := t.TempDir()
	received := filepath.Join(ws, "received")
	out, err := NewLauncher().Start(context.Background(), core.ContractLaunchInput{
		Workspace: ws, WorkDir: ws, RunDir: filepath.Join(ws, "run"), TimeoutSec: 30,
		Command: []string{script, "--input", note, received},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Result != core.RunResultSucceeded || out.Status == nil {
		t.Fatalf("output = %+v, want a read status", out)
	}
	got, err := os.ReadFile(received)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != note {
		t.Fatalf("the child received %d bytes, want the %d bytes sent (the argument must arrive without being cut)", len(got), len(note))
	}
}
