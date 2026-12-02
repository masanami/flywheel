package cli

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

// #1484: 課題が完了確認待ちになる前の release は、単独の承認を拒み（verification_rejected・理由つき）、
// 差し戻しは通す。status は承認できない操作を「対応が進行中」に分ける。

func TestApproveOperationID_BeforeCompletionIsRejectedWithReason(t *testing.T) {
	ws := initializedWorkspace(t)
	id := createForCase(t, ws)
	opID := addRelease(t, ws, id, "ship it", releasePRURL(9))
	prepareReleaseWorkspace(t, ws)
	coretest.SetChallengeStatus(t, ws, challengeIDToInternalID(t, id), "verifying")

	code, ptyOutput, stdout, stderr := runConfirmedChild(t, []string{"approve", "--workspace", ws, "--json", opID}, opID)
	if code != 1 {
		t.Fatalf("exit=%d, want 1 (stdout=%q stderr=%q pty=%q)", code, stdout, stderr, ptyOutput)
	}
	if got := readErrorCode(t, stderr); got != string(CodeVerificationRejected) {
		t.Fatalf("error code = %q, want %q (stderr=%s)", got, CodeVerificationRejected, stderr)
	}
	if !strings.Contains(stderr, "完了確認の後に承認できます") {
		t.Errorf("stderr = %q, want the reason", stderr)
	}
	// 承認は成立していない（承認待ちのまま）。
	doc := runJSON(t, ws, "status")
	if pending := statusIDs(t, doc, "needs_human.operations"); !containsString(pending, opID) {
		t.Errorf("needs_human.operations = %v, want %s still pending", pending, opID)
	}
	ops := doc["needs_human"].(map[string]any)["operations"].([]any)
	for _, o := range ops {
		m := o.(map[string]any)
		if m["id"] == opID && (m["approvable"] != false || m["approval_blocked_reason"] != "before_completion") {
			t.Errorf("operation = %+v, want approvable=false and before_completion", m)
		}
	}

	// テキストの status は「対応が進行中」に理由つきで出し、「そのほかの、あなたの操作を待っているもの」には出さない。
	text := runText(t, ws, "status")
	if sec := textSection(text, "対応が進行中（いまは承認できないもの）:"); !strings.Contains(sec, opID) || !strings.Contains(sec, "完了確認の後に承認できます") {
		t.Errorf("in-progress section = %q, want %s with the reason", sec, opID)
	}
	if sec := textSection(text, "そのほかの、あなたの操作を待っているもの:"); strings.Contains(sec, opID) {
		t.Errorf("other section = %q, must not contain the blocked %s", sec, opID)
	}

	// 差し戻しは通る。
	code, ptyOutput, stdout, stderr = runConfirmedChild(t, []string{"reject", "--workspace", ws, "--json", "--reason", "not yet", opID}, opID)
	if code != 0 {
		t.Fatalf("reject exit=%d, want 0 (stdout=%q stderr=%q pty=%q)", code, stdout, stderr, ptyOutput)
	}
}

// 承認できない操作・確認用の通知しか無いとき、status のテキストは「いま進められるものはありません」と言わない
// （画面の「何も無い」判定と揃える）。何も無ければ言う。
func TestOverviewText_NothingLineAgreesWithTheScreen(t *testing.T) {
	const nothing = "いま進められるものはありません"
	blocked := core.IrreversibleOperation{ID: "OP-1", ChallengeID: "C-1", Kind: core.OperationKindRelease, State: core.OperationStatePending, Summary: "反映", ApprovalBlockedReason: core.ApprovalBlockedBeforeCompletion}
	cases := []struct {
		name string
		ov   *core.Overview
		want bool
	}{
		{"何も無い", &core.Overview{}, true},
		{"承認できない操作だけ", &core.Overview{NeedsHumanOperations: []core.IrreversibleOperation{blocked}}, false},
		{"更新日時だけの通知だけ", &core.Overview{Discrepancies: []core.Discrepancy{{ChallengeID: "C-1", Kinds: []core.DiscrepancyKind{core.DiscrepancyKindUpstreamUpdated}}}}, false},
	}
	for _, c := range cases {
		got := overviewText(c.ov)
		if has := strings.Contains(got, nothing); has != c.want {
			t.Errorf("%s: 「%s」の有無 = %v, want %v:\n%s", c.name, nothing, has, c.want, got)
		}
	}
}
