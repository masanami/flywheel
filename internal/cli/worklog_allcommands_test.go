package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは Issue #30 の受入基準（AC-63・AC-64）を、登録表
// （defaultCommands()）と遷移表（core.Table）から導いた全操作について検証する。
//
//   - AC-63: 状態・人間記入欄・計画・保留・承認・不可逆操作を変える操作が成功する
//     たびに、日時・actor・経路・本人確認の方式・対象・操作・変更前・変更後を持つ
//     エントリが作業ログに追加される
//   - AC-64: 本人確認のない操作のエントリは、本人確認の方式が none である
//
// 「変更系のコマンド」の判定基準: AC-63 が列挙する対象（課題の状態・人間記入欄・
// 計画・保留・承認・不可逆操作）のいずれかを変えうるコマンド。そうでないコマンド
// （worklogReadOnlyCommands）は、成功経路（allCommandSuccessCases）で作業ログを
// 増やさずストアのファイルも変えないことを
// TestWorklog_ReadOnlyCommandsAddNoActivityAndLeaveStoreUnchanged で確かめる。init は
// ストアを作るが課題も不可逆操作もまだ無く、作業ログの対象を変えないため後者に入れる。
//
// 取りこぼしを防ぐ仕組み:
//   - 登録表の全コマンドが、変更系（worklogCases に 1 件以上）か
//     worklogReadOnlyCommands のちょうど一方に載る（TestWorklog_CasesCoverRegistrationTable）
//   - 遷移表 core.Table の全行（T11 は遷移元ごと）が worklogCases に載る
//     （TestWorklog_CasesCoverEveryTransitionTableRow）
//   - 各ケースの command は実行する引数列と、遷移表の行は記録された操作・状態と照合する
//   - 本人確認の方式の期待値はケースごとに書かず、コマンドが本人確認つきか
//     （allCommandSuccessCases の needsTTY。違えば tty_required で落ちる）から導き、
//     遷移表の RequiresVerification とも照合する

// worklogReadOnlyCommands は変更系でないコマンド（上の判定基準）。
var worklogReadOnlyCommands = map[string]bool{
	"goal list": true,
	// provisional list は仮決めの一覧を読むだけ。
	"provisional list": true,
	"init":             true,
	"show":             true,
	"list":             true,
	"status":           true,
	"version":          true,
	"update":           true,
	"log":              true,
	// runs（#81）は run・cycle・lock 表しか読み書きせず、それらの書き込みは
	// 作業ログ（activity）に載せない（docs/features/m3-invoker-delegation.md
	// §クリティカル設計決定 1）。ReapInterruptedRuns による run の更新も
	// activity には現れない。
	"runs": true,
	// metrics（M4.5 S3）はストアを読むだけで何も書かない。
	"metrics": true,
	// metrics flows もストアを読むだけで何も書かない。
	"metrics flows": true,
	// benchmark results もストアを読むだけで何も書かない。
	"benchmark results": true,
	// export（M5 S1）はストアを読んでファイルへ書くだけで、ストアを書かない。
	"export": true,
	// cycle status（S4a）は状態を読む（止まった周を中断で閉じる cycle の書き込みは activity に現れない）。
	"cycle status": true,
}

// worklogNoActivityMutationCommands はストアを変えるが作業ログ（activity）には載せない
// コマンド。slot clear（S2）は slot 表の書き込みで、docs/features/
// m3-invoker-delegation.md §作業ログ「flywheel slot clear は slot の変更であり、作業ログに
// 載せない」。成功しても作業ログを増やさないことを
// TestWorklog_NoActivityMutationCommandsAddNoActivity で確かめる。
var worklogNoActivityMutationCommands = map[string]bool{
	"close-issue": true,
	"slot clear":  true,
	// run（#102）は run・cycle・slot 表を書くが、それらの書き込みは作業ログに載せない。J3 と
	// 委譲の失敗の結果（errored など）は課題の状態を変えない。結末 questions・blocked・
	// completed の写像（保留・検証中）は経路 invoker の作業ログを残すので、この表の検査
	// （経路 cli 固定）の対象ではなく、core・cycle のテストが検証する。
	"run": true,
	// learn（M4.5 S3）は run・cycle 表を書く。J6 の写像が残す作業ログ（entity=challenge・action=learn。
	// 経路 invoker）は経路 cli 固定のこの表の検査の対象ではなく、core のテスト（TestLearnJ6_*）と
	// learn_test.go が検証する。この表の検査は、対象の課題が無い learn が何も足さないことを確かめる。
	"learn": true,
	// improve（M4.5 S4）も run・cycle 表を書く。J8 の写像が残す作業ログ（entity=challenge・action=improvement。
	// 経路 invoker）は経路 cli 固定のこの表の検査の対象ではなく、core のテストと improve_test.go が検証する。
	// この表の検査は、起動の件数が 0 の improve が何も足さないことを確かめる。
	"improve": true,
	// import（M5 S1）は全表の行と採番の状態を書くが、作業ログに自分の行を足さない（足すと往復の後の
	// 書き出しが元と一致しない＝AC-9）。
	"import": true,
	// cycle stop（S4a）は走っているサイクルの記録（cycle 表）に止める指示を書くが、作業ログには載せない。
	"cycle stop": true,
}

// worklogIngestRepo は worklogCases の "ingest create" ケースが使う偽の
// リポジトリ名（#59 で取得と反映を結線した後、ingest は変更系のコマンドに
// なった。以前はここに列挙し worklogReadOnlyCommands 側だった）。
const worklogIngestRepo = "owner/worklog-repo"

// wantActivity は作業ログの 1 エントリの期待値。before・after が nil なら
// JSON の null を期待する。actor・channel・verification・at は全エントリに
// 共通の規則で検査するため、ここには持たない。
type wantActivity struct {
	entity   string
	entityID string
	action   string
	before   map[string]any
	after    map[string]any
}

// worklogCase は 1 つの変更操作の成功経路。setup はワークスペース ws を必要な
// 状態まで進め、--workspace/--json を除いた引数列を返す（引数列の
// len(Path) 番目は対象の ID。本人確認つきのコマンドはそれを確認入力に使う）。
// transition は遷移表の行を指す（遷移を伴わない edit・op add・不可逆操作の
// ID への approve/reject は空）。want は、この操作で作業ログに追加される
// エントリを追加順に並べたもの。
type worklogCase struct {
	name       string
	command    string
	transition *core.Transition
	setup      func(t *testing.T, ws string) []string
	want       func(actor string) []wantActivity
}

func tableRow(id string, from core.Status) *core.Transition {
	for i := range core.Table {
		if core.Table[i].ID == id && core.Table[i].From == from {
			return &core.Table[i]
		}
	}
	return &core.Transition{ID: id + " (not in core.Table)", From: from}
}

// awaitingCompletionWithReleasesForCase は完了確認待ちの課題 C-1 と、その未承認の
// release OP-1・OP-2 を用意する（版: create=1 → verify met=2 → op add=3 → op add=4）。
func awaitingCompletionWithReleasesForCase(t *testing.T, ws string) string {
	t.Helper()
	id := createWithStatusForCase(t, ws, "verifying")
	runJSON(t, ws, "verify", id, "--result", "met")
	rel := prepareReleaseWorkspace(t, ws)
	rel.addPRRelease(t, id, "s1")
	rel.addPRRelease(t, id, "s2")
	return id
}

func holdFromCase(from string) worklogCase {
	// 計画の承認待ちから入れるのは親が直接行う保留だけ。
	extra := []string{}
	after := map[string]any{"question": "q", "status": "awaiting_human", "version": 2.0, "hold_id": "H-1", "hold_scope": "challenge"}
	if from == "awaiting_plan_approval" {
		extra = []string{"--kind", "parent_direct"}
		after["hold_kind"] = "parent_direct"
	}
	return worklogCase{
		name:       "T11 hold from " + from,
		command:    "hold",
		transition: tableRow("T11", core.Status(from)),
		setup: func(t *testing.T, ws string) []string {
			return append([]string{"hold", createWithStatusForCase(t, ws, from), "--question", "q"}, extra...)
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "hold",
				map[string]any{"status": from},
				after}}
		},
	}
}

// withdrawFromCase は T16（取り下げ）の遷移元ごとのケース。after は status・理由・last_occurrence_id（発生が
// 無いので 0）・版を持つ（M45H28・M45P30）。
func withdrawFromCase(from string) worklogCase {
	return worklogCase{
		name:       "T16 withdraw from " + from,
		command:    "withdraw",
		transition: tableRow("T16", core.Status(from)),
		setup: func(t *testing.T, ws string) []string {
			return []string{"withdraw", createWithStatusForCase(t, ws, from), "--reason", "r"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "withdraw",
				map[string]any{"status": from},
				map[string]any{"status": "withdrawn", "reason": "r", "last_occurrence_id": 0.0, "version": 2.0}}}
		},
	}
}

var worklogCases = []worklogCase{
	{
		name: "T1 create", command: "create", transition: tableRow("T1", core.NoStatus),
		setup: func(_ *testing.T, _ string) []string {
			return []string{"create", "--title", "t", "--description", "d", "--done-criteria", "c", "--urgency", "高"}
		},
		want: func(actor string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "create", nil,
				map[string]any{"title": "t", "description": "d", "done_criteria": "c", "urgency": "高", "reporter": actor, "status": "unclassified"}}}
		},
	},
	{
		name: "requirement create", command: "requirement create",
		setup: func(_ *testing.T, _ string) []string {
			return []string{"requirement", "create", "--title", "t"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"requirement", "RQ-1", "create", nil,
				map[string]any{"title": "t", "origin": "manual", "evidence_path": ".flywheel/requirements/RQ-1.md"}}}
		},
	},
	{
		name: "edit", command: "edit",
		setup: func(t *testing.T, ws string) []string {
			return []string{"edit", createForCase(t, ws), "--title", "x", "--description", "d1", "--done-criteria", "d2", "--urgency", "低"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "edit",
				map[string]any{"title": "t", "description": "", "done_criteria": "d", "urgency": nil},
				map[string]any{"title": "x", "description": "d1", "done_criteria": "d2", "urgency": "低", "version": 2.0}}}
		},
	},
	{
		name: "settings set", command: "settings set",
		setup: func(*testing.T, string) []string {
			return []string{"settings", "set", "--cycle-budget-usd", "10"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"settings", "agent.json", "settings_edit",
				map[string]any{"cycle_budget_usd": 300.0}, map[string]any{"cycle_budget_usd": 10.0}}}
		},
	},
	{
		name: "connectors add-flow-operation", command: "connectors add-flow-operation",
		setup: func(t *testing.T, ws string) []string {
			return connectorsAddSetup(t, ws)
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"connectors", "connectors.json", "connector_operation_add", nil,
				map[string]any{"connector": "flywheel-flow", "operation": "added-flow", "flow": "added-flow"}}}
		},
	},
	{
		name: "goal add", command: "goal add",
		setup: func(*testing.T, string) []string {
			return []string{"goal", "add", "--statement", "目標", "--due", "2027-03-31"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"goal", "G-1", "goal_add", nil,
				map[string]any{"statement": "目標", "due_date": "2027-03-31", "status": "active"}}}
		},
	},
	{
		name: "goal edit", command: "goal edit",
		setup: func(t *testing.T, ws string) []string {
			runJSON(t, ws, "goal", "add", "--statement", "目標", "--relayed", "--session", "s", "--quote", "q")
			return []string{"goal", "edit", "G-1", "--statement", "直した"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"goal", "G-1", "goal_edit", map[string]any{"statement": "目標"}, map[string]any{"statement": "直した"}}}
		},
	},
	{
		name: "goal withdraw", command: "goal withdraw",
		setup: func(t *testing.T, ws string) []string {
			runJSON(t, ws, "goal", "add", "--statement", "目標", "--relayed", "--session", "s", "--quote", "q")
			return []string{"goal", "withdraw", "G-1", "--reason", "r"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"goal", "G-1", "goal_withdraw", map[string]any{"status": "active"}, map[string]any{"status": "withdrawn", "reason": "r"}}}
		},
	},
	{
		name: "provisional confirm", command: "provisional confirm",
		setup: func(t *testing.T, ws string) []string {
			return []string{"provisional", "confirm", seedProvisionalForCase(t, ws, "answer")}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"provisional_decision", "PD-1", "provisional_confirm", map[string]any{"status": "pending"}, map[string]any{"status": "confirmed"}}}
		},
	},
	{
		name: "provisional correct", command: "provisional correct",
		setup: func(t *testing.T, ws string) []string {
			id := seedProvisionalForCase(t, ws, "answer")
			coretest.SetChallengeStatus(t, ws, 1, "withdrawn")
			return []string{"provisional", "correct", id, "--text", "直し"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"provisional_decision", "PD-1", "provisional_correct", map[string]any{"status": "pending"},
				map[string]any{"status": "corrected", "correction_text": "直し", "correction_effect": "none"}}}
		},
	},
	{
		name: "priority", command: "priority",
		setup: func(t *testing.T, ws string) []string {
			return []string{"priority", createPlannedForCase(t, ws), "P3"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "priority", map[string]any{"priority": "P0"}, map[string]any{"priority": "P3", "version": 4.0}}}
		},
	},
	{
		name: "task set-flow", command: "task set-flow",
		setup: func(t *testing.T, ws string) []string {
			return []string{"task", "set-flow", pendingFlowTaskForCase(t, ws), "--operation", "light", "--reason", "r"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"task", "T-1", "task_flow",
				map[string]any{"operation": "impl", "planned_flow": "ticket", "flow_reason": nil},
				map[string]any{"operation": "light", "planned_flow": "ticket-light", "flow_reason": "r"}}}
		},
	},
	{
		name: "goal link", command: "goal link",
		setup: func(t *testing.T, ws string) []string {
			runJSON(t, ws, "goal", "add", "--statement", "目標", "--relayed", "--session", "s", "--quote", "q")
			return []string{"goal", "link", createForCase(t, ws), "G-1"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "goal_attach", nil, map[string]any{"goal_id": "G-1"}}}
		},
	},
	{
		name: "goal unlink", command: "goal unlink",
		setup: func(t *testing.T, ws string) []string {
			runJSON(t, ws, "goal", "add", "--statement", "目標", "--relayed", "--session", "s", "--quote", "q")
			id := createForCase(t, ws)
			runJSON(t, ws, "goal", "link", id, "G-1", "--relayed", "--session", "s", "--quote", "q")
			return []string{"goal", "unlink", id, "G-1"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "goal_detach", nil, map[string]any{"goal_id": "G-1"}}}
		},
	},
	{
		name: "dep add", command: "dep add",
		setup: func(t *testing.T, ws string) []string {
			id := createForCase(t, ws)
			return []string{"dep", "add", id, createForCase(t, ws), createForCase(t, ws)}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "dep_add", nil,
				map[string]any{"depends_on": []any{"C-2", "C-3"}, "version": 2.0}}}
		},
	},
	{
		name: "dep rm", command: "dep rm",
		setup: func(t *testing.T, ws string) []string {
			id := createForCase(t, ws)
			dep := createForCase(t, ws)
			runJSON(t, ws, "dep", "add", id, dep)
			return []string{"dep", "rm", id, dep}
		},
		want: func(string) []wantActivity {
			// dep add の作業ログ 1 件は setup が足したもの。この操作が足すのは dep_rm の 1 件だけ。
			return []wantActivity{{"challenge", "C-1", "dep_rm", nil,
				map[string]any{"depends_on": []any{"C-2"}, "version": 3.0}}}
		},
	},
	{
		// 取り込み元の Issue の無い課題を Issue に紐づける（docs/features/m2-github-issue-ingest.md
		// §課題と Issue の紐づけ）。before に紐づける前の見出しと説明、after に external_key 等と版。
		name: "bind", command: "bind",
		setup: func(t *testing.T, ws string) []string {
			prepareBindCase(t, ws)
			return []string{"bind", createForCase(t, ws), "example-owner/example-repo#1"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "bind",
				map[string]any{"title": "t", "description": ""},
				map[string]any{
					"external_key": "example-owner/example-repo#1",
					"source_id":    "harness-repo-issues",
					"url":          "https://github.com/example-owner/example-repo/issues/1",
					"version":      2.0,
				}}}
		},
	},
	{
		name: "unbind", command: "unbind",
		setup: func(t *testing.T, ws string) []string {
			prepareBindCase(t, ws)
			id := createForCase(t, ws)
			runJSON(t, ws, "bind", id, "example-owner/example-repo#1")
			return []string{"unbind", id}
		},
		want: func(string) []wantActivity {
			// bind の作業ログ 1 件は setup が足したもの。この操作が足すのは unbind の 1 件だけ。
			return []wantActivity{{"challenge", "C-1", "unbind",
				map[string]any{
					"external_key":   "example-owner/example-repo#1",
					"source_id":      "harness-repo-issues",
					"url":            "https://github.com/example-owner/example-repo/issues/1",
					"fingerprint":    "2:bound",
					"upstream_state": "open",
					"policy_state":   "in_policy",
				},
				map[string]any{"version": 3.0}}}
		},
	},
	{
		name: "T2 classify", command: "classify", transition: tableRow("T2", core.StatusUnclassified),
		setup: func(t *testing.T, ws string) []string {
			return []string{"classify", createForCase(t, ws), "--priority", "P1"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "classify",
				map[string]any{"priority": nil, "status": "unclassified"},
				map[string]any{"priority": "P1", "status": "classified", "version": 2.0}}}
		},
	},
	{
		name: "T3 plan", command: "plan", transition: tableRow("T3", core.StatusClassified),
		setup: func(t *testing.T, ws string) []string {
			id := createForCase(t, ws)
			runJSON(t, ws, "classify", id, "--priority", "P0")
			return []string{"plan", id, "--file", writePlanFileForTest(t, "do it")}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "plan",
				// S3（Issue #39）: 未設定（計画が無い）から値が入る初回は、
				// before にそのキーを null で載せる（classify の priority・edit
				// の urgency とそろえる）。
				map[string]any{"status": "classified", "plan_version": nil},
				map[string]any{"plan_version": 1.0, "status": "awaiting_plan_approval", "version": 3.0}}}
		},
	},
	{
		name: "T4 plan (resubmit)", command: "plan", transition: tableRow("T4", core.StatusAwaitingPlanApproval),
		setup: func(t *testing.T, ws string) []string {
			return []string{"plan", createPlannedForCase(t, ws), "--file", writePlanFileForTest(t, "do it again")}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "plan",
				map[string]any{"plan_version": 1.0},
				map[string]any{"plan_version": 2.0, "version": 4.0}}}
		},
	},
	{
		name: "T5 approve (plan)", command: "approve", transition: tableRow("T5", core.StatusAwaitingPlanApproval),
		setup: func(t *testing.T, ws string) []string {
			return []string{"approve", createPlannedForCase(t, ws)}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "approve",
				map[string]any{"status": "awaiting_plan_approval"},
				map[string]any{"approval_kind": "plan", "decision": "approved", "status": "in_progress", "target_version": 3.0, "version": 4.0}}}
		},
	},
	{
		name: "T6 reject (plan)", command: "reject", transition: tableRow("T6", core.StatusAwaitingPlanApproval),
		setup: func(t *testing.T, ws string) []string {
			return []string{"reject", createPlannedForCase(t, ws), "--reason", "r"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "reject",
				map[string]any{"status": "awaiting_plan_approval"},
				map[string]any{"approval_kind": "plan", "decision": "rejected", "reason": "r", "status": "classified", "target_version": 3.0, "version": 4.0}}}
		},
	},
	{
		name: "T23 pass", command: "pass", transition: tableRow("T23", core.StatusAwaitingPlanApproval),
		setup: func(t *testing.T, ws string) []string {
			return []string{"pass", createProposalForCase(t, ws)}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "pass",
				map[string]any{"status": "awaiting_plan_approval", "priority": "P0"},
				map[string]any{"approval_kind": "plan", "decision": "passed", "reason": nil, "upstream_updated_at": nil,
					"priority": "P4", "status": "classified", "target_version": 3.0, "version": 4.0}}}
		},
	},
	{
		name: "T7 submit", command: "submit", transition: tableRow("T7", core.StatusInProgress),
		setup: func(t *testing.T, ws string) []string {
			return []string{"submit", createWithStatusForCase(t, ws, "in_progress")}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "submit",
				map[string]any{"status": "in_progress"},
				map[string]any{"status": "verifying", "version": 2.0}}}
		},
	},
	{
		name: "T8 verify met", command: "verify", transition: tableRow("T8", core.StatusVerifying),
		setup: func(t *testing.T, ws string) []string {
			return []string{"verify", createWithStatusForCase(t, ws, "verifying"), "--result", "met"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "verify_met",
				map[string]any{"status": "verifying"},
				map[string]any{"status": "awaiting_completion_approval", "version": 2.0}}}
		},
	},
	{
		name: "T9 verify not_met", command: "verify", transition: tableRow("T9", core.StatusVerifying),
		setup: func(t *testing.T, ws string) []string {
			return []string{"verify", createWithStatusForCase(t, ws, "verifying"), "--result", "not_met"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "verify_not_met",
				map[string]any{"status": "verifying"},
				map[string]any{"status": "in_progress", "version": 2.0}}}
		},
	},
	{
		name: "T10 verify uncertain", command: "verify", transition: tableRow("T10", core.StatusVerifying),
		setup: func(t *testing.T, ws string) []string {
			return []string{"verify", createWithStatusForCase(t, ws, "verifying"), "--result", "uncertain", "--question", "q"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "verify_uncertain",
				map[string]any{"status": "verifying"},
				map[string]any{"question": "q", "status": "awaiting_human", "version": 2.0, "hold_id": "H-1", "hold_scope": "challenge"}}}
		},
	},
	holdFromCase("unclassified"),
	holdFromCase("classified"),
	holdFromCase("awaiting_plan_approval"),
	holdFromCase("in_progress"),
	holdFromCase("verifying"),
	withdrawFromCase("unclassified"),
	withdrawFromCase("classified"),
	withdrawFromCase("awaiting_plan_approval"),
	withdrawFromCase("in_progress"),
	withdrawFromCase("verifying"),
	withdrawFromCase("awaiting_completion_approval"),
	withdrawFromCase("awaiting_human"),
	{
		name: "T12 answer", command: "answer", transition: tableRow("T12", core.StatusAwaitingHuman),
		setup: func(t *testing.T, ws string) []string {
			id := createWithStatusForCase(t, ws, "verifying")
			runJSON(t, ws, "verify", id, "--result", "uncertain", "--question", "q")
			return []string{"answer", id, "--answer", "a"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "answer",
				// S3（Issue #39）: 未設定（保留の answer が無い）から値が入る
				// ので、before にそのキーを null で載せる。
				map[string]any{"status": "awaiting_human", "answer": nil},
				map[string]any{"answer": "a", "hold_id": "H-1", "status": "verifying", "version": 3.0}}}
		},
	},
	{
		// T19: 計画の承認待ちの課題の問い（計画の構造化した出力にある）への、推奨と違う選択肢の答え。
		name: "T19 answer (plan question)", command: "answer", transition: tableRow("T19", core.StatusAwaitingPlanApproval),
		setup: func(t *testing.T, ws string) []string {
			id := createPlannedForCase(t, ws)
			coretest.SetPlanSpec(t, ws, challengeIDToInternalID(t, id), 1, planAnswerCaseSpec)
			return []string{"answer", id, "--choice", "Q1=1"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "answer_plan",
				map[string]any{"status": "awaiting_plan_approval"},
				map[string]any{"status": "classified", "version": 4.0,
					"answers": []any{map[string]any{"question": 1.0, "choice": 1.0, "recommended": false}}}}}
		},
	},
	{
		// T17（#452）: 親が直接行う保留（分類済から）にある課題の完了の記録。保留は setup が立てる。
		name: "T17 complete-direct", command: "complete-direct", transition: tableRow("T17", core.StatusAwaitingHuman),
		setup: func(t *testing.T, ws string) []string {
			id := createWithStatusForCase(t, ws, "classified")
			runJSON(t, ws, "hold", id, "--question", "q", "--kind", "parent_direct")
			return []string{"complete-direct", id, "--artifact", "https://example.com/1", "--artifact", "o/r#2", "--note", "n"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "complete_direct",
				map[string]any{"status": "awaiting_human"},
				map[string]any{"artifacts": []any{"https://example.com/1", "o/r#2"}, "note": "n", "status": "awaiting_completion_approval", "version": 3.0}}}
		},
	},
	{
		// 引き取り中の最後のタスクを済みにすると、同じ書き込みで課題が検証中へ進む（T7）。
		name: "T7 task mark-done", command: "task mark-done", transition: tableRow("T7", core.StatusInProgress),
		setup: func(t *testing.T, ws string) []string {
			return []string{"task", "mark-done", takenOverTaskForCase(t, ws), "--pr", "https://github.com/o/r/pull/1"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{
				{"task", "T-1", "task_status", map[string]any{"status": "in_progress"}, map[string]any{"status": "verifying"}},
				{"task", "T-1", "task_complete", nil, map[string]any{"pr": "https://github.com/o/r/pull/1"}},
				{"challenge", "C-1", "submit", map[string]any{"status": "in_progress"},
					map[string]any{"completed_task": "T-1", "status": "verifying", "version": 3.0}},
			}
		},
	},
	{
		name: "T13 approve (completion, D12 with release)", command: "approve", transition: tableRow("T13", core.StatusAwaitingCompletionApproval),
		setup: func(t *testing.T, ws string) []string {
			id := awaitingCompletionWithReleasesForCase(t, ws)
			return []string{"approve", id}
		},
		want: func(string) []wantActivity {
			return []wantActivity{
				// D12: release ごとの承認と完了確認を別々のエントリとして残す。
				// 仕様はエントリの順を定めていないが、ここでは実装の記録順
				// （不可逆操作が先・課題が後）を固定する。順を変えたらここを直す。
				{"operation", "OP-1", "approve",
					map[string]any{"state": "pending"},
					map[string]any{"state": "approved", "version": 2.0}},
				{"operation", "OP-2", "approve",
					map[string]any{"state": "pending"},
					map[string]any{"state": "approved", "version": 2.0}},
				{"challenge", "C-1", "approve",
					map[string]any{"status": "awaiting_completion_approval"},
					map[string]any{"approval_kind": "completion", "decision": "approved", "status": "done", "target_version": 4.0, "version": 5.0}},
			}
		},
	},
	{
		name: "T14 approve --hold-release", command: "approve", transition: tableRow("T14", core.StatusAwaitingCompletionApproval),
		setup: func(t *testing.T, ws string) []string {
			id := awaitingCompletionWithReleasesForCase(t, ws)
			return []string{"approve", id, "--hold-release"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "approve_hold_release",
				map[string]any{"status": "awaiting_completion_approval"},
				map[string]any{"approval_kind": "completion", "decision": "approved", "status": "done", "target_version": 4.0, "version": 5.0}}}
		},
	},
	{
		name: "T15 reject (completion)", command: "reject", transition: tableRow("T15", core.StatusAwaitingCompletionApproval),
		setup: func(t *testing.T, ws string) []string {
			id := awaitingCompletionWithReleasesForCase(t, ws)
			return []string{"reject", id, "--reason", "r"}
		},
		want: func(string) []wantActivity {
			// 差し戻しは、その課題の未実行の本番反映を同じトランザクションで取り消す（OP-1・OP-2。ID の昇順）。
			closeRelease := func(id string) wantActivity {
				return wantActivity{"operation", id, "op_close",
					map[string]any{"state": "pending"},
					map[string]any{"state": "closed", "version": 2.0, "closed_reason": "challenge_rejected", "reason": "課題の完了が差し戻されたため、未実行のmain マージを取り消した"}}
			}
			return []wantActivity{closeRelease("OP-1"), closeRelease("OP-2"), {"challenge", "C-1", "reject",
				map[string]any{"status": "awaiting_completion_approval"},
				map[string]any{"approval_kind": "completion", "decision": "rejected", "reason": "r", "status": "in_progress", "target_version": 4.0, "version": 5.0,
					"withdrawn_releases": []any{"OP-1", "OP-2"}}}}
		},
	},
	{
		// flywheel budget（M3 S2）は課題の状態を変えず、承認の種類 budget の承認の記録と
		// entity=challenge・action=approve の作業ログを残す。
		name: "budget", command: "budget",
		setup: func(t *testing.T, ws string) []string {
			return []string{"budget", createBudgetTargetForCase(t, ws), "--impl-usd", "80", "--review-usd", "20"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "approve",
				map[string]any{"impl_budget_usd": nil, "review_budget_usd": nil},
				map[string]any{"approval_kind": "budget", "decision": "approved", "target_version": 1.0,
					"impl_budget_usd": 80.0, "review_budget_usd": 20.0}}}
		},
	},
	{
		name: "op add", command: "op add",
		setup: func(t *testing.T, ws string) []string {
			return []string{"op", "add", createForCase(t, ws), "--kind", "release", "--summary", "s", "--ref", "https://example.com/pr/1"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{
				{"operation", "OP-1", "op_add", nil,
					map[string]any{"kind": "release", "operation_id": "OP-1", "ref": "https://example.com/pr/1", "state": "pending", "summary": "s"}},
				// S2（Issue #39）: op add は課題の版も上げるため、その課題自身の
				// entity="challenge" のエントリも同じ操作で残る。
				{"challenge", "C-1", "op_add", nil,
					map[string]any{"operation_id": "OP-1", "version": 2.0}},
			}
		},
	},
	{
		name: "op add (no ref)", command: "op add",
		setup: func(t *testing.T, ws string) []string {
			return []string{"op", "add", createForCase(t, ws), "--kind", "external_send", "--summary", "s"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{
				{"operation", "OP-1", "op_add", nil,
					map[string]any{"kind": "external_send", "operation_id": "OP-1", "ref": nil, "state": "pending", "summary": "s"}},
				{"challenge", "C-1", "op_add", nil,
					map[string]any{"operation_id": "OP-1", "version": 2.0}},
			}
		},
	},
	{
		// 承認済みの release の実行（M4.5 S1）。実行済みになったときだけ entity=operation・action=op_execute を残す
		// （経路は cli）。
		name: "op exec", command: "op exec",
		setup: func(t *testing.T, ws string) []string {
			prepareExecWorkspace(t, ws)
			newReleaseGH(t, execHead).mergeOutside(t)
			return []string{"op", "exec"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"operation", "OP-1", "op_execute",
				map[string]any{"state": "approved"},
				map[string]any{"result": "already_merged", "state": "executed", "version": 3.0, "trigger": "op exec",
					"approved_head": execHead, "observed_head": execHead, "merge_commit": execMerged}}}
		},
	},
	{
		name: "approve <OP-ID>", command: "approve",
		setup: func(t *testing.T, ws string) []string {
			prepareReleaseWorkspace(t, ws)
			opID := addRelease(t, ws, createForCase(t, ws), "s", releasePRURL(1))
			return []string{"approve", opID}
		},
		want: func(string) []wantActivity {
			return []wantActivity{
				{"operation", "OP-1", "approve",
					map[string]any{"state": "pending"},
					map[string]any{"state": "approved", "version": 2.0}},
				// S2（Issue #39）: approve <OP-ID> も課題の版を上げるため、その
				// 課題自身の entity="challenge" のエントリも同じ操作で残る
				// （action は entity=operation 側の approve と紛れないよう
				// op_approve を使う）。
				{"challenge", "C-1", "op_approve", nil,
					map[string]any{"operation_id": "OP-1", "version": 3.0}},
			}
		},
	},
	{
		name: "reject <OP-ID>", command: "reject",
		setup: func(t *testing.T, ws string) []string {
			op := runJSON(t, ws, "op", "add", createForCase(t, ws), "--kind", "release", "--summary", "s")
			return []string{"reject", op["operation"].(map[string]any)["id"].(string), "--reason", "r"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{
				{"operation", "OP-1", "reject",
					map[string]any{"state": "pending"},
					map[string]any{"reason": "r", "state": "rejected", "version": 2.0}},
				{"challenge", "C-1", "op_reject", nil,
					map[string]any{"operation_id": "OP-1", "version": 3.0}},
			}
		},
	},
	{
		// #72: mark-read は未読の更新があるとき、読んだ時点の値を現在の
		// 観測値で上書きし upstream_read を記録する（docs/features/
		// m2-github-issue-ingest.md §上流の更新の観測と既読）。
		name: "mark-read", command: "mark-read",
		setup: func(t *testing.T, ws string) []string {
			id := createForCase(t, ws)
			bindSourceForDiscrepancyCase(t, ws, id, "o/r#1", "open", "in_policy")
			coretest.SetSourceBindingObservation(t, ws, challengeIDToInternalID(t, id), 3, "2026-09-25T08:00:00.000Z", 0, "")
			return []string{"mark-read", id}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "upstream_read",
				map[string]any{"read_comments_count": 0, "read_upstream_updated_at": nil},
				map[string]any{"read_comments_count": 3, "read_upstream_updated_at": "2026-09-25T08:00:00.000Z", "version": 2.0}}}
		},
	},
	{
		// #59: ingest は、選んだ（取り込めるものに合う）Issue から課題を作るたびに
		// ingest_create を記録する（§作業ログと版）。
		name: "ingest create", command: "ingest",
		setup: func(t *testing.T, ws string) []string {
			decl := `{
  "version": 1,
  "sources": [
    {"id": "worklog-source", "type": "github-issue", "repos": ["` + worklogIngestRepo + `"], "self_assignees": ["someone"]}
  ]
}`
			writeSourcesDeclaration(t, ws, decl)
			withFakeGHRoutesOnPATH(t, []fakeGHRoute{
				fakeGHListRoute(worklogIngestRepo, 1, fakeGHIssueListBody(t, []fakeGHIssue{
					{Number: 1, Title: "ingest smoke title", Body: "ingest smoke body", Reporter: "reporter", Repo: worklogIngestRepo},
				}), 0),
			})
			return []string{"ingest", worklogIngestRepo + "#1"}
		},
		want: func(string) []wantActivity {
			return []wantActivity{{"challenge", "C-1", "ingest_create", nil,
				map[string]any{
					"title":         "ingest smoke title",
					"description":   "ingest smoke body",
					"done_criteria": "",
					"urgency":       nil,
					"status":        "unclassified",
					"reporter":      "reporter",
					"external_key":  worklogIngestRepo + "#1",
				}}}
		},
	},
	{
		// #86: cycle は取り込みの段で ingest の追従と同じ core の処理を呼ぶが、新しい課題は作らないので
		// ingest_create を記録しない。分類・計画の段の遷移は経路 invoker で
		// 記録される（TestCycle_RecordsNoApprovalRejectionOrAnswerActivity が検証する）が、
		// この表の検査は経路 cli 固定のため、J1 が not_mine を返して遷移を起こさない設定にする。承認・差し戻し・回答は cycle からは記録されない。
		// 周の最後の段 backup は entity=cycle・action=backup を残す（テスト用のワークスペースは
		// Git の作業ツリーでないので outcome は not_git。M5 S1）。
		name: "cycle ingest follow-up", command: "cycle",
		setup: func(t *testing.T, ws string) []string {
			writePositionFileForTest(t, ws, "pos")
			writeAgentJSONForTest(t, ws, `{"position_file": "position.md"}`)
			writeSourcesDeclaration(t, ws, `{
  "version": 1,
  "sources": [
    {"id": "worklog-source", "type": "github-issue", "repos": ["`+worklogIngestRepo+`"], "self_assignees": ["someone"]}
  ]
}`)
			withFakeGHRoutesOnPATH(t, []fakeGHRoute{
				fakeGHListRoute(worklogIngestRepo, 1, fakeGHIssueListBody(t, []fakeGHIssue{
					{Number: 1, Title: "cycle ingest title", Body: "cycle ingest body", Reporter: "reporter", Repo: worklogIngestRepo},
				}), 0),
			})
			putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{{Match: fakeClaudeJ1Match, Tag: "J1", Stdout: j1NotMineFixture}}, "")
			// 進められるものが無いと周は始まらない（上流の課題は数えに入らない）ので、未分類の課題を 1 件置く（C-1）。
			createTitled(t, ws, "pre-existing")
			// 周の取り込みの段は取り込み済みの追従だけを行う。課題にするのは選んだ Issue だけなので、先に選ぶ（C-2）。
			runJSON(t, ws, "ingest", worklogIngestRepo+"#1")
			return []string{"cycle"}
		},
		want: func(string) []wantActivity {
			// 追従で上流に変化が無ければ作業ログは増えず、ingest_create も記録されない（新しい課題を作らない）。
			return []wantActivity{
				{"cycle", "Y-1", "backup", nil, map[string]any{"outcome": "not_git", "commit": nil, "detail": nil}}}
		},
	},
}

func TestWorklog_CasesCoverRegistrationTable(t *testing.T) {
	t.Parallel()
	registered := registeredCommands()
	mutating := map[string]bool{}
	for _, c := range worklogCases {
		if _, ok := registered[c.command]; !ok {
			t.Errorf("worklogCases %q names %q, which is not a registered command", c.name, c.command)
		}
		mutating[c.command] = true
	}
	for name := range worklogNoActivityMutationCommands {
		if _, ok := registered[name]; !ok {
			t.Errorf("worklogNoActivityMutationCommands has %q, which is not a registered command (stale entry?)", name)
		}
	}
	for name := range worklogReadOnlyCommands {
		if _, ok := registered[name]; !ok {
			t.Errorf("worklogReadOnlyCommands has %q, which is not a registered command (stale entry?)", name)
		}
	}
	for _, name := range sortedCommandNames(registered) {
		switch {
		case mutating[name] && (worklogReadOnlyCommands[name] || worklogNoActivityMutationCommands[name]):
			t.Errorf("command %q is both in worklogCases and in a no-activity list", name)
		case worklogReadOnlyCommands[name] && worklogNoActivityMutationCommands[name]:
			t.Errorf("command %q is in both worklogReadOnlyCommands and worklogNoActivityMutationCommands", name)
		case !mutating[name] && !worklogReadOnlyCommands[name] && !worklogNoActivityMutationCommands[name]:
			t.Errorf("registered command %q is neither covered by worklogCases nor listed in worklogReadOnlyCommands", name)
		}
	}
}

func TestWorklog_CasesCoverEveryTransitionTableRow(t *testing.T) {
	t.Parallel()
	covered := map[core.Transition]bool{}
	for _, c := range worklogCases {
		if c.transition != nil {
			covered[*c.transition] = true
		}
	}
	for _, row := range core.Table {
		if row.Restricted {
			continue // T18 は専用の core の書き込み（main マージの段・承認の ①）だけが使い、CLI のコマンドに対応しない。core のテストが作業ログを検証する。
		}
		if row.From == core.StatusAwaitingHuman && row.Op == core.OpHold {
			continue // 保留を重ねる行は、止める範囲を渡せる core の書き込みだけが使い、CLI の hold には対応しない（core のテストが作業ログを検証する）。
		}
		if !covered[row] {
			t.Errorf("transition %s (from %q, op %q) has no case in worklogCases", row.ID, row.From, row.Op)
		}
	}
}

// runCommandForWorklog は args（--workspace/--json を除く）を実行し、成功を
// 確かめる。本人確認つきのコマンドは疑似端末の子プロセスで、対象の ID を
// 確認入力として与えて実行する。
func runCommandForWorklog(t *testing.T, command string, args []string, ws string) {
	t.Helper()
	full := append(append([]string{}, args...), "--workspace", ws, "--json")
	if allCommandSuccessCases[command].needsTTY {
		target := confirmTargetFor(command, args)
		code, pty, stdout, stderr := runConfirmedChild(t, full, target)
		if code != 0 {
			t.Fatalf("args=%v exit=%d, want 0 (stdout=%q stderr=%q pty=%q)", args, code, stdout, stderr, pty)
		}
		return
	}
	var stdout, stderr bytes.Buffer
	if code := runWithLookPath(full, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t)); code != 0 {
		t.Fatalf("args=%v exit=%d, want 0 (stderr=%s)", args, code, stderr.String())
	}
}

// allActivities は `log --json`（課題 ID なし＝全件）の activities を返す。
func allActivities(t *testing.T, ws string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, a := range runJSON(t, ws, "log")["activities"].([]any) {
		out = append(out, a.(map[string]any))
	}
	return out
}

// requireJSONEqual は got（log --json の before/after）が want と同じ JSON 値で
// あることを検査する。want が nil なら null を期待する。
func requireJSONEqual(t *testing.T, what string, got any, want map[string]any) {
	t.Helper()
	var wantVal any
	if want != nil {
		b, err := json.Marshal(want)
		if err != nil {
			t.Fatalf("marshal want: %v", err)
		}
		if err := json.Unmarshal(b, &wantVal); err != nil {
			t.Fatalf("unmarshal want: %v", err)
		}
	}
	if !reflect.DeepEqual(got, wantVal) {
		gb, _ := json.Marshal(got)
		wb, _ := json.Marshal(wantVal)
		t.Errorf("%s = %s, want %s", what, gb, wb)
	}
}

// AC-63・AC-64: 変更系の全操作について、成功のたびに追加される作業ログの
// エントリを全項目（日時・actor・経路・本人確認の方式・対象・操作・変更前・
// 変更後）で検査する。本人確認の方式は、本人確認つきのコマンド（approve・
// reject・answer）なら tty_confirm、それ以外（本人確認のない操作）なら none。
func TestWorklog_EveryMutatingOperationRecordsAllFields(t *testing.T) {
	actor := resolveExpectedActor(t)
	for _, c := range worklogCases {
		t.Run(c.name, func(t *testing.T) {
			parallelTools(t, allCommandSuccessCases[c.command].needsTTY) // 偽の gh・claude の場所は t ごとに渡す（t.Setenv しない）。pty を使うケースは並列にしない（flywheel#578）
			// 期待値は core の定数ではなく仕様の文字列で書く（定数の値が変わっても
			// 気付けるように）。
			wantVerification := "none"
			if allCommandSuccessCases[c.command].needsTTY {
				wantVerification = "tty_confirm"
			}
			if c.transition != nil && c.transition.RequiresVerification != (wantVerification == "tty_confirm") {
				t.Fatalf("transition %s RequiresVerification=%v, but command %q needsTTY=%v", c.transition.ID, c.transition.RequiresVerification, c.command, allCommandSuccessCases[c.command].needsTTY)
			}

			ws := initializedWorkspace(t)
			args := c.setup(t, ws)
			if cmd, _, ok := matchCommand(args, defaultCommands()); !ok || strings.Join(cmd.Path, " ") != c.command {
				t.Fatalf("case command %q does not match the executed arguments %v", c.command, args)
			}
			before := allActivities(t, ws)

			start := time.Now().UTC().Truncate(time.Millisecond)
			runCommandForWorklog(t, c.command, args, ws)
			end := time.Now().UTC()

			added := allActivities(t, ws)[len(before):]
			want := c.want(actor)
			if len(added) != len(want) {
				t.Fatalf("added %d activities, want %d: %v", len(added), len(want), added)
			}
			for i, w := range want {
				a := added[i]
				label := func(field string) string { return fmt.Sprintf("activity[%d].%s", i, field) }
				atStr, _ := a["at"].(string)
				at, err := time.Parse(time.RFC3339Nano, atStr)
				if err != nil || FormatTimestamp(at) != atStr {
					t.Errorf("%s = %v, want the work-log timestamp format (err=%v)", label("at"), a["at"], err)
				} else if at.Before(start) || at.After(end) {
					t.Errorf("%s = %v, want within the command run [%v, %v]", label("at"), a["at"], start, end)
				}
				if a["actor"] != actor {
					t.Errorf("%s = %v, want %q", label("actor"), a["actor"], actor)
				}
				if a["channel"] != "cli" {
					t.Errorf("%s = %v, want %q", label("channel"), a["channel"], "cli")
				}
				if a["verification"] != wantVerification {
					t.Errorf("%s = %v, want %q", label("verification"), a["verification"], wantVerification)
				}
				if a["entity"] != w.entity || a["entity_id"] != w.entityID {
					t.Errorf("%s = %v %v, want %s %s", label("entity/entity_id"), a["entity"], a["entity_id"], w.entity, w.entityID)
				}
				if a["action"] != w.action {
					t.Errorf("%s = %v, want %q", label("action"), a["action"], w.action)
				}
				requireJSONEqual(t, label("before"), a["before"], w.before)
				if w.action == "backup" {
					// 控えの絶対パスは周ごとに変わる。ここでは形（HOME の一時の下の .json.gz）だけを見て、残りを比べる。
					if am, ok := a["after"].(map[string]any); ok {
						if p, _ := am["archive"].(string); !strings.HasSuffix(p, ".json.gz") {
							t.Errorf("%s: archive = %v, want a .json.gz path", label("after"), am["archive"])
						}
						delete(am, "archive")
					}
				}
				requireJSONEqual(t, label("after"), a["after"], w.after)
			}
			// 遷移を伴う操作は、課題のエントリの変更前・変更後の状態が遷移表の
			// 遷移元・遷移先と一致する（手書きの期待値と遷移表のずれを検出する）。
			// 状態が変わらない遷移（T4）は、変わった項目だけを持つため status を含まない。
			if c.transition != nil {
				requireStatusMatchesTransition(t, *c.transition, want)
			}
		})
	}
}

// 変更系でないコマンドは、成功しても作業ログを増やさず、ストアのファイルも
// 変えない（変更系を worklogReadOnlyCommands へ誤って分類すると落ちる）。
func TestWorklog_ReadOnlyCommandsAddNoActivityAndLeaveStoreUnchanged(t *testing.T) {
	for _, name := range sortedCommandNames(registeredCommands()) {
		if !worklogReadOnlyCommands[name] {
			continue
		}
		tc := allCommandSuccessCases[name]
		t.Run(name, func(t *testing.T) {
			ws := t.TempDir()
			if !tc.uninitialized {
				copyInitTemplate(t, ws)
			}
			args := tc.setup(t, ws)
			var before []map[string]any
			var storeBefore []byte
			dbPath := filepath.Join(ws, ".flywheel", "flywheel.db")
			if !tc.uninitialized {
				before = allActivities(t, ws)
				var err error
				if storeBefore, err = os.ReadFile(dbPath); err != nil {
					t.Fatalf("read store before: %v", err)
				}
			}
			runCommandForWorklog(t, name, args, ws)
			// ファイルの比較は log（作業ログの読み出し）を挟まずに行う。
			if !tc.uninitialized {
				storeAfter, err := os.ReadFile(dbPath)
				if err != nil {
					t.Fatalf("read store after: %v", err)
				}
				if !bytes.Equal(storeBefore, storeAfter) {
					t.Errorf("%s changed the store file", name)
				}
			}
			if added := allActivities(t, ws)[len(before):]; len(added) != 0 {
				t.Errorf("%s added %d activities, want 0: %v", name, len(added), added)
			}
		})
	}
}

// ストアを変えても作業ログに載せないコマンドは、成功しても作業ログを増やさない。
func TestWorklog_NoActivityMutationCommandsAddNoActivity(t *testing.T) {
	for _, name := range sortedCommandNames(registeredCommands()) {
		if !worklogNoActivityMutationCommands[name] {
			continue
		}
		tc := allCommandSuccessCases[name]
		t.Run(name, func(t *testing.T) {
			ws := t.TempDir()
			copyInitTemplate(t, ws)
			args := tc.setup(t, ws)
			before := allActivities(t, ws)
			runCommandForWorklog(t, name, args, ws)
			// 委譲の起動が残す、タスクの状態の変化の作業ログ（経路 invoker・entity=task・action=task_status）だけは、
			// この検査の対象から外す（core のテストが検証する）。それ以外の作業ログが増えたら落とす。
			var added []map[string]any
			for _, a := range allActivities(t, ws)[len(before):] {
				if a["channel"] == "invoker" && a["entity"] == "task" && a["action"] == "task_status" {
					continue
				}
				added = append(added, a)
			}
			if len(added) != 0 {
				t.Errorf("%s added %d activities, want 0: %v", name, len(added), added)
			}
		})
	}
}

// requireStatusMatchesTransition は、want のうち課題のエントリの status の
// 変更前・変更後が、遷移表の行 tr の遷移元・遷移先と一致することを検査する。
func requireStatusMatchesTransition(t *testing.T, tr core.Transition, want []wantActivity) {
	t.Helper()
	to := tr.Target.Fixed
	if tr.Target.ReturnToPrecedingHoldStatus {
		// T12 は「保留に入る直前の状態」へ戻る。T12 のケースの setup は
		// verifying から保留に入れている（setup を変えたらここも直す）。
		to = core.StatusVerifying
	}
	var beforeStatus, afterStatus any
	found := false
	for _, w := range want {
		if w.entity == "challenge" {
			if w.action != string(tr.Op) {
				t.Errorf("transition %s: want action %q, but the table says %q", tr.ID, w.action, tr.Op)
			}
			beforeStatus, afterStatus, found = w.before["status"], w.after["status"], true
			break
		}
	}
	if !found {
		t.Fatalf("transition %s: want has no challenge entry", tr.ID)
	}
	var wantBefore, wantAfter any
	if tr.From != core.NoStatus && tr.From != to {
		wantBefore = string(tr.From)
	}
	if tr.From != to {
		wantAfter = string(to)
	}
	if beforeStatus != wantBefore || afterStatus != wantAfter {
		t.Errorf("transition %s: want status %v -> %v, but the table says %v -> %v", tr.ID, beforeStatus, afterStatus, wantBefore, wantAfter)
	}
}
