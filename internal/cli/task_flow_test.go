package cli

import (
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// flywheel task set-flow（未着手のタスクの操作とフローを付け替える）。

const taskFlowConnectorsFixture = `{
  "version": 1,
  "human_question_kinds": [],
  "connectors": [
    {"id": "tool", "form": "flow", "permission_mode": "auto", "operations": [
      {"id": "impl", "flow": "ticket", "interactive": false, "child_may_decide": true, "artifacts": "pr"},
      {"id": "light", "flow": "ticket-light", "interactive": false, "child_may_decide": true, "artifacts": "pr"}
    ]}
  ],
  "repos": [
    {"name": "main-repo", "remote": "o/r", "default_branch": "main", "connector": "tool", "slots": {"provider": "clone", "paths": ["slot1"]}}
  ]
}`

// pendingFlowTaskForCase は、flow の形の委譲先（操作 impl＝ticket・light＝ticket-light）の宣言と、進行中の課題の
// 未着手のタスク 1 個（操作 impl・フロー ticket）を作り、タスクの ID を返す。
func pendingFlowTaskForCase(t *testing.T, ws string) string {
	t.Helper()
	writeConnectorsJSONForTest(t, ws, taskFlowConnectorsFixture)
	id := createForCase(t, ws)
	coretest.InsertApprovedPlan(t, ws, challengeIDToInternalID(t, id), "PLAN-BODY", `{"verdict":"plan","size":"M","budget_impl_usd":50,"budget_review_usd":30,
		"tasks":[{"key":"a","title":"t","body":"b","done_criteria":"d","repo":"main-repo","operation":"impl"}]}`)
	coretest.Exec(t, ws, `UPDATE task SET planned_flow = 'ticket'`)
	return "T-1"
}

func TestTaskSetFlow_ChangesPendingTaskAndLogsRelayed(t *testing.T) {
	t.Parallel()
	ws := initializedWorkspace(t)
	tid := pendingFlowTaskForCase(t, ws)

	got := runJSON(t, ws, "task", "set-flow", tid, "--operation", "light", "--reason", "小さな変更", "--relayed", "--session", "s-tf", "--quote", "簡易へ切り替えて")

	task := got["task"].(map[string]any)
	if task["operation"] != "light" || task["planned_flow"] != "ticket-light" || task["flow_reason"] != "小さな変更" || task["status"] != "pending" {
		t.Errorf("task = %v", task)
	}
	if cyc, ok := got["cycle"]; ok {
		t.Errorf("task set-flow must not start a cycle: cycle = %v", cyc)
	}
	requireRelayedRecorded(t, ws, "s-tf", "簡易へ切り替えて")
	logs := activityAfters(t, ws, "task_flow")
	if len(logs) != 1 || logs[0]["operation"] != "light" || logs[0]["planned_flow"] != "ticket-light" {
		t.Errorf("task_flow logs = %v", logs)
	}
}

func TestTaskSetFlow_RefusesWithoutRecording(t *testing.T) {
	ws := initializedWorkspace(t)
	tid := pendingFlowTaskForCase(t, ws)
	rel := []string{"--relayed", "--session", "s", "--quote", "q", "--workspace", ws}
	set := func(id, op string) []string {
		return []string{"task", "set-flow", id, "--operation", op, "--reason", "r"}
	}

	requireErrorCode(t, append(set(tid, "light"), "--workspace", ws), 1, CodeTTYRequired)
	requireErrorCode(t, []string{"task", "set-flow", tid, "--operation", "light", "--relayed", "--session", "s", "--quote", "q", "--workspace", ws}, 2, CodeUsageError)
	requireErrorCode(t, append(set(tid, "nope"), rel...), 1, CodeValidationFailed)
	requireErrorCode(t, append(set("T-99", "light"), rel...), 1, CodeNotFound)
	coretest.Exec(t, ws, `UPDATE task SET status = 'in_progress'`)
	requireErrorCode(t, append(set(tid, "light"), rel...), 1, CodeInvalidTransition)
	coretest.Exec(t, ws, `UPDATE task SET status = 'done'`)
	requireErrorCode(t, append(set(tid, "light"), rel...), 1, CodeInvalidTransition)
	coretest.Exec(t, ws, `UPDATE task SET status = 'pending'`)
	if logs := activityAfters(t, ws, "task_flow"); len(logs) != 0 {
		t.Errorf("task_flow logs = %v, want none", logs)
	}
	t.Setenv(core.DelegatedRunEnvVar, "run-1")
	requireErrorCode(t, append(set(tid, "light"), rel...), 1, CodeVerificationRejected)
	if rows := coretest.QueryRows(t, ws, `SELECT id FROM activity WHERE action = 'task_flow'`); len(rows) != 0 {
		t.Errorf("task_flow logs = %v, want none", rows)
	}
}
