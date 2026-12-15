package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// 対処の記録（supervisor_action）に plan_version（NULL 可）と recommendation（空文字が既定）の 2 列を足す移行（版 71）。
const migrationSupervisorActionPlanVersion = 71

func TestMigrations_0071_SupervisorActionPlanVersion_ExistingRowsGetNullAndEmpty(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationSupervisorActionPlanVersion-1)
	old, err := Open(path, migrationsUpTo(t, migrationSupervisorActionPlanVersion-1))
	if err != nil {
		t.Fatal(err)
	}
	cols := tableColumnInfo(t, old, "supervisor_action")
	if _, ok := cols["plan_version"]; ok {
		t.Fatal("supervisor_action.plan_version exists before the migration")
	}
	insertChallenge(t, old, "a")
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO cycle (id, trigger, started_at, budget_usd) VALUES (1, 'manual', '2026-01-01T00:00:00.000Z', 100)`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at)
			VALUES (1, 1, 'verify_uncertain', 'escalate', 'f', '', '[]', 'executed', '2026-01-01T00:00:00.000Z')`)
		return err
	}); err != nil {
		t.Fatalf("seed an old supervisor_action row: %v", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationSupervisorActionPlanVersion))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationSupervisorActionPlanVersion {
		t.Errorf("user_version = %d, want %d", got, migrationSupervisorActionPlanVersion)
	}
	info := tableColumnInfo(t, db, "supervisor_action")
	if notNull, ok := info["plan_version"]; !ok || notNull {
		t.Errorf("supervisor_action.plan_version: present=%v notnull=%v, want a nullable column", ok, notNull)
	}
	if notNull, ok := info["recommendation"]; !ok || !notNull {
		t.Errorf("supervisor_action.recommendation: present=%v notnull=%v, want a NOT NULL column", ok, notNull)
	}
	var n, nullVersions, emptyRecs int
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRow(`SELECT COUNT(*), COUNT(*) - COUNT(plan_version), COALESCE(SUM(recommendation = ''), 0) FROM supervisor_action`).Scan(&n, &nullVersions, &emptyRecs)
	}); err != nil {
		t.Fatal(err)
	}
	if n != nullVersions || n != emptyRecs {
		t.Errorf("rows = %d, NULL plan_version = %d, empty recommendation = %d, want all rows NULL and empty", n, nullVersions, emptyRecs)
	}
}
