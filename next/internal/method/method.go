// Package method は開発方法の読み書き。設定は YAML、指示は Markdown で、保存先の methods/ に置く。
package method

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"gopkg.in/yaml.v3"
)

//go:embed builtin
var builtin embed.FS

const configFile = "method.yaml"

var (
	roles     = []string{"develop", "accept", "review", "advise"}
	validName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
)

// Install は、組み込みの方法を dir に写す。demo なら試験用だけ、そうでなければ試験用以外。すでにあるものは変えない。
func Install(dir string, demo bool) error {
	names := []string{"standard", "crosscheck"}
	if demo {
		names = []string{"demo", "demo-quick"} // ベンチマークを試せるように 2 つ置く
	}
	for _, n := range names {
		to := filepath.Join(dir, n)
		if _, err := os.Stat(filepath.Join(to, configFile)); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if _, err := os.Stat(filepath.Join(dir, retired, n)); err == nil {
			continue // 利用者が整理したものを、起動のたびに戻さない
		}
		if err := os.MkdirAll(to, 0o700); err != nil {
			return err
		}
		for _, r := range roles {
			if err := copyFile("builtin/prompts/"+r+".md", filepath.Join(to, r+".md")); err != nil {
				return err
			}
		}
		// 設定を最後に置く。途中で落ちたら、次の起動で作り直す。
		if err := copyFile("builtin/"+n+"/"+configFile, filepath.Join(to, configFile)); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(from, to string) error {
	b, err := builtin.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o600)
}

// Names は dir にある方法の名前。
func Names(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && validName.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// Load は方法を読み、設定と指示文の全体から版を決める。
func Load(dir, name string) (*domain.Method, error) {
	if !validName.MatchString(name) {
		return nil, fmt.Errorf("開発方法の名前 %q は使えません", name)
	}
	raw, err := os.ReadFile(filepath.Join(dir, name, configFile))
	if err != nil {
		return nil, fmt.Errorf("開発方法 %s を読めません: %w", name, err)
	}
	m := &domain.Method{Prompts: map[string]string{}}
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(m); err != nil {
		return nil, fmt.Errorf("開発方法 %s: %w", name, err)
	}
	if m.Name != name {
		return nil, fmt.Errorf("開発方法 %s の name がディレクトリの名前と違います", name)
	}
	h := sha256.New()
	add := func(k string, b []byte) { fmt.Fprintf(h, "%s %d\n", k, len(b)); h.Write(b) }
	add(configFile, raw)
	for _, r := range roles {
		b, err := os.ReadFile(filepath.Join(dir, name, r+".md"))
		if err != nil {
			return nil, fmt.Errorf("開発方法 %s の指示文を読めません: %w", name, err)
		}
		m.Prompts[r] = string(b)
		add(r, b)
	}
	m.Judge = domain.JudgeBySV
	add("judge", []byte(m.Judge)) // 指摘の扱いも版に含める。実行中の版は、始めたときの扱いのまま進む
	m.Version = name + "-" + hex.EncodeToString(h.Sum(nil))[:12]
	return m, domain.CheckMethod(*m)
}

// retired は、整理した方法の移し先。消さずに残すので、手で戻せる。
const retired = ".retired"

// Retire は、方法を選べない場所へ移す。前に同じ名前で整理したものは、時刻を付けて残す。
func Retire(dir, name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("開発方法の名前 %q は使えません", name)
	}
	root, err := os.OpenRoot(dir) // 移す途中でリンクに替わっても、dir の外は変えない
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Mkdir(retired, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	for _, p := range []string{retired, name} {
		if st, err := root.Lstat(p); err != nil {
			return err
		} else if !st.IsDir() {
			return fmt.Errorf("%s がリンクかファイルになっているため、移しません", filepath.Join(filepath.Base(dir), p))
		}
	}
	to := filepath.Join(retired, name)
	if _, err := root.Lstat(to); err == nil {
		if err := root.Rename(to, fmt.Sprintf("%s-%d", to, time.Now().UnixNano())); err != nil {
			return err
		}
	}
	return root.Rename(name, to)
}

// Replace は、方法の 1 つのファイルの内容を置き換える。置き換えた後の全体が使える形かを、写しで確かめてから書く。
func Replace(dir, name, file string, body []byte) error {
	if !validName.MatchString(name) || file != configFile && !slices.Contains(roles, strings.TrimSuffix(file, ".md")) {
		return fmt.Errorf("%s/%s は開発方法のファイルではありません", name, file)
	}
	at := filepath.Join(dir, name)
	if st, err := os.Lstat(at); err != nil {
		return err
	} else if !st.IsDir() {
		return fmt.Errorf("開発方法 %s の置き場がリンクになっているため、書き換えません", name)
	}
	try, err := os.MkdirTemp(dir, ".try-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(try) }()
	if err := os.Mkdir(filepath.Join(try, name), 0o700); err != nil {
		return err
	}
	for _, f := range []string{configFile, "develop.md", "accept.md", "review.md", "advise.md"} {
		b := body
		if f != file {
			if b, err = os.ReadFile(filepath.Join(at, f)); err != nil {
				return err
			}
		}
		if err := os.WriteFile(filepath.Join(try, name, f), b, 0o600); err != nil {
			return err
		}
	}
	if _, err := Load(try, name); err != nil {
		return err
	}
	return os.Rename(filepath.Join(try, name, file), filepath.Join(at, file))
}

// Save は、担当の設定を書き換える。指示文は変えない。次に始める実行から効く。
func Save(dir string, m domain.Method) error {
	old, err := Load(dir, m.Name)
	if old == nil {
		return err
	}
	if err := domain.CheckMethod(m); err != nil {
		return err
	}
	b, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	b = append([]byte("# 画面から変更した設定。次に始める実行から新しい版として記録される。\n"), b...)
	path := filepath.Join(dir, m.Name, configFile)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".method-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
