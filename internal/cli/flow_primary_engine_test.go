package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/flow"
)

var brokenAgentDeclarations = map[string]string{
	"truncated json":    `{"max_parallel_runs": `,
	"zero max parallel": `{"max_parallel_runs": 0}`,
	"unknown key":       `{"no_such_key": 1}`,
}

func writeAgentDeclaration(t *testing.T, ws, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", "agent.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// AC-8adf38a1: 宣言を読めないとき、--primary-engine を渡した flow start は通り、渡された値が主の AI になる。
// 渡さない直接の呼び出しは、いまどおり config_invalid。受け付けない値は使い方の誤り。宣言を読めるときは宣言の値。
func TestFlowStart_PrimaryEngineIsUsedOnlyWhenTheDeclarationIsUnreadable(t *testing.T) {
	t.Setenv(core.DelegatedRunEnvVar, "") // 後片付けで元の値へ戻すために先に置いてから外す
	if err := os.Unsetenv(core.DelegatedRunEnvVar); err != nil {
		t.Fatal(err)
	}
	var started []flow.Env
	old := flowStart
	flowStart = func(env flow.Env, _ flow.StartOptions) int { started = append(started, env); return 0 }
	t.Cleanup(func() { flowStart = old })
	start := func(ws string, extra ...string) (int, string) {
		args := append([]string{"flow", "start", "--workspace", ws, "--permission-mode", "auto", "--delegated-run", "R-1"}, extra...)
		var out, errb bytes.Buffer
		code := run(append(args, "ticket"), strings.NewReader(""), &out, &errb, defaultCommands())
		return code, errb.String()
	}
	for name, content := range brokenAgentDeclarations {
		t.Run(name, func(t *testing.T) {
			for _, engine := range []string{"claude", "codex"} {
				started = nil
				ws := flowWorkspaceDir(t)
				writeAgentDeclaration(t, ws, content)
				if code, errOut := start(ws, "--primary-engine", engine); code != 0 || len(started) != 1 || started[0].PrimaryEngine != engine {
					t.Errorf("engine %s: exit %d (%s), started %d with %+v; want a start with the given engine", engine, code, errOut, len(started), started)
				}
			}
			started = nil
			ws := flowWorkspaceDir(t)
			writeAgentDeclaration(t, ws, content)
			if code, errOut := start(ws); code == 0 || len(started) != 0 || !strings.Contains(errOut, "config_invalid") {
				t.Errorf("without the flag: exit %d (%s), started %d; want config_invalid and no start", code, errOut, len(started))
			}
		})
	}
	started = nil
	ws := flowWorkspaceDir(t)
	writeAgentDeclaration(t, ws, `{"primary_engine": "codex"}`)
	if code, errOut := start(ws, "--primary-engine", "claude"); code != 0 || len(started) != 1 || started[0].PrimaryEngine != "codex" {
		t.Errorf("readable declaration: exit %d (%s), started %+v; want the declared engine codex", code, errOut, started)
	}
	started = nil
	if code, errOut := start(ws, "--primary-engine", "gpt"); code == 0 || len(started) != 0 || !strings.Contains(errOut, "usage_error") {
		t.Errorf("invalid value: exit %d (%s), started %d; want usage_error and no start", code, errOut, len(started))
	}
}

// AC-8adf38a1: flow check も同じ。宣言を読めなくても、渡された主の AI で確かめが通る（codex なら Codex の版のフローを選ぶ）。
func TestFlowCheck_PrimaryEngineIsUsedOnlyWhenTheDeclarationIsUnreadable(t *testing.T) {
	// プラグインは試験用の偽物を PATH に置く（実環境に claude-harness がなくても通す）。
	t.Setenv("PATH", fakeFlowPlugin(t, "5.3.0")+string(os.PathListSeparator)+os.Getenv("PATH"))
	check := func(ws string, extra ...string) (int, string, string) {
		args := append([]string{"flow", "check", "--workspace", ws, "--json"}, extra...)
		var out, errb bytes.Buffer
		code := run(append(args, "impl"), strings.NewReader(""), &out, &errb, defaultCommands())
		return code, out.String(), errb.String()
	}
	checkedName := func(t *testing.T, engine string, ws string) string {
		t.Helper()
		code, out, errOut := check(ws, "--primary-engine", engine)
		var doc struct {
			Definitions []struct {
				SHA256 string `json:"sha256"`
				OK     bool   `json:"ok"`
			} `json:"definitions"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || len(doc.Definitions) != 1 || !doc.Definitions[0].OK {
			t.Fatalf("engine %s: exit %d, stdout %q, stderr %q, err %v; want a passing check", engine, code, out, errOut, err)
		}
		return doc.Definitions[0].SHA256
	}
	for name, content := range brokenAgentDeclarations {
		t.Run(name, func(t *testing.T) {
			ws := flowWorkspaceDir(t)
			writeAgentDeclaration(t, ws, content)
			if _, _, errOut := check(ws); !strings.Contains(errOut, "config_invalid") {
				t.Errorf("without the flag: stderr %q, want config_invalid", errOut)
			}
			// 基準: 宣言を読める（主の AI を宣言した）ワークスペースで選ばれる定義の hash。
			want := map[string]string{}
			for _, engine := range []string{"claude", "codex"} {
				ref := flowWorkspaceDir(t)
				writeAgentDeclaration(t, ref, `{"primary_engine": "`+engine+`"}`)
				code, out, errOut := check(ref)
				var doc struct {
					Definitions []struct {
						SHA256 string `json:"sha256"`
					} `json:"definitions"`
				}
				if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || len(doc.Definitions) != 1 || doc.Definitions[0].SHA256 == "" {
					t.Fatalf("reference %s: exit %d, stdout %q, stderr %q, err %v", engine, code, out, errOut, err)
				}
				want[engine] = doc.Definitions[0].SHA256
			}
			if want["claude"] == want["codex"] {
				t.Fatalf("the claude and codex definitions of impl have the same hash %q", want["claude"])
			}
			for _, engine := range []string{"claude", "codex"} {
				if got := checkedName(t, engine, ws); got != want[engine] {
					t.Errorf("%s: checked definition %q, want the %s one %q", engine, got, engine, want[engine])
				}
			}
		})
	}
	ws := flowWorkspaceDir(t)
	if code, _, errOut := check(ws, "--primary-engine", "gpt"); code == 0 || !strings.Contains(errOut, "usage_error") {
		t.Errorf("invalid value: exit %d (%s), want usage_error", code, errOut)
	}
}
