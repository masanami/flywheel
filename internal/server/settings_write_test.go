package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// POST …/settings（画面の保存）を、実ストアと実際の HTTP の要求で確かめる。コミットの内容は internal/cli の試験が持つ。

func TestSettingsAPI_PostWritesWithVersionAndRejects(t *testing.T) {
	ws := initWorkspace(t)
	writeDecl(t, ws, "agent.json", `{"cycle_budget_usd": 100}`)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	const path = "/api/v1/workspaces/w/settings"
	_, body := apiGet(t, port, path)
	version, _ := decodeMap(t, body)["version"].(string)
	if version == "" {
		t.Fatalf("no version: %s", body)
	}
	read := func() string {
		b, err := os.ReadFile(filepath.Join(ws, ".flywheel", "agent.json"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	for name, c := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"invalid value":   {`{"cycle_budget_usd": 0, "expected_version": "` + version + `"}`, http.StatusBadRequest, "validation_failed"},
		"no version":      {`{"auto_cycle": false}`, http.StatusBadRequest, "validation_failed"},
		"stale version":   {`{"auto_cycle": false, "expected_version": "old"}`, http.StatusConflict, "conflict"},
		"unknown field":   {`{"size_budgets": 1, "expected_version": "` + version + `"}`, http.StatusBadRequest, "validation_failed"},
		"nothing to save": {`{"expected_version": "` + version + `"}`, http.StatusBadRequest, "validation_failed"},
	} {
		status, res := apiPost(t, port, path, c.body)
		if status != c.status || !strings.Contains(res, c.code) {
			t.Errorf("%s: %d %s, want %d %s", name, status, res, c.status, c.code)
		}
	}
	if got := read(); got != `{"cycle_budget_usd": 100}` {
		t.Fatalf("agent.json changed: %s", got)
	}

	status, res := apiPost(t, port, path, `{"cycle_budget_usd": 500, "expected_version": "`+version+`"}`)
	if status != http.StatusOK {
		t.Fatalf("POST = %d %s", status, res)
	}
	m := decodeMap(t, res)
	assertKeys(t, "update", m, "changed", "commit", "version")
	if m["version"] == version {
		t.Error("version did not change")
	}
	if got := read(); got != `{"cycle_budget_usd": 500}` {
		t.Errorf("agent.json = %s", got)
	}
	logs := cliJSON(t, ws, "log")
	if !strings.Contains(logs, `"settings_edit"`) || !strings.Contains(logs, `"channel":"ui"`) && !strings.Contains(logs, `"channel": "ui"`) {
		t.Errorf("log = %s", logs)
	}
}
