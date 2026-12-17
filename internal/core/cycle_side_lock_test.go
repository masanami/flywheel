package core

// このファイルは、側ごとのサイクルの排他（cycle_plan・cycle_exec）と、書き出し・手元のクローンの同期の順番を決める
// 排他（backup・base_sync）を、実ストアで検証する（docs/features/core-redesign.md §側ごとの排他と、側ごとの周の記録）。

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

func beginSideForTest(s *Store, side CycleSide) (*Cycle, error) {
	return s.BeginCycle(context.Background(), BeginCycleInput{Trigger: "manual", BudgetUSD: 10, Exclusive: true, Side: side})
}

// holdLockForTest は name の排他を、新しい周が持っている状態にする。dead なら、heartbeat が回収の時間より古く、
// 保持者のプロセスも生きていない。
func holdLockForTest(t *testing.T, s *Store, name string, dead bool) string {
	t.Helper()
	now := s.currentTime()
	cyc, err := insertCycleForTest(t, s, insertCycleInput{Trigger: "other", StartedAt: now, BudgetUSD: 1_000_000})
	if err != nil {
		t.Fatalf("insertCycleForTest: %v", err)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatalf("Hostname: %v", err)
	}
	pid, at := int64(os.Getpid()), now
	if dead {
		pid, at = deadPID(t), now.Add(-defaultLockStaleAfter-time.Minute)
	}
	if _, err := insertLockForTest(t, s, insertLockInput{
		Name: name, Holder: mustParseCycleIDForTest(t, cyc.ID), PID: pid, Host: host, AcquiredAt: at, HeartbeatAt: at,
	}); err != nil {
		t.Fatalf("insertLockForTest(%s): %v", name, err)
	}
	return cyc.ID
}

func lockHolderForTest(t *testing.T, s *Store, name string) string {
	t.Helper()
	l, err := loadLockForTest(t, s, name)
	if err != nil {
		t.Fatalf("loadLockForTest(%s): %v", name, err)
	}
	if l == nil {
		return ""
	}
	return l.Holder
}

func TestBeginCycle_Sides_RunSideBySide(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	plan, err := beginSideForTest(s, CycleSidePlan)
	if err != nil {
		t.Fatalf("BeginCycle(plan): %v", err)
	}
	exec, err := beginSideForTest(s, CycleSideExec)
	if err != nil {
		t.Fatalf("BeginCycle(exec) while plan runs: %v", err)
	}
	if plan.Side != CycleSidePlan || exec.Side != CycleSideExec {
		t.Errorf("sides = %q, %q", plan.Side, exec.Side)
	}
	if got := lockHolderForTest(t, s, "cycle_plan"); got != plan.ID {
		t.Errorf("cycle_plan holder = %q, want %q", got, plan.ID)
	}
	if got := lockHolderForTest(t, s, "cycle_exec"); got != exec.ID {
		t.Errorf("cycle_exec holder = %q, want %q", got, exec.ID)
	}
	before := countCyclesForTest(t, s)
	for _, side := range []CycleSide{CycleSidePlan, CycleSideExec} {
		if _, err := beginSideForTest(s, side); !errors.Is(err, ErrLocked) {
			t.Errorf("2nd BeginCycle(%s) err = %v, want ErrLocked", side, err)
		}
	}
	if after := countCyclesForTest(t, s); after != before {
		t.Errorf("cycle rows %d -> %d on ErrLocked", before, after)
	}
}

// 片方の側の周の heartbeat と終了は、自分の排他だけに触れる。
func TestSideLock_HeartbeatAndEndTouchOnlyTheOwnSide(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStoreForTest(t)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return base }
	plan, err := beginSideForTest(s, CycleSidePlan)
	if err != nil {
		t.Fatal(err)
	}
	exec, err := beginSideForTest(s, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return base.Add(time.Minute) }
	if err := s.HeartbeatCycleLock(ctx, plan.ID); err != nil {
		t.Fatalf("HeartbeatCycleLock(plan): %v", err)
	}
	p, _ := loadLockForTest(t, s, "cycle_plan")
	e, _ := loadLockForTest(t, s, "cycle_exec")
	if !p.HeartbeatAt.Equal(base.Add(time.Minute)) || !e.HeartbeatAt.Equal(base) {
		t.Errorf("heartbeats = plan %v, exec %v", p.HeartbeatAt, e.HeartbeatAt)
	}
	if _, err := s.EndCycle(ctx, plan.ID, CycleResultCompleted); err != nil {
		t.Fatal(err)
	}
	if got := lockHolderForTest(t, s, "cycle_plan"); got != "" {
		t.Errorf("cycle_plan still held by %q", got)
	}
	if got := lockHolderForTest(t, s, "cycle_exec"); got != exec.ID {
		t.Errorf("cycle_exec holder = %q, want %q", got, exec.ID)
	}
	if err := s.HeartbeatCycleLock(ctx, plan.ID); !errors.Is(err, ErrLockLost) {
		t.Errorf("HeartbeatCycleLock(ended) = %v, want ErrLockLost", err)
	}
}

func TestBeginCycle_Sides_LiveLegacyLockRefusesBothSides(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	holdLockForTest(t, s, cycleLockName, false)
	for _, side := range []CycleSide{CycleSidePlan, CycleSideExec} {
		if _, err := beginSideForTest(s, side); !errors.Is(err, ErrLocked) {
			t.Errorf("BeginCycle(%s) err = %v, want ErrLocked", side, err)
		}
	}
}

func TestBeginCycle_Sides_StaleLegacyLockIsReclaimed(t *testing.T) {
	t.Parallel()
	for _, side := range []CycleSide{CycleSidePlan, CycleSideExec} {
		t.Run(string(side), func(t *testing.T) {
			s := newStoreForTest(t)
			old := holdLockForTest(t, s, cycleLockName, true)
			if _, err := beginSideForTest(s, side); err != nil {
				t.Fatalf("BeginCycle(%s): %v", side, err)
			}
			if got := lockHolderForTest(t, s, cycleLockName); got != "" {
				t.Errorf("legacy lock still held by %q", got)
			}
			c, err := loadCycleForTest(t, s, mustParseCycleIDForTest(t, old))
			if err != nil || c.EndedAt == nil || c.Result != cycleResultInterrupted {
				t.Errorf("old cycle = %+v (err %v), want interrupted", c, err)
			}
		})
	}
}

// 分けていないサイクル（flywheel cycle。側の指定なし）は、段を両側の分まで通すので、どちらの側が走っていても始めない。
func TestBeginCycle_WithoutSide_IsRefusedWhileEitherSideRuns(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"cycle_plan", "cycle_exec"} {
		t.Run(name, func(t *testing.T) {
			s := newStoreForTest(t)
			holdLockForTest(t, s, name, false)
			if _, err := beginSideForTest(s, CycleSideNone); !errors.Is(err, ErrLocked) {
				t.Errorf("BeginCycle() err = %v, want ErrLocked", err)
			}
		})
	}
}

func TestBeginCycle_RejectsUnknownSide(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	for _, in := range []BeginCycleInput{
		{Trigger: "x", BudgetUSD: 1, Exclusive: true, Side: "both"},
		{Trigger: "x", BudgetUSD: 1, Side: "both"},
	} {
		if _, err := s.BeginCycle(context.Background(), in); !errors.Is(err, ErrValidation) {
			t.Errorf("BeginCycle(%+v) err = %v, want ErrValidation", in, err)
		}
	}
}

// サイクルの状態・止める指示は、側の排他を持つ周も走っているサイクルとして扱う（flywheel run が cycle_exec を持つ）。
func TestCycleStatusAndStop_SeeTheSideLocks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fixedActor(t, "alice")
	s := newStoreForTest(t)
	plan, err := beginSideForTest(s, CycleSidePlan)
	if err != nil {
		t.Fatal(err)
	}
	exec, err := beginSideForTest(s, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.ReadCycleStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != CycleStateRunning || !st.LockHeld || st.Running == nil {
		t.Fatalf("status = %+v, want running", st)
	}
	res, err := s.RequestCycleStop(ctx, CycleSideNone)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Requested || res.CycleID != exec.ID {
		t.Errorf("stop = %+v, want requested on the exec cycle %s", res, exec.ID)
	}
	for _, id := range []string{plan.ID, exec.ID} {
		if stop, err := s.cycleStopRequested(ctx, id); err != nil || !stop {
			t.Errorf("cycleStopRequested(%s) = %v, %v, want true", id, stop, err)
		}
	}
}

func TestCheckCycleStart_PerSide(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, s *Store, side CycleSide) CycleStartReason {
		t.Helper()
		agent := &AgentDeclaration{AutoCycle: true}
		got, err := s.CheckCycleStart(context.Background(), agent, side)
		if err != nil {
			t.Fatalf("CheckCycleStart(%s): %v", side, err)
		}
		return got
	}
	t.Run("古い名前の排他は両側を走っている扱いにする", func(t *testing.T) {
		s := newStoreForTest(t)
		holdLockForTest(t, s, cycleLockName, false)
		for _, side := range []CycleSide{CycleSidePlan, CycleSideExec, CycleSideNone} {
			if got := check(t, s, side); got != CycleStartAlreadyRunning {
				t.Errorf("side %q = %q, want already_running", side, got)
			}
		}
	})
	t.Run("計画の側の排他は実行の側を止めない", func(t *testing.T) {
		s := newStoreForTest(t)
		holdLockForTest(t, s, "cycle_plan", false)
		if got := check(t, s, CycleSidePlan); got != CycleStartAlreadyRunning {
			t.Errorf("plan = %q, want already_running", got)
		}
		if got := check(t, s, CycleSideExec); got == CycleStartAlreadyRunning {
			t.Errorf("exec = %q, want not already_running", got)
		}
		if got := check(t, s, CycleSideNone); got != CycleStartAlreadyRunning {
			t.Errorf("unsplit = %q, want already_running", got)
		}
	})
	t.Run("回収の時間を過ぎた排他は走っていない扱い", func(t *testing.T) {
		s := newStoreForTest(t)
		holdLockForTest(t, s, "cycle_exec", true)
		if got := check(t, s, CycleSideExec); got == CycleStartAlreadyRunning {
			t.Errorf("exec = %q, want not already_running", got)
		}
	})
}

// lockRecordingSync は同期の呼び出しの時点の base_sync の排他の持ち主を控える。
type lockRecordingSync struct {
	t       *testing.T
	s       *Store
	fetches int
	holder  string
	pid     int64
}

func (r *lockRecordingSync) FetchOrigin(context.Context, string) error {
	r.fetches++
	if l, err := loadLockForTest(r.t, r.s, "base_sync"); err == nil && l != nil {
		r.holder, r.pid = l.Holder, l.PID
	}
	return nil
}
func (r *lockRecordingSync) CountBehind(context.Context, string, string) (int, error) { return 0, nil }
func (r *lockRecordingSync) FastForward(context.Context, string, string) error        { return nil }

// runCycleWithin は RunCycle が待ち続けないことを、期限つきで確かめる。
func runCycleWithin(t *testing.T, s *Store, in CycleRunInput) *CycleRunResult {
	t.Helper()
	type out struct {
		res *CycleRunResult
		err error
	}
	done := make(chan out, 1)
	go func() {
		res, err := s.RunCycle(context.Background(), in)
		done <- out{res, err}
	}()
	select {
	case o := <-done:
		if o.err != nil {
			t.Fatalf("RunCycle: %v", o.err)
		}
		return o.res
	case <-time.After(60 * time.Second):
		t.Fatal("RunCycle did not finish (waiting on a stale lock?)")
		return nil
	}
}

func TestRunCycle_ReclaimsStaleBackupLockAndProceeds(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	holdLockForTest(t, f.s, "backup", true)
	res := runCycleWithin(t, f.s, f.input(mineThenPlanInvoker(t)))
	last := res.Phases[len(res.Phases)-1]
	if last.Phase != CyclePhaseBackup || last.Backup == nil || last.Backup.Outcome == BackupFailed {
		t.Fatalf("backup phase = %+v", last.Backup)
	}
	if got := lockHolderForTest(t, f.s, "backup"); got != "" {
		t.Errorf("backup lock left held by %q", got)
	}
}

func TestRunCycle_ReclaimsStaleBaseSyncLockAndProceeds(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	holdLockForTest(t, f.s, "base_sync", true)
	rec := &lockRecordingSync{t: t, s: f.s}
	in := f.input(mineThenPlanInvoker(t))
	in.BaseSync = rec
	conn, err := parseConnectorsDeclaration([]byte(`{"version":1,"connectors":[{"id":"direct","form":"brief","permission_mode":"auto","operations":[{"id":"brief","interactive":false,"child_may_decide":true,"artifacts":"pr"}]}],
	"repos":[{"name":"r","remote":"o/r","default_branch":"main","connector":"direct","slots":{"provider":"worktree","base":"repos/r","count":1}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	git := newFakeSlotGit()
	git.states[f.s.Workspace()+"/repos/r"] = SlotTreeState{Exists: true, PointerOK: true, Branch: "main", OriginURL: "https://github.com/o/r.git"}
	in.ConnDecl, in.Git = conn, git
	runCycleWithin(t, f.s, in)
	if rec.fetches != 1 {
		t.Fatalf("fetches = %d, want 1", rec.fetches)
	}
	// 同期の間は、この周が base_sync の排他を持つ。
	if rec.holder == "" || rec.pid != int64(os.Getpid()) {
		t.Errorf("holder during sync = %q pid %d", rec.holder, rec.pid)
	}
	if got := lockHolderForTest(t, f.s, "base_sync"); got != "" {
		t.Errorf("base_sync lock left held by %q", got)
	}
}

// 生きている保持者がいる間は待ち（飛ばさない）、待つ間も自分の側の排他の heartbeat を更新し、放されたら取る。
func TestAcquireNamedLock_WaitsForALiveHolderAndHeartbeatsTheOwnSide(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	s.lockHeartbeatInterval = 5 * time.Millisecond
	s.namedLockPoll = 5 * time.Millisecond
	cyc, err := beginSideForTest(s, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	other := holdLockForTest(t, s, "backup", false)
	before, _ := loadLockForTest(t, s, "cycle_exec")

	// 中断された周の書き出し（取り消されない ctx で待つ）でも、heartbeat は更新される。
	done := make(chan error, 1)
	go func() {
		release, err := s.acquireNamedLock(context.Background(), "backup", cyc.ID)
		if err == nil {
			defer release()
			if got := lockHolderForTest(t, s, "backup"); got != cyc.ID {
				err = errors.New("holder = " + got)
			}
		}
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		after, _ := loadLockForTest(t, s, "cycle_exec")
		if after.HeartbeatAt.After(before.HeartbeatAt) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("own side lock heartbeat did not advance while waiting")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("acquired while a live holder has the lock (err %v)", err)
	default:
	}
	if got := lockHolderForTest(t, s, "backup"); got != other {
		t.Fatalf("holder = %q, want %q", got, other)
	}
	if err := s.releaseNamedLock(context.Background(), "backup", other); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("not acquired after release")
	}
}

func TestAcquireNamedLock_CancelledWaitReturnsTheContextError(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	s.namedLockPoll = 5 * time.Millisecond
	cyc, err := beginSideForTest(s, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	other := holdLockForTest(t, s, "base_sync", false)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.acquireNamedLock(ctx, "base_sync", cyc.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if got := lockHolderForTest(t, s, "base_sync"); got != other {
		t.Errorf("holder = %q, want %q", got, other)
	}
}

// 放すのに失敗して残った順番の排他は、周を終えるときに放す（保持者のプロセスが生きている間は回収できないため）。
func TestEndCycle_ReleasesTheTurnLocksItStillHolds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStoreForTest(t)
	cyc, err := beginSideForTest(s, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.acquireNamedLock(ctx, "base_sync", cyc.ID); err != nil { // 放さない
		t.Fatal(err)
	}
	other := holdLockForTest(t, s, "backup", false)
	if _, err := s.EndCycle(ctx, cyc.ID, CycleResultCompleted); err != nil {
		t.Fatal(err)
	}
	if got := lockHolderForTest(t, s, "base_sync"); got != "" {
		t.Errorf("base_sync still held by %q", got)
	}
	if got := lockHolderForTest(t, s, "backup"); got != other {
		t.Errorf("backup holder = %q, want the other cycle %q", got, other)
	}
}

// 中断された周は、書き出しの順番を猶予の分だけ待ち、取れなければ failed にして周を閉じられるようにする。
func TestBackupWorkspaceInTurn_CancelledCycleStopsWaiting(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	f.s.namedLockPoll = 5 * time.Millisecond
	f.s.backupInterruptedWait = 50 * time.Millisecond
	cyc, err := beginSideForTest(f.s, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	other := holdLockForTest(t, f.s, "backup", false)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan BackupResult, 1)
	go func() { done <- f.s.backupWorkspaceInTurn(ctx, &fakeWorkspaceGit{}, f.agent, cyc.ID) }()
	select {
	case res := <-done:
		t.Fatalf("returned %+v before the cycle was cancelled", res)
	case <-time.After(150 * time.Millisecond): // 中断していなければ、猶予を過ぎても待ち続ける
	}
	cancel()
	select {
	case res := <-done:
		if res.Outcome != BackupFailed {
			t.Errorf("outcome = %+v, want failed", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting after the cycle was cancelled")
	}
	if got := lockHolderForTest(t, f.s, "backup"); got != other {
		t.Errorf("backup holder = %q, want %q", got, other)
	}
}

// 中断された周でも、順番が空いていれば書き出しは通る。
func TestBackupWorkspaceInTurn_CancelledCycleStillBacksUpWhenFree(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	cyc, err := beginSideForTest(f.s, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res := f.s.backupWorkspaceInTurn(ctx, &fakeWorkspaceGit{}, f.agent, cyc.ID); res.Outcome == BackupFailed {
		t.Errorf("outcome = %+v", res)
	}
}

func TestExportImport_CarriesTheCycleSideColumns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStoreForTest(t)
	if _, err := beginSideForTest(s, CycleSideExec); err != nil {
		t.Fatal(err)
	}
	writeForTest(t, s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE cycle SET halt_reason = 'budget', halted_at = '2026-12-01T00:00:00.000Z'`)
		return err
	})
	// 排他の行は、順番を決めるものも含めて全部書き出す（ストアの全状態の書き出し）。
	holdLockForTest(t, s, "backup", false)
	holdLockForTest(t, s, "base_sync", false)

	out, _, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Tables map[string][]map[string]any `json:"tables"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	row := doc.Tables["cycle"][0]
	for col, want := range map[string]any{"side": "exec", "halt_reason": "budget", "halted_at": "2026-12-01T00:00:00.000Z"} {
		if row[col] != want {
			t.Errorf("export cycle.%s = %v, want %v", col, row[col], want)
		}
	}
	if locks := doc.Tables["lock"]; len(locks) != 3 {
		t.Errorf("export lock rows = %v, want cycle_exec, backup, base_sync", locks)
	}

	dst := newStoreForTest(t)
	if _, err := dst.Import(ctx, out); err != nil {
		t.Fatalf("Import: %v", err)
	}
	again, _, err := dst.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, again) {
		t.Errorf("export after import differs:\n%s\n---\n%s", out, again)
	}
}

// AC-b3e88ceb: 側ごとの排他が古く（heartbeat が回収の時間より古く、持ち主のプロセスも無い）、同じ側を始めるとき、
// 前の周は中断として閉じ、新しい周がその側の排他を持つ。
func TestBeginCycle_Sides_StaleSideLockIsReclaimedAndOldCycleInterrupted(t *testing.T) {
	t.Parallel()
	for _, side := range []CycleSide{CycleSidePlan, CycleSideExec, CycleSideRetro} {
		t.Run(string(side), func(t *testing.T) {
			s := newStoreForTest(t)
			name := cycleLockNameFor(side)
			old := holdLockForTest(t, s, name, true)
			nc, err := beginSideForTest(s, side)
			if err != nil {
				t.Fatalf("BeginCycle(%s): %v", side, err)
			}
			if got := lockHolderForTest(t, s, name); got != nc.ID {
				t.Errorf("lock holder = %q, want the new cycle %q", got, nc.ID)
			}
			c, err := loadCycleForTest(t, s, mustParseCycleIDForTest(t, old))
			if err != nil || c.EndedAt == nil || c.Result != cycleResultInterrupted {
				t.Errorf("old cycle = %+v (err %v), want interrupted", c, err)
			}
		})
	}
}

// AC-8f0603f6: heartbeat が古くても持ち主のプロセスが生きている側の排他は、片付けず、同じ側を始めない。
func TestBeginCycle_Sides_LiveSideLockWithStaleHeartbeatIsKept(t *testing.T) {
	t.Parallel()
	for _, side := range []CycleSide{CycleSidePlan, CycleSideExec, CycleSideRetro} {
		t.Run(string(side), func(t *testing.T) {
			s := newStoreForTest(t)
			name := cycleLockNameFor(side)
			old := holdLockForTest(t, s, name, false)
			// 排他の heartbeat（保持した時刻）から回収の時間を十分に過ぎた時刻へ進める。
			later := s.currentTime().Add(defaultLockStaleAfter + time.Minute)
			s.now = func() time.Time { return later }
			if _, err := beginSideForTest(s, side); !errors.Is(err, ErrLocked) {
				t.Fatalf("BeginCycle(%s) err = %v, want ErrLocked", side, err)
			}
			if got := lockHolderForTest(t, s, name); got != old {
				t.Errorf("lock holder = %q, want the old cycle %q", got, old)
			}
			c, err := loadCycleForTest(t, s, mustParseCycleIDForTest(t, old))
			if err != nil || c.EndedAt != nil {
				t.Errorf("old cycle = %+v (err %v), want still open", c, err)
			}
		})
	}
}
