package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type contractAdmitResult struct{ err error }

// admitContractAsync は契約の形の候補の許可を別の goroutine で求め、結果を返すチャネルを返す。
func admitContractAsync(sch *delegationScheduler) <-chan contractAdmitResult {
	got := make(chan contractAdmitResult, 1)
	go func() {
		_, err := (&delegateRun{sch: sch}).admitContract(context.Background())
		got <- contractAdmitResult{err: err}
	}()
	return got
}

func assertAdmissionCounts(t *testing.T, sch *delegationScheduler, repo string, pre, own int) {
	t.Helper()
	sch.mu.Lock()
	defer sch.mu.Unlock()
	if sch.pre != pre || sch.preRepo[repo] != 0 || sch.own != own {
		t.Errorf("pre = %d, preRepo[%s] = %d, own = %d; want %d, 0, %d", sch.pre, repo, sch.preRepo[repo], sch.own, pre, own)
	}
}

// startDelegation は課題 id のスロットを使う委譲を、sch の許可の下で別の goroutine で実行する。
// 返る wait は委譲の終了を待つ。テストの終了時には ctx を取り消してから待つ。
func startDelegation(t *testing.T, f *delegateFixture, in DelegateInput, sch *delegationScheduler, id, repo string, unblock func()) (wait func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := f.s.loadChallengeForAuto(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	cid, _ := parseChallengeID(id)
	run := &delegateRun{sch: sch, w: sch.newWaiter(f.repo(t, repo), planCandidate{ID: id, Rank: 1, Seq: cid})}
	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		item, ns, err := f.s.delegateOne(ctx, in, nil, *ch, run)
		if err == nil && (item == nil || ns != nil) {
			err = fmt.Errorf("item = %+v, not started = %+v", item, ns)
		}
		runErr = err
	}()
	wait = func() error {
		select {
		case <-done:
			return runErr
		case <-time.After(30 * time.Second):
			return errors.New("委譲が終わらない")
		}
	}
	t.Cleanup(func() {
		unblock()
		cancel()
		_ = wait()
	})
	return wait
}

// プラグインの形の委譲の run の記録が確定した後・許可の数の解放の前に、契約の形の候補の許可の数えが入っても、
// 確定した run を 2 回数えない: 数えは区間を出るまで待ち、上限に空きがあれば許可し、ちょうど埋まっていれば断る。
func TestDelegationRecordingSection_ContractAdmissionDuringPluginRecording(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		maxParallel int
		want        error
		// left は委譲が終わった後に残る許可の数（許可した契約の形の候補の分）。
		left int
	}{
		{"上限に空きがあれば許可する", 2, nil, 1},
		{"上限をちょうど埋めていれば断る", 1, ErrSlotUnavailable, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newDelegateFixture(t)
			id := f.newInProgress(t, "t", "P1", planSpec(nil))
			if _, conn := f.conn.findConnectorRepo("main-repo"); conn.Form != ConnectorFormPlugin {
				t.Fatalf("form = %s, want plugin", conn.Form)
			}
			f.agent.MaxParallelRuns = tc.maxParallel
			pinMaxParallel(t, f.s, tc.maxParallel)

			recorded, section, child := make(chan struct{}), make(chan struct{}), make(chan struct{})
			leaveSection := sync.OnceFunc(func() { close(section) })
			endChild := sync.OnceFunc(func() { close(child) })
			f.s.slotAssigned = func() {
				close(recorded) // 記録は確定した。解放はまだ
				<-section
			}
			f.deleg.onInvoke = func(DelegateLaunchInput) { <-child } // 数える間、run を終わらせない

			in := f.input(f.cycle(t, 300), &id)
			sch := newDelegationScheduler(f.s, in)
			wait := startDelegation(t, f, in, sch, id, "main-repo", func() { leaveSection(); endChild() })
			select {
			case <-recorded:
			case <-time.After(30 * time.Second):
				t.Fatal("委譲の run が記録されない")
			}

			got := admitContractAsync(sch)
			select {
			case r := <-got:
				t.Fatalf("記録の区間の中で許可の数えが進んだ（err = %v）。確定した run を DB の数と pre で 2 回数えうる", r.err)
			case <-time.After(200 * time.Millisecond): // 進まなかったことの確認だけは待ちに頼る
			}
			leaveSection()
			if r := <-got; !errors.Is(r.err, tc.want) {
				t.Fatalf("区間を出た後の契約の形の許可 = %v, want %v", r.err, tc.want)
			}
			if n := len(f.delegateRuns(t)); n != 1 {
				t.Errorf("delegate runs = %d, want 1", n)
			}

			endChild()
			if err := wait(); err != nil {
				t.Fatalf("委譲: %v", err)
			}
			// 委譲の許可の数は 1 回だけ解放されている。
			assertAdmissionCounts(t, sch, "main-repo", tc.left, tc.left)
		})
	}
}

// inspectSignalGit は path の検査が nth 回目に来たら reached を閉じる。
type inspectSignalGit struct {
	SlotGit
	path    string
	nth     int32
	count   atomic.Int32
	reached chan struct{}
}

func (g *inspectSignalGit) Inspect(ctx context.Context, tree SlotTree) (SlotTreeState, error) {
	if tree.Path == g.path && g.count.Add(1) == g.nth {
		close(g.reached)
	}
	return g.SlotGit.Inspect(ctx, tree)
}

// スロットの空き待ちは記録の区間の外: 再開が追従するブランチの解放を待つ間も、契約の形の候補の許可の数えは進む。
// 待ちが明けた後の再開の run の記録は、区間の中で行う。
func TestDelegationRecordingSection_SlotWaitIsOutsideTheSection(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	id := f.worktreeChallenge(t)
	f.questionAndAnswer(t, id, "feat/w")
	original := f.slotOfLastRun(t)

	// 元のスロットでない方を使用中にして、再開するブランチを持たせる。
	slots, err := readSlots(f.s)
	if err != nil {
		t.Fatal(err)
	}
	var originalPath, holder, holderPath string
	for _, sl := range slots {
		switch {
		case sl.ID == original:
			originalPath = sl.Path
		case sl.Repo == "wt-repo" && holder == "":
			holder, holderPath = filepath.Base(sl.Path), sl.Path
		}
	}
	if originalPath == "" || holder == "" {
		t.Fatalf("slots = %+v, want the original %s and another wt-repo slot", slots, original)
	}
	busy := f.occupy(t, "wt-repo", holder)
	switchStateAt(f.git, holderPath, "feat/w", false)

	f.agent.MaxParallelRuns = 3
	pinMaxParallel(t, f.s, 3)
	git := &inspectSignalGit{SlotGit: f.git, path: originalPath, nth: 3, reached: make(chan struct{})}
	in := f.input(f.cycle(t, 300), &id)
	in.Git = git
	sch := newDelegationScheduler(f.s, in)
	var recordedOutside, recordedCount atomic.Int32
	f.s.slotAssigned = func() {
		recordedCount.Add(1)
		if sch.mu.TryLock() {
			sch.mu.Unlock()
			recordedOutside.Add(1)
		}
	}
	runsBefore := len(f.delegateRuns(t))
	wait := startDelegation(t, f, in, sch, id, "wt-repo", func() {})
	select {
	case <-git.reached: // 取り直しを繰り返している（空き待ちの中）
	case <-time.After(30 * time.Second):
		t.Fatal("再開が空き待ちに入らない")
	}

	select {
	case r := <-admitContractAsync(sch):
		if r.err != nil {
			t.Fatalf("空き待ちの間の契約の形の許可 = %v, want 許可", r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("空き待ちの間に、契約の形の許可の数えが待たされた")
	}
	if n := len(f.delegateRuns(t)); n != runsBefore {
		t.Fatalf("delegate runs while waiting = %d, want %d", n, runsBefore)
	}

	if err := endAndRelease(f.s, busy); err != nil {
		t.Fatal(err)
	}
	if err := wait(); err != nil {
		t.Fatalf("再開: %v", err)
	}
	if got := f.lastLaunch(t); !got.IsResume {
		t.Errorf("launch = %+v, want a resume", got)
	}
	if recordedCount.Load() != 1 || recordedOutside.Load() != 0 {
		t.Errorf("recorded = %d, outside the section = %d; want 1, 0", recordedCount.Load(), recordedOutside.Load())
	}
	assertAdmissionCounts(t, sch, "wt-repo", 1, 1)
}

// 割り当てなかったとき（bind が断った・他が先にスロットを取った）は、区間の中で許可の数を解放しない（同じ許可で
// 次の候補を取りうる）。区間は閉じていて、呼び出し元の解放が 1 回だけ効く。
func TestAssignSlot_NothingRecordedKeepsTheAdmissionCount(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	ctx := context.Background()
	repo := cloneRepoForTest("c1")
	if err := s.EnsureSlots(ctx, repo); err != nil {
		t.Fatal(err)
	}
	var rows []slotRow
	if err := s.db.Read(ctx, func(tx *sql.Tx) (err error) {
		rows, err = loadSlotRows(ctx, tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	pinMaxParallel(t, s, 2)
	sch := newDelegationScheduler(s, DelegateInput{AgentDecl: &AgentDeclaration{MaxParallelRuns: 2}})
	adm, err := sch.admit(ctx, sch.newWaiter(repo, planCandidate{Seq: 1}), false)
	if err != nil {
		t.Fatal(err)
	}
	refuse := func(err error) SlotBinder {
		return func(*sql.Tx, int64) (int64, error) { return 0, err }
	}

	if _, err := s.assignSlot(ctx, rows[0], refuse(errParallelRunsFull), adm); !errors.Is(err, errParallelRunsFull) {
		t.Fatalf("error = %v, want errParallelRunsFull", err)
	}
	assertSectionClosedAndHeld := func() {
		t.Helper()
		if !sch.mu.TryLock() {
			t.Fatal("区間が閉じていない")
		}
		defer sch.mu.Unlock()
		if sch.pre != 1 || sch.preRepo[repo.Name] != 1 {
			t.Fatalf("pre = %d, preRepo = %d, want 1, 1", sch.pre, sch.preRepo[repo.Name])
		}
	}
	assertSectionClosedAndHeld()
	if a, err := s.assignSlot(ctx, rows[0], refuse(errActiveSlotRunExists), adm); a != nil || err != nil {
		t.Fatalf("assignSlot = %+v, %v, want nil, nil", a, err)
	}
	assertSectionClosedAndHeld()

	adm.markInserted()
	adm.finish()
	assertAdmissionCounts(t, sch, repo.Name, 0, 0)
}
