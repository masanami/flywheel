package core

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func stalledBase() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) }

// 境は 24 時間ちょうど（以上）で、23 時間 59 分は停滞中ではない。時刻が無い行は停滞中にしない。
func TestNewWaitTime_StalledBoundary(t *testing.T) {
	t.Parallel()
	since := stalledBase()
	cases := []struct {
		name  string
		since *time.Time
		now   time.Time
		want  bool
	}{
		{"23h59m is not stalled", &since, since.Add(23*time.Hour + 59*time.Minute), false},
		{"24h is stalled", &since, since.Add(24 * time.Hour), true},
		{"25h is stalled", &since, since.Add(25 * time.Hour), true},
		{"no time is never stalled", nil, since.Add(100 * time.Hour), false},
	}
	for _, c := range cases {
		if got := NewWaitTime(c.since, c.now); got.Stalled != c.want {
			t.Errorf("%s: Stalled = %v, want %v", c.name, got.Stalled, c.want)
		}
	}
}

func overviewAt(t *testing.T, s *Store, now time.Time) *Overview {
	t.Helper()
	s.now = func() time.Time { return now }
	ov, err := s.GetOverviewFor(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return ov
}

// 状態を行き来した課題は、最後に待ちに入った時刻になる（状態が変わらない改訂では動かない）。境は時計を固定して前後を確かめる。
func TestOverviewWaiting_ChallengeUsesLastEntryIntoCurrentStatus(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	ctx := context.Background()
	t0 := stalledBase()

	// 計画の承認待ちに t0 で入り、t0+5h の計画の改訂（状態は変わらない）では時刻が動かない。
	plan := createAndAdvance(t, s, StatusClassified)
	s.now = func() time.Time { return t0 }
	if _, _, err := s.PlanChallenge(ctx, ChannelCLI, plan.ID, PlanInput{Body: "v1"}); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return t0.Add(5 * time.Hour) }
	if _, _, err := s.PlanChallenge(ctx, ChannelCLI, plan.ID, PlanInput{Body: "v2"}); err != nil {
		t.Fatal(err)
	}

	// 対応待ちに t1 で入り、戻って（回答）t3 でもう一度入る。最後は t3。
	hold := createAndAdvance(t, s, StatusInProgress)
	hid, _ := parseChallengeID(hold.ID)
	t1, t3 := t0.Add(1*time.Hour), t0.Add(30*time.Hour)
	s.now = func() time.Time { return t1 }
	if _, err := s.HoldChallenge(ctx, ChannelCLI, hold.ID, HoldInput{Question: "q1"}); err != nil {
		t.Fatal(err)
	}
	setChallengeStatus(t, s, hid, StatusInProgress)
	s.now = func() time.Time { return t3 }
	if _, err := s.HoldChallenge(ctx, ChannelCLI, hold.ID, HoldInput{Question: "q2"}); err != nil {
		t.Fatal(err)
	}

	ov := overviewAt(t, s, t3.Add(23*time.Hour+59*time.Minute))
	if got := ov.Waiting.Challenges[plan.ID]; got.Since == nil || !got.Since.Equal(t0) || !got.Stalled {
		t.Errorf("plan wait = %+v, want since %v stalled", got, t0)
	}
	got := ov.Waiting.Challenges[hold.ID]
	if got.Since == nil || !got.Since.Equal(t3) {
		t.Fatalf("hold wait since = %v, want %v (the last entry)", got.Since, t3)
	}
	if got.Stalled {
		t.Error("hold stalled at 23h59m, want false")
	}
	ov = overviewAt(t, s, t3.Add(24*time.Hour))
	if got := ov.Waiting.Challenges[hold.ID]; !got.Stalled {
		t.Error("hold stalled at 24h = false, want true")
	}
	if len(ov.NeedsHumanChallenges) != 2 {
		t.Errorf("needs_human challenges = %d, want 2 (件数は変えない)", len(ov.NeedsHumanChallenges))
	}
}

// 作業ログに記録の無い古い課題は、課題の updated_at で代える。
func TestOverviewWaiting_ChallengeWithoutActivityFallsBackToUpdatedAt(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusAwaitingHuman)
	cid, _ := parseChallengeID(c.ID)
	upd := stalledBase()
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM activity WHERE entity = 'challenge' AND entity_id = ?`, cid); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE challenge SET updated_at = ? WHERE id = ?`, formatTimestamp(upd), cid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ov := overviewAt(t, s, upd.Add(48*time.Hour))
	got := ov.Waiting.Challenges[c.ID]
	if got.Since == nil || !got.Since.Equal(upd) || !got.Stalled {
		t.Errorf("wait = %+v, want since %v stalled", got, upd)
	}
}

// 不可逆な操作は created_at、スロットは attention_at、merged_unapproved の食い違いは release の created_at。
// 上流の食い違い・予算の枠切れ・attention_at の無い（移行前の）スロットは時刻なしで、停滞中にしない。
func TestOverviewWaiting_OperationSlotAndDiscrepancy(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	fixedActor(t, "alice")
	c := createAndAdvance(t, s, StatusVerifying)
	cid, _ := parseChallengeID(c.ID)
	opAt := stalledBase()
	slotAt := stalledBase().Add(2 * time.Hour)
	var opID int64
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO operation (challenge_id, kind, summary, ref, state, created_at) VALUES (?, 'release', 's', 'o/r#1', 'pending', ?)`, cid, formatTimestamp(opAt))
		if err != nil {
			return err
		}
		opID, _ = res.LastInsertId()
		if _, err := tx.Exec(`INSERT INTO operation_execution (operation_id, started_at, ended_at, result, pid, host) VALUES (?, ?, ?, 'merged_unapproved', 1, 'h')`, opID, formatTimestamp(opAt), formatTimestamp(opAt)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO slot (repo, provider, path, state, attention_reason, attention_at) VALUES ('r', 'clone', '/a', 'needs_attention', 'x', ?)`, formatTimestamp(slotAt)); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO slot (repo, provider, path, state, attention_reason) VALUES ('r', 'clone', '/b', 'needs_attention', 'old')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ov := overviewAt(t, s, opAt.Add(24*time.Hour))
	op := ov.Waiting.Operations[formatOperationID(opID)]
	if op.Since == nil || !op.Since.Equal(opAt) || !op.Stalled {
		t.Errorf("operation wait = %+v", op)
	}
	if d := ov.Waiting.Discrepancies[formatOperationID(opID)]; d.Since == nil || !d.Since.Equal(opAt) || !d.Stalled {
		t.Errorf("merged_unapproved discrepancy wait = %+v", d)
	}
	if sl := ov.Waiting.Slots["SL-1"]; sl.Since == nil || !sl.Since.Equal(slotAt) || sl.Stalled {
		t.Errorf("slot with attention_at wait = %+v, want since %v not stalled (22h)", sl, slotAt)
	}
	if sl := ov.Waiting.Slots["SL-2"]; sl.Since != nil || sl.Stalled {
		t.Errorf("slot without attention_at wait = %+v, want none", sl)
	}
}

// needs_attention に入れたときに attention_at を記録し、idle へ戻すと消す。
func TestMarkSlotNeedsAttention_RecordsAttentionAt(t *testing.T) {
	t.Parallel()
	s := newStoreForTest(t)
	at := stalledBase()
	s.now = func() time.Time { return at }
	ctx := context.Background()
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO slot (repo, provider, path, state) VALUES ('r', 'clone', '/a', 'idle')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.markSlotNeedsAttention(ctx, slotRow{ID: "SL-1"}, "dirty"); err != nil {
		t.Fatal(err)
	}
	ov := overviewAt(t, s, at.Add(time.Hour))
	if len(ov.NeedsHumanSlots) != 1 || ov.NeedsHumanSlots[0].AttentionAt == nil || !ov.NeedsHumanSlots[0].AttentionAt.Equal(at) {
		t.Fatalf("slots = %+v, want attention_at %v", ov.NeedsHumanSlots, at)
	}
	if _, err := s.ClearSlot(ctx, "SL-1"); err != nil {
		t.Fatal(err)
	}
	var v sql.NullString
	_ = s.db.Read(ctx, func(tx *sql.Tx) error { return tx.QueryRow(`SELECT attention_at FROM slot WHERE id = 1`).Scan(&v) })
	if v.Valid {
		t.Errorf("attention_at after clear = %q, want NULL", v.String)
	}
}
