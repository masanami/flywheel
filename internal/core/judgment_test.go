package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// fakeJudgmentInvoker is the core-level "偽の判断のIF" (§invoker の共通の規則
// 「判断点の起動は…core の判断のIFを呼ぶテスト用の経路で検証する」). It never
// touches a store or spawns a real process.
type fakeJudgmentInvoker struct {
	availableErr error
	result       JudgmentLaunchOutput
	invokeErr    error
	// block, if non-nil, is read from before InvokeJudgment returns (used to
	// hold the call open while a test inspects concurrent behaviour).
	block chan struct{}
	// invoked is closed once InvokeJudgment starts (signals step① committed).
	invoked  chan struct{}
	onInvoke func(in JudgmentLaunchInput)
}

func (f *fakeJudgmentInvoker) Available(_ context.Context) error { return f.availableErr }

func (f *fakeJudgmentInvoker) InvokeJudgment(_ context.Context, in JudgmentLaunchInput) (JudgmentLaunchOutput, error) {
	if f.onInvoke != nil {
		f.onInvoke(in)
	}
	if f.invoked != nil {
		close(f.invoked)
	}
	if f.block != nil {
		<-f.block
	}
	return f.result, f.invokeErr
}

func createChallengeForJudgmentTest(t *testing.T, s *Store) string {
	t.Helper()
	ch, err := s.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "judgment test"})
	if err != nil {
		t.Fatalf("CreateChallenge: %v", err)
	}
	return ch.ID
}

func float64Ptr(f float64) *float64 { return &f }

// --- Available()（invoker_unavailable相当）は何も記録・変更しない ---

func TestRunJudgment_AvailableError_ChangesNothing(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	id := createChallengeForJudgmentTest(t, s)

	before, err := s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatalf("GetChallenge before: %v", err)
	}

	wantErr := errors.New("claude not found")
	inv := &fakeJudgmentInvoker{availableErr: wantErr}
	_, err = s.RunJudgment(context.Background(), RunJudgmentInput{
		ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 1, Stdin: []byte("x"), Invoker: inv,
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("RunJudgment error = %v, want to wrap %v", err, wantErr)
	}

	after, err := s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatalf("GetChallenge after: %v", err)
	}
	if after.Version != before.Version {
		t.Errorf("challenge version changed: before=%d after=%d", before.Version, after.Version)
	}

	runs, err := s.ListRuns(context.Background(), RunListOptions{ChallengeID: &id})
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 0 {
		t.Errorf("ListRuns = %d runs, want 0 (Available() error must record nothing)", len(runs))
	}
}

// --- ①: run は起動より前にsession_idとともに記録される ---

func TestRunJudgment_RecordsRunBeforeInvoking(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	id := createChallengeForJudgmentTest(t, s)

	invoked := make(chan struct{})
	block := make(chan struct{})
	inv := &fakeJudgmentInvoker{
		invoked: invoked, block: block,
		result: JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(`{"ok":true}`)},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.RunJudgment(context.Background(), RunJudgmentInput{
			ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 1, Stdin: []byte("x"), Invoker: inv,
		})
	}()

	<-invoked // InvokeJudgment が呼ばれた時点＝①のトランザクションはコミット済み

	runs, err := s.ListRuns(context.Background(), RunListOptions{ChallengeID: &id, OpenOnly: true})
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("ListRuns(--open) = %d runs while invoking, want 1", len(runs))
	}
	if runs[0].SessionID == "" {
		t.Error("recorded run has no session_id")
	}
	if runs[0].Result != "" {
		t.Errorf("recorded run has a result before ending: %q", runs[0].Result)
	}

	close(block)
	<-done
}

// --- ②: 子を待つ間は書き込みロックを持たない ---

func TestRunJudgment_DoesNotHoldWriteLockWhileWaiting(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	id := createChallengeForJudgmentTest(t, s)

	invoked := make(chan struct{})
	block := make(chan struct{})
	inv := &fakeJudgmentInvoker{
		invoked: invoked, block: block,
		result: JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(`{}`)},
	}

	done := make(chan error, 1)
	go func() {
		_, err := s.RunJudgment(context.Background(), RunJudgmentInput{
			ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 1, Stdin: []byte("x"), Invoker: inv,
		})
		done <- err
	}()
	<-invoked

	s2, err := OpenWorkspace(s.Workspace())
	if err != nil {
		t.Fatalf("OpenWorkspace (second handle): %v", err)
	}
	defer func() { _ = s2.Close() }()

	writeDone := make(chan error, 1)
	go func() {
		_, err := s2.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "concurrent"})
		writeDone <- err
	}()

	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatalf("concurrent CreateChallenge failed: %v", err)
		}
	case <-time.After(30 * time.Second): // 止まり続けないための上限（ロックを握っていれば、書き込みは busy で失敗する）
		t.Fatal("concurrent write did not complete; RunJudgment may be holding the write lock while waiting for the invoker")
	}

	close(block)
	if err := <-done; err != nil {
		t.Fatalf("RunJudgment: %v", err)
	}
}

// --- heartbeat の更新 ---

func TestRunJudgment_UpdatesHeartbeatWhileWaiting(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	s.heartbeatInterval = 30 * time.Millisecond
	id := createChallengeForJudgmentTest(t, s)

	invoked := make(chan struct{})
	block := make(chan struct{})
	var runDir string
	inv := &fakeJudgmentInvoker{
		invoked: invoked, block: block,
		onInvoke: func(in JudgmentLaunchInput) { runDir = in.RunDir },
		result:   JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(`{}`)},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.RunJudgment(context.Background(), RunJudgmentInput{
			ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 1, Stdin: []byte("x"), Invoker: inv,
		})
	}()
	<-invoked

	runID, ok := parseRunID(filepath.Base(runDir))
	if !ok {
		t.Fatalf("could not parse run id from RunDir %q", runDir)
	}

	row, err := loadRunForTest(t, s, runID)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	// heartbeat が 2 回進むまで待つ（1 回だけで止まる更新を通さない。上限は止まり続けないためだけ）。
	for i := 1; i <= 2; i++ {
		prev := row.HeartbeatAt
		for deadline := time.Now().Add(30 * time.Second); !row.HeartbeatAt.After(prev) && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
			if row, err = loadRunForTest(t, s, runID); err != nil {
				t.Fatalf("load run: %v", err)
			}
		}
		if !row.HeartbeatAt.After(prev) {
			t.Errorf("heartbeat did not advance (%d): stayed at %v", i, prev)
			break
		}
	}

	close(block)
	<-done
}

// --- ErrRunInProgress ---

func TestRunJudgment_SecondConcurrentCallIsRunInProgress(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	id := createChallengeForJudgmentTest(t, s)

	invoked := make(chan struct{})
	block := make(chan struct{})
	inv := &fakeJudgmentInvoker{
		invoked: invoked, block: block,
		result: JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(`{}`)},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.RunJudgment(context.Background(), RunJudgmentInput{
			ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 1, Stdin: []byte("x"), Invoker: inv,
		})
	}()
	<-invoked

	inv2 := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(`{}`)}}
	_, err := s.RunJudgment(context.Background(), RunJudgmentInput{
		ChallengeID: id, Judgment: JudgmentJ2, MaxBudgetUSD: 1, Stdin: []byte("x"), Invoker: inv2,
	})
	if !errors.Is(err, ErrRunInProgress) {
		t.Errorf("second concurrent RunJudgment error = %v, want ErrRunInProgress", err)
	}

	close(block)
	<-done
}

// --- 結果の記録・session_idの不一致 ---

func TestRunJudgment_RecordsSessionIDMismatch(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	id := createChallengeForJudgmentTest(t, s)

	inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{
		Result:            RunResultSucceeded,
		SessionIDReturned: "22222222-2222-2222-2222-222222222222",
		StructuredOutput:  []byte(`{"ok":true}`),
	}}
	res, err := s.RunJudgment(context.Background(), RunJudgmentInput{
		ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 1, Stdin: []byte("x"), Invoker: inv,
	})
	if err != nil {
		t.Fatalf("RunJudgment: %v", err)
	}
	if !res.SessionIDMismatch {
		t.Error("SessionIDMismatch = false, want true")
	}
	if res.SessionID != "22222222-2222-2222-2222-222222222222" {
		t.Errorf("SessionID = %q, want the returned value", res.SessionID)
	}

	runs, err := s.ListRuns(context.Background(), RunListOptions{ChallengeID: &id})
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].SessionID != "22222222-2222-2222-2222-222222222222" {
		t.Fatalf("stored run session_id = %+v, want the returned value recorded", runs)
	}
}

// --- 結果が succeeded 以外は課題の状態・版を変えない ---

func TestRunJudgment_NonSucceededDoesNotChangeChallengeVersion(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	id := createChallengeForJudgmentTest(t, s)
	before, err := s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatalf("GetChallenge before: %v", err)
	}

	inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultErrored, ErrorSummary: "boom"}}
	res, err := s.RunJudgment(context.Background(), RunJudgmentInput{
		ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 1, Stdin: []byte("x"), Invoker: inv,
	})
	if err != nil {
		t.Fatalf("RunJudgment: %v", err)
	}
	if res.Result != RunResultErrored {
		t.Fatalf("Result = %v, want errored", res.Result)
	}

	after, err := s.GetChallenge(context.Background(), id)
	if err != nil {
		t.Fatalf("GetChallenge after: %v", err)
	}
	if after.Version != before.Version || after.Status != before.Status {
		t.Errorf("challenge changed: before=%+v after=%+v", before.Challenge, after.Challenge)
	}
}

// --- 費用の記録（computeRunCost の直接検証と RunJudgment 経由の検証） ---

func TestComputeRunCost_NewSessionReported(t *testing.T) {
	t.Parallel()
	cost, source := computeRunCost(RunResultSucceeded, float64Ptr(0.5), false, nil, 100_000_000)
	if cost != 500_000 || source != CostSourceReported {
		t.Errorf("cost=%d source=%v, want 500000/reported", cost, source)
	}
}

func TestComputeRunCost_NoReportedCostIsUnknown(t *testing.T) {
	t.Parallel()
	cost, source := computeRunCost(RunResultSucceeded, nil, false, nil, 1_000_000)
	if cost != 1_000_000 || source != CostSourceUnknown {
		t.Errorf("cost=%d source=%v, want 1000000/unknown", cost, source)
	}
}

func TestComputeRunCost_TimedOutMalformedInterruptedAreUnknown(t *testing.T) {
	t.Parallel()
	for _, r := range []RunResult{RunResultTimedOut, RunResultMalformed, RunResultInterrupted} {
		cost, source := computeRunCost(r, float64Ptr(0.9), false, nil, 2_000_000)
		if cost != 2_000_000 || source != CostSourceUnknown {
			t.Errorf("result=%v: cost=%d source=%v, want 2000000/unknown", r, cost, source)
		}
	}
}

func TestComputeRunCost_LaunchFailedIsZero(t *testing.T) {
	t.Parallel()
	cost, source := computeRunCost(RunResultLaunchFailed, nil, false, nil, 5_000_000)
	if cost != 0 {
		t.Errorf("cost = %d, want 0", cost)
	}
	if source != "" {
		t.Errorf("source = %q, want empty (no cost source recorded)", source)
	}
}

// AC: 直前のrunが0.2→0.35を報告する場合に0.15になる（出所はdelta）。
func TestComputeRunCost_ResumeDeltaIsPreviousSubtractedFromCurrent(t *testing.T) {
	t.Parallel()
	prev := int64(200_000) // $0.20
	cost, source := computeRunCost(RunResultSucceeded, float64Ptr(0.35), true, &prev, 100_000_000)
	if cost != 150_000 || source != CostSourceDelta {
		t.Errorf("cost=%d source=%v, want 150000/delta", cost, source)
	}
}

func TestComputeRunCost_NegativeDeltaFallsBackToMaxBudgetUnknown(t *testing.T) {
	t.Parallel()
	prev := int64(500_000)
	cost, source := computeRunCost(RunResultSucceeded, float64Ptr(0.1), true, &prev, 3_000_000)
	if cost != 3_000_000 || source != CostSourceUnknown {
		t.Errorf("cost=%d source=%v, want 3000000/unknown", cost, source)
	}
}

// self-review 指摘（round1, code-reviewer CONFIRMED）: resume なのに直前の
// run の報告（total_cost_usd）が無いケースは、「新しいセッション」と同じ
// reported 扱いにしてはならない（§費用の記録「直前のrunの報告が無い…ときは
// …unknownにする」）。
func TestComputeRunCost_ResumeWithNoPreviousReportIsUnknown(t *testing.T) {
	t.Parallel()
	cost, source := computeRunCost(RunResultSucceeded, float64Ptr(0.3), true, nil, 5_000_000)
	if cost != 5_000_000 || source != CostSourceUnknown {
		t.Errorf("cost=%d source=%v, want 5000000/unknown (resume with no previous report must fail closed)", cost, source)
	}
}

// RunJudgment 経由で --resume（ResumeFromRunID）の費用の差分計算を検証する。
func TestRunJudgment_ResumeComputesDeltaCostFromPreviousRun(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	id := createChallengeForJudgmentTest(t, s)

	// self-review 指摘（round3, code-reviewer CONFIRMED）を固定する:
	// RunJudgment が JudgmentInvoker へ渡す JudgmentLaunchInput の
	// IsResume・SessionID を、onInvoke で捕まえて直接検証する（これまでは
	// core.RunJudgmentResultの値だけを見ており、invoker境界を越える直前の
	// 入力〈launchIn〉自体は一度も検証していなかった。IsResume:isResumeの
	// 配線が落ちても、この検証が無いと気付けなかった）。
	var gotIn1, gotIn2 JudgmentLaunchInput
	inv1 := &fakeJudgmentInvoker{
		onInvoke: func(in JudgmentLaunchInput) { gotIn1 = in },
		result:   JudgmentLaunchOutput{Result: RunResultSucceeded, ReportedTotalCostUSD: float64Ptr(0.2), StructuredOutput: []byte(`{}`)},
	}
	res1, err := s.RunJudgment(context.Background(), RunJudgmentInput{
		ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 5, Stdin: []byte("x"), Invoker: inv1,
	})
	if err != nil {
		t.Fatalf("RunJudgment (1): %v", err)
	}
	if res1.CostSource != CostSourceReported || res1.CostUSD != 0.2 {
		t.Fatalf("first run cost=%v source=%v, want 0.2/reported", res1.CostUSD, res1.CostSource)
	}
	if gotIn1.IsResume {
		t.Error("first run: JudgmentLaunchInput.IsResume = true, want false (new session)")
	}
	if gotIn1.SessionID != res1.SessionID {
		t.Errorf("first run: JudgmentLaunchInput.SessionID = %q, want the recorded session id %q", gotIn1.SessionID, res1.SessionID)
	}

	runID1 := res1.RunID
	// self-review 指摘（round1, code-reviewer/design-reviewer 双方が
	// CONFIRMED）を固定する: invoker が実際に使った session_id
	// （res1.SessionID。--resume で claude へ渡した値）をそのまま返り値の
	// session_id として返すとき、run に記録される session_id はその値と
	// 一致し、誤った session_id_mismatch を立てない。
	var gotIn2Set bool
	inv2 := &fakeJudgmentInvoker{
		onInvoke: func(in JudgmentLaunchInput) { gotIn2, gotIn2Set = in, true },
		result: JudgmentLaunchOutput{
			Result: RunResultSucceeded, ReportedTotalCostUSD: float64Ptr(0.35), StructuredOutput: []byte(`{}`),
			SessionIDReturned: res1.SessionID,
		},
	}
	res2, err := s.RunJudgment(context.Background(), RunJudgmentInput{
		ChallengeID: id, Judgment: JudgmentJ1, MaxBudgetUSD: 5, Stdin: []byte("x"), Invoker: inv2,
		ResumeFromRunID: &runID1,
	})
	if err != nil {
		t.Fatalf("RunJudgment (2, resume): %v", err)
	}
	if res2.CostSource != CostSourceDelta {
		t.Fatalf("resumed run cost source = %v, want delta", res2.CostSource)
	}
	if diff := res2.CostUSD - 0.15; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("resumed run cost = %v, want 0.15", res2.CostUSD)
	}
	if res2.SessionID != res1.SessionID {
		t.Errorf("resumed run session_id = %q, want the resumed session %q", res2.SessionID, res1.SessionID)
	}
	if res2.SessionIDMismatch {
		t.Error("resumed run reports a session_id mismatch even though the invoker echoed back the same resumed session id")
	}
	if !gotIn2Set {
		t.Fatal("invoker was never invoked for the resumed run")
	}
	if !gotIn2.IsResume {
		t.Error("resumed run: JudgmentLaunchInput.IsResume = false, want true")
	}
	if gotIn2.SessionID != res1.SessionID {
		t.Errorf("resumed run: JudgmentLaunchInput.SessionID = %q, want the resumed session id %q (not a freshly generated one)", gotIn2.SessionID, res1.SessionID)
	}
}

// self-review 指摘（round1, code-reviewer PLAUSIBLE）を固定する: --resume は
// 同じ課題の run だけを再開先にできる。別の課題の run を指定すると
// ErrValidation になり、何も記録しない。
func TestRunJudgment_ResumeFromAnotherChallengeIsRejected(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	id1 := createChallengeForJudgmentTest(t, s)
	id2 := createChallengeForJudgmentTest(t, s)

	inv1 := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{
		Result: RunResultSucceeded, ReportedTotalCostUSD: float64Ptr(0.2), StructuredOutput: []byte(`{}`),
	}}
	res1, err := s.RunJudgment(context.Background(), RunJudgmentInput{
		ChallengeID: id1, Judgment: JudgmentJ1, MaxBudgetUSD: 5, Stdin: []byte("x"), Invoker: inv1,
	})
	if err != nil {
		t.Fatalf("RunJudgment (challenge 1): %v", err)
	}

	inv2 := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded, StructuredOutput: []byte(`{}`)}}
	_, err = s.RunJudgment(context.Background(), RunJudgmentInput{
		ChallengeID: id2, Judgment: JudgmentJ1, MaxBudgetUSD: 5, Stdin: []byte("x"), Invoker: inv2,
		ResumeFromRunID: &res1.RunID,
	})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("resuming from another challenge's run: err = %v, want ErrValidation", err)
	}

	runs, err := s.ListRuns(context.Background(), RunListOptions{ChallengeID: &id2})
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 0 {
		t.Errorf("ListRuns(challenge 2) = %+v, want no run recorded (rejected before ①)", runs)
	}
}

// --- 中断した run の回収（ReapInterruptedRuns） ---

// deadPID starts and waits for a trivial child process, returning its (now
// free) pid — a value guaranteed not to be alive.
func deadPID(t *testing.T) int64 {
	t.Helper()
	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start throwaway process: %v", err)
	}
	pid := cmd.Process.Pid
	// 終了コードやシグナルでの終了（*exec.ExitError）は無視する。ここで要るのは「プロセスが終わって pid が空いた」
	// ことだけで、t.Parallel のテストが同時に子プロセスを起こす負荷の下では、sh が稀に SIGSEGV で終わることがある。
	var exitErr *exec.ExitError
	if err := cmd.Wait(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("wait throwaway process: %v", err)
	}
	return int64(pid)
}

func TestReapInterruptedRuns_StaleHeartbeatAndDeadProcessBecomesInterrupted(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	s.staleAfter = 100 * time.Millisecond
	id := createChallengeForJudgmentTest(t, s)
	cid, ok := parseChallengeID(id)
	if !ok {
		t.Fatal("parseChallengeID")
	}

	host, err := os.Hostname()
	if err != nil {
		t.Fatalf("os.Hostname: %v", err)
	}

	base := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return base }

	row, err := insertRunForTest(t, s, cid, insertRunInput{
		Kind: runKindJudgment, Judgment: judgmentJ1, ChallengeVersion: 1,
		SessionID: "11111111-1111-1111-1111-111111111111",
		PID:       deadPID(t), Host: host,
		HeartbeatAt: base, StartedAt: base, MaxBudgetUSD: 500_000, BudgetBucket: budgetBucketJudgment,
	})
	if err != nil {
		t.Fatalf("insertRunForTest: %v", err)
	}

	s.now = func() time.Time { return base.Add(200 * time.Millisecond) }
	if err := s.ReapInterruptedRuns(context.Background()); err != nil {
		t.Fatalf("ReapInterruptedRuns: %v", err)
	}

	runID, ok := parseRunID(row.ID)
	if !ok {
		t.Fatal("parseRunID")
	}
	got, err := loadRunForTest(t, s, runID)
	if err != nil {
		t.Fatalf("loadRunForTest: %v", err)
	}
	if got.Result != RunResultInterrupted {
		t.Errorf("Result = %v, want interrupted", got.Result)
	}
	if got.CostUSD == nil || *got.CostUSD != 500_000 {
		t.Errorf("CostUSD = %v, want 500000 (the max budget)", got.CostUSD)
	}
}

func TestReapInterruptedRuns_LiveProcessIsNotClosedEvenIfHeartbeatIsStale(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	s.staleAfter = 100 * time.Millisecond
	id := createChallengeForJudgmentTest(t, s)
	cid, ok := parseChallengeID(id)
	if !ok {
		t.Fatal("parseChallengeID")
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatalf("os.Hostname: %v", err)
	}

	base := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return base }
	row, err := insertRunForTest(t, s, cid, insertRunInput{
		Kind: runKindJudgment, Judgment: judgmentJ1, ChallengeVersion: 1,
		SessionID: "11111111-1111-1111-1111-111111111111",
		PID:       int64(os.Getpid()), Host: host,
		HeartbeatAt: base, StartedAt: base, MaxBudgetUSD: 500_000, BudgetBucket: budgetBucketJudgment,
	})
	if err != nil {
		t.Fatalf("insertRunForTest: %v", err)
	}

	s.now = func() time.Time { return base.Add(200 * time.Millisecond) }
	if err := s.ReapInterruptedRuns(context.Background()); err != nil {
		t.Fatalf("ReapInterruptedRuns: %v", err)
	}

	runID, ok := parseRunID(row.ID)
	if !ok {
		t.Fatal("parseRunID")
	}
	got, err := loadRunForTest(t, s, runID)
	if err != nil {
		t.Fatalf("loadRunForTest: %v", err)
	}
	if got.Result != "" {
		t.Errorf("Result = %v, want still open (\"\") because the process is alive", got.Result)
	}
}

func TestListRuns_ReapsInterruptedRunsFirst(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	s.staleAfter = 50 * time.Millisecond
	id := createChallengeForJudgmentTest(t, s)
	cid, _ := parseChallengeID(id)
	host, _ := os.Hostname()

	base := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return base }
	_, err := insertRunForTest(t, s, cid, insertRunInput{
		Kind: runKindJudgment, Judgment: judgmentJ1, ChallengeVersion: 1,
		SessionID: "11111111-1111-1111-1111-111111111111",
		PID:       deadPID(t), Host: host,
		HeartbeatAt: base, StartedAt: base, MaxBudgetUSD: 500_000, BudgetBucket: budgetBucketJudgment,
	})
	if err != nil {
		t.Fatalf("insertRunForTest: %v", err)
	}

	s.now = func() time.Time { return base.Add(500 * time.Millisecond) }
	runs, err := s.ListRuns(context.Background(), RunListOptions{ChallengeID: &id})
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].Result != RunResultInterrupted {
		t.Fatalf("ListRuns = %+v, want a single interrupted run", runs)
	}
}

// 既定の閾値（300 秒）の境界を固定する: s.staleAfter を差し替えず、heartbeat が
// 301 秒古い run は回収され、299 秒古い run は回収されない。
func TestReapInterruptedRuns_DefaultThresholdIs300Seconds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		age  time.Duration
		want RunResult
	}{
		{age: 301 * time.Second, want: RunResultInterrupted},
		{age: 299 * time.Second, want: ""},
	} {
		s := newStoreForTest(t)
		id := createChallengeForJudgmentTest(t, s)
		cid, _ := parseChallengeID(id)
		host, err := os.Hostname()
		if err != nil {
			t.Fatalf("os.Hostname: %v", err)
		}
		base := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
		s.now = func() time.Time { return base }
		row, err := insertRunForTest(t, s, cid, insertRunInput{
			Kind: runKindJudgment, Judgment: judgmentJ1, ChallengeVersion: 1,
			SessionID: "11111111-1111-1111-1111-111111111111",
			PID:       deadPID(t), Host: host,
			HeartbeatAt: base, StartedAt: base, MaxBudgetUSD: 500_000, BudgetBucket: budgetBucketJudgment,
		})
		if err != nil {
			t.Fatalf("insertRunForTest: %v", err)
		}
		s.now = func() time.Time { return base.Add(tc.age) }
		if err := s.ReapInterruptedRuns(context.Background()); err != nil {
			t.Fatalf("ReapInterruptedRuns: %v", err)
		}
		runID, _ := parseRunID(row.ID)
		got, err := loadRunForTest(t, s, runID)
		if err != nil {
			t.Fatalf("loadRunForTest: %v", err)
		}
		if got.Result != tc.want {
			t.Errorf("age %v: Result = %q, want %q", tc.age, got.Result, tc.want)
		}
	}
}

// --- J8: 課題を持たない判断 ---

func TestRunJudgment_J8HasNoChallengeAndKeepsCost(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{
		Result: RunResultSucceeded, StructuredOutput: []byte(`{"proposals":[]}`), ReportedTotalCostUSD: float64Ptr(1.25),
	}}
	res, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentJ8, MaxBudgetUSD: 5, Stdin: []byte("x"), Invoker: inv})
	if err != nil {
		t.Fatalf("RunJudgment(J8): %v", err)
	}
	if res.ChallengeID != "" || res.Result != RunResultSucceeded || res.CostUSD != 1.25 {
		t.Errorf("result = %+v", res)
	}
	runs, err := s.ListRuns(context.Background(), RunListOptions{})
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListRuns = %v, %v", runs, err)
	}
	if runs[0].Judgment != JudgmentJ8 || runs[0].ChallengeID != "" || runs[0].SessionID == "" {
		t.Errorf("run = %+v", runs[0])
	}
	// 費用は戻り値だけでなく run の表に書かれる（AC-332）。
	runID, _ := parseRunID(res.RunID)
	row, err := loadRunForTest(t, s, runID)
	if err != nil {
		t.Fatalf("loadRunForTest: %v", err)
	}
	if row.Kind != runKindJudgment || row.CostUSD == nil || *row.CostUSD != usdToMicros(1.25) {
		t.Errorf("run row = %+v", row)
	}
}

func TestRunJudgment_J8RunsMayOverlapBecauseNoChallenge(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	block := make(chan struct{})
	invoked := make(chan struct{})
	inv1 := &fakeJudgmentInvoker{block: block, invoked: invoked, result: JudgmentLaunchOutput{Result: RunResultSucceeded}}
	errc := make(chan error, 1)
	go func() {
		_, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentJ8, MaxBudgetUSD: 5, Stdin: []byte("x"), Invoker: inv1})
		errc <- err
	}()
	// 1 回目が invoker を呼ぶ前にエラーで返っても固まらないよう、エラーとタイムアウトも待つ。
	select {
	case <-invoked:
	case err := <-errc:
		t.Fatalf("first J8 returned before invoking: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("first J8 did not invoke")
	}
	inv2 := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded}}
	if _, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentJ8, MaxBudgetUSD: 5, Stdin: []byte("x"), Invoker: inv2}); err != nil {
		t.Errorf("second J8: %v", err)
	}
	close(block)
	select {
	case err := <-errc:
		if err != nil {
			t.Errorf("first J8: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("first J8 did not finish")
	}
}

func TestRunJudgment_J8RejectsChallengeAndResume(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	id := createChallengeForJudgmentTest(t, s)
	inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded}}
	if _, err := s.RunJudgment(context.Background(), RunJudgmentInput{ChallengeID: id, Judgment: JudgmentJ8, MaxBudgetUSD: 5, Invoker: inv}); !errors.Is(err, ErrValidation) {
		t.Errorf("J8 with challenge: err = %v, want ErrValidation", err)
	}
	first, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentJ8, MaxBudgetUSD: 5, Invoker: inv})
	if err != nil {
		t.Fatalf("first J8: %v", err)
	}
	if _, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentJ8, MaxBudgetUSD: 5, ResumeFromRunID: &first.RunID, Invoker: inv}); !errors.Is(err, ErrValidation) {
		t.Errorf("J8 with resume: err = %v, want ErrValidation", err)
	}
	pv := int64(1)
	if _, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentJ8, MaxBudgetUSD: 5, PlanVersion: &pv, Invoker: inv}); !errors.Is(err, ErrValidation) {
		t.Errorf("J8 with plan version: err = %v, want ErrValidation", err)
	}
}

func TestRunJudgment_J1RequiresChallengeStill(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded}}
	if _, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentJ1, MaxBudgetUSD: 1, Invoker: inv}); !errors.Is(err, ErrNotFound) {
		t.Errorf("J1 without challenge: err = %v, want ErrNotFound", err)
	}
}

func TestRunJudgment_J8FailureCreatesNoOccurrence(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	for _, res := range []RunResult{RunResultErrored, RunResultMalformed, RunResultTimedOut, RunResultInvalidOutput} {
		inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: res}}
		if _, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentJ8, MaxBudgetUSD: 5, Invoker: inv}); err != nil {
			t.Fatalf("RunJudgment(J8, %s): %v", res, err)
		}
	}
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM occurrence`).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("occurrence rows = %d, want 0", n)
	}
}

func TestReapInterruptedRuns_J8CreatesNoOccurrence(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	s.staleAfter = 100 * time.Millisecond
	host, _ := os.Hostname()
	base := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return base }
	row, err := insertRunForTest(t, s, 0, insertRunInput{
		Kind: runKindJudgment, Judgment: judgmentJ8, SessionID: "11111111-1111-1111-1111-111111111111",
		PID: deadPID(t), Host: host, HeartbeatAt: base, StartedAt: base, MaxBudgetUSD: 5_000_000, BudgetBucket: budgetBucketJudgment,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return base.Add(time.Second) }
	if err := s.ReapInterruptedRuns(context.Background()); err != nil {
		t.Fatalf("ReapInterruptedRuns: %v", err)
	}
	id, _ := parseRunID(row.ID)
	got, err := loadRunForTest(t, s, id)
	if err != nil || got.Result != RunResultInterrupted {
		t.Fatalf("run = %+v, err = %v", got, err)
	}
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM occurrence`).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("occurrence rows = %d, want 0", n)
	}
}

// J9 は過去の run を読むための値としてだけ残る。判断点を呼ぶ口は受け付けず、何も起動・記録しない。
func TestRunJudgment_RejectsJ9(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded}}
	if _, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentPoint("J9"), MaxBudgetUSD: 5, Stdin: []byte("x"), Invoker: inv}); !errors.Is(err, ErrValidation) {
		t.Fatalf("J9: err = %v, want ErrValidation", err)
	}
	runs, err := s.ListRunsWithoutReap(context.Background(), RunListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 0 {
		t.Errorf("runs = %d, want 0", len(runs))
	}
}

// core の見直しの区切り S1（docs/features/core-redesign.md）の受入基準のうち、core の口が新しい predict の run と J9 の呼び出しを受け付けないこと。
// サブテスト名の先頭が基準の番号（masanami/flywheel#732 の受入基準の並び順。ほかの仕様の同じ番号とは無関係）。
func TestRemovedPredictAndJ9_EntrancesRejectNewOnes(t *testing.T) {
	t.Parallel()
	t.Run("AC-37 run を記録する口は kind=predict の新しい run を受け付けない", func(t *testing.T) {
		t.Parallel()
		s := newStoreForTest(t)
		if _, err := insertRunForTest(t, s, 0, validPredictRunInput()); !errors.Is(err, ErrValidation) {
			t.Fatalf("insertRun(predict): error = %v, want ErrValidation", err)
		}
		runs, err := s.ListRunsWithoutReap(context.Background(), RunListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) != 0 {
			t.Errorf("runs = %d, want 0 (a rejected predict run must not be recorded)", len(runs))
		}
	})
	t.Run("AC-39 判断点を呼ぶ口は J9 の呼び出しを受け付けない", func(t *testing.T) {
		t.Parallel()
		s := newStoreForTest(t)
		inv := &fakeJudgmentInvoker{result: JudgmentLaunchOutput{Result: RunResultSucceeded}}
		_, err := s.RunJudgment(context.Background(), RunJudgmentInput{Judgment: JudgmentPoint("J9"), MaxBudgetUSD: 5, Stdin: []byte("x"), Invoker: inv})
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("RunJudgment(J9): error = %v, want ErrValidation", err)
		}
		runs, err := s.ListRunsWithoutReap(context.Background(), RunListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) != 0 {
			t.Errorf("runs = %d, want 0 (a rejected J9 call must not start a run)", len(runs))
		}
	})
}
