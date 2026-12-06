package invoker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/adapters/codex"
	"github.com/masanami/flywheel/internal/core"
)

func TestCodexJudgmentIncompleteUsageAndInvalidOutput(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want core.RunResult
	}{
		{"incomplete", core.RunResultErrored},
		{"invalid", core.RunResultInvalidOutput},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := newWorkspace(t)
			t.Setenv("JUDGMENT_TEST_MODE", tc.mode)
			bin := filepath.Join(dir, "codex")
			script := `#!/bin/sh
set -eu
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r config
printf '%s\n' '{"id":2,"result":{"config":{"mcp_servers":{}}}}'
read -r thread
printf '%s\n' '{"id":3,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol","sandbox":{"type":"readOnly","networkAccess":false},"approvalPolicy":"never"}}'
read -r turn
printf '%s\n' '{"id":4,"result":{"turn":{"id":"test-turn","status":"inProgress"}}}'
printf '%s\n' '{"method":"thread/tokenUsage/updated","params":{"threadId":"thread-test","turnId":"test-turn","tokenUsage":{"total":{"inputTokens":1000,"outputTokens":100,"totalTokens":1100}}}}'
if test "$JUDGMENT_TEST_MODE" = incomplete; then exit 0; fi
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"test-turn","item":{"type":"agentMessage","text":"{}","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-test","turn":{"id":"test-turn","status":"completed"}}}'
read -r finish
`
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			l := NewLauncherWithLookPath(func(string) (string, error) { return bin, nil })
			in := baseLaunchInput(t, dir)
			in.TimeoutSec = 60 // 既定の 5 秒は負荷（-race・並列）で足りなくなる
			in.OutputSchema = []byte(`{"type":"object","properties":{"outcome":{"type":"string"}},"required":["outcome"],"additionalProperties":false}`)
			out, err := l.invokeCodexJudgment(context.Background(), in)
			if err != nil || out.Result != tc.want {
				t.Fatalf("result: %+v %v", out, err)
			}
			var meta codex.RunResult
			if err := json.Unmarshal([]byte(out.ProviderUsage), &meta); err != nil || meta.Estimate == nil || meta.Estimate.USD == nil || meta.Usage == nil {
				t.Fatalf("raw usage lost: %+v %v", meta, err)
			}
			if tc.mode == "incomplete" {
				if out.EstimatedCostUSD != nil || meta.TurnCompleted || meta.UsageBaseline() != nil {
					t.Fatalf("partial cost treated as final: %+v", out)
				}
			} else if out.EstimatedCostUSD == nil || !meta.TurnCompleted || *out.EstimatedCostUSD != 0.003 {
				t.Fatalf("invalid output lost completed cost: %+v", out)
			}
		})
	}
}

// Codex で呼ぶ判断点は、標準入力の先頭に実行環境の注記（読むにはシェルの読み取りコマンドを使う・Read などの名前の道具は無い）が付き、
// 道具の呼び出しの集計が結果に入り、実行の記録（stdout.jsonl）には道具の種類と結果だけが残る（コマンドの文字列・出力は残らない）。
func TestCodexJudgmentTellsHowToReadAndRecordsToolCalls(t *testing.T) {
	dir := newWorkspace(t)
	bin := filepath.Join(dir, "codex")
	script := `#!/bin/sh
set -eu
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r config
printf '%s\n' '{"id":2,"result":{"config":{"mcp_servers":{}}}}'
read -r thread
printf '%s\n' '{"id":3,"result":{"thread":{"id":"thread-test"},"model":"gpt-6.2-sol","sandbox":{"type":"readOnly","networkAccess":false},"approvalPolicy":"never"}}'
read -r turn
printf '%s\n' '{"id":4,"result":{"turn":{"id":"test-turn","status":"inProgress"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"test-turn","item":{"type":"commandExecution","status":"completed","exitCode":0,"command":"cat docs/SECRET-PATH.md","aggregatedOutput":"SECRET-BODY"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"test-turn","item":{"type":"mcpToolCall","status":"completed","tool":"list_mcp_resources"}}}'
printf '%s\n' '{"method":"item/completed","params":{"threadId":"thread-test","turnId":"test-turn","item":{"type":"agentMessage","text":"{}","phase":"final_answer"}}}'
printf '%s\n' '{"method":"turn/completed","params":{"threadId":"thread-test","turn":{"id":"test-turn","status":"completed"}}}'
read -r finish
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	l := NewLauncherWithLookPath(func(string) (string, error) { return bin, nil })
	in := baseLaunchInput(t, dir)
	in.TimeoutSec = 60 // 既定の 5 秒は負荷（-race・並列）で足りなくなる
	in.Judgment = core.JudgmentSV
	in.Sections = []core.JudgmentDataSection{{Label: "止まり方と保留の問い", Content: "止まり方: rework_limit"}}
	in.OutputSchema = []byte(`{"type":"object"}`)
	out, err := l.invokeCodexJudgment(context.Background(), in)
	if err != nil || out.Result != core.RunResultSucceeded {
		t.Fatalf("result: %+v %v", out, err)
	}
	if want := (core.JudgmentToolCalls{Commands: 1, Other: 1}); out.ToolCalls == nil || *out.ToolCalls != want {
		t.Fatalf("tool calls = %+v, want %+v", out.ToolCalls, want)
	}
	stdin, err := os.ReadFile(filepath.Join(in.RunDir, "stdin.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(stdin), "【実行環境の注記】") || !strings.Contains(string(stdin), "cat・sed -n") || !strings.Contains(string(stdin), "Read・Grep・Glob という") || !strings.Contains(string(stdin), "# 判断点: 想定外の止まりへの対処") {
		t.Errorf("stdin lacks the engine note before the instructions: %.400s", stdin)
	}
	log, err := os.ReadFile(filepath.Join(in.RunDir, "stdout.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), `"type":"commandExecution"`) || !strings.Contains(string(log), `"type":"mcpToolCall"`) {
		t.Errorf("the run log lacks the tool calls: %s", log)
	}
	if strings.Contains(string(log), "SECRET") || strings.Contains(string(log), "list_mcp_resources") {
		t.Errorf("the run log kept tool arguments or results: %s", log)
	}
	usage, err := os.ReadFile(filepath.Join(in.RunDir, "provider-usage.json"))
	if err != nil || !strings.Contains(string(usage), `"tools":{"commands":1,"other":1,"failed":0,"declined":0}`) {
		t.Errorf("provider-usage.json lacks the tool summary: %s %v", usage, err)
	}
}

// 指示文を持たない互換の経路（Sections が空）では、注記を付けず、標準入力をそのまま渡す。
func TestBuildCodexJudgmentStdinLeavesTheCompatibilityPathAlone(t *testing.T) {
	t.Parallel()
	got, err := buildCodexJudgmentStdin(core.JudgmentLaunchInput{Stdin: []byte("hello")})
	if err != nil || string(got) != "hello" {
		t.Errorf("stdin = %q, %v", got, err)
	}
}

// 作業ディレクトリが別に渡る呼び出し（J5 の PR の head の一時のディレクトリ）では、注記が作業ディレクトリをワークスペースの根と断言しない。
func TestCodexToolNoteDoesNotCallAnExtractedWorkDirTheWorkspaceRoot(t *testing.T) {
	t.Parallel()
	if note := codexToolNote(""); !strings.Contains(note, "区画が別に述べない限り、ワークスペースの根") {
		t.Errorf("default note: %s", note)
	}
	note := codexToolNote("/tmp/head")
	if strings.Contains(note, "区画が別に述べない限り") || !strings.Contains(note, "ワークスペースの根とは限らず") {
		t.Errorf("work dir note: %s", note)
	}
}
