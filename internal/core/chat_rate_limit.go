package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"
)

// 残す枠の種類。5 時間の枠（session）と週の枠（weekly_all）だけで、Codex の追加の枠などは残さない。
const (
	chatRateLimitSession   = "session"
	chatRateLimitWeeklyAll = "weekly_all"
)

var chatStoredRateLimitKinds = []string{chatRateLimitSession, chatRateLimitWeeklyAll}

func isStoredChatRateLimitKind(kind string) bool {
	return kind == chatRateLimitSession || kind == chatRateLimitWeeklyAll
}

// RecordChatRateLimits は、実行エンジン engine の取り直しで返った枠のうち残す枠（session・weekly_all）だけを 1 つの
// 書き込みで置き換え、置き換えた後に残してある値を返す。ほかの種類の枠は無視する。返らなかった枠と、残してある値より
// 古い取得時刻の枠は置き換えない（同じ時刻は置き換える）。リセット時刻が返らなかった枠（ResetsAt がゼロ）は空として残す。
// 残す枠が 1 つも無ければ書き込みを始めない。engine が claude・codex 以外、残す枠の割合が 0〜100 の外、取得時刻がゼロの
// ときは ErrValidation で、何も書かない。
func (s *Store) RecordChatRateLimits(ctx context.Context, engine string, limits []ChatRateLimit) ([]ChatRateLimit, error) {
	if engine != "claude" && engine != "codex" {
		return nil, ErrValidation
	}
	var keep []ChatRateLimit
	for _, l := range limits {
		if !isStoredChatRateLimitKind(l.Kind) {
			continue
		}
		if l.MeasuredAt.IsZero() || math.IsNaN(l.UsedPercent) || l.UsedPercent < 0 || l.UsedPercent > 100 {
			return nil, fmt.Errorf("%w: invalid rate limit %q", ErrValidation, l.Kind)
		}
		keep = append(keep, l)
	}
	if len(keep) == 0 {
		return s.ChatRateLimits(ctx, engine)
	}
	var out []ChatRateLimit
	err := s.chatWrite(ctx, func(tx *sql.Tx) error {
		for _, l := range keep {
			var resets any
			if !l.ResetsAt.IsZero() {
				resets = formatTimestamp(l.ResetsAt)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO chat_rate_limit (engine, kind, used_percent, resets_at, measured_at) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(engine, kind) DO UPDATE SET used_percent = excluded.used_percent, resets_at = excluded.resets_at, measured_at = excluded.measured_at
				WHERE excluded.measured_at >= chat_rate_limit.measured_at`,
				engine, l.Kind, l.UsedPercent, resets, formatTimestamp(l.MeasuredAt)); err != nil {
				return err
			}
		}
		var err error
		out, err = readChatRateLimits(ctx, tx, engine)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ChatRateLimits は、実行エンジン engine について残してある枠の値を session → weekly_all の順で返す。無ければ空のスライス。
func (s *Store) ChatRateLimits(ctx context.Context, engine string) ([]ChatRateLimit, error) {
	var out []ChatRateLimit
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = readChatRateLimits(ctx, tx, engine)
		return err
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return out, nil
}

func readChatRateLimits(ctx context.Context, tx *sql.Tx, engine string) ([]ChatRateLimit, error) {
	out := []ChatRateLimit{}
	for _, kind := range chatStoredRateLimitKinds {
		var (
			l      ChatRateLimit
			resets sql.NullString
			at     string
		)
		err := tx.QueryRowContext(ctx, `SELECT used_percent, resets_at, measured_at FROM chat_rate_limit WHERE engine = ? AND kind = ?`, engine, kind).
			Scan(&l.UsedPercent, &resets, &at)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		l.Kind = kind
		if resets.Valid {
			t, err := parseTimestamp(resets.String)
			if err != nil {
				return nil, err
			}
			l.ResetsAt = t
		}
		var err2 error
		if l.MeasuredAt, err2 = parseTimestamp(at); err2 != nil {
			return nil, err2
		}
		out = append(out, l)
	}
	return out, nil
}

// MergeChatRateLimits は、残してある枠の値 stored と今回返った枠 returned を合わせる。session と weekly_all は取得時刻の
// 新しいほう（同じなら残してある側）。その後ろに、今回返ったそのほかの枠（Codex の追加の枠）を返った順で並べる。
func MergeChatRateLimits(stored, returned []ChatRateLimit) []ChatRateLimit {
	out := []ChatRateLimit{}
	for _, kind := range chatStoredRateLimitKinds {
		var pick *ChatRateLimit
		for i := range stored {
			if stored[i].Kind == kind {
				pick = &stored[i]
				break
			}
		}
		for i := range returned {
			if returned[i].Kind != kind {
				continue
			}
			if pick == nil || returned[i].MeasuredAt.Truncate(time.Millisecond).After(pick.MeasuredAt.Truncate(time.Millisecond)) {
				pick = &returned[i]
			}
			break
		}
		if pick != nil {
			out = append(out, *pick)
		}
	}
	for _, l := range returned {
		if !isStoredChatRateLimitKind(l.Kind) {
			out = append(out, l)
		}
	}
	return out
}
