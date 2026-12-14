package core

// flywheel#1975: 完了の検証（J5）が「満たした」とした課題を、人の承認を待たずに完了へ進め、main マージを検証した中身で承認済みにする。

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"
)

// newAutoCompletionFixture は、既定ブランチ宛ての PR を持つ課題を検証中にした足場。PR の先頭は、委譲先のレビュー待ちの中身と同じ。
func newAutoCompletionFixture(t *testing.T) *reviewFlowFixture {
	t.Helper()
	cf := newContractFixtureWith(t, landConnectorsJSON)
	j := &j5Fixture{delegateFixture: cf.delegateFixture, checks: newFakeChecks(), j5: &fakeJudgmentInvoker{result: j5Out("met", nil, nil)}}
	verified := prChecks("open", checkDone)
	verified.HeadSHA = reviewContentArtifact.Ref
	j.checks.prs["o/r#1"] = verified
	f := &reviewFlowFixture{contractFixture: cf, j5: j}
	f.setPR(1, reviewPRURL, "open", "main")
	f.toVerifying(t)
	return f
}

func (f *reviewFlowFixture) autoInput(t *testing.T) J5AutoInput {
	t.Helper()
	in := f.j5.input(f.cycle(t, 300), &f.cid)
	in.Connectors, in.CompleteWithoutApproval = f.conn, true
	return in
}

// approvalRows は承認の記録を「種類/決定/経路/方式/head」の形で、古い順に返す。
func (f *reviewFlowFixture) approvalRows(t *testing.T) []string {
	t.Helper()
	var out []string
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT kind, decision, channel, verification, COALESCE(head_sha, '') FROM approval WHERE kind != 'plan' ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var k, d, c, v, h string
			if err := rows.Scan(&k, &d, &c, &v, &h); err != nil {
				return err
			}
			out = append(out, strings.Join([]string{k, d, c, v, h}, "/"))
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// 満たした → 人の承認なしで完了になり、main マージは検証した中身で承認済みになる。承認の記録は経路 invoker・方式 none で残る。
func TestCompleteWithoutApproval_MetCompletesAndApprovesTheReleaseAtTheVerifiedHead(t *testing.T) {
	t.Parallel()
	f := newAutoCompletionFixture(t)
	res, err := f.s.VerifyAutoJ5(context.Background(), f.autoInput(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, f.cid); got != StatusDone {
		t.Fatalf("status = %s, want done", got)
	}
	if len(res.Items) != 1 || res.Items[0].Status == nil || *res.Items[0].Status != string(StatusDone) || res.Items[0].Outcome != "met" {
		t.Fatalf("items = %+v, want one met item with status done", res.Items)
	}
	want := []string{
		"completion/approved/invoker/none/",
		"release/approved/invoker/none/" + reviewContentArtifact.Ref,
	}
	if got := f.approvalRows(t); !equalStrings(got, want) {
		t.Fatalf("approval rows = %v, want %v", got, want)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM operation WHERE kind = 'release' AND state = 'approved'`); n != 1 {
		t.Fatalf("approved releases = %d, want 1", n)
	}
}

// 印が無ければ（手で回す verify --auto）、今までどおり完了確認待ちで止まる。
func TestCompleteWithoutApproval_OffKeepsAwaitingCompletionApproval(t *testing.T) {
	t.Parallel()
	f := newAutoCompletionFixture(t)
	if _, err := f.s.VerifyAutoJ5(context.Background(), f.j5.input(f.cycle(t, 300), &f.cid)); err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, f.cid); got != StatusAwaitingCompletionApproval {
		t.Fatalf("status = %s, want awaiting_completion_approval", got)
	}
	if got := f.approvalRows(t); len(got) != 0 {
		t.Fatalf("approval rows = %v, want none", got)
	}
}

// 検証の後に PR の先頭が動いていたら（確かめた中身と違う）、完了へ進めず、完了確認待ちに残して人の承認を待つ。
func TestCompleteWithoutApproval_HeadMovedAfterVerificationLeavesItForTheOwner(t *testing.T) {
	t.Parallel()
	f := newAutoCompletionFixture(t)
	f.j5.j5.onInvoke = func(JudgmentLaunchInput) {
		moved := prChecks("open", checkDone)
		moved.HeadSHA = "moved-after-verification"
		f.j5.checks.prs["o/r#1"] = moved
	}
	res, err := f.s.VerifyAutoJ5(context.Background(), f.autoInput(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.status(t, f.cid); got != StatusAwaitingCompletionApproval {
		t.Fatalf("status = %s, want awaiting_completion_approval", got)
	}
	if len(res.Items) != 1 || res.Items[0].Status == nil || *res.Items[0].Status != string(StatusAwaitingCompletionApproval) {
		t.Fatalf("items = %+v, want status awaiting_completion_approval", res.Items)
	}
	if got := f.approvalRows(t); len(got) != 0 {
		t.Fatalf("approval rows = %v, want none", got)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM operation WHERE kind = 'release' AND state = 'pending'`); n != 1 {
		t.Fatalf("pending releases = %d, want 1", n)
	}
}

// 満たしていない・判断できないは、完了へ進めない。
func TestCompleteWithoutApproval_NotMetAndUncertainDoNotComplete(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		out  JudgmentLaunchOutput
		want Status
	}{
		"not_met":   {j5Out("not_met", "fix", nil), StatusInProgress},
		"uncertain": {j5Out("uncertain", nil, "q?"), StatusAwaitingHuman},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAutoCompletionFixture(t)
			f.j5.j5.result = c.out
			if _, err := f.s.VerifyAutoJ5(context.Background(), f.autoInput(t)); err != nil {
				t.Fatal(err)
			}
			if got := f.status(t, f.cid); got != c.want {
				t.Fatalf("status = %s, want %s", got, c.want)
			}
			if got := f.approvalRows(t); len(got) != 0 {
				t.Fatalf("approval rows = %v, want none", got)
			}
		})
	}
}

// 外からは、経路 invoker の承認を成立させられない（core が自分で完了へ進めるときだけの組）。
func TestVerify_InvokerChannelIsRejectedFromOutside(t *testing.T) {
	t.Parallel()
	for _, m := range []Verification{VerificationNone, VerificationTTYConfirm, VerificationRelayed} {
		fv := &fakeVerifier{method: m, actor: "alice"}
		if _, err := Verify(ChannelInvoker, fv, "summary", "C-1"); !errors.Is(err, ErrVerificationRejected) {
			t.Errorf("Verify(invoker, %s) err = %v, want ErrVerificationRejected", m, err)
		}
		if fv.confirmCalls != 0 {
			t.Errorf("Verify(invoker, %s) called Confirm %d times, want 0", m, fv.confirmCalls)
		}
	}
}

// 経路 invoker の組が受けるのは、保留を外した完了確認と、計画の承認（SV の計画の承認の出番）だけ（差し戻し・回答・不可逆操作の単独の承認は受けない）。
func TestRegistry_InvokerPermitsOnlyTheCompletionApproval(t *testing.T) {
	t.Parallel()
	for _, act := range []attestedAction{actionApproveCompletionHold, actionReject, actionPass, actionAnswer, actionAnswerPlan,
		actionWithdraw, actionBudget, actionOperationApprove, actionOperationReject, actionSettingsEdit} {
		if registryPermits(ChannelInvoker, VerificationNone, act) {
			t.Errorf("(invoker, none) permits %s, want rejected", act)
		}
	}
	if !registryPermits(ChannelInvoker, VerificationNone, actionApproveCompletion) {
		t.Error("(invoker, none) does not permit the completion approval")
	}
	if !registryPermits(ChannelInvoker, VerificationNone, actionApprovePlan) {
		t.Error("(invoker, none) does not permit the plan approval (the supervisor's plan approval)")
	}
}

// サイクルの検証の段は、満たした課題を人の承認なしで完了にし、次のラウンドで委譲先へ「入れてよい」（land）を返す。
func TestRunCycle_MetCompletesWithoutApprovalAndReturnsLandInTheNextRound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newAutoCompletionFixture(t)
	f.client.resumeOut = contractOut(ContractStateRunning, nil, nil)
	addRunningContractRun(t, f.s, "ext-9") // 別の課題の作業中の実行。サイクルを、次のラウンドまで回し続ける
	pr := openPR()
	pr.URL, pr.HeadSHA = reviewPRURL, reviewContentArtifact.Ref
	calls := 0
	wait := func(wctx context.Context, _ time.Duration) error {
		calls++
		if calls >= 2 {
			return context.Canceled
		}
		return wctx.Err()
	}
	in := f.delegateCycleInput(routedClient{ContractClient: f.client, running: map[string]bool{"ext-9": true}}, wait, &fakeRelease{pr: pr})
	in.Invoker = &cycleFakeInvoker{handle: func(c cycleCall) JudgmentLaunchOutput {
		if c.Judgment == JudgmentJ5 {
			return j5Out("met", nil, nil)
		}
		return JudgmentLaunchOutput{Result: RunResultErrored}
	}}
	_, _ = f.s.RunCycle(ctx, in)

	if got := f.status(t, f.cid); got != StatusDone {
		t.Fatalf("status = %s, want done", got)
	}
	if got := f.approvalRows(t); len(got) != 2 || !strings.HasPrefix(got[0], "completion/approved/invoker/none/") {
		t.Fatalf("approval rows = %v, want the completion and the release approved by the invoker channel", got)
	}
	lands := 0
	for _, r := range f.client.resumes {
		if strings.Contains(strings.Join(r, " "), "--choice land") {
			lands++
		}
	}
	if lands != 1 {
		t.Fatalf("land returned %d times, want 1 (resumes %v)", lands, f.client.resumes)
	}
}
