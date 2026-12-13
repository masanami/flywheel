package flow

// flow show が返すシステムの指示文の写し。指示文はバイナリに埋め込んであり、コマンドの後も読めるファイルが無いので、
// 利用者のキャッシュの置き場の、資材の中身（版）ごとのディレクトリへ書き出す。
//   - ワークスペースの内側には書かない（読み取りの口はワークスペースを変えない）。
//   - 版ごとのディレクトリは builtinCacheKeep 個まで残し、古いものは消す。

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"time"

	"github.com/masanami/flywheel/internal/flow/assets"
)

// builtinCacheKeep は残す版の数（いま使う版を含む）。別の版のバイナリを使い分けても、返したパスがすぐには消えないようにする。
const builtinCacheKeep = 3

// builtinCacheDigestLen は版のディレクトリの名前の長さ（資材のハッシュの先頭）。
const builtinCacheDigestLen = 16

var reBuiltinCacheDir = regexp.MustCompile(`^[0-9a-f]{16}$`)

// cacheBuiltinPrompt はシステムの指示文（定義のディレクトリからの相対パス rel と中身）を書き出して、絶対パスを返す。
// 同じ中身が在れば書かない。
func cacheBuiltinPrompt(env Env, rel string, data []byte) (string, error) {
	digest, err := assets.Digest(assets.FS)
	if err != nil {
		return "", err
	}
	cache, err := userCacheDir(env.Getenv)
	if err != nil {
		return "", err
	}
	root, err := filepath.Abs(filepath.Join(cache, "flywheel", "flow-builtin"))
	if err != nil {
		return "", err
	}
	version := digest[:builtinCacheDigestLen]
	dst := filepath.Join(root, version, rel)
	inside, err := insideWorkspace(env.Workspace, filepath.Dir(dst))
	if err != nil {
		return "", err
	}
	if inside {
		return "", fmt.Errorf("キャッシュの置き場 %s がワークスペースの内側にある", root)
	}
	if have, ok := readRegular(dst); ok && bytes.Equal(have, data) {
		return dst, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	// 同時に走る別の読み取りが書きかけを読まないよう、別の名前に書いてから置き換える。
	f, err := os.CreateTemp(filepath.Dir(dst), ".write-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(f.Name()) }() // rename できたら空振りする
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Chmod(0o444), f.Close()); err != nil {
		return "", err
	}
	if err := os.Rename(f.Name(), dst); err != nil {
		return "", err
	}
	pruneBuiltinCache(root, version)
	return dst, nil
}

// userCacheDir は os.UserCacheDir と同じ規則を、渡された環境で読む。
func userCacheDir(getenv func(string) string) (string, error) {
	if runtime.GOOS != "darwin" {
		if dir := getenv("XDG_CACHE_HOME"); dir != "" {
			if !filepath.IsAbs(dir) {
				return "", errors.New("XDG_CACHE_HOME が相対パス")
			}
			return dir, nil
		}
	}
	home := getenv("HOME")
	if home == "" {
		return "", errors.New("HOME が空")
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Caches"), nil
	}
	return filepath.Join(home, ".cache"), nil
}

// insideWorkspace は、dir（まだ無くてもよい）がワークスペースか、その .flywheel/・.flywheel/flow/ の内側になるか。
// シンボリックリンクと、大文字と小文字を区別しない置き場のため、パスの文字列ではなくファイルの同一性で比べる。
func insideWorkspace(workspace, dir string) (bool, error) {
	var roots []os.FileInfo
	flywheel := filepath.Join(workspace, ".flywheel")
	for _, p := range []string{workspace, flywheel, filepath.Join(flywheel, "flow")} {
		if fi, err := os.Stat(p); err == nil {
			roots = append(roots, fi)
		}
	}
	// 在るところまで遡ってから、リンクを解決した実体の親をたどる。
	for {
		resolved, err := filepath.EvalSymlinks(dir)
		if err == nil {
			dir = resolved
			break
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(dir) == dir {
			return false, err
		}
		dir = filepath.Dir(dir)
	}
	for {
		fi, err := os.Stat(dir)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(roots, func(root os.FileInfo) bool { return os.SameFile(root, fi) }) {
			return true, nil
		}
		if filepath.Dir(dir) == dir {
			return false, nil
		}
		dir = filepath.Dir(dir)
	}
}

// pruneBuiltinCache は root の下の版のディレクトリを、current と、ほかの新しいほうから builtinCacheKeep-1 個だけ残して消す。
// 版のディレクトリの形でない名前は触らない。消せなくても読み取りは失敗にしない。
func pruneBuiltinCache(root, current string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	type version struct {
		name string
		at   time.Time
	}
	var others []version
	for _, e := range entries {
		if !e.IsDir() || e.Name() == current || !reBuiltinCacheDir.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			others = append(others, version{e.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(others, func(a, b version) int { return b.at.Compare(a.at) })
	for i := builtinCacheKeep - 1; i < len(others); i++ {
		_ = os.RemoveAll(filepath.Join(root, others[i].name))
	}
}
