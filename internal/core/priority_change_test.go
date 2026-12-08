package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 分類した後の課題の優先度を変える（flywheel#1726）。

func changePriorityForTest(s *Store, id string, version int, priority string, att Attestation) (*Challenge, error) {
	return s.ChangePriority(context.Background(), PriorityChangeRequest{ChallengeID: id, ExpectedVersion: version, Priority: priority}, att)
}

func priorityLogCount(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*) FROM activity WHERE action = 'priority'`).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// 分類済み以降の終わっていない課題は、どの状態でも優先度を変えられ、版が 1 進み、作業ログに前後の値が残る。
func TestChangePriority_ChangesNonTerminalClassifiedChallengesAndLogsBeforeAfter(t *testing.T) {
	t.Parallel()
	for _, st := range []Status{StatusClassified, StatusAwaitingPlanApproval, StatusInProgress, StatusVerifying, StatusAwaitingCompletionApproval, StatusAwaitingHuman} {
		t.Run(string(st), func(t *testing.T) {
			t.Parallel()
			s := newStoreForTest(t)
			fixedActor(t, "alice")
			c := createAndAdvance(t, s, st)
			setPriorityForTest(t, s, c.ID, "P4")
			pre, err := s.PreparePriorityChange(context.Background(), c.ID, "P3")
			if err != nil {
				t.Fatalf("PreparePriorityChange() error = %v", err)
			}
			if pre.Priority == nil || *pre.Priority != PriorityP4 || pre.To != PriorityP3 {
				t.Fatalf("preview = %+v", pre)
			}
			got, err := changePriorityForTest(s, c.ID, pre.Version, "P3", ttyAttestationForTest(t, c.ID))
			if err != nil {
				t.Fatalf("ChangePriority() error = %v", err)
			}
			if got.Status != st || got.Priority == nil || *got.Priority != PriorityP3 || got.Version != pre.Version+1 {
				t.Fatalf("challenge = status %s priority %v version %d", got.Status, got.Priority, got.Version)
			}
			acts := activitiesFor(t, s, c.ID)
			last := acts[len(acts)-1]
			if last.Action != "priority" || last.Channel != "cli" || last.Verification != "tty_confirm" || last.Actor != "alice" {
				t.Fatalf("activity = %+v", last)
			}
			if string(last.Before) != `{"priority":"P4"}` {
				t.Errorf("before = %s", last.Before)
			}
			for _, want := range []string{`"priority":"P3"`, `"version":`} {
				if !strings.Contains(string(last.After), want) {
					t.Errorf("after = %s, want %s", last.After, want)
				}
			}
		})
	}
}

// 優先度の無い分類済の課題（古い記録）も変えられ、before は null で載る。
func TestChangePriority_FromNoPriorityRecordsNullBefore(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	c := createAndAdvance(t, s, StatusClassified)
	if _, err := changePriorityForTest(s, c.ID, c.Version, "P1", ttyAttestationForTest(t, c.ID)); err != nil {
		t.Fatal(err)
	}
	acts := activitiesFor(t, s, c.ID)
	if b := string(acts[len(acts)-1].Before); b != `{"priority":null}` {
		t.Errorf("before = %s", b)
	}
}

// 対話で受けた変更は、会話の識別と発言の要旨を作業ログに残す。
func TestChangePriority_RelayedRecordsEvidence(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	c := createAndAdvance(t, s, StatusClassified)
	setPriorityForTest(t, s, c.ID, "P4")
	att, err := Verify(ChannelCLI, &fakeVerifier{method: VerificationRelayed, actor: "alice", evidence: RelayEvidence{Session: "sess-1", Quote: "P3 に上げて"}}, "s", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := changePriorityForTest(s, c.ID, c.Version, "P3", att); err != nil {
		t.Fatal(err)
	}
	acts := activitiesFor(t, s, c.ID)
	last := acts[len(acts)-1]
	if last.Verification != "relayed" || !strings.Contains(string(last.After), `"relay_session":"sess-1"`) || !strings.Contains(string(last.After), `"relay_quote":"P3 に上げて"`) {
		t.Errorf("activity = %+v after=%s", last, last.After)
	}
}

// 同じ値への変更は何も書かずに成功する（版も作業ログも変えない）。
func TestChangePriority_SameValueWritesNothing(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	c := createAndAdvance(t, s, StatusClassified)
	setPriorityForTest(t, s, c.ID, "P2")
	got, err := changePriorityForTest(s, c.ID, c.Version, "P2", ttyAttestationForTest(t, c.ID))
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != c.Version || priorityLogCount(t, s) != 0 {
		t.Errorf("version = %d (want %d), logs = %d", got.Version, c.Version, priorityLogCount(t, s))
	}
}

// 断る場合: 未分類（classify を使う）・終わった課題・閉集合外の値・古い版・画面の経路。どれも何も書かない。
func TestChangePriority_Rejections(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	unclassified := createAndAdvance(t, s, StatusUnclassified)
	done := createAndAdvance(t, s, StatusDone)
	withdrawn := createAndAdvance(t, s, StatusWithdrawn)
	ok := createAndAdvance(t, s, StatusClassified)
	setPriorityForTest(t, s, ok.ID, "P4")

	if _, err := s.PreparePriorityChange(context.Background(), unclassified.ID, "P1"); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("prepare unclassified: err = %v, want ErrInvalidTransition", err)
	}
	if _, err := changePriorityForTest(s, unclassified.ID, unclassified.Version, "P1", ttyAttestationForTest(t, unclassified.ID)); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("unclassified: err = %v, want ErrInvalidTransition", err)
	}
	for _, c := range []*Challenge{done, withdrawn} {
		if _, err := s.PreparePriorityChange(context.Background(), c.ID, "P1"); !errors.Is(err, ErrTerminalState) {
			t.Errorf("prepare %s: err = %v, want ErrTerminalState", c.Status, err)
		}
		if _, err := changePriorityForTest(s, c.ID, c.Version, "P1", ttyAttestationForTest(t, c.ID)); !errors.Is(err, ErrTerminalState) {
			t.Errorf("%s: err = %v, want ErrTerminalState", c.Status, err)
		}
	}
	for _, v := range []string{"P5", "", "p3"} {
		if _, err := s.PreparePriorityChange(context.Background(), ok.ID, v); !errors.Is(err, ErrValidation) {
			t.Errorf("prepare %q: err = %v, want ErrValidation", v, err)
		}
		if _, err := changePriorityForTest(s, ok.ID, ok.Version, v, ttyAttestationForTest(t, ok.ID)); !errors.Is(err, ErrValidation) {
			t.Errorf("%q: err = %v, want ErrValidation", v, err)
		}
	}
	if _, err := s.PreparePriorityChange(context.Background(), "C-999", "P1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("prepare missing: err = %v, want ErrNotFound", err)
	}
	if _, err := changePriorityForTest(s, ok.ID, ok.Version+1, "P3", ttyAttestationForTest(t, ok.ID)); !errors.Is(err, ErrConflict) {
		t.Errorf("stale version: err = %v, want ErrConflict", err)
	}
	// 別の課題向けに成立した本人確認は使えない。
	if _, err := changePriorityForTest(s, ok.ID, ok.Version, "P3", ttyAttestationForTest(t, done.ID)); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("other target: err = %v, want ErrVerificationRejected", err)
	}
	// 画面（経路 ui・本人確認なし）からは受けない。
	ui, err := Verify(ChannelUI, &fakeVerifier{method: VerificationNone, actor: "alice"}, "s", ok.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := changePriorityForTest(s, ok.ID, ok.Version, "P3", ui); !errors.Is(err, ErrVerificationRejected) {
		t.Errorf("ui: err = %v, want ErrVerificationRejected", err)
	}
	if n := priorityLogCount(t, s); n != 0 {
		t.Errorf("priority logs = %d, want 0", n)
	}
	d, err := s.GetChallenge(context.Background(), ok.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Version != ok.Version || d.Priority == nil || *d.Priority != PriorityP4 {
		t.Errorf("challenge changed: version %d priority %v", d.Version, d.Priority)
	}
}

// 走っているサイクルは、P4 の課題を計画しない。回りの途中で P3 へ上げると、次の回りで手の操作なしに計画する。
func TestChangePriority_RunningCycleAdvancesRaisedChallengeInTheNextRound(t *testing.T) {
	t.Parallel()
	f := newCycleFixture(t)
	idea := f.classified(t, "t-idea", "P4")
	other := f.classified(t, "t-other", "P1")

	var raised atomic.Bool
	var calls []string
	inv := &cycleFakeInvoker{handle: func(c cycleCall) JudgmentLaunchOutput {
		if c.Judgment != JudgmentJ2 {
			return JudgmentLaunchOutput{Result: RunResultErrored}
		}
		if strings.Contains(c.Text, "タイトル: t-idea") {
			calls = append(calls, "idea")
			return succeeded(j2OutputFor(false, nil))
		}
		calls = append(calls, "other")
		// 1 回目の回りの計画の段の途中（対象を選んだ後）で、オーナーが優先度を上げる。
		if !raised.Swap(true) {
			d, err := f.s.GetChallenge(context.Background(), idea.ID)
			if err != nil {
				t.Errorf("GetChallenge: %v", err)
			} else if _, err := changePriorityForTest(f.s, idea.ID, d.Version, "P3", ttyAttestationForTest(t, idea.ID)); err != nil {
				t.Errorf("ChangePriority: %v", err)
			}
		}
		return succeeded(j2OutputFor(false, nil))
	}}
	f.agent.CyclePollIntervalSec = 1
	in := f.input(inv)
	in.Side = CycleSidePlan
	in.Wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	res := f.run(t, in)

	if strings.Join(calls, " ") != "other idea" {
		t.Errorf("J2 calls = %v, want other (round 1, idea still P4) then idea (next round)", calls)
	}
	if res.Cycle.Rounds < 2 {
		t.Errorf("rounds = %d, want >= 2", res.Cycle.Rounds)
	}
	for _, id := range []string{idea.ID, other.ID} {
		if got := f.status(t, id); got != StatusAwaitingPlanApproval {
			t.Errorf("%s = %s, want awaiting_plan_approval", id, got)
		}
	}
}
