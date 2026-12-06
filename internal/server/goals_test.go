package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/view"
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

func goalUpdatedAt(t *testing.T, ws, id string) string {
	t.Helper()
	gs, err := openStore(t, ws).ListGoals(context.Background(), core.GoalFilter{Status: "all"})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gs {
		if g.ID == id {
			return view.FromGoal(g).UpdatedAt
		}
	}
	t.Fatalf("no goal %s", id)
	return ""
}

// 足す・直す・取り下げるは core の口を経路 ui で呼び、作業ログに ui で残る。成功の本文は GoalResponse。
func TestGoalsWriteAPI_AddEditWithdrawRecordChannelUI(t *testing.T) {
	ws := initWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, body := apiPost(t, port, "/api/v1/workspaces/w/goals/add", `{"statement":"画面から足す","due_date":"2027-05-01"}`)
	if code != http.StatusOK {
		t.Fatalf("add = %d %s", code, body)
	}
	g := decodeMap(t, body)["goal"].(map[string]any)
	if g["id"] != "G-1" || g["statement"] != "画面から足す" || g["due_date"] != "2027-05-01" {
		t.Fatalf("goal = %v", g)
	}
	code, body = apiPost(t, port, "/api/v1/workspaces/w/goals/G-1/edit",
		fmt.Sprintf(`{"statement":"直した","due_date":"","expected_updated_at":%q}`, g["updated_at"]))
	if code != http.StatusOK {
		t.Fatalf("edit = %d %s", code, body)
	}
	g = decodeMap(t, body)["goal"].(map[string]any)
	if g["statement"] != "直した" || g["due_date"] != nil {
		t.Fatalf("edited = %v", g)
	}
	code, body = apiPost(t, port, "/api/v1/workspaces/w/goals/G-1/withdraw",
		fmt.Sprintf(`{"reason":"画面から取り下げた","expected_updated_at":%q}`, g["updated_at"]))
	if code != http.StatusOK || !strings.Contains(body, `"status":"withdrawn"`) {
		t.Fatalf("withdraw = %d %s", code, body)
	}
	acts, err := openStore(t, ws).ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, x := range acts {
		if x.Entity == "goal" {
			if x.Channel != string(core.ChannelUI) {
				t.Errorf("%s channel = %q, want ui", x.Action, x.Channel)
			}
			seen[x.Action] = true
		}
	}
	if len(seen) != 3 {
		t.Errorf("goal activities = %v, want add/edit/withdraw", seen)
	}
}

// 別の経路で先に変わっていたら 409 で、上書きしない。誤りの入力は 400・存在しない目標は 404 で、どれも書かない。
func TestGoalsWriteAPI_ConflictAndValidationWriteNothing(t *testing.T) {
	ws := goalWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	cliJSON(t, ws, "goal", "edit", "G-1", "--statement", "CLI で直した", "--relayed", "--session", "s", "--quote", "q")
	// 画面が読んだ後に別の経路で変わった、という状況。読んだ時点の版はいまの版と必ず違う値で表す。
	stale := "2000-01-01T00:00:00.000Z"
	for name, tc := range map[string]struct {
		path, body string
		want       int
	}{
		"edit stale":      {"G-1/edit", fmt.Sprintf(`{"statement":"上書き","due_date":"","expected_updated_at":%q}`, stale), http.StatusConflict},
		"withdraw stale":  {"G-1/withdraw", fmt.Sprintf(`{"reason":"r","expected_updated_at":%q}`, stale), http.StatusConflict},
		"edit withdrawn":  {"G-2/edit", `{"statement":"x","due_date":"","expected_updated_at":"2026-01-01T00:00:00.000Z"}`, http.StatusConflict},
		"no version":      {"G-1/edit", `{"statement":"x","due_date":""}`, http.StatusBadRequest},
		"empty statement": {"G-1/edit", fmt.Sprintf(`{"statement":" ","due_date":"","expected_updated_at":%q}`, goalUpdatedAt(t, ws, "G-1")), http.StatusBadRequest},
		"empty reason":    {"G-1/withdraw", fmt.Sprintf(`{"reason":" ","expected_updated_at":%q}`, goalUpdatedAt(t, ws, "G-1")), http.StatusBadRequest},
		"unknown":         {"G-99/edit", `{"statement":"x","due_date":"","expected_updated_at":"a"}`, http.StatusNotFound},
		"unknown field":   {"G-1/edit", `{"x":1}`, http.StatusBadRequest},
	} {
		code, body := apiPost(t, port, "/api/v1/workspaces/w/goals/"+tc.path, tc.body)
		if code != tc.want {
			t.Errorf("%s: %d %s, want %d", name, code, body, tc.want)
		}
	}
	code, body := apiPost(t, port, "/api/v1/workspaces/w/goals/add", `{"statement":" ","due_date":""}`)
	if code != http.StatusBadRequest {
		t.Errorf("add empty: %d %s", code, body)
	}
	_, got := apiGet(t, port, "/api/v1/workspaces/w/goals?status=all")
	sameJSON(t, got, cliJSON(t, ws, "goal", "list", "--status", "all"))
	if !strings.Contains(got, "CLI で直した") || strings.Contains(got, "上書き") {
		t.Errorf("goals overwritten: %s", got)
	}
}

func TestGoalsWriteAPI_GetIsNotFound(t *testing.T) {
	ws := goalWorkspace(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for _, p := range []string{"goals/add", "goals/G-1/edit", "goals/G-1/withdraw"} {
		if code, _ := apiGet(t, port, "/api/v1/workspaces/w/"+p); code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", p, code)
		}
	}
}
