package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// このファイルは目標（エージェントごとの「文」と任意の「期限」）の core の口を持つ。ストアはワークスペースごとに 1 つで、
// ワークスペース＝エージェントなので、表に agent の列は持たない。足す・直す・取り下げるは本人確認つき（端末か、
// 対話で受けたことの記録〔--relayed〕、対話の欄の印）で、どれも作業ログ（entity=goal）に残す。取り下げた目標は消さず、
// 状態を withdrawn にして残す。画面（経路 ui・本人確認なし）からも、足す・直す・取り下げるだけは書ける（目標を課題へ付け外すのは画面から書けない）。

// GoalStatus は目標の状態。
type GoalStatus string

// GoalStatus の 2 値。
const (
	GoalStatusActive    GoalStatus = "active"
	GoalStatusWithdrawn GoalStatus = "withdrawn"
)

// GoalStatementMaxRunes は目標の文の長さの上限（文字数）。
const GoalStatementMaxRunes = 500

// GoalAddAttestationTarget は目標を足す操作の本人確認の対象の文字列（足す時点では ID が無いため固定）。
const GoalAddAttestationTarget = "goal"

var goalIDPattern = regexp.MustCompile(`^G-[1-9][0-9]*$`)

func formatGoalID(id int64) string { return fmt.Sprintf("G-%d", id) }

func parseGoalID(s string) (int64, bool) {
	if !goalIDPattern.MatchString(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "G-"), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// ParseGoalStatus は s を目標の状態として解釈する。前後の空白を除いた完全一致のみ受理する。
func ParseGoalStatus(s string) (GoalStatus, bool) {
	switch v := GoalStatus(strings.TrimSpace(s)); v {
	case GoalStatusActive, GoalStatusWithdrawn:
		return v, true
	}
	return "", false
}

// Goal は目標 1 件。
type Goal struct {
	ID        string // "G-<n>"
	Statement string
	// DueDate は期限（YYYY-MM-DD）。無ければ nil。
	DueDate *string
	Status  GoalStatus
	// WithdrawReason は取り下げた理由。取り下げていなければ nil。
	WithdrawReason *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	// WithdrawnAt は取り下げた時刻。取り下げていなければ nil。
	WithdrawnAt *time.Time
}

// GoalInput は AddGoal の入力。
type GoalInput struct {
	// Statement は目標の文（必須。前後の空白を除いて空・改行を含む・GoalStatementMaxRunes 文字超は ErrValidation）。
	Statement string
	// DueDate は期限（YYYY-MM-DD）。空は期限なし。
	DueDate string
}

// GoalEdit は EditGoal の入力。nil の項目は変えない。
type GoalEdit struct {
	Statement *string
	// DueDate は期限（YYYY-MM-DD）。空の文字列は期限を外す。
	DueDate *string
	// ExpectedUpdatedAt は読んだ時点の目標の更新時刻（view の updated_at と同じ書式）。空でなければ、更新時刻が違う・
	// 取り下げ済みのとき上書きせず ErrConflict を返す（別の経路で先に変わっていた）。空は照合しない。
	ExpectedUpdatedAt string
}

// GoalFilter は ListGoals の絞り込み。
type GoalFilter struct {
	// Status は状態。空と all は全部。閉集合外は ErrValidation。
	Status string
}

func normalizeGoalStatement(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, "\r\n") || utf8.RuneCountInString(s) > GoalStatementMaxRunes {
		return "", ErrValidation
	}
	return s, nil
}

// normalizeGoalDue は期限を検査して返す（空は期限なし。暦に無い日付は ErrValidation）。
func normalizeGoalDue(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return "", ErrValidation
	}
	return s, nil
}

const goalColumns = `id, statement, due_date, status, withdraw_reason, created_at, updated_at, withdrawn_at`

func scanGoal(r interface{ Scan(...any) error }) (*Goal, error) {
	var (
		id                         int64
		statement, status          string
		due, reason, withdrawnStr  sql.NullString
		createdAtStr, updatedAtStr string
	)
	if err := r.Scan(&id, &statement, &due, &status, &reason, &createdAtStr, &updatedAtStr, &withdrawnStr); err != nil {
		return nil, err
	}
	return goalFromColumns(id, statement, status, due, reason, createdAtStr, updatedAtStr, withdrawnStr)
}

func goalFromColumns(id int64, statement, status string, due, reason sql.NullString, createdAtStr, updatedAtStr string, withdrawnStr sql.NullString) (*Goal, error) {
	createdAt, err := parseTimestamp(createdAtStr)
	if err != nil {
		return nil, err
	}
	updatedAt, err := parseTimestamp(updatedAtStr)
	if err != nil {
		return nil, err
	}
	g := &Goal{ID: formatGoalID(id), Statement: statement, Status: GoalStatus(status), CreatedAt: createdAt, UpdatedAt: updatedAt}
	if due.Valid {
		g.DueDate = &due.String
	}
	if reason.Valid {
		g.WithdrawReason = &reason.String
	}
	if withdrawnStr.Valid {
		t, err := parseTimestamp(withdrawnStr.String)
		if err != nil {
			return nil, err
		}
		g.WithdrawnAt = &t
	}
	return g, nil
}

func loadGoal(ctx context.Context, tx *sql.Tx, id int64) (*Goal, error) {
	g, err := scanGoal(tx.QueryRowContext(ctx, `SELECT `+goalColumns+` FROM goal WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return g, err
}

// loadActiveGoal は id の目標を読む。存在しなければ ErrNotFound、取り下げ済みなら ErrValidation。
func loadActiveGoal(ctx context.Context, tx *sql.Tx, id string) (int64, *Goal, error) {
	n, ok := parseGoalID(id)
	if !ok {
		return 0, nil, ErrNotFound
	}
	g, err := loadGoal(ctx, tx, n)
	if err != nil {
		return 0, nil, err
	}
	if g.Status != GoalStatusActive {
		return 0, nil, ErrValidation
	}
	return n, g, nil
}

// goalVersionCheck は expected（空なら照合しない）が現在の目標の版（更新時刻・状態）と合うかを照らす。合わなければ ErrConflict。
// goalUIVersionRequired は、画面の経路（ui）の書き込みが版を持たないとき ErrValidation を返す（上書きを避けるため。範囲の検査は core に置く）。
func goalUIVersionRequired(att Attestation, expected string) error {
	if att.channel == ChannelUI && expected == "" {
		return ErrValidation
	}
	return nil
}

func goalVersionCheck(g *Goal, expected string) error {
	if expected == "" {
		return nil
	}
	if g.Status != GoalStatusActive || formatTimestamp(g.UpdatedAt) != expected {
		return ErrConflict
	}
	return nil
}

// loadGoalForWrite は書く前に目標を読む。expected があるときは版を先に照らし（取り下げ済みも ErrConflict）、無いときは loadActiveGoal と同じ。
func loadGoalForWrite(ctx context.Context, tx *sql.Tx, id, expected string) (int64, *Goal, error) {
	if expected == "" {
		return loadActiveGoal(ctx, tx, id)
	}
	n, ok := parseGoalID(id)
	if !ok {
		return 0, nil, ErrNotFound
	}
	g, err := loadGoal(ctx, tx, n)
	if err != nil {
		return 0, nil, err
	}
	if err := goalVersionCheck(g, expected); err != nil {
		return 0, nil, err
	}
	return n, g, nil
}

func nullableDue(d string) any {
	if d == "" {
		return nil
	}
	return d
}

func goalAttestation(att Attestation, target string, act attestedAction) error {
	if !attestationPermits(att, target, act) {
		return ErrVerificationRejected
	}
	return nil
}

// PrepareGoalAdd は足す前の検査（本人確認を求める前に終えるため。ストアは読まない）。DropFollowups の Prepare と同じ位置づけ。
func PrepareGoalAdd(in GoalInput) error {
	if _, err := normalizeGoalStatement(in.Statement); err != nil {
		return err
	}
	_, err := normalizeGoalDue(in.DueDate)
	return err
}

// AddGoal は目標を 1 件足す（状態は active）。本人確認の対象は GoalAddAttestationTarget。
func (s *Store) AddGoal(ctx context.Context, in GoalInput, att Attestation) (*Goal, error) {
	if err := goalAttestation(att, GoalAddAttestationTarget, actionGoalAdd); err != nil {
		return nil, err
	}
	statement, err := normalizeGoalStatement(in.Statement)
	if err != nil {
		return nil, err
	}
	due, err := normalizeGoalDue(in.DueDate)
	if err != nil {
		return nil, err
	}
	var out *Goal
	err = s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionGoalAdd, ""); err != nil {
			return err
		}
		now := formatTimestamp(rec.at)
		res, err := tx.ExecContext(ctx,
			`INSERT INTO goal (statement, due_date, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			statement, nullableDue(due), string(GoalStatusActive), now, now)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		after := map[string]any{"statement": statement, "due_date": nullableDue(due), "status": string(GoalStatusActive)}
		att.addRelayTo(after)
		if err := rec.record("goal", id, ActivityActionGoalAdd, nil, after); err != nil {
			return err
		}
		out, err = loadGoal(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PrepareGoalEdit は直す前の本人確認の要約のために、直す対象の目標を返す（読み取りだけ）。検査は EditGoal と同じ
// （直す項目が無い・文や期限の形の誤りは ErrValidation、存在しなければ ErrNotFound、取り下げ済みは ErrValidation）。
func (s *Store) PrepareGoalEdit(ctx context.Context, id string, e GoalEdit) (*Goal, error) {
	if _, _, err := normalizeGoalEdit(e); err != nil {
		return nil, err
	}
	var g *Goal
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		_, g, err = loadActiveGoal(ctx, tx, id)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return g, nil
}

// normalizeGoalEdit は直す項目を検査して返す（statement・due の列と、それぞれを変えるか）。直す項目が 1 つも無ければ ErrValidation。
func normalizeGoalEdit(e GoalEdit) (statement *string, due *string, err error) {
	if e.Statement == nil && e.DueDate == nil {
		return nil, nil, ErrValidation
	}
	if e.Statement != nil {
		v, err := normalizeGoalStatement(*e.Statement)
		if err != nil {
			return nil, nil, err
		}
		statement = &v
	}
	if e.DueDate != nil {
		v, err := normalizeGoalDue(*e.DueDate)
		if err != nil {
			return nil, nil, err
		}
		due = &v
	}
	return statement, due, nil
}

// EditGoal は active の目標の文・期限を直す。本人確認の対象は目標の ID。値が変わらない項目は作業ログに残さず、
// 何も変わらなければ作業ログも残さない（更新時刻も動かさない）。
func (s *Store) EditGoal(ctx context.Context, id string, e GoalEdit, att Attestation) (*Goal, error) {
	if err := goalAttestation(att, id, actionGoalEdit); err != nil {
		return nil, err
	}
	statement, due, err := normalizeGoalEdit(e)
	if err != nil {
		return nil, err
	}
	if err := goalUIVersionRequired(att, e.ExpectedUpdatedAt); err != nil {
		return nil, err
	}
	var out *Goal
	err = s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionGoalEdit, ""); err != nil {
			return err
		}
		n, cur, err := loadGoalForWrite(ctx, tx, id, e.ExpectedUpdatedAt)
		if err != nil {
			return err
		}
		before, after := map[string]any{}, map[string]any{}
		newStatement, newDue := cur.Statement, cur.DueDate
		if statement != nil && *statement != cur.Statement {
			before["statement"], after["statement"] = cur.Statement, *statement
			newStatement = *statement
		}
		if due != nil {
			var curDue string
			if cur.DueDate != nil {
				curDue = *cur.DueDate
			}
			if *due != curDue {
				before["due_date"], after["due_date"] = nullableDue(curDue), nullableDue(*due)
				if *due == "" {
					newDue = nil
				} else {
					newDue = due
				}
			}
		}
		if len(after) == 0 {
			out = cur
			return nil
		}
		var dueArg any
		if newDue != nil {
			dueArg = *newDue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE goal SET statement = ?, due_date = ?, updated_at = ? WHERE id = ?`,
			newStatement, dueArg, formatTimestamp(rec.at), n); err != nil {
			return err
		}
		att.addRelayTo(after)
		if err := rec.record("goal", n, ActivityActionGoalEdit, before, after); err != nil {
			return err
		}
		out, err = loadGoal(ctx, tx, n)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PrepareGoalWithdraw は取り下げる前の本人確認の要約のために、対象の目標を返す（読み取りだけ）。
// 理由が空・取り下げ済みは ErrValidation、存在しなければ ErrNotFound（WithdrawGoal と同じ規則）。
func (s *Store) PrepareGoalWithdraw(ctx context.Context, id, reason string) (*Goal, error) {
	if strings.TrimSpace(reason) == "" {
		return nil, ErrValidation
	}
	var g *Goal
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		var err error
		_, g, err = loadActiveGoal(ctx, tx, id)
		return err
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return g, nil
}

// WithdrawGoal は active の目標を取り下げる（行は消さず、状態を withdrawn にして理由と時刻を残す）。理由が必須。
// 本人確認の対象は目標の ID。
func (s *Store) WithdrawGoal(ctx context.Context, id, reason string, att Attestation) (*Goal, error) {
	return s.WithdrawGoalIf(ctx, id, reason, "", att)
}

// WithdrawGoalIf は WithdrawGoal に、読んだ時点の更新時刻の照合を足したもの（expectedUpdatedAt の意味は GoalEdit.ExpectedUpdatedAt と同じ）。
func (s *Store) WithdrawGoalIf(ctx context.Context, id, reason, expectedUpdatedAt string, att Attestation) (*Goal, error) {
	if err := goalAttestation(att, id, actionGoalWithdraw); err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, ErrValidation
	}
	if err := goalUIVersionRequired(att, expectedUpdatedAt); err != nil {
		return nil, err
	}
	var out *Goal
	err := s.mutateAs(ctx, att.actor, att.channel, att.verification, func(tx *sql.Tx, rec *activityRecorder) error {
		if err := s.chatGate(ctx, tx, att, actionGoalWithdraw, ""); err != nil {
			return err
		}
		n, _, err := loadGoalForWrite(ctx, tx, id, expectedUpdatedAt)
		if err != nil {
			return err
		}
		now := formatTimestamp(rec.at)
		if _, err := tx.ExecContext(ctx,
			`UPDATE goal SET status = ?, withdraw_reason = ?, withdrawn_at = ?, updated_at = ? WHERE id = ?`,
			string(GoalStatusWithdrawn), reason, now, now, n); err != nil {
			return err
		}
		after := map[string]any{"status": string(GoalStatusWithdrawn), "reason": reason}
		att.addRelayTo(after)
		if err := rec.record("goal", n, ActivityActionGoalWithdraw, map[string]any{"status": string(GoalStatusActive)}, after); err != nil {
			return err
		}
		out, err = loadGoal(ctx, tx, n)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListGoals は目標を番号の昇順で返す（読み取りだけ）。
func (s *Store) ListGoals(ctx context.Context, f GoalFilter) ([]Goal, error) {
	query := `SELECT ` + goalColumns + ` FROM goal`
	var args []any
	if st := strings.TrimSpace(f.Status); st != "" && st != "all" {
		v, ok := ParseGoalStatus(st)
		if !ok {
			return nil, ErrValidation
		}
		query += ` WHERE status = ?`
		args = append(args, string(v))
	}
	query += ` ORDER BY id`
	var out []Goal
	err := s.db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			g, err := scanGoal(rows)
			if err != nil {
				return err
			}
			out = append(out, *g)
		}
		return rows.Err()
	})
	if err = classifyReadWriteErr(err); err != nil {
		return nil, err
	}
	return out, nil
}
