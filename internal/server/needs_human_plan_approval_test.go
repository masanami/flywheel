package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// AC-dd1f4dd8: モードが delegate で auto_cycle が真のとき、SV がまだ判断していない S の対象の計画の承認待ちの課題は、
// 横断のあなた待ち（/api/v1/needs-human）の要素に入らない。auto_cycle が偽なら入る。
func TestNeedsHumanAPI_UnjudgedPlanApprovalForTheSupervisor_IsNotListed(t *testing.T) {
	for _, tc := range []struct {
		name, agent string
		listed      bool
	}{
		{"auto_cycle が真", `{"version":1,"autonomy":"delegated"}`, false},
		{"auto_cycle が偽", `{"version":1,"autonomy":"delegated","auto_cycle":false}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws := initWorkspace(t)
			st, err := core.OpenWorkspace(ws)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.CreateChallenge(context.Background(), core.ChannelCLI, core.CreateInput{Title: "plan", DoneCriteria: "d"}); err != nil {
				t.Fatal(err)
			}
			_ = st.Close()
			coretest.InsertPlanAwaitingApproval(t, ws, 1, "PLAN", `{"size":"S","budget_impl_usd":10,"budget_review_usd":5}`)
			if err := os.WriteFile(filepath.Join(ws, ".flywheel", "agent.json"), []byte(tc.agent), 0o644); err != nil {
				t.Fatal(err)
			}
			_, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: ws})
			code, body := apiGet(t, port, "/api/v1/needs-human")
			if code != 200 {
				t.Fatalf("%d %s", code, body)
			}
			wss := decodeMap(t, body)["workspaces"].([]any)
			if len(wss) != 1 {
				t.Fatalf("workspaces = %v", wss)
			}
			nh := wss[0].(map[string]any)["needs_human"].(map[string]any)
			chs := nh["challenges"].([]any)
			if listed := len(chs) == 1; listed != tc.listed {
				t.Errorf("needs_human.challenges = %v, want listed = %v", chs, tc.listed)
			}
		})
	}
}
