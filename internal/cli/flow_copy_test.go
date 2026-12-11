package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// flow copy が cli を通って届く: --name・--display-name が効き、標準出力はできたフォルダーの絶対パスの 1 行。
// 使えない名前・空の値は 0 でない終了コードで、標準出力に何も出さない。中身は internal/flow の試験が持つ。
func TestFlowCopyThroughTheCLI(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	env := flowChildEnv(fakeFlowPlugin(t, "5.3.0"))

	out, errOut, code := runFlowChild(t, env, ws, "copy", "reflect", "--workspace", ws)
	dir := filepath.Join(ws, ".flywheel", "flows", "reflect-copy")
	if code != 0 || out != dir+"\n" {
		t.Fatalf("copy: exit %d out %q err %q", code, out, errOut)
	}

	out, errOut, code = runFlowChild(t, env, ws, "copy", "reflect", "--name", "mine", "--display-name", "わたしの反映", "--workspace", ws)
	mine := filepath.Join(ws, ".flywheel", "flows", "mine")
	if code != 0 || out != mine+"\n" {
		t.Fatalf("copy --name: exit %d out %q err %q", code, out, errOut)
	}
	if b, err := os.ReadFile(filepath.Join(mine, "flow.json")); err != nil || !strings.Contains(string(b), `"display_name": "わたしの反映"`) {
		t.Errorf("flow.json: %v\n%s", err, b)
	}

	for _, args := range [][]string{
		{"copy", "reflect", "--name", "mine"},
		{"copy", "reflect", "--name="},
		{"copy", "reflect", "--display-name="},
		{"copy", "reflect", "--display-name", "わたしの反映"},
		{"copy", "no-such-flow"},
		{"copy"},
	} {
		out, errOut, code := runFlowChild(t, env, ws, append(args, "--workspace", ws)...)
		if code == 0 || out != "" || errOut == "" {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, out, errOut)
		}
		if strings.Contains(errOut, "指紋") {
			t.Errorf("%v: %s", args, errOut)
		}
	}
	entries, err := os.ReadDir(filepath.Join(ws, ".flywheel", "flows"))
	if err != nil || len(entries) != 2 {
		t.Errorf("flows/ = %v (%v), want the two copies only", entries, err)
	}

	var help, errb strings.Builder
	if code := run([]string{"flow", "copy", "--help"}, strings.NewReader(""), &help, &errb, defaultCommands()); code != 0 ||
		!strings.Contains(help.String(), "--display-name") || strings.Contains(help.String(), "指紋") {
		t.Errorf("flow copy --help: exit %d\n%s", code, help.String())
	}
}
