package server

import (
	"net/url"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

const beforeStartPath = "/api/v1/workspaces/w/before-start-metrics"

func beforeStartFixture(t *testing.T) (ws string, port int) {
	t.Helper()
	ws = initWorkspace(t)
	approvalFixture(t, ws, "classified")
	coretest.InsertApprovedPlan(t, ws, 1, "PLAN", "")
	coretest.SetChallengeStatus(t, ws, 1, "done")
	h := func(c string) string { return strings.Repeat(c, 64) }
	coretest.InsertInstructionRecord(t, ws, "planner", "flywheel", "", h("a"), "2026-09-20T10:00:00.000Z")
	coretest.InsertInstructionRecord(t, ws, "planner", "flywheel", "", h("b"), "2026-09-24T10:00:00.000Z")
	coretest.InsertInstructionRecord(t, ws, "chat", "flywheel", "", h("c"), "2026-09-20T10:00:00.000Z")
	coretest.InsertInstructionRecord(t, ws, "chat", "flywheel", "", h("d"), "2026-09-26T10:00:00.000Z")
	return ws, approvalServer(t, ws)
}

// 応答の形: 変更の一覧は新しい順で、選んだ変更と前と後を返す。省くといちばん新しい変更を選ぶ。
func TestBeforeStartMetricsShape(t *testing.T) {
	_, port := beforeStartFixture(t)
	code, body := apiGet(t, port, beforeStartPath)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	m := decodeMap(t, body)
	changes := m["changes"].([]any)
	if len(changes) != 2 || changes[0].(map[string]any)["date"] == nil {
		t.Fatalf("changes = %v", changes)
	}
	sel := m["selected"].(map[string]any)
	if sel["date"] != changes[0].(map[string]any)["date"] {
		t.Errorf("default selection %v is not the newest %v", sel["date"], changes[0])
	}
	item := sel["items"].([]any)[0].(map[string]any)
	if item["target"] != "chat" || item["kind"] != "flywheel_update" || item["path"] != nil {
		t.Errorf("item = %v", item)
	}
	for _, side := range []string{"before", "after"} {
		s := m[side].(map[string]any)
		for _, k := range []string{"count", "answered", "good", "fair", "poor", "reasons", "reference"} {
			if _, ok := s[k]; !ok {
				t.Errorf("%s has no %s: %v", side, k, s)
			}
		}
		// 参考の数字は 11 個の値を全部キーに持つ（記録のある課題が無い値は null）。
		if ref, ok := s["reference"].(map[string]any); !ok || len(ref) != 11 {
			t.Errorf("%s reference = %v, want 11 keys", side, s["reference"])
		}
	}
	if m["before"].(map[string]any)["count"] != float64(1) || m["after"].(map[string]any)["count"] != float64(0) {
		t.Errorf("before/after = %v / %v", m["before"], m["after"])
	}
}

// AC-30ace46d: 形の違う日付・一覧に無い日付・空の値は 400（validation_failed）。読み取りだけで、ストアは変わらない。
func TestBeforeStartMetricsRejectsBadDatesAndWritesNothing(t *testing.T) {
	ws, port := beforeStartFixture(t)
	before := coretest.DumpTables(t, ws, "instruction_record", "activity", "completion_survey", "challenge", "task_plan")
	for _, bad := range []string{"2026-09-30", "2026/09/26", "26-09-26", "2026-09-26T10:00:00Z", "x", ""} {
		code, body := apiGet(t, port, beforeStartPath+"?change="+url.QueryEscape(bad))
		if code != 400 || !strings.Contains(body, "validation_failed") {
			t.Errorf("change=%q: %d %s", bad, code, body)
		}
	}
	if code, body := apiGet(t, port, beforeStartPath+"?change=2026-09-24"); code != 200 {
		t.Fatalf("an existing date: %d %s", code, body)
	}
	if after := coretest.DumpTables(t, ws, "instruction_record", "activity", "completion_survey", "challenge", "task_plan"); after != before {
		t.Errorf("the store changed:\n%s\n---\n%s", before, after)
	}
}

// 変更が 1 つも無いとき、一覧は空で、選んだ変更と前と後は null。日付を渡すと、一覧に無いので 400。
func TestBeforeStartMetricsWithoutAnyChange(t *testing.T) {
	ws := initWorkspace(t)
	port := approvalServer(t, ws)
	code, body := apiGet(t, port, beforeStartPath)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	m := decodeMap(t, body)
	if c, ok := m["changes"].([]any); !ok || len(c) != 0 || m["selected"] != nil || m["before"] != nil || m["after"] != nil {
		t.Errorf("response = %s", body)
	}
	if code, _ := apiGet(t, port, beforeStartPath+"?change=2026-09-24"); code != 400 {
		t.Errorf("a date without any change: %d, want 400", code)
	}
}
