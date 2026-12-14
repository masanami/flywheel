package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 設定の画面の API（GET …/settings）を、実ストアと実際の HTTP の要求で確かめる。値は架空のもの。

const settingsConnectors = `{
	"version": 1,
	"connectors": [{"id": "direct", "form": "brief", "permission_mode": "auto",
		"operations": [{"id": "brief", "interactive": false, "child_may_decide": true, "artifacts": "pr"}]}],
	"repos": [{"name": "app", "remote": "example-org/app", "default_branch": "main", "connector": "direct",
		"slots": {"provider": "clone", "paths": [".flywheel/repos/app"]}}]
}`

const settingsSources = `{"version": 1, "sources": [{"id": "gh", "type": "github-issue", "repos": ["example-org/app", "example-org/docs"]}]}`

func writeDecl(t *testing.T, ws, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(ws, ".flywheel", name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func settingsGet(t *testing.T, ws string) (int, string) {
	t.Helper()
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	return apiGet(t, port, "/api/v1/workspaces/w/settings")
}

// 宣言の値と役割（改修する／Issue を取り込むだけ）が、許可した欄だけで返る。
func TestSettingsAPI_DeclaredValuesAndRoles(t *testing.T) {
	ws := initWorkspace(t)
	writeDecl(t, ws, "connectors.json", settingsConnectors)
	writeDecl(t, ws, "sources.json", settingsSources)
	writeDecl(t, ws, "agent.json", `{"cycle_budget_usd": 100, "auto_cycle": false, "size_budgets_usd": {"S": {"impl": 11}}}`)
	code, body := settingsGet(t, ws)
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	m := decodeMap(t, body)
	assertKeys(t, "settings", m, "auto_cycle", "autonomy", "cycle_budget", "max_run_budget", "proposal_limit", "repos", "size_budgets", "version")
	repos := m["repos"].([]any)
	if len(repos) != 2 {
		t.Fatalf("repos = %v, want improve app + ingest_only example-org/docs", repos)
	}
	for i, want := range [][2]string{{"app", "improve"}, {"example-org/docs", "ingest_only"}} {
		r := repos[i].(map[string]any)
		assertKeys(t, "repo", r, "name", "role")
		if r["name"] != want[0] || r["role"] != want[1] {
			t.Errorf("repos[%d] = %v, want %v", i, r, want)
		}
	}
	if cb := m["cycle_budget"].(map[string]any); cb["usd"] != float64(100) || cb["default"] != false {
		t.Errorf("cycle_budget = %v, want declared 100", cb)
	}
	if mr := m["max_run_budget"].(map[string]any); mr["usd"] != float64(200) || mr["default"] != true {
		t.Errorf("max_run_budget = %v, want default 200", mr)
	}
	if ac := m["auto_cycle"].(map[string]any); ac["enabled"] != false || ac["default"] != false {
		t.Errorf("auto_cycle = %v, want declared false", ac)
	}
	s := m["size_budgets"].([]any)[0].(map[string]any)
	impl, review := s["impl"].(map[string]any), s["review"].(map[string]any)
	if s["size"] != "S" || impl["usd"] != float64(11) || impl["default"] != false || review["default"] != true {
		t.Errorf("size S = %v, want impl 11 declared and review default", s)
	}
}

// 宣言が無ければ、リポジトリは空で、費用の上限と自動でサイクルを始めるかは既定の値（既定と分かる印つき）。
func TestSettingsAPI_NoDeclarationsGivesDefaults(t *testing.T) {
	ws := initWorkspace(t)
	_ = os.Remove(filepath.Join(ws, ".flywheel", "agent.json"))
	_ = os.Remove(filepath.Join(ws, ".flywheel", "connectors.json"))
	_ = os.Remove(filepath.Join(ws, ".flywheel", "sources.json"))
	code, body := settingsGet(t, ws)
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	m := decodeMap(t, body)
	if repos := m["repos"].([]any); len(repos) != 0 {
		t.Errorf("repos = %v, want empty", repos)
	}
	if ac := m["auto_cycle"].(map[string]any); ac["enabled"] != true || ac["default"] != true {
		t.Errorf("auto_cycle = %v, want default true", ac)
	}
	if cb := m["cycle_budget"].(map[string]any); cb["default"] != true || cb["usd"] == float64(0) {
		t.Errorf("cycle_budget = %v, want a default amount", cb)
	}
	if n := len(m["size_budgets"].([]any)); n != 3 {
		t.Errorf("size_budgets = %d, want S/M/L", n)
	}
}

// 認証の部分を含む URL を宣言に入れても、応答のどこにも現れない（宣言の検査で拒まれても、エラーの文に URL を出さない）。
func TestSettingsAPI_NoCredentialsInResponse(t *testing.T) {
	const secret = "s3cr3t-token-value"
	url := "https://someone:" + secret + "@example.com/example-org/app.git"
	for name, decl := range map[string]string{
		"connectors.json": strings.Replace(settingsConnectors, "example-org/app\"", url+"\"", 1),
		"sources.json":    `{"version": 1, "sources": [{"id": "gh", "type": "github-issue", "repos": ["` + url + `"]}]}`,
	} {
		ws := initWorkspace(t)
		writeDecl(t, ws, "connectors.json", settingsConnectors)
		writeDecl(t, ws, name, decl)
		code, body := settingsGet(t, ws)
		if strings.Contains(body, secret) || strings.Contains(body, "someone") {
			t.Errorf("%s: response leaks the credentials: %s", name, body)
		}
		if !strings.Contains(body, "config_invalid") || !strings.Contains(body, name) {
			t.Errorf("%s: want config_invalid naming the file, got %d %s", name, code, body)
		}
	}
	// 認証の部分を含まない正しい宣言でも、remote（URL）の欄は応答に無い。
	ws := initWorkspace(t)
	writeDecl(t, ws, "connectors.json", settingsConnectors)
	_, body := settingsGet(t, ws)
	if strings.Contains(body, "remote") || strings.Contains(body, "slots") || strings.Contains(body, "connector") {
		t.Errorf("response carries declaration fields: %s", body)
	}
}

// 書く口は POST だけで、CSRF の値の無い要求は断る。ほかのメソッドは成功しない。宣言のファイルも変わらない。未知のエージェントは 404。
func TestSettingsAPI_NoWriteWithoutCSRFPost(t *testing.T) {
	ws := initWorkspace(t)
	writeDecl(t, ws, "agent.json", `{"cycle_budget_usd": 100}`)
	before, _ := os.ReadFile(filepath.Join(ws, ".flywheel", "agent.json"))
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		req, _ := http.NewRequest(m, fmt.Sprintf("http://127.0.0.1:%d/api/v1/workspaces/w/settings", port), strings.NewReader("{}"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("%s succeeded without a CSRF token", m)
		}
	}
	after, _ := os.ReadFile(filepath.Join(ws, ".flywheel", "agent.json"))
	if string(before) != string(after) {
		t.Error("agent.json changed")
	}
	if code, _ := apiGet(t, port, "/api/v1/workspaces/nope/settings"); code != http.StatusNotFound {
		t.Errorf("unknown workspace = %d, want 404", code)
	}
}
