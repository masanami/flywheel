package store

import (
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
)

// ベンチマークの表が無い前の版の DB も、そのまま開いて使え、記録は残る。
func TestOpensStoreWithoutBenches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flywheel.db")
	db, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(func(t *Tx) error { return Insert(t, &domain.Request{Title: "前からある仕事"}) }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("DROP TABLE benches"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 { // 何度開いても同じ
		if db, err = Open(path, false); err != nil {
			t.Fatal(err)
		}
		if err := db.Write(func(tx *Tx) error {
			q, err := List[domain.Request](tx)
			if err != nil || len(q) != 1 {
				t.Errorf("前の記録 = %+v %v", q, err)
			}
			return Insert(tx, &domain.Bench{Title: "ベンチマーク"})
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
