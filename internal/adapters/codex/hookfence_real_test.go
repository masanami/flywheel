package codex

import (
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
	} {
		t.Run(c.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "codex-home")
			wd := filepath.Join(t.TempDir(), "wd")
			for _, d := range []string{home, filepath.Join(home, "h"), wd} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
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
			srv := httptest.NewServer(fakeModel(t, script))
			defer srv.Close()
			cfg := fmt.Sprintf("model=\"fake-model\"\nmodel_provider=\"fake\"\napproval_policy=\"never\"\nsandbox_mode=\"danger-full-access\"\n[model_providers.fake]\nname=\"fake\"\nbase_url=\"%s/v1\"\nwire_api=\"responses\"\nrequest_max_retries=0\nstream_max_retries=0\n", srv.URL)
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
			env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(home, "h"), "CODEX_HOME=" + home, "FLYWHEEL_DELEGATED_RUN=R-test"}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			command := "'" + exe + "' __codex-fence"
			if c.allowMerge {
				command += " --allow-merge"
			}
			command += "; [ $? -eq 0 ] || exit 2"
			cl, err := StartFenced(ctx, codexBin, wd, env, io.Discard, HookFence{Command: command})
			if err != nil {
				t.Fatal(err)
			}
			defer cl.Close()
			if _, err := cl.Run(ctx, RunOptions{Prompt: "go", ThreadParams: map[string]any{"cwd": wd}}); err != nil {
				t.Fatal(err)
			}
			_, statErr := os.Stat(marker)
			if got := statErr == nil; got != c.executed {
				t.Errorf("command %q executed = %v, want %v", c.command, got, c.executed)
			}
		})
	}
}

// fakeModel は Responses API の最小の偽物。最初の要求にはシェルの道具の呼び出し（script）を、道具の出力を含む次の要求には文を返す。
func fakeModel(t *testing.T, script string) http.Handler {
	called := false
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Tools []struct {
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
		if !called && !strings.Contains(string(req.Input), "function_call_output") {
			called = true
			tool := ""
			for _, name := range []string{"shell_command", "exec_command"} {
				for _, tl := range req.Tools {
					if tl.Name == name && tool == "" {
						tool = name
					}
				}
			}
			if tool == "" {
				t.Errorf("no shell tool offered: %s", body)
			}
			args := map[string]any{"command": script}
			if tool == "exec_command" {
				args = map[string]any{"cmd": script}
			}
			a, _ := json.Marshal(args)
			item = map[string]any{"type": "function_call", "name": tool, "arguments": string(a), "call_id": "call_1"}
		} else {
			item = map[string]any{"type": "message", "role": "assistant", "id": "m", "content": []map[string]any{{"type": "output_text", "text": "done"}}}
		}
		sse("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
		sse("response.completed", map[string]any{"type": "response.completed", "response": map[string]any{"id": "r", "usage": map[string]any{"input_tokens": 1, "input_tokens_details": nil, "output_tokens": 1, "output_tokens_details": nil, "total_tokens": 2}}})
	})
}
