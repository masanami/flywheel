package cli

import (
	"bytes"
	"strings"
	"testing"
)

func runFenceHook(t *testing.T, input string, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(append([]string{"flow", "__codex-fence"}, args...), strings.NewReader(input), &out, &errb)
	if out.Len() != 0 {
		t.Errorf("fence hook wrote to stdout: %q", out.String())
	}
	return code, errb.String()
}

// フックの入口は、委譲の子の環境（フックは子の環境で動く）でも使え、止めるときは終了コード 2 と理由を stderr に出す。
func TestCodexFenceHookExitCodes(t *testing.T) {
	t.Setenv("FLYWHEEL_DELEGATED_RUN", "R-1")
	push := `{"tool_input":{"command":"git push origin main"}}`
	merge := `{"tool_input":{"command":"gh pr merge 3 --squash"}}`
	ok := `{"tool_input":{"command":"git push -u origin feature/x"}}`
	for _, c := range []struct {
		name, input string
		args        []string
		want        int
	}{
		{"push", push, nil, 2},
		{"merge", merge, nil, 2},
		{"merge allowed", merge, []string{"--allow-merge"}, 0},
		{"push stays denied when merge is allowed", push, []string{"--allow-merge"}, 2},
		{"work branch", ok, nil, 0},
		{"declared default branch", `{"tool_input":{"command":"git push origin trunk"}}`, []string{"--default-branch", "trunk"}, 2},
		{"unreadable input", "garbage", nil, 2},
		{"unknown argument", ok, []string{"--bogus"}, 2},
		{"missing value", ok, []string{"--default-branch"}, 2},
	} {
		code, errText := runFenceHook(t, c.input, c.args...)
		if code != c.want {
			t.Errorf("%s: exit %d, want %d (%s)", c.name, code, c.want, errText)
		}
		if c.want == 2 && strings.TrimSpace(errText) == "" {
			t.Errorf("%s: no reason on stderr", c.name)
		}
	}
}
