package store

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// chatAdditionVersion は chat_addition を足す移行の版。番号は先に入る移行に合わせて振り直すので、ファイルの名前から引く。
func chatAdditionVersion(t *testing.T) int {
	t.Helper()
	entries, err := fs.ReadDir(embeddedMigrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "_chat_addition.sql") {
			v, err := migrationVersion(e.Name())
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	t.Fatal("the chat_addition migration is missing")
	return 0
}

// 1 つ前の版のストアを開くと chat_addition の移行が当たり、既存の発言の delivery は空になり、chat_addition の表が
// 足される。chat_addition の state は queued・sent の 2 値だけを受け、ref は重ならない。
func TestMigrations_ChatAddition(t *testing.T) {
	ctx := context.Background()
	v := chatAdditionVersion(t)
	path := filepath.Join(t.TempDir(), "flywheel.db")
	old, err := Open(path, migrationsUpTo(t, v-1))
	if err != nil {
		t.Fatal(err)
	}
	err = old.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO chat_session (engine_session, engine_started, started_at) VALUES ('s', 1, 't')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO chat_message (session_id, role, body, state, created_at) VALUES (1, 'owner', 'x', 'done', 't')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, migrationsUpTo(t, v))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	cols := tableColumnInfo(t, db, "chat_addition")
	for _, c := range []string{"id", "session_id", "ref", "body", "state", "viewing_challenge_id", "viewing_task_id", "viewing_title", "created_at"} {
		if _, ok := cols[c]; !ok {
			t.Errorf("chat_addition.%s missing", c)
		}
	}
	err = db.Read(ctx, func(tx *sql.Tx) error {
		var delivery string
		if err := tx.QueryRow(`SELECT delivery FROM chat_message WHERE id = 1`).Scan(&delivery); err != nil {
			return err
		}
		if delivery != "" {
			t.Errorf("delivery of an existing message = %q, want empty", delivery)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	insert := func(ref, state string) error {
		return db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO chat_addition (session_id, ref, body, state, created_at) VALUES (1, ?, 'b', ?, 't')`, ref, state)
			return err
		})
	}
	if err := insert("a", "queued"); err != nil {
		t.Fatal(err)
	}
	if err := insert("b", "sent"); err != nil {
		t.Fatal(err)
	}
	if insert("c", "bogus") == nil {
		t.Error("state outside queued|sent was accepted")
	}
	if insert("a", "queued") == nil {
		t.Error("a duplicate ref was accepted")
	}
}
