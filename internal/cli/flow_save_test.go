package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runFlowChildStdin は runFlowChild に標準入力を渡す。
func runFlowChildStdin(t *testing.T, env []string, dir, stdin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"flow"}, args...)...)
	cmd.Env, cmd.Dir, cmd.Stdin = env, dir, strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errb.String(), code
}

// flow save が cli を通って届く: 標準入力の JSON でフォルダーの形のフローのプロンプトを直し、flow show の definition_version を
// 読んだバージョンとして渡す。違うバージョン・知らない欄は、何も書かずに断る（終了コード 6・4）。中身は internal/flow の試験が持つ。
func TestFlowSaveThroughTheCLI(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	home := t.TempDir()
	env := flowChildEnv(fakeFlowPlugin(t, "5.3.0"), "HOME="+home, "XDG_CACHE_HOME="+filepath.Join(home, "cache"))

	if _, errOut, code := runFlowChild(t, env, ws, "copy", "reflect", "--name", "mine", "--workspace", ws); code != 0 {
		t.Fatalf("copy: exit %d\n%s", code, errOut)
	}
	out, errOut, code := runFlowChild(t, env, ws, "show", "mine", "--workspace", ws)
	var show struct {
		Version string `json:"definition_version"`
		Steps   []struct {
			ID     string `json:"id"`
			Prompt *struct {
				Path string `json:"path"`
			} `json:"prompt"`
		} `json:"steps"`
	}
	if err := json.Unmarshal([]byte(out), &show); err != nil || code != 0 || show.Version == "" {
		t.Fatalf("show: exit %d %v\n%s\n%s", code, err, out, errOut)
	}
	var step, promptPath string
	for _, s := range show.Steps {
		if s.Prompt != nil {
			step, promptPath = s.ID, s.Prompt.Path
			break
		}
	}
	if step == "" {
		t.Fatalf("no llm step in the copy:\n%s", out)
	}
	body := func(version string) string {
		b, _ := json.Marshal(map[string]any{"version": version, "steps": map[string]any{step: map[string]any{"prompt": "CLI で直した\n"}}})
		return string(b)
	}
	file := filepath.Join(ws, ".flywheel", "flows", "mine", filepath.FromSlash(promptPath))
	before, _ := os.ReadFile(file)

	if _, _, code := runFlowChildStdin(t, env, ws, body("stale"), "save", "mine", "--workspace", ws); code != 6 {
		t.Errorf("a stale version: exit %d, want 6", code)
	}
	if _, _, code := runFlowChildStdin(t, env, ws, `{"version":"x","extra":1}`, "save", "mine", "--workspace", ws); code != 4 {
		t.Errorf("an unknown field: exit %d, want 4", code)
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Fatal("a refused save wrote the prompt")
	}

	out, errOut, code = runFlowChildStdin(t, env, ws, body(show.Version), "save", "mine", "--workspace", ws)
	var res struct {
		Unchanged bool   `json:"unchanged"`
		Version   string `json:"version"`
		Changes   []struct {
			Item string `json:"item"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || code != 0 {
		t.Fatalf("save: exit %d %v\n%s\n%s", code, err, out, errOut)
	}
	if got, _ := os.ReadFile(file); string(got) != "CLI で直した\n" || res.Unchanged || res.Version == show.Version || len(res.Changes) == 0 || res.Changes[0].Item != step+".prompt" {
		t.Errorf("prompt = %q, result = %+v", got, res)
	}
}
