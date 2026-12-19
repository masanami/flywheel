package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// 仮決め（provisional_decision）に区分（review_class）と、行ごとの表示の値（summary・reason・alternatives）を足す移行（版 82。
// docs/features/supervisor-provisional-decisions.md の S5・決定 14）。
const migrationProvisionalReviewClass = 82

type provisionalSeedRow struct {
	kind, status, confirmedAt, correction string
}

// 版 81 のスキーマで、種類 approve_plan・answer（未確認・確かめ済み・直し済み）・proceed・split_followup・replan の行を作ってから移行すると、
// approve_plan だけが record_only、ほかは review。状態・確かめた時刻・直しの値は変わらず、要約・理由・ほかの案は NULL のまま。
func TestMigrations_0082_ProvisionalReviewClass_OnlyApprovePlanBecomesRecordOnly(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "flywheel.db")
	copyStoreAtVersion(t, path, migrationProvisionalReviewClass-1)
	old, err := Open(path, migrationsUpTo(t, migrationProvisionalReviewClass-1))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tableColumnInfo(t, old, "provisional_decision")["review_class"]; ok {
		t.Fatal("review_class exists before the migration")
	}
	insertChallenge(t, old, "a")
	seeds := []provisionalSeedRow{
		{kind: "approve_plan", status: "pending"},
		{kind: "answer", status: "pending"},
		{kind: "answer", status: "confirmed", confirmedAt: "2026-01-02T00:00:00.000Z"},
		{kind: "answer", status: "corrected", confirmedAt: "2026-01-03T00:00:00.000Z", correction: "こう直す"},
		{kind: "proceed", status: "pending"},
		{kind: "split_followup", status: "pending"},
		{kind: "replan", status: "pending"},
		{kind: "approve_plan", status: "confirmed", confirmedAt: "2026-01-04T00:00:00.000Z"},
	}
	if err := old.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO cycle (id, trigger, started_at, budget_usd) VALUES (1, 'manual', '2026-01-01T00:00:00.000Z', 100)`); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at)
			VALUES (1, 1, 'child_question', 'answer', 'f', '', '[]', 'executed', '2026-01-01T00:00:00.000Z')`); err != nil {
			return err
		}
		for i, s := range seeds {
			var at, correction, effect any
			if s.confirmedAt != "" {
				at = s.confirmedAt
			}
			if s.correction != "" {
				correction, effect = s.correction, "none"
			}
			if _, err := tx.Exec(`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, question_index, kind, questions, decision, basis, recorded_at, status, confirmed_at, correction, correction_effect)
				VALUES (1, 1, ?, ?, '[]', 'd', '[]', '2026-01-01T00:00:00.000Z', ?, ?, ?, ?)`, i, s.kind, s.status, at, correction, effect); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed the old provisional decisions: %v", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := Open(path, migrationsUpTo(t, migrationProvisionalReviewClass))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := userVersion(t, db); got != migrationProvisionalReviewClass {
		t.Errorf("user_version = %d, want %d", got, migrationProvisionalReviewClass)
	}
	info := tableColumnInfo(t, db, "provisional_decision")
	if notNull, ok := info["review_class"]; !ok || !notNull {
		t.Errorf("review_class: present=%v notnull=%v, want a NOT NULL column", ok, notNull)
	}
	for _, col := range []string{"summary", "reason", "alternatives"} {
		if notNull, ok := info[col]; !ok || notNull {
			t.Errorf("%s: present=%v notnull=%v, want a nullable column", col, ok, notNull)
		}
	}
	type row struct {
		kind, class, status           string
		confirmedAt, correction       sql.NullString
		summary, reason, alternatives sql.NullString
	}
	var got []row
	if err := db.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT kind, review_class, status, confirmed_at, correction, summary, reason, alternatives FROM provisional_decision ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.kind, &r.class, &r.status, &r.confirmedAt, &r.correction, &r.summary, &r.reason, &r.alternatives); err != nil {
				return err
			}
			got = append(got, r)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(seeds) {
		t.Fatalf("rows = %d, want %d", len(got), len(seeds))
	}
	for i, s := range seeds {
		want := "review"
		if s.kind == "approve_plan" {
			want = "record_only"
		}
		r := got[i]
		if r.kind != s.kind || r.class != want {
			t.Errorf("row %d: kind %q class %q, want %q class %q", i+1, r.kind, r.class, s.kind, want)
		}
		if r.status != s.status || r.confirmedAt.String != s.confirmedAt || r.correction.String != s.correction {
			t.Errorf("row %d: status/confirmed_at/correction = %q/%q/%q, want them unchanged (%q/%q/%q)", i+1, r.status, r.confirmedAt.String, r.correction.String, s.status, s.confirmedAt, s.correction)
		}
		if r.summary.Valid || r.reason.Valid || r.alternatives.Valid {
			t.Errorf("row %d: summary/reason/alternatives = %v/%v/%v, want them left NULL (composed when read)", i+1, r.summary, r.reason, r.alternatives)
		}
	}
	// 区分は 2 つの値だけ。空・知らない値・NULL は入らない。
	for name, class := range map[string]any{"empty": "", "unknown": "important", "null": nil} {
		err := db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, question_index, kind, questions, decision, basis, recorded_at, status, review_class)
				VALUES (1, 1, 99, 'answer', '[]', 'd', '[]', '2026-01-01T00:00:00.000Z', 'pending', ?)`, class)
			return err
		})
		if err == nil {
			t.Errorf("a %s review_class was accepted", name)
		}
	}
}
