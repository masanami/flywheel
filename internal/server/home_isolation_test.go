package server

import (
	"os"
	"path/filepath"
)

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
