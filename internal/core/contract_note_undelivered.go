package core

import (
	"context"
	"database/sql"
)

// activityActionNoteUndelivered は作業ログ（entity=hold）の action。選択肢に添えた回答の文が、委譲先のどのステップにも届かなかったとき
// （選んだ選択肢が添え書きを受け取らない）に残す。保留の表示（Hold.NoteUndelivered）がこの記録から読む。
const activityActionNoteUndelivered = "answer_note_undelivered"

// recordUndeliveredNote は、resume で渡した添え書き note が委譲先に届かなかったことを、保留 holdID の作業ログへ残す
// （呼び出し側の記録のトランザクションの中で、その run に結び付けて書く）。文は after に残す（捨てない）。
func (s *Store) recordUndeliveredNote(tx *sql.Tx, runID *int64, holdID int64, note, externalRunID string) error {
	rec, err := s.newInvokerRecorder(tx, runID)
	if err != nil {
		return err
	}
	return rec.record("hold", holdID, activityActionNoteUndelivered, nil,
		map[string]any{"note": note, "external_run_id": externalRunID})
}

// loadUndeliveredNoteHolds は、添え書きが届かなかった記録のある保留の番号の集合を返す。
func loadUndeliveredNoteHolds(ctx context.Context, tx *sql.Tx, challengeID int64) (map[int64]bool, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT DISTINCT a.entity_id FROM activity a JOIN hold h ON h.id = a.entity_id
		 WHERE a.entity = 'hold' AND a.action = ? AND h.challenge_id = ?`, activityActionNoteUndelivered, challengeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
