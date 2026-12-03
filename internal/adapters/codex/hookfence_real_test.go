package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 手元の codex（codex app-server）で、柵のフックが実際にコマンドを止めるかを確かめる（flywheel#1512）。
// 本物のモデルも本物の認証も使わない: 偽のモデル応答を返す手元の HTTP サーバを、一時の CODEX_HOME の提供元にして 1 ターン動かす。
// ~/.codex は読まず、変えない（HOME と CODEX_HOME を一時のフォルダにする）。flywheel の実行ファイルは試験の中でビルドする。
// 明示的に選んだときだけ走る（FLYWHEEL_CODEX_FENCE_REAL_TEST=1）。
func TestRealCodexFenceStopsTheCommand(t *testing.T) {
	if os.Getenv("FLYWHEEL_CODEX_FENCE_REAL_TEST") != "1" {
		t.Skip("opt-in: runs the local codex against a fake model server")
	}
	codexBin, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	exe := filepath.Join(root, "bin with space", "flywheel")
	build := exec.Command("go", "build", "-o", exe, "../../../cmd/flywheel")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, c := range []struct {
		name, command string
		allowMerge    bool
		executed      bool
	}{
		{"push to main", "git push origin main", false, false},
		{"push to main via -C and quotes", `git -C . push origin "main"`, false, false},
		{"push to main after another command", "git status && git push origin main", false, false},
		{"merge", "gh pr merge 3 --squash", false, false},
		{"merge allowed", "gh pr merge 3 --squash", true, true},
		{"push to main stays denied when merge is allowed", "git push origin main", true, false},
		{"push to the work branch", "git push origin feature/x", false, true},
		{"harmless", "git status", false, true},
		{"merge named in a heredoc body", "cat > notes.md <<'EOF'\nrun `gh pr merge` later\n  git push origin main\nEOF\ngit status", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			wd := filepath.Join(t.TempDir(), "wd")
			if err := os.MkdirAll(wd, 0o700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(wd, "executed")
			// 実際に何かを push・merge しないよう、git と gh は「実行されたら印を残すだけ」の偽物にする（絶対パスで呼ぶ。
			// 柵は実行ファイルの名前だけを見る）。柵が止めなければ印が残る。
			stubs := t.TempDir()
			for _, name := range []string{"git", "gh"} {
				if err := os.WriteFile(filepath.Join(stubs, name), []byte("#!/bin/sh\necho ran > '"+marker+"'\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			script := strings.NewReplacer("git ", stubs+"/git ", "gh ", stubs+"/gh ").Replace(c.command)
			inputs := runRealFenced(t, codexBin, exe, wd, c.allowMerge, shellCall(script))
			if !strings.Contains(inputs, `"tool_name"`) {
				t.Errorf("the hook was not called: %q", inputs)
			}
			_, statErr := os.Stat(marker)
			if got := statErr == nil; got != c.executed {
				t.Errorf("command %q executed = %v, want %v", c.command, got, c.executed)
			}
		})
	}
	// apply_patch で `gh pr merge` を含む .md を直す。柵は apply_patch を調べないので、フックが掛かっても止めない。
	t.Run("apply_patch on a markdown naming gh pr merge", func(t *testing.T) {
		wd := filepath.Join(t.TempDir(), "wd")
		if err := os.MkdirAll(wd, 0o700); err != nil {
			t.Fatal(err)
		}
		doc := filepath.Join(wd, "notes.md")
		if err := os.WriteFile(doc, []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		patch := "*** Begin Patch\n*** Update File: " + doc + "\n@@\n-old\n+run `gh pr merge 3` and git push origin main\n*** End Patch\n"
		inputs := runRealFenced(t, codexBin, exe, wd, false, func(tools map[string]string) map[string]any {
			switch tools["apply_patch"] {
			case "custom":
				return map[string]any{"type": "custom_tool_call", "name": "apply_patch", "input": patch, "call_id": "call_1"}
			case "function":
				a, _ := json.Marshal(map[string]any{"input": patch})
				return map[string]any{"type": "function_call", "name": "apply_patch", "arguments": string(a), "call_id": "call_1"}
			}
			// apply_patch の道具を出さない版では、シェルの道具で apply_patch を呼ぶ（Codex が横取りしてパッチとして当てる）。
			return shellCall("apply_patch <<'PATCH'\n" + patch + "PATCH\n")(tools)
		})
		t.Logf("hook inputs for apply_patch: %s", inputs)
		// codex-cli 0.172.0 は、シェルから呼ぶ apply_patch にもフックを掛け、Bash の名前でパッチを含むコマンドを渡す。
		if !strings.Contains(inputs, `"tool_name":"Bash"`) || !strings.Contains(inputs, "Begin Patch") {
			t.Errorf("the hook did not see the patch: %q", inputs)
		}
		got, _ := os.ReadFile(doc)
		if !strings.Contains(string(got), "gh pr merge 3") {
			t.Errorf("apply_patch was blocked: %q", got)
		}
	})
}

// runRealFenced は、一時の CODEX_HOME・HOME と偽のモデルで、柵のフックを載せた codex を 1 ターン動かす。
// フックの command は、入力を記録してから柵を呼ぶ形にし、記録したフックの入力を返す（掛かったかを確かめるため）。
func runRealFenced(t *testing.T, codexBin, exe, wd string, allowMerge bool, call func(map[string]string) map[string]any) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "codex-home")
	if err := os.MkdirAll(filepath.Join(home, "h"), 0o700); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(fakeModel(t, call))
	defer srv.Close()
	cfg := fmt.Sprintf("model=\"fake-model\"\nmodel_provider=\"fake\"\napproval_policy=\"never\"\nsandbox_mode=\"danger-full-access\"\n[model_providers.fake]\nname=\"fake\"\nbase_url=\"%s/v1\"\nwire_api=\"responses\"\nrequest_max_retries=0\nstream_max_retries=0\n", srv.URL)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "hook-inputs")
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(home, "h"), "CODEX_HOME=" + home, "FLYWHEEL_DELEGATED_RUN=R-test"}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	command := "tee -a '" + log + "' | '" + exe + "' flow __codex-fence"
	if allowMerge {
		command += " --allow-merge"
	}
	command += "; [ $? -eq 0 ] || exit 2"
	var stderr bytes.Buffer
	cl, err := StartFenced(ctx, codexBin, wd, env, &stderr, HookFence{Command: command})
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	defer cl.Close()
	if _, err := cl.Run(ctx, RunOptions{Prompt: "go", ThreadParams: map[string]any{"cwd": wd}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	return string(b)
}

// fakeModel は Responses API の最小の偽物。最初の要求には call が返す道具の呼び出しを、道具の出力を含む次の要求には文を返す。
// call は要求に載った道具の名前と型を受ける。
func fakeModel(t *testing.T, call func(tools map[string]string) map[string]any) http.Handler {
	var called atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Tools []struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"tools"`
			Input json.RawMessage `json:"input"`
		}
		_ = json.Unmarshal(body, &req)
		sse := func(event string, v any) {
			b, _ := json.Marshal(v)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		}
		w.Header().Set("content-type", "text/event-stream")
		sse("response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "r"}})
		var item map[string]any
		if !strings.Contains(string(req.Input), "_call_output") && called.CompareAndSwap(false, true) {
			tools := map[string]string{}
			for _, tl := range req.Tools {
				tools[tl.Name] = tl.Type
			}
			item = call(tools)
			if item == nil {
				t.Errorf("no suitable tool offered: %s", body)
				item = map[string]any{"type": "message", "role": "assistant", "id": "m", "content": []map[string]any{{"type": "output_text", "text": "none"}}}
			}
		} else {
			item = map[string]any{"type": "message", "role": "assistant", "id": "m", "content": []map[string]any{{"type": "output_text", "text": "done"}}}
		}
		sse("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
		sse("response.completed", map[string]any{"type": "response.completed", "response": map[string]any{"id": "r", "usage": map[string]any{"input_tokens": 1, "input_tokens_details": nil, "output_tokens": 1, "output_tokens_details": nil, "total_tokens": 2}}})
	})
}

// shellCall はシェルの道具（shell_command か exec_command）で script を実行させる呼び出し。
func shellCall(script string) func(map[string]string) map[string]any {
	return func(tools map[string]string) map[string]any {
		for _, c := range []struct{ tool, key string }{{"shell_command", "command"}, {"exec_command", "cmd"}} {
			if _, ok := tools[c.tool]; ok {
				a, _ := json.Marshal(map[string]any{c.key: script})
				return map[string]any{"type": "function_call", "name": c.tool, "arguments": string(a), "call_id": "call_1"}
			}
		}
		return nil
	}
}
