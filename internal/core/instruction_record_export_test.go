package core

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
)

// 版 65〜83 の書き出しは、表 instruction_record が無い書き出しとして、いまの版のストアへ読み込める（記録の無い状態として読む）。
// 既存の行は保たれる。版を上げる移行でも、同じく記録は空で既存の行は保たれる。
func TestInstructionRecord_LegacyExportsStillImport(t *testing.T) {
	ctx := context.Background()
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for v := requestDocumentSchemaVersion - 1; v < instructionRecordSchemaVersion; v++ {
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
				_, err := tx.Exec(`INSERT INTO challenge (title, status, reporter, created_at, updated_at) VALUES ('keep me', 'unclassified', 'tester', '` + at + `', '` + at + `')`)
				return err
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
			if _, has := parsed.tables["instruction_record"]; has || parsed.version != v {
				t.Fatalf("the version %d export: version %d, has instruction_record = %v", v, parsed.version, has)
			}
			check := func(t *testing.T, s *Store) {
				t.Helper()
				var title string
				var records, surveys int
				if err := s.db.Read(ctx, func(tx *sql.Tx) error {
					if err := tx.QueryRow(`SELECT title FROM challenge`).Scan(&title); err != nil {
						return err
					}
					if err := tx.QueryRow(`SELECT COUNT(*) FROM instruction_record`).Scan(&records); err != nil {
						return err
					}
					return tx.QueryRow(`SELECT COUNT(*) FROM completion_survey`).Scan(&surveys)
				}); err != nil {
					t.Fatal(err)
				}
				if title != "keep me" || records != 0 || surveys != 0 {
					t.Errorf("title = %q, instruction_record rows = %d, completion_survey rows = %d", title, records, surveys)
				}
				if got := changeLines(t, s); len(got) != 0 {
					t.Errorf("changes = %v, want none", got)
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
				if err != nil || r.FromVersion != v || r.ToVersion < instructionRecordSchemaVersion {
					t.Fatalf("migration %+v: %v", r, err)
				}
				s, err := OpenWorkspace(ws)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = s.Close() }()
				check(t, s)
			})
		})
	}
}

// 版 87 以降の書き出しで表 instruction_record が欠けているときは断る（欠けを補うのは前の版の書き出しだけ）。
func TestInstructionRecord_ImportRejectsACurrentExportWithoutTheTable(t *testing.T) {
	src, _ := newWorkspaceStore(t)
	data := mustExport(t, src)
	dst, dir := newWorkspaceStore(t)
	assertImportRejected(t, dst, dir, replaceJSON(t, data, func(d map[string]any) {
		delete(d["tables"].(map[string]any), "instruction_record")
	}))
	if !strings.Contains(string(data), `"instruction_record"`) {
		t.Fatal("the export of a current store has no instruction_record")
	}
}
