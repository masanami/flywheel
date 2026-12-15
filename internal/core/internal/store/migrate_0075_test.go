package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestChatWaitingMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 74)
	old, err := Open(path, migrationsUpTo(t, 74))
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO chat_session(id,engine_session,started_at) VALUES(1,'s','now');
INSERT INTO chat_message(id,session_id,role,body,state,created_at) VALUES(1,1,'flywheel','old','done','now')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, migrationsUpTo(t, 75))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if v := userVersion(t, db); v != 75 {
		t.Fatalf("version %d, want 75", v)
	}
	if err := db.Write(t.Context(), func(tx *sql.Tx) error {
		var body string
		var n int
		if err := tx.QueryRow(`SELECT body,(SELECT count(*) FROM chat_waiting_notified)+(SELECT count(*) FROM chat_provisional_prompt) FROM chat_message WHERE id=1`).Scan(&body, &n); err != nil {
			return err
		}
		if body != "old" || n != 0 {
			t.Errorf("body %q, marks %d", body, n)
		}
		if _, err := tx.Exec(`INSERT INTO chat_waiting_notified VALUES('a',1,'now'),('b',1,'now'); INSERT INTO chat_provisional_prompt VALUES(1)`); err != nil {
			return err
		}
		for _, q := range []string{`INSERT INTO chat_waiting_notified VALUES('a',1,'later')`, `INSERT INTO chat_waiting_notified VALUES('c',2,'now')`, `INSERT INTO chat_provisional_prompt VALUES(2)`, `INSERT INTO chat_provisional_prompt VALUES(1)`} {
			if _, err := tx.Exec(q); err == nil {
				t.Errorf("accepted %s", q)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
