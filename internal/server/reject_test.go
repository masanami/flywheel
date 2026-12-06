package server

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

const rejectPath = "/api/v1/workspaces/w/challenges/C-1/reject"

func rejectBodyJSON(version int, reason string) string {
	b, _ := json.Marshal(map[string]any{"version": version, "reason": reason})
	return string(b)
}

// 計画の却下と完了の差し戻しは、理由つきで経路 ui の記録になる。
func TestRejectRecordsReasonAndChannelUI(t *testing.T) {
	for _, status := range []string{"awaiting_plan_approval", "awaiting_completion_approval"} {
		ws := initWorkspace(t)
		approvalFixture(t, ws, status)
		port := approvalServer(t, ws)
		version := currentVersion(t, port)

		code, body := apiPost(t, port, rejectPath, rejectBodyJSON(version, "直してほしい"))
		if code != 200 {
			t.Fatalf("%s: %d %s", status, code, body)
		}
		for _, want := range []string{`"cycle":{`, `"approval":{`, `"challenge":{`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body lacks %s: %s", status, want, body)
			}
		}
		d := showApprovals(t, ws)
		if len(d.Approvals) != 1 {
			t.Fatalf("%s: approvals = %+v", status, d.Approvals)
		}
		a := d.Approvals[0]
		if a.Decision != core.ApprovalDecisionRejected || a.Channel != "ui" || a.Verification != "none" || a.Reason == nil || *a.Reason != "直してほしい" {
			t.Errorf("%s: approval = %+v", status, a)
		}
		if string(d.Status) == status {
			t.Errorf("%s: status did not change", status)
		}
		log := cliJSON(t, ws, "log", "C-1")
		if !strings.Contains(log, `"reject"`) || !strings.Contains(log, "直してほしい") {
			t.Errorf("%s: log = %s", status, log)
		}
	}
}

// 版が違う・理由が空・本文が違う・承認待ちでない要求は、何も記録しない。
func TestRejectRefusesWithoutRecording(t *testing.T) {
	ws := initWorkspace(t)
	approvalFixture(t, ws, "awaiting_plan_approval")
	port := approvalServer(t, ws)
	version := currentVersion(t, port)
	v := strconv.Itoa(version)
	for name, tc := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"版が違う":  {rejectBodyJSON(version+1, "r"), 409, CodeConflict},
		"理由が空":  {rejectBodyJSON(version, ""), 400, CodeValidationFailed},
		"理由が空白": {rejectBodyJSON(version, " \n "), 400, CodeValidationFailed},
		"理由が無い": {`{"version":` + v + `}`, 400, CodeValidationFailed},
		"版が無い":  {`{"reason":"r"}`, 400, CodeValidationFailed},
		"知らない欄": {`{"version":` + v + `,"reason":"r","release_heads":{}}`, 400, CodeValidationFailed},
		"後ろに続き": {rejectBodyJSON(version, "r") + `{}`, 400, CodeValidationFailed},
	} {
		code, body := apiPost(t, port, rejectPath, tc.body)
		if code != tc.status || errCode(t, body) != tc.code {
			t.Errorf("%s: %d %s, want %d %s", name, code, body, tc.status, tc.code)
		}
	}
	if code, _ := apiGet(t, port, rejectPath); code != 404 {
		t.Errorf("GET reject = %d, want 404", code)
	}
	if code, body := post(t, port, rejectPath, "", ""); code != 403 {
		t.Errorf("without CSRF = %d %s", code, body)
	}
	if d := showApprovals(t, ws); len(d.Approvals) != 0 || d.Version != version {
		t.Errorf("store changed: %+v", d)
	}

	done := initWorkspace(t)
	approvalFixture(t, done, "in_progress")
	port = approvalServer(t, done)
	code, body := apiPost(t, port, rejectPath, `{"version":99,"reason":"r"}`)
	if code != 409 || errCode(t, body) != CodeInvalidTransition {
		t.Errorf("not awaiting: %d %s", code, body)
	}
}
