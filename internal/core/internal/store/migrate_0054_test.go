package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// スキーマ版 53 のストアを開くと 0054 が当たり、完了・取り下げの課題の閉じていない保留（回答済みを含む）が
// 理由つきで閉じ、回答の履歴・回答なしで閉じてあった保留・進行中の課題の保留は変わらない。
func TestMigrations_0054_ClosesHoldsOfSettledChallenges(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 53) // 旧い版までの適用済みの雛形の複製（flywheel#1534）
	old, err := Open(path, migrationsUpTo(t, 53))
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		for _, c := range []struct {
			id     int
			status string
		}{{1, "done"}, {2, "withdrawn"}, {3, "in_progress"}} {
			if _, err := tx.Exec(`INSERT INTO challenge (id, title, description, done_criteria, urgency, status, version, reporter, created_at, updated_at)
				VALUES (?, 't', '', '', 'normal', ?, 1, 'alice', '2026-12-01T00:00:00.000Z', '2026-12-02T00:00:00.000Z')`, c.id, c.status); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`INSERT INTO hold (id, challenge_id, question, from_status, raised_at, answer, answered_at, answered_by) VALUES
			(1, 1, 'q', 'in_progress', '2026-12-01T00:00:00.000Z', 'a', '2026-12-01T01:00:00.000Z', 'alice'),
			(2, 2, 'q', 'in_progress', '2026-12-01T00:00:00.000Z', NULL, NULL, NULL),
			(3, 3, 'q', 'in_progress', '2026-12-01T00:00:00.000Z', 'a', '2026-12-01T01:00:00.000Z', 'alice')`)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO hold (id, challenge_id, question, from_status, raised_at, closed_at) VALUES (4, 1, 'q', 'in_progress', '2026-12-01T00:00:00.000Z', '2026-12-01T02:00:00.000Z')`)
		if err != nil {
			return err
		}
		// 回答の時刻が課題の更新時刻より後の保留（閉じた時刻を回答より前にしない）。
		_, err = tx.Exec(`INSERT INTO hold (id, challenge_id, question, from_status, raised_at, answer, answered_at, answered_by) VALUES
			(5, 2, 'q', 'in_progress', '2026-12-01T00:00:00.000Z', 'a', '2026-12-03T00:00:00.000Z', 'alice')`)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO cycle (id, trigger, started_at, budget_usd) VALUES (1, 'cron', '2026-12-01T00:00:00.000Z', 1)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	up, err := Open(path, migrationsUpTo(t, 54))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = up.Close() }()
	type row struct{ closedAt, reason, answer, by sql.NullString }
	got := map[int]row{}
	if err := up.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, closed_at, closed_reason, answer, answered_by FROM hold`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id int
			var r row
			if err := rows.Scan(&id, &r.closedAt, &r.reason, &r.answer, &r.by); err != nil {
				return err
			}
			got[id] = r
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	const reason = "課題が完了・取り下げになったため"
	for _, id := range []int{1, 2} {
		if got[id].reason.String != reason || got[id].closedAt.String != "2026-12-02T00:00:00.000Z" {
			t.Errorf("hold %d = %+v, want closed with the reason", id, got[id])
		}
	}
	if got[1].answer.String != "a" || got[1].by.String != "alice" {
		t.Errorf("answer history changed: %+v", got[1])
	}
	if got[3].closedAt.Valid || got[3].reason.Valid {
		t.Errorf("in-progress challenge's hold was closed: %+v", got[3])
	}
	if got[4].closedAt.String != "2026-12-01T02:00:00.000Z" || got[4].reason.Valid {
		t.Errorf("already closed hold changed: %+v", got[4])
	}
	if got[5].closedAt.String != "2026-12-03T00:00:00.000Z" || got[5].reason.String != reason {
		t.Errorf("hold answered after the challenge's update = %+v, want closed at the answer time", got[5])
	}
	// 周の記録に pid・host の列が足され、版 54 より前の周は NULL のまま。
	var pid, host sql.NullString
	if err := up.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT pid, host FROM cycle WHERE id = 1`).Scan(&pid, &host)
	}); err != nil {
		t.Fatal(err)
	}
	if pid.Valid || host.Valid {
		t.Errorf("legacy cycle pid=%v host=%v, want NULL", pid, host)
	}
}
