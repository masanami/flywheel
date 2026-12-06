package invoker

import (
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// Codex の経路は返った出力を型の全体で検査するので、core が緩めた型を渡していればそれを使う。
func TestCodexJudgmentSchemaPrefersTheLenientSchema(t *testing.T) {
	t.Parallel()
	in := core.JudgmentLaunchInput{OutputSchema: []byte("strict")}
	if got := string(codexJudgmentSchema(in)); got != "strict" {
		t.Errorf("schema = %s, want strict", got)
	}
	in.LenientOutputSchema = []byte("lenient")
	if got := string(codexJudgmentSchema(in)); got != "lenient" {
		t.Errorf("schema = %s, want lenient", got)
	}
}
