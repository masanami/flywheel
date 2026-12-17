package cli

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// 人の完了の承認で見てほしいものをまとめて認めること・直しが残っている間は断ること
// （docs/features/supervisor-provisional-decisions.md の §14）を、CLI の入口から確かめる。

// pdAwaitingWorkspace は課題 C-1（完了確認待ち）と、未確認の仮決め 3 件（PD-1・PD-3 は見てほしいもの、PD-2 は記録だけ）を持つワークスペース。
func pdAwaitingWorkspace(t *testing.T) string {
	t.Helper()
	ws := pdWorkspace(t, 3)
	coretest.SetProvisionalReviewClass(t, ws, "PD-1", "review", "名前を foo にした", "既存の呼び名に合わせたため", "")
	coretest.SetProvisionalReviewClass(t, ws, "PD-2", "record_only", "", "", "")
	coretest.SetProvisionalReviewClass(t, ws, "PD-3", "review", "保存先を db にした", "", "")
	coretest.SetChallengeStatus(t, ws, 1, "awaiting_completion_approval")
	return ws
}

func pdByID(t *testing.T, ws string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, e := range pdList(t, ws, "--all") {
		out[e["id"].(string)] = e
	}
	return out
}

// AC-2e6de975・AC-015df682: 端末の完了の承認の要約に、N 件の要約の行と「完了を承認すると、上の N 件も認めたことになります。」が出て、
// 承認すると見てほしいもの（記録だけのものは除く）が認めた状態になる（経路 cli・方式 tty_confirm）。保留つきの承認でも同じ。
func TestApprove_CompletionSummaryListsTheReviewsItWillConfirmAndConfirmsThem(t *testing.T) {
	for _, hold := range []bool{false, true} {
		name := "release も承認"
		args := []string{"approve", "C-1", "--workspace", "", "--json"}
		if hold {
			name = "--hold-release"
			args = append(args, "--hold-release")
		}
		t.Run(name, func(t *testing.T) {
			ws := pdAwaitingWorkspace(t)
			args[3] = ws
			code, ptyOutput, stdout, stderr := runConfirmedChild(t, args, "C-1")
			if code != 0 {
				t.Fatalf("exit=%d, want 0 (stdout=%q stderr=%q pty=%q)", code, stdout, stderr, ptyOutput)
			}
			for _, want := range []string{"この課題で代わりに決めたこと: 2 件", "PD-1 名前を foo にした", "PD-3 保存先を db にした", "完了を承認すると、上の 2 件も認めたことになります。"} {
				if !strings.Contains(ptyOutput, want) {
					t.Errorf("pty output lacks %q:\n%s", want, ptyOutput)
				}
			}
			if strings.Contains(ptyOutput, "PD-2 ") {
				t.Errorf("the record-only decision is listed in the summary:\n%s", ptyOutput)
			}
			got := pdByID(t, ws)
			for _, id := range []string{"PD-1", "PD-3"} {
				if got[id]["status"] != "confirmed" || got[id]["confirmed_route"] != "cli" || got[id]["confirmed_method"] != "tty_confirm" {
					t.Errorf("%s = %v, want confirmed via cli/tty_confirm", id, got[id])
				}
			}
			if got["PD-2"]["status"] != "pending" {
				t.Errorf("PD-2 = %v, want pending (record only)", got["PD-2"])
			}
		})
	}
}

// 経路 cli・方式 relayed の完了の承認も、要約に載せた組を同じ呼び出しの中で渡して認める。会話の識別と発言の要旨は承認と同じ値。
func TestApprove_CompletionRelayedConfirmsTheReviewsWithTheConversationEvidence(t *testing.T) {
	t.Parallel()
	ws := pdAwaitingWorkspace(t)
	runJSON(t, ws, "approve", "C-1", "--relayed", "--session", "sess-42", "--quote", "完了を承認してください")
	got := pdByID(t, ws)
	for _, id := range []string{"PD-1", "PD-3"} {
		e := got[id]
		if e["status"] != "confirmed" || e["confirmed_method"] != "relayed" || e["confirmed_session"] != "sess-42" || e["confirmed_quote"] != "完了を承認してください" {
			t.Errorf("%s = %v, want confirmed with the approval's session and quote", id, e)
		}
	}
	if got["PD-2"]["status"] != "pending" {
		t.Errorf("PD-2 = %v, want pending", got["PD-2"])
	}
}

// 要約の文の出し分け（0 件なら出さない・差し戻しと計画の承認には出さない）と、要約の行の制御文字の無害化。
func TestApprovalSummary_ProvisionalReviewLines(t *testing.T) {
	t.Parallel()
	reviews := []core.ProvisionalDecision{{ID: "PD-1", Summary: "名前を\x1b[31mfoo にした"}, {ID: "PD-4", Summary: "保存先を db にした"}}
	completion := func(rs []core.ProvisionalDecision) *core.ApprovalPreview {
		return &core.ApprovalPreview{ChallengeID: "C-1", Title: "t", Kind: core.ApprovalKindCompletion, DoneCriteria: "dc", PendingReviews: rs}
	}
	const heading, tail = "この課題で代わりに決めたこと", "完了を承認すると、上の"
	got := approvalSummaryText(completion(reviews), core.ApprovalDecisionApproved, false, nil)
	for _, want := range []string{heading + ": 2 件", "  - PD-1 名前を\\x1b[31mfoo にした", "  - PD-4 保存先を db にした", "完了を承認すると、上の 2 件も認めたことになります。"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b") {
		t.Errorf("summary carries a raw escape:\n%q", got)
	}
	if got := approvalSummaryText(completion(nil), core.ApprovalDecisionApproved, false, nil); strings.Contains(got, heading) || strings.Contains(got, tail) {
		t.Errorf("summary with no reviews mentions them:\n%s", got)
	}
	reason := "直す"
	if got := approvalSummaryText(completion(reviews), core.ApprovalDecisionRejected, false, &reason); strings.Contains(got, heading) || strings.Contains(got, tail) {
		t.Errorf("rejection summary mentions the reviews:\n%s", got)
	}
	plan := &core.ApprovalPreview{ChallengeID: "C-1", Title: "t", Kind: core.ApprovalKindPlan, PlanVersion: 1, PlanBody: "b"}
	if got := approvalSummaryText(plan, core.ApprovalDecisionApproved, false, nil); strings.Contains(got, heading) {
		t.Errorf("plan summary mentions the reviews:\n%s", got)
	}
}

// AC-ed740d11: 計画にまだ入っていない直しが残る課題の完了の承認は、端末を開く前に invalid_transition で断る
// （確認の入力を求めず、課題・仮決めは変わらない）。--relayed の承認も、--hold-release も同じ。差し戻しは受ける。
func TestApprove_CompletionIsRefusedBeforeTheTerminalWhileCorrectionsRemain(t *testing.T) {
	t.Parallel()
	ws := pdAwaitingWorkspace(t)
	coretest.Exec(t, ws, `UPDATE provisional_decision SET status = 'corrected', confirmed_at = '2999-01-01T00:00:00.000Z', confirmed_route = 'cli', confirmed_method = 'tty_confirm',
		correction = '直し', correction_effect = 'replan' WHERE id = 1`)
	for _, extra := range [][]string{{}, {"--hold-release"}, {"--relayed", "--session", "s", "--quote", "q"}} {
		// 端末が無い（標準入力が端末でない）ので、端末を開く道なら tty_required になる。invalid_transition なら端末を開く前に断っている。
		requireErrorCode(t, append([]string{"approve", "C-1", "--workspace", ws}, extra...), 1, CodeInvalidTransition)
	}
	if got := runJSON(t, ws, "show", "C-1")["challenge"].(map[string]any)["status"]; got != "awaiting_completion_approval" {
		t.Errorf("status = %v, want awaiting_completion_approval", got)
	}
	got := pdByID(t, ws)
	if got["PD-3"]["status"] != "pending" || got["PD-1"]["status"] != "corrected" {
		t.Errorf("decisions = %v / %v, want PD-3 pending and PD-1 corrected", got["PD-3"], got["PD-1"])
	}
	// 差し戻しは通り、計画の作り直しへ戻る。
	runJSON(t, ws, "reject", "C-1", "--reason", "直す", "--relayed", "--session", "s", "--quote", "q")
	if got := runJSON(t, ws, "show", "C-1")["challenge"].(map[string]any)["status"]; got != "classified" {
		t.Errorf("status after the rejection = %v, want classified", got)
	}
}
