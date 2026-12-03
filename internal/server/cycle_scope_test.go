package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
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
