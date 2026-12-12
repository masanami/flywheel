package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// フローの版のハッシュのスキーマ（版 67）。contract_run.definition_content_sha256。
const migrationContractRunContentHashVersion = 67

// allContractRunValues は contract_run の全行を、列の名前を指定した値の文字列にする（列は引数の順）。
func allContractRunValues(t *testing.T, db *DB, cols []string) string {
	t.Helper()
	var out strings.Builder
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT ` + strings.Join(cols, ", ") + ` FROM contract_run ORDER BY id`)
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
			_, _ = fmt.Fprintf(&out, "%v\n", vals)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// AC-f6c801ad: 列を足すマイグレーションの前後で、既存の contract_run の行の値は変わらない。新しい列は NULL。
func TestMigrations_0067_ContractRunContentHash(t *testing.T) {
	const ts = "'2026-01-01T00:00:00Z'"
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationContractRunContentHashVersion-1)
	old, err := Open(path, migrationsUpTo(t, migrationContractRunContentHashVersion-1))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tableColumnInfo(t, old, "contract_run")["definition_content_sha256"]; ok {
		t.Fatal("contract_run.definition_content_sha256 exists before the migration")
	}
	insertChallenge(t, old, "a")
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO cycle (trigger, started_at, budget_usd, spent_usd) VALUES ('manual', ` + ts + `, 1, 0)`,
			`INSERT INTO run (cycle_id, kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket)
			 VALUES (1, 'delegation', 1, 1, 's1', 1, 'h', ` + ts + `, ` + ts + `, ` + ts + `, 'succeeded', 1, 'impl')`,
			`INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd, started_at, observed_at, definition_source, definition_sha256)
			 VALUES (1, 'tool', 'ext-1', 1, 'running', 's', 1500000, 5000000, ` + ts + `, ` + ts + `, 'builtin', '` + strings.Repeat("a", 64) + `')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var cols []string
	if err := old.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT name FROM pragma_table_info('contract_run') ORDER BY cid`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				return err
			}
			cols = append(cols, c)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	before := allContractRunValues(t, old, cols)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationContractRunContentHashVersion))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationContractRunContentHashVersion {
		t.Errorf("user_version = %d, want %d", got, migrationContractRunContentHashVersion)
	}
	if nn, ok := tableColumnInfo(t, db, "contract_run")["definition_content_sha256"]; !ok || nn {
		t.Errorf("contract_run.definition_content_sha256: present=%v notnull=%v; want present and nullable", ok, nn)
	}
	if after := allContractRunValues(t, db, cols); after != before {
		t.Errorf("contract_run rows changed:\n%s\nwant\n%s", after, before)
	}
	var sum sql.NullString
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT definition_content_sha256 FROM contract_run WHERE id = 1`).Scan(&sum)
	}); err != nil {
		t.Fatal(err)
	}
	if sum.Valid {
		t.Errorf("existing row: definition_content_sha256 = %q, want NULL", sum.String)
	}
}
