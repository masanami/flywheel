package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
)

// 同じビルドの update は、足した行を表示し、足せなかったワークスペースを標準エラーと --json の warnings に出す。
func TestAddUpdateGitignoreLines_ReportsAddedLinesAndWarnings(t *testing.T) {
	ok, broken := t.TempDir(), t.TempDir()
	for _, ws := range []string{ok, broken} {
		if _, err := core.Init(ws); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ok, ".flywheel", ".gitignore"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ignore := filepath.Join(broken, ".flywheel", ".gitignore")
	if err := os.Remove(ignore); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ignore, 0o755); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	var result view.UpdateResponse
	text := addUpdateGitignoreLines(context.Background(), Args{Stderr: &stderr}, []core.FleetWorkspace{{Path: broken}, {Path: ok}}, &result)
	if !strings.Contains(text, ok+" の .flywheel/.gitignore へ足した行: ") || !strings.Contains(text, "flow/") {
		t.Fatalf("text = %q", text)
	}
	if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], broken) || !strings.Contains(stderr.String(), "警告: "+result.Warnings[0]) {
		t.Fatalf("warnings = %v, stderr = %q", result.Warnings, stderr.String())
	}
}
