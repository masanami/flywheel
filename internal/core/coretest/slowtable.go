package coretest

import (
	"database/sql"
	"database/sql/driver"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"modernc.org/sqlite"
)

// SlowTable は、表を「1 行目を読むところで止まる view」に差し替えた状態。
// 取り消しの試験が、ストアの読み取りが実際に走っている間に要求を取り消すために使う。
type SlowTable struct {
	// Started は、ストアの読み取りが走り出して止まったときに閉じる。
	Started   chan struct{}
	releaseCh chan struct{}
	once      sync.Once
	restore   func()
}

// Release は止めを解く。
func (h *SlowTable) Release() { h.once.Do(func() { close(h.releaseCh) }) }

// Restore は止めを解き、元の表に戻す（テストの終わりにも呼ばれる。何度呼んでもよい）。
func (h *SlowTable) Restore() { h.restore() }

var (
	slowMu   sync.Mutex
	slowHook *SlowTable
)

func init() {
	sqlite.MustRegisterScalarFunction("fw_block", 0, func(_ *sqlite.FunctionContext, _ []driver.Value) (driver.Value, error) {
		slowMu.Lock()
		h := slowHook
		slowMu.Unlock()
		if h == nil {
			return int64(1), nil
		}
		select {
		case <-h.Started:
		default:
			close(h.Started)
		}
		<-h.releaseCh
		for range 1000 { // 取り消しの割り込みが伝わるのを待つ（時間ではなく、実行権の譲りで）
			runtime.Gosched()
		}
		return int64(1), nil
	})
}

// NewSlowTable は ws のストアの表 table を、1 行目を読むところで止まる view に差し替える。表に行が要る。
func NewSlowTable(t *testing.T, ws, table string) *SlowTable {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(ws, ".flywheel", "flywheel.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec("PRAGMA legacy_alter_table = ON") // 外部キーの参照先の名前を書き換えない
	exec("ALTER TABLE " + table + " RENAME TO " + table + "_real")
	exec("CREATE VIEW " + table + " AS SELECT * FROM " + table + "_real WHERE fw_block()")
	h := &SlowTable{Started: make(chan struct{}), releaseCh: make(chan struct{})}
	restored := false
	h.restore = func() {
		if restored {
			return
		}
		restored = true
		h.Release()
		slowMu.Lock()
		slowHook = nil
		slowMu.Unlock()
		exec("DROP VIEW " + table)
		exec("ALTER TABLE " + table + "_real RENAME TO " + table)
		_ = db.Close()
	}
	slowMu.Lock()
	slowHook = h
	slowMu.Unlock()
	t.Cleanup(h.restore)
	return h
}
