package server

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// SV の仮決めの API（GET /api/v1/workspaces/{name}/provisional-decisions）を、実ストア・実際の HTTP の要求で検証する。
// CLI との一致は、ビルドした flywheel を同じストアに対して実行して比べる。

// provisionalWorkspace は課題 1 件と、その未確認の仮決め n 件（種類は answer と proceed の交互）を持つワークスペース。
func provisionalWorkspace(t *testing.T, n int) string {
	t.Helper()
	ws := initWorkspaceWithWork(t)
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	for i := 1; i <= n; i++ {
		kind := "answer"
		if i%2 == 0 {
			kind = "proceed"
		}
		coretest.SeedProvisionalDecision(t, ws, cyc, 1, kind, fmt.Sprintf(`["問い%d"]`, i), fmt.Sprintf("決めたこと%d", i), fmt.Sprintf("2026-01-01T00:00:%02d.000Z", i))
	}
	return ws
}

func provisionalBody(t *testing.T, body string) []any {
	t.Helper()
	m := decodeMap(t, body)
	assertKeys(t, "provisional-decisions", m, "provisional_decisions")
	list, ok := m["provisional_decisions"].([]any)
	if !ok {
		t.Fatalf("provisional_decisions is not an array: %s", body)
	}
	return list
}

func decodeArray(t *testing.T, s string) []any {
	t.Helper()
	var a []any
	if err := json.Unmarshal([]byte(s), &a); err != nil {
		t.Fatalf("not a JSON array: %v (%q)", err, s)
	}
	return a
}

// AC-a8da2235・AC-03ee9c2b: 本文の一覧は、同じストアに対する `flywheel provisional list [--all] --json` の出力と同じ値になる。
func TestProvisionalDecisionsAPI_BodyEqualsTheCLIJSON(t *testing.T) {
	ws := provisionalWorkspace(t, 3)
	cliRelayed(t, ws, "provisional", "confirm", "PD-2")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	for _, tc := range []struct {
		name, query string
		cli         []string
		want        int
	}{
		{"既定（未確認だけ）", "", []string{"provisional", "list"}, 2},
		{"all=true（確かめ済みを含む）", "?all=true", []string{"provisional", "list", "--all"}, 3},
	} {
		code, body := apiGet(t, port, "/api/v1/workspaces/w/provisional-decisions"+tc.query)
		if code != 200 {
			t.Fatalf("%s: %d %s", tc.name, code, body)
		}
		api := provisionalBody(t, body)
		cli := decodeArray(t, cliJSON(t, ws, tc.cli...))
		if len(api) != tc.want {
			t.Errorf("%s: API returned %d decisions, want %d", tc.name, len(api), tc.want)
		}
		if !reflect.DeepEqual(api, cli) {
			t.Errorf("%s: API body differs from the CLI output:\napi = %v\ncli = %v", tc.name, api, cli)
		}
	}
}

// 未確認が無いワークスペースは空の配列（null でない）。GET 以外・無いワークスペースは断る。
func TestProvisionalDecisionsAPI_EmptyIsAnEmptyArrayAndOnlyGETIsServed(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, body := apiGet(t, port, "/api/v1/workspaces/w/provisional-decisions")
	if code != 200 || len(provisionalBody(t, body)) != 0 {
		t.Fatalf("%d %s, want 200 and an empty array", code, body)
	}
	if code, body := apiGet(t, port, "/api/v1/workspaces/w/provisional-decisions?all=true"); code != 200 || len(provisionalBody(t, body)) != 0 {
		t.Errorf("all=true: %d %s, want 200 and an empty array", code, body)
	}
	token, _ := fetchToken(t, port)
	if code, _ := post(t, port, "/api/v1/workspaces/w/provisional-decisions", token, token); code != 404 {
		t.Errorf("POST: %d, want 404 (read route)", code)
	}
	if code, _ := apiGet(t, port, "/api/v1/workspaces/none/provisional-decisions"); code != 404 {
		t.Errorf("unknown workspace: %d, want 404", code)
	}
}

// 25 件ある未確認は 25 件とも返す（件数で切らない。知らせの口の直近 20 件とは別の口）。
func TestProvisionalDecisionsAPI_Returns25(t *testing.T) {
	ws := provisionalWorkspace(t, 25)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, body := apiGet(t, port, "/api/v1/workspaces/w/provisional-decisions")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	list := provisionalBody(t, body)
	if len(list) != 25 || list[0].(map[string]any)["id"] != "PD-1" || list[24].(map[string]any)["id"] != "PD-25" {
		t.Errorf("decisions = %d (first %v), want 25 from PD-1 to PD-25", len(list), list[0])
	}
}

// AC-70f35777: 未確認の仮決めがあっても、GET /api/v1/needs-human の本文は、仮決めが無いときと同じになる。
func TestNeedsHuman_BodyIsTheSameWithPendingProvisionalDecisions(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	_, before := apiGet(t, port, "/api/v1/needs-human")
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	coretest.SeedProvisionalDecision(t, ws, cyc, 1, "answer", `["問い"]`, "決めたこと", "2026-01-01T00:00:01.000Z")
	st, err := core.OpenWorkspace(ws)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := st.ListProvisionalDecisions(context.Background(), false)
	_ = st.Close()
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %v, %v; want the seeded decision", pending, err)
	}
	code, after := apiGet(t, port, "/api/v1/needs-human")
	if code != 200 || after != before {
		t.Errorf("needs-human changed with a pending provisional decision:\nbefore = %s\nafter  = %s", before, after)
	}
}

// AC-e7f8b13f: ?all=true の本文の一覧は、直した仮決め（取り下げ・完了の課題。直していないものと確かめ済みも混ざる）を含むストアに対しても、
// `flywheel provisional list --all --json` の出力と同じ値になる。
func TestProvisionalDecisionsAPI_BodyEqualsTheCLIJSONWithCorrectedDecisions(t *testing.T) {
	ws := initWorkspaceWithWork(t)
	cyc := coretest.InsertCycle(t, ws, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	for i := 1; i <= 4; i++ {
		coretest.SeedProvisionalDecision(t, ws, cyc, 1, "answer", fmt.Sprintf(`["問い%d"]`, i), fmt.Sprintf("決めたこと%d", i), fmt.Sprintf("2026-01-01T00:00:%02d.000Z", i))
	}
	cliRelayed(t, ws, "provisional", "confirm", "PD-4")
	coretest.SetChallengeStatus(t, ws, 1, "withdrawn")
	cliRelayed(t, ws, "provisional", "correct", "PD-1", "--text", "取り下げた課題の直し")
	coretest.SetChallengeStatus(t, ws, 1, "done")
	cliRelayed(t, ws, "provisional", "correct", "PD-2", "--text", "完了した課題の直し")
	_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
	code, body := apiGet(t, port, "/api/v1/workspaces/w/provisional-decisions?all=true")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	api := provisionalBody(t, body)
	cli := decodeArray(t, cliJSON(t, ws, "provisional", "list", "--all"))
	if len(api) != 4 || !reflect.DeepEqual(api, cli) {
		t.Fatalf("API body differs from the CLI output:\napi = %v\ncli = %v", api, cli)
	}
	withdrawn, done, pending := api[0].(map[string]any), api[1].(map[string]any), api[2].(map[string]any)
	if withdrawn["status"] != "corrected" || withdrawn["correction_effect"] != "none" || withdrawn["correction_text"] != "取り下げた課題の直し" || withdrawn["correction_challenge_id"] != nil {
		t.Errorf("withdrawn-challenge correction = %v, want corrected with effect none and no challenge", withdrawn)
	}
	if done["status"] != "corrected" || done["correction_effect"] != "new_challenge" || done["correction_challenge_id"] == nil {
		t.Errorf("done-challenge correction = %v, want corrected with effect new_challenge and the new challenge's ID", done)
	}
	if pending["status"] != "pending" || pending["correction_text"] != nil || pending["correction_effect"] != nil || pending["correction_challenge_id"] != nil {
		t.Errorf("pending decision = %v, want null correction values", pending)
	}
}
