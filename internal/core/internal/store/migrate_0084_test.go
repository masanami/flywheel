package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// 一覧・状況・あなた待ちの読み取りのために索引だけを足す移行（版 84。docs/features/screen-refresh.md）。
const migrationHistoryIndexes = 84

// dumpAllTables は、ストアのすべての表の全行を、表名の昇順・rowid の昇順で文字列にして返す（書き出しの中身の比較用）。
func dumpAllTables(t *testing.T, db *DB) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
		if err != nil {
			return err
		}
		var tables []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				_ = rows.Close()
				return err
			}
			tables = append(tables, n)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, name := range tables {
			r, err := tx.Query(`SELECT * FROM "` + name + `" ORDER BY rowid`)
			if err != nil {
				// rowid の無い表（WITHOUT ROWID）は順序を付けずに読む
				if r, err = tx.Query(`SELECT * FROM "` + name + `"`); err != nil {
					return err
				}
			}
			cols, _ := r.Columns()
			for r.Next() {
				vals := make([]any, len(cols))
				ptrs := make([]any, len(cols))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err := r.Scan(ptrs...); err != nil {
					_ = r.Close()
					return err
				}
				parts := make([]string, len(vals))
				for i, v := range vals {
					parts[i] = fmt.Sprintf("%v", v)
				}
				out[name] = append(out[name], strings.Join(parts, "\x1f"))
			}
			if err := r.Close(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func indexNames(t *testing.T, db *DB) map[string]bool {
	t.Helper()
	got := map[string]bool{}
	if err := db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT name FROM sqlite_master WHERE type = 'index'`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return err
			}
			got[n] = true
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

// 版 83 のストアから移行すると、記録は 1 行も変わらず（すべての表の全行が移行の前と同じ）、索引だけが増える。
func TestMigrations_0084_HistoryIndexes_RowsUnchangedAndOnlyIndexesAdded(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationHistoryIndexes-1)
	old, err := Open(path, migrationsUpTo(t, migrationHistoryIndexes-1))
	if err != nil {
		t.Fatal(err)
	}
	const at = "2026-12-01T00:00:00.000Z"
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('c', 'in_progress', 't', ?, ?)`, at, at); err != nil {
			return err
		}
		for i := 0; i < 3; i++ {
			if _, err := tx.Exec(`INSERT INTO run (kind, challenge_id, challenge_version, session_id, pid, host, heartbeat_at, started_at, ended_at, result, max_budget_usd, budget_bucket, cost_usd, output)
				VALUES ('delegate', 1, 1, ?, 1, 'h', ?, ?, ?, 'succeeded', 1000000, 'impl', 100, 'out')`, fmt.Sprintf("s-%d", i), at, at, at); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`INSERT INTO run_artifact (run_id, kind, ref, state, base, verified_at) VALUES (3, 'pr', 'https://example.com/pr/1', 'open', 'main', ?)`, at); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO hold (challenge_id, question, from_status, raised_at, run_id) VALUES (1, 'q', 'in_progress', ?, 2)`, at); err != nil {
			return err
		}
		for _, action := range []string{"update", "withdraw"} {
			if _, err := tx.Exec(`INSERT INTO activity (at, actor, channel, verification, entity, entity_id, action, after) VALUES (?, 'a', 'cli', 'none', 'challenge', 1, ?, '{"last_occurrence_id":3}')`, at, action); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before := dumpAllTables(t, old)
	oldIndexes := indexNames(t, old)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationHistoryIndexes))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationHistoryIndexes {
		t.Errorf("user_version = %d, want %d", got, migrationHistoryIndexes)
	}
	if after := dumpAllTables(t, db); !reflect.DeepEqual(before, after) {
		t.Errorf("移行の前後で表の中身が変わった\n前: %v\n後: %v", before, after)
	}
	newIndexes := indexNames(t, db)
	var added []string
	for n := range newIndexes {
		if !oldIndexes[n] {
			added = append(added, n)
		}
	}
	sort.Strings(added)
	want := []string{"idx_activity_entity_action", "idx_contract_run_challenge", "idx_contract_run_start_run", "idx_hold_run", "idx_run_artifact_run_kind",
		"idx_run_contract_failed", "idx_run_last_ended", "idx_run_open_started", "idx_run_slot_started", "idx_run_spend_challenge", "idx_run_spend_task", "idx_run_task_last_ended"}
	if !reflect.DeepEqual(added, want) {
		t.Errorf("足された索引 = %v, want %v", added, want)
	}
	for n := range oldIndexes {
		if !newIndexes[n] {
			t.Errorf("既存の索引 %s が消えた", n)
		}
	}
}
