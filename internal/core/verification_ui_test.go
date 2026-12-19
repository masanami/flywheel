package core

import (
	"context"
	"errors"
	"os"
	"testing"
)

func uiAttestationForTest(t *testing.T, id string) Attestation {
	t.Helper()
	att, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "alice"}, "summary", id)
	if err != nil {
		t.Fatalf("Verify(ui, none) error = %v", err)
	}
	return att
}

func TestRegistryPermits_PerEntryActionSets(t *testing.T) {
	t.Parallel()
	all := []attestedAction{
		actionApprovePlan, actionApproveCompletion, actionApproveCompletionHold, actionReject, actionPass,
		actionAnswer, actionAnswerPlan, actionWithdraw, actionBudget, actionOperationApprove, actionOperationReject,
		actionGoalAdd, actionGoalEdit, actionGoalWithdraw, actionGoalAttach, actionGoalDetach,
		actionProvisionalConfirm, actionProvisionalCorrect,
	}
	for _, a := range all {
		if !registryPermits(ChannelCLI, VerificationTTYConfirm, a) {
			t.Errorf("(cli, tty_confirm) must permit %q", a)
		}
		want := a == actionApprovePlan || a == actionApproveCompletion || a == actionApproveCompletionHold || a == actionAnswer || a == actionReject || a == actionPass ||
			a == actionGoalAdd || a == actionGoalEdit || a == actionGoalWithdraw || a == actionProvisionalConfirm || a == actionProvisionalCorrect
		if got := registryPermits(ChannelUI, VerificationNone, a); got != want {
			t.Errorf("(ui, none) permit %q = %v, want %v", a, got, want)
		}
		if registryPermits(ChannelCLI, VerificationNone, a) || registryPermits(ChannelUI, VerificationTTYConfirm, a) || registryPermits(ChannelInvoker, VerificationTTYConfirm, a) {
			t.Errorf("unregistered pair must not permit %q", a)
		}
		// (invoker, none) が受けるのは、保留を外した完了確認（core が自分で完了へ進める口。flywheel#1975）と、計画の承認（SV の計画の承認の出番）だけ。
		if got := registryPermits(ChannelInvoker, VerificationNone, a); got != (a == actionApproveCompletion || a == actionApprovePlan) {
			t.Errorf("(invoker, none) permit %q = %v", a, got)
		}
	}
}

func TestExecuteApproval_UIApprovesPlan(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusAwaitingPlanApproval)
	insertPlanRowForTest(t, s, c.ID, 1, "x")
	prev, err := s.PrepareApproval(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, ap, err := s.ExecuteApproval(context.Background(), ApprovalRequest{
		ChallengeID: c.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved,
	}, uiAttestationForTest(t, c.ID))
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got.Status != StatusInProgress {
		t.Fatalf("status = %s, want in_progress", got.Status)
	}
	if ap.Kind != ApprovalKindPlan || ap.PlanVersion == nil || *ap.PlanVersion != 1 {
		t.Fatalf("approval = %+v, want plan approval with plan_version 1", ap)
	}
	if ap.Channel != "ui" || ap.Verification != "none" {
		t.Fatalf("approval = %+v, want channel ui / verification none", ap)
	}
}

func TestExecuteApproval_UICompletionApprovesReleases(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	prev, err := s.PrepareApproval(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	att := uiAttestationForTest(t, c.ID)

	// 保留を外した完了確認は成立し、未承認の release が同時に承認される。
	got, ap, err := s.ExecuteApproval(context.Background(), ApprovalRequest{
		ChallengeID: c.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved,
		ReleaseHeads: headsForAll(prev),
	}, att)
	if err != nil {
		t.Fatalf("completion: err = %v", err)
	}
	if got.Status != StatusDone || ap.Channel != "ui" || ap.Verification != "none" {
		t.Fatalf("got = %+v approval = %+v", got, ap)
	}
	detail, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	approved := 0
	for _, op := range detail.Operations {
		if op.Kind == OperationKindRelease && op.State == OperationStateApproved {
			approved++
		}
		if op.Kind != OperationKindRelease && op.State != OperationStatePending {
			t.Fatalf("operation %s state = %s, want pending (only releases are approved with the completion)", op.ID, op.State)
		}
	}
	if approved != len(prev.PendingReleases) {
		t.Fatalf("approved releases = %d, want %d", approved, len(prev.PendingReleases))
	}
}

// 画面の経路の差し戻しは、計画の却下（T6）と完了の差し戻し（T15）の両方を理由つきで記録し、作業ログに経路 ui で残る。
func TestExecuteApproval_UIRejectsPlanAndCompletion(t *testing.T) {
	t.Parallel()
	for _, status := range []Status{StatusAwaitingPlanApproval, StatusAwaitingCompletionApproval} {
		s := newStoreForTest(t)
		fixedActor(t, "alice")
		c := createAndAdvance(t, s, status)
		if status == StatusAwaitingPlanApproval {
			insertPlanRowForTest(t, s, c.ID, 1, "x")
		}
		prev, err := s.PrepareApproval(context.Background(), c.ID)
		if err != nil {
			t.Fatal(err)
		}
		att := uiAttestationForTest(t, c.ID)
		reason := "直してほしい"

		// 版が違えば記録しない。
		_, _, err = s.ExecuteApproval(context.Background(), ApprovalRequest{
			ChallengeID: c.ID, ExpectedVersion: prev.Version + 1, Decision: ApprovalDecisionRejected, Reason: &reason,
		}, att)
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("%s stale: err = %v, want ErrConflict", status, err)
		}
		// 理由が空白なら記録しない。
		blank := "  "
		_, _, err = s.ExecuteApproval(context.Background(), ApprovalRequest{
			ChallengeID: c.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionRejected, Reason: &blank,
		}, att)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("%s blank: err = %v, want ErrValidation", status, err)
		}
		if d, err := s.GetChallenge(context.Background(), c.ID); err != nil || len(d.Approvals) != 0 || d.Version != prev.Version {
			t.Fatalf("%s: state changed by refused reject: %+v %v", status, d, err)
		}

		got, ap, err := s.ExecuteApproval(context.Background(), ApprovalRequest{
			ChallengeID: c.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionRejected, Reason: &reason,
		}, att)
		if err != nil {
			t.Fatalf("%s: err = %v", status, err)
		}
		if got.Status == status || ap.Decision != ApprovalDecisionRejected || ap.Channel != "ui" || ap.Verification != "none" || ap.Reason == nil || *ap.Reason != reason {
			t.Fatalf("%s: got = %+v approval = %+v", status, got, ap)
		}
		entries, err := s.ListActivities(context.Background(), &c.ID)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range entries {
			if e.Action == "reject" && e.Channel == "ui" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: no reject activity with channel ui: %+v", status, entries)
		}
	}
}

func TestExecuteBudget_UIRefused(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	_, err := s.ExecuteBudget(context.Background(), BudgetRequest{ChallengeID: "C-1", ExpectedVersion: 1, PlanVersion: 1, ImplUSD: 80}, uiAttestationForTest(t, "C-1"))
	if !errors.Is(err, ErrVerificationRejected) {
		t.Fatalf("err = %v, want ErrVerificationRejected", err)
	}
}

func TestExecuteOperationApproval_UIRefused(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	_, releases, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	id := releases[0].ID
	prev, err := s.PrepareOperationApproval(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	reason := "no"
	for _, req := range []OperationApprovalRequest{
		{OperationID: id, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionApproved},
		{OperationID: id, ExpectedVersion: prev.Version, ExpectedChallengeVersion: prev.ChallengeVersion, Decision: ApprovalDecisionRejected, Reason: &reason},
	} {
		_, _, err := s.ExecuteOperationApproval(context.Background(), req, uiAttestationForTest(t, id))
		if !errors.Is(err, ErrVerificationRejected) {
			t.Fatalf("decision %s: err = %v, want ErrVerificationRejected", req.Decision, err)
		}
	}
}

func TestActionForTransition_CoversExactlyVerificationRows(t *testing.T) {
	t.Parallel()
	for _, tr := range Table {
		_, ok := actionForTransition(tr)
		if ok != tr.RequiresVerification {
			t.Errorf("%s (%s): actionForTransition ok = %v, RequiresVerification = %v", tr.ID, tr.Op, ok, tr.RequiresVerification)
		}
	}
}

// 宣言の chat_approvable_operations が release を含まないワークスペースでは、経路 ui の保留を外した完了確認
// （release を同時に承認する）は断り、何も書かない。本番反映の保留つきの完了確認は成立し、release は未承認のまま残る。
func TestExecuteApproval_UICompletionNarrowedByChatApprovableOperations(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	writeAgentJSONAt(t, s.Workspace(), `{"chat_approvable_operations": []}`)
	prev, err := s.PrepareApproval(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := UIReleaseApprovable(s.Workspace()); err != nil || ok {
		t.Fatalf("UIReleaseApprovable = %v, %v; want false", ok, err)
	}
	att := uiAttestationForTest(t, c.ID)
	_, _, err = s.ExecuteApproval(context.Background(), ApprovalRequest{
		ChallengeID: c.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved,
		ReleaseHeads: headsForAll(prev),
	}, att)
	if !errors.Is(err, ErrVerificationRejected) {
		t.Fatalf("completion with releases: err = %v, want ErrVerificationRejected", err)
	}
	after, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != prev.Version || after.Status != StatusAwaitingCompletionApproval {
		t.Fatalf("state changed by refused approval: %+v", after)
	}
	got, _, err := s.ExecuteApproval(context.Background(), ApprovalRequest{
		ChallengeID: c.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionApproved, HoldRelease: true,
	}, att)
	if err != nil {
		t.Fatalf("hold completion: err = %v", err)
	}
	if got.Status != StatusDone {
		t.Fatalf("status = %s, want done", got.Status)
	}
	detail, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range detail.Operations {
		if op.State != OperationStatePending {
			t.Fatalf("operation %s state = %s, want pending (hold approves no release)", op.ID, op.State)
		}
	}
}

// writeAgentJSONAt はワークスペース ws の .flywheel/agent.json を content で書く。
func writeAgentJSONAt(t *testing.T, ws, content string) {
	t.Helper()
	if err := os.WriteFile(agentFilePath(ws), []byte(content), 0o644); err != nil {
		t.Fatalf("write agent.json: %v", err)
	}
}

// invokerAttestationForTest は経路 invoker・方式 none の本人確認を直接組み立てる（公開の入口 Verify は経路 invoker を受けない）。
func invokerAttestationForTest(id string) Attestation {
	return Attestation{actor: "sv", channel: ChannelInvoker, verification: VerificationNone, target: id}
}
