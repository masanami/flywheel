package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// このファイルは画面の対話の欄（docs/features/core-redesign-s4d.md S4d-1）の会話・発言の core の口を持つ。
// 会話（chat_session）と発言（chat_message）の正本はストアで、実行エンジンの側の会話のファイルには頼らない。
// 実行エンジンの起動（チャットの実行）は internal/invoker が実装する ChatConversationInvoker の仕事で、ここは記録の規則だけを持つ。

// ErrChatReplying は返事が進行中（state が replying の発言がある）のとき、次の発言を受けないことを表す。
var ErrChatReplying = errors.New("core: a chat reply is still in progress")

// 印の環境変数の名前（欄から起動された実行エンジンの環境に入れる）。名前はここだけが持つ。
const (
	// ChatEnvSession の値は、会話の識別（ChatSession.EngineSession）。
	ChatEnvSession = "FLYWHEEL_CHAT_SESSION"
	// ChatEnvMessage と ChatEnvTools は、いまは付けない過去の印の名前。親の環境に残っていても、
	// 起動するプロセスへ引き継がないために持つ。
	ChatEnvMessage = "FLYWHEEL_CHAT_MESSAGE"
	ChatEnvTools   = "FLYWHEEL_CHAT_TOOLS"
)

// ChatSessionMarkEnv は会話ごとに起動する実行エンジンの環境に足す印を返す。印は会話の識別だけ
// （起動したまま続けるプロセスの環境は起動のときに決まり、発言ごとに変えられないため）。
func ChatSessionMarkEnv(engineSession string) []string {
	return []string{ChatEnvSession + "=" + engineSession}
}

// ChatRole は発言の主。
type ChatRole string

// ChatRole の 3 値。flywheel は、flywheel（サーバー）が決まった形で欄に出した文（実行エンジンの返事ではない。
// RecordChatFlywheelMessage）。
const (
	ChatRoleOwner        ChatRole = "owner"
	ChatRoleOrchestrator ChatRole = "orchestrator"
	ChatRoleFlywheel     ChatRole = "flywheel"
)

// ChatMessageState は発言の状態。オーナーの発言は done。オーケストレーターの返事は replying から始まり、
// 終わり方に応じてほかの 6 値のいずれかで終わる。
type ChatMessageState string

// ChatMessageState の 7 値。
const (
	ChatStateReplying    ChatMessageState = "replying"
	ChatStateDone        ChatMessageState = "done"
	ChatStateStopped     ChatMessageState = "stopped"
	ChatStateLimit       ChatMessageState = "limit"
	ChatStateRateLimited ChatMessageState = "rate_limited"
	ChatStateSessionLost ChatMessageState = "session_lost"
	ChatStateFailed      ChatMessageState = "failed"
)

// chatEndStates は返事の終わり方になれる状態（replying 以外の 6 値）。
var chatEndStates = []ChatMessageState{
	ChatStateDone, ChatStateStopped, ChatStateLimit, ChatStateRateLimited, ChatStateSessionLost, ChatStateFailed,
}

// ChatMessageStates は発言の状態の閉集合（7 値）を返す。
func ChatMessageStates() []ChatMessageState {
	return append([]ChatMessageState{ChatStateReplying}, chatEndStates...)
}

// ChatEndStates は返事の終わり方になれる状態（replying 以外の 6 値）を返す。
func ChatEndStates() []ChatMessageState { return append([]ChatMessageState(nil), chatEndStates...) }

func isChatEndState(st ChatMessageState) bool {
	for _, v := range chatEndStates {
		if v == st {
			return true
		}
	}
	return false
}

// ChatViewing はオーナーが発言を送ったときに欄が見せていたもの（課題・タスク・題名）。何も見ていなければ nil。
// PostChatMessageWithEngine が受けるのは ChallengeID と TaskID だけで、題名は core が引く（呼び出し元が付けた Title・
// TaskTitle は使わない）。Title は課題の題名で、発言の行に残る。TaskTitle はタスクの題名で、発言の行には残さず、
// 実行エンジンへの入力のために ChatTurn.Viewing だけに入る。
type ChatViewing struct {
	ChallengeID string
	TaskID      string
	Title       string
	TaskTitle   string
}

func (v *ChatViewing) empty() bool {
	return v == nil || (v.ChallengeID == "" && v.TaskID == "" && v.Title == "")
}

// ChatSession は会話。
type ChatSession struct {
	Engine      string
	CostUnknown bool
	ID          int64
	// EngineSession は flywheel が決めた会話の識別（小文字の UUID）。
	EngineSession string
	// EngineStarted は実行エンジンの出力に会話の始まりの行が現れたか。真なら次は続きの指定で起動する。
	EngineStarted bool
	Settings      ChatSettings
	// Usage は会話に残した値。3 項目とも取れていなければ nil。
	Usage     *ChatSessionUsage
	StartedAt time.Time
	ClosedAt  *time.Time
}

// ChatMessage は会話の中の発言 1 つ。
type ChatMessage struct {
	ID        int64
	SessionID int64
	Role      ChatRole
	Body      string
	State     ChatMessageState
	CostUSD   float64
	Viewing   *ChatViewing
	// Delivery はオーナーの発言がどう読まれたか（返事を始めた発言は空。chat_addition.go）。返事の行では常に空。
	Delivery ChatDelivery
	// Kind は発言の種類（普通の発言と返事は空。圧縮〔/compact〕の 2 行は ChatKindCompact。chat_compact.go）。
	Kind ChatMessageKind
	// Activity は道具の一覧（使い始めた順）。Prompts は返事に結び付いた確認（記録した順）。どちらも無ければ空のスライス。
	Activity  []ChatActivity
	Prompts   []ChatPrompt
	CreatedAt time.Time
	EndedAt   *time.Time
}

// Chat は、いまの会話（開いている会話）。会話が無ければ Session は nil で、Messages は空。
type Chat struct {
	Session  *ChatSession
	Messages []ChatMessage
	// CostUSD は会話の発言の費用の合計。
	CostUSD float64
	// Replying は返事が進行中か。
	Replying bool
	// Additions は、返事が進行中の間に送って、まだ読まれていない追加の指示（送った順。無ければ空のスライス）。
	Additions []ChatPendingAddition
}

// ChatTurn は発言を記録した結果。呼び出し元（サーバ）が実行エンジンを起動するのに要る値を持つ。
type ChatTurn struct {
	Engine string
	// OwnerMessageID はオーナーの発言の ID。ReplyMessageID は作った返事の行（state は replying）の ID。
	OwnerMessageID int64
	ReplyMessageID int64
	SessionID      int64
	// EngineSession は会話の識別。Resume が真なら続きの指定で、偽なら新しい会話の指定で起動する。
	EngineSession string
	Resume        bool
	// NewSession は、この発言で会話を作ったか。
	NewSession bool
	Settings   ChatSettings
	// Viewing は core が題名を引いた「いま見ているもの」（無ければ nil）。ChatUtterance.Viewing へそのまま渡す。
	Viewing *ChatViewing
	// FlywheelTexts は、前のオーナーの発言より後に記録した flywheel の文（記録した順。まだ実行エンジンへ渡していない分）。
	// ChatUtterance.FlywheelTexts へそのまま渡す。PostChatMessageWithEngine だけが入れる。
	FlywheelTexts []string
	// Text は、追加の指示から始めた返事（StartChatReplyForAddition・StartNextQueuedChatReply）の発言の文。
	// PostChatMessageWithEngine では空（発言の文は呼び出し元が持っている）。
	Text string

	// before は、この発言が書き換える前の会話の設定（CancelChatTurn が戻す）。beforeSet は、
	// PostChatMessageWithEngine が before を読んだか（読んでいない ChatTurn は取り消せない）。
	before    chatSessionSettingsRow
	beforeSet bool
}

// chatSessionSettingsRow は、発言のたびに書き換える会話の行の列の値（次の発言の設定だけ）。
type chatSessionSettingsRow struct {
	model, effort string
}

// CurrentChatEngine returns the provider of the open conversation, without
// loading its messages. Empty means there is no open conversation.
func (s *Store) CurrentChatEngine(ctx context.Context) (string, error) {
	var engine string
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT engine FROM chat_session WHERE closed_at IS NULL`).Scan(&engine)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return engine, classifyReadWriteErr(err)
}

// ReadChat はいまの会話を読む。
func (s *Store) ReadChat(ctx context.Context) (*Chat, error) {
	var out *Chat
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = readChat(ctx, tx)
		return err
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return out, nil
}

func readChat(ctx context.Context, tx *sql.Tx) (*Chat, error) {
	sess, err := openChatSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	chat := &Chat{Messages: []ChatMessage{}, Additions: []ChatPendingAddition{}}
	if sess == nil {
		return chat, nil
	}
	chat.Session = sess
	if chat.Additions, err = readChatAdditions(ctx, tx, sess.ID); err != nil {
		return nil, err
	}
	prompts, err := sessionChatPrompts(ctx, tx, sess.ID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, session_id, role, body, state, cost_usd, viewing_challenge_id, viewing_task_id, viewing_title, activity, created_at, ended_at, delivery, kind
		FROM chat_message WHERE session_id = ? ORDER BY id`, sess.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var total int64
	for rows.Next() {
		var (
			m                     ChatMessage
			role, state           string
			micros                int64
			vc, vt, vtitle, ended sql.NullString
			activity, created     string
			delivery, kind        string
		)
		if err := rows.Scan(&m.ID, &m.SessionID, &role, &m.Body, &state, &micros, &vc, &vt, &vtitle, &activity, &created, &ended, &delivery, &kind); err != nil {
			return nil, err
		}
		m.Role, m.State, m.Delivery, m.Kind = ChatRole(role), ChatMessageState(state), ChatDelivery(delivery), ChatMessageKind(kind)
		m.CostUSD = microsToUSD(micros)
		total += micros
		if vc.Valid || vt.Valid || vtitle.Valid {
			m.Viewing = &ChatViewing{ChallengeID: vc.String, TaskID: vt.String, Title: vtitle.String}
		}
		if m.Activity, err = parseChatActivity(m.ID, activity); err != nil {
			return nil, err
		}
		if m.Prompts = prompts[m.ID]; m.Prompts == nil {
			m.Prompts = []ChatPrompt{}
		}
		if m.CreatedAt, err = parseTimestamp(created); err != nil {
			return nil, err
		}
		if ended.Valid {
			t, err := parseTimestamp(ended.String)
			if err != nil {
				return nil, err
			}
			m.EndedAt = &t
		}
		if m.State == ChatStateReplying {
			chat.Replying = true
		}
		chat.Messages = append(chat.Messages, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	chat.CostUSD = microsToUSD(total)
	return chat, nil
}

// openChatSession は開いている会話（closed_at が NULL）を返す。無ければ nil。
func openChatSession(ctx context.Context, tx *sql.Tx) (*ChatSession, error) {
	var (
		sess      ChatSession
		started   int
		startedAt string
		closedAt  sql.NullString
	)
	err := tx.QueryRowContext(ctx, `SELECT id, engine_session, engine_started, started_at, closed_at, model, effort, engine, cost_unknown FROM chat_session WHERE closed_at IS NULL`).
		Scan(&sess.ID, &sess.EngineSession, &started, &startedAt, &closedAt, &sess.Settings.Model, &sess.Settings.Effort, &sess.Engine, &sess.CostUnknown)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sess.EngineStarted = started != 0
	if sess.StartedAt, err = parseTimestamp(startedAt); err != nil {
		return nil, err
	}
	if sess.Usage, err = readChatSessionUsage(ctx, tx, sess.ID); err != nil {
		return nil, err
	}
	return &sess, nil
}

// readChatSessionUsage は会話に残した値を読む。取得時刻が空の項目は取れていないものとして nil にし、
// 3 項目とも取れていなければ nil を返す。
func readChatSessionUsage(ctx context.Context, tx *sql.Tx, sessionID int64) (*ChatSessionUsage, error) {
	var (
		model, effort                string
		tokens, window               int64
		modelAt, effortAt, contextAt string
	)
	if err := tx.QueryRowContext(ctx, `SELECT actual_model, actual_effort, context_input_tokens, context_window, usage_measured_at, actual_effort_measured_at, context_measured_at FROM chat_session WHERE id = ?`, sessionID).
		Scan(&model, &effort, &tokens, &window, &modelAt, &effortAt, &contextAt); err != nil {
		return nil, err
	}
	var u ChatSessionUsage
	var err error
	if u.Model, err = measuredText(model, modelAt); err != nil {
		return nil, err
	}
	if u.Effort, err = measuredText(effort, effortAt); err != nil {
		return nil, err
	}
	if contextAt != "" {
		at, err := parseTimestamp(contextAt)
		if err != nil {
			return nil, err
		}
		u.Context = &ChatMeasuredContext{InputTokens: tokens, ContextWindow: window, MeasuredAt: at}
	}
	if u.Model == nil && u.Effort == nil && u.Context == nil {
		return nil, nil
	}
	return &u, nil
}

func measuredText(value, at string) (*ChatMeasuredText, error) {
	if at == "" {
		return nil, nil
	}
	t, err := parseTimestamp(at)
	if err != nil {
		return nil, err
	}
	return &ChatMeasuredText{Value: value, MeasuredAt: t}, nil
}

// PostChatMessageWithEngine はオーナーの発言を記録し、返事の行（state は replying）を作って返す。開いている会話が無ければ
// 会話を作り、会話の識別（UUID）を決める。実行エンジン（engine は claude か codex）を選ぶのは会話を作るときだけ。
// 返事が進行中か、まだ読まれていない追加の指示があれば ErrChatReplying で
// 断り、何も書かない（呼び出し元は、追加の指示として受ける。AddChatAddition）。
// 発言が空（空白だけを含む）なら ErrValidation。
//
// viewing は識別（課題・タスク）だけを使い、同じ書き込みトランザクションの中で検査して題名を引く。引けない識別
// （存在しない課題・存在しないタスク・形の誤り・その課題に属さないタスク・課題の無いタスクだけ）は ErrValidation で
// 断り、何も書かない。settings は発言と同じトランザクションで次の発言の設定を記録する（nil のときは既存の設定を保持する）。
func (s *Store) PostChatMessageWithEngine(ctx context.Context, text string, viewing *ChatViewing, settings *ChatSettings, engine string) (*ChatTurn, error) {
	if engine != "claude" && engine != "codex" {
		return nil, ErrValidation
	}
	if strings.TrimSpace(text) == "" {
		return nil, ErrValidation
	}
	var turn *ChatTurn
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		now := formatTimestamp(s.currentTime())
		sess, err := openChatSession(ctx, tx)
		if err != nil {
			return err
		}
		t := &ChatTurn{}
		if sess == nil {
			id, err := newLowercaseUUIDv4()
			if err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO chat_session (engine_session, engine_started, started_at, engine) VALUES (?, 0, ?, ?)`, id, now, engine)
			if err != nil {
				return err
			}
			sid, err := res.LastInsertId()
			if err != nil {
				return err
			}
			sess = &ChatSession{ID: sid, EngineSession: id, Engine: engine}
			t.NewSession = true
		} else {
			if err := requireNoReply(ctx, tx, sess.ID); err != nil {
				return err
			}
		}
		if settings != nil && !settings.validForEngine(sess.Engine) {
			return ErrValidation
		}
		flywheelTexts, err := unsentFlywheelTexts(ctx, tx, sess.ID, sess.EngineStarted)
		if err != nil {
			return err
		}
		var vc, vt, vtitle any
		resolved, err := resolveChatViewing(ctx, tx, viewing)
		if err != nil {
			return err
		}
		if resolved != nil {
			vc, vt, vtitle = nullIfEmpty(resolved.ChallengeID), nullIfEmpty(resolved.TaskID), nullIfEmpty(resolved.Title)
		}
		t.Viewing = resolved
		t.Settings = sess.Settings
		if settings != nil {
			t.Settings = *settings
		}
		b := &t.before
		if err := tx.QueryRowContext(ctx, `SELECT model, effort FROM chat_session WHERE id = ?`, sess.ID).Scan(&b.model, &b.effort); err != nil {
			return err
		}
		t.beforeSet = true
		if _, err := tx.ExecContext(ctx, `UPDATE chat_session SET model = ?, effort = ? WHERE id = ?`, t.Settings.Model, t.Settings.Effort, sess.ID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO chat_message (session_id, role, body, state, viewing_challenge_id, viewing_task_id, viewing_title, created_at, ended_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, sess.ID, string(ChatRoleOwner), text, string(ChatStateDone), vc, vt, vtitle, now, now)
		if err != nil {
			return err
		}
		if t.OwnerMessageID, err = res.LastInsertId(); err != nil {
			return err
		}
		res, err = tx.ExecContext(ctx, `INSERT INTO chat_message (session_id, role, body, state, created_at) VALUES (?, ?, '', ?, ?)`,
			sess.ID, string(ChatRoleOrchestrator), string(ChatStateReplying), now)
		if err != nil {
			return err
		}
		if t.ReplyMessageID, err = res.LastInsertId(); err != nil {
			return err
		}
		t.SessionID, t.EngineSession, t.Resume = sess.ID, sess.EngineSession, sess.EngineStarted
		t.Engine = sess.Engine
		t.FlywheelTexts = flywheelTexts
		turn = t
		return nil
	})
	if err != nil {
		return nil, classifyReadWriteErr(err)
	}
	return turn, nil
}

// CancelChatTurn は、実行エンジンを起動できなかった発言を取り消す（PostChatMessageWithEngine が書いた発言と返事の行を消し、
// この発言で作った会話は会話ごと消し、続きの会話は設定を発言の前の値に戻す。発言の送信は会話の値〔実行モデル・effort・コンテキスト〕に触れない）。取り消せるのは、返事が
// 進行中で、本文・道具の一覧・確認がまだ何も無いときだけ（それ以外は ErrValidation で、何も変えない）。
// turn は PostChatMessageWithEngine が返した値をそのまま渡す（ほかで組み立てた ChatTurn は ErrValidation）。
func (s *Store) CancelChatTurn(ctx context.Context, turn *ChatTurn) error {
	if turn == nil || !turn.beforeSet {
		return ErrValidation
	}
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		if err := requireReplying(ctx, tx, turn.ReplyMessageID); err != nil {
			return err
		}
		var empty bool
		if err := tx.QueryRowContext(ctx, `SELECT body = '' AND activity = '[]' AND NOT EXISTS (SELECT 1 FROM chat_prompt WHERE message_id = m.id)
			FROM chat_message m WHERE id = ?`, turn.ReplyMessageID).Scan(&empty); err != nil {
			return err
		}
		if !empty {
			return ErrValidation
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_message WHERE session_id = ? AND id IN (?, ?)`,
			turn.SessionID, turn.OwnerMessageID, turn.ReplyMessageID); err != nil {
			return err
		}
		if turn.NewSession {
			_, err := tx.ExecContext(ctx, `DELETE FROM chat_session WHERE id = ?`, turn.SessionID)
			return err
		}
		b := turn.before
		_, err := tx.ExecContext(ctx, `UPDATE chat_session SET model = ?, effort = ? WHERE id = ?`, b.model, b.effort, turn.SessionID)
		return err
	})
}

// resolveChatViewing は識別を検査し、題名を引いた ChatViewing を返す。何も見ていなければ nil。
func resolveChatViewing(ctx context.Context, tx *sql.Tx, in *ChatViewing) (*ChatViewing, error) {
	if in.empty() || (in.ChallengeID == "" && in.TaskID == "") {
		return nil, nil
	}
	if in.ChallengeID == "" {
		return nil, fmt.Errorf("%w: a task needs its challenge", ErrValidation)
	}
	cid, ok := parseChallengeID(in.ChallengeID)
	if !ok {
		return nil, fmt.Errorf("%w: invalid challenge id %q", ErrValidation, in.ChallengeID)
	}
	var title string
	if err := tx.QueryRowContext(ctx, `SELECT title FROM challenge WHERE id = ?`, cid).Scan(&title); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: no such challenge %q", ErrValidation, in.ChallengeID)
		}
		return nil, err
	}
	out := &ChatViewing{ChallengeID: formatChallengeID(cid), Title: title}
	if in.TaskID == "" {
		return out, nil
	}
	tid, ok := parseTaskID(in.TaskID)
	if !ok {
		return nil, fmt.Errorf("%w: invalid task id %q", ErrValidation, in.TaskID)
	}
	var owner int64
	if err := tx.QueryRowContext(ctx, `SELECT challenge_id, title FROM task WHERE id = ?`, tid).Scan(&owner, &out.TaskTitle); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: no such task %q", ErrValidation, in.TaskID)
		}
		return nil, err
	}
	if owner != cid {
		return nil, fmt.Errorf("%w: task %q does not belong to challenge %q", ErrValidation, in.TaskID, in.ChallengeID)
	}
	out.TaskID = formatTaskID(tid)
	return out, nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// MarkChatEngineStarted は、実行エンジンの出力に会話の始まりの行が現れたことを記録する（次からは続きの指定で起動する）。
// 返事の終わり方によらず、行が現れた時点で呼ぶ。会話が閉じていても、存在すれば記録する。
func (s *Store) MarkChatEngineStarted(ctx context.Context, sessionID int64) error {
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		err := requireOneRow(tx.ExecContext(ctx, `UPDATE chat_session SET engine_started = 1 WHERE id = ?`, sessionID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
}

// AppendChatSpeech は返事の行へ発言を 1 つ足す（すでに本文があれば、空行を挟んで続ける）。返事が進行中でなければ
// （止めた後に遅れて届いた分など）ErrValidation で断り、何も書かない。
func (s *Store) AppendChatSpeech(ctx context.Context, messageID int64, text string) error {
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		if err := requireReplying(ctx, tx, messageID); err != nil {
			return err
		}
		if strings.TrimSpace(text) == "" {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE chat_message SET body = CASE WHEN body = '' THEN ? ELSE body || char(10) || char(10) || ? END WHERE id = ?`, text, text, messageID)
		return err
	})
}

func validChatCost(v float64) bool { return v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) }

func setChatCostTotal(ctx context.Context, tx *sql.Tx, sessionID, micros int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE chat_session SET engine_cost_total = ? WHERE id = ?`, micros, sessionID)
	return err
}

// recordChatUsage は返事の終わりの観測のうち、取れた項目だけを取得時刻と一緒に置き換える。実行モデルと effort は
// 空でなければ、コンテキストは入力の量と窓の大きさの両方が取れたとき（窓が 0 より大きく、入力が 0 以上）だけ 1 組で
// 置き換える。取れなかった項目は前の値と取得時刻のままにする。
func recordChatUsage(ctx context.Context, tx *sql.Tx, sessionID int64, usage *ChatUsage) error {
	if usage == nil || usage.MeasuredAt.IsZero() {
		return nil
	}
	at := formatTimestamp(usage.MeasuredAt)
	if usage.Model != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_session SET actual_model = ?, usage_measured_at = ? WHERE id = ?`, usage.Model, at, sessionID); err != nil {
			return err
		}
	}
	if usage.Effort != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_session SET actual_effort = ?, actual_effort_measured_at = ? WHERE id = ?`, usage.Effort, at, sessionID); err != nil {
			return err
		}
	}
	if usage.ContextWindow > 0 && usage.InputTokens >= 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE chat_session SET context_input_tokens = ?, context_window = ?, context_measured_at = ? WHERE id = ?`, usage.InputTokens, usage.ContextWindow, at, sessionID); err != nil {
			return err
		}
	}
	return nil
}

// FinishChatReplyWithUsage は返事を終え、実測値を一緒に記録する（終わり方が done のときだけ。recordChatUsage）。totalUSD は実行エンジンが返した費用の累計で、返事の費用は会話に記録した
// 前の累計との差（累計が前より小さくなったら、返った値そのもの）。会話の累計は返った値にする。終わりの行が届かず
// 累計が分からないときは nil を渡す（返事の費用は 0 で、会話の累計は変えない。その分は次の返事の差に入る）。
//
// 終わり方は replying 以外の 6 値（ほかは ErrValidation）。返事が進行中でなければ ErrValidation（二重に終えない）。
// 累計は 0 以上（負は ErrValidation）。終わり方が stopped・failed のときは、道具の一覧で running のまま残った要素を
// error に締める。答えを待っていた確認は、終わり方によらず expired にする（終わった返事の確認には答えられない）。
// 終わり方が session_lost のときは会話も閉じる。すべて同じトランザクションで行う。
func (s *Store) FinishChatReplyWithUsage(ctx context.Context, messageID int64, state ChatMessageState, totalUSD *float64, usage *ChatUsage) error {
	return s.finishChatReply(ctx, messageID, state, totalUSD, usage, nil)
}

// finishChatReply は FinishChatReplyWithUsage の本体。body が nil でなければ、終えるのと同じ書き込みで返事の行の本文にする
// （圧縮の結果の行の失敗の理由。FinishChatCompact）。
func (s *Store) finishChatReply(ctx context.Context, messageID int64, state ChatMessageState, totalUSD *float64, usage *ChatUsage, body *string) error {
	if totalUSD != nil && !validChatCost(*totalUSD) {
		return ErrValidation
	}
	if !isChatEndState(state) {
		return ErrValidation
	}
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		if err := requireReplying(ctx, tx, messageID); err != nil {
			return err
		}
		now := formatTimestamp(s.currentTime())
		var sessionID int64
		if err := tx.QueryRowContext(ctx, `SELECT session_id FROM chat_message WHERE id = ?`, messageID).Scan(&sessionID); err != nil {
			return err
		}
		if totalUSD == nil {
			if _, err := tx.ExecContext(ctx, `UPDATE chat_session SET cost_unknown=1 WHERE id=? AND engine='codex'`, sessionID); err != nil {
				return err
			}
		}

		if state == ChatStateDone {
			if err := recordChatUsage(ctx, tx, sessionID, usage); err != nil {
				return err
			}
		}
		micros, err := chatReplyCost(ctx, tx, sessionID, totalUSD)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE chat_message SET state = ?, cost_usd = ?, ended_at = ?, body = COALESCE(?, body) WHERE id = ?`,
			string(state), micros, now, body, messageID); err != nil {
			return err
		}
		if state == ChatStateStopped || state == ChatStateFailed {
			if err := closeRunningChatTools(ctx, tx, messageID); err != nil {
				return err
			}
		}
		if _, err := expireChatReplyPrompts(ctx, tx, messageID); err != nil {
			return err
		}
		if state != ChatStateDone {
			// 失敗・停止で終わった返事の後には、まだ読まれていない追加の指示を送らない（意図しない次の返事を始めない）。
			if err := settleChatAdditions(ctx, tx, sessionID, now, false); err != nil {
				return err
			}
		}
		if state == ChatStateSessionLost {
			// 続けられなかった会話は、同じトランザクションで閉じる（次の発言は新しい会話になる）。
			return closeChatSession(ctx, tx, sessionID, now)
		}
		return nil
	})
}

// chatReplyCost は返事の費用（100 万分の 1 USD）を累計の差で決め、会話の累計を更新する。
func chatReplyCost(ctx context.Context, tx *sql.Tx, sessionID int64, totalUSD *float64) (int64, error) {
	if totalUSD == nil {
		return 0, nil
	}
	var prev int64
	if err := tx.QueryRowContext(ctx, `SELECT engine_cost_total FROM chat_session WHERE id = ?`, sessionID).Scan(&prev); err != nil {
		return 0, err
	}
	total := usdToMicros(*totalUSD)
	if err := setChatCostTotal(ctx, tx, sessionID, total); err != nil {
		return 0, err
	}
	if total < prev {
		return total, nil
	}
	return total - prev, nil
}

// CloseChat は開いている会話を閉じる（次の発言は新しい会話になる）。開いている会話が無ければ何もしない。
// 返事が進行中の会話は閉じられない（ErrChatReplying）。
func (s *Store) CloseChat(ctx context.Context) error {
	return s.chatWrite(ctx, func(tx *sql.Tx) error {
		sess, err := openChatSession(ctx, tx)
		if err != nil || sess == nil {
			return err
		}
		if err := requireNoReply(ctx, tx, sess.ID); err != nil {
			return err
		}
		return closeChatSession(ctx, tx, sess.ID, formatTimestamp(s.currentTime()))
	})
}

// StopInterruptedChatReplies は進行中のまま残った返事（サーバの停止などで終わりを記録できなかったもの）を
// すべて stopped にして終わった時刻を入れる起動の片付け。止めた返事の道具の一覧で running のまま残った要素は
// error に締め、答えを待っているすべての確認は expired にする。まだ読まれていない追加の指示は、送らずに止めた
// （flywheel が持っていた分）か、読まれたか分からない（実行エンジンへ渡した分）発言にする。止めた返事の件数を返す。
func (s *Store) StopInterruptedChatReplies(ctx context.Context) (int, error) {
	var n int
	err := s.chatWrite(ctx, func(tx *sql.Tx) error {
		var ids []int64
		if err := forEachRow(ctx, tx, `SELECT id FROM chat_message WHERE state = ? ORDER BY id`, []any{string(ChatStateReplying)}, func(rows *sql.Rows) error {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
			return nil
		}); err != nil {
			return err
		}
		for _, id := range ids {
			if err := closeRunningChatTools(ctx, tx, id); err != nil {
				return err
			}
		}
		if _, err := expireAllChatPrompts(ctx, tx); err != nil {
			return err
		}
		now := formatTimestamp(s.currentTime())
		if err := settleChatAdditions(ctx, tx, 0, now, false); err != nil {
			return err
		}
		var err error
		n, err = affectedRows(tx.ExecContext(ctx, `UPDATE chat_message SET state = ?, ended_at = ? WHERE state = ?`,
			string(ChatStateStopped), now, string(ChatStateReplying)))
		return err
	})
	return n, err
}

func (s *Store) chatWrite(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return classifyReadWriteErr(s.db.Write(ctx, fn))
}

// requireReplying は messageID が存在し、進行中の返事（orchestrator の replying）であることを確かめる。
func requireReplying(ctx context.Context, tx *sql.Tx, messageID int64) error {
	var state string
	err := tx.QueryRowContext(ctx, `SELECT state FROM chat_message WHERE id = ? AND role = ?`, messageID, string(ChatRoleOrchestrator)).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if ChatMessageState(state) != ChatStateReplying {
		return ErrValidation
	}
	return nil
}

// unsentFlywheelTexts は、会話の最後の「渡した発言」より後の flywheel の文を、記録した順（id の順）に返す
// （まだ実行エンジンへ渡していない分。渡したかを持つ列は無く、発言の並びで決める）。無ければ nil。
// 渡した発言は、オーナーの発言のうち、圧縮の行（kind が compact。文を付けずに渡す）と、送らなかった発言
// （delivery が dropped）を除いたもの。
// 実行エンジンがまだ起動していない会話（起動に失敗した後の送り直しを含む）では何も渡っていないので、会話の全部を返す。
func unsentFlywheelTexts(ctx context.Context, tx *sql.Tx, sessionID int64, engineStarted bool) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT body FROM chat_message
		WHERE session_id = ? AND role = ? AND id > CASE WHEN ? THEN COALESCE((SELECT MAX(id) FROM chat_message WHERE session_id = ? AND role = ? AND kind = '' AND delivery != ?), 0) ELSE 0 END
		ORDER BY id`, sessionID, string(ChatRoleFlywheel), engineStarted, sessionID, string(ChatRoleOwner), string(ChatDeliveryDropped))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		out = append(out, body)
	}
	return out, rows.Err()
}

// RecordChatFlywheelMessage は flywheel の文を、開いている会話に 1 行（発言の主 flywheel・状態 done・費用 0・
// いま見ているものなし・読まれ方は空・記録した時刻と終わった時刻は同じ値）で書く。開いている会話が無ければ、
// engine（claude か codex）の会話を作ってから書く（engine_started は偽）。実行エンジンは起動しない。
// 返事が進行中か、まだ読まれていない追加の指示があれば ErrChatReplying で断り、何も書かない。
// 文が空（空白だけを含む）なら、または engine が不正なら ErrValidation（何も書かない）。
func (s *Store) RecordChatFlywheelMessage(ctx context.Context, text, engine string) (*ChatMessage, error) {
	if engine != "claude" && engine != "codex" {
		return nil, ErrValidation
	}
	if strings.TrimSpace(text) == "" {
		return nil, ErrValidation
	}
	var msg *ChatMessage
	err := s.chatWrite(ctx, func(tx *sql.Tx) error {
		var err error
		msg, err = s.recordChatFlywheelMessage(ctx, tx, text, engine)
		return err
	})
	if err != nil {
		return nil, err
	}
	return msg, nil
}

func (s *Store) recordChatFlywheelMessage(ctx context.Context, tx *sql.Tx, text, engine string) (*ChatMessage, error) {
	t := s.currentTime()
	now := formatTimestamp(t)
	sess, err := openChatSession(ctx, tx)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		id, err := newLowercaseUUIDv4()
		if err != nil {
			return nil, err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO chat_session (engine_session, engine_started, started_at, engine) VALUES (?, 0, ?, ?)`, id, now, engine)
		if err != nil {
			return nil, err
		}
		sid, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		sess = &ChatSession{ID: sid}
	} else if err := requireNoReply(ctx, tx, sess.ID); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO chat_message (session_id, role, body, state, created_at, ended_at) VALUES (?, ?, ?, ?, ?, ?)`,
		sess.ID, string(ChatRoleFlywheel), text, string(ChatStateDone), now, now)
	if err != nil {
		return nil, err
	}
	mid, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &ChatMessage{ID: mid, SessionID: sess.ID, Role: ChatRoleFlywheel, Body: text, State: ChatStateDone,
		Activity: []ChatActivity{}, Prompts: []ChatPrompt{}, CreatedAt: t, EndedAt: &t}, nil
}
