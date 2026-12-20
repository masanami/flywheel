package core

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// このファイルは、対話の欄で返事が進行中の間に送った発言（追加の指示。flywheel#1475）の記録を持つ。
// 追加の指示は、読まれるまで chat_addition の行で持ち（queued は flywheel が持っている、sent は実行エンジンへ
// 渡した）、読まれたら（進行中の返事の途中・次の返事として）オーナーの発言の行（chat_message）になる。
// 失敗・停止で返事が終わったら、渡していない分は送らずに止め、渡した分は読まれたか分からない発言にする（送り直さない）。
// どの追加の指示を実行エンジンへ渡すか・渡した結果をどう写すかは呼び出し元（サーバ）が決め、ここは状態だけを守る。

// ChatDelivery はオーナーの発言がどう読まれたか。
type ChatDelivery string

// ChatDelivery の値。
const (
	// ChatDeliveryNone は、返事を始めた発言（いままでの発言はすべてこれ）。
	ChatDeliveryNone ChatDelivery = ""
	// ChatDeliverySteered は、進行中の返事の途中で読まれた追加の指示。
	ChatDeliverySteered ChatDelivery = "steered"
	// ChatDeliveryNext は、前の返事の後に、次の返事として読まれた追加の指示（その返事の行が後に続く）。
	ChatDeliveryNext ChatDelivery = "next"
	// ChatDeliveryDropped は、前の返事が失敗・停止で終わったので、実行エンジンへ渡さなかった追加の指示。
	ChatDeliveryDropped ChatDelivery = "dropped"
	// ChatDeliveryUnknown は、実行エンジンへ渡したが、読まれたかを確かめられないまま終わった追加の指示（送り直さない）。
	ChatDeliveryUnknown ChatDelivery = "unknown"
)

// ChatDeliveries は ChatDelivery の閉集合を返す。
func ChatDeliveries() []ChatDelivery {
	return []ChatDelivery{ChatDeliveryNone, ChatDeliverySteered, ChatDeliveryNext, ChatDeliveryDropped, ChatDeliveryUnknown}
}

// ChatAdditionState は、まだ読まれていない追加の指示の状態。
type ChatAdditionState string

// ChatAdditionState の値。
const (
	// ChatAdditionQueued は flywheel が持っている（実行エンジンへ渡していない。取り消せる）。
	ChatAdditionQueued ChatAdditionState = "queued"
	// ChatAdditionSent は実行エンジンへ渡した（取り消せない）。
	ChatAdditionSent ChatAdditionState = "sent"
)

// ChatAdditionStates は ChatAdditionState の閉集合を返す。
func ChatAdditionStates() []ChatAdditionState {
	return []ChatAdditionState{ChatAdditionQueued, ChatAdditionSent}
}

// ErrChatNotReplying は、返事が進行中でも、まだ読まれていない追加の指示も無いので、追加の指示として受けないことを
// 表す（呼び出し元は、ふつうの発言として送り直す）。
var ErrChatNotReplying = errors.New("core: no chat reply is in progress")

// ErrChatAdditionNotQueued は、取り消そうとした追加の指示が、もう実行エンジンへ渡してあることを表す。
var ErrChatAdditionNotQueued = errors.New("core: the additional chat instruction was already handed to the engine")

// ChatPendingAddition は、まだ読まれていない追加の指示 1 つ。
type ChatPendingAddition struct {
	ID   int64
	Body string
	// Ref は実行エンジンへ渡す識別（小文字の UUID）。
	Ref       string
	State     ChatAdditionState
	Viewing   *ChatViewing
	CreatedAt time.Time
}

// ChatAdditionTicket は AddChatAddition の結果。
type ChatAdditionTicket struct {
	ID        int64
	Ref       string
	SessionID int64
	// EngineSession は会話の識別（呼び出し元が、動いているプロセスの会話と同じかを確かめる）。
	EngineSession string
	// Viewing は core が題名を引いた「いま見ているもの」（無ければ nil）。
	Viewing *ChatViewing
}

// AddChatAddition は、返事が進行中（か、まだ読まれていない追加の指示がある）ときのオーナーの発言を、追加の指示
// （queued）として記録する。開いている会話が無い・返事が進行中でなく追加の指示も無いときは ErrChatNotReplying で、
// 何も書かない。発言が空なら ErrValidation。viewing の扱いは PostChatMessageWithEngine と同じ。設定（モデル・effort）は
// 受けない（追加の指示で会話の設定を変えない）。
func (s *Store) AddChatAddition(ctx context.Context, text string, viewing *ChatViewing) (*ChatAdditionTicket, error) {
	if strings.TrimSpace(text) == "" {
		return nil, ErrValidation
	}
	var out *ChatAdditionTicket
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		sess, err := openChatSession(ctx, tx)
		if err != nil {
			return err
		}
		if sess == nil {
			return ErrChatNotReplying
		}
		if err := requireNoReply(ctx, tx, sess.ID); err == nil {
			return ErrChatNotReplying
		} else if !errors.Is(err, ErrChatReplying) {
			return err
		}
		resolved, err := resolveChatViewing(ctx, tx, viewing)
		if err != nil {
			return err
		}
		var vc, vt, vtitle any
		if resolved != nil {
			vc, vt, vtitle = nullIfEmpty(resolved.ChallengeID), nullIfEmpty(resolved.TaskID), nullIfEmpty(resolved.Title)
		}
		ref, err := newLowercaseUUIDv4()
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO chat_addition (session_id, ref, body, state, viewing_challenge_id, viewing_task_id, viewing_title, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, sess.ID, ref, text, string(ChatAdditionQueued), vc, vt, vtitle, formatTimestamp(s.currentTime()))
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		out = &ChatAdditionTicket{ID: id, Ref: ref, SessionID: sess.ID, EngineSession: sess.EngineSession, Viewing: resolved}
		return nil
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return out, nil
}

// MarkChatAdditionSent は、追加の指示を実行エンジンへ渡す前に sent にする（queued のときだけ。ほかは何もしない）。
// 渡す前に変えるのは、渡した後・記録の前に返事が終わっても、渡していない（送らずに止めた）と見せないため。
func (s *Store) MarkChatAdditionSent(ctx context.Context, ref string) error {
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE chat_addition SET state = ? WHERE ref = ? AND state = ?`,
			string(ChatAdditionSent), ref, string(ChatAdditionQueued))
		return err
	})
}

// RequeueChatAddition は、実行エンジンが受け取らなかった（渡していないことが確かな）追加の指示を queued に戻す
// （sent のときだけ。ほかは何もしない）。
func (s *Store) RequeueChatAddition(ctx context.Context, ref string) error {
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE chat_addition SET state = ? WHERE ref = ? AND state = ?`,
			string(ChatAdditionQueued), ref, string(ChatAdditionSent))
		return err
	})
}

// ConsumeChatAddition は、まだ読まれていない追加の指示 ref を、delivery（steered か unknown）のオーナーの発言の行に
// する。行を作ったかを返す（もう読まれた・止めた・取り消した ref では偽で、何も変えない）。
func (s *Store) ConsumeChatAddition(ctx context.Context, ref string, delivery ChatDelivery) (bool, error) {
	if delivery != ChatDeliverySteered && delivery != ChatDeliveryUnknown {
		return false, ErrValidation
	}
	var done bool
	err := s.chatWrite(ctx, func(tx *sql.Tx) error {
		a, err := chatAdditionByRef(ctx, tx, ref)
		if err != nil || a == nil {
			return err
		}
		if _, err := moveChatAddition(ctx, tx, a, delivery, formatTimestamp(s.currentTime())); err != nil {
			return err
		}
		done = true
		return nil
	})
	return done, err
}

// StartChatReplyForAddition は、まだ読まれていない追加の指示 ref から次の返事を始める: 追加の指示を next の
// オーナーの発言の行にし、返事の行（replying）を作る。実行エンジンが前の返事の後に自分で次の返事を始めたとき
// （渡した追加の指示を、次の返事として読んだ）に使う。返事が進行中なら ErrChatReplying、ref が無ければ
// ErrNotFound で、何も書かない。返す ChatTurn の Text は追加の指示の文で、設定は会話の設定のまま変えない。
func (s *Store) StartChatReplyForAddition(ctx context.Context, ref string) (*ChatTurn, error) {
	var turn *ChatTurn
	err := s.chatWrite(ctx, func(tx *sql.Tx) error {
		a, err := chatAdditionByRef(ctx, tx, ref)
		if err != nil {
			return err
		}
		if a == nil {
			return ErrNotFound
		}
		turn, err = startChatReplyForAddition(ctx, tx, a, formatTimestamp(s.currentTime()), false)
		return err
	})
	return turn, err
}

// StartNextQueuedChatReply は、返事が進行中でなく、実行エンジンへ渡した追加の指示も無いときに、flywheel が持って
// いる追加の指示（queued）のうち最も古いものから次の返事を始める（StartChatReplyForAddition と同じ形）。始める
// ものが無ければ nil。前の返事が正常に終わった後に、呼び出し元が 1 件ずつ送るために使う。
func (s *Store) StartNextQueuedChatReply(ctx context.Context) (*ChatTurn, error) {
	var turn *ChatTurn
	err := s.chatWrite(ctx, func(tx *sql.Tx) error {
		sess, err := openChatSession(ctx, tx)
		if err != nil || sess == nil {
			return err
		}
		if err := requireNoReplyRow(ctx, tx, sess.ID); err != nil {
			if errors.Is(err, ErrChatReplying) {
				return nil
			}
			return err
		}
		pending, err := readChatAdditions(ctx, tx, sess.ID)
		if err != nil || len(pending) == 0 {
			return err
		}
		for _, a := range pending {
			if a.State == ChatAdditionSent {
				return nil // 実行エンジンが先に読む分がある
			}
		}
		turn, err = startChatReplyForAddition(ctx, tx, &pending[0], formatTimestamp(s.currentTime()), true)
		return err
	})
	return turn, err
}

// CancelChatAddition は、flywheel が持っている追加の指示（queued）を取り消す（行を消す。発言の記録に残さない）。
// 無い識別は ErrNotFound、実行エンジンへ渡した後は ErrChatAdditionNotQueued で、何も変えない。
func (s *Store) CancelChatAddition(ctx context.Context, id int64) error {
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		var state string
		err := tx.QueryRowContext(ctx, `SELECT a.state FROM chat_addition a JOIN chat_session s ON s.id = a.session_id
			WHERE a.id = ? AND s.closed_at IS NULL`, id).Scan(&state)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if ChatAdditionState(state) != ChatAdditionQueued {
			return ErrChatAdditionNotQueued
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM chat_addition WHERE id = ?`, id)
		return err
	})
}

// SettleSentChatAdditions は、実行エンジンへ渡した追加の指示（sent）を、読まれたか分からない発言にする。返事の
// 合間にプロセスが終わったとき（渡した分は、もう読まれない）に使う。flywheel が持っている分（queued）は変えない。
func (s *Store) SettleSentChatAdditions(ctx context.Context) error {
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		return settleChatAdditions(ctx, tx, 0, formatTimestamp(s.currentTime()), true)
	})
}

// SettleChatAdditions は、まだ読まれていない追加の指示をすべて発言の行にする（flywheel が持っている分は送らずに
// 止めた発言、渡した分は読まれたか分からない発言）。オーナーが止めたときに、返事の終わりと止めるのが重なっても、
// 持っている分を後から送らないために使う。
func (s *Store) SettleChatAdditions(ctx context.Context) error {
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		return settleChatAdditions(ctx, tx, 0, formatTimestamp(s.currentTime()), false)
	})
}

// PendingChatAdditions は、開いている会話のまだ読まれていない追加の指示の数を、flywheel が持っている分（queued）と
// 実行エンジンへ渡した分（sent）に分けて返す（何も書かない）。
func (s *Store) PendingChatAdditions(ctx context.Context) (queued, sent int, err error) {
	err = s.db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(a.state = ?), 0), COALESCE(SUM(a.state = ?), 0)
			FROM chat_addition a JOIN chat_session s ON s.id = a.session_id WHERE s.closed_at IS NULL`,
			string(ChatAdditionQueued), string(ChatAdditionSent)).Scan(&queued, &sent)
	})
	return queued, sent, classifyReadWriteErr(err)
}

// settleChatAdditions は、まだ読まれていない追加の指示を発言の行にする: queued は dropped、sent は unknown
// （sentOnly なら sent だけ）。sessionID が 0 ならすべての会話の分。
func settleChatAdditions(ctx context.Context, tx *sql.Tx, sessionID int64, now string, sentOnly bool) error {
	q := `SELECT ` + chatAdditionColumns + ` FROM chat_addition WHERE (? = 0 OR session_id = ?) ORDER BY id`
	var all []ChatPendingAddition
	var sessions []int64
	if err := forEachRow(ctx, tx, q, []any{sessionID, sessionID}, func(rows *sql.Rows) error {
		a, sid, err := scanChatAddition(rows)
		if err != nil {
			return err
		}
		all, sessions = append(all, a), append(sessions, sid)
		return nil
	}); err != nil {
		return err
	}
	for i := range all {
		a := &all[i]
		delivery := ChatDeliveryUnknown
		if a.State == ChatAdditionQueued {
			if sentOnly {
				continue
			}
			delivery = ChatDeliveryDropped
		}
		if _, err := insertAdditionMessage(ctx, tx, sessions[i], a, delivery, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_addition WHERE id = ?`, a.ID); err != nil {
			return err
		}
	}
	return nil
}

func hasChatAdditions(ctx context.Context, tx *sql.Tx, sessionID int64) (bool, error) {
	var found bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM chat_addition WHERE session_id = ?)`, sessionID).Scan(&found)
	return found, err
}

const chatAdditionColumns = `id, session_id, ref, body, state, viewing_challenge_id, viewing_task_id, viewing_title, created_at`

func scanChatAddition(rows interface{ Scan(...any) error }) (ChatPendingAddition, int64, error) {
	var (
		a              ChatPendingAddition
		sessionID      int64
		state, created string
		vc, vt, vtitle sql.NullString
	)
	if err := rows.Scan(&a.ID, &sessionID, &a.Ref, &a.Body, &state, &vc, &vt, &vtitle, &created); err != nil {
		return a, 0, err
	}
	a.State = ChatAdditionState(state)
	if vc.Valid || vt.Valid || vtitle.Valid {
		a.Viewing = &ChatViewing{ChallengeID: vc.String, TaskID: vt.String, Title: vtitle.String}
	}
	var err error
	a.CreatedAt, err = parseTimestamp(created)
	return a, sessionID, err
}

func readChatAdditions(ctx context.Context, tx *sql.Tx, sessionID int64) ([]ChatPendingAddition, error) {
	out := []ChatPendingAddition{}
	err := forEachRow(ctx, tx, `SELECT `+chatAdditionColumns+` FROM chat_addition WHERE session_id = ? ORDER BY id`, []any{sessionID}, func(rows *sql.Rows) error {
		a, _, err := scanChatAddition(rows)
		if err != nil {
			return err
		}
		out = append(out, a)
		return nil
	})
	return out, err
}

// chatAdditionByRef は開いている会話の追加の指示 ref を返す。無ければ nil。
func chatAdditionByRef(ctx context.Context, tx *sql.Tx, ref string) (*ChatPendingAddition, error) {
	row := tx.QueryRowContext(ctx, `SELECT a.id, a.session_id, a.ref, a.body, a.state, a.viewing_challenge_id, a.viewing_task_id, a.viewing_title, a.created_at
		FROM chat_addition a JOIN chat_session s ON s.id = a.session_id WHERE a.ref = ? AND s.closed_at IS NULL`, ref)
	a, _, err := scanChatAddition(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// moveChatAddition は追加の指示を delivery のオーナーの発言の行にして、chat_addition の行を消す。発言の行の ID を返す。
func moveChatAddition(ctx context.Context, tx *sql.Tx, a *ChatPendingAddition, delivery ChatDelivery, now string) (int64, error) {
	var sessionID int64
	if err := tx.QueryRowContext(ctx, `SELECT session_id FROM chat_addition WHERE id = ?`, a.ID).Scan(&sessionID); err != nil {
		return 0, err
	}
	id, err := insertAdditionMessage(ctx, tx, sessionID, a, delivery, now)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM chat_addition WHERE id = ?`, a.ID)
	return id, err
}

func insertAdditionMessage(ctx context.Context, tx *sql.Tx, sessionID int64, a *ChatPendingAddition, delivery ChatDelivery, now string) (int64, error) {
	var vc, vt, vtitle any
	if a.Viewing != nil {
		vc, vt, vtitle = nullIfEmpty(a.Viewing.ChallengeID), nullIfEmpty(a.Viewing.TaskID), nullIfEmpty(a.Viewing.Title)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO chat_message (session_id, role, body, state, viewing_challenge_id, viewing_task_id, viewing_title, created_at, ended_at, delivery)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, sessionID, string(ChatRoleOwner), a.Body, string(ChatStateDone), vc, vt, vtitle, now, now, string(delivery))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// startChatReplyForAddition は追加の指示 a を next の発言の行にし、返事の行を作る。返事が進行中なら ErrChatReplying。
// withFlywheel が真なら、まだ渡していない flywheel の文を、発言の行を作る前に同じ書き込みの中で読んで ChatTurn.FlywheelTexts に
// 入れる（flywheel が持っていた追加の指示を送るとき。実行エンジンが自分で読んだ追加の指示の返事では、渡していない）。
func startChatReplyForAddition(ctx context.Context, tx *sql.Tx, a *ChatPendingAddition, now string, withFlywheel bool) (*ChatTurn, error) {
	sess, err := openChatSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, ErrNotFound
	}
	if err := requireNoReplyRow(ctx, tx, sess.ID); err != nil {
		return nil, err
	}
	var flywheelTexts []string
	if withFlywheel {
		if flywheelTexts, err = unsentFlywheelTexts(ctx, tx, sess.ID, sess.EngineStarted); err != nil {
			return nil, err
		}
	}
	ownerID, err := moveChatAddition(ctx, tx, a, ChatDeliveryNext, now)
	if err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO chat_message (session_id, role, body, state, created_at) VALUES (?, ?, '', ?, ?)`,
		sess.ID, string(ChatRoleOrchestrator), string(ChatStateReplying), now)
	if err != nil {
		return nil, err
	}
	replyID, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	// タスクの題名は発言の行に残さないので、実行エンジンへ渡すために引き直す（引けなければ残した分だけ渡す）。
	viewing := a.Viewing
	if viewing != nil {
		if resolved, err := resolveChatViewing(ctx, tx, viewing); err == nil && resolved != nil {
			viewing = resolved
		}
	}
	return &ChatTurn{
		Engine: sess.Engine, OwnerMessageID: ownerID, ReplyMessageID: replyID, SessionID: sess.ID,
		EngineSession: sess.EngineSession, Resume: sess.EngineStarted, Settings: sess.Settings, Viewing: viewing, Text: a.Body, FlywheelTexts: flywheelTexts,
	}, nil
}
