package core

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 仮決めの直しを計画を作る判断点（J2）の入力の区画「仮決めの直し」と、作り直した計画の承認の後の委譲（J3）の入力の
// 区画「前の計画の成果物」へ渡す道を、実ストアで確かめる。

// seedPDOn は課題 C-1 へ未確認の仮決めを 1 件足す（PD の ID は足した順）。
func seedPDOn(t *testing.T, s *Store, q, decision string) {
	t.Helper()
	cyc := coretest.InsertCycle(t, s.workspace, "manual", 100_000_000, "2026-01-01T00:00:00.000Z")
	coretest.SeedProvisionalDecision(t, s.workspace, cyc, 1, "answer", `["`+q+`"]`, decision, "2026-01-01T00:00:01.000Z")
}

func correctPDAs(t *testing.T, s *Store, id, text string) {
	t.Helper()
	if _, err := s.CorrectProvisionalDecision(context.Background(), id, text, verifiedAttestationForTest(t, id)); err != nil {
		t.Fatalf("correct %s: %v", id, err)
	}
}

// AC-3015992e・AC-b8d705b2・AC-bc1af072: 直しで分類済へ戻した課題の J2 の入力に区画「仮決めの直し」が入り、直しの文・問い・SV が決めたこと・
// 前の計画の版と本文・オーナーの決定が優先される旨の文を含む。
func TestProvisionalReplanJ2_SectionCarriesTheCorrectionTheQuestionAndThePreviousPlan(t *testing.T) {
	t.Parallel()
	f := newPAFixture(t, 1, false)
	if err := f.approve(t, ttyAtt(t, f.id)); err != nil {
		t.Fatal(err)
	}
	seedPDOn(t, f.s, "QUESTION-MARKER", "SV-DECISION-MARKER")
	correctPDAs(t, f.s, "PD-1", "CORRECTION-MARKER")
	in, _ := f.j2Input(t, paPlanOut(1, false))
	sec, ok := j2SectionText(in, ProvisionalCorrectionSectionLabel)
	if !ok {
		t.Fatalf("J2 input lacks %q:\n%s", ProvisionalCorrectionSectionLabel, allSectionsText(in.Sections))
	}
	for _, want := range []string{"CORRECTION-MARKER", "QUESTION-MARKER", "SV-DECISION-MARKER", "PD-1", "前の計画（版 1）の本文:",
		"SUMMARY-MARKER", "DONE-MARKER",
		"直しはオーナーの決定であり、前の計画・SV が決めたことと食い違う点は直しに従う"} {
		if !strings.Contains(sec, want) {
			t.Errorf("section lacks %q:\n%s", want, sec)
		}
	}
	if !strings.HasPrefix(sec, "オーナーが") || strings.Index(sec, "直しに従う") > strings.Index(sec, "CORRECTION-MARKER") {
		t.Errorf("the owner-decision sentence is not at the head of the section:\n%s", sec)
	}
}

// AC-3430eb71: 同じ課題の直された仮決め 2 件は、直した順に並ぶ（PD の番号の順ではない）。
func TestProvisionalReplanJ2_TwoCorrectionsAreInTheOrderTheyWereCorrected(t *testing.T) {
	t.Parallel()
	f := newPAFixture(t, 1, false)
	if err := f.approve(t, ttyAtt(t, f.id)); err != nil {
		t.Fatal(err)
	}
	seedPDOn(t, f.s, "Q1", "D1")
	seedPDOn(t, f.s, "Q2", "D2")
	// 直す: 先に PD-2、後に PD-1。直しで分類済へ戻るので、2 件目は分類済のまま直す（状態は変わらない）。
	correctPDAs(t, f.s, "PD-2", "FIRST-CORRECTION")
	correctPDAs(t, f.s, "PD-1", "SECOND-CORRECTION")
	in, _ := f.j2Input(t, paPlanOut(1, false))
	sec, ok := j2SectionText(in, ProvisionalCorrectionSectionLabel)
	if !ok {
		t.Fatalf("J2 input lacks the section:\n%s", allSectionsText(in.Sections))
	}
	a, b := strings.Index(sec, "FIRST-CORRECTION"), strings.Index(sec, "SECOND-CORRECTION")
	if a < 0 || b < 0 || a > b {
		t.Errorf("corrections are not in the order they were corrected (first at %d, second at %d):\n%s", a, b, sec)
	}
}

// AC-db9c9259: 直しより後に作られた計画がある課題の J2 の入力に、その直しを含む区画は入らない。
func TestProvisionalReplanJ2_NoSectionWhenAPlanWasMadeAfterTheCorrection(t *testing.T) {
	t.Parallel()
	f := newPAFixture(t, 1, false)
	if err := f.approve(t, ttyAtt(t, f.id)); err != nil {
		t.Fatal(err)
	}
	seedPDOn(t, f.s, "Q", "D")
	correctPDAs(t, f.s, "PD-1", "CORRECTION-MARKER")
	// 直しの後の時刻に、最新の計画の作成時刻を動かす（直しを踏まえて作った計画が差し戻された状態）。
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE task_plan SET created_at = '2999-01-01T00:00:00.000Z' WHERE challenge_id = 1`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	in, _ := f.j2Input(t, paPlanOut(1, false))
	if sec, ok := j2SectionText(in, ProvisionalCorrectionSectionLabel); ok {
		t.Errorf("J2 input has the section although a plan was made after the correction:\n%s", sec)
	}
}

// AC-0ecbf397: 直された仮決めが無い課題（未確認の仮決めだけ・仮決めが無い）の J2 の入力に、区画「仮決めの直し」は入らない。
func TestProvisionalReplanJ2_NoSectionWithoutACorrection(t *testing.T) {
	t.Parallel()
	f := newJ2Fixture(t)
	ch := f.newClassified(t, "plain", "P1")
	seedPDOn(t, f.s, "Q", "D")
	var got JudgmentLaunchInput
	inv := succeededInvoker(j2OutputFor(false, nil))
	inv.onInvoke = func(in JudgmentLaunchInput) { got = in }
	if _, err := f.run(t, inv, idPtr(ch.ID)); err != nil {
		t.Fatal(err)
	}
	if sec, ok := j2SectionText(got, ProvisionalCorrectionSectionLabel); ok {
		t.Errorf("J2 input has the section without a correction:\n%s", sec)
	}
}

// AC-9fbcb343: 変更の提案の成果物を持つ委譲がある進行中の課題の仮決めを直して分類済へ戻し、作り直した計画が承認されると、
// 次の委譲の指示文（J3）の入力に区画「前の計画の成果物」が入り、その変更の提案を含む。
func TestProvisionalReplanJ3_DelegationAfterTheNewPlanCarriesThePreviousDeliverable(t *testing.T) {
	t.Parallel()
	f := newDelegateFixture(t)
	ctx := context.Background()
	id := f.questionHold(t)
	// 保留に印を付けずに答える（回答の印からの引き継ぎではなく、仮決めの直しからの引き継ぎだけを確かめる）。
	if _, _, err := f.answer(t, id, "ANSWER", false); err != nil {
		t.Fatalf("answer: %v", err)
	}
	if got := f.detail(t, id).Status; got != StatusInProgress {
		t.Fatalf("status = %s, want in_progress", got)
	}
	seedPDOn(t, f.s, "Q", "D")
	correctPDAs(t, f.s, "PD-1", "CORRECTION-MARKER")
	if got := f.detail(t, id).Status; got != StatusClassified {
		t.Fatalf("status after the correction = %s, want classified", got)
	}

	f.agent = newAgentDeclForJ1Test(t, f.s, "POSITION")
	j2 := succeededInvoker(j2PlanOutput(func(m map[string]any) {
		m["repo"], m["operation"], m["size"] = "main-brief", "brief", "S"
		m["budget_impl_usd"], m["budget_review_usd"] = 6, 1
	}))
	if _, err := f.s.PlanAutoJ2(ctx, J2AutoInput{ChallengeID: &id, AgentDecl: f.pinned(), ConnDecl: f.conn, Invoker: j2, Upstream: f.upstream, CycleID: f.cycle(t, 300)}); err != nil {
		t.Fatalf("PlanAutoJ2: %v", err)
	}
	c, err := f.s.GetChallenge(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runApproval(t, f.s, &c.Challenge, ApprovalDecisionApproved, verifiedAttestationForTest(t, id)); err != nil {
		t.Fatalf("approve: %v", err)
	}
	f.deleg.result = JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: reportJSON(nil), ReportedTotalCostUSD: float64Ptr(1)}
	f.j3Inputs = nil
	f.runDelegation(t, id)
	if len(f.j3Inputs) == 0 {
		t.Fatal("J3 was not invoked")
	}
	j3 := allSectionsText(f.j3Inputs[len(f.j3Inputs)-1].Sections)
	for _, want := range []string{labelPreviousDeliverable, "pr: https://github.com/o/r/pull/7", "branch: feat/x"} {
		if !strings.Contains(j3, want) {
			t.Errorf("J3 input lacks %q:\n%s", want, j3)
		}
	}
}

// 同じミリ秒に直した 2 件も、直した操作の順（作業ログの順）に並ぶ。
func TestProvisionalReplanJ2_SameMillisecondCorrectionsKeepTheOperationOrder(t *testing.T) {
	t.Parallel()
	f := newPAFixture(t, 1, false)
	if err := f.approve(t, ttyAtt(t, f.id)); err != nil {
		t.Fatal(err)
	}
	seedPDOn(t, f.s, "Q1", "D1")
	seedPDOn(t, f.s, "Q2", "D2")
	correctPDAs(t, f.s, "PD-2", "FIRST-CORRECTION")
	correctPDAs(t, f.s, "PD-1", "SECOND-CORRECTION")
	if err := f.s.db.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE provisional_decision SET confirmed_at = '2999-01-01T00:00:00.000Z' WHERE status = 'corrected'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	in, _ := f.j2Input(t, paPlanOut(1, false))
	sec, _ := j2SectionText(in, ProvisionalCorrectionSectionLabel)
	a, b := strings.Index(sec, "FIRST-CORRECTION"), strings.Index(sec, "SECOND-CORRECTION")
	if a < 0 || b < 0 || a > b {
		t.Errorf("order broken at the same timestamp (first at %d, second at %d):\n%s", a, b, sec)
	}
}

// J2 の入力を読んだ後に直しが増えたら、その計画は保存しない。
func TestProvisionalReplanJ2_ACorrectionAddedWhileJ2RunsIsNotLost(t *testing.T) {
	t.Parallel()
	f := newPAFixture(t, 1, false)
	if err := f.approve(t, ttyAtt(t, f.id)); err != nil {
		t.Fatal(err)
	}
	seedPDOn(t, f.s, "Q1", "D1")
	seedPDOn(t, f.s, "Q2", "D2")
	correctPDAs(t, f.s, "PD-1", "FIRST")
	inv := succeededInvoker(paPlanOut(1, false))
	inv.onInvoke = func(JudgmentLaunchInput) { correctPDAs(t, f.s, "PD-2", "LATE") }
	_, _ = f.run(t, inv, idPtr(f.id))
	if got := f.detail(t, f.id).Status; got != StatusClassified {
		t.Fatalf("status = %s, want classified (the plan must not be saved)", got)
	}
	in, _ := f.j2Input(t, paPlanOut(1, false))
	if sec, _ := j2SectionText(in, ProvisionalCorrectionSectionLabel); !strings.Contains(sec, "LATE") {
		t.Errorf("the late correction is missing from the next input:\n%s", sec)
	}
}
