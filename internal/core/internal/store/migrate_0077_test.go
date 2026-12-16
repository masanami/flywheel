package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// 問いの位置の列（position_body_chars・position_activity_count）を足す移行（版 77。docs/features/chat-session.md の S3）。
const migrationChatPromptPosition = 77

func TestMigrations_0077_ChatPromptPosition_AddsNullableColumnsAndKeepsExistingRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationChatPromptPosition-1)
	old, err := Open(path, migrationsUpTo(t, migrationChatPromptPosition-1))
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		stmts := []string{
			`INSERT INTO chat_session (id, engine_session, engine_started, started_at) VALUES (1, 's', 1, '2026-01-01T00:00:00.000Z')`,
			`INSERT INTO chat_message (id, session_id, role, body, state, activity, created_at) VALUES (1, 1, 'orchestrator', '返事', 'done', '[]', '2026-01-01T00:00:00.000Z')`,
			`INSERT INTO chat_prompt (id, message_id, request_id, kind, tool, target, questions, state, answer, created_at, answered_at)
				VALUES (1, 1, 'r1', 'question', 'AskUserQuestion', '', '[{"question":"q","options":[],"multi_select":false}]', 'answered', '{"answers":{"q":"a"}}', '2026-01-01T00:00:01.000Z', '2026-01-01T00:00:02.000Z')`,
			`INSERT INTO chat_prompt (id, message_id, request_id, kind, tool, target, state, answer, created_at, answered_at)
				VALUES (2, 1, 'r2', 'permission', 'Bash', 'ls', 'allowed', '{"decision":"allow","message":null}', '2026-01-01T00:00:03.000Z', '2026-01-01T00:00:04.000Z')`,
			`INSERT INTO chat_prompt (id, message_id, request_id, kind, tool, target, state, answer, created_at, answered_at)
				VALUES (3, 1, 'r3', 'permission', 'Bash', 'rm', 'denied', '{"decision":"deny","message":"no"}', '2026-01-01T00:00:05.000Z', '2026-01-01T00:00:06.000Z')`,
		}
		for _, s := range stmts {
			if _, err := tx.Exec(s); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed an answered question, an allowed and a denied permission prompt: %v", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationChatPromptPosition))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationChatPromptPosition {
		t.Errorf("user_version = %d, want %d", got, migrationChatPromptPosition)
	}
	info := tableColumnInfo(t, db, "chat_prompt")
	for _, col := range []string{"position_body_chars", "position_activity_count"} {
		if notNull, ok := info[col]; !ok || notNull {
			t.Errorf("chat_prompt.%s: present=%v notnull=%v, want a nullable column", col, ok, notNull)
		}
	}
	type row struct {
		id                       int64
		kind, state, answer      string
		bodyChars, activityCount sql.NullInt64
	}
	var got []row
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, kind, state, answer, position_body_chars, position_activity_count FROM chat_prompt ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.kind, &r.state, &r.answer, &r.bodyChars, &r.activityCount); err != nil {
				return err
			}
			got = append(got, r)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	want := []struct{ kind, state, answer string }{
		{"question", "answered", `{"answers":{"q":"a"}}`},
		{"permission", "allowed", `{"decision":"allow","message":null}`},
		{"permission", "denied", `{"decision":"deny","message":"no"}`},
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %d, want %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.kind != w.kind || g.state != w.state || g.answer != w.answer {
			t.Errorf("row %d = (%s, %s, %s), want (%s, %s, %s): the existing values must not change", g.id, g.kind, g.state, g.answer, w.kind, w.state, w.answer)
		}
		if g.bodyChars.Valid || g.activityCount.Valid {
			t.Errorf("row %d position = (%v, %v), want both NULL (past rows are not backfilled)", g.id, g.bodyChars, g.activityCount)
		}
	}
}

func TestMigrations_0077_ChatPromptPosition_ColumnChecksKeepTheTwoValuesTogether(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "flywheel.db"), migrationsUpTo(t, migrationChatPromptPosition))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		for _, s := range []string{
			`INSERT INTO chat_session (id, engine_session, engine_started, started_at) VALUES (1, 's', 1, 't')`,
			`INSERT INTO chat_message (id, session_id, role, body, state, activity, created_at) VALUES (1, 1, 'orchestrator', 'x', 'replying', '[]', 't')`,
		} {
			if _, err := tx.Exec(s); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name         string
		body, tools  string
		wantAccepted bool
	}{
		{"both NULL", "NULL", "NULL", true},
		{"both zero (a question before any text or tool)", "0", "0", true},
		{"both positive", "12", "3", true},
		{"only the body chars", "5", "NULL", false},
		{"only the activity count", "NULL", "5", false},
		{"negative body chars", "-1", "0", false},
		{"negative activity count", "0", "-1", false},
	}
	for i, c := range cases {
		err := db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO chat_prompt (message_id, request_id, kind, tool, target, state, created_at, position_body_chars, position_activity_count)
				VALUES (1, 'r' || ?, 'question', 'AskUserQuestion', '', 'pending', 't', `+c.body+`, `+c.tools+`)`, i)
			return err
		})
		if accepted := err == nil; accepted != c.wantAccepted {
			t.Errorf("%s: accepted = %v (err = %v), want %v", c.name, accepted, err, c.wantAccepted)
		}
	}
}
