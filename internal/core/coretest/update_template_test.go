package coretest_test

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"testing"

	"github.com/masanami/flywheel/internal/core/coretest"
	"github.com/masanami/flywheel/internal/core/internal/store"
	_ "modernc.org/sqlite"
)

func templateDB(workspace string) string {
	return filepath.Join(workspace, ".flywheel", "flywheel.db")
}

// schemaOf は sqlite_master の（種別・名前・SQL）を名前順に読む。
func schemaOf(t *testing.T, path string) [][3]string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT type, name, COALESCE(sql,'') FROM sqlite_master ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out [][3]string
	for rows.Next() {
		var r [3]string
		if err := rows.Scan(&r[0], &r[1], &r[2]); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// 版ごとの雛形の複製は、指定の版になっていて、版 1 から移行して作ったストアとスキーマが一致する。
// 複数の版を並列に作っても、それぞれが指定の版になる。
func TestCreateStoreAtSchema_MatchesMigratedStoreAndIsParallelSafe(t *testing.T) {
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	versions := []int{1, 2, len(ms) / 2, len(ms) - 1, len(ms)}
	var wg sync.WaitGroup
	for _, v := range versions {
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				t.Run("v"+strconv.Itoa(v), func(t *testing.T) {
					ws := t.TempDir()
					coretest.CreateStoreAtSchema(t, ws, v)
					if got := coretest.InspectUpdateSchema(t, templateDB(ws)); got != v {
						t.Errorf("user_version = %d, want %d", got, v)
					}
				})
			}()
		}
	}
	wg.Wait()
	for _, v := range versions {
		ws := t.TempDir()
		coretest.CreateStoreAtSchema(t, ws, v)
		ref := filepath.Join(t.TempDir(), "ref.db")
		db, err := store.Open(ref, ms[:v])
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if got, want := schemaOf(t, templateDB(ws)), schemaOf(t, ref); !reflect.DeepEqual(got, want) {
			t.Errorf("v%d: schema differs from a store migrated from v1", v)
		}
	}
}

// 複製への書き込みは、次の複製にも雛形にも現れない。
func TestCreateStoreAtSchema_CopyWritesDoNotLeak(t *testing.T) {
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	v := len(ms) - 1
	first := t.TempDir()
	coretest.CreateStoreAtSchema(t, first, v)
	db, err := sql.Open("sqlite", templateDB(first))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE leak_marker (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	second := t.TempDir()
	coretest.CreateStoreAtSchema(t, second, v)
	for _, r := range schemaOf(t, templateDB(second)) {
		if r[1] == "leak_marker" {
			t.Fatal("a write to one copy appeared in the next copy")
		}
	}
	if got := coretest.InspectUpdateSchema(t, templateDB(second)); got != v {
		t.Errorf("user_version = %d, want %d", got, v)
	}
}
