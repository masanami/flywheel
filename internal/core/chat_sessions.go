package core

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// このファイルは会話の一覧と、閉じた会話の続き（docs/features/chat-session.md「閉じた会話の一覧と、続き」）の
// core の口を持つ。全文のファイルの有無は core では分からないので、呼び出し元が確かめる関数を渡す。

// ChatFirstMessageLimit は、会話の一覧に出す最初の発言の先頭の長さ（文字数）。
const ChatFirstMessageLimit = 80

// ChatSessionNameLimit は会話の名前の長さの上限（前後の空白を除いた Unicode のコードポイントの数）。
const ChatSessionNameLimit = 60

// NormalizeChatSessionName は会話の名前を検査し、前後の空白（全角を含む）を除いた値を返す。空なら名前を無くす（空の文字列を返す）。
// 途中の改行・上限（ChatSessionNameLimit）を超える長さ・不正な UTF-8 は ErrValidation。
func NormalizeChatSessionName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) || strings.ContainsAny(name, "\r\n\u0085\u2028\u2029") || utf8.RuneCountInString(name) > ChatSessionNameLimit {
		return "", ErrValidation
	}
	return name, nil
}

// SetChatSessionName は engineSession の会話（開いている会話にも閉じた会話にも使える）の名前を変える。名前は
// NormalizeChatSessionName で検査し、空なら名前を無くす。無い識別は ErrNotFound。断るときは何も変えない。
// 返事が進行中でも受け、プロセスと返事には触らない。
func (s *Store) SetChatSessionName(ctx context.Context, engineSession, name string) error {
	name, err := NormalizeChatSessionName(name)
	if err != nil {
		return err
	}
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE chat_session SET name = ? WHERE engine_session = ?`, name, engineSession)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// NameNewChatSession は、まだ記録が無いいまの会話（開いている会話が無い状態）に名前を付ける。開いている会話が無ければ、
// engine（claude か codex）の会話の記録を作って名前を付ける（engine_started は偽。発言の行は作らず、実行エンジンは起動しない。
// 形は RecordChatFlywheelMessage が会話を作るときと同じ）。有無の確かめと作成は 1 つの書き込みの中で行う。
// 前後の空白を除いて空なら、何も作らずに成功する。開いている会話がすでにあれば ErrConflict で断り、何も変えない。
// 名前の検査は NormalizeChatSessionName（誤りは ErrValidation。engine が不正でも ErrValidation）。
func (s *Store) NameNewChatSession(ctx context.Context, name, engine string) error {
	name, err := NormalizeChatSessionName(name)
	if err != nil {
		return err
	}
	if engine != "claude" && engine != "codex" {
		return ErrValidation
	}
	if name == "" {
		return nil
	}
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		sess, err := openChatSession(ctx, tx)
		if err != nil {
			return err
		}
		if sess != nil {
			return ErrConflict
		}
		id, err := newLowercaseUUIDv4()
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO chat_session (engine_session, engine_started, started_at, engine, name) VALUES (?, 0, ?, ?, ?)`,
			id, formatTimestamp(s.currentTime()), engine, name)
		return err
	})
}

// ChatSessionChallenge は会話に紐づいた課題。
type ChatSessionChallenge struct {
	ChallengeID string
	Title       string
	// Status は課題のいまの状態（ほかの口の課題の状態と同じ値）。
	Status Status
}

// ChatSessionSummary は会話の一覧の要素。
type ChatSessionSummary struct {
	Engine      string
	CostUnknown bool
	// EngineSession は会話の識別。
	EngineSession string
	StartedAt     time.Time
	ClosedAt      *time.Time
	// Name はオーナーが付けた会話の名前（無ければ空の文字列）。FirstMessage は名前があっても変えない。
	Name string
	// FirstMessage は最初のオーナーの発言の先頭（空白の並びは 1 つの空白にし、ChatFirstMessageLimit 文字で切る）。
	FirstMessage string
	// CostUSD は会話の発言の費用の合計。
	CostUSD float64
	// Challenges は紐づいた課題（紐づいた順。無ければ空のスライス）。
	Challenges []ChatSessionChallenge
	Open       bool
	// TranscriptAvailable は全文のファイルが見つかるか。
	TranscriptAvailable bool
	// LastMessageAt は最後のオーナーの発言（role が owner の行）の時刻。無ければ nil。
	LastMessageAt *time.Time

	lastOwnerMessageID int64
}

func chatFirstMessageHead(body string) string {
	return cutRunes(strings.Join(strings.Fields(body), " "), ChatFirstMessageLimit)
}

// ListChatSessions は会話の一覧を返す（無ければ空のスライス）。並びは、開いている会話を先頭に、ほかは最後のオーナーの
// 発言の新しい順（時刻が同じなら、後に記録した発言の会話が上）。オーナーの発言が無い閉じた会話は返さない（読むたびに
// 決め、記録は変えない）。課題は、完了と取り下げ以外を先に、それぞれの中は紐づいた順。
// transcriptAvailable は会話の識別ごとに全文のファイルが見つかるかを返す関数で、読み取りの後に呼ぶ。
// nil なら、どの会話も TranscriptAvailable は偽。
func (s *Store) ListChatSessions(ctx context.Context, transcriptAvailable func(engineSession string) bool) ([]ChatSessionSummary, error) {
	out := []ChatSessionSummary{}
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		index := map[int64]int{}
		if err := forEachRow(ctx, tx, `SELECT s.id, s.engine_session, s.started_at, s.closed_at, s.engine, s.cost_unknown, s.name,
				COALESCE((SELECT body FROM chat_message WHERE session_id = s.id AND role = ? ORDER BY id LIMIT 1), ''),
				COALESCE((SELECT SUM(cost_usd) FROM chat_message WHERE session_id = s.id), 0),
				(SELECT created_at FROM chat_message WHERE session_id = s.id AND role = ? ORDER BY id DESC LIMIT 1),
				COALESCE((SELECT MAX(id) FROM chat_message WHERE session_id = s.id AND role = ?), 0)
			FROM chat_session s ORDER BY s.id DESC`, []any{string(ChatRoleOwner), string(ChatRoleOwner), string(ChatRoleOwner)}, func(rows *sql.Rows) error {
			var (
				id             int64
				sum            ChatSessionSummary
				started, first string
				closed, last   sql.NullString
				micros         int64
			)
			if err := rows.Scan(&id, &sum.EngineSession, &started, &closed, &sum.Engine, &sum.CostUnknown, &sum.Name, &first, &micros, &last, &sum.lastOwnerMessageID); err != nil {
				return err
			}
			var err error
			if last.Valid {
				t, err := parseTimestamp(last.String)
				if err != nil {
					return err
				}
				sum.LastMessageAt = &t
			}
			if sum.StartedAt, err = parseTimestamp(started); err != nil {
				return err
			}
			if closed.Valid {
				t, err := parseTimestamp(closed.String)
				if err != nil {
					return err
				}
				sum.ClosedAt = &t
			}
			sum.Open = !closed.Valid
			if !sum.Open && sum.LastMessageAt == nil {
				return nil // オーナーの発言が無い閉じた会話は一覧に出さない（記録は残す）
			}
			sum.FirstMessage, sum.CostUSD, sum.Challenges = chatFirstMessageHead(first), microsToUSD(micros), []ChatSessionChallenge{}
			index[id] = len(out)
			out = append(out, sum)
			return nil
		}); err != nil {
			return err
		}
		return forEachRow(ctx, tx, `SELECT l.session_id, c.id, c.title, c.status FROM chat_link l JOIN challenge c ON c.id = l.challenge_id ORDER BY l.id`,
			nil, func(rows *sql.Rows) error {
				var sessionID, challengeID int64
				var title, status string
				if err := rows.Scan(&sessionID, &challengeID, &title, &status); err != nil {
					return err
				}
				if i, ok := index[sessionID]; ok {
					out[i].Challenges = append(out[i].Challenges, ChatSessionChallenge{ChallengeID: formatChallengeID(challengeID), Title: title, Status: Status(status)})
				}
				return nil
			})
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	for i := range out {
		// 完了と取り下げ以外を先に（それぞれの中は紐づいた順のまま）。
		slices.SortStableFunc(out[i].Challenges, func(a, b ChatSessionChallenge) int {
			return chatChallengeClosed(a.Status) - chatChallengeClosed(b.Status)
		})
	}
	slices.SortStableFunc(out, func(a, b ChatSessionSummary) int {
		if a.Open != b.Open {
			if a.Open {
				return -1
			}
			return 1
		}
		if a.Open || a.LastMessageAt == nil || b.LastMessageAt == nil {
			return 0
		}
		if c := b.LastMessageAt.Compare(*a.LastMessageAt); c != 0 {
			return c
		}
		return cmp.Compare(b.lastOwnerMessageID, a.lastOwnerMessageID)
	})
	if transcriptAvailable != nil {
		for i := range out {
			out[i].TranscriptAvailable = transcriptAvailable(out[i].EngineSession)
		}
	}
	return out, nil
}

func chatChallengeClosed(st Status) int {
	if st == StatusDone || st == StatusWithdrawn {
		return 1
	}
	return 0
}

// ChatSessionExists は、会話の識別の会話がストアにあるか（閉じた会話・一覧に出ない会話を含む）を返す。
func (s *Store) ChatSessionExists(ctx context.Context, engineSession string) (bool, error) {
	var n int
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_session WHERE engine_session = ?`, engineSession).Scan(&n)
	})
	if err != nil {
		return false, classifyReadWriteErr(err)
	}
	return n > 0, nil
}

func forEachRow(ctx context.Context, tx *sql.Tx, query string, args []any, fn func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ResumeChatSession は閉じた会話を開いた会話にする（いまの開いている会話は閉じる）。判定の順は、無い識別は
// ErrNotFound、すでに開いている会話は何もせず成功（返事が進行中でも）、それ以外でいまの会話の返事が進行中なら
// ErrChatReplying、それ以外で全文のファイルが見つからなければ ErrChatTranscriptUnavailable。断るときは何も変えない。
//
// transcriptAvailable は、engineSession の全文のファイルが見つかるか。ファイルを調べるのは遅いことがあり、書き込みの
// ロックを握ったまま調べないよう、呼び出し元が書き込みの前に調べた結果を渡す（上の判定の順のうち、使うのは最後だけ）。
func (s *Store) ResumeChatSession(ctx context.Context, engineSession string, transcriptAvailable bool) error {
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		var (
			targetID int64
			closed   sql.NullString
		)
		err := tx.QueryRowContext(ctx, `SELECT id, closed_at FROM chat_session WHERE engine_session = ?`, engineSession).Scan(&targetID, &closed)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !closed.Valid {
			return nil
		}
		current, err := openChatSession(ctx, tx)
		if err != nil {
			return err
		}
		if current != nil {
			if err := requireNoReply(ctx, tx, current.ID); err != nil {
				return err
			}
		}
		if !transcriptAvailable {
			return ErrChatTranscriptUnavailable
		}
		if current != nil {
			if err := closeChatSession(ctx, tx, current.ID, formatTimestamp(s.currentTime())); err != nil {
				return err
			}
		}
		return requireOneRow(tx.ExecContext(ctx, `UPDATE chat_session SET closed_at = NULL WHERE id = ?`, targetID))
	})
}

// requireNoReply は会話に進行中の返事も、まだ読まれていない追加の指示（chat_addition）も無いことを確かめる。
// あれば ErrChatReplying（追加の指示が残る間に次の返事を始めると、指示の順が崩れるため）。
func requireNoReply(ctx context.Context, tx *sql.Tx, sessionID int64) error {
	if err := requireNoReplyRow(ctx, tx, sessionID); err != nil {
		return err
	}
	pending, err := hasChatAdditions(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	if pending {
		return ErrChatReplying
	}
	return nil
}

// requireNoReplyRow は会話に進行中の返事の行が無いことだけを確かめる。あれば ErrChatReplying。
func requireNoReplyRow(ctx context.Context, tx *sql.Tx, sessionID int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_message WHERE session_id = ? AND state = ?`, sessionID, string(ChatStateReplying)).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrChatReplying
	}
	return nil
}

// closeChatSession は開いている会話を閉じる（閉じている会話は変えない）。
func closeChatSession(ctx context.Context, tx *sql.Tx, sessionID int64, at string) error {
	_, err := tx.ExecContext(ctx, `UPDATE chat_session SET closed_at = ? WHERE id = ? AND closed_at IS NULL`, at, sessionID)
	return err
}
