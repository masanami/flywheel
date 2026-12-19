package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMain は、テストの用意で作った Init 済みの雛形（copyInitTemplate）を、実行の後に消す。
func TestMain(m *testing.M) {
	// time.Local は全テストの前に一度だけ UTC+9 にする（UTC の実行環境でも、ローカルの日付と UTC の日付を区別する）。
	// テストの途中で書き換えると、t.Parallel のテストが残した goroutine の time.Now の読み出しと競合する。
	time.Local = time.FixedZone("JST", 9*3600)
	restoreHome := isolateHome()
	code := m.Run()
	restoreHome()
	removeInitTemplate()
	os.Exit(code)
}

// isolateHome は HOME を一時のフォルダへ向ける（サイクルの backup の段が、既定の置き場として
// 本物のホームの下の ~/.local/share/flywheel/backups/ へ書かないようにする）。HOME から導かれる go のキャッシュと
// git の設定は、差し替える前の場所を明示して引き継ぐ。返す関数で一時のフォルダを消す。
func isolateHome() func() {
	oldHome, _ := os.UserHomeDir()
	if os.Getenv("GOCACHE") == "" {
		if c, err := os.UserCacheDir(); err == nil {
			_ = os.Setenv("GOCACHE", filepath.Join(c, "go-build"))
		}
	}
	if os.Getenv("GOPATH") == "" && oldHome != "" {
		_ = os.Setenv("GOPATH", filepath.Join(oldHome, "go"))
	}
	if os.Getenv("GIT_CONFIG_GLOBAL") == "" && oldHome != "" {
		if _, err := os.Stat(filepath.Join(oldHome, ".gitconfig")); err == nil {
			_ = os.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(oldHome, ".gitconfig"))
		}
	}
	dir, err := os.MkdirTemp("", "flywheel-test-home")
	if err != nil {
		return func() {}
	}
	_ = os.Setenv("HOME", dir)
	return func() { _ = os.RemoveAll(dir) }
}
