package invoker

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/masanami/flywheel/internal/core"
)

// core が claude・Codex へ渡す出力の型のすべてを実物に 1 回ずつ通し、API が型を断らないことと、返った出力が
// 型どおりに読めることだけを確かめる（中身は見ない）。費用と認証が要るので既定では動かさない。make schema-real で回す。
// フローの定義の出力の型は internal/flow/engine の同じ名前の試験が確かめる。
func TestRealOutputSchemas(t *testing.T) {
	if os.Getenv("FLYWHEEL_SCHEMA_REAL_TEST") != "1" {
		t.Skip("opt-in authenticated claude/Codex test (make schema-real)")
	}
	t.Setenv("PATH", os.Getenv("FLYWHEEL_SCHEMA_REAL_PATH"))
	t.Setenv("ANTHROPIC_MODEL", realSchemaClaudeModel())
	claudeBin, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Fatal(err)
	}
	l := NewLauncherWithLookPath(exec.LookPath)
	for _, s := range core.OutputSchemas() {
		input := func(t *testing.T) core.JudgmentLaunchInput {
			in := baseLaunchInput(t, t.TempDir())
			in.SessionID = realSchemaSessionID(t)
			in.Judgment = s.Judgment
			in.OutputSchema = s.Schema
			in.SettingSources = "project"
			in.TimeoutSec = 300
			in.Stdin = []byte("これは出力の型の受け付けを確かめる呼び出しです。道具を使わず、ファイルも読まずに、次の JSON Schema の条件" +
				"（if/then を含む）をすべて満たす最小の値を 1 つ返してください。文字列は x、配列は許される最小の件数にします。\n" + string(s.Schema))
			return in
		}
		t.Run("claude/"+s.Name, func(t *testing.T) {
			t.Parallel()
			in := input(t)
			var out core.JudgmentLaunchOutput
			if s.Judgment == "" {
				// 委譲の報告: 引数は本番の組み立て。標準入力は作業の指示文でなく固定の問いにする。
				args := buildDelegateArgs(core.DelegateLaunchInput{SessionID: in.SessionID, OutputSchema: s.Schema,
					MaxBudgetUSD: in.MaxBudgetUSD, PermissionMode: "default", DefaultBranch: "main"})
				out = finishClaudeRun(context.Background(), claudeBin, in.Workspace, in.Workspace, in.RunDir, args,
					in.Stdin, 300*time.Second, withoutDelegatedMarker(os.Environ()), false)
			} else {
				var err error
				if out, err = l.InvokeJudgment(context.Background(), in); err != nil {
					t.Fatal(err)
				}
			}
			// claude の出力は、渡した型（写した後）で確かめる。
			checkRealOutput(t, []byte(claudeWireSchema(s.Schema)), out)
		})
		t.Run("codex/"+s.Name, func(t *testing.T) {
			t.Parallel()
			out, err := l.invokeCodexJudgment(context.Background(), input(t))
			if err != nil {
				t.Fatal(err)
			}
			checkRealOutput(t, s.Schema, out)
		})
	}
}

// realSchemaClaudeModel は実物の試験で使う claude のモデル。型の受け付けだけを見るので、既定は安いモデルにする。
func realSchemaClaudeModel() string {
	if m := os.Getenv("FLYWHEEL_SCHEMA_REAL_CLAUDE_MODEL"); m != "" {
		return m
	}
	return "haiku"
}

// realSchemaSessionID は起動ごとに違うセッションの UUID を作る（claude は使用済みの ID を断る）。
func realSchemaSessionID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// checkRealOutput は起動が成功し（型の拒否はここで落ちる）、出力が schema どおりに読めることを確かめる。
func checkRealOutput(t *testing.T, schema []byte, out core.JudgmentLaunchOutput) {
	t.Helper()
	if out.Result != core.RunResultSucceeded {
		t.Fatalf("result = %s: %s", out.Result, out.ErrorSummary)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("https://flywheel.invalid/output.json", doc); err != nil {
		t.Fatal(err)
	}
	compiled, err := c.Compile("https://flywheel.invalid/output.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(out.StructuredOutput))
	if err != nil {
		t.Fatalf("output is not JSON: %v: %s", err, out.StructuredOutput)
	}
	if err := compiled.Validate(v); err != nil {
		t.Fatalf("output does not match the schema: %v: %s", err, out.StructuredOutput)
	}
}
