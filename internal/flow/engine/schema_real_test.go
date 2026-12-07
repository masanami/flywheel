package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/adapters/codex"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 同梱のフローの llm ステップが使う出力の型のすべてを、実物の claude と Codex に 1 回ずつ通し、API が型を
// 断らないことと、返った出力が型どおりに読めることだけを確かめる（中身は見ない）。ワークスペースの上書きで
// 実行の主体は変わりうるので、型ごとに両方へ通す。費用と認証が要るので既定では動かさない。make schema-real で回す。
func TestRealOutputSchemas(t *testing.T) {
	if os.Getenv("FLYWHEEL_SCHEMA_REAL_TEST") != "1" {
		t.Skip("opt-in authenticated claude/Codex test (make schema-real)")
	}
	t.Setenv("PATH", os.Getenv("FLYWHEEL_SCHEMA_REAL_PATH"))
	model := os.Getenv("FLYWHEEL_SCHEMA_REAL_CLAUDE_MODEL")
	if model == "" {
		model = "haiku"
	}
	claudeBin, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	codexBin, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range bundledLLMSchemas(t) {
		name := filepath.Base(path)
		sch, err := workflow.LoadOutputSchema(path)
		if err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		prompt := "これは出力の型の受け付けを確かめる呼び出しです。道具を使わず、ファイルも読まずに、次の JSON Schema の条件" +
			"（if/then・allOf を含む）をすべて満たす最小の値を 1 つ返してください。文字列は x、配列は許される最小の件数にします。\n" + string(original)

		t.Run("claude/"+name, func(t *testing.T) {
			t.Parallel()
			arg, err := claudeSchemaArg(path)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, claudeBin, "-p", "--output-format", "json", "--json-schema", arg,
				"--model", model, "--max-budget-usd", "1", "--setting-sources", "project")
			cmd.Dir = t.TempDir()
			var stderr bytes.Buffer
			cmd.Stdin, cmd.Stderr = bytes.NewReader([]byte(prompt)), &stderr
			out, runErr := cmd.Output()
			env := parseEnvelope(out)
			if runErr != nil || env == nil || env.isError || env.subtype != "success" {
				t.Fatalf("claude failed: %v%s\n%s", runErr, envelopeSummary(env), stderr.String())
			}
			// claude の出力は、渡した型（写した後）で確かめる。
			wire, err := workflow.ParseOutputSchema("/wire/"+name, []byte(arg))
			if err != nil {
				t.Fatal(err)
			}
			checkRealStepOutput(t, wire, env.structured)
		})

		t.Run("codex/"+name, func(t *testing.T) {
			t.Parallel()
			arg, err := codexSchemaArg(path)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			prices, err := codex.LoadPrices("")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			c, err := codex.Start(codexBin, dir, nil, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			r, err := c.Run(ctx, codex.RunOptions{ThreadParams: codex.ReadOnlyThreadParams(dir), Prompt: prompt,
				Schema: json.RawMessage(arg), Prices: prices, BudgetUSD: 1})
			if err != nil {
				t.Fatalf("codex failed: %v", err)
			}
			checkRealStepOutput(t, sch, []byte(r.Text))
		})
	}
}

// bundledLLMSchemas は同梱のフローの定義の llm ステップが指す出力の型のファイルを、重複なく返す。
func bundledLLMSchemas(t *testing.T) []string {
	t.Helper()
	dir := bundledWorkflowDir(t)
	defs, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	seen := map[string]bool{}
	for _, def := range defs {
		wf, err := workflow.Load(def)
		if err != nil {
			t.Fatalf("%s: %v", def, err)
		}
		for _, s := range wf.Steps {
			if s.Kind != "llm" {
				continue
			}
			if p := filepath.Join(wf.Dir, s.Output); !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("no llm output schema found in the bundled workflows")
	}
	return out
}

func checkRealStepOutput(t *testing.T, sch *workflow.OutputSchema, raw []byte) {
	t.Helper()
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("output is not JSON: %v: %s", err, raw)
	}
	if err := sch.Validate(v); err != nil {
		t.Fatalf("output does not match the schema: %v: %s", err, raw)
	}
}
