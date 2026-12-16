package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// 完了していない課題の仮決めを直す道（docs/features/supervisor-provisional-decisions.md の決定 3・4・6・7）を、CLI の入口から実ストアで確かめる。

var pdReplanStatuses = []string{"awaiting_plan_approval", "in_progress", "verifying", "awaiting_completion_approval"}

func pdChallengeStatus(t *testing.T, ws string) string {
	t.Helper()
	return runJSON(t, ws, "show", "C-1")["challenge"].(map[string]any)["status"].(string)
}

// AC-aa260a6c・AC-39a17738: 進行中の課題の未確認の仮決めを、端末での本人確認を通して直すと、corrected（effect replan・方式 tty_confirm）になり、
// 未確認の一覧から外れる（--all には残る）。課題は分類済へ戻る。要約には計画を作り直すことが出る。
func TestProvisionalCorrect_InProgressTerminalConfirmationReturnsToClassified(t *testing.T) {
	ws := pdWorkspaceIn(t, 2, "in_progress")
	code, ptyOut, stdout, stderr := runConfirmedChild(t, []string{"provisional", "correct", "PD-1", "--text", "通知はまとめて出す", "--workspace", ws, "--json"}, "PD-1")
	if code != 0 {
		t.Fatalf("exit=%d pty=%q stdout=%q stderr=%q, want 0", code, ptyOut, stdout, stderr)
	}
	if !strings.Contains(ptyOut, "計画を作り直します") {
		t.Errorf("confirmation summary = %q, want it to say the plan is redone", ptyOut)
	}
	e := pdElement(t, ws, "PD-1")
	if e["status"] != "corrected" || e["confirmed_method"] != "tty_confirm" || e["correction_effect"] != "replan" || e["correction_challenge_id"] != nil {
		t.Errorf("element = %v, want corrected via tty_confirm with effect replan and no new challenge", e)
	}
	for _, p := range pdList(t, ws) {
		if p["id"] == "PD-1" {
			t.Errorf("PD-1 is still in the pending list: %v", p)
		}
	}
	if got := pdChallengeStatus(t, ws); got != "classified" {
		t.Errorf("challenge status = %q, want classified", got)
	}
}

// AC-1bef0e64: 分類済・計画の承認待ち・進行中・検証中・完了確認待ちのどれでも、--all の要素は correction_effect が replan になる。
// 分類済は状態のまま、ほかは分類済へ戻る。
func TestProvisionalCorrect_FiveUnfinishedStatesShowReplanInListAll(t *testing.T) {
	t.Parallel()
	for _, status := range append([]string{"classified"}, pdReplanStatuses...) {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			ws := pdWorkspaceIn(t, 1, status)
			pdCorrect(t, ws, "PD-1", "直し")
			e := pdElement(t, ws, "PD-1")
			if e["status"] != "corrected" || e["correction_effect"] != "replan" || e["correction_challenge_id"] != nil {
				t.Errorf("element = %v, want corrected / replan / no new challenge", e)
			}
			if got := pdChallengeStatus(t, ws); got != "classified" {
				t.Errorf("challenge status = %q, want classified", got)
			}
		})
	}
}

// AC-09f8e3c2: 分類済へ戻すと、作業ログ（log --json）に entity=challenge・action=provisional_correct の行が 1 つ、前の状態と classified を持って出る。
func TestProvisionalCorrect_ReplanWritesOneChallengeLogLine(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "verifying")
	pdCorrect(t, ws, "PD-1", "直し")
	var lines []map[string]any
	for _, a := range runJSON(t, ws, "log")["activities"].([]any) {
		m := a.(map[string]any)
		if m["entity"] == "challenge" && m["action"] == "provisional_correct" {
			lines = append(lines, m)
		}
	}
	if len(lines) != 1 || lines[0]["entity_id"] != "C-1" {
		t.Fatalf("lines = %v, want exactly one challenge provisional_correct line on C-1", lines)
	}
	if before := lines[0]["before"].(map[string]any); before["status"] != "verifying" {
		t.Errorf("before = %v, want status verifying", before)
	}
	if after := lines[0]["after"].(map[string]any); after["status"] != "classified" {
		t.Errorf("after = %v, want status classified", after)
	}
}

// AC-95434036: 作業している契約の実行がある課題の仮決めは、answer --replan が同じ条件で返すのと同じ種類の誤り（validation_failed）で終わり、何も変わらない。
func TestProvisionalCorrect_WorkingContractRunFailsWithTheValidationCode(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "in_progress")
	coretest.InsertContractRun(t, ws, 1, "c", "ext-working", "running")
	before := snapshotOf(t, ws)
	code, errCode := errorCodeOfRun(t, "provisional", "correct", "PD-1", "--text", "直し", "--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
	want := string(mapCoreErr(core.ErrValidation).Code)
	if code == 0 || errCode != want {
		t.Errorf("exit=%d code=%q, want a %s failure", code, errCode, want)
	}
	assertSnapshotUnchanged(t, ws, before)
	if got := pdChallengeStatus(t, ws); got != "in_progress" {
		t.Errorf("challenge status = %q, want in_progress", got)
	}
}

// AC-71854c97・AC-f567fe84・AC-a8fdbfe5: 対応待ちの課題の仮決めは誤り（invalid_transition）で終わり、何も変わらない。
// 誤りの文面は `flywheel answer <ID> --answer <回答> --replan` と、保留が閉じた後にもう一度直せることを案内する。
func TestProvisionalCorrect_AwaitingHumanFailsWithGuidanceAndChangesNothing(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "in_progress")
	coretest.InsertHold(t, ws, 1, "どうしますか", "in_progress", "2026-10-22T00:00:00.000Z", nil)
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_human")
	before := snapshotOf(t, ws)
	code, _, stderr := runCLIRaw(t, pdCorrectArgs(ws, "PD-1", "直し")...)
	if code == 0 {
		t.Fatal("exit=0, want a failure")
	}
	var doc struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(stderr), &doc); err != nil {
		t.Fatalf("stderr = %q: %v", stderr, err)
	}
	if doc.Error.Code != string(CodeInvalidTransition) {
		t.Errorf("code = %q, want %s", doc.Error.Code, CodeInvalidTransition)
	}
	for _, want := range []string{"flywheel answer C-1 --answer <回答> --replan", "保留が閉じた後", "flywheel provisional correct PD-1"} {
		if !strings.Contains(doc.Error.Message, want) {
			t.Errorf("message = %q, want it to contain %q", doc.Error.Message, want)
		}
	}
	assertSnapshotUnchanged(t, ws, before)
	if e := pdElement(t, ws, "PD-1"); e["status"] != "pending" {
		t.Errorf("element = %v, want pending", e)
	}
}

// AC-378de13d: 遷移の書き込みが失敗する（課題の更新の失敗を注入）と、誤りで終わり、仮決めは pending のまま、課題の状態・作業ログの行数は変わらない。
func TestProvisionalCorrect_AFailedTransitionWriteChangesNothing(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "in_progress")
	before := snapshotOf(t, ws)
	coretest.Exec(t, ws, `CREATE TRIGGER inject BEFORE UPDATE ON challenge BEGIN SELECT RAISE(ABORT, 'injected'); END`)
	code, _, stderr := runCLIRaw(t, pdCorrectArgs(ws, "PD-1", "直し")...)
	if code == 0 || !strings.Contains(stderr, "injected") {
		t.Errorf("exit=%d stderr=%q, want a failure from the injected write error", code, stderr)
	}
	assertSnapshotUnchanged(t, ws, before)
	if e := pdElement(t, ws, "PD-1"); e["status"] != "pending" || e["correction_text"] != nil {
		t.Errorf("element = %v, want pending without a correction", e)
	}
}

// AC-04bc3597: 計画の承認待ちの課題の仮決めを直した後の `flywheel approve` は誤りで終わり、課題は分類済のまま。
func TestProvisionalCorrect_ApproveAfterReplanFails(t *testing.T) {
	t.Parallel()
	ws := pdWorkspaceIn(t, 1, "awaiting_plan_approval")
	pdCorrect(t, ws, "PD-1", "直し")
	code, errCode := errorCodeOfRun(t, "approve", "C-1", "--workspace", ws, "--relayed", "--session", "s", "--quote", "q")
	if code == 0 || errCode != string(CodeInvalidTransition) {
		t.Errorf("exit=%d code=%q, want a %s failure", code, errCode, CodeInvalidTransition)
	}
	if got := pdChallengeStatus(t, ws); got != "classified" {
		t.Errorf("challenge status = %q, want classified", got)
	}
}
