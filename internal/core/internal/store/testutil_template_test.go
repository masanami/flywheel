package store

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

// prodTemplate は本番のマイグレーションを全部適用した（最新の版の）ストアのファイルを 1 度だけ作って保持する
// （テストの用意だけを速くする。全マイグレーションの適用は -race で 1 件あたり秒単位かかる）。
// 各テストへは copyProdStore で複製して渡す。Open の「新しいファイルを作って全部適用する」動きや、
// 途中の版からの前方マイグレーションそのものを検証するテストは、このヘルパーを使わず Open を呼ぶ。
var prodTemplate struct {
	once sync.Once
	dir  string
	err  error
}

// copyProdStore は、最新の版まで適用済みのストアの複製を path（まだ無いファイル）へ作る。
// 複製したファイルは Open(path, prodMigrations(t)) でそのまま開ける（適用済みなので、開くだけで済む）。
func copyProdStore(t *testing.T, path string) {
	t.Helper()
	prodTemplate.once.Do(func() {
		dir, err := os.MkdirTemp("", "flywheel-store-template-")
		if err != nil {
			prodTemplate.err = err
			return
		}
		prodTemplate.dir = dir
		migrations, err := Migrations()
		if err != nil {
			prodTemplate.err = err
			return
		}
		db, err := Open(filepath.Join(dir, "flywheel.db"), migrations)
		if err != nil {
			prodTemplate.err = err
			return
		}
		prodTemplate.err = db.Close()
	})
	if prodTemplate.err != nil {
		t.Fatalf("store template setup error = %v", prodTemplate.err)
	}
	src := filepath.Join(prodTemplate.dir, "flywheel.db")
	// 閉じた後は WAL を畳んで消える。残っていれば複製で取りこぼすので、気付けるよう止める。
	for _, suffix := range []string{"-wal", "-shm"} {
		if info, err := os.Stat(src + suffix); err == nil && info.Size() > 0 {
			t.Fatalf("store template has a non-empty %s after Close", suffix)
		}
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read store template: %v", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("copy store template: %v", err)
	}
}

// removeProdTemplate は雛形のディレクトリを消す。TestMain が m.Run の後に呼ぶ。
func removeProdTemplate() {
	if prodTemplate.dir != "" {
		_ = os.RemoveAll(prodTemplate.dir)
	}
}

// versionTemplates は「版 v まで適用済み」のストアのファイルを版ごとに 1 度だけ作って保持する。
// 版 v の雛形は、版 v-1 の雛形の複製を開いて 1 つだけ適用して作るので、全部の版を作っても
// マイグレーションの適用は 1 回ずつで済む（テストごとに 1 から適用し直さない）。
var versionTemplates struct {
	mu    sync.Mutex
	dir   string
	files map[int][]byte
}

// storeAtVersionLocked は版 v のストアのファイルの中身を返す（v == 0 は「まだ無い」で nil）。mu を持って呼ぶ。
func storeAtVersionLocked(t *testing.T, v int) []byte {
	t.Helper()
	if v <= 0 {
		return nil
	}
	if b, ok := versionTemplates.files[v]; ok {
		return b
	}
	if versionTemplates.files == nil {
		versionTemplates.files = map[int][]byte{}
		dir, err := os.MkdirTemp("", "flywheel-store-version-template-")
		if err != nil {
			t.Fatalf("version template dir: %v", err)
		}
		versionTemplates.dir = dir
	}
	prev := storeAtVersionLocked(t, v-1)
	path := filepath.Join(versionTemplates.dir, "v"+strconv.Itoa(v)+".db")
	if prev != nil {
		if err := os.WriteFile(path, prev, 0o644); err != nil {
			t.Fatalf("write version template v%d: %v", v-1, err)
		}
	}
	db, err := Open(path, migrationsUpTo(t, v))
	if err != nil {
		t.Fatalf("version template Open(v%d): %v", v, err)
	}
	if got := userVersion(t, db); got != v {
		_ = db.Close()
		t.Fatalf("version template user_version = %d, want %d", got, v)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("version template close v%d: %v", v, err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if info, err := os.Stat(path + suffix); err == nil && info.Size() > 0 {
			t.Fatalf("version template v%d has a non-empty %s after Close", v, suffix)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read version template v%d: %v", v, err)
	}
	versionTemplates.files[v] = b
	return b
}

// copyStoreAtVersion は、版 version まで適用済みのストアの複製を path（まだ無いファイル）へ作る。
// 複製したファイルは Open(path, migrationsUpTo(t, version)) でそのまま開ける。前方マイグレーションの
// テストが「旧い版のストア」を用意するのに使う（旧い版までの適用を、テストごとにやり直さない）。
func copyStoreAtVersion(t *testing.T, path string, version int) {
	t.Helper()
	// t.Fatalf（runtime.Goexit）で抜けてもロックを返す（返さないと、ほかの試験が止まる）。
	b := func() []byte {
		versionTemplates.mu.Lock()
		defer versionTemplates.mu.Unlock()
		return storeAtVersionLocked(t, version)
	}()
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("copy version template v%d: %v", version, err)
	}
}

// removeVersionTemplates は版ごとの雛形のディレクトリを消す。TestMain が m.Run の後に呼ぶ。
func removeVersionTemplates() {
	if versionTemplates.dir != "" {
		_ = os.RemoveAll(versionTemplates.dir)
	}
}
