package core

// このファイルは docs/features/settings-apply-to-next-start.md の「検証方法」のうち、新しい開始が宣言を読み直した
// 同時に動かす数で判定されること（受入基準の AC を「AC: …」で示す）を、実ストアと宣言のファイルで確かめる。
// 待ち合わせは印のファイルかチャネルで行い、時計に頼らない。始めの値（f.agent.MaxParallelRuns）はいつも宣言に書く値と違う値にする。

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

// 壊し方の 3 通り（途中で切れた JSON・max_parallel_runs が 0・知らないキー）。
var brokenDeclarations = map[string]string{
	"truncated":   `{"max_parallel_runs": `,
	"zero":        `{"max_parallel_runs": 0}`,
	"unknown_key": `{"max_parallel_runs": 7, "no_such_key": true}`,
}

func openDelegateRuns(t *testing.T, f *delegateFixture) int {
	t.Helper()
	return f.count0Int(t, `SELECT COUNT(*) FROM run WHERE kind = 'delegate' AND result IS NULL`)
}

func succeededDelegateRuns(t *testing.T, f *delegateFixture) int {
	t.Helper()
	return f.count0Int(t, `SELECT COUNT(*) FROM run WHERE kind = 'delegate' AND result = 'succeeded'`)
}

func (f *delegateFixture) count0Int(t *testing.T, q string) int { return int(f.count0(t, q)) }

// AC: 4 種類の開始（子を起動する委譲）。作業中の数が新しい上限より多い・同じなら始まらず（slot_unavailable）、1 少なければ始まる。
// 始めの値（8）とは別の値を宣言に書いて、launchDelegation の書き込みの中の確かめで判定する。
func TestPlan_ParallelLimitBoundariesAtTheLaunch(t *testing.T) {
	t.Parallel()
	f := newPlanFixture(t)
	f.agent.MaxParallelRuns = 8
	pinMaxParallel(t, f.s, 8)
	a := f.candidate(t, "multi", "P1", 11)
	b := f.candidate(t, "multi", "P1", 12)
	c := f.candidate(t, "other", "P1", 21)
	f.holdRunning(t, a)
	f.holdRunning(t, b) // 作業中 2 件
	for _, tc := range []struct {
		name  string
		limit int
		start bool
	}{{"running above the limit", 1, false}, {"running equals the limit", 2, false}, {"one below the limit", 3, true}} {
		pinMaxParallel(t, f.s, tc.limit)
		res, err := f.s.RunDelegation(context.Background(), f.in(f.cycle(t, 300), &c))
		if !tc.start {
			if !errors.Is(err, ErrSlotUnavailable) {
				t.Fatalf("%s: err = %v, want ErrSlotUnavailable (res %+v)", tc.name, err, res)
			}
			if n := openDelegateRuns(t, f.delegateFixture); n != 2 {
				t.Fatalf("%s: open delegate runs = %d, want 2 (nothing recorded)", tc.name, n)
			}
			continue
		}
		if err != nil || len(res.Items) != 1 || res.Items[0].ChallengeID != c {
			t.Fatalf("%s: res = %+v err = %v, want %s launched", tc.name, res, err, c)
		}
	}
}

// issueGates は、偽の委譲を課題の取り込み元の Issue 番号ごとに、起動の知らせ（started）と止め（block）で制御する。
// 枠待ちは同じ呼び出しが起動した run の終了だけを待つので、動いている子もこの呼び出しの中で起動して止める。
type issueGates struct {
	started map[int]chan struct{}
	block   map[int]chan struct{}
}

func (f *planFixture) gateIssues(t *testing.T, blocked []int, watched ...int) *issueGates {
	t.Helper()
	g := &issueGates{started: map[int]chan struct{}{}, block: map[int]chan struct{}{}}
	for _, n := range append(slices.Clone(blocked), watched...) {
		g.started[n] = make(chan struct{})
	}
	for _, n := range blocked {
		g.block[n] = make(chan struct{})
	}
	orig := f.deleg.onInvoke
	f.deleg.onInvoke = func(in DelegateLaunchInput) {
		if ch, ok := g.started[in.SourceIssueNumber]; ok {
			close(ch)
		}
		if ch, ok := g.block[in.SourceIssueNumber]; ok {
			<-ch
		}
		orig(in)
	}
	var once sync.Once
	t.Cleanup(func() {
		once.Do(func() { // 失敗で抜けたときに、止めた委譲を残さない
			for n, ch := range g.block {
				if !g.released(n) {
					close(ch)
				}
			}
		})
	})
	return g
}

func (g *issueGates) released(n int) bool {
	select {
	case <-g.block[n]:
		return true
	default:
		return false
	}
}

func (g *issueGates) release(n int) { close(g.block[n]) }

func (g *issueGates) isStarted(n int) bool {
	select {
	case <-g.started[n]:
		return true
	default:
		return false
	}
}

func awaitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out: %s", what)
	}
}

type delegationOut struct {
	res *DelegateResult
	err error
}

// startPlanAsync は委譲の段を別の goroutine で始める。結果は返るチャネルへ出る。
func (f *planFixture) startPlanAsync(cyc string) <-chan delegationOut {
	done := make(chan delegationOut, 1)
	go func() {
		res, err := f.s.RunDelegation(context.Background(), f.in(cyc, nil))
		done <- delegationOut{res, err}
	}()
	return done
}

// waitUntilOpenRuns は、枠待ちの再評価のたび（waited の知らせ）に、終わっていない委譲の run の数が n になるのを見る。
func (f *planFixture) waitUntilOpenRuns(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for openDelegateRuns(t, f.delegateFixture) != n {
		select {
		case <-f.waitedSignal():
		case <-deadline:
			t.Fatalf("open delegate runs never became %d", n)
		}
	}
}

// AC: 上げた値が次の開始から効く／枠を待っている委譲に効く。上限 1・作業中 1 で候補が枠待ちの間に 2 へ上げると、
// 先に動いている子を終わらせずに、待っていた委譲が同じ 1 件のサイクルのまま始まる。
func TestPlan_RaisingTheLimitStartsTheWaitingDelegationWhileTheOtherRunKeepsRunning(t *testing.T) {
	t.Parallel()
	f := newPlanFixture(t)
	f.agent.MaxParallelRuns = 1
	pinMaxParallel(t, f.s, 1)
	f.candidate(t, "multi", "P0", 11)
	f.candidate(t, "multi", "P1", 12)
	// 12 も止めておく。止めないと、起動の知らせの直後に偽の委譲が終わり、「2 件が動いている」ことを数える前に 12 が終わっていることがある。
	g := f.gateIssues(t, []int{11, 12})
	cyc := f.cycle(t, 300)
	cycles := f.count0(t, `SELECT COUNT(*) FROM cycle`)
	done := f.startPlanAsync(cyc)
	awaitClosed(t, g.started[11], "the first delegation starting")
	waited := f.waitedSignal()
	awaitClosed(t, waited, "the second candidate waiting for a slot")
	if g.isStarted(12) {
		t.Fatal("the second delegation started at the limit 1 with one running")
	}
	pinMaxParallel(t, f.s, 2)
	awaitClosed(t, g.started[12], "the waiting delegation starting after the limit was raised")
	// 開始の合図（started）は run の記録より先に届きうるので、2 件になるまで待つ（先の子はまだ動いている）。
	deadline := time.Now().Add(10 * time.Second)
	for openDelegateRuns(t, f.delegateFixture) != 2 {
		if time.Now().After(deadline) {
			t.Fatalf("open delegate runs = %d, want 2 (the first is still running)", openDelegateRuns(t, f.delegateFixture))
		}
		time.Sleep(10 * time.Millisecond)
	}
	g.release(12)
	g.release(11)
	o := <-done
	if o.err != nil || len(o.res.Items) != 2 || len(o.res.NotStarted) != 0 {
		t.Fatalf("res = %+v err = %v, want both started in the same cycle", o.res, o.err)
	}
	if got := f.count0(t, `SELECT COUNT(*) FROM cycle`); got != cycles {
		t.Fatalf("cycles = %d, want the same %d", got, cycles)
	}
	if n := succeededDelegateRuns(t, f.delegateFixture); n != 2 {
		t.Fatalf("succeeded delegate runs = %d, want 2", n)
	}
}

// AC: 下回れば始まる／動いている実行が続く。上限 3・作業中 3 から 2 に下げる。1 件終わって作業中 2 のうちは始まらず、
// もう 1 件終わって作業中 1 になると 1 件始まる。その間、委譲の段（サイクルの 1 回）は終わらず、動いている 3 件は止められず成功が記録される。
func TestPlan_LoweredLimitStartsOnlyOnceTheRunningCountFallsBelowIt(t *testing.T) {
	t.Parallel()
	f := newPlanFixture(t)
	f.agent.MaxParallelRuns = 3
	pinMaxParallel(t, f.s, 3)
	f.candidate(t, "multi", "P0", 11)
	f.candidate(t, "multi", "P0", 12)
	f.candidate(t, "other", "P0", 21)
	f.candidate(t, "solo", "P1", 31)
	g := f.gateIssues(t, []int{11, 12, 21}, 31)
	done := f.startPlanAsync(f.cycle(t, 300))
	for _, n := range []int{11, 12, 21} {
		awaitClosed(t, g.started[n], "a running delegation starting")
	}
	awaitClosed(t, f.waitedSignal(), "the fourth candidate waiting at the limit 3")
	pinMaxParallel(t, f.s, 2) // 作業中 3 のまま下げる
	g.release(11)             // 作業中 2（上限と同じ）
	f.waitUntilOpenRuns(t, 2)
	for i := 0; i < 3; i++ { // 再評価を何度か見ても始まらない
		awaitClosed(t, f.waitedSignal(), "the waiting candidate being re-evaluated")
	}
	if g.isStarted(31) {
		t.Fatal("started with running 2 at the limit 2")
	}
	select {
	case o := <-done:
		t.Fatalf("the delegation stage ended while a candidate waits: %+v %v", o.res, o.err)
	default:
	}
	g.release(12) // 作業中 1
	awaitClosed(t, g.started[31], "the waiting candidate starting once the running count fell below the limit")
	g.release(21)
	o := <-done
	if o.err != nil || len(o.res.Items) != 4 || len(o.res.NotStarted) != 0 {
		t.Fatalf("res = %+v err = %v, want all 4 started in the one stage", o.res, o.err)
	}
	if n := succeededDelegateRuns(t, f.delegateFixture); n != 4 {
		t.Fatalf("succeeded delegate runs = %d, want all 4 (no running run was stopped)", n)
	}
}

// AC: 宣言を読める間は、`flywheel cycle status` が出す上限と、その後に同時に動く数の最大が同じになる。
func TestPlan_CycleStatusLimitEqualsTheEffectiveLimit(t *testing.T) {
	t.Parallel()
	f := newPlanFixture(t)
	f.agent.MaxParallelRuns = 1
	seedLock(t, f.s, seedCycleTrigger(t, f.s, "manual", time.Now(), nil, ""), time.Now())
	shown := func() int {
		t.Helper()
		got, err := f.s.ReadCycleStatus(context.Background())
		if err != nil || got.Running == nil {
			t.Fatalf("ReadCycleStatus: %+v %v", got, err)
		}
		return got.Running.MaxParallelRuns
	}
	pinMaxParallel(t, f.s, 2)
	if got := shown(); got != 2 {
		t.Fatalf("shown limit = %d, want 2", got)
	}
	f.overlapWant = 2
	f.holdForWaiter = 2
	f.candidate(t, "multi", "P1", 11)
	f.candidate(t, "multi", "P1", 12)
	f.candidate(t, "other", "P1", 21)
	f.candidate(t, "other", "P1", 22)
	f.mustRunPlan(t)
	if got := f.maxUnfinished.Load(); got != 2 {
		t.Fatalf("max unfinished = %d, want the shown limit 2", got)
	}
	pinMaxParallel(t, f.s, 3) // サイクルを動かしたまま変える
	if got, want := shown(), f.s.currentMaxParallelRuns(1); got != 3 || want != 3 {
		t.Fatalf("shown = %d, used for the next start = %d, want both 3", got, want)
	}
}

// AC: 4 種類の開始（仕様の下書き）。作業中の数が新しい上限より多い・同じなら始まらず、1 少なければ始まる。動いている実行は止めない。
func TestStartSpecDraft_BoundariesAgainstTheRunningCount(t *testing.T) {
	t.Parallel()
	f := newSDSFixture(t)
	f.agent.MaxParallelRuns = 1
	pinMaxParallel(t, f.s, 3)
	f.record(t, "a", SpecDraft{})
	f.record(t, "b", SpecDraft{})
	f.record(t, "c", SpecDraft{})
	f.delegate(t, 100)
	if len(f.client.starts) != 3 {
		t.Fatalf("starts = %d, want 3", len(f.client.starts))
	}
	d := f.record(t, "d", SpecDraft{})
	for _, tc := range []struct {
		name  string
		limit int
		want  int
	}{{"running above the limit", 2, 3}, {"running equals the limit", 3, 3}, {"one below the limit", 4, 4}} {
		pinMaxParallel(t, f.s, tc.limit)
		res := f.delegate(t, 100)
		if len(f.client.starts) != tc.want {
			t.Fatalf("%s: starts = %d, want %d", tc.name, len(f.client.starts), tc.want)
		}
		if tc.want == 3 && !slices.Contains(res.NotStarted, NotStarted{ChallengeID: d, Reason: NotStartedSlotUnavailable}) {
			t.Fatalf("%s: not started = %+v, want %s slot_unavailable", tc.name, res.NotStarted, d)
		}
	}
	if len(f.client.cancels) != 0 {
		t.Fatalf("cancels = %v, want none for the running runs", f.client.cancels)
	}
}

// AC: 計画の側と実行の側で合わせて効く。仕様の下書き（計画の側）と実行の側の作業中の数を合わせて、下げた上限を超えて増えない。
func TestStartSpecDraft_BothSidesShareTheLoweredLimit(t *testing.T) {
	t.Parallel()
	f := newSDSFixture(t)
	f.agent.MaxParallelRuns = 8
	pinMaxParallel(t, f.s, 4)
	f.record(t, "spec-a", SpecDraft{})
	f.delegate(t, 100) // 計画の側の作業中 1
	other, _ := parseChallengeID(f.classified(t, "exec"))
	insertOpenContractRun(t, f.s, other, "ext-exec") // 実行の側の作業中 1
	pinMaxParallel(t, f.s, 2)                        // 合わせて 2 = 同じ
	specB := f.record(t, "spec-b", SpecDraft{})
	task := f.newInProgress(t, "task", "P1", planSpec(nil))
	res := f.delegate(t, 100)
	if len(f.client.starts) != 1 || len(f.deleg.launched()) != 0 {
		t.Fatalf("starts = %d launches = %d, want nothing new above the limit 2", len(f.client.starts), len(f.deleg.launched()))
	}
	for _, id := range []string{specB, task} {
		if !slices.Contains(res.NotStarted, NotStarted{ChallengeID: id, Reason: NotStartedSlotUnavailable}) {
			t.Fatalf("not started = %+v, want %s slot_unavailable", res.NotStarted, id)
		}
	}
	pinMaxParallel(t, f.s, 3) // 空きは 1 つ。2 つの側のどちらか 1 件だけが始まる
	f.delegate(t, 100)
	if got := (len(f.client.starts) - 1) + len(f.deleg.launched()); got != 1 {
		t.Fatalf("new starts after raising to 3 = %d, want exactly 1 (starts %d, launches %d)", got, len(f.client.starts), len(f.deleg.launched()))
	}
}

// AC: 計画の側で待たされた下書きが残る間は、実行の側の作業中の数が残っていてもサイクルを終わらせない（cycle_work.go の w.Active を保つ分岐）。
// 作業中が無くなって枠が空けば、その下書きは始められるものに数える。
func TestCountRoundWork_PlanSideKeepsTheCycleOpenWhileASpecDraftWaitsForTheSharedLimit(t *testing.T) {
	t.Parallel()
	f := newSDSFixture(t)
	f.agent.MaxParallelRuns = 8
	other, _ := parseChallengeID(f.classified(t, "exec"))
	insertOpenContractRun(t, f.s, other, "ext-exec")
	f.record(t, "waiting", SpecDraft{})
	pinMaxParallel(t, f.s, 1)
	w, err := f.s.CountRoundWorkForSide(context.Background(), f.agent, f.conn, CycleSidePlan)
	if err != nil {
		t.Fatal(err)
	}
	if w.Active != 1 || w.Stages.Plan != 0 || w.Startable != 0 {
		t.Fatalf("work = %+v, want Active 1 (kept open) and nothing startable at the limit", *w)
	}
	pinMaxParallel(t, f.s, 2)
	w, err = f.s.CountRoundWorkForSide(context.Background(), f.agent, f.conn, CycleSidePlan)
	if err != nil {
		t.Fatal(err)
	}
	if w.Stages.Plan != 1 {
		t.Fatalf("work = %+v, want the waiting spec draft startable after raising", *w)
	}
}

// AC: 宣言を読めなくなってもサイクルは止まらず、最後に読めた値で続く／直せば新しい値で判定される。壊し方の 3 通りのそれぞれで、
// 同じ 1 件のサイクルのまま、動いている実行に中止が送られないことも見る。
func TestStartSpecDraft_UnreadableDeclarationKeepsTheLastValueAndFixingAppliesTheNewOne(t *testing.T) {
	t.Parallel()
	for name, broken := range brokenDeclarations {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSDSFixture(t)
			f.agent.MaxParallelRuns = 1
			pinMaxParallel(t, f.s, 3)
			cyc := f.cycle(t, 100)
			f.record(t, "a", SpecDraft{})
			f.delegateIn(t, cyc) // 3 を読ませる。作業中 1
			writeAgentJSONAt(t, f.s.Workspace(), broken)
			f.record(t, "b", SpecDraft{})
			f.record(t, "c", SpecDraft{})
			d := f.record(t, "d", SpecDraft{})
			res := f.delegateIn(t, cyc)
			if len(f.client.starts) != 3 || !slices.Contains(res.NotStarted, NotStarted{ChallengeID: d, Reason: NotStartedSlotUnavailable}) {
				t.Fatalf("starts = %d not started = %+v, want 3 starts (the last readable limit) and %s refused", len(f.client.starts), res.NotStarted, d)
			}
			// 直す。最後に読めた値（3）と違う値 5 で、次の新しい開始が通り、5 件を超える開始は断られる。
			pinMaxParallel(t, f.s, 5)
			e := f.record(t, "e", SpecDraft{})
			g := f.record(t, "g", SpecDraft{})
			res = f.delegateIn(t, cyc)
			if len(f.client.starts) != 5 || !slices.Contains(res.NotStarted, NotStarted{ChallengeID: g, Reason: NotStartedSlotUnavailable}) {
				t.Fatalf("after fixing to 5: starts = %d not started = %+v (e=%s), want 5 starts and %s refused", len(f.client.starts), res.NotStarted, e, g)
			}
			if n := f.count(t, `SELECT COUNT(*) FROM cycle`); n != 1 {
				t.Fatalf("cycles = %d, want the same 1", n)
			}
			if n := f.count(t, `SELECT COUNT(*) FROM cycle WHERE ended_at IS NOT NULL`); n != 0 {
				t.Fatalf("the cycle ended (%d)", n)
			}
			if len(f.client.cancels) != 0 {
				t.Fatalf("cancels = %v, want none", f.client.cancels)
			}
		})
	}
}

// AC: 宣言を読めない間も、子を起動する委譲は最後に読めた値で続く（3 通りの壊し方）。直した値（最後に読めた値と違う）で通る・断られる。
func TestPlan_UnreadableDeclarationKeepsTheLastValueAndFixingAppliesTheNewOne(t *testing.T) {
	t.Parallel()
	for name, broken := range brokenDeclarations {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPlanFixture(t)
			f.agent.MaxParallelRuns = 1
			pinMaxParallel(t, f.s, 2)
			a := f.candidate(t, "multi", "P1", 11)
			b := f.candidate(t, "multi", "P1", 12)
			c := f.candidate(t, "other", "P1", 21)
			d := f.candidate(t, "other", "P1", 22)
			ra := f.holdRunning(t, a)
			rb := f.holdRunning(t, b) // 上限 2 を読んで、作業中 2
			writeAgentJSONAt(t, f.s.Workspace(), broken)
			if _, err := f.s.RunDelegation(context.Background(), f.in(f.cycle(t, 300), &c)); !errors.Is(err, ErrSlotUnavailable) {
				t.Fatalf("unreadable, running 2: err = %v, want ErrSlotUnavailable (the last readable limit 2, not the start value 1 nor the default)", err)
			}
			pinMaxParallel(t, f.s, 3) // 最後に読めた値（2）と違う値で直す
			rc := f.holdRunning(t, c) // 作業中 3 まで始まる
			if _, err := f.s.RunDelegation(context.Background(), f.in(f.cycle(t, 300), &d)); !errors.Is(err, ErrSlotUnavailable) {
				t.Fatalf("fixed to 3, running 3: err = %v, want ErrSlotUnavailable", err)
			}
			pinMaxParallel(t, f.s, 4)
			if res, err := f.s.RunDelegation(context.Background(), f.in(f.cycle(t, 300), &d)); err != nil || len(res.Items) != 1 {
				t.Fatalf("fixed to 4, running 3: res = %+v err = %v, want %s started", res, err, d)
			}
			ra()
			rb()
			rc()
			if n := succeededDelegateRuns(t, f.delegateFixture); n != 4 {
				t.Fatalf("succeeded delegate runs = %d, want 4 (no running run was stopped)", n)
			}
		})
	}
}

// AC: 4 種類の開始（統合先を上げる依頼）。始めの値（8）とは別の値を宣言に書いて、作業中の数が新しい上限より多い・同じなら
// 始まらず（slot_unavailable）、1 少なければ始まる。
func TestUpRequest_ParallelLimitIsRereadAndBoundariesHold(t *testing.T) {
	t.Parallel()
	f, up := newUpFixture(t, upConnectorsJSON())
	f.agent.MaxParallelRuns = 8
	for i, key := range []string{"o1", "o2"} {
		other := f.newMulti(t, "other"+key, "P2", true, multiTask{key: key})
		ocid, _ := parseChallengeID(other)
		insertOpenContractRun(t, f.s, ocid, "ext-"+key)
		_ = i
	} // 作業中 2 件
	for _, tc := range []struct {
		name  string
		limit int
		start bool
	}{{"running above the limit", 1, false}, {"running equals the limit", 2, false}, {"one below the limit", 3, true}} {
		pinMaxParallel(t, f.s, tc.limit)
		res := f.runDelegationStage(t, nil)
		got := len(f.reflectStarts())
		if !tc.start {
			if got != 0 {
				t.Fatalf("%s: reflect starts = %d, want none", tc.name, got)
			}
			slot := 0
			for _, n := range notStartedByReason(res, NotStartedSlotUnavailable) {
				if n.ChallengeID == up {
					slot++
				}
			}
			if slot != 1 {
				t.Fatalf("%s: not_started = %+v, want slot_unavailable for %s", tc.name, res.NotStarted, up)
			}
			continue
		}
		if got != 1 {
			t.Fatalf("%s: reflect starts = %d, want 1", tc.name, got)
		}
	}
}

// execSideWork は実行の側の回りの終わりの数え。
func execSideWork(t *testing.T, s *Store, agent *AgentDeclaration, conn *ConnectorsDeclaration) *RoundWork {
	t.Helper()
	w, err := s.CountRoundWorkForSide(context.Background(), agent, conn, CycleSideExec)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// 計画の側の下書きだけが作業中の実行で、上限をその数以下へ下げて実行の側のタスクが枠を待つとき、実行の側のサイクルは終わらない。
// 下書きが終わるか上限を上げると、そのタスクは始められるものに数えられる。枠を待つものが無いときは、これまでどおり下書きを理由に続けない。
func TestCountRoundWork_ExecSideKeepsTheCycleOpenWhileATaskWaitsForTheSlotsHeldBySpecDrafts(t *testing.T) {
	t.Parallel()
	f := newSDSFixture(t)
	f.agent.MaxParallelRuns = 8
	pinMaxParallel(t, f.s, 3)
	cyc := f.cycle(t, 100)
	f.record(t, "draft", SpecDraft{})
	f.delegateIn(t, cyc) // 下書きだけを始める（作業中 1）
	// 枠を待つものが無い間は、下書きを理由に実行の側を続けない（これまでどおり）。
	if w := execSideWork(t, f.s, f.agent, f.conn); w.Active != 0 || w.Startable != 0 {
		t.Fatalf("work = %+v, want nothing active or startable on the exec side with no task waiting", *w)
	}
	f.newInProgress(t, "task", "P1", planSpec(nil))
	pinMaxParallel(t, f.s, 1)
	w := execSideWork(t, f.s, f.agent, f.conn)
	if w.Active < 1 || w.Stages.Run != 0 {
		t.Fatalf("work = %+v, want Active >= 1 (kept open) and the task not startable at the limit", *w)
	}
	pinMaxParallel(t, f.s, 2)
	if w := execSideWork(t, f.s, f.agent, f.conn); w.Stages.Run != 1 || w.Startable != 1 {
		t.Fatalf("work = %+v, want the waiting task startable after raising the limit", *w)
	}
}

// 枠を待つ反映の依頼・上げる依頼でも、計画の側の下書きだけが作業中なら、実行の側のサイクルは終わらない。
func TestCountRoundWork_ExecSideKeepsTheCycleOpenWhileAReleaseWaitsForTheSlotsHeldBySpecDrafts(t *testing.T) {
	t.Parallel()
	f := newReflFixture(t)
	other := mChallenge(t, f.s, "spec-owner")
	mexec(t, f.s, `UPDATE challenge SET status = 'classified' WHERE id = ?`, other)
	insertOpenContractRun(t, f.s, other, "ext-spec")
	mexec(t, f.s, `UPDATE contract_run SET kind = 'spec' WHERE external_run_id = 'ext-spec'`)
	pinMaxParallel(t, f.s, 1)
	w := execSideWork(t, f.s, f.agent, f.conn)
	if w.Stages.Release+w.Stages.Run < 1 {
		t.Fatalf("precondition: work = %+v, want the release or reflect counted", *w)
	}
	if w.Active < 1 {
		t.Fatalf("work = %+v, want Active >= 1 while the release waits for a slot", *w)
	}
}
