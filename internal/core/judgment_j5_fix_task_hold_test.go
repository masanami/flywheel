package core

// このファイルは、区切り S3e（flywheel#1851）の「別のタスクの保留が開いている間も、コンフリクトの解消の確かめと『入れてよい』が進む」を、
// 実ストア・偽の契約のコマンド・偽の判断の呼び出し・偽の上流（チェック・比較）で固定する。
// 仕様（docs/features/core-redesign.md の受入基準）の「実例の形」は、統合先を使う課題にタスク X とタスク Y があり、Y にタスクを止める保留が
// 開いていて課題は対応待ち、X は検証中で J5 が中身 A（fixPassed）を検証済み、X の契約の実行がコンフリクトを直した中身 B（fixPending）で
// レビュー待ちを返し、B のチェックは 0 件、という形。

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

const siblingContent = "beef000" // addSecondVerifyingTask が足す Y の実行の中身

type heldSiblingFixture struct {
	*proceedFixture // taskA が X（実行は extA）、taskB が Y（実行は extB）
	headGit         *fixHeadGit
	// verifiedRuns は、足場づくりの時点の J5 の実行の数（X の中身 A のタスクの検証）。
	verifiedRuns int
}

// newHeldSiblingBase は、保留の無い課題で、X が中身 A を J5 に検証され、Y が足された所まで進めた足場。X の実行はまだ B を返していない。
func newHeldSiblingBase(t *testing.T) *heldSiblingFixture {
	t.Helper()
	rf := newIntakeFixture(t, igLandConnectorsJSON)
	rf.sql(t, `UPDATE challenge SET uses_integration = 1`)
	lf := &igLandFixture{reviewFlowFixture: rf, checks: newIgLandChecks(), compare: newFakeCompare()}
	lf.client.resumeOut = runningOf(extA)
	lf.read(t, reviewOf(extA, fixPassed))
	lf.setVerdict("met")
	lf.verifyAll(t)
	if got := lf.ref(t, "verified_ref"); got != fixPassed {
		t.Fatalf("precondition: verified_ref = %q, want %q", got, fixPassed)
	}
	lf.addSecondVerifyingTask(t, "")
	f := &heldSiblingFixture{proceedFixture: &proceedFixture{igLandFixture: lf}, headGit: &fixHeadGit{}}
	f.taskA = lf.count(t, `SELECT id FROM task WHERE key <> 'second'`)
	f.taskB = lf.count(t, `SELECT id FROM task WHERE key = 'second'`)
	f.verifiedRuns = len(lf.j5RunTaskIDs(t))
	setConflictFixHistory(lf.compare, integBranch)
	return f
}

// newHeldSiblingFixture は「実例の形」（Y に保留・X の実行が B のレビュー待ちを返し、状態の確認が済んだ所）。
func newHeldSiblingFixture(t *testing.T) *heldSiblingFixture {
	t.Helper()
	f := newHeldSiblingBase(t)
	f.holdTask(t, f.taskB)
	f.pollExample(t)
	f.wantPendingAndNoLand(t)
	return f
}

// newPendingWithoutHoldFixture は「実例の形」から Y の保留を除いた形（課題は進行中）。
func newPendingWithoutHoldFixture(t *testing.T) *heldSiblingFixture {
	t.Helper()
	f := newHeldSiblingBase(t)
	f.pollExample(t)
	f.wantPendingAndNoLand(t)
	if got := f.status(t, f.cid); got != StatusInProgress {
		t.Fatalf("precondition: status = %s, want in_progress", got)
	}
	return f
}

// pollExample は状態の確認を 1 回行う（X は中身 B のレビュー待ち）。
func (f *heldSiblingFixture) pollExample(t *testing.T) {
	t.Helper()
	f.pollBy(t, map[string]ContractLaunchOutput{extA: reviewOf(extA, fixPending), extB: reviewOf(extB, siblingContent)})
}

// verifyStage は完了の検証の段（id が非 nil なら、課題を指定した個別の操作）。
func (f *heldSiblingFixture) verifyStage(t *testing.T, id *string) {
	t.Helper()
	in := f.j5.input(f.cycle(t, 300), id)
	in.Compare, in.HeadGit, in.Connectors = f.compare, f.headGit, f.conn
	if _, err := f.s.VerifyAutoJ5(context.Background(), in); err != nil {
		t.Fatalf("VerifyAutoJ5: %v", err)
	}
}

func isFixCheck(in JudgmentLaunchInput) bool {
	return slices.ContainsFunc(in.Sections, func(s JudgmentDataSection) bool { return s.Label == labelFixModeSection })
}

// fixChecks はコンフリクトの解消の確かめとして判断点が呼ばれた回数。
func (f *heldSiblingFixture) fixChecks() int {
	n := 0
	for _, in := range f.j5.j5Inputs {
		if isFixCheck(in) {
			n++
		}
	}
	return n
}

// duringFixCheck は、コンフリクトの解消の確かめの判断点が走っている間に act を 1 回だけ行う。
func (f *heldSiblingFixture) duringFixCheck(act func()) {
	record := f.j5.j5.onInvoke
	done := false
	f.j5.j5.onInvoke = func(in JudgmentLaunchInput) {
		record(in)
		if isFixCheck(in) && !done {
			done = true
			act()
		}
	}
}

func (f *heldSiblingFixture) runCol(t *testing.T, col string) string {
	t.Helper()
	return f.text(t, `SELECT COALESCE(`+col+`, '') FROM contract_run WHERE external_run_id = '`+extA+`'`)
}

func (f *heldSiblingFixture) openHoldsOf(t *testing.T, task int64) int64 {
	t.Helper()
	return f.count(t, `SELECT COUNT(*) FROM hold WHERE task_id = `+strconvI(task)+` AND answer IS NULL AND closed_at IS NULL`)
}

func (f *heldSiblingFixture) passedLogs(t *testing.T) int64 {
	t.Helper()
	return f.count(t, `SELECT COUNT(*) FROM activity WHERE action = '`+string(ActivityActionConflictFixPassed)+`'`)
}

// resumesOfX は X の実行への commands.resume の呼び出し。
func (f *heldSiblingFixture) resumesOfX() [][]string {
	var out [][]string
	for _, c := range f.client.resumes {
		if c[2] == extA {
			out = append(out, c)
		}
	}
	return out
}

func resumeArg(cmd []string, flag string) string {
	if i := slices.Index(cmd, flag); i >= 0 && i+1 < len(cmd) {
		return cmd[i+1]
	}
	return ""
}

func (f *heldSiblingFixture) wantPendingAndNoLand(t *testing.T) {
	t.Helper()
	if v, p := f.runCol(t, "verified_ref"), f.runCol(t, "fix_pending_ref"); v != fixPassed || p != fixPending {
		t.Fatalf("verified_ref = %q, fix_pending_ref = %q, want %q and %q", v, p, fixPassed, fixPending)
	}
	if got := f.resumesOfX(); len(got) != 0 {
		t.Fatalf("resumes of X = %v, want none", got)
	}
}

func (f *heldSiblingFixture) wantOneFixCheckOfX(t *testing.T) {
	t.Helper()
	if n := f.fixChecks(); n != 1 {
		t.Fatalf("conflict-fix checks = %d, want 1", n)
	}
	ids := f.j5RunTaskIDs(t)[f.verifiedRuns:]
	if n := slices.IndexFunc(ids, func(v sql.NullInt64) bool { return v.Valid && v.Int64 == f.taskA }); n < 0 {
		t.Fatalf("J5 run task_ids = %v, want a run of task X (%d)", ids, f.taskA)
	}
}

func (f *heldSiblingFixture) wantOneLandOfB(t *testing.T) {
	t.Helper()
	got := f.resumesOfX()
	if len(got) != 1 {
		t.Fatalf("resumes of X = %v, want 1", got)
	}
	if c, ref := resumeArg(got[0], "--choice"), resumeArg(got[0], "--approved"); c != "land" || ref != fixPending {
		t.Fatalf("resume = %v, want {choice} land and {approved_ref} %s", got[0], fixPending)
	}
}

// 実例の形で、状態の確認の後の完了の検証の段は、X のコンフリクトの解消の確かめを 1 回呼ぶ。
func TestJ5FixTaskHold_CheckRunsWhileAnotherTaskIsHeld(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.verifyStage(t, nil)
	f.wantOneFixCheckOfX(t)
}

// 実例の形で「満たしたまま」なら、conflict_fix_passed（中身 B）が X に 1 件残り、検証した中身は B になる。
func TestJ5FixTaskHold_MetRecordsThePassAndMovesTheVerifiedRef(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.verifyStage(t, nil)
	if n := f.passedLogs(t); n != 1 {
		t.Fatalf("conflict_fix_passed = %d, want 1", n)
	}
	where := ` FROM activity WHERE action = '` + string(ActivityActionConflictFixPassed) + `'`
	if entity, id := f.text(t, `SELECT entity`+where), f.count(t, `SELECT entity_id`+where); entity != "task" || id != f.taskA {
		t.Errorf("logged on %s %d, want task X (%d)", entity, id, f.taskA)
	}
	if got := f.text(t, `SELECT json_extract(after, '$.ref')`+where); got != fixPending {
		t.Errorf("logged ref = %q, want %q", got, fixPending)
	}
	if got := f.runCol(t, "verified_ref"); got != fixPending {
		t.Errorf("verified_ref = %q, want %q", got, fixPending)
	}
}

// 実例の形で確かめを通した後の状態の確認は、B の「入れてよい」を 1 回返す。Y の保留は開いたままで、課題は対応待ちのまま。
func TestJ5FixTaskHold_LandIsReturnedAndTheOtherHoldStaysOpen(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.verifyStage(t, nil)
	f.pollExample(t)
	f.wantOneLandOfB(t)
	if n := f.openHoldsOf(t, f.taskB); n != 1 {
		t.Errorf("open holds of Y = %d, want 1", n)
	}
	if got := f.status(t, f.cid); got != StatusAwaitingHuman {
		t.Errorf("status = %s, want awaiting_human", got)
	}
}

// 実例の形で「問題あり」なら、X は進行中へ戻り、課題は対応待ちのまま、Y の保留は開いたまま。
func TestJ5FixTaskHold_NotMetSendsOnlyThatTaskBack(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.setVerdict("not_met")
	f.verifyStage(t, nil)
	if got := f.taskStatusOf(t, f.taskA); got != "in_progress" {
		t.Errorf("task X = %s, want in_progress", got)
	}
	if got := f.status(t, f.cid); got != StatusAwaitingHuman {
		t.Errorf("status = %s, want awaiting_human", got)
	}
	if n := f.openHoldsOf(t, f.taskB); n != 1 {
		t.Errorf("open holds of Y = %d, want 1", n)
	}
	if n := f.passedLogs(t); n != 0 {
		t.Errorf("conflict_fix_passed = %d, want 0", n)
	}
}

// 対応待ちの課題でも、「判断できない」の書き方は進行中のときと同じ（両方の中身を消し、タスクは検証中のまま、保留は増やさない）。
func TestJ5FixTaskHold_UncertainClearsTheRefsWithoutAddingAHold(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.setVerdict("uncertain")
	f.verifyStage(t, nil)
	if v, p := f.runCol(t, "verified_ref"), f.runCol(t, "fix_pending_ref"); v != "" || p != "" {
		t.Errorf("verified_ref = %q, fix_pending_ref = %q, want both cleared", v, p)
	}
	if got := f.taskStatusOf(t, f.taskA); got != "verifying" {
		t.Errorf("task X = %s, want verifying", got)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM hold WHERE answer IS NULL AND closed_at IS NULL`); n != 1 {
		t.Errorf("open holds = %d, want only Y's", n)
	}
}

// タスクを止める保留が複数のタスクに開いていても、保留の無いタスクの確かめは行う。
func TestJ5FixTaskHold_CheckRunsWhileSeveralOtherTasksAreHeld(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.sql(t, `INSERT INTO task (challenge_id, plan_version, key, title, body, done_criteria, repo, operation, status, created_at, updated_at)
		SELECT challenge_id, plan_version, 'third', title, body, done_criteria, repo, operation, 'in_progress', created_at, updated_at FROM task WHERE key = 'second'`)
	f.holdTask(t, f.count(t, `SELECT id FROM task WHERE key = 'third'`))
	f.verifyStage(t, nil)
	f.wantOneFixCheckOfX(t)
}

// s3eCycleClient は、X の実行が中身 B のレビュー待ちを返し、「入れてよい」を受け取った後は統合先へ入って成功する委譲先。
type s3eCycleClient struct {
	byRunClient
	landed *bool
}

func (c s3eCycleClient) Status(ctx context.Context, in ContractLaunchInput) (ContractLaunchOutput, error) {
	if *c.landed && len(in.Command) > 2 && in.Command[2] == extA {
		return contractOut(ContractStateSucceeded, nil, func(st *ContractStatus) { st.RunID = extA; st.Artifacts = landedArts }), nil
	}
	return c.byRunClient.Status(ctx, in)
}

func (c s3eCycleClient) Resume(ctx context.Context, in ContractLaunchInput) (ContractLaunchOutput, error) {
	if len(in.Command) > 2 && in.Command[2] == extA && resumeArg(in.Command, "--choice") == "land" {
		*c.landed = true
	}
	return c.byRunClient.Resume(ctx, in)
}

// 実例の形で、ほかに作業中の実行が無いサイクルは、終わる前に、同じサイクルの中で X の確かめを呼び、B の「入れてよい」を返す。
func TestRunCycle_HeldSiblingTask_ChecksAndLandsInTheSameCycle(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingBase(t)
	f.holdTask(t, f.taskB)
	f.agent.CyclePollIntervalSec = roundsPollSec
	f.checks.prs["o/r#7"] = UpstreamPullRequestChecks{URL: landPRURL, State: "merged", Base: integBranch, HeadSHA: fixPending}
	f.setPR(7, landPRURL, "merged", integBranch)
	rf := &roundsFixture{reviewFlowFixture: f.reviewFlowFixture, wg: &fakeWorkspaceGit{}, verdicts: []string{"met"}}
	rf.onWait = func(ctx context.Context, n int) error {
		if n > 20 { // 取りこぼしても無限に回らない
			return context.Canceled
		}
		return ctx.Err()
	}
	judge := rf.invoker(t)
	handle := judge.handle
	var fixCalls []cycleCall
	judge.handle = func(c cycleCall) JudgmentLaunchOutput {
		if c.Judgment == JudgmentJ5 {
			fixCalls = append(fixCalls, c)
		}
		return handle(c)
	}
	landed := false
	client := s3eCycleClient{landed: &landed, byRunClient: byRunClient{fakeContractClient: f.client, outs: map[string]ContractLaunchOutput{
		extA: reviewOf(extA, fixPending), extB: reviewOf(extB, siblingContent),
	}}}

	res := rf.runCycle(t, CycleRunInput{
		Trigger: "manual", AgentDecl: f.agent, ConnDecl: f.conn, Invoker: judge, Upstream: f.upstream, Delegate: f.deleg, Git: f.git,
		Reconcile: f.branches, Checks: f.checks, Diffs: &fakeDiffs{}, HeadGit: f.headGit, Contract: client, Compare: f.compare,
		WorkspaceGit: rf.wg, Wait: rf.wait,
	})

	if len(fixCalls) != 1 { // Y は保留中・X の中身 A は検証済みなので、J5 は X の確かめの 1 回だけ
		t.Fatalf("J5 calls in the cycle = %d, want 1 (end_reason %q)", len(fixCalls), res.Cycle.EndReason)
	}
	ids := f.j5RunTaskIDs(t)
	if last := ids[len(ids)-1]; !last.Valid || last.Int64 != f.taskA {
		t.Errorf("J5 run task_id = %v, want task X (%d)", last, f.taskA)
	}
	if n := f.passedLogs(t); n != 1 {
		t.Errorf("conflict_fix_passed = %d, want 1", n)
	}
	f.wantOneLandOfB(t)
	if got := f.taskStatusOf(t, f.taskA); got != "done" {
		t.Errorf("task X = %s, want done", got)
	}
	if n := f.openHoldsOf(t, f.taskB); n != 1 {
		t.Errorf("open holds of Y = %d, want 1", n)
	}
}

// Y の保留を除いた形（課題は進行中）でも、これまでと同じに、確かめを 1 回呼び、通れば B の「入れてよい」を返す。
func TestJ5FixTaskHold_InProgressChallengeStillChecksAndLands(t *testing.T) {
	t.Parallel()
	f := newPendingWithoutHoldFixture(t)
	f.verifyStage(t, nil)
	f.wantOneFixCheckOfX(t)
	f.pollExample(t)
	f.wantOneLandOfB(t)
}

// 実例の形で、課題を指定した完了の検証の個別の操作でも、X の確かめが行われる。
func TestJ5FixTaskHold_ChallengeIDOperationRunsTheCheck(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	id := f.cid
	f.verifyStage(t, &id)
	f.wantOneFixCheckOfX(t)
	if got := f.runCol(t, "verified_ref"); got != fixPending {
		t.Errorf("verified_ref = %q, want %q", got, fixPending)
	}
}

// 課題を止める保留が開いている間は、確かめを呼ばず、「入れてよい」も返さない。
func TestJ5FixTaskHold_ChallengeHoldStopsTheCheckAndTheLand(t *testing.T) {
	t.Parallel()
	f := newPendingWithoutHoldFixture(t)
	f.holdChallenge(t)
	f.verifyStage(t, nil)
	f.pollExample(t)
	if n := f.fixChecks(); n != 0 {
		t.Fatalf("conflict-fix checks = %d, want 0", n)
	}
	f.wantPendingAndNoLand(t)
}

// X 自身を止める保留が開いている間は、X の確かめを呼ばず、「入れてよい」も返さない。
func TestJ5FixTaskHold_OwnTaskHoldStopsTheCheckAndTheLand(t *testing.T) {
	t.Parallel()
	f := newPendingWithoutHoldFixture(t)
	f.holdTask(t, f.taskA)
	f.verifyStage(t, nil)
	f.pollExample(t)
	if n := f.fixChecks(); n != 0 {
		t.Fatalf("conflict-fix checks = %d, want 0", n)
	}
	f.wantPendingAndNoLand(t)
}

// wantNoFixResult は、確かめは呼ばれたが、結果が何も書かれていないこと。
func (f *heldSiblingFixture) wantNoFixResult(t *testing.T) {
	t.Helper()
	if n := f.fixChecks(); n != 1 {
		t.Fatalf("conflict-fix checks = %d, want 1", n)
	}
	if n := f.passedLogs(t); n != 0 {
		t.Errorf("conflict_fix_passed = %d, want 0", n)
	}
	f.wantPendingAndNoLand(t)
}

// 確かめの判断点が走っている間に X を止める保留が立ったら結果を書かず、その保留が閉じた後の回りで改めて確かめる。
func TestJ5FixTaskHold_OwnTaskHoldRaisedDuringTheCheckDiscardsTheResultUntilItCloses(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.duringFixCheck(func() { f.holdTask(t, f.taskA) })
	f.verifyStage(t, nil)
	f.wantNoFixResult(t)

	f.verifyStage(t, nil) // 保留が開いている間は、呼び直さない
	if n := f.fixChecks(); n != 1 {
		t.Fatalf("conflict-fix checks while X is held = %d, want 1", n)
	}
	fixedStoreActor(f.s, "alice")
	hid := formatHoldID(f.count(t, `SELECT id FROM hold WHERE task_id = `+strconvI(f.taskA)+` AND answer IS NULL AND closed_at IS NULL`))
	p, err := f.s.PrepareAnswerHold(context.Background(), f.cid, hid, "because", "", false)
	if err != nil {
		t.Fatalf("PrepareAnswerHold: %v", err)
	}
	if _, _, err := f.s.ExecuteAnswer(context.Background(), AnswerRequest{
		ChallengeID: f.cid, ExpectedVersion: p.Version, Answer: "because",
		HoldID: p.HoldID, HoldQuestion: p.Question, HoldOptions: p.Options, HoldOptionRequired: p.OptionRequired,
	}, verifiedAttestationForTest(t, f.cid)); err != nil {
		t.Fatalf("ExecuteAnswer: %v", err)
	}
	f.verifyStage(t, nil)
	if n := f.fixChecks(); n != 2 {
		t.Fatalf("conflict-fix checks after the hold closed = %d, want 2", n)
	}
	if got := f.runCol(t, "verified_ref"); got != fixPending {
		t.Errorf("verified_ref = %q, want %q", got, fixPending)
	}
}

// 確かめの判断点が走っている間に課題を止める保留が立ったら、結果を書かない。課題を止める保留はタスクを止める保留に重ねられないので、
// Y の保留に回答して進行中へ戻してから、本物の経路で課題を保留にする。
func TestJ5FixTaskHold_ChallengeHoldRaisedDuringTheCheckDiscardsTheResult(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.duringFixCheck(func() {
		f.answerByTheRealPath(t)
		f.holdByTheRealPath(t)
	})
	f.verifyStage(t, nil)
	f.wantNoFixResult(t)
}

// 完了の課題の、反映先宛ての確かめの対象は、これまでと同じに選ばれる（承認済みの反映の操作に対応する実行。タスクには結び付かない）。
func TestJ5FixTaskHold_ReflectTargetSelectionIsUnchanged(t *testing.T) {
	t.Parallel()
	f := newFixReflectFixture(t)
	got := f.fixTargets(t)
	if len(got) != 1 || got[0].Dest != j5FixDestReflect || got[0].OperationID == nil || got[0].TaskID != nil {
		t.Fatalf("fix targets = %+v, want one reflect target", got)
	}
}

// 確かめを通した後でも、B のチェックに失敗があれば、Y の保留とは別に X の保留（checks_failed）が立ち、「入れてよい」は返らない。
func TestJ5FixTaskHold_FailedChecksAfterThePassHoldTheTask(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.verifyStage(t, nil)
	f.checks.commits[fixPending] = []UpstreamCheck{checkFailed}
	f.pollExample(t)
	if n := f.openHoldsOf(t, f.taskA); n != 1 {
		t.Fatalf("open holds of X = %d, want 1", n)
	}
	if got := f.lastHoldReason(t); got != string(holdReasonChecksFailed) {
		t.Errorf("hold reason = %q, want checks_failed", got)
	}
	if n := f.openHoldsOf(t, f.taskB); n != 1 {
		t.Errorf("open holds of Y = %d, want 1", n)
	}
	if got := f.resumesOfX(); len(got) != 0 {
		t.Errorf("resumes of X = %v, want none", got)
	}
}

// 確かめを通した後でも、B のチェックが終わっていなければ、「入れてよい」を返さず、保留も立てない。
func TestJ5FixTaskHold_UnfinishedChecksAfterThePassWait(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingFixture(t)
	f.verifyStage(t, nil)
	// 前提: 確かめを通している（通していなければ、チェックに関係なく「入れてよい」は返らない）。
	if v, n := f.runCol(t, "verified_ref"), f.passedLogs(t); v != fixPending || n != 1 {
		t.Fatalf("precondition: verified_ref = %q, conflict_fix_passed = %d, want %q and 1", v, n, fixPending)
	}
	f.checks.commits[fixPending] = []UpstreamCheck{checkDone, checkRunning}
	f.pollExample(t)
	if got := f.resumesOfX(); len(got) != 0 {
		t.Errorf("resumes of X = %v, want none", got)
	}
	if n := f.openHoldsOf(t, f.taskA); n != 0 {
		t.Errorf("open holds of X = %d, want 0", n)
	}
}

// 取り込みだけで動いた中身のチェックが 0 件で、取り込みの前の中身にチェックがあれば、別のタスクの保留が開いていても、これまでと同じに待つ。
func TestJ5FixTaskHold_MergeInOnlyWithNoChecksStillWaits(t *testing.T) {
	t.Parallel()
	f := newHeldSiblingBase(t)
	f.holdTask(t, f.taskB)
	f.checks.commits[fixPassed] = igPassingChecks
	merge := commit(newContent, "Merge branch 'feat/integration-1'", fixPassed, "m1")
	f.compare.set(fixPassed, newContent, ahead(commit("m1", "main change", "m0"), merge))
	f.compare.set(integBranch, newContent, ahead(commit("p0", "feat", "m0"), commit(fixPassed, "fix", "p0"), merge))
	f.compare.set("m1", newContent, ahead(commit(fixPassed, "fix", "p0")))
	f.pollBy(t, map[string]ContractLaunchOutput{extA: reviewOf(extA, newContent), extB: reviewOf(extB, siblingContent)})
	if got := f.runCol(t, "verified_ref"); got != newContent {
		t.Fatalf("precondition: verified_ref = %q, want the merged-in content", got)
	}
	if got := f.resumesOfX(); len(got) != 0 {
		t.Errorf("resumes of X = %v, want none", got)
	}
	if n := f.openHoldsOf(t, f.taskA); n != 0 {
		t.Errorf("open holds of X = %d, want 0", n)
	}
}

// 反映の操作の実行（main へ入れる道）は、取り込みだけで動いた中身のチェックが 0 件なら、これまでと同じに waiting_checks。
func TestJ5FixTaskHold_ReleaseMergeInOnlyWithNoChecksIsStillWaitingChecks(t *testing.T) {
	t.Parallel()
	f := newLandFixture(t)
	item := f.movedWithChecks(t, &commitChecksFake{fakeRelease: f.fake, checks: []UpstreamCheck{checkDone}}, nil)
	if item.Result != ExecutionResultWaitingChecks || len(f.client.resumes) != 1 {
		t.Fatalf("item = %+v resumes %v, want waiting_checks without a new resume", item, f.client.resumes)
	}
}

// S3e はストアの版を上げない。後の区切りでマイグレーションを足すときは、この試験を消す。
func TestJ5FixTaskHold_StoreSchemaVersionIsUnchanged(t *testing.T) {
	t.Parallel()
	const schemaVersionAtS3e = 67
	s := newHeldSiblingFixture(t).s
	if got := schemaVersionForTest(t, s); got != schemaVersionAtS3e {
		t.Fatalf("schema version = %d, want %d", got, schemaVersionAtS3e)
	}
}
