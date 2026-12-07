package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

func TestCycleScopeAPIWorkspaceIsolation(t *testing.T) {
	fleet := NewFleet([]core.FleetWorkspace{{Name: "a", Path: initWorkspaceWithWork(t)}, {Name: "b", Path: initWorkspace(t)}})
	defer fleet.Close()
	handler := cycleScopeHandler(fleet)
	req := func(method, name, body string, want int, contains string) {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/workspaces/"+name+"/cycle/scope", strings.NewReader(body))
		r.SetPathValue("name", name)
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != want || !strings.Contains(w.Body.String(), contains) {
			t.Fatalf("%s %s: %d %s, want %d %s", method, name, w.Code, w.Body.String(), want, contains)
		}
	}
	req(http.MethodPost, "a", `{"selected":["C-1","C-1"],"clear":false}`, 200, `"selected":["C-1"]`)
	req(http.MethodPost, "b", `{"selected":["C-1"],"clear":false}`, 404, "not_found")
	req(http.MethodPost, "a", `{"selected":[],"clear":false}`, 400, "validation_failed")
	req(http.MethodPost, "a", `{"selected":["C-999"],"clear":false}`, 404, "not_found")
	req(http.MethodGet, "a", "", 200, `"selected":["C-1"]`)
	req(http.MethodGet, "b", "", 200, `"selected":[]`)
	req(http.MethodPost, "a", `{"selected":[],"clear":true}`, 200, `"selected":[]`)
}

// 承認の HTTP 経路は、操作そのものは範囲外でも成立させるが、
// 保存した範囲内に進むものがなければ自動起動しない。
func TestCycleScopeApproveAutoStart(t *testing.T) {
	for _, selectedWork := range []bool{false, true} {
		t.Run(fmt.Sprintf("selectedWork=%v", selectedWork), func(t *testing.T) {
			ws := initWorkspace(t)
			approvalFixture(t, ws, "awaiting_plan_approval")
			st := openStore(t, ws)
			ctx := context.Background()
			ch, err := st.CreateChallenge(ctx, core.ChannelCLI, core.CreateInput{Title: "selected approval", DoneCriteria: "d"})
			if err != nil {
				t.Fatal(err)
			}
			coretest.SetChallengeStatus(t, ws, 2, "classified")
			if _, _, err := st.PlanChallenge(ctx, core.ChannelCLI, ch.ID, core.PlanInput{Body: "PLAN"}); err != nil {
				t.Fatal(err)
			}
			addUnclassifiedChallenge(t, ws)
			selected := []string{ch.ID}
			if selectedWork {
				selected = append(selected, "C-3")
			}
			if _, err := st.SetCycleScope(ctx, selected, false); err != nil {
				t.Fatal(err)
			}
			if selectedWork {
				// 実行の側の仕事（承認済みで未実行の release）を、範囲に入れた C-3 に持たせる。
				declareRepoOR(t, ws)
				coretest.SetChallengeStatus(t, ws, 3, "done")
				coretest.InsertApprovedRelease(t, ws, 3, "o/r#1", "abc123", "2026-01-01T00:00:00.000Z")
			}
			port, r := recordingServer(t, ws, CycleLaunch{Started: true})
			reason, started := approveCycle(t, port)
			want := "no_work"
			var calls int32
			if selectedWork {
				want, calls = "started", 1
			}
			if reason != want || started != selectedWork || atomic.LoadInt32(&r.calls) != calls || (selectedWork && r.trigger != core.CycleTriggerApprove) {
				t.Fatalf("reason=%s started=%v calls=%d trigger=%s", reason, started, r.calls, r.trigger)
			}
			if d := showApprovals(t, ws); d.Status != core.StatusInProgress || len(d.Approvals) != 1 {
				t.Fatalf("outside explicit approval not recorded: %+v", d)
			}
			d, err := st.GetChallenge(ctx, ch.ID)
			if err != nil || d.Status != core.StatusAwaitingPlanApproval || len(d.Approvals) != 0 {
				t.Fatalf("selected approval bypassed: %+v err=%v", d, err)
			}
		})
	}
}

func TestCycleScopeAnswerAutoStart(t *testing.T) {
	for _, selected := range []string{"C-1", "C-2"} {
		t.Run(selected, func(t *testing.T) {
			ws := answerWorkspace(t)
			st := openStore(t, ws)
			if _, err := st.SetCycleScope(context.Background(), []string{selected}, false); err != nil {
				t.Fatal(err)
			}
			port, r := recordingServer(t, ws, CycleLaunch{Started: true})
			check, _ := readHold(t, port, "H-1")
			code, body := postAnswer(t, port, holdAnswerPath, check, "a")
			want, calls := "no_work", int32(0)
			if selected == "C-1" {
				want, calls = "started", 1
			}
			if code != 200 || !strings.Contains(body, `"reason":"`+want+`"`) || atomic.LoadInt32(&r.calls) != calls || (calls == 1 && r.trigger != core.CycleTriggerAnswer) {
				t.Fatalf("answer=%d %s calls=%d trigger=%s", code, body, r.calls, r.trigger)
			}
			if holdState(t, ws, "C-1").Open() || !holdState(t, ws, "C-2").Open() {
				t.Fatal("explicit answer not recorded or other hold bypassed")
			}
		})
	}
}
