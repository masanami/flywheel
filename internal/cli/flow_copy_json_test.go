package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// flow copy --json と、list・show に足した欄が cli を通って届く。標準出力は JSON 1 つで、--json が無ければ絶対パスの 1 行のまま。
// 中身は internal/flow の試験が持つ。
func TestFlowCopyJSONAndAddedFieldsThroughTheCLI(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	home := t.TempDir()
	env := flowChildEnv(fakeFlowPlugin(t, "5.3.0"), "HOME="+home, "XDG_CACHE_HOME="+filepath.Join(home, "cache"))

	out, errOut, code := runFlowChild(t, env, ws, "copy", "merge-to-default", "--json", "--workspace", ws)
	var res struct {
		Name          string `json:"name"`
		DisplayName   string `json:"display_name"`
		Path          string `json:"path"`
		PromptsCopied int    `json:"prompts_copied"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || code != 0 {
		t.Fatalf("copy --json: exit %d %v\n%s\n%s", code, err, out, errOut)
	}
	if res.Name != "merge-to-default-copy" || res.DisplayName != "merge-to-default のコピー" || res.Path != filepath.Join(ws, ".flywheel", "flows", "merge-to-default-copy") || res.PromptsCopied == 0 {
		t.Errorf("copy --json = %+v", res)
	}

	out, _, code = runFlowChild(t, env, ws, "copy", "merge-to-default", "--workspace", ws)
	if code != 0 || out != filepath.Join(ws, ".flywheel", "flows", "merge-to-default-copy-2")+"\n" {
		t.Errorf("copy without --json: exit %d out %q", code, out)
	}

	out, errOut, code = runFlowChild(t, env, ws, "list", "--json", "--workspace", ws)
	var list struct {
		Flows []struct {
			Name     string  `json:"name"`
			Purpose  *string `json:"purpose"`
			Engine   *string `json:"engine"`
			Readable bool    `json:"readable"`
		} `json:"flows"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil || code != 0 {
		t.Fatalf("list: exit %d %v\n%s\n%s", code, err, out, errOut)
	}
	foundCopy := false
	for _, f := range list.Flows {
		if f.Name == "merge-to-default-copy" {
			foundCopy = true
			if f.Purpose == nil || *f.Purpose != "promote" || f.Engine == nil || !f.Readable {
				t.Errorf("merge-to-default-copy = %+v", f)
			}
		}
	}
	if !foundCopy {
		t.Fatalf("list has no merge-to-default-copy:\n%s", out)
	}

	out, errOut, code = runFlowChild(t, env, ws, "show", "impl-heavy", "--json", "--workspace", ws)
	var show struct {
		Steps []struct {
			ID        string   `json:"id"`
			BudgetUSD *float64 `json:"budget_usd"`
			Timeout   *string  `json:"timeout"`
		} `json:"steps"`
	}
	if err := json.Unmarshal([]byte(out), &show); err != nil || code != 0 {
		t.Fatalf("show: exit %d %v\n%s\n%s", code, err, out, errOut)
	}
	foundImplement := false
	for _, s := range show.Steps {
		if s.ID == "implement" {
			foundImplement = true
			if s.BudgetUSD == nil || *s.BudgetUSD != 15 || s.Timeout == nil || !strings.HasPrefix(*s.Timeout, "2h30m") {
				t.Errorf("implement = %+v", s)
			}
		}
	}
	if !foundImplement {
		t.Fatalf("show impl-heavy has no implement step:\n%s", out)
	}
}
