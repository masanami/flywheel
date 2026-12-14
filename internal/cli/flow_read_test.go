package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// flow list と flow show が cli を通って届く: ストアの無いワークスペースで JSON を出して 0。無い名前・名前の無い show・
// ワークスペースでない場所は、0 でない終了コードで、標準出力に何も出さない。出力の中身は internal/flow の試験が持つ。
func TestFlowListAndShowThroughTheCLI(t *testing.T) {
	t.Parallel()
	ws := flowWorkspaceDir(t)
	home := t.TempDir() // システムの指示文の書き出し先（利用者のキャッシュの置き場）
	env := flowChildEnv(fakeFlowPlugin(t, "5.3.0"), "HOME="+home, "XDG_CACHE_HOME="+filepath.Join(home, "cache"))

	out, errOut, code := runFlowChild(t, env, ws, "list", "--json", "--workspace", ws)
	var list struct {
		Flows []struct {
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
		} `json:"flows"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil || code != 0 {
		t.Fatalf("list: exit %d %v\n%s\n%s", code, err, out, errOut)
	}
	names := map[string]string{}
	for _, f := range list.Flows {
		names[f.Name] = f.DisplayName
	}
	if names["impl"] != "標準" || names["impl-heavy"] != "重い" {
		t.Errorf("flows = %v", names)
	}
	// 引退したフロー（ticket・ticket-light。flywheel#1867）は一覧に出ない。
	if _, ok := names["ticket"]; ok {
		t.Errorf("flows = %v", names)
	}
	if _, ok := names["ticket-light"]; ok {
		t.Errorf("flows = %v", names)
	}

	// 古い名前（ticket）は、いまの名前（impl-heavy）の定義として読める。
	out, errOut, code = runFlowChild(t, env, ws, "show", "ticket", "--json", "--workspace", ws)
	var show struct {
		Name  string `json:"name"`
		Steps []struct {
			ID string `json:"id"`
		} `json:"steps"`
	}
	if err := json.Unmarshal([]byte(out), &show); err != nil || code != 0 || show.Name != "impl-heavy" || len(show.Steps) == 0 {
		t.Fatalf("show: exit %d %v\n%s\n%s", code, err, out, errOut)
	}

	if entries, err := os.ReadDir(filepath.Join(ws, ".flywheel")); err != nil {
		t.Fatal(err)
	} else {
		for _, e := range entries {
			if e.Name() == "flow" || strings.HasSuffix(e.Name(), ".db") {
				t.Errorf(".flywheel/%s was created", e.Name())
			}
		}
	}

	notWorkspace := t.TempDir()
	for _, args := range [][]string{
		{"show", "no-such-flow", "--json", "--workspace", ws},
		{"show", "No_Name", "--json", "--workspace", ws},
		{"show", "--json", "--workspace", ws},
		{"list", "--json", "--workspace", notWorkspace},
		{"show", "ticket", "--json", "--workspace", notWorkspace},
	} {
		if out, errOut, code := runFlowChild(t, env, ws, args...); code == 0 || out != "" || errOut == "" {
			t.Errorf("%v: exit %d stdout %q stderr %q", args, code, out, errOut)
		}
	}
}
