package coretest

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/masanami/flywheel/internal/core/internal/store"
)

// schemaTemplates は「版 v まで適用済み」のストアのファイルの中身を、版ごとに 1 度だけ作って保持する。
// 版 v の雛形は版 v-1 の雛形の複製を開いて移行を 1 つだけ適用して作るので、全部の版を作っても移行の適用は
// 版ごとに 1 回で済む（呼び出しのたびに版 1 から適用し直さない）。中身（[]byte）は作った後に書き換えず、
// 呼び出し側へは書き出しで複製を渡す。
var schemaTemplates struct {
	mu    sync.Mutex
	files map[int]schemaTemplate
}

type schemaTemplate struct {
	data []byte
	perm os.FileMode
}

// schemaTemplateLocked は版 v の雛形を返す（v == 0 は「まだ無い」で、中身は空）。mu を持って呼ぶ。
// 失敗したときは雛形を残さずエラーを返す（次の呼び出しは作り直す）。
func schemaTemplateLocked(v int, migrations []store.Migration) (schemaTemplate, error) {
	if v <= 0 {
		return schemaTemplate{}, nil
	}
	if tpl, ok := schemaTemplates.files[v]; ok {
		return tpl, nil
	}
	prev, err := schemaTemplateLocked(v-1, migrations)
	if err != nil {
		return schemaTemplate{}, err
	}
	dir, err := os.MkdirTemp("", "flywheel-coretest-schema-")
	if err != nil {
		return schemaTemplate{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "flywheel.db")
	if prev.data != nil {
		if err := os.WriteFile(path, prev.data, prev.perm); err != nil {
			return schemaTemplate{}, err
		}
	}
	db, err := store.Open(path, migrations[:v])
	if err != nil {
		return schemaTemplate{}, fmt.Errorf("open schema v%d: %w", v, err)
	}
	// 読む前に接続を閉じる（閉じると WAL が畳まれる）。
	if err := db.Close(); err != nil {
		return schemaTemplate{}, fmt.Errorf("close schema v%d: %w", v, err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if info, err := os.Stat(path + suffix); err == nil && info.Size() > 0 {
			return schemaTemplate{}, fmt.Errorf("schema v%d template has a non-empty %s after Close", v, suffix)
		}
	}
	got, err := store.InspectUpdate(context.Background(), path)
	if err != nil {
		return schemaTemplate{}, fmt.Errorf("inspect schema v%d: %w", v, err)
	}
	if got != v {
		return schemaTemplate{}, fmt.Errorf("schema template user_version = %d, want %d", got, v)
	}
	info, err := os.Stat(path)
	if err != nil {
		return schemaTemplate{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return schemaTemplate{}, err
	}
	tpl := schemaTemplate{data: data, perm: info.Mode().Perm()}
	if schemaTemplates.files == nil {
		schemaTemplates.files = map[int]schemaTemplate{}
	}
	schemaTemplates.files[v] = tpl
	return tpl, nil
}

// CreateStoreAtSchema creates a real historical schema for update tests.
// 版ごとの雛形をプロセスの中で 1 度だけ作り、workspace の下へはその複製を置く（呼び出しごとに版 1 から
// 移行しない）。並列の試験から同時に呼んでよい。
func CreateStoreAtSchema(t *testing.T, workspace string, version int) {
	t.Helper()
	path := dbPathFor(workspace)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	migrations, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if version < 1 || version > len(migrations) {
		t.Fatalf("coretest: schema version %d out of range 1..%d", version, len(migrations))
	}
	if _, err := os.Stat(path); err == nil {
		// 既にストアがあるときは、これまでどおり開いて（必要なら）移行する。
		db, err := store.Open(path, migrations[:version])
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		return
	}
	// t.Fatal（runtime.Goexit）で抜けてもロックを返す。
	tpl, err := func() (schemaTemplate, error) {
		schemaTemplates.mu.Lock()
		defer schemaTemplates.mu.Unlock()
		return schemaTemplateLocked(version, migrations)
	}()
	if err != nil {
		t.Fatalf("coretest: schema template v%d: %v", version, err)
	}
	if err := os.WriteFile(path, tpl.data, tpl.perm); err != nil {
		t.Fatal(err)
	}
}

// InspectUpdateSchema reads a historical store without migrating it.
func InspectUpdateSchema(t *testing.T, database string) int {
	t.Helper()
	v, err := store.InspectUpdate(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// LegacyQuestionWorkspace は移行前の実スキーマに未回答・回答済み・閉鎖済みの保留を置く。
func LegacyQuestionWorkspace(t *testing.T, version int) string {
	t.Helper()
	ws := t.TempDir()
	CreateStoreAtSchema(t, ws, version)
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenExisting(dbPathFor(ws), ms[:version])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	err = db.Write(context.Background(), func(tx *sql.Tx) error {
		const at = "2026-11-22T00:00:00.000Z"
		const opts = `[{"id":"o1","label":"はい","description":"進める"},{"id":"o2","label":"いいえ","description":"戻す"}]`
		if _, err := tx.Exec(`INSERT INTO challenge(title,status,reporter,created_at,updated_at) VALUES ('旧課題','awaiting_human','tester',?,?)`, at, at); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO hold(challenge_id,question,from_status,raised_at,options,option_required,answer,answer_option,answered_at,answered_by,answered_channel,answered_verification,closed_at) VALUES
 (1,'未回答','unclassified',?,?,1,NULL,NULL,NULL,NULL,NULL,NULL,NULL),
 (1,'回答済み','unclassified',?,?,0,'いいえ','o2',?,'tester','ui','none',NULL),
 (1,'閉鎖済み','unclassified',?,?,0,NULL,NULL,NULL,NULL,NULL,NULL,?)`, at, opts, at, opts, at, at, opts, at)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return ws
}
