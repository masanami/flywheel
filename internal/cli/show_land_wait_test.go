package cli

import (
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは区切り S3e（flywheel#1851）の「統合先へ入れる手前の待ちの理由」の、`flywheel show` のテキストと --json を確かめる。

const (
	landWaitVerifiedSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	landWaitPendingSHA  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	landWaitLinePrefix  = "統合先へ入れる手前:"
)

// landWaitWorkspace は、統合先を使う課題の T-1 が検証中で、中身 landWaitVerifiedSHA を検証済み・landWaitPendingSHA が確かめ待ちの形を作る。
func landWaitWorkspace(t *testing.T) (ws, id string) {
	t.Helper()
	ws, id = budgetShownWorkspace(t)
	coretest.Exec(t, ws, `UPDATE challenge SET uses_integration = 1 WHERE id = 1`)
	coretest.Exec(t, ws, `UPDATE task SET status = 'verifying' WHERE id = 1`)
	coretest.Exec(t, ws, `INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, requested_kind,
		verified_ref, fix_pending_ref, max_budget_usd, started_at, observed_at, task_id, kind)
		VALUES (1, 'tool', 'ext-1', 1, 'waiting', 'ok', 'review', ?, ?, 1, '2026-11-01T00:00:00.000Z', '2026-11-01T00:00:00.000Z', 1, 'task')`,
		landWaitVerifiedSHA, landWaitPendingSHA)
	return ws, id
}

// holdForLandWait は開いている保留を番号を指定して足し、課題を対応待ちにする。task が nil なら課題を止める保留。
func holdForLandWait(t *testing.T, ws string, holdID int, task, scope any) {
	t.Helper()
	coretest.Exec(t, ws, `INSERT INTO hold (id, challenge_id, question, from_status, raised_at, task_id, scope)
		VALUES (?, 1, 'q', 'in_progress', '2026-11-01T00:00:00.000Z', ?, ?)`, holdID, task, scope)
	coretest.Exec(t, ws, `UPDATE challenge SET status = 'awaiting_human' WHERE id = 1`)
}

// land_wait があるタスクの行の下に、理由の語の行が 1 行出る。語は理由ごとに決まり、中身は短い形。
func TestShowText_LandWaitLineUnderTheTask(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, ws string)
		want  string
	}{
		{"fix_check", func(*testing.T, string) {}, "コンフリクトの解消の確かめ待ち（中身 bbbbbbbbbbbb）"},
		{"land_pending", func(t *testing.T, ws string) {
			coretest.Exec(t, ws, `UPDATE contract_run SET fix_pending_ref = NULL`)
		}, "「入れてよい」を返す番（中身 aaaaaaaaaaaa。チェックが終わっていなければ待つ）"},
		{"task_hold", func(t *testing.T, ws string) { holdForLandWait(t, ws, 5, 1, "task") }, "このタスクの保留 H-5 の回答待ち"},
		{"challenge_hold", func(t *testing.T, ws string) { holdForLandWait(t, ws, 6, nil, nil) }, "課題を止める保留 H-6 の回答待ち"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ws, id := landWaitWorkspace(t)
			c.setup(t, ws)
			lines := strings.Split(runText(t, ws, "show", id), "\n")
			var at []int
			for i, l := range lines {
				if strings.Contains(l, landWaitLinePrefix) {
					at = append(at, i)
				}
			}
			if len(at) != 1 {
				t.Fatalf("lines with %q = %d, want 1:\n%s", landWaitLinePrefix, len(at), strings.Join(lines, "\n"))
			}
			if want := "    " + landWaitLinePrefix + " " + c.want; lines[at[0]] != want {
				t.Errorf("line = %q, want %q", lines[at[0]], want)
			}
			if prev := lines[at[0]-1]; !strings.HasPrefix(prev, "  T-1 ") {
				t.Errorf("line above = %q, want the line of T-1", prev)
			}
		})
	}
}

// land_wait が無ければ（「入れてよい」を返した後）、行は出ない。
func TestShowText_NoLandWaitLineWithoutAWait(t *testing.T) {
	t.Parallel()
	ws, id := landWaitWorkspace(t)
	coretest.Exec(t, ws, `UPDATE contract_run SET fix_pending_ref = NULL, land_ref = ?`, landWaitVerifiedSHA)
	if got := runText(t, ws, "show", id); strings.Contains(got, landWaitLinePrefix) {
		t.Errorf("show has a land wait line:\n%s", got)
	}
}

// 確かめの前の --json は reason が fix_check・hold_id が null・ref が確かめ待ちの中身。待ちの無いタスクは land_wait が null。API も同じ。
func TestShowJSON_TasksCarryLandWait(t *testing.T) {
	t.Parallel()
	ws, id := landWaitWorkspace(t)
	holdForLandWait(t, ws, 5, 2, "task") // 別のタスク T-2 の保留は、T-1 の理由にしない
	tasks := objectList(t, runJSON(t, ws, "show", id, "--json")["tasks"], "tasks")
	want := map[string]any{"reason": "fix_check", "hold_id": nil, "ref": landWaitPendingSHA}
	if !reflect.DeepEqual(tasks[0]["land_wait"], want) {
		t.Errorf("tasks[0].land_wait = %v, want %v", tasks[0]["land_wait"], want)
	}
	if v, has := tasks[1]["land_wait"]; !has || v != nil {
		t.Errorf("tasks[1].land_wait = %v (present=%v), want present and null", v, has)
	}
	api := objectList(t, apiDetail(t, ws, id)["tasks"], "api tasks")
	if !reflect.DeepEqual(api[0]["land_wait"], want) {
		t.Errorf("api tasks[0].land_wait = %v, want %v", api[0]["land_wait"], want)
	}
}
