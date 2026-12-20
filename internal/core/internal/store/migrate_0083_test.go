package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// chat_message に種類の列 kind を足す移行（版 83。docs/features/chat-session.md の S5）。
const migrationChatMessageKind = 83

// 版 82 のスキーマで作った発言の行は、移行しても書き換わらず、種類は空になる。移行の後は compact を入れられ、ほかの値は入れられない。
func TestMigrations_0083_ChatMessageKind_ExistingRowsStayAndKindIsRestricted(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationChatMessageKind-1)
	old, err := Open(path, migrationsUpTo(t, migrationChatMessageKind-1))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tableColumnInfo(t, old, "chat_message")["kind"]; ok {
		t.Fatal("kind exists before the migration")
	}
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO chat_session (engine_session, engine_started, started_at) VALUES ('s', 1, '2026-12-01T00:00:00.000Z')`); err != nil {
			return err
		}
		for i, role := range []string{"owner", "orchestrator"} {
			if _, err := tx.Exec(`INSERT INTO chat_message (session_id, role, body, state, created_at) VALUES (1, ?, ?, 'done', '2026-12-01T00:00:00.000Z')`, role, []string{"発言", "返事"}[i]); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationChatMessageKind))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationChatMessageKind {
		t.Errorf("user_version = %d, want %d", got, migrationChatMessageKind)
	}
	if notNull, ok := tableColumnInfo(t, db, "chat_message")["kind"]; !ok || !notNull {
		t.Errorf("kind: present=%v notnull=%v, want a NOT NULL column", ok, notNull)
	}
	var bodies, kinds string
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT group_concat(body, ','), group_concat(kind, ',') FROM (SELECT body, kind FROM chat_message ORDER BY id)`).Scan(&bodies, &kinds)
	}); err != nil {
		t.Fatal(err)
	}
	if bodies != "発言,返事" || kinds != "," {
		t.Errorf("rows after the migration = bodies %q kinds %q, want the same bodies and empty kinds", bodies, kinds)
	}
	err = db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO chat_message (session_id, role, body, state, created_at, kind) VALUES (1, 'owner', '/compact', 'done', '2026-12-01T00:00:00.000Z', 'compact')`); err != nil {
			t.Errorf("kind compact is refused: %v", err)
		}
		_, err := tx.Exec(`INSERT INTO chat_message (session_id, role, body, state, created_at, kind) VALUES (1, 'owner', 'x', 'done', '2026-12-01T00:00:00.000Z', 'other')`)
		return err
	})
	if err == nil {
		t.Error("kind other is accepted, want the CHECK to refuse it")
	}
}
