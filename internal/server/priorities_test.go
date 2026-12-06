package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// 「目標と優先度」の画面の API（GET …/priorities）を、実ストアと実際の HTTP の要求で確かめる。ファイルの中身は架空のもの。

func prioritiesGet(t *testing.T, ws string) (int, string) {
	t.Helper()
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	return apiGet(t, port, "/api/v1/workspaces/w/priorities")
}

func TestPrioritiesAPI_ReturnsSectionOfPositionFile(t *testing.T) {
	ws := initWorkspace(t)
	writeDecl(t, ws, "agent.json", `{"position_file": "positions/example.md"}`)
	if err := os.MkdirAll(filepath.Join(ws, "positions"), 0o755); err != nil {
		t.Fatal(err)
	}
	md := "## 担当\n\nx\n\n## 優先度の判定規則\n\n- **P0**: 壊れているもの\n- **P3**: 放置しても壊れない改善\n\n## 関係\n\ny\n"
	if err := os.WriteFile(filepath.Join(ws, "positions", "example.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	code, body := prioritiesGet(t, ws)
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	m := decodeMap(t, body)
	assertKeys(t, "priorities", m, "body", "heading", "state")
	if m["state"] != "ok" || m["heading"] != "優先度の判定規則" {
		t.Errorf("got %v", m)
	}
	b := m["body"].(string)
	if !strings.Contains(b, "**P3**") || strings.Contains(b, "## 関係") {
		t.Errorf("body = %q", b)
	}
}

func TestPrioritiesAPI_NoSectionAndUnreadableAre200WithState(t *testing.T) {
	ws := initWorkspace(t)
	writeDecl(t, ws, "agent.json", `{"position_file": "p.md"}`)
	if err := os.WriteFile(filepath.Join(ws, "p.md"), []byte("## 担当\n\nx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, body := prioritiesGet(t, ws)
	if m := decodeMap(t, body); code != http.StatusOK || m["state"] != "no_section" || m["body"] != "" || m["heading"] != "" {
		t.Errorf("no section: %d %s", code, body)
	}
	if err := os.Remove(filepath.Join(ws, "p.md")); err != nil {
		t.Fatal(err)
	}
	code, body = prioritiesGet(t, ws)
	if m := decodeMap(t, body); code != http.StatusOK || m["state"] != "unreadable" {
		t.Errorf("unreadable: %d %s", code, body)
	}
	if strings.Contains(body, "p.md") || strings.Contains(body, ws) {
		t.Errorf("body leaks the path: %s", body)
	}
}
