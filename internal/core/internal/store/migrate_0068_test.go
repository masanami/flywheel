package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ベンチマーク評価のスキーマ（版 68）。benchmark_run・benchmark_trial・benchmark_trial_step。
const migrationBenchmarkVersion = 68

// columnShapes は表の列を「名前 型 NOT NULL 既定値」の形で、名前の順に返す。skip の列は除く。
func columnShapes(t *testing.T, db *DB, table string, skip ...string) []string {
	t.Helper()
	var out []string
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT name, type, "notnull", COALESCE(dflt_value, '') FROM pragma_table_info(?) ORDER BY name`, table)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var name, typ, def string
			var notNull int
			if err := rows.Scan(&name, &typ, &notNull, &def); err != nil {
				return err
			}
			if slices.Contains(skip, name) {
				continue
			}
			nn := ""
			if notNull != 0 {
				nn = " not null"
			}
			out = append(out, name+" "+typ+nn+" "+def)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// 版 67 のストアに 0068 を当てると 3 つの表が空で足され、課題・run・contract_run の列は変わらない。
// 試行のステップの記録は contract_run_step と同じ欄の形で、試行は題材 × 何回目 × フローで 1 行だけ。
func TestMigrations_0068_Benchmark(t *testing.T) {
	const ts = "'2026-01-01T00:00:00.000Z'"
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationBenchmarkVersion-1)
	old, err := Open(path, migrationsUpTo(t, migrationBenchmarkVersion-1))
	if err != nil {
		t.Fatal(err)
	}
	if len(tableColumnInfo(t, old, "benchmark_run")) != 0 {
		t.Fatal("benchmark_run exists before the migration")
	}
	insertChallenge(t, old, "a")
	untouched := []string{"challenge", "run", "contract_run", "contract_run_step"}
	before := map[string][]string{}
	for _, table := range untouched {
		before[table] = columnShapes(t, old, table)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationBenchmarkVersion))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationBenchmarkVersion {
		t.Errorf("user_version = %d, want %d", got, migrationBenchmarkVersion)
	}
	for _, table := range untouched {
		if got := columnShapes(t, db, table); !slices.Equal(got, before[table]) {
			t.Errorf("%s columns changed:\n%v\nwant\n%v", table, got, before[table])
		}
	}
	want := columnShapes(t, db, "contract_run_step", "contract_run_id")
	if got := columnShapes(t, db, "benchmark_trial_step", "benchmark_trial_id"); !slices.Equal(got, want) {
		t.Errorf("benchmark_trial_step columns:\n%v\nwant the columns of contract_run_step\n%v", got, want)
	}

	exec := func(q string) error {
		return db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(q)
			return err
		})
	}
	run := func(budget, state string) string {
		return `INSERT INTO benchmark_run (flows, set_name, set_version, repeats, budget_usd, state, heartbeat_at, created_at)
			VALUES ('["ticket"]', 'default', 'v1', 1, ` + budget + `, '` + state + `', ` + ts + `, ` + ts + `)`
	}
	if err := exec(run("1000000", "running")); err != nil {
		t.Fatal(err)
	}
	for name, q := range map[string]string{
		"zero budget": run("0", "running"),
		// 「中断」は読むときの状態で、行には書かない。
		"stored interrupted": run("1", "interrupted"),
	} {
		if err := exec(q); err == nil {
			t.Errorf("%s: insert succeeded, want a constraint violation", name)
		}
	}
	trial := func(seq, caseID, repeat, flow string) string {
		return `INSERT INTO benchmark_trial (benchmark_run_id, seq, case_id, repeat_no, flow, set_name, set_version, definition_source, definition_sha256)
			VALUES (1, ` + seq + `, '` + caseID + `', ` + repeat + `, '` + flow + `', 'default', 'v1', 'builtin', '` + strings.Repeat("a", 64) + `')`
	}
	if err := exec(trial("1", "a", "1", "ticket")); err != nil {
		t.Fatal(err)
	}
	if err := exec(trial("2", "a", "1", "ticket")); err == nil {
		t.Error("a second row for the same case, repeat and flow was inserted")
	}
	for _, q := range []string{trial("2", "a", "2", "ticket"), trial("3", "a", "1", "ticket-light"), trial("4", "b", "1", "ticket")} {
		if err := exec(q); err != nil {
			t.Errorf("insert of a different trial: %v", err)
		}
	}
}
