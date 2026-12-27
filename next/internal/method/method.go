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
		names = []string{"demo"}
	}
	for _, n := range names {
		to := filepath.Join(dir, n)
		if _, err := os.Stat(filepath.Join(to, configFile)); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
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
