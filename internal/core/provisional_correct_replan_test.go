package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 完了していない課題の SV の仮決めを直す道（docs/features/supervisor-provisional-decisions.md の決定 3・4・6・7）を、実ストアで確かめる。
// 計画の承認待ち・進行中・検証中・完了確認待ちの課題は分類済へ戻し（T24）、分類済・未分類の課題は状態を変えない。どれも effect は replan。

// replanFromStates は、直すと分類済へ戻る（遷移の書き込みが走る）課題の状態。
var replanFromStates = []Status{StatusAwaitingPlanApproval, StatusInProgress, StatusVerifying, StatusAwaitingCompletionApproval}

// pdReplanTables は、直しで何も変わらないことを見る表。
var pdReplanTables = []string{"provisional_decision", "challenge", "activity", "operation", "operation_execution", "approval", "occurrence", "hold", "contract_run", "task", "run"}

// pdPlanSpec は、タスク keys（題名は「タスク <key>」）を持つ構造化した計画の出力。
func pdPlanSpec(t *testing.T, keys ...string) string {
	t.Helper()
	tasks := []map[string]any{}
	for _, k := range keys {
		tasks = append(tasks, map[string]any{"key": k, "title": "タスク " + k, "body": "本文 " + k, "done_criteria": "完了条件 " + k,
			"non_goals": []string{}, "depends_on": []string{}, "repo": "example/repo", "operation": "brief"})
	}
	b, err := json.Marshal(map[string]any{"tasks": tasks})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// pdStatusStore は課題 C-1 が st にあり、未確認の仮決めを n 件持つストア。
func pdStatusStore(t *testing.T, n int, st Status) *Store {
	t.Helper()
	s := pdStore(t, n)
	setChallengeStatus(t, s, 1, st)
	return s
}

func correctPD1(t *testing.T, s *Store) (*ProvisionalDecision, error) {
	t.Helper()
	return s.CorrectProvisionalDecision(context.Background(), "PD-1", "直し", verifiedAttestationForTest(t, "PD-1"))
}

func challengeLines(t *testing.T, s *Store, action string) []Activity {
	t.Helper()
	all, err := s.ListActivities(context.Background(), strPtr("C-1"))
	if err != nil {
		t.Fatal(err)
	}
	var out []Activity
	for _, a := range all {
		if a.Entity == "challenge" && a.Action == action {
			out = append(out, a)
		}
	}
	return out
}

func tableCount(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	readForTest(t, s, func(tx *sql.Tx) error { return tx.QueryRow(query, args...).Scan(&n) })
	return n
}

func challengeOf(t *testing.T, s *Store, id string) *Challenge {
	t.Helper()
	d, err := s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return &d.Challenge
}

func assertPendingStill(t *testing.T, s *Store) {
	t.Helper()
	if ids := pdPendingIDs(t, s); len(ids) != 1 || ids[0] != "PD-1" {
		t.Errorf("pending = %v, want PD-1 still pending", ids)
	}
}

// AC-aa260a6c・AC-33bac544・AC-5b93f878・AC-eb2d8e26・AC-1c87751a・AC-1bef0e64: 計画の承認待ち・進行中・検証中・完了確認待ちの課題の仮決めを直すと、
// 仮決めは corrected・effect replan（直しの課題は作らない）になり、課題は分類済へ戻って版が 1 つ上がる。
func TestProvisionalCorrectReplan_UnfinishedStatesReturnToClassified(t *testing.T) {
	t.Parallel()
	for _, st := range replanFromStates {
		t.Run(string(st), func(t *testing.T) {
			t.Parallel()
			s := pdStatusStore(t, 1, st)
			beforeVersion := challengeOf(t, s, "C-1").Version
			beforeCount := challengeCount(t, s)
			d, err := correctPD1(t, s)
			if err != nil {
				t.Fatalf("CorrectProvisionalDecision() error = %v", err)
			}
			if d.Status != ProvisionalStatusCorrected || d.CorrectionEffect == nil || *d.CorrectionEffect != ProvisionalCorrectionReplan || d.CorrectionChallengeID != nil {
				t.Errorf("decision = %+v, want corrected / replan / no correction challenge", d)
			}
			c := challengeOf(t, s, "C-1")
			if c.Status != StatusClassified || c.Version != beforeVersion+1 {
				t.Errorf("challenge = %s v%d, want classified v%d", c.Status, c.Version, beforeVersion+1)
			}
			if challengeCount(t, s) != beforeCount {
				t.Errorf("a challenge was created")
			}
			if ids := pdPendingIDs(t, s); len(ids) != 0 {
				t.Errorf("pending = %v, want none", ids)
			}
		})
	}
}

// AC-09f8e3c2: 分類済へ戻すと、作業ログに entity=challenge・action=provisional_correct の行がちょうど 1 つ、前の状態と後の状態 classified を持って書かれる。
func TestProvisionalCorrectReplan_WritesOneChallengeLineWithBeforeAndAfter(t *testing.T) {
	t.Parallel()
	for _, st := range replanFromStates {
		t.Run(string(st), func(t *testing.T) {
			t.Parallel()
			s := pdStatusStore(t, 1, st)
			if _, err := correctPD1(t, s); err != nil {
				t.Fatal(err)
			}
			lines := challengeLines(t, s, "provisional_correct")
			if len(lines) != 1 || lines[0].EntityID != "C-1" {
				t.Fatalf("lines = %+v, want exactly one challenge provisional_correct line on C-1", lines)
			}
			var before, after map[string]any
			if err := json.Unmarshal(lines[0].Before, &before); err != nil || before["status"] != string(st) {
				t.Errorf("before = %s, want status %s", lines[0].Before, st)
			}
			if err := json.Unmarshal(lines[0].After, &after); err != nil || after["status"] != "classified" || after["provisional_decision"] != "PD-1" {
				t.Errorf("after = %s, want status classified for PD-1", lines[0].After)
			}
		})
	}
}

// AC-1edd005c・AC-1bef0e64: 分類済の課題（と未分類の課題）は状態も版も変えず、課題の作業ログの行も足さず、effect だけ replan にする。
func TestProvisionalCorrectReplan_ClassifiedAndUnclassifiedStayAndRecordReplan(t *testing.T) {
	t.Parallel()
	for _, st := range []Status{StatusClassified, StatusUnclassified} {
		t.Run(string(st), func(t *testing.T) {
			t.Parallel()
			s := pdStatusStore(t, 1, st)
			before := challengeOf(t, s, "C-1")
			challengeRowsBefore := len(challengeLines(t, s, "provisional_correct"))
			d, err := correctPD1(t, s)
			if err != nil {
				t.Fatal(err)
			}
			if d.Status != ProvisionalStatusCorrected || *d.CorrectionEffect != ProvisionalCorrectionReplan {
				t.Errorf("decision = %+v, want corrected / replan", d)
			}
			after := challengeOf(t, s, "C-1")
			if after.Status != st || after.Version != before.Version {
				t.Errorf("challenge = %s v%d, want %s v%d unchanged", after.Status, after.Version, st, before.Version)
			}
			if got := len(challengeLines(t, s, "provisional_correct")); got != challengeRowsBefore {
				t.Errorf("challenge provisional_correct lines = %d, want %d", got, challengeRowsBefore)
			}
		})
	}
}

// 直す前の確認（PrepareProvisionalCorrect）は、完了していない課題で effect replan を返し、何も書かない。
func TestProvisionalCorrectReplan_PrepareReturnsReplanAndWritesNothing(t *testing.T) {
	t.Parallel()
	s := pdStatusStore(t, 1, StatusInProgress)
	before := coretest.DumpTables(t, s.workspace, pdReplanTables...)
	_, effect, err := s.PrepareProvisionalCorrect(context.Background(), "PD-1", "直し")
	if err != nil || effect != ProvisionalCorrectionReplan {
		t.Fatalf("effect = %q, %v; want replan", effect, err)
	}
	if after := coretest.DumpTables(t, s.workspace, pdReplanTables...); after != before {
		t.Errorf("rows changed by Prepare")
	}
}

// 決定 7: 確認で見せた後の操作（new_challenge）が、書き込みの時点で replan に変わっていたら、ErrConflict で何も書かない。
func TestProvisionalCorrectReplan_ExpectedEffectChangedIsAConflict(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdDoneStore(t, 1)
	_, shown, err := s.PrepareProvisionalCorrect(ctx, "PD-1", "直し")
	if err != nil || shown != ProvisionalCorrectionNewChallenge {
		t.Fatalf("shown = %q, %v; want new_challenge", shown, err)
	}
	setChallengeStatus(t, s, 1, StatusVerifying) // 確認を待つ間に、課題が検証中へ戻った
	before := coretest.DumpTables(t, s.workspace, pdReplanTables...)
	if _, err := s.CorrectProvisionalDecisionExpecting(ctx, "PD-1", "直し", shown, verifiedAttestationForTest(t, "PD-1")); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if after := coretest.DumpTables(t, s.workspace, pdReplanTables...); after != before {
		t.Errorf("rows changed after the conflicting correction")
	}
}

// pdPlanApprovalStore は、計画の承認の記録を 1 件持つ、計画の承認待ちの課題 C-1 と未確認の仮決め 1 件を持つストア。
func pdPlanApprovalStore(t *testing.T) *Store {
	t.Helper()
	s := pdStore(t, 1)
	coretest.InsertApprovedPlan(t, s.workspace, 1, "計画", pdPlanSpec(t, "a"))
	setChallengeStatus(t, s, 1, StatusAwaitingPlanApproval)
	return s
}

// pdCompletionStore は、完了確認待ちの課題 C-1（未承認の release 2 件つき）と未確認の仮決め 1 件を持つストア。承認の記録を 1 件持つ。
func pdCompletionStore(t *testing.T) *Store {
	t.Helper()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	setUpChallengeAwaitingCompletionWithOperations(t, s)
	seedPDs(t, s, 1)
	coretest.InsertApprovedPlan(t, s.workspace, 1, "計画", pdPlanSpec(t, "a"))
	setChallengeStatus(t, s, 1, StatusAwaitingCompletionApproval)
	return s
}

// AC-8b36ede7・AC-d41f5f1f: 計画の承認待ちの課題の仮決めを直しても、承認の表の行数も plan_rejected の発生の行数も変わらない（差し戻しの記録を作らない）。
// AC-04bc3597: 戻した後の計画の承認は誤りになる。
func TestProvisionalCorrectReplan_PlanApprovalIsClosedWithoutARejection(t *testing.T) {
	t.Parallel()
	s := pdPlanApprovalStore(t)
	approvals := tableCount(t, s, `SELECT COUNT(*) FROM approval`)
	rejected := tableCount(t, s, `SELECT COUNT(*) FROM occurrence WHERE kind = 'plan_rejected'`)
	if approvals == 0 {
		t.Fatal("fixture must have an approval row")
	}
	if _, err := correctPD1(t, s); err != nil {
		t.Fatal(err)
	}
	if got := tableCount(t, s, `SELECT COUNT(*) FROM approval`); got != approvals {
		t.Errorf("approval rows = %d, want %d", got, approvals)
	}
	if got := tableCount(t, s, `SELECT COUNT(*) FROM occurrence WHERE kind = 'plan_rejected'`); got != rejected {
		t.Errorf("plan_rejected occurrences = %d, want %d", got, rejected)
	}
	c := challengeOf(t, s, "C-1")
	if c.Status != StatusClassified {
		t.Fatalf("status = %s, want classified", c.Status)
	}
	_, _, err := s.ExecuteApproval(context.Background(), ApprovalRequest{ChallengeID: "C-1", ExpectedVersion: c.Version, Decision: ApprovalDecisionApproved},
		verifiedAttestationForTest(t, "C-1"))
	if err == nil {
		t.Fatal("approving the plan after the correction must fail")
	}
	if !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("err = %v, want ErrInvalidTransition", err)
	}
	if got := challengeOf(t, s, "C-1").Status; got != StatusClassified {
		t.Errorf("status = %s, want classified", got)
	}
}

// AC-a3388c76・AC-855e89d0: 完了確認待ちの課題の仮決めを直しても、承認の表の行数も completion_rejected の発生の行数も変わらない。
// completion_direct の課題でも分類済へ戻り、completion_direct は下りる。
func TestProvisionalCorrectReplan_CompletionApprovalIsClosedWithoutARejection(t *testing.T) {
	t.Parallel()
	for _, direct := range []bool{false, true} {
		name := "通常"
		if direct {
			name = "completion_direct"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := pdCompletionStore(t)
			if direct {
				coretest.Exec(t, s.workspace, `UPDATE challenge SET completion_direct = 1 WHERE id = 1`)
			}
			approvals := tableCount(t, s, `SELECT COUNT(*) FROM approval`)
			rejected := tableCount(t, s, `SELECT COUNT(*) FROM occurrence WHERE kind = 'completion_rejected'`)
			if approvals == 0 {
				t.Fatal("fixture must have an approval row")
			}
			if _, err := correctPD1(t, s); err != nil {
				t.Fatal(err)
			}
			if got := tableCount(t, s, `SELECT COUNT(*) FROM approval`); got != approvals {
				t.Errorf("approval rows = %d, want %d", got, approvals)
			}
			if got := tableCount(t, s, `SELECT COUNT(*) FROM occurrence WHERE kind = 'completion_rejected'`); got != rejected {
				t.Errorf("completion_rejected occurrences = %d, want %d", got, rejected)
			}
			if c := challengeOf(t, s, "C-1"); c.Status != StatusClassified {
				t.Errorf("status = %s, want classified", c.Status)
			}
			if got := tableCount(t, s, `SELECT completion_direct FROM challenge WHERE id = 1`); got != 0 {
				t.Errorf("completion_direct = %d, want 0", got)
			}
		})
	}
}

// AC-4ced5a2c・AC-08e305bc・AC-cd5f8d78: 完了確認待ちの課題の、承認待ちと承認済みで未実行の release は closed（challenge_rejected）になり、
// 作業ログに release ごとの op_close が 1 行ずつ、仮決めの直しと分かる理由つきで書かれる。
func TestProvisionalCorrectReplan_WithdrawsPendingAndApprovedReleases(t *testing.T) {
	t.Parallel()
	s := pdStatusStore(t, 1, StatusAwaitingCompletionApproval)
	pending := coretest.InsertReleaseOperation(t, s.workspace, 1, "https://github.com/o/r/pull/9", "pending")
	approved := coretest.InsertApprovedRelease(t, s.workspace, 1, "https://github.com/o/r/pull/10", "abc123", "2026-10-22T00:00:00.000Z")
	if _, err := correctPD1(t, s); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]int64{"承認待ち": pending, "承認済み": approved} {
		if st, r := opStateReason(t, s, id); st != "closed" || r.String != string(ClosedReasonChallengeRejected) {
			t.Errorf("%s release = %s/%s, want closed/challenge_rejected", name, st, r.String)
		}
		eid := formatOperationID(id)
		var lines []Activity
		all, err := s.ListActivities(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range all {
			if a.Entity == "operation" && a.Action == ActivityActionOpClose && a.EntityID == eid {
				lines = append(lines, a)
			}
		}
		if len(lines) != 1 {
			t.Fatalf("%s: op_close lines = %d, want 1", name, len(lines))
		}
		var after map[string]any
		if err := json.Unmarshal(lines[0].After, &after); err != nil {
			t.Fatal(err)
		}
		if after["closed_reason"] != string(ClosedReasonChallengeRejected) || !strings.Contains(after["reason"].(string), "仮決め PD-1 の直し") {
			t.Errorf("%s: after = %v, want closed_reason challenge_rejected and a reason naming the correction of PD-1", name, after)
		}
	}
	var ch map[string]any
	if err := json.Unmarshal(challengeLines(t, s, "provisional_correct")[0].After, &ch); err != nil {
		t.Fatal(err)
	}
	if got, _ := ch["withdrawn_releases"].([]any); len(got) != 2 {
		t.Errorf("withdrawn_releases = %v, want 2 ids", ch["withdrawn_releases"])
	}
}

// AC-ec4b0596: 試行が終わっていない（マージを依頼している最中の）release は閉じない。課題の作業ログの running_releases に残る。
func TestProvisionalCorrectReplan_KeepsARunningRelease(t *testing.T) {
	t.Parallel()
	s := pdStatusStore(t, 1, StatusAwaitingCompletionApproval)
	opID := coretest.InsertApprovedRelease(t, s.workspace, 1, "https://github.com/o/r/pull/10", "abc123", "2026-10-22T00:00:00.000Z")
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	coretest.InsertOperationExecution(t, s.workspace, opID, coretest.ExecutionAttempt{
		StartedAt: formatTimestamp(time.Now().UTC()), ApprovedHead: "abc123", PID: int64(os.Getpid()), Host: host,
	})
	opBefore := coretest.DumpTables(t, s.workspace, "operation")
	if _, err := correctPD1(t, s); err != nil {
		t.Fatal(err)
	}
	if st, _ := opStateReason(t, s, opID); st != "approved" {
		t.Errorf("running release state = %s, want approved", st)
	}
	if after := coretest.DumpTables(t, s.workspace, "operation"); after != opBefore {
		t.Errorf("operation rows changed")
	}
	var ch map[string]any
	if err := json.Unmarshal(challengeLines(t, s, "provisional_correct")[0].After, &ch); err != nil {
		t.Fatal(err)
	}
	if got, _ := ch["running_releases"].([]any); len(got) != 1 || got[0] != formatOperationID(opID) {
		t.Errorf("running_releases = %v, want [%s]", ch["running_releases"], formatOperationID(opID))
	}
	if _, ok := ch["withdrawn_releases"]; ok {
		t.Errorf("withdrawn_releases = %v, want none", ch["withdrawn_releases"])
	}
}

// release が無い課題では、op_close の作業ログは書かない。
func TestProvisionalCorrectReplan_NoReleasesWritesNoOpClose(t *testing.T) {
	t.Parallel()
	s := pdStatusStore(t, 1, StatusInProgress)
	if _, err := correctPD1(t, s); err != nil {
		t.Fatal(err)
	}
	if n := tableCount(t, s, `SELECT COUNT(*) FROM activity WHERE action = ?`, ActivityActionOpClose); n != 0 {
		t.Errorf("op_close lines = %d, want 0", n)
	}
}

// 完了の差し戻しの release の取り下げは、理由の文を引数にしても、いままでと同じ文を作業ログへ書く。
func TestRejectCompletion_KeepsTheWithdrawalReason(t *testing.T) {
	t.Parallel()
	f := newRelFixture(t)
	rejectCompletionForTest(t, f)
	all, err := f.s.ListActivities(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.Entity == "operation" && a.Action == ActivityActionOpClose {
			var after map[string]any
			if err := json.Unmarshal(a.After, &after); err != nil {
				t.Fatal(err)
			}
			if after["reason"] != "課題の完了が差し戻されたため、未実行のmain マージを取り消した" {
				t.Errorf("reason = %v", after["reason"])
			}
			return
		}
	}
	t.Fatal("no op_close line")
}

// 決定 7: 届いた記録のあるレビュー待ち・終わりを読んだ実行などの、処理していない委譲の記録は、answer --replan と同じに、直しでは触らない
// （作り直した計画の承認の後に取り消す）。作業している実行ではないので、直せる。
func TestProvisionalCorrectReplan_UnprocessedDelegationRecordsAreAccepted(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 1)
	coretest.InsertApprovedPlan(t, s.workspace, 1, "計画", pdPlanSpec(t, "a", "b"))
	coretest.InsertTaskContractRun(t, s.workspace, 1, "a", "c", "ext-done", "succeeded")
	coretest.InsertTaskContractRun(t, s.workspace, 1, "b", "c", "ext-waiting", "waiting")
	before := coretest.DumpTables(t, s.workspace, "contract_run")
	if _, err := correctPD1(t, s); err != nil {
		t.Fatalf("CorrectProvisionalDecision() error = %v", err)
	}
	if after := coretest.DumpTables(t, s.workspace, "contract_run"); after != before {
		t.Errorf("contract_run rows changed")
	}
	if c := challengeOf(t, s, "C-1"); c.Status != StatusClassified {
		t.Errorf("status = %s, want classified", c.Status)
	}
}

// AC-95434036: 作業している契約の実行がある課題の仮決めは、answer --replan と同じ判定・同じ種類の誤り（ErrValidation）で断り、何も変えない。
// 文面に作業しているタスクの名前を添える。
func TestProvisionalCorrectReplan_RefusedWhileAContractRunIsWorking(t *testing.T) {
	t.Parallel()
	for _, st := range []Status{StatusInProgress, StatusVerifying, StatusAwaitingCompletionApproval, StatusAwaitingPlanApproval} {
		t.Run(string(st), func(t *testing.T) {
			t.Parallel()
			s := pdStore(t, 1)
			coretest.InsertApprovedPlan(t, s.workspace, 1, "計画", pdPlanSpec(t, "a"))
			coretest.InsertTaskContractRun(t, s.workspace, 1, "a", "c", "ext-working", "running")
			setChallengeStatus(t, s, 1, st)
			before := coretest.DumpTables(t, s.workspace, pdReplanTables...)

			_, err := correctPD1(t, s)
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			if !strings.Contains(err.Error(), "タスク a") {
				t.Errorf("error %q lacks the working task's title", err)
			}
			_, _, prepErr := s.PrepareProvisionalCorrect(context.Background(), "PD-1", "直し")
			if !errors.Is(prepErr, ErrValidation) {
				t.Errorf("PrepareProvisionalCorrect err = %v, want ErrValidation", prepErr)
			}
			// answer --replan と同じ判定（checkReplanAllowed）の誤りと、同じ種類。
			var replanErr error
			readForTest(t, s, func(tx *sql.Tx) error {
				replanErr = checkReplanAllowed(context.Background(), tx, 1)
				return nil
			})
			if !errors.Is(replanErr, ErrValidation) || !strings.Contains(err.Error(), replanErr.Error()) {
				t.Errorf("replan error %v is not carried by %v", replanErr, err)
			}
			if after := coretest.DumpTables(t, s.workspace, pdReplanTables...); after != before {
				t.Errorf("rows changed")
			}
			assertPendingStill(t, s)
			if got := challengeOf(t, s, "C-1").Status; got != st {
				t.Errorf("status = %s, want %s", got, st)
			}
		})
	}
}

// AC-71854c97・AC-f567fe84・AC-a8fdbfe5: 対応待ちの課題（開いている保留がある）の仮決めは ErrInvalidTransition で断り、何も変えない。
// 文面は、開いている保留へ `flywheel answer <ID> --answer <回答> --replan` で答える道と、保留が閉じた後にもう一度直す道を案内する。
func TestProvisionalCorrectReplan_RefusedWhileAwaitingHuman(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 1)
	coretest.InsertHold(t, s.workspace, 1, "どうしますか", string(StatusInProgress), "2026-10-22T00:00:00.000Z", nil)
	setChallengeStatusKeepHolds(t, s, 1, StatusAwaitingHuman)
	before := coretest.DumpTables(t, s.workspace, pdReplanTables...)

	_, err := correctPD1(t, s)
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("err = %v, want ErrInvalidTransition", err)
	}
	for _, want := range []string{"flywheel answer C-1 --answer <回答> --replan", "保留が閉じた後", "flywheel provisional correct PD-1", "H-1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if _, _, prepErr := s.PrepareProvisionalCorrect(context.Background(), "PD-1", "直し"); !errors.Is(prepErr, ErrInvalidTransition) {
		t.Errorf("PrepareProvisionalCorrect err = %v, want ErrInvalidTransition", prepErr)
	}
	if after := coretest.DumpTables(t, s.workspace, pdReplanTables...); after != before {
		t.Errorf("rows changed")
	}
	assertPendingStill(t, s)
	if got := challengeOf(t, s, "C-1").Status; got != StatusAwaitingHuman {
		t.Errorf("status = %s, want awaiting_human", got)
	}
}

// 開いている保留が複数あるときは、答える保留を --hold で選ぶ道を案内する。
func TestProvisionalCorrectReplan_AwaitingHumanWithSeveralHoldsNamesTheHoldFlag(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 1)
	coretest.InsertApprovedPlan(t, s.workspace, 1, "計画", pdPlanSpec(t, "a"))
	coretest.InsertHold(t, s.workspace, 1, "問い 1", string(StatusInProgress), "2026-10-22T00:00:00.000Z", nil)
	coretest.InsertTaskHold(t, s.workspace, 1, "タスク a", "問い 2", string(StatusInProgress), "2026-10-22T00:00:01.000Z", "")
	setChallengeStatusKeepHolds(t, s, 1, StatusAwaitingHuman)
	_, err := correctPD1(t, s)
	if !errors.Is(err, ErrInvalidTransition) || !strings.Contains(err.Error(), "--hold <保留の ID>") || !strings.Contains(err.Error(), "H-1・H-2") {
		t.Errorf("err = %v, want ErrInvalidTransition naming --hold and both holds", err)
	}
}

// setChallengeStatusKeepHolds は課題の状態だけを書き換える（setChallengeStatus と違い、開いている保留を閉じない）。
func setChallengeStatusKeepHolds(t *testing.T, s *Store, id int64, st Status) {
	t.Helper()
	coretest.Exec(t, s.workspace, `UPDATE challenge SET status = ? WHERE id = ?`, string(st), id)
}

// 回答済みの保留（閉じていない）だけが残る課題は、開いている保留が無いので直せる。
func TestProvisionalCorrectReplan_AnAnsweredHoldDoesNotBlock(t *testing.T) {
	t.Parallel()
	s := pdStore(t, 1)
	coretest.InsertAnsweredHold(t, s.workspace, 1, "どうしますか", string(StatusInProgress), "2026-10-22T00:00:00.000Z")
	setChallengeStatusKeepHolds(t, s, 1, StatusInProgress)
	if _, err := correctPD1(t, s); err != nil {
		t.Fatalf("CorrectProvisionalDecision() error = %v", err)
	}
	if got := challengeOf(t, s, "C-1").Status; got != StatusClassified {
		t.Errorf("status = %s, want classified", got)
	}
}

// AC-378de13d: 遷移の書き込みが失敗したら（課題の更新・作業ログの書き込みの失敗の注入、課題の版の衝突）、直しの記録も遷移も残らない。
// 仮決めは pending のまま、課題の状態・作業ログの行数・release は変わらない。
func TestProvisionalCorrectReplan_AFailedTransitionWriteRollsEverythingBack(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, trigger string }{
		{"課題の更新", `CREATE TRIGGER inject BEFORE UPDATE ON challenge BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		{"課題の作業ログ", `CREATE TRIGGER inject BEFORE INSERT ON activity WHEN NEW.entity = 'challenge' AND NEW.action = 'provisional_correct' BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		{"仮決めの更新（遷移の後）", `CREATE TRIGGER inject BEFORE UPDATE ON provisional_decision BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		{"release の取り下げ", `CREATE TRIGGER inject BEFORE UPDATE ON operation BEGIN SELECT RAISE(ABORT, 'injected'); END`},
		// 課題の版の衝突: release の取り下げの作業ログを書いた時点で、課題の版が他の書き込みで進んだことにする（課題の更新が 0 行になる）。
		{"課題の版の衝突", `CREATE TRIGGER inject AFTER INSERT ON activity WHEN NEW.action = 'op_close' BEGIN UPDATE challenge SET version = version + 1 WHERE id = 1; END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := pdStatusStore(t, 1, StatusAwaitingCompletionApproval)
			coretest.InsertReleaseOperation(t, s.workspace, 1, "https://github.com/o/r/pull/9", "pending")
			before := coretest.DumpTables(t, s.workspace, pdReplanTables...)
			coretest.Exec(t, s.workspace, tc.trigger)
			_, err := correctPD1(t, s)
			if err == nil {
				t.Fatal("want an error")
			}
			want := "injected"
			if tc.name == "課題の版の衝突" {
				want = "expected to update 1 row"
			}
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want it to contain %q", err, want)
			}
			if after := coretest.DumpTables(t, s.workspace, pdReplanTables...); after != before {
				t.Errorf("rows changed after the failed correction")
			}
			assertPendingStill(t, s)
			if got := challengeOf(t, s, "C-1").Status; got != StatusAwaitingCompletionApproval {
				t.Errorf("status = %s, want awaiting_completion_approval", got)
			}
		})
	}
}

// 経路 chat の印でも、完了していない課題の仮決めを直せる（会話と課題の紐づけは足さない）。
func TestProvisionalCorrectReplan_ChatRouteReturnsToClassified(t *testing.T) {
	t.Parallel()
	s := pdStatusStore(t, 1, StatusInProgress)
	f := newChatFix(t, s)
	d, err := s.CorrectProvisionalDecision(context.Background(), "PD-1", "直し", f.mark(t, "PD-1"))
	if err != nil {
		t.Fatalf("CorrectProvisionalDecision() error = %v", err)
	}
	if d.ConfirmedRoute == nil || *d.ConfirmedRoute != "chat" || *d.CorrectionEffect != ProvisionalCorrectionReplan {
		t.Errorf("decision = %+v, want route chat / replan", d)
	}
	if got := challengeOf(t, s, "C-1").Status; got != StatusClassified {
		t.Errorf("status = %s, want classified", got)
	}
}

// 仮決めの直しで作り直した課題は、answer --replan と同じに「オーナーが手を入れた課題」になり、任せるモードの SV が作り直した計画を
// 仮決めで承認する対象から外れる。作業ログの作り直しの印（after.replan）も同じで、周の側の判定が作り直しと見る。
func TestProvisionalCorrectReplan_CountsAsOwnerHandledAndReplannedLikeAnswerReplan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdStatusStore(t, 1, StatusInProgress)
	read := func() (handled, replanned bool) {
		readForTest(t, s, func(tx *sql.Tx) error {
			var err error
			if handled, err = planApprovalOwnerHandled(ctx, tx, 1); err != nil {
				return err
			}
			replanned, err = replannedAfterApproval(ctx, tx, 1)
			return err
		})
		return
	}
	if handled, replanned := read(); handled || replanned {
		t.Fatalf("before the correction: handled=%v replanned=%v, want both false", handled, replanned)
	}
	if _, err := correctPD1(t, s); err != nil {
		t.Fatal(err)
	}
	if handled, replanned := read(); !handled || !replanned {
		t.Errorf("after the correction: handled=%v replanned=%v, want both true", handled, replanned)
	}
	var after map[string]any
	if err := json.Unmarshal(challengeLines(t, s, "provisional_correct")[0].After, &after); err != nil || after["replan"] != true {
		t.Errorf("after = %s, want replan=true", challengeLines(t, s, "provisional_correct")[0].After)
	}
}

// 認めただけ（confirm）の仮決めや、取り下げ・完了の課題の直し（replan でない）は、オーナーが手を入れた課題にしない。
func TestProvisionalCorrectReplan_ConfirmOrNonReplanCorrectionIsNotOwnerHandled(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdStatusStore(t, 1, StatusAwaitingPlanApproval)
	if _, err := s.ConfirmProvisionalDecision(ctx, "PD-1", verifiedAttestationForTest(t, "PD-1")); err != nil {
		t.Fatal(err)
	}
	readForTest(t, s, func(tx *sql.Tx) error {
		if handled, err := planApprovalOwnerHandled(ctx, tx, 1); err != nil || handled {
			t.Errorf("handled = %v, %v after a confirm; want false", handled, err)
		}
		return nil
	})
}

// 仮決めの直しで計画を作り直した課題は、前の計画の版で使った費用を新しい版の枠へ積み上げる（answer --replan の後と同じ）。
func TestProvisionalCorrectReplan_AccumulatesThePreviousPlanVersionSpend(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := pdStatusStore(t, 1, StatusInProgress)
	cost := int64(3_000_000)
	coretest.InsertRun(t, s.workspace, coretest.InsertRunInput{
		ChallengeID: 1, Kind: "contract", ChallengeVersion: 1, SessionID: "s-1", PID: 1, Host: "h",
		HeartbeatAt: "2026-10-22T00:00:00.000Z", StartedAt: "2026-10-22T00:00:00.000Z", EndedAt: "2026-10-22T00:00:01.000Z",
		Result: "succeeded", BudgetBucket: "impl", CostUSD: &cost, CostSource: "reported",
	})
	coretest.Exec(t, s.workspace, `UPDATE run SET plan_version = 1`)
	spend := func() bucketSpend {
		var sp bucketSpend
		readForTest(t, s, func(tx *sql.Tx) error {
			var err error
			sp, err = loadBucketSpend(ctx, tx, 1, 2)
			return err
		})
		return sp
	}
	if sp := spend(); sp.Impl != 0 {
		t.Fatalf("before the correction: impl spend = %d, want 0", sp.Impl)
	}
	if _, err := correctPD1(t, s); err != nil {
		t.Fatal(err)
	}
	if sp := spend(); sp.Impl != cost {
		t.Errorf("after the correction: impl spend = %d, want %d carried over", sp.Impl, cost)
	}
}

// 作り直す回答（--replan）が使えるのは、進行中・検証中から立った保留だけ。それ以外から立った保留で対応待ちのときは、誤りの文面が
// --replan に触れたうえで使えないことを添え、保留へ通常どおり答える道と、閉じた後に直す道を案内する。進行中から立った保留には添えない。
func TestProvisionalCorrectReplan_AwaitingHumanGuidanceDependsOnTheHoldOrigin(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		from       Status
		wantUnsafe bool
	}{
		{StatusClassified, true}, {StatusUnclassified, true}, {StatusAwaitingPlanApproval, true},
		{StatusInProgress, false}, {StatusVerifying, false},
	} {
		t.Run(string(tc.from), func(t *testing.T) {
			t.Parallel()
			s := pdStore(t, 1)
			coretest.InsertHold(t, s.workspace, 1, "どうしますか", string(tc.from), "2026-10-22T00:00:00.000Z", nil)
			setChallengeStatusKeepHolds(t, s, 1, StatusAwaitingHuman)
			_, err := correctPD1(t, s)
			if !errors.Is(err, ErrInvalidTransition) {
				t.Fatalf("err = %v, want ErrInvalidTransition", err)
			}
			msg := err.Error()
			for _, want := range []string{"flywheel answer C-1 --answer <回答> --replan", "保留が閉じた後", "flywheel provisional correct PD-1"} {
				if !strings.Contains(msg, want) {
					t.Errorf("error %q lacks %q", msg, want)
				}
			}
			if got := strings.Contains(msg, "--replan は使えません"); got != tc.wantUnsafe {
				t.Errorf("mentions that --replan is unusable = %v, want %v (%q)", got, tc.wantUnsafe, msg)
			}
		})
	}
}
