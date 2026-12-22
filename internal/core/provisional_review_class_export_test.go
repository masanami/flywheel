package core

// 仮決めの区分・要約・理由・ほかの案の列（版 79）を足したあとの、書き出しと再構築（docs/features/supervisor-provisional-decisions.md の決定 14）。
// 版 79 の書き出しは値が変わらずに往復し、版 72〜78 の書き出しは、移行と同じ規則（approve_plan だけ記録だけ、ほかは見てほしいもの。3 列は NULL）で読み込める。

import (
	"bytes"
	"context"
	"database/sql"
	"strconv"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

type provisionalExportRow struct {
	kind, class, status         string
	summary, reason, alternates sql.NullString
}

func readProvisionalRows(t *testing.T, s *Store) []provisionalExportRow {
	t.Helper()
	var out []provisionalExportRow
	if err := s.db.Read(context.Background(), func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT kind, review_class, status, summary, reason, alternatives FROM provisional_decision ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r provisionalExportRow
			if err := rows.Scan(&r.kind, &r.class, &r.status, &r.summary, &r.reason, &r.alternates); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// 区分と 3 列に値のある行は、書き出して空のストアへ読み込んでも値が同じで、書き出し直しもバイト単位で同じ。
func TestProvisionalReviewClass_ExportImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	src, _ := newWorkspaceStore(t)
	insertProvisionalRowsWithDisplay(t, src)
	want := readProvisionalRows(t, src)
	if len(want) != 2 {
		t.Fatalf("seeded rows = %d, want 2", len(want))
	}
	data := mustExport(t, src)

	dst, dir := newWorkspaceStore(t)
	if _, err := dst.Import(ctx, data); err != nil {
		t.Fatalf("import: %v", err)
	}
	got := readProvisionalRows(t, dst)
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d after import = %+v, want %+v", i+1, got[i], want[i])
		}
	}
	if !got[0].summary.Valid || got[0].class != "record_only" || got[1].class != "review" || got[1].summary.Valid {
		t.Errorf("rows = %+v, want one record_only with its display values and one review without them", got)
	}
	must(t, dst.Close())
	reopened, err := OpenWorkspace(dir)
	must(t, err)
	defer func() { _ = reopened.Close() }()
	if again := mustExport(t, reopened); !bytes.Equal(again, data) {
		t.Error("export of the imported store differs from the imported file")
	}
}

// 区分の列の無い版（72〜78）の書き出しは、この変更の後も読み込める。approve_plan の行だけが record_only、ほかは review。状態は変わらず、3 列は NULL。
// 版を上げる移行でも同じ値になる。
func TestProvisionalReviewClass_LegacyExportsStillImport(t *testing.T) {
	ctx := context.Background()
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{"approve_plan", "answer", "proceed", "split_followup", "replan"}
	for v := provisionalDecisionSchemaVersion; v < provisionalReviewClassSchemaVersion; v++ {
		t.Run(strconv.Itoa(v), func(t *testing.T) {
			t.Parallel()
			ws := t.TempDir()
			coretest.CreateStoreAtSchema(t, ws, v)
			db, err := store.OpenExisting(storeDBPath(ws), ms[:v])
			if err != nil {
				t.Fatal(err)
			}
			const at = "2026-12-01T00:00:00.000Z"
			if err := db.Write(ctx, func(tx *sql.Tx) error {
				for _, q := range []string{
					`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('t', 'unclassified', 'tester', '` + at + `', '` + at + `')`,
					`INSERT INTO cycle (id, trigger, started_at, budget_usd) VALUES (1, 'manual', '` + at + `', 100)`,
					`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at)
						VALUES (1, 1, 'child_question', 'answer', 'f', '', '[]', 'executed', '` + at + `')`,
				} {
					if _, err := tx.Exec(q); err != nil {
						return err
					}
				}
				for i, k := range kinds {
					status, confirmed := "pending", any(nil)
					if i == 1 {
						status, confirmed = "confirmed", at
					}
					if _, err := tx.Exec(`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, question_index, kind, questions, decision, basis, recorded_at, status, confirmed_at)
						VALUES (1, 1, ?, ?, '[]', 'd', '[]', ?, ?, ?)`, i, k, at, status, confirmed); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			data := mustExport(t, &Store{db: db, workspace: ws})
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			parsed, err := parseExport(data)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range parsed.tables["provisional_decision"] {
				if _, has := row["review_class"]; has {
					t.Fatalf("the version %d export already has review_class: %v", v, row)
				}
			}

			check := func(t *testing.T, s *Store) {
				t.Helper()
				got := readProvisionalRows(t, s)
				if len(got) != len(kinds) {
					t.Fatalf("rows = %d, want %d", len(got), len(kinds))
				}
				for i, k := range kinds {
					want := "review"
					if k == "approve_plan" {
						want = "record_only"
					}
					wantStatus := "pending"
					if i == 1 {
						wantStatus = "confirmed"
					}
					r := got[i]
					if r.kind != k || r.class != want || r.status != wantStatus || r.summary.Valid || r.reason.Valid || r.alternates.Valid {
						t.Errorf("row %d = %+v, want kind %s class %s status %s with the display columns NULL", i+1, r, k, want, wantStatus)
					}
				}
			}
			t.Run("import", func(t *testing.T) {
				dst, _ := newWorkspaceStore(t)
				if got, err := dst.Import(ctx, data); err != nil || got != v {
					t.Fatalf("import: version %d, err %v", got, err)
				}
				check(t, dst)
			})
			t.Run("migrate", func(t *testing.T) {
				r, err := MigrateWorkspace(ctx, ws)
				if err != nil || r.FromVersion != v || r.ToVersion < provisionalReviewClassSchemaVersion {
					t.Fatalf("migration %+v: %v", r, err)
				}
				s, err := OpenWorkspace(ws)
				must(t, err)
				defer func() { _ = s.Close() }()
				check(t, s)
			})
		})
	}
}

// 版 79 の書き出しで区分の列が欠けている・知らない値のとき、何も書かずに断る（欠けを補うのは古い版の書き出しだけ）。
func TestProvisionalReviewClass_ImportRejectsAMissingOrUnknownClass(t *testing.T) {
	src, _ := newWorkspaceStore(t)
	insertProvisionalRowsWithDisplay(t, src)
	data := mustExport(t, src)
	dst, dir := newWorkspaceStore(t)
	rowsOf := func(d map[string]any) []any { return d["tables"].(map[string]any)["provisional_decision"].([]any) }
	for name, mutate := range map[string]func(d map[string]any){
		"the column is missing": func(d map[string]any) {
			for _, r := range rowsOf(d) {
				delete(r.(map[string]any), "review_class")
			}
		},
		"an unknown class": func(d map[string]any) { rowsOf(d)[0].(map[string]any)["review_class"] = "important" },
		"a null class":     func(d map[string]any) { rowsOf(d)[0].(map[string]any)["review_class"] = nil },
	} {
		t.Run(name, func(t *testing.T) {
			assertImportRejected(t, dst, dir, replaceJSON(t, data, mutate))
		})
	}
}

// insertProvisionalRowsWithDisplay は、記録だけで 3 列に値のある行と、見てほしいもので 3 列が NULL の行を直接書く。
func insertProvisionalRowsWithDisplay(t *testing.T, s *Store) {
	t.Helper()
	const at = "2026-12-01T00:00:00.000Z"
	if err := s.db.Write(context.Background(), func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('t', 'unclassified', 'tester', '` + at + `', '` + at + `')`,
			`INSERT INTO cycle (id, trigger, started_at, budget_usd) VALUES (1, 'manual', '` + at + `', 100)`,
			`INSERT INTO supervisor_action (cycle_id, challenge_id, stop_kind, hand, findings, note, basis, result, created_at)
				VALUES (1, 1, 'child_question', 'answer', 'f', '', '[]', 'executed', '` + at + `')`,
			`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, question_index, kind, questions, decision, basis, recorded_at, status, review_class, summary, reason, alternatives)
				VALUES (1, 1, 0, 'answer', '["q"]', 'a', '[]', '` + at + `', 'pending', 'record_only', '要約 "引用"', '理由\n二行目', '["別の案","もう 1 つ"]')`,
			`INSERT INTO provisional_decision (challenge_id, supervisor_action_id, question_index, kind, questions, decision, basis, recorded_at, status, review_class)
				VALUES (1, 1, 1, 'answer', '["q2"]', 'b', '[]', '` + at + `', 'pending', 'review')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
