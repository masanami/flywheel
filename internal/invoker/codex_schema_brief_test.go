package invoker

import (
	"strings"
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

func TestBuildArgs_UsesLenientSchemaWhenGiven(t *testing.T) {
	in := core.JudgmentLaunchInput{SessionID: "s", OutputSchema: []byte(`{"type":"object","title":"strict"}`), LenientOutputSchema: []byte(`{"type":"object","title":"lenient"}`)}
	args := buildArgs(in)
	for i, a := range args {
		if a == "--json-schema" {
			if !strings.Contains(args[i+1], "lenient") || strings.Contains(args[i+1], "strict") {
				t.Fatalf("schema = %s", args[i+1])
			}
			return
		}
	}
	t.Fatal("no --json-schema")
}
