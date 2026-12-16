package core

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// StalledAfter は「停滞中」の境（あなた待ちがこの時間以上続いている）。停滞中の判定の唯一の置き場で、画面は表示だけにする。
const StalledAfter = 24 * time.Hour

// WaitTime は横断の待ちの 1 行の「待ち始めた時刻」と「停滞中か」。Since が nil（時刻を出せない種類・記録が無い行）の行は停滞中にしない。
type WaitTime struct {
	Since   *time.Time
	Stalled bool
}

// NewWaitTime は since と現在時刻 now から WaitTime を作る。now - since が StalledAfter 以上なら停滞中（ちょうど 24 時間は停滞中）。
func NewWaitTime(since *time.Time, now time.Time) WaitTime {
	if since == nil {
		return WaitTime{}
	}
	return WaitTime{Since: since, Stalled: now.Sub(*since) >= StalledAfter}
}

// OverviewWaiting は Overview の横断の待ちの各行の待ち始めた時刻。キーは行の識別（課題・分類・食い違い・予算は課題の ID、
// 食い違い（merged_unapproved）は release の操作の ID（1 つの課題に複数の要素があるため）、不可逆な操作は操作の ID、スロットはスロットの ID）。載っていない行は時刻なし。
//
// 時刻を出せない種類（Since が nil）: 上流の変更・閉じ・消えなどの食い違い（読むたびに取り込み元の情報から導いており、見つけた時刻の記録が無い）、
// 予算の枠切れ（使った額から読むたびに導いており、尽きた時刻の記録が無い）、移行 0058 より前から needs_attention のスロット。
type OverviewWaiting struct {
	Challenges    map[string]WaitTime
	Operations    map[string]WaitTime
	Triage        map[string]WaitTime
	Discrepancies map[string]WaitTime
	Slots         map[string]WaitTime
	// HaltedCycles のキーはサイクルの ID（待ち始めはサイクルの終わった時刻）。
	HaltedCycles map[string]WaitTime
}

// challengeWaitingSince は課題 c が、いまの状態へ入った最後の時刻。作業ログ（entity=challenge）の状態遷移のうち after の status が
// いまの状態と同じ最後の記録の at（差し戻し・保留の重なりでも最後に入った時刻）。記録が無い古い課題は updated_at で代える。
func challengeWaitingSince(ctx context.Context, tx *sql.Tx, c Challenge) (*time.Time, error) {
	cid, ok := parseChallengeID(c.ID)
	if !ok {
		return nil, nil
	}
	var at string
	err := tx.QueryRowContext(ctx,
		`SELECT at FROM activity WHERE entity = 'challenge' AND entity_id = ? AND json_extract(after, '$.status') = ? ORDER BY id DESC LIMIT 1`,
		cid, string(c.Status)).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		t := c.UpdatedAt
		return &t, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := parseTimestamp(at)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// challengeLastActivityAt は課題の作業ログの最後の記録の at（無ければ課題の updated_at）。分類（triage）の待ち始めの近似。
func challengeLastActivityAt(ctx context.Context, tx *sql.Tx, c Challenge) (*time.Time, error) {
	cid, ok := parseChallengeID(c.ID)
	if !ok {
		return nil, nil
	}
	var at string
	err := tx.QueryRowContext(ctx,
		`SELECT at FROM activity WHERE entity = 'challenge' AND entity_id = ? ORDER BY id DESC LIMIT 1`, cid).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		t := c.UpdatedAt
		return &t, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := parseTimestamp(at)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// operationCreatedAt は操作 id の created_at（無ければ nil）。
func operationCreatedAt(ctx context.Context, tx *sql.Tx, id string) (*time.Time, error) {
	n, ok := parseOperationID(id)
	if !ok {
		return nil, nil
	}
	var at string
	err := tx.QueryRowContext(ctx, `SELECT created_at FROM operation WHERE id = ?`, n).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t, err := parseTimestamp(at)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// buildOverviewWaiting は Overview の各待ちの行の待ち始めた時刻と停滞中の判定を、tx の中で組み立てる。
func buildOverviewWaiting(ctx context.Context, tx *sql.Tx, ov *Overview, now time.Time, agentSince map[string]*time.Time) (OverviewWaiting, error) {
	w := OverviewWaiting{
		Challenges: map[string]WaitTime{}, Operations: map[string]WaitTime{}, Triage: map[string]WaitTime{},
		Discrepancies: map[string]WaitTime{}, Slots: map[string]WaitTime{}, HaltedCycles: map[string]WaitTime{},
	}
	for _, c := range ov.NeedsHumanChallenges {
		since := agentSince[c.ID]
		if since == nil {
			var err error
			since, err = challengeWaitingSince(ctx, tx, c)
			if err != nil {
				return w, err
			}
		}
		w.Challenges[c.ID] = NewWaitTime(since, now)
	}
	for _, op := range ov.NeedsHumanOperations {
		t := op.CreatedAt
		w.Operations[op.ID] = NewWaitTime(&t, now)
	}
	for _, it := range ov.NeedsHumanTriage {
		cid, ok := parseChallengeID(it.ChallengeID)
		if !ok {
			continue
		}
		c, err := loadChallenge(ctx, tx, cid)
		if err != nil {
			return w, err
		}
		if c == nil {
			continue
		}
		since, err := challengeLastActivityAt(ctx, tx, *c)
		if err != nil {
			return w, err
		}
		w.Triage[it.ChallengeID] = NewWaitTime(since, now)
	}
	for _, d := range ov.Discrepancies {
		if d.OperationID == "" {
			continue // 上流の食い違いは見つけた時刻の記録が無い（時刻なし）
		}
		since, err := operationCreatedAt(ctx, tx, d.OperationID)
		if err != nil {
			return w, err
		}
		w.Discrepancies[d.OperationID] = NewWaitTime(since, now)
	}
	for _, sl := range ov.NeedsHumanSlots {
		w.Slots[sl.SlotID] = NewWaitTime(sl.AttentionAt, now)
	}
	for _, h := range ov.NeedsHumanHaltedCycles {
		t := h.EndedAt
		w.HaltedCycles[h.CycleID] = NewWaitTime(&t, now)
	}
	return w, nil
}
