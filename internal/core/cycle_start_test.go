package core

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core/coretest"
)

// 区切り S4b: 操作が成立した後に、サイクルを始めるかの判定（CheckCycleStart）と、閉じた一覧。

func startAgent(autoCycle bool) *AgentDeclaration {
	return &AgentDeclaration{AutoCycle: autoCycle}
}

func checkStart(t *testing.T, s *Store, agent *AgentDeclaration) CycleStartReason {
	t.Helper()
	r, err := s.CheckCycleStart(context.Background(), agent, CycleSideNone)
	if err != nil {
		t.Fatalf("CheckCycleStart: %v", err)
	}
	return r
}

// AC-74: 走っておらず、いま始められるものが 1 件以上 → 始めてよい。
func TestCheckCycleStart_IdleWithWorkIsReady(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	mustCreateChallenge(t, s, "work")
	if got := checkStart(t, s, startAgent(true)); got != CycleStartStarted {
		t.Fatalf("got %q, want started", got)
	}
}

// AC-80: 生きている排他があれば already_running。
func TestCheckCycleStart_LiveLockIsAlreadyRunning(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	mustCreateChallenge(t, s, "work")
	id := seedCycle(t, s, statusBase, nil, "")
	seedLock(t, s, id, statusBase)
	s.now = func() time.Time { return statusBase.Add(10 * time.Second) }
	if got := checkStart(t, s, startAgent(true)); got != CycleStartAlreadyRunning {
		t.Fatalf("got %q, want already_running", got)
	}
}

// AC-94: heartbeat が回収の時間を過ぎた排他は、走っていない扱い。
func TestCheckCycleStart_StaleLockCountsAsNotRunning(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	mustCreateChallenge(t, s, "work")
	id := seedCycle(t, s, statusBase, nil, "")
	seedLock(t, s, id, statusBase)
	s.now = func() time.Time { return statusBase.Add(301 * time.Second) }
	if got := checkStart(t, s, startAgent(true)); got != CycleStartStarted {
		t.Fatalf("got %q, want started", got)
	}
}

// AC-82・AC-83: いま始められるものが 0 件なら no_work。
func TestCheckCycleStart_NoWork(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	if got := checkStart(t, s, startAgent(true)); got != CycleStartNoWork {
		t.Fatalf("got %q, want no_work", got)
	}
	if got := checkStart(t, s, nil); got != CycleStartNoWork {
		t.Fatalf("agent nil: got %q, want no_work", got)
	}
}

// AC-86・AC-87: auto_cycle が偽なら disabled（始められるものがあっても）。
func TestCheckCycleStart_AutoCycleFalseIsDisabled(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	mustCreateChallenge(t, s, "work")
	if got := checkStart(t, s, startAgent(false)); got != CycleStartDisabled {
		t.Fatalf("got %q, want disabled", got)
	}
}

// AC-105: 学びの段だけに対象が残っているときは no_work（「進められるもの」の多めの数えを使わない）。
func TestCheckCycleStart_OnlyLearnWorkIsNoWork(t *testing.T) {
	t.Parallel()
	f := newRoundsFixture(t)
	f.seedLearnAndImprove(t)
	all, err := f.s.CountCycleWork(context.Background(), f.agent, f.conn)
	if err != nil || all.Stages.Learn == 0 {
		t.Fatalf("precondition: CountCycleWork learn = %+v err=%v", all, err)
	}
	f.agent.AutoCycle = true
	if got := checkStart(t, f.s, f.agent); got != CycleStartNoWork {
		t.Fatalf("got %q, want no_work", got)
	}
}

// trigger と理由の閉じた一覧（internal/view/closedsets.go が写す）。
func TestCycleStartClosedSets(t *testing.T) {
	t.Parallel()
	if got, want := CycleTriggerValues(), []string{"manual", "ui", "approve", "reject", "answer", "budget", "ingest", "continue", "withdraw"}; !reflect.DeepEqual(got, want) {
		t.Errorf("triggers = %v", got)
	}
	var reasons []string
	for _, r := range CycleStartReasonValues() {
		reasons = append(reasons, string(r))
	}
	if want := []string{"started", "already_running", "no_work", "disabled", "unavailable"}; !reflect.DeepEqual(reasons, want) {
		t.Errorf("reasons = %v", reasons)
	}
}

// 新しい trigger の値の周は、個別の操作の周として数えない（最後の周の表示に入る）。
func TestReadCycleStatus_NewTriggersAreNotIndividualOperations(t *testing.T) {
	t.Parallel()
	for _, trig := range CycleTriggerValues() {
		s := newStoreForTest(t)
		end := statusBase.Add(time.Minute)
		seedCycleTrigger(t, s, trig, statusBase, &end, CycleResultCompleted)
		got, err := s.ReadCycleStatus(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got.LastStartedAt == nil || got.LastResult == nil {
			t.Errorf("trigger %q was excluded as an individual operation: %+v", trig, got)
		}
	}
}

// 承認の後に release だけを流すかの判定: auto_cycle が偽・connectors.json あり・走っていない・承認した課題に承認済みで未実行の release あり、
// のすべてで、その課題の ID を返す。承認した課題でない課題の release では流さない。対象は課題の ID でも不可逆操作の ID でも引ける。
func TestCheckReleaseOnlyStart(t *testing.T) {
	cases := []struct {
		name       string
		autoCycle  bool
		connectors bool
		release    bool
		running    bool
		target     string // "self"（承認した課題）・"op"（その release の OP-ID）・"other"（release の無い別の課題）・そのほかは値のまま
		want       bool
	}{
		{"auto_cycle false with an approved release", false, true, true, false, "self", true},
		{"the approved operation ID resolves to its challenge", false, true, true, false, "op", true},
		{"another challenge's release is not run", false, true, true, false, "other", false},
		{"a malformed target runs nothing", false, true, true, false, "X-1", false},
		{"an unknown operation runs nothing", false, true, true, false, "OP-999", false},
		{"auto_cycle true leaves it to the cycle", true, true, true, false, "self", false},
		{"no approved release", false, true, false, false, "self", false},
		{"no connectors.json", false, false, true, false, "self", false},
		{"a held exclusive lock does not stop it (flywheel run holds it without a release phase)", false, true, true, true, "self", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStoreForTest(t)
			fixedActor(t, "alice")
			c := createAndAdvance(t, s, StatusDone)
			other := createAndAdvance(t, s, StatusDone)
			var opID int64
			if tc.release {
				opID = coretest.InsertApprovedRelease(t, s.workspace, int(mustParseChallengeID(t, c.ID)), relRef, relHead, execTS(0))
			}
			if tc.connectors {
				if err := os.WriteFile(filepath.Join(s.Workspace(), ".flywheel", "connectors.json"), []byte(j2TestConnectorsJSON), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.running {
				if _, err := s.beginCyclePinned(context.Background(), BeginCycleInput{Trigger: "cron", BudgetUSD: 10, Exclusive: true}); err != nil {
					t.Fatal(err)
				}
			}
			target := tc.target
			switch target {
			case "self":
				target = c.ID
			case "op":
				target = formatOperationID(opID)
			case "other":
				target = other.ID
			}
			want := ""
			if tc.want {
				want = c.ID
			}
			got, err := s.CheckReleaseOnlyStart(context.Background(), startAgent(tc.autoCycle), target)
			if err != nil || got != want {
				t.Fatalf("CheckReleaseOnlyStart(%q) = %q, %v, want %q", target, got, err, want)
			}
		})
	}
}
