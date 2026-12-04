package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// スキーマ版 55 のストアを開くと 0056 が当たり、contract_run.quality_gate が足されて、過去の行は NULL のまま残る（#1520）。
func TestMigrations_0056_ContractRunQualityGate(t *testing.T) {
	const ts = "'2026-01-01T00:00:00Z'"
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, 55) // 旧い版までの適用済みの雛形の複製（flywheel#1534）
	old, err := Open(path, migrationsUpTo(t, 55))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tableColumnInfo(t, old, "contract_run")["quality_gate"]; ok {
		t.Fatal("contract_run.quality_gate exists before the migration")
	}
	insertChallenge(t, old, "a")
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO cycle (trigger, started_at, budget_usd, spent_usd) VALUES ('manual', ` + ts + `, 1, 0)`,
			`INSERT INTO run (cycle_id, kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket)
			 VALUES (1, 'delegation', 1, 1, 's1', 1, 'h', ` + ts + `, ` + ts + `, ` + ts + `, 'succeeded', 1, 'impl')`,
			`INSERT INTO contract_run (challenge_id, connector_id, external_run_id, start_run_id, state, summary, cost_usd, max_budget_usd, started_at, observed_at)
			 VALUES (1, 'tool', 'ext-1', 1, 'running', 's', 1500000, 5000000, ` + ts + `, ` + ts + `)`,
		} {
			if _, err := tx.Exec(q); err != nil {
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
	db, err := Open(path, migrationsUpTo(t, 56))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != 56 {
		t.Errorf("user_version = %d, want 56", got)
	}
	if _, ok := tableColumnInfo(t, db, "contract_run")["quality_gate"]; !ok {
		t.Fatal("contract_run.quality_gate is missing after the migration")
	}
	var g sql.NullString
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT quality_gate FROM contract_run WHERE id = 1`).Scan(&g)
	}); err != nil {
		t.Fatal(err)
	}
	if g.Valid {
		t.Errorf("quality_gate of a past row = %q, want NULL", g.String)
	}
}
