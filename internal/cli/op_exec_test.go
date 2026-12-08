package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// このファイルは `flywheel op exec` と `cycle` の最初の段 `release`（M4.5 S1 #310）の CLI のテスト。
// 偽の gh（状態を持つ）と偽の claude を PATH の先頭に置き、本物は起動しない。

const (
	execHead   = "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678"
	execHead2  = "b2c3d4e5f60718293a4b5c6d7e8f901234567890"
	execMerged = "deadbeef00000000000000000000000000000000"
)

// releaseGH は PR o/r#1 を扱う、状態を持つ偽の gh。flywheel は反映先へ入れないので `gh pr merge` の経路は持たない
// （呼ばれたら失敗する）。flywheel の外で入った状態は mergeOutside で作る。
type releaseGH struct{ dir string }

func newReleaseGH(t *testing.T, head string) *releaseGH {
	t.Helper()
	dir := t.TempDir()
	g := &releaseGH{dir: dir}
	g.write(t, "head", head)
	g.write(t, "base", "main")
	script := fmt.Sprintf(`#!/bin/sh
D=%s
printf 'CALL %%s\n' "$*" >> "$D/calls.log"
case "$*" in
*repos/o/r/pulls/1)
  HEAD=$(cat "$D/head")
  BASE=$(cat "$D/base")
  if [ -f "$D/merged" ]; then
    printf '{"html_url":"https://github.com/o/r/pull/1","title":"PR","state":"closed","merged_at":"2026-10-23T00:00:00Z","base":{"ref":"%%s"},"head":{"sha":"%%s"},"mergeable":null,"merge_commit_sha":"%s"}' "$BASE" "$HEAD"
  else
    printf '{"html_url":"https://github.com/o/r/pull/1","title":"PR","state":"open","merged_at":null,"base":{"ref":"%%s"},"head":{"sha":"%%s"},"mergeable":true}' "$BASE" "$HEAD"
  fi
  exit 0;;
*check-runs*) echo '{"total_count":0,"check_runs":[]}'; exit 0;;
*status*) echo '{"state":"success","total_count":0,"statuses":[]}'; exit 0;;
*) echo "fake gh: no route for: $*" >&2; exit 1;;
esac
`, shellSingleQuote(dir), execMerged)
	if err := writeExecutable(filepath.Join(dir, "gh"), []byte(script)); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}
	addToolDir(t, dir)
	return g
}

func (g *releaseGH) write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(g.dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// mergeOutside は PR が flywheel の外で反映先へ入った状態にする。
func (g *releaseGH) mergeOutside(t *testing.T) { t.Helper(); g.write(t, "merged", "1") }

func (g *releaseGH) calls(t *testing.T) []string {
	return readFakeGHCallLog(t, filepath.Join(g.dir, "calls.log"))
}

// writeCalls は反映先へ書き込む gh の呼び出し（pr merge・update-branch）。flywheel は呼ばない。
func (g *releaseGH) writeCalls(t *testing.T) []string {
	var out []string
	for _, c := range g.calls(t) {
		if strings.Contains(c, "pr merge") || strings.Contains(c, "update-branch") {
			out = append(out, c)
		}
	}
	return out
}

// execWorkspace は宣言（agent.json・connectors.json）を置いたワークスペースに、状態 done の課題と
// 承認済みの release（PR o/r#1・承認した head は execHead）を 1 件作る。
func execWorkspace(t *testing.T) (ws, challengeID, opID string) {
	t.Helper()
	ws = setupWorkspaceWithPosition(t)
	challengeID, opID = prepareExecWorkspace(t, ws)
	return ws, challengeID, opID
}

// prepareExecWorkspace は初期化済みの ws に execWorkspace と同じ内容を置く（agent.json も書く）。
func prepareExecWorkspace(t *testing.T, ws string) (challengeID, opID string) {
	t.Helper()
	writePositionFileForTest(t, ws, "pos")
	writeAgentJSONForTest(t, ws, `{"position_file": "position.md"}`)
	declareReleaseRepo(t, ws)
	challengeID = createWithStatusForCase(t, ws, "done")
	op := coretest.InsertApprovedRelease(t, ws, challengeIDToInternalID(t, challengeID), releasePRURL(1), execHead, "2026-10-22T00:00:00.000Z")
	return challengeID, fmt.Sprintf("OP-%d", op)
}

func execItems(t *testing.T, doc map[string]any) (phase map[string]any, items, notStarted []any) {
	t.Helper()
	phase, ok := doc["phase"].(map[string]any)
	if !ok {
		t.Fatalf("doc has no phase object: %#v", doc)
	}
	items, _ = phase["items"].([]any)
	notStarted, _ = phase["not_started"].([]any)
	return phase, items, notStarted
}

func opExecEnvelope(t *testing.T, ws string, wantExit int, wantCode ErrorCode, args ...string) {
	t.Helper()
	requireJSONErrorEnvelope(t, append(append([]string{"op", "exec"}, args...), "--workspace", ws), wantExit, wantCode)
}

// 承認した head のまま flywheel の外で反映先へ入った PR は already_merged で実行済みになり、show にマージの
// コミットが出る。出力は {"phase": {…}} の形で、items は 8 つのキーを持つ。gh は書き込まず、claude は起動しない。
func TestOpExec_ApprovedReleaseEnteredOutsideIsExecutedAndShowsTheMergeCommit(t *testing.T) {
	parallelTools(t, false)
	ws, cid, op := execWorkspace(t)
	gh := newReleaseGH(t, execHead)
	gh.mergeOutside(t)
	// 生きている別の保持者が排他ロックを持っていても、op exec は取らないので実行できる。
	holder := coretest.InsertCycle(t, ws, "other-cycle", 300_000_000, nowStamp())
	coretest.InsertLock(t, ws, holder, int64(os.Getpid()), currentHost(t), nowStamp(), nowStamp())
	claudeLog := filepath.Join(t.TempDir(), "claude.log")
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{{Match: "", Tag: "ANY", Stdout: `{}`}}, claudeLog)

	doc := runJSON(t, ws, "op", "exec")

	phase, items, notStarted := execItems(t, doc)
	if len(doc) != 1 || phase["phase"] != "release" || phase["skipped"] != false {
		t.Errorf("doc = %#v, want only {phase: {phase: release, skipped: false, …}}", doc)
	}
	if len(items) != 1 || len(notStarted) != 0 {
		t.Fatalf("items = %v, not_started = %v, want one item", items, notStarted)
	}
	it := items[0].(map[string]any)
	if len(it) != 8 {
		t.Errorf("item keys = %v, want the 8 documented keys", it)
	}
	if v, ok := it["route"]; !ok || v != nil {
		t.Errorf("item[route] = %v (present=%v), want null until a route exists", v, ok)
	}
	want := map[string]any{"operation_id": op, "challenge_id": cid, "result": "already_merged", "approved_head": execHead,
		"observed_head": execHead, "merge_commit": execMerged, "consecutive_failures": float64(0)}
	for k, v := range want {
		if it[k] != v {
			t.Errorf("item[%s] = %v, want %v", k, it[k], v)
		}
	}
	if w := gh.writeCalls(t); len(w) != 0 {
		t.Errorf("gh was asked to write to the upstream: %v", w)
	}

	shown := runJSON(t, ws, "show", cid)["operations"].([]any)[0].(map[string]any)
	if shown["state"] != "executed" || shown["merge_commit"] != execMerged {
		t.Errorf("show operation = %v, want state executed and merge_commit %s", shown, execMerged)
	}
	if got := readOrderLog(t, claudeLog); len(got) != 0 {
		t.Errorf("claude was invoked by op exec: %v", got)
	}
	triggers, locks := coretest.CycleTriggers(t, ws)
	if len(triggers) != 2 || triggers[1] != "op exec" || locks != 1 {
		t.Errorf("cycle triggers = %v, locks = %d, want the holder's row plus one 'op exec' row and the holder's lock untouched", triggers, locks)
	}
}

// 受入基準: CLAUDECODE を設定し標準入力をパイプにした子プロセスとして起動しても実行する。
func TestOpExec_RunsUnderClaudeCodeWithPipedStdin(t *testing.T) {
	parallelTools(t, false)
	ws, _, _ := execWorkspace(t)
	gh := newReleaseGH(t, execHead)
	gh.mergeOutside(t)

	code, stdout, stderr := runPiped(t, []string{"op", "exec", "--workspace", ws, "--json"}, claudeCodeEnvVar+"=1")

	if code != 0 || !strings.Contains(stdout, `"result":"already_merged"`) {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s, want already_merged", code, stdout, stderr)
	}
}

// 委譲の目印のある環境は verification_rejected で終わり、gh を呼ばず、試行の行も周の行も作らない。
func TestOpExec_DelegatedEnvIsRejectedBeforeAnythingRuns(t *testing.T) {
	ws, _, _ := execWorkspace(t)
	gh := newReleaseGH(t, execHead)
	t.Setenv(core.DelegatedRunEnvVar, "R-7")

	var stdout, stderr bytes.Buffer
	code := runWithLookPath([]string{"op", "exec", "--workspace", ws, "--json"}, strings.NewReader(""), &stdout, &stderr, defaultCommands(), lookPathFor(t))

	if code != 1 || !strings.Contains(stderr.String(), `"code":"verification_rejected"`) {
		t.Errorf("exit = %d, stderr = %s, want 1 / verification_rejected", code, stderr.String())
	}
	if calls := gh.calls(t); len(calls) != 0 {
		t.Errorf("gh was called: %v", calls)
	}
	if triggers, _ := coretest.CycleTriggers(t, ws); len(triggers) != 0 {
		t.Errorf("cycle rows = %v, want none", triggers)
	}
	if n := coretest.CountOperationExecutions(t, ws); n != 0 {
		t.Errorf("operation_execution rows = %d, want 0", n)
	}
}

// connectors.json が無ければ config_not_found、無くした項目 merge_method が残っていれば外部を呼ばず config_invalid（removed）。
func TestOpExec_ConnectorsMissingOrMergeMethodRemoved(t *testing.T) {
	parallelTools(t, false)
	t.Run("config_not_found", func(t *testing.T) {
		ws := setupWorkspaceWithPosition(t)
		gh := newReleaseGH(t, execHead)
		opExecEnvelope(t, ws, 2, CodeConfigNotFound)
		if len(gh.calls(t)) != 0 {
			t.Errorf("gh was called: %v", gh.calls(t))
		}
	})
	t.Run("config_invalid", func(t *testing.T) {
		ws, _, _ := execWorkspace(t)
		writeConnectorsJSONForTest(t, ws, strings.Replace(releaseConnectorsFixture,
			`"default_branch": "main",`, `"default_branch": "main", "merge_method": "squash",`, 1))
		gh := newReleaseGH(t, execHead)
		code, _, stderr := runPiped(t, []string{"op", "exec", "--workspace", ws, "--json"})
		if code != 2 || !strings.Contains(stderr, "merge_method") || !strings.Contains(stderr, "removed") {
			t.Errorf("stderr = %s, want the removed key merge_method named with the word removed", stderr)
		}
		if len(gh.calls(t)) != 0 {
			t.Errorf("gh was called: %v", gh.calls(t))
		}
		if triggers, _ := coretest.CycleTriggers(t, ws); len(triggers) != 0 {
			t.Errorf("cycle rows = %v, want none", triggers)
		}
	})
}

// 存在しない <OP-ID> は終了コード 1・not_found（外部を呼ばない）。
func TestOpExec_UnknownOperationIsNotFound(t *testing.T) {
	parallelTools(t, false)
	ws, _, _ := execWorkspace(t)
	gh := newReleaseGH(t, execHead)
	opExecEnvelope(t, ws, 1, CodeNotFound, "OP-99")
	if len(gh.writeCalls(t)) != 0 {
		t.Errorf("gh pr merge was called: %v", gh.writeCalls(t))
	}
}

// release 以外・approved でない操作は、外部を呼ばず not_started に not_executable と `kind=… state=…` で示し、終了コード 0。
func TestOpExec_NotExecutableOperationsAreReportedWithDetail(t *testing.T) {
	parallelTools(t, false)
	ws, cid, _ := execWorkspace(t)
	gh := newReleaseGH(t, execHead)
	del := fmt.Sprintf("OP-%d", coretest.InsertReleaseOperation(t, ws, challengeIDToInternalID(t, cid), releasePRURL(1), "pending"))
	other := runJSON(t, ws, "op", "add", createForCase(t, ws), "--kind", "delete", "--summary", "d")["operation"].(map[string]any)["id"].(string)

	doc := runJSON(t, ws, "op", "exec", del)
	_, items, ns := execItems(t, doc)
	if len(items) != 0 || len(ns) != 1 {
		t.Fatalf("items = %v, not_started = %v", items, ns)
	}
	n := ns[0].(map[string]any)
	if n["reason"] != "not_executable" || n["operation_id"] != del || n["detail"] != "kind=release state=pending" || n["challenge_id"] != cid {
		t.Errorf("not_started[0] = %v", n)
	}

	doc = runJSON(t, ws, "op", "exec", other)
	_, _, ns = execItems(t, doc)
	if n := ns[0].(map[string]any); n["reason"] != "not_executable" || n["detail"] != "kind=delete state=pending" {
		t.Errorf("not_started[0] = %v, want not_executable kind=delete state=pending", n)
	}

	// AC-60: 承認済みでも release 以外は実行しない。
	coretest.SetOperationState(t, ws, int64(mustAtoi(t, strings.TrimPrefix(other, "OP-"))), "approved")
	doc = runJSON(t, ws, "op", "exec", other)
	_, items, ns = execItems(t, doc)
	if len(items) != 0 || len(ns) != 1 {
		t.Fatalf("items = %v, not_started = %v, want only one not_started", items, ns)
	}
	if n := ns[0].(map[string]any); n["reason"] != "not_executable" || n["detail"] != "kind=delete state=approved" {
		t.Errorf("not_started[0] = %v, want not_executable kind=delete state=approved", n)
	}
	if n := coretest.CountOperationExecutions(t, ws); n != 0 {
		t.Errorf("operation_execution rows = %d, want 0", n)
	}
	if len(gh.calls(t)) != 0 {
		t.Errorf("gh was called for a non-executable operation: %v", gh.calls(t))
	}
}

// 終わっていない生きた試行があれば、理由 in_progress と試行の ID を detail に出して飛ばす。
func TestOpExec_OpenLiveAttemptIsInProgress(t *testing.T) {
	parallelTools(t, false)
	ws, _, op := execWorkspace(t)
	gh := newReleaseGH(t, execHead)
	attempt := coretest.InsertOperationExecution(t, ws, int64(mustAtoi(t, strings.TrimPrefix(op, "OP-"))), coretest.ExecutionAttempt{
		StartedAt: nowStamp(), ApprovedHead: execHead, PID: int64(os.Getpid()), Host: currentHost(t),
	})

	doc := runJSON(t, ws, "op", "exec")

	_, items, ns := execItems(t, doc)
	if len(items) != 0 || len(ns) != 1 {
		t.Fatalf("items = %v, not_started = %v", items, ns)
	}
	n := ns[0].(map[string]any)
	if n["reason"] != "in_progress" || n["operation_id"] != op || n["detail"] != fmt.Sprintf("%d", attempt) {
		t.Errorf("not_started[0] = %v, want in_progress with the attempt ID %d", n, attempt)
	}
	if len(gh.writeCalls(t)) != 0 {
		t.Errorf("merge calls = %v", gh.writeCalls(t))
	}
}

// ID を省くと承認済みで未実行の release を ID の昇順に試す。待つ結果だけで終わっても終了コード 0。
func TestOpExec_WithoutIDTriesEveryApprovedReleaseInIDOrder(t *testing.T) {
	parallelTools(t, false)
	ws, cid, op1 := execWorkspace(t)
	op2 := fmt.Sprintf("OP-%d", coretest.InsertApprovedRelease(t, ws, challengeIDToInternalID(t, cid), releasePRURL(1), execHead, "2026-10-22T00:00:01.000Z"))
	newReleaseGH(t, execHead).mergeOutside(t)

	doc := runJSON(t, ws, "op", "exec")

	_, items, _ := execItems(t, doc)
	if len(items) != 2 || items[0].(map[string]any)["operation_id"] != op1 || items[1].(map[string]any)["operation_id"] != op2 {
		t.Fatalf("items = %v, want %s then %s", items, op1, op2)
	}
	// どちらも PR が承認した head で反映先へ入っているので already_merged。
	if items[0].(map[string]any)["result"] != "already_merged" || items[1].(map[string]any)["result"] != "already_merged" {
		t.Errorf("results = %v, %v", items[0].(map[string]any)["result"], items[1].(map[string]any)["result"])
	}
}

// 待つ結果（waiting_outside）だけで終わった op exec も終了コード 0 で、release は approved のまま残る。
// 経路は outside で、gh は読み取りしか呼ばない。2 回目からは試行の行を増やさず、始めなかった理由 waiting_outside で返る。
func TestOpExec_WaitingOutsideExitsZeroAndAddsNoRowTheSecondTime(t *testing.T) {
	parallelTools(t, false)
	ws, cid, op := execWorkspace(t)
	gh := newReleaseGH(t, execHead)

	doc := runJSON(t, ws, "op", "exec")

	_, items, notStarted := execItems(t, doc)
	if len(items) != 1 || len(notStarted) != 0 {
		t.Fatalf("items = %v, not_started = %v, want one item", items, notStarted)
	}
	it := items[0].(map[string]any)
	if it["result"] != "waiting_outside" || it["route"] != "outside" || it["consecutive_failures"] != float64(0) {
		t.Fatalf("item = %v, want waiting_outside on the outside route", it)
	}
	if got := runJSON(t, ws, "show", cid)["operations"].([]any)[0].(map[string]any)["state"]; got != "approved" {
		t.Errorf("operation state = %v, want approved", got)
	}

	doc = runJSON(t, ws, "op", "exec", op)
	_, items, notStarted = execItems(t, doc)
	if len(items) != 0 || len(notStarted) != 1 {
		t.Fatalf("2nd run: items = %v, not_started = %v, want only a not_started", items, notStarted)
	}
	ns := notStarted[0].(map[string]any)
	if ns["reason"] != "waiting_outside" || ns["operation_id"] != op {
		t.Errorf("not_started[0] = %v, want waiting_outside for %s", ns, op)
	}
	if n := coretest.CountOperationExecutions(t, ws); n != 1 {
		t.Errorf("operation_execution rows = %d, want 1", n)
	}
	if w := gh.writeCalls(t); len(w) != 0 {
		t.Errorf("gh was asked to write to the upstream: %v", w)
	}
}

// AC-79: 承認の後に push された release は、取り消され（status に承認待ちで出る）、承認し直すと
// 次の op exec で実行の対象になる。承認し直しの head は GitHub が返す新しい head。
func TestOpExec_CancelledReleaseReapprovedIsExecutedByTheNextRun(t *testing.T) {
	parallelTools(t, false)
	ws, _, op := execWorkspace(t)
	gh := newReleaseGH(t, execHead2) // 承認の後に push されて head が変わっている

	doc := runJSON(t, ws, "op", "exec")

	_, items, _ := execItems(t, doc)
	if len(items) != 1 || items[0].(map[string]any)["result"] != "head_changed" || items[0].(map[string]any)["observed_head"] != execHead2 {
		t.Fatalf("items = %v, want one head_changed observing %s", items, execHead2)
	}
	if w := gh.writeCalls(t); len(w) != 0 {
		t.Fatalf("gh was asked to write for a changed head: %v", w)
	}
	st := runJSON(t, ws, "status")
	if !strings.Contains(fmt.Sprint(st["needs_human"]), op) {
		t.Errorf("status.needs_human = %v, want %s listed as awaiting approval", st["needs_human"], op)
	}
	if got := runJSON(t, ws, "op", "exec"); len(got) == 0 {
		t.Fatal("empty doc")
	} else if _, items, _ := execItems(t, got); len(items) != 0 {
		t.Errorf("a cancelled (pending) release was executed again: %v", items)
	}

	// 承認し直す（LLM の口。承認の ① が GitHub の現在の head を記録する）。
	code, _, stderr := runPiped(t, []string{"approve", op, "--relayed", "--session", "s", "--quote", "マージしてください", "--workspace", ws, "--json"})
	if code != 0 {
		t.Fatalf("re-approve: exit = %d, stderr = %s", code, stderr)
	}
	gh.mergeOutside(t)
	doc = runJSON(t, ws, "op", "exec")
	_, items, _ = execItems(t, doc)
	if len(items) != 1 || items[0].(map[string]any)["result"] != "already_merged" || items[0].(map[string]any)["approved_head"] != execHead2 {
		t.Fatalf("items = %v, want already_merged with approved_head %s", items, execHead2)
	}
}

// cycle の最初の段は release で、取り込みより前。接続ツールの宣言が無ければ skipped。
func TestCycle_ReleasePhaseIsFirstAndExecutesInsideTheCycle(t *testing.T) {
	parallelTools(t, false)
	ws, _, op := execWorkspace(t)
	gh := newReleaseGH(t, execHead)
	gh.mergeOutside(t)
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")

	doc := cycleDoc(t, ws)

	phases := doc["phases"].([]any)
	if phases[0].(map[string]any)["phase"] != "release" || phases[1].(map[string]any)["phase"] != "settle" || phases[2].(map[string]any)["phase"] != "run" {
		t.Fatalf("phases = %v, want release, settle, run first", phaseNames(phases))
	}
	rel := phases[0].(map[string]any)
	items := rel["items"].([]any)
	if rel["skipped"] != false || len(items) != 1 || items[0].(map[string]any)["operation_id"] != op || items[0].(map[string]any)["result"] != "already_merged" {
		t.Errorf("release phase = %v", rel)
	}
	if w := gh.writeCalls(t); len(w) != 0 {
		t.Errorf("gh was asked to write to the upstream: %v", w)
	}
	if triggers, _ := coretest.CycleTriggers(t, ws); len(triggers) != 1 || triggers[0] != "manual" {
		t.Errorf("cycle triggers = %v", triggers)
	}
}

// M3 の AC-146（M4.5 の序数ではない）: 承認済みの release があっても、生きている保持者が排他を持っている間の cycle は locked で
// 終わり、gh pr merge を呼ばず、試行の行も作らない（release の段は cycle のロックの中で動く）。
func TestCycle_LiveHolder_ReleaseIsNotExecuted(t *testing.T) {
	parallelTools(t, false)
	ws, _, _ := execWorkspace(t)
	gh := newReleaseGH(t, execHead)
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")
	holder := coretest.InsertCycle(t, ws, "other-cycle", 300_000_000, nowStamp())
	coretest.InsertLock(t, ws, holder, int64(os.Getpid()), currentHost(t), nowStamp(), nowStamp())

	requireJSONErrorEnvelope(t, []string{"cycle", "--workspace", ws}, 1, CodeLocked)

	if calls := gh.calls(t); len(calls) != 0 {
		t.Errorf("gh was called while the exclusive lock was held: %v", calls)
	}
	if n := coretest.CountOperationExecutions(t, ws); n != 0 {
		t.Errorf("operation_execution rows = %d, want 0", n)
	}
	if h, found := coretest.CycleLockHolder(t, ws); !found || h != holder {
		t.Errorf("lock holder = %d (found=%v), want the original holder %d", h, found, holder)
	}
}

func TestCycle_ReleasePhaseIsSkippedWithoutConnectors(t *testing.T) {
	parallelTools(t, false)
	ws := setupWorkspaceWithPosition(t)
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{j1RouteMine("P1")}, "")
	createTitled(t, ws, "t") // 進められるものが無いと周は始まらない
	seedExecWork(t, ws)

	doc := cycleDoc(t, ws)

	rel := cyclePhase(t, doc, "release")
	if rel["skipped"] != true || len(rel["items"].([]any)) != 0 || len(rel["not_started"].([]any)) != 0 {
		t.Errorf("release phase = %v, want skipped with no items", rel)
	}
}

// 無くした項目 merge_method が残っていれば cycle は周を始める前に config_invalid で終わる（周の行も gh の呼び出しも無い）。
func TestCycle_InvalidMergeMethodFailsBeforeTheCycleStarts(t *testing.T) {
	parallelTools(t, false)
	ws, _, _ := execWorkspace(t)
	writeConnectorsJSONForTest(t, ws, strings.Replace(releaseConnectorsFixture,
		`"default_branch": "main",`, `"default_branch": "main", "merge_method": "squash",`, 1))
	gh := newReleaseGH(t, execHead)
	requireJSONErrorEnvelope(t, []string{"cycle", "--workspace", ws}, 2, CodeConfigInvalid)
	if len(gh.calls(t)) != 0 {
		t.Errorf("gh was called: %v", gh.calls(t))
	}
	if triggers, _ := coretest.CycleTriggers(t, ws); len(triggers) != 0 {
		t.Errorf("cycle rows = %v, want none", triggers)
	}
}

// release の段の not_started は operation_id を常に持ち、それ以外の段の not_started は持たない。
func TestCycle_NotStartedOperationIDOnlyInTheReleasePhase(t *testing.T) {
	parallelTools(t, false)
	ws, _, op := execWorkspace(t)
	newReleaseGH(t, execHead)
	coretest.InsertOperationExecution(t, ws, int64(mustAtoi(t, strings.TrimPrefix(op, "OP-"))), coretest.ExecutionAttempt{
		StartedAt: nowStamp(), ApprovedHead: execHead, PID: int64(os.Getpid()), Host: currentHost(t),
	})
	// 周の上限 1.5・1 回 0.8 の費用: 2 件目の分類は cycle_budget で起動できず、release 以外の段にも not_started ができる。
	writeAgentJSONForTest(t, ws, `{"position_file": "position.md", "cycle_budget_usd": 1.5}`)
	createTitled(t, ws, "a")
	createTitled(t, ws, "b")
	putRoutedFakeClaudeOnPATH(t, []fakeClaudeRoute{{Match: fakeClaudeJ1Match, Tag: "J1",
		Stdout: `{"is_error":false,"total_cost_usd":0.8,"structured_output":{"verdict":"not_mine","reason":"r"}}`}}, "")

	doc := cycleDoc(t, ws)

	sawRelease, sawOther := false, false
	for _, p := range allPhases(t, doc) {
		pm := p.(map[string]any)
		nsList, _ := pm["not_started"].([]any)
		if pm["phase"] == "release" {
			sawRelease = len(nsList) >= 1 // 回りごとに積まれる
		}
		if pm["phase"] != "release" && len(nsList) > 0 {
			sawOther = true
		}
		for _, n := range nsList {
			_, has := n.(map[string]any)["operation_id"]
			if pm["phase"] == "release" && !has || pm["phase"] != "release" && has {
				t.Errorf("phase %v not_started %v: operation_id presence = %v", pm["phase"], n, has)
			}
		}
	}
	if !sawRelease {
		t.Errorf("release phase did not report the in_progress release: %v", doc["phases"])
	}
	if !sawOther {
		t.Errorf("no not_started element outside the release phase was produced: %v", doc["phases"])
	}
}

func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		t.Fatalf("atoi(%q): %v", s, err)
	}
	return n
}

func phaseNames(phases []any) []string {
	var out []string
	for _, p := range phases {
		out = append(out, fmt.Sprint(p.(map[string]any)["phase"]))
	}
	return out
}

// AC-217: op exec が作った周の ID を、取り消しの発生が持つ。
func TestOpExec_CancelOccurrenceCarriesTheCycleID(t *testing.T) {
	parallelTools(t, false)
	ws, _, _ := execWorkspace(t)
	newReleaseGH(t, execHead2) // 承認の後に push されて head が変わっている

	runJSON(t, ws, "op", "exec")

	ids := coretest.OccurrenceCycleIDs(t, ws)
	cycles := coretest.CycleIDsByTrigger(t, ws, "op exec")
	if len(ids) != 1 || len(cycles) != 1 || ids[0] != cycles[0] {
		t.Fatalf("occurrence cycle ids = %v, want the 'op exec' cycle %v", ids, cycles)
	}
}

// reflectToolConnectorsFixture は、成果物のリポジトリ o/r に反映の依頼の口（commands.reflect）を持つ委譲先 tool を宣言する。
const reflectToolConnectorsFixture = `{
  "version": 1,
  "connectors": [
    {"id": "tool", "form": "cli", "permission_mode": "default",
     "commands": {
       "start": ["tool", "start", "--challenge", "{challenge_id}"],
       "status": ["tool", "status", "{run_id}"],
       "resume": ["tool", "resume", "{run_id}", "--choice", "{choice}", "--note", "{note}", "--approved-ref", "{approved_ref}"],
       "cancel": ["tool", "cancel", "{run_id}"],
       "reflect": ["tool", "reflect", "--artifact", "{artifact_ref}", "--challenge", "{challenge_id}"]
     },
     "contract_version": 1,
     "operations": [{"id": "impl", "interactive": false, "child_may_decide": true, "artifacts": "pr"}]}
  ],
  "repos": [
    {"name": "r-repo", "remote": "o/r", "default_branch": "main", "connector": "tool", "slots": {"provider": "worktree", "base": "wt", "count": 1}}
  ]
}`

// putFakeReflectToolWithStatusOnPATH は reflect で実行 ID ext-r1 の running を返し、status で statusState、cancel で cancelled を返す偽の委譲先 tool を
// PATH の先頭に置く。呼び出しは log へ 1 行ずつ残す（サイクルは、委譲先が作業している間は回りを重ねて待つので、サイクルが終わるまでを試験する試験は、
// status で終わりの状態を返す）。
func putFakeReflectToolWithStatusOnPATH(t *testing.T, log, statusState string) {
	t.Helper()
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + shellSingleQuote(log) + "\n" +
		"case \"$1\" in\n" +
		"reflect) printf '{\"contract_version\":1,\"run_id\":\"ext-r1\",\"state\":\"running\",\"summary\":\"s\"}\\n';;\n" +
		"status) printf '{\"contract_version\":1,\"run_id\":\"%s\",\"state\":\"" + statusState + "\",\"summary\":\"s\"}\\n' \"$2\";;\n" +
		"cancel) printf '{\"contract_version\":1,\"run_id\":\"%s\",\"state\":\"cancelled\",\"summary\":\"s\"}\\n' \"$2\";;\n" +
		"*) exit 1;;\n" +
		"esac\n"
	dir := t.TempDir()
	if err := writeExecutable(filepath.Join(dir, "tool"), []byte(script)); err != nil {
		t.Fatalf("write fake tool: %v", err)
	}
	addToolDir(t, dir)
}

// reflectWorkspace は execWorkspace に、反映の依頼の口を持つ宣言と偽の tool を足す。
func reflectWorkspace(t *testing.T) (ws, cid, op string, toolLog func() []string) {
	t.Helper()
	return reflectWorkspaceWithStatus(t, "running")
}

// reflectWorkspaceWithStatus は reflectWorkspace の、偽の tool の status が statusState を返す版。
func reflectWorkspaceWithStatus(t *testing.T, statusState string) (ws, cid, op string, toolLog func() []string) {
	t.Helper()
	ws, cid, op = execWorkspace(t)
	writeConnectorsJSONForTest(t, ws, reflectToolConnectorsFixture)
	if err := os.MkdirAll(filepath.Join(ws, "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "tool.log")
	putFakeReflectToolWithStatusOnPATH(t, log, statusState)
	return ws, cid, op, func() []string { return readOrderLog(t, log) }
}

// 反映の依頼の口があるリポジトリの承認済みの反映の操作は、op exec で commands.reflect を呼んで反映の依頼を始め（reflect_started・
// route が reflect_request・承認は保つ）、次の op exec は依頼の状態を読んで待つ。flywheel は反映先へ書かない。
func TestOpExec_AnEntranceStartsAReflectRequestAndTheNextRunReadsIt(t *testing.T) {
	parallelTools(t, false)
	ws, cid, op, toolLog := reflectWorkspace(t)
	gh := newReleaseGH(t, execHead)

	_, items, _ := execItems(t, runJSON(t, ws, "op", "exec"))
	if len(items) != 1 {
		t.Fatalf("items = %v, want one", items)
	}
	it := items[0].(map[string]any)
	if it["result"] != "reflect_started" || it["route"] != "reflect_request" || it["consecutive_failures"] != float64(0) {
		t.Fatalf("item = %v, want reflect_started on the reflect_request route", it)
	}
	if got := runJSON(t, ws, "show", cid)["operations"].([]any)[0].(map[string]any)["state"]; got != "approved" {
		t.Errorf("operation state = %v, want approved", got)
	}

	_, items, _ = execItems(t, runJSON(t, ws, "op", "exec", op))
	it = items[0].(map[string]any)
	if it["result"] != "waiting_delegate" || it["route"] != "reflect_request" {
		t.Fatalf("2nd run item = %v, want waiting_delegate on the reflect_request route", it)
	}
	calls := toolLog()
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "reflect --artifact "+releasePRURL(1)+" --challenge "+cid) || calls[1] != "status ext-r1" {
		t.Errorf("tool calls = %q, want one reflect for the PR and then a status read", calls)
	}
	if w := gh.writeCalls(t); len(w) != 0 {
		t.Errorf("gh was asked to write to the upstream: %v", w)
	}
}

// --challenge は、その課題の承認済みの release だけを実行する。<OP-ID> と同時には指定できず（usage_error）、
// 存在しない課題は not_found。
func TestOpExec_ChallengeRunsOnlyThatChallengesReleases(t *testing.T) {
	parallelTools(t, false)
	ws, cid, op := execWorkspace(t)
	newReleaseGH(t, execHead).mergeOutside(t)
	opExecEnvelope(t, ws, 2, CodeUsageError, op, "--challenge", cid)
	opExecEnvelope(t, ws, 1, CodeNotFound, "--challenge", "C-999")
	opExecEnvelope(t, ws, 2, CodeUsageError, "--challenge", "")  // 値が空の --challenge は、全件の実行にしない
	opExecEnvelope(t, ws, 2, CodeUsageError, "--challenge", " ") // 空白だけも同じ

	doc := runJSON(t, ws, "op", "exec", "--challenge", cid)
	_, items, _ := execItems(t, doc)
	if len(items) != 1 || items[0].(map[string]any)["operation_id"] != op {
		t.Fatalf("items = %v, want only %s", items, op)
	}
}
