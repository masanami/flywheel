package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

func goalWorkspace(t *testing.T) string {
	t.Helper()
	ws := initWorkspace(t)
	rel := []string{"--relayed", "--session", "s", "--quote", "q"}
	cliJSON(t, ws, append([]string{"goal", "add", "--statement", "依存を減らす", "--due", "2027-03-31"}, rel...)...)
	cliJSON(t, ws, append([]string{"goal", "add", "--statement", "期限なし"}, rel...)...)
	cliJSON(t, ws, append([]string{"goal", "withdraw", "G-2", "--reason", "不要"}, rel...)...)
	return ws
}

func TestGoalsAPI_DefaultActiveEqualsCLI(t *testing.T) {
	ws := goalWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, body := apiGet(t, port, "/api/v1/workspaces/w/goals")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	sameJSON(t, body, cliJSON(t, ws, "goal", "list"))
	gs := decodeMap(t, body)["goals"].([]any)
	if len(gs) != 1 {
		t.Fatalf("goals = %d, want 1 active", len(gs))
	}
	g := gs[0].(map[string]any)
	if g["statement"] != "依存を減らす" || g["due_date"] != "2027-03-31" || g["status"] != "active" || g["withdrawn_at"] != nil {
		t.Errorf("goal = %v", g)
	}
}

func TestGoalsAPI_StatusFilter(t *testing.T) {
	ws := goalWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for _, st := range []string{"all", "withdrawn", "active"} {
		code, body := apiGet(t, port, "/api/v1/workspaces/w/goals?status="+st)
		if code != http.StatusOK {
			t.Fatalf("%s: %d %s", st, code, body)
		}
		sameJSON(t, body, cliJSON(t, ws, "goal", "list", "--status", st))
	}
	_, body := apiGet(t, port, "/api/v1/workspaces/w/goals?status=withdrawn")
	g := decodeMap(t, body)["goals"].([]any)[0].(map[string]any)
	if g["due_date"] != nil || g["withdraw_reason"] != "不要" {
		t.Errorf("withdrawn goal = %v", g)
	}
}

func TestGoalsAPI_EmptyIsEmptyArray(t *testing.T) {
	ws := initWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, body := apiGet(t, port, "/api/v1/workspaces/w/goals")
	if code != http.StatusOK || body != "{\"goals\":[]}\n" && body != "{\"goals\":[]}" {
		t.Errorf("empty = %d %q", code, body)
	}
}

func TestGoalsAPI_Errors(t *testing.T) {
	ws := goalWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for path, want := range map[string]string{
		"/api/v1/workspaces/w/goals?status=bogus": "validation_failed",
		"/api/v1/workspaces/w/goals?status=":      "validation_failed",
		"/api/v1/workspaces/nope/goals":           "not_found",
	} {
		code, body := apiGet(t, port, path)
		var doc struct {
			Error struct{ Code string } `json:"error"`
		}
		_ = json.Unmarshal([]byte(body), &doc)
		if code < 400 || doc.Error.Code != want {
			t.Errorf("GET %s = %d %s, want %s", path, code, body, want)
		}
	}
}

func TestGoalsAPI_GetOnly(t *testing.T) {
	ws := goalWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	before := dumpRows(t, ws)
	resp, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/api/v1/workspaces/w/goals", port), "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 400 {
		t.Errorf("POST = %d, want an error", resp.StatusCode)
	}
	if dumpRows(t, ws) != before {
		t.Error("request changed rows")
	}
}
