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
		actionApprovePlan, actionApproveCompletion, actionApproveCompletionHold, actionReject,
		actionAnswer, actionAnswerPlan, actionWithdraw, actionBudget, actionOperationApprove, actionOperationReject, actionFollowupDrop, actionFollowupPromote,
		actionGoalAdd, actionGoalEdit, actionGoalWithdraw, actionGoalAttach, actionGoalDetach,
	}
	for _, a := range all {
		if !registryPermits(ChannelCLI, VerificationTTYConfirm, a) {
			t.Errorf("(cli, tty_confirm) must permit %q", a)
		}
		want := a == actionApprovePlan || a == actionApproveCompletion || a == actionApproveCompletionHold || a == actionAnswer || a == actionFollowupDrop ||
			a == actionGoalAdd || a == actionGoalEdit || a == actionGoalWithdraw
		if got := registryPermits(ChannelUI, VerificationNone, a); got != want {
			t.Errorf("(ui, none) permit %q = %v, want %v", a, got, want)
		}
		if registryPermits(ChannelCLI, VerificationNone, a) || registryPermits(ChannelUI, VerificationTTYConfirm, a) || registryPermits(ChannelInvoker, VerificationNone, a) {
			t.Errorf("unregistered pair must not permit %q", a)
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

func TestExecuteApproval_UICompletionApprovesReleasesButRejectRefused(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c, _, _ := setUpChallengeAwaitingCompletionWithOperations(t, s)
	prev, err := s.PrepareApproval(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	att := uiAttestationForTest(t, c.ID)

	// 差し戻しは受けない。
	reason := "no"
	_, _, err = s.ExecuteApproval(context.Background(), ApprovalRequest{
		ChallengeID: c.ID, ExpectedVersion: prev.Version, Decision: ApprovalDecisionRejected, Reason: &reason,
	}, att)
	if !errors.Is(err, ErrVerificationRejected) {
		t.Fatalf("reject: err = %v, want ErrVerificationRejected", err)
	}
	after, err := s.GetChallenge(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != prev.Version || after.Status != StatusAwaitingCompletionApproval {
		t.Fatalf("state changed by refused ops: %+v", after)
	}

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
