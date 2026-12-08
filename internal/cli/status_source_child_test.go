package cli

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// タスクが対応する取り込み元の子が上流で閉じた・無くなったとき、status（テキストと --json）の「そのほかの、あなたの操作を
// 待っているもの」に、課題とタスクと種類が出ることの試験（#800）。

// sourceChildCase は、取り込み元の子 childKey（状態 childState）に対応する未着手のタスクを 1 個持つ進行中の課題を作り、
// 課題の ID を返す。childState が "" なら子の記録を作らない。
func sourceChildCase(t *testing.T, ws, childKey, childState string) string {
	t.Helper()
	id := createForCase(t, ws)
	cid := challengeIDToInternalID(t, id)
	coretest.InsertApprovedPlan(t, ws, cid, "plan",
		`{"tasks":[{"key":"a","title":"TASK-A","body":"b","done_criteria":"d","repo":"main-repo","operation":"impl","source":"`+childKey+`"}]}`)
	if childState != "" {
		coretest.Exec(t, ws, `INSERT INTO source_child (challenge_id, source_id, external_key, parent_external_key, url, title, body, upstream_state, created_at, updated_at)
			VALUES (?, 's', ?, 'o/r#7', ?, 'CHILD', 'BODY', ?, '2026-09-25T00:00:00.000Z', '2026-09-25T00:00:00.000Z')`,
			cid, childKey, "https://example.invalid/"+childKey, childState)
	}
	return id
}

func TestRunStatus_SourceChildClosed_JSONHasChallengeTaskAndKind(t *testing.T) { // #800
	t.Parallel()
	ws := initializedWorkspace(t)
	id := sourceChildCase(t, ws, "o/r#12", "closed")
	var found map[string]any
	for _, e := range discrepancyEntries(t, runJSON(t, ws, "status")) {
		if e["challenge_id"] == id {
			found = e
		}
	}
	if found == nil {
		t.Fatalf("status --json has no discrepancy for %s", id)
	}
	kinds, _ := found["kinds"].([]any)
	tid, _ := found["task_id"].(string)
	if len(kinds) != 1 || kinds[0] != "source_child_closed" || !strings.HasPrefix(tid, "T-") || found["source_key"] != "o/r#12" {
		t.Errorf("element = %#v, want kinds [source_child_closed], a task_id and source_key o/r#12", found)
	}
	if found["notification_only"] == true || found["cycle_only"] == true {
		t.Errorf("element = %#v, must wait for the owner", found)
	}
}

func TestRunStatus_SourceChildMissing_TextListsItUnderOtherOperationsWithGuidance(t *testing.T) { // #800
	t.Parallel()
	ws := initializedWorkspace(t)
	id := sourceChildCase(t, ws, "o/r#13", "missing")
	got := runText(t, ws, "status")
	sec := textSection(got, "そのほかの、あなたの操作を待っているもの:")
	for _, want := range []string{id, "source_child_missing", "タスク T-", "上流で子が無くなった: o/r#13",
		"flywheel ingest", "flywheel answer " + id + " --answer <回答> --replan", "flywheel hold " + id, "flywheel withdraw " + id} {
		if !strings.Contains(sec, want) {
			t.Errorf("other-operations section = %q, want %q", sec, want)
		}
	}
}

func TestRunStatus_SourceChildOpen_IsNotListed(t *testing.T) { // #800
	t.Parallel()
	ws := initializedWorkspace(t)
	id := sourceChildCase(t, ws, "o/r#14", "open")
	for _, e := range discrepancyEntries(t, runJSON(t, ws, "status")) {
		if e["challenge_id"] == id {
			t.Errorf("element = %#v, want none for an open child", e)
		}
	}
}
