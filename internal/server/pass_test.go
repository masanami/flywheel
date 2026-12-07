package server

import (
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

const passPath = "/api/v1/workspaces/w/challenges/C-1/pass"

// proposalFixture は取り込み元の Issue を持つ計画の承認待ちの課題 C-1 を作る。
func proposalFixture(t *testing.T, ws string) {
	t.Helper()
	approvalFixture(t, ws, "awaiting_plan_approval")
	coretest.InsertSourceBinding(t, ws, 1, "src", "o/r#1", "https://example.invalid/1", "v2:x", "open", "in_policy", "2026-01-01T00:00:00.000Z")
}

// 提案の見送りは、理由の有無にかかわらず経路 ui の passed の記録になり、サイクルの欄を返さない。
func TestPassRecordsPassedViaUI(t *testing.T) {
	for _, reason := range []string{"", "いまはやらない"} {
		ws := initWorkspace(t)
		proposalFixture(t, ws)
		port := approvalServer(t, ws)
		body := `{"version":` + strconv.Itoa(currentVersion(t, port)) + `}`
		if reason != "" {
			body = rejectBodyJSON(currentVersion(t, port), reason)
		}

		code, res := apiPost(t, port, passPath, body)
		if code != 200 {
			t.Fatalf("%q: %d %s", reason, code, res)
		}
		if !strings.Contains(res, `"approval":{`) || !strings.Contains(res, `"challenge":{`) || strings.Contains(res, `"cycle"`) {
			t.Errorf("%q: body = %s", reason, res)
		}
		d := showApprovals(t, ws)
		if len(d.Approvals) != 1 {
			t.Fatalf("%q: approvals = %+v", reason, d.Approvals)
		}
		a := d.Approvals[0]
		if a.Decision != core.ApprovalDecisionPassed || a.Channel != "ui" || a.Verification != "none" || (a.Reason == nil) != (reason == "") {
			t.Errorf("%q: approval = %+v", reason, a)
		}
		if d.Status != core.StatusClassified || d.Priority == nil || *d.Priority != core.PriorityP4 {
			t.Errorf("%q: status = %s priority = %v", reason, d.Status, d.Priority)
		}
	}
}

// 版が違う・本文が違う・CSRF が無い・出どころが Issue でない要求は、何も記録しない。
func TestPassRefusesWithoutRecording(t *testing.T) {
	ws := initWorkspace(t)
	proposalFixture(t, ws)
	port := approvalServer(t, ws)
	version := currentVersion(t, port)
	v := strconv.Itoa(version)
	for name, tc := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"版が違う":  {`{"version":` + strconv.Itoa(version+1) + `}`, 409, CodeConflict},
		"版が無い":  {`{"reason":"r"}`, 400, CodeValidationFailed},
		"知らない欄": {`{"version":` + v + `,"priority":"P0"}`, 400, CodeValidationFailed},
		"後ろに続き": {`{"version":` + v + `}{}`, 400, CodeValidationFailed},
	} {
		code, body := apiPost(t, port, passPath, tc.body)
		if code != tc.status || errCode(t, body) != tc.code {
			t.Errorf("%s: %d %s, want %d %s", name, code, body, tc.status, tc.code)
		}
	}
	if code, _ := apiGet(t, port, passPath); code != 404 {
		t.Errorf("GET pass = %d, want 404", code)
	}
	if code, body := post(t, port, passPath, "", ""); code != 403 {
		t.Errorf("without CSRF = %d %s", code, body)
	}
	if d := showApprovals(t, ws); len(d.Approvals) != 0 || d.Version != version {
		t.Errorf("store changed: %+v", d)
	}

	manual := initWorkspace(t)
	approvalFixture(t, manual, "awaiting_plan_approval")
	port = approvalServer(t, manual)
	code, body := apiPost(t, port, passPath, `{"version":`+strconv.Itoa(currentVersion(t, port))+`}`)
	if code != 400 || errCode(t, body) != CodeValidationFailed {
		t.Errorf("not from an issue: %d %s", code, body)
	}
	if d := showApprovals(t, manual); len(d.Approvals) != 0 {
		t.Errorf("manual store changed: %+v", d)
	}
}
