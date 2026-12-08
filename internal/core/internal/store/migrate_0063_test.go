package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// storeColumns はストアの全表の列を「表.列 型 notnull」の一覧で返す。
func storeColumns(t *testing.T, db *DB) []string {
	t.Helper()
	var out []string
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT m.name, p.name, p.type, p."notnull" FROM sqlite_master m JOIN pragma_table_info(m.name) p
			WHERE m.type = 'table' ORDER BY m.name, p.cid`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var table, col, typ string
			var notNull int
			if err := rows.Scan(&table, &col, &typ, &notNull); err != nil {
				return err
			}
			out = append(out, fmt.Sprintf("%s.%s %s %d", table, col, typ, notNull))
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// tableValues は表 table の、列 cols の値を主キーの順の文字列にする。
func tableValues(t *testing.T, db *DB, table string, cols []string) []string {
	t.Helper()
	var out []string
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT ` + strings.Join(cols, ", ") + ` FROM ` + table + ` ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return err
			}
			out = append(out, fmt.Sprint(vals...))
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// スキーマ版 62 のストアへ 0063 を当てると、版が 1 つ上がり、足されるのは cycle の 3 列（どれも NULL 可）だけで、
// 上げる前からある周・課題・承認・保留・実行の記録の行の数と値は変わらない。
func TestMigrations_0063_AddsOnlyTheCycleSideColumns(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	old, err := Open(path, migrationsUpTo(t, 62))
	if err != nil {
		t.Fatal(err)
	}
	const at = "2026-12-01T00:00:00.000Z"
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('a', 'in_progress', 'alice', '` + at + `', '` + at + `')`,
			`INSERT INTO approval (challenge_id, kind, decision, target_version, plan_version, actor, channel, verification, decided_at) VALUES (1, 'plan', 'approved', 3, 1, 'alice', 'cli', 'tty_confirm', '` + at + `')`,
			`INSERT INTO hold (challenge_id, question, from_status, raised_at) VALUES (1, 'q', 'in_progress', '` + at + `')`,
			`INSERT INTO cycle (trigger, started_at, ended_at, result, budget_usd, spent_usd) VALUES ('manual', '` + at + `', '` + at + `', 'completed', 10, 1)`,
			`INSERT INTO cycle (trigger, started_at, budget_usd, spent_usd) VALUES ('run', '` + at + `', 10, 0)`,
			`INSERT INTO run (kind, cycle_id, challenge_id, challenge_version, session_id, pid, host, started_at, heartbeat_at, max_budget_usd, budget_bucket) VALUES ('delegate', 1, 1, 1, 's', 1, 'h', '` + at + `', '` + at + `', 5, 'impl')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return fmt.Errorf("%s: %w", q, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	colsBefore := storeColumns(t, old)
	tables := []string{"cycle", "challenge", "approval", "hold", "run"}
	cols := map[string][]string{}
	for _, c := range colsBefore {
		table, rest, _ := strings.Cut(c, ".")
		name, _, _ := strings.Cut(rest, " ")
		cols[table] = append(cols[table], `"`+name+`"`)
	}
	values := map[string][]string{}
	for _, table := range tables {
		values[table] = tableValues(t, old, table, cols[table])
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, 63))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != 63 {
		t.Fatalf("user_version = %d, want 63", got)
	}
	var added []string
	colsAfter := storeColumns(t, db)
	for _, c := range colsAfter {
		if !slices.Contains(colsBefore, c) {
			added = append(added, c)
		}
	}
	want := []string{"cycle.side TEXT 0", "cycle.halt_reason TEXT 0", "cycle.halted_at TEXT 0"}
	if !slices.Equal(added, want) || len(colsAfter) != len(colsBefore)+len(want) {
		t.Fatalf("added columns = %q (before %d, after %d), want %q", added, len(colsBefore), len(colsAfter), want)
	}
	for _, table := range tables {
		if got := tableValues(t, db, table, cols[table]); !slices.Equal(got, values[table]) {
			t.Errorf("%s rows changed:\n%q\n%q", table, values[table], got)
		}
	}
	got := tableValues(t, db, "cycle", []string{"side", "halt_reason", "halted_at"})
	if !slices.Equal(got, []string{"<nil> <nil> <nil>", "<nil> <nil> <nil>"}) {
		t.Errorf("new columns of old cycle rows = %q, want NULL", got)
	}
}
