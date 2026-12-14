package server

// フローの保存の API（POST /api/v1/workspaces/{name}/flows/{flow}/save）の HTTP の試験。保存そのもの（internal/flow）は偽の口（core.FlowSaver）。
// 実物の保存・Git・作業ログの組み合わせは internal/cli の試験が持つ。

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

type fakeFlowSaver struct {
	mu    sync.Mutex
	calls []core.ContractLaunchInput
	out   core.FlowSaveOutput
}

func (f *fakeFlowSaver) SaveFlow(_ context.Context, in core.ContractLaunchInput) (core.FlowSaveOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	return f.out, nil
}

func flowSaveServer(t *testing.T, sv *fakeFlowSaver) int {
	t.Helper()
	srv, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: initWorkspace(t)})
	srv.SetFlowSaver(sv)
	srv.SetFlowReader(nil, "/opt/flywheel/bin/flywheel")
	srv.SetWorkspaceGit(&serverGit{})
	return port
}

const flowSavePath = "/api/v1/workspaces/w/flows/mine/save"

// AC-ceacdd6e・AC-dd1b0477・AC-6fc8f3b9・AC-4aabcc95・AC-651865dd: 本文の形に合わない保存（受け付けない欄・on・when・null のステップ・null の上限・バージョン無し）は、
// 保存の口を呼ばずに 400（problems は付かない）。
func TestFlowSaveAPI_BodyShapeIsStrict(t *testing.T) {
	sv := &fakeFlowSaver{}
	port := flowSaveServer(t, sv)
	for name, body := range map[string]string{
		"unknown field": `{"version":"v","extra":1}`,
		"on":            `{"version":"v","steps":{"a":{"on":{}}}}`,
		"when":          `{"version":"v","steps":{"a":{"when":"x"}}}`,
		"null step":     `{"version":"v","steps":{"a":null}}`,
		"null limit":    `{"version":"v","limits":{"x":null}}`,
		"no version":    `{"steps":{}}`,
		"trailing":      `{"version":"v"} {}`,
	} {
		status, out := apiPost(t, port, flowSavePath, body)
		if status != http.StatusBadRequest || !strings.Contains(out, "validation_failed") || strings.Contains(out, "problems") {
			t.Errorf("%s: %d %s", name, status, out)
		}
	}
	if len(sv.calls) != 0 {
		t.Errorf("the saver was called %d times", len(sv.calls))
	}
}

// AC-95891b4b・AC-38e0de9c: 検査を通らないときだけ、400 の本文に problems（ファイル・行・文。行が無ければ null）が入る。競合は 409。
func TestFlowSaveAPI_ProblemsOnlyOnACheckFailureAndConflictIs409(t *testing.T) {
	line := 3
	sv := &fakeFlowSaver{out: core.FlowSaveOutput{Result: core.RunResultErrored, FailureKind: core.FlowSaveFailureProblems, ErrorSummary: "bad",
		Problems: []core.FlowProblem{{File: "a.md", Line: &line, Message: "m1"}, {File: "flow.yaml", Message: "m2"}}}}
	port := flowSaveServer(t, sv)
	status, out := apiPost(t, port, flowSavePath, `{"version":"v","steps":{"a":{"prompt":"x"}}}`)
	var doc struct {
		Error struct {
			Code     string `json:"code"`
			Problems []struct {
				File    string `json:"file"`
				Line    *int   `json:"line"`
				Message string `json:"message"`
			} `json:"problems"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || status != http.StatusBadRequest || doc.Error.Code != "validation_failed" ||
		len(doc.Error.Problems) != 2 || doc.Error.Problems[0].File != "a.md" || *doc.Error.Problems[0].Line != 3 || doc.Error.Problems[1].Line != nil || doc.Error.Problems[1].Message != "m2" {
		t.Errorf("%d %s", status, out)
	}
	sv.out = core.FlowSaveOutput{Result: core.RunResultErrored, FailureKind: core.FlowSaveFailureConflict, ErrorSummary: "stale"}
	if status, out := apiPost(t, port, flowSavePath, `{"version":"v"}`); status != http.StatusConflict || strings.Contains(out, "problems") {
		t.Errorf("conflict: %d %s", status, out)
	}
	sv.out = core.FlowSaveOutput{Result: core.RunResultErrored, ErrorSummary: "boom"}
	if status, _ := apiPost(t, port, flowSavePath, `{"version":"v"}`); status != http.StatusInternalServerError {
		t.Errorf("internal: %d", status)
	}
}

// 保存の口が組み込まれていなければ 503。
func TestFlowSaveAPI_Is503WithoutASaver(t *testing.T) {
	srv, port := startFleetServer(t, core.FleetWorkspace{Name: "w", Path: initWorkspace(t)})
	_ = srv
	if status, _ := apiPost(t, port, flowSavePath, `{"version":"v"}`); status != http.StatusServiceUnavailable {
		t.Errorf("= %d", status)
	}
}
