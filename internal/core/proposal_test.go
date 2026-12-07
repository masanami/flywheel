package core

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
)

// 提案（出どころが Issue・改修の提案の課題）の数の上限と、AI が自分で選ぶ道の絞り込みの試験（実ストア）。

// newIssueProposal は Issue に結び付いた分類済の課題（提案になる課題）を作る。
func (f *j2Fixture) newIssueProposal(t *testing.T, number int, priority string) string {
	t.Helper()
	ch := f.newClassified(t, "issue proposal", priority)
	f.bind(t, ch, number, simpleThread("body"))
	return ch.ID
}

func (f *j2Fixture) planManually(t *testing.T, id string) {
	t.Helper()
	if _, _, err := f.s.PlanChallenge(context.Background(), ChannelCLI, id, PlanInput{Body: "plan"}); err != nil {
		t.Fatalf("PlanChallenge(%s): %v", id, err)
	}
}

// planByAI は、いま分類済の提案を AI が自動で計画する（計画の承認待ちの提案に数える版）。
func (f *j2Fixture) planByAI(t *testing.T) {
	t.Helper()
	if _, err := f.run(t, succeededInvoker(j2OutputFor(true, nil)), nil); err != nil {
		t.Fatal(err)
	}
}

func (f *j2Fixture) autoTargets(t *testing.T) []string {
	t.Helper()
	var ids []int64
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		ids, _, err = selectJ2AutoTargets(context.Background(), tx, f.agent)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, id := range ids {
		out = append(out, formatChallengeID(id))
	}
	return out
}

func TestSelectJ2AutoTargets_ProposalLimitReached_LeavesProposalsClassified(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	f.agent.ProposalLimit = 1
	f.newIssueProposal(t, 1, "P1")
	f.planByAI(t)
	f.newIssueProposal(t, 2, "P1")
	manual := f.newClassified(t, "manual", "P2").ID

	if got, want := f.autoTargets(t), []string{manual}; !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %v, want %v（提案でない課題だけ）", got, want)
	}
}

func TestPlanAutoJ2_ProposalLimit_PlansOnlyUpToTheLimitInPriorityAndGoalOrder(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	f.agent.ProposalLimit = 1
	first := f.newIssueProposal(t, 1, "P2")
	onGoal := f.newIssueProposal(t, 2, "P1")
	offGoal := f.newIssueProposal(t, 3, "P1")
	g := goalAdd(t, f.s, "目標", "")
	attach(t, f.s, onGoal, g.ID)

	if _, err := f.run(t, succeededInvoker(j2OutputFor(true, nil)), nil); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]Status{onGoal: StatusAwaitingPlanApproval, offGoal: StatusClassified, first: StatusClassified} {
		if got := f.detail(t, id).Status; got != want {
			t.Errorf("%s status = %s, want %s", id, got, want)
		}
	}

	// 1 件減る（取り下げる）と、次の周で優先度の順に 1 件だけ計画する。
	preview, err := f.s.PrepareWithdraw(context.Background(), onGoal, "不要")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ExecuteWithdraw(context.Background(), WithdrawRequest{ChallengeID: onGoal, Reason: "不要", ExpectedVersion: preview.Version}, relayedAttestation(t, onGoal, "s", "q")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(t, succeededInvoker(j2OutputFor(true, nil)), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.detail(t, offGoal).Status; got != StatusAwaitingPlanApproval {
		t.Errorf("offGoal status = %s, want awaiting_plan_approval", got)
	}
	if got := f.detail(t, first).Status; got != StatusClassified {
		t.Errorf("first status = %s, want classified", got)
	}
}

func TestPlanAutoJ2_ByID_IgnoresTheLimitAndIsNotCounted(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	f.agent.ProposalLimit = 1
	f.newIssueProposal(t, 1, "P1")
	f.planByAI(t)
	direct := f.newIssueProposal(t, 2, "P1")

	if _, err := f.run(t, succeededInvoker(j2OutputFor(true, nil)), &direct); err != nil {
		t.Fatal(err)
	}
	if got := f.detail(t, direct).Status; got != StatusAwaitingPlanApproval {
		t.Fatalf("direct status = %s, want awaiting_plan_approval", got)
	}
	// ID を指定した計画は数えない: 上限 2 なら、手で登録した 1 件のほかにもう 1 件を自動で計画できる。
	f.agent.ProposalLimit = 2
	next := f.newIssueProposal(t, 3, "P1")
	if got, want := f.autoTargets(t), []string{next}; !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %v, want %v", got, want)
	}
}

func TestProposal_ChallengeCreatedFromChat_IsNotAProposalEvenWithAnIssue(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	f.agent.ProposalLimit = 1
	f.newIssueProposal(t, 1, "P1")
	f.planByAI(t)
	asked := f.newIssueProposal(t, 2, "P1")
	chat := newChatFix(t, f.s)
	cid, _ := parseChallengeID(asked)
	if err := f.s.mutateAs(context.Background(), "alice", ChannelCLI, VerificationNone, func(tx *sql.Tx, rec *activityRecorder) error {
		mark, err := resolveChatMark(context.Background(), tx, chat.sessionMark().Session)
		if err != nil {
			return err
		}
		return linkChatChallenge(context.Background(), tx, mark, cid, chatLinkCreate, formatTimestamp(rec.at))
	}); err != nil {
		t.Fatal(err)
	}

	if got, want := f.autoTargets(t), []string{asked}; !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %v, want %v（対話の欄で作った課題は上限にかからない）", got, want)
	}
}

func TestProposal_IssueIngestedFromChat_IsNotAProposal(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	f.agent.ProposalLimit = 1
	f.newIssueProposal(t, 1, "P1")
	f.planByAI(t)
	chat := newChatFix(t, f.s)
	src := excludeOthersSource("s", []string{"o/q"}, []string{"masanami"})
	up := &fakeUpstream{issues: map[string][]UpstreamIssue{"o/q": {issueFixture("o/q#7", "https://github.com/o/q/issues/7", "seven", "b", "carol", nil, nil)}}}
	res, err := f.s.IngestSelected(context.Background(), ChannelCLI, IngestSelectedInput{Sources: []SourceEntry{src}, Specs: []string{"o/q#7"}, Upstream: up, Chat: chat.sessionMark()})
	if err != nil {
		t.Fatal(err)
	}
	asked := res.Ingested[0].ChallengeID
	if _, err := f.s.ClassifyChallenge(context.Background(), ChannelCLI, asked, ClassifyInput{Priority: "P1"}); err != nil {
		t.Fatal(err)
	}

	if got, want := f.autoTargets(t), []string{asked}; !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %v, want %v（対話の欄で頼んだ課題は上限にかからない）", got, want)
	}
}

func TestOverview_MarksPlanApprovalProposals(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	issue := f.newIssueProposal(t, 1, "P1")
	f.planByAI(t)
	manual := f.newClassified(t, "manual", "P1").ID
	f.planManually(t, manual)

	ov, err := f.s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ov.Proposals[issue] || ov.Proposals[manual] {
		t.Fatalf("Proposals = %v, want only %s", ov.Proposals, issue)
	}
}

func TestProposal_HandWrittenPlan_IsNotCountedAndNotMarked(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	f.agent.ProposalLimit = 1
	waiting := f.newIssueProposal(t, 1, "P1")
	f.planByAI(t)
	hand := f.newIssueProposal(t, 2, "P1")
	f.planManually(t, hand)

	// 手で書いた計画の課題を足しても、AI の提案の枠は減らない（上限 1 のまま、手書きでない待ちは 1 件）。
	if got := f.detail(t, hand).Status; got != StatusAwaitingPlanApproval {
		t.Fatalf("hand status = %s, want awaiting_plan_approval", got)
	}
	var n int
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		n, err = countWaitingProposals(context.Background(), tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("countWaitingProposals = %d, want 1（手書きの版は数えない）", n)
	}
	// 上限 2 なら、手書きを足した後でもう 1 件を AI が計画できる（枠が減っていない）。
	f.agent.ProposalLimit = 2
	next := f.newIssueProposal(t, 3, "P1")
	if got, want := f.autoTargets(t), []string{next}; !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %v, want %v", got, want)
	}

	ov, err := f.s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ov.Proposals[waiting] || ov.Proposals[hand] {
		t.Fatalf("Proposals = %v, want only %s（手書きの版は「提案」に出さない）", ov.Proposals, waiting)
	}
}

func TestProposal_AIRevisionAfterHandWrittenPlan_IsAProposalAgain(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	fixedActor(t, "alice")
	id := f.newIssueProposal(t, 1, "P1")
	f.planManually(t, id)

	// 手書きの版を差し戻すと分類済へ戻る。AI が作り直した新しい版は、どの版が手書きかで決めるので提案として数える。
	reason := "作り直して"
	prev, err := f.s.PrepareRejection(context.Background(), id, reason)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.ExecuteApproval(context.Background(), ApprovalRequest{
		ChallengeID: id, ExpectedVersion: prev.Version, Decision: ApprovalDecisionRejected, Reason: &reason,
	}, verifiedAttestationForTest(t, id)); err != nil {
		t.Fatal(err)
	}
	f.planByAI(t)
	if got := f.detail(t, id).Status; got != StatusAwaitingPlanApproval {
		t.Fatalf("status = %s, want awaiting_plan_approval", got)
	}

	ov, err := f.s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ov.Proposals[id] {
		t.Fatalf("Proposals = %v, want %s（AI が作り直した版は提案）", ov.Proposals, id)
	}
	var n int
	if err := f.s.db.Read(context.Background(), func(tx *sql.Tx) (err error) {
		n, err = countWaitingProposals(context.Background(), tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("countWaitingProposals = %d, want 1", n)
	}
}

// selectJ2AutoTargetsNoDecl は提案の上限を既定にして対象を選ぶ（上限を扱わない試験の口）。
func selectJ2AutoTargetsNoDecl(ctx context.Context, tx *sql.Tx) ([]int64, []NotStarted, error) {
	return selectJ2AutoTargets(ctx, tx, nil)
}

func TestLoadAgentDeclaration_ProposalLimit(t *testing.T) {
	t.Parallel()
	d, err := LoadAgentDeclaration(writeAgentJSON(t, `{}`))
	if err != nil || d.ProposalLimit != 5 {
		t.Fatalf("default ProposalLimit = %v, %v; want 5", d, err)
	}
	d, err = LoadAgentDeclaration(writeAgentJSON(t, `{"proposal_limit": 2}`))
	if err != nil || d.ProposalLimit != 2 {
		t.Fatalf("ProposalLimit = %v, %v; want 2", d, err)
	}
	for _, bad := range []string{`0`, `-1`, `1.5`, `"3"`, `null`} {
		if _, err := LoadAgentDeclaration(writeAgentJSON(t, `{"proposal_limit": `+bad+`}`)); !errors.Is(err, ErrConfigInvalid) {
			t.Errorf("proposal_limit=%s error = %v, want ErrConfigInvalid", bad, err)
		}
	}
}
