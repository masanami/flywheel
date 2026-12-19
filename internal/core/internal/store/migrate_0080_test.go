package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

type chatValueTimesRow struct {
	session, effort, actualEffort, actualModel string
	tokens, window                             int
	modelAt, effortAt, contextAt               string
}

func chatValueTimesAt(t *testing.T, upTo int, seed func(tx *sql.Tx) error) map[string]chatValueTimesRow {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 79)
	old, err := Open(path, migrationsUpTo(t, 79))
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Write(ctx, seed); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path, migrationsUpTo(t, upTo))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()
	rows := map[string]chatValueTimesRow{}
	if err := upgraded.Read(ctx, func(tx *sql.Tx) error {
		r, err := tx.Query(`SELECT engine_session, effort, actual_model, actual_effort, context_input_tokens, context_window, usage_measured_at, actual_effort_measured_at, context_measured_at FROM chat_session`)
		if err != nil {
			return err
		}
		defer func() { _ = r.Close() }()
		for r.Next() {
			var v chatValueTimesRow
			if err := r.Scan(&v.session, &v.effort, &v.actualModel, &v.actualEffort, &v.tokens, &v.window, &v.modelAt, &v.effortAt, &v.contextAt); err != nil {
				return err
			}
			rows[v.session] = v
		}
		return r.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestMigrations_0080_ChatValueTimesCopyOnlyForPresentValues(t *testing.T) {
	const at = "2026-12-01T00:00:00.000Z"
	rows := chatValueTimesAt(t, 80, func(tx *sql.Tx) error {
		for _, q := range []string{
			// 3 つの値がそろっている行。
			`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at, actual_model, actual_effort, context_input_tokens, context_window, usage_measured_at) VALUES ('full', 1, '` + at + `', '` + at + `', 'sonnet', 'high', 500, 1000, '` + at + `')`,
			// 値の無い行。
			`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at) VALUES ('none', 1, '` + at + `', '` + at + `')`,
			// 次の発言の設定の effort だけがあり、実効 effort は空の行。
			`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at, effort, actual_model, context_input_tokens, context_window, usage_measured_at) VALUES ('setting', 1, '` + at + `', '` + at + `', 'max', 'sonnet', 10, 1000, '` + at + `')`,
			// 窓が 0 で入力の量だけがある行。
			`INSERT INTO chat_session (engine_session, engine_started, started_at, closed_at, actual_model, actual_effort, context_input_tokens, context_window, usage_measured_at) VALUES ('nowindow', 1, '` + at + `', '` + at + `', 'sonnet', 'low', 42, 0, '` + at + `')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	})
	want := map[string]chatValueTimesRow{
		"full":     {session: "full", actualModel: "sonnet", actualEffort: "high", tokens: 500, window: 1000, modelAt: at, effortAt: at, contextAt: at},
		"none":     {session: "none"},
		"setting":  {session: "setting", effort: "max", actualModel: "sonnet", tokens: 10, window: 1000, modelAt: at, contextAt: at},
		"nowindow": {session: "nowindow", actualModel: "sonnet", actualEffort: "low", tokens: 42, modelAt: at, effortAt: at},
	}
	for name, w := range want {
		if rows[name] != w {
			t.Errorf("%s: got %+v, want %+v", name, rows[name], w)
		}
	}
}

func TestMigrations_0080_RateLimitTableStartsEmptyAndRejectsBadRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 79)
	st, err := Open(path, migrationsUpTo(t, 80))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := st.Read(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM chat_rate_limit`).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("chat_rate_limit has %d rows, want 0", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for name, q := range map[string]string{
		"unknown engine": `INSERT INTO chat_rate_limit VALUES ('gemini', 'session', 1, NULL, 't')`,
		"unknown kind":   `INSERT INTO chat_rate_limit VALUES ('claude', 'primary', 1, NULL, 't')`,
		"percent over":   `INSERT INTO chat_rate_limit VALUES ('claude', 'session', 100.5, NULL, 't')`,
		"percent under":  `INSERT INTO chat_rate_limit VALUES ('claude', 'session', -1, NULL, 't')`,
	} {
		err := st.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(q); return err })
		if err == nil {
			t.Errorf("%s: row was accepted", name)
		}
	}
}
