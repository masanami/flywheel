package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

// このファイルは、対話の欄の圧縮（/compact。docs/features/chat-session.md の S5）の記録を持つ。
// 圧縮 1 回は、会話の記録に 2 つの行を足す: オーナーが送った /compact の行（発言の主 owner・状態 done）と、その結果の行
// （発言の主 orchestrator。返事と同じ状態の値）。どちらも種類（chat_message.kind）は compact。結果の行は、返事の行と同じに
// 進行中（replying）から始まり、FinishChatCompact で終える。進行中の扱い・費用・終わり方の記録は返事と同じ規則を使う。
// 実行エンジンへ頼むこと・送信待ちの発言をどうするかは呼び出し元（サーバ）が決め、ここは記録の規則だけを持つ。

// ChatMessageKind は発言の種類。
type ChatMessageKind string

// ChatMessageKind の値。
const (
	// ChatKindNone は普通の発言と返事（いままでの行はすべてこれ）。
	ChatKindNone ChatMessageKind = ""
	// ChatKindCompact は圧縮（/compact）の 2 つの行。
	ChatKindCompact ChatMessageKind = "compact"
)

// ChatMessageKinds は発言の種類の閉集合を返す。
func ChatMessageKinds() []ChatMessageKind { return []ChatMessageKind{ChatKindNone, ChatKindCompact} }

// ErrChatNothingToCompact は、圧縮する会話が無い（開いている会話が無い・会話の始まりの行がまだ出ていない）ことを表す。
var ErrChatNothingToCompact = errors.New("core: there is no conversation to compact")

// chatCompactReasonMax は結果の行の本文（失敗の理由）の文字数の上限。
const chatCompactReasonMax = 1000

// ChatCompactText は、実行エンジンへ渡す圧縮の文: /compact か /compact <残してほしいこと>（前後の空白は除く）。
// オーナーの行の本文にも同じ文を使う。
func ChatCompactText(keep string) string {
	keep = strings.TrimSpace(keep)
	if keep == "" {
		return "/compact"
	}
	return "/compact " + keep
}

// ChatCompactTurn は圧縮を記録した結果。呼び出し元（サーバ）が実行エンジンへ頼むのに要る値を持つ。
type ChatCompactTurn struct {
	Engine string
	// OwnerMessageID はオーナーの /compact の行の ID。ResultMessageID は結果の行（state は replying）の ID。
	OwnerMessageID  int64
	ResultMessageID int64
	SessionID       int64
	// EngineSession は会話の識別。圧縮は始まりの行が出た会話にだけ起こるので、続きの指定（--resume）で起動する。
	EngineSession string
	Settings      ChatSettings
	// Keep は残してほしいこと（前後の空白を除いたもの。空なら添えない）。
	Keep string
}

// StartChatCompact は圧縮を記録する: オーナーの /compact の行と、進行中の結果の行を同じ書き込みで作る。
// 返事か圧縮が進行中、またはまだ読まれていない追加の指示があれば ErrChatReplying。開いている会話が無い・始まりの行が
// まだ出ていない会話なら ErrChatNothingToCompact。どちらも何も書かず、会話も作らない。会話の設定は変えない。
func (s *Store) StartChatCompact(ctx context.Context, keep string) (*ChatCompactTurn, error) {
	keep = strings.TrimSpace(keep)
	var turn *ChatCompactTurn
	err := s.chatWrite(ctx, func(tx *sql.Tx) error {
		sess, err := openChatSession(ctx, tx)
		if err != nil {
			return err
		}
		if sess == nil {
			return ErrChatNothingToCompact
		}
		if err := requireNoReply(ctx, tx, sess.ID); err != nil {
			return err
		}
		if !sess.EngineStarted {
			return ErrChatNothingToCompact
		}
		now := formatTimestamp(s.currentTime())
		res, err := tx.ExecContext(ctx, `INSERT INTO chat_message (session_id, role, body, state, created_at, ended_at, kind)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, sess.ID, string(ChatRoleOwner), ChatCompactText(keep), string(ChatStateDone), now, now, string(ChatKindCompact))
		if err != nil {
			return err
		}
		ownerID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		res, err = tx.ExecContext(ctx, `INSERT INTO chat_message (session_id, role, body, state, created_at, kind) VALUES (?, ?, '', ?, ?, ?)`,
			sess.ID, string(ChatRoleOrchestrator), string(ChatStateReplying), now, string(ChatKindCompact))
		if err != nil {
			return err
		}
		resultID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		turn = &ChatCompactTurn{Engine: sess.Engine, OwnerMessageID: ownerID, ResultMessageID: resultID, SessionID: sess.ID,
			EngineSession: sess.EngineSession, Settings: sess.Settings, Keep: keep}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return turn, nil
}

// FinishChatCompact は圧縮の結果の行を終える（FinishChatReplyWithUsage と同じ規則。実測値は記録しない）。state は
// replying 以外の 6 値。reason は結果の行の本文（失敗の理由・終わり方の文。1,000 文字まで。空なら本文は空のまま）。
// totalUSD は実行エンジンの費用の累計で、費用は累計の差。止めた圧縮は nil を渡す（費用は 0、会話の累計は変えない）。
// session_lost のときは会話も閉じる。結果の行が圧縮の行でなければ ErrValidation。
func (s *Store) FinishChatCompact(ctx context.Context, resultMessageID int64, state ChatMessageState, totalUSD *float64, reason string) error {
	var kind string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT kind FROM chat_message WHERE id = ? AND role = ?`, resultMessageID, string(ChatRoleOrchestrator)).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return classifyReadWriteErr(err)
	}
	if ChatMessageKind(kind) != ChatKindCompact {
		return ErrValidation
	}
	body := truncateChatRunes(strings.TrimSpace(reason), chatCompactReasonMax)
	return s.finishChatReply(ctx, resultMessageID, state, totalUSD, nil, &body)
}

func truncateChatRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit])
}
