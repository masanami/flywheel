package core

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxChatWaitingItems は重複を除く前の件数の上限。
const MaxChatWaitingItems = 200

func (item ChatWaitingItem) valid() bool {
	if strings.TrimSpace(item.Key) == "" || strings.TrimSpace(item.KindLabel) == "" {
		return false
	}
	for _, v := range []*string{&item.Key, &item.KindLabel, item.ChallengeID, item.ChallengeTitle} {
		if v != nil && (!utf8.ValidString(*v) || utf8.RuneCountInString(*v) > 500) {
			return false
		}
	}
	return true
}

// ChatWaitingItem は画面から受け取る待ち。Key はブラウザ通知と同じ鍵をそのまま使う。
type ChatWaitingItem struct {
	ChallengeID    *string
	ChallengeTitle *string
	Key            string
	KindLabel      string
}

// RecordChatWaiting は戻ったときに確かめる仮決めと今回初めて知らせる待ちを 1 発言にまとめる。
func (s *Store) RecordChatWaiting(ctx context.Context, waiting []ChatWaitingItem, returned bool, engine string) (*ChatMessage, error) {
	if (engine != "claude" && engine != "codex") || len(waiting) > MaxChatWaitingItems || (waiting == nil && !returned) {
		return nil, ErrValidation
	}
	for _, item := range waiting {
		if !item.valid() {
			return nil, ErrValidation
		}
	}
	var msg *ChatMessage
	err := s.chatWrite(ctx, func(tx *sql.Tx) error {
		fresh, err := chatWaitingDelta(ctx, tx, waiting)
		if err != nil {
			return err
		}
		var prompt string
		if returned {
			prompt, err = chatProvisionalPrompt(ctx, tx)
			if err != nil {
				return err
			}
		}
		var parts []string
		if prompt != "" {
			parts = append(parts, prompt)
		}
		if len(fresh) > 0 {
			parts = append(parts, chatWaitingText(fresh))
		}
		if len(parts) == 0 {
			return nil
		}
		msg, err = s.recordChatFlywheelMessage(ctx, tx, strings.Join(parts, "\n\n"), engine)
		if err != nil {
			return err
		}
		if prompt != "" {
			if _, err := tx.ExecContext(ctx, "INSERT INTO chat_provisional_prompt (message_id) VALUES (?)", msg.ID); err != nil {
				return err
			}
		}
		for _, item := range fresh {
			if _, err := tx.ExecContext(ctx, `INSERT INTO chat_waiting_notified (waiting_key,message_id,notified_at) VALUES (?,?,?)`, item.Key, msg.ID, formatTimestamp(msg.CreatedAt)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return msg, nil
}

func chatProvisionalPrompt(ctx context.Context, tx *sql.Tx) (string, error) {
	var unanswered bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM chat_session s
		JOIN chat_message m ON m.session_id = s.id
		JOIN chat_provisional_prompt p ON p.message_id = m.id
		WHERE s.closed_at IS NULL AND NOT EXISTS (
			SELECT 1 FROM chat_message o
			WHERE o.session_id = s.id AND o.role = ? AND o.id > m.id
		)
	)`, ChatRoleOwner).Scan(&unanswered)
	if err != nil || unanswered {
		return "", err
	}

	// 未確認の件数に上限はないので、問いと根拠を読み込むのは最古の 1 件だけ。
	var count int
	var oldest sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT count(*), min(id) FROM provisional_decision WHERE status = ?`,
		ProvisionalStatusPending).Scan(&count, &oldest)
	if err != nil || count == 0 {
		return "", err
	}
	d, _, err := loadProvisionalDecision(ctx, tx, formatProvisionalDecisionID(oldest.Int64))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "確かめていない仮決めが %d 件あります。1 件目は %s（%s）です。", count, d.ID, d.ChallengeTitle)
	for _, q := range d.Questions {
		fmt.Fprintf(&b, "\n問い: %s", q)
	}
	fmt.Fprintf(&b, "\n決めたこと: %s", d.Decision)
	for _, basis := range d.Basis {
		fmt.Fprintf(&b, "\n根拠: %s（%s）", basis.Path, basis.Locator)
	}
	b.WriteString("\n認める場合は「はい」、直す場合はどう直すかを文で答えてください。")
	return b.String(), nil
}

// chatWaitingDelta は集まりから消えた鍵を外し、新しい鍵の先頭の要素を入力順に返す。
func chatWaitingDelta(ctx context.Context, tx *sql.Tx, waiting []ChatWaitingItem) ([]ChatWaitingItem, error) {
	// nil は取得できなかった場合。空配列なら全件を外す。
	if waiting == nil {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT waiting_key FROM chat_waiting_notified")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	known := make(map[string]bool)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		known[key] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var fresh []ChatWaitingItem
	for _, item := range waiting {
		if !known[item.Key] && !seen[item.Key] {
			fresh = append(fresh, item)
		}
		seen[item.Key] = true
	}
	for key := range known {
		if !seen[key] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM chat_waiting_notified WHERE waiting_key = ?", key); err != nil {
				return nil, err
			}
		}
	}
	return fresh, nil
}

func chatWaitingText(items []ChatWaitingItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "あなた待ちが %d 件増えました", len(items))
	for _, item := range items {
		fmt.Fprintf(&b, "\n・%s", item.KindLabel)
		if item.ChallengeID != nil {
			title := *item.ChallengeID
			if item.ChallengeTitle != nil && strings.TrimSpace(*item.ChallengeTitle) != "" {
				title = *item.ChallengeTitle
			}
			fmt.Fprintf(&b, "（%s）", title)
		}
	}
	return b.String()
}
