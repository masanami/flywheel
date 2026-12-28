// Package workspace は保存先を作る・開く。新しく作ることと既存のものを開くことを区別し、
// 形式と所属を確かめるまで何も書き込まない。親のディレクトリや運用中の環境は探さない。
package workspace

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/store"
)

const (
	markerFile = "workspace.json"
	format     = "flywheel-next"
	dbFile     = "flywheel.db"
	tokenFile  = "token"
)

// marker は、このディレクトリが刷新版の保存先だという印。
type marker struct {
	Format string `json:"format"`
	Repo   string `json:"repo"`
	Demo   bool   `json:"demo"`
	Ready  bool   `json:"ready"` // DB の作成まで終わった
}

type Workspace struct {
	Dir   string
	Repo  gitx.Repo
	Demo  bool
	Token string
	Store *store.Store
	Git   *gitx.Git
	lock  *os.File
}

func (w *Workspace) Close() error { return errors.Join(w.Store.Close(), w.lock.Close()) }

// Open は dir を開く。空なら新しく作り、刷新版の保存先でなければ何も変えずに断る。
func Open(ctx context.Context, dir, repo string, demo bool) (*Workspace, error) {
	if dir == "" || repo == "" {
		return nil, errors.New("保存先（--dir）と対象のリポジトリ（--repo）を指定してください。省略したときに別の場所を探すことはありません")
	}
	if !filepath.IsAbs(repo) {
		return nil, fmt.Errorf("--repo は絶対パスで指定してください: %s", repo)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if repo, err = filepath.EvalSymlinks(repo); err != nil {
		return nil, fmt.Errorf("対象のリポジトリを開けません: %w", err)
	}
	m, fresh, err := inspect(dir)
	if err != nil {
		return nil, err
	}
	probe := &gitx.Git{Root: os.TempDir()}
	source := gitx.Repo{Name: "mirror", Source: repo}
	branch, err := probe.DefaultBranch(ctx, source)
	if err != nil {
		return nil, fmt.Errorf("%s は使える Git リポジトリではありません: %w", repo, err)
	}
	if fresh {
		// 作業ツリーの中に作ると、元のリポジトリに見知らぬファイルが増える。除外されている場所だけは認める。
		if isolate.Overlaps(dir, repo) && (inside(dir, repo) || !probe.Ignored(ctx, repo, dir)) {
			return nil, fmt.Errorf("保存先 %s が対象のリポジトリ %s と重なっています。別の場所を指定してください", dir, repo)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		m = &marker{Format: format, Repo: repo, Demo: demo}
		if err := writeMarker(dir, *m, true); err != nil {
			return nil, err
		}
	}
	if m.Repo != repo {
		return nil, fmt.Errorf("保存先 %s は別のリポジトリ（%s）のものです。変更していません", dir, m.Repo)
	}
	if m.Demo != demo {
		return nil, fmt.Errorf("保存先 %s は%sで作られています。模擬と実際の記録を混ぜないため、同じ形で起動してください", dir, map[bool]string{true: "試験モード（--demo）", false: "通常の形"}[m.Demo])
	}
	w := &Workspace{Dir: dir, Repo: source, Demo: demo, Git: &gitx.Git{Root: dir}}
	if w.lock, err = lock(filepath.Join(dir, "serve.lock")); err != nil {
		return nil, err
	}
	fail := func(err error) (*Workspace, error) {
		_ = w.lock.Close()
		return nil, err
	}
	// 作り終えた印があるのに DB が無ければ、空の DB で始めずに知らせる。
	if w.Store, err = store.Open(filepath.Join(dir, dbFile), !m.Ready); err != nil {
		return fail(err)
	}
	if err := w.setup(m, branch); err != nil {
		_ = w.Store.Close()
		return fail(err)
	}
	return w, nil
}

// inside は、a が b を含むか（保存先の中にリポジトリがあるか）。
func inside(a, b string) bool {
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	rel, err := filepath.Rel(a, b)
	return err == nil && filepath.IsLocal(rel)
}

// inspect は書き込まずに保存先を調べる。
func inspect(dir string) (m *marker, fresh bool, err error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("保存先を開けません: %w", err)
	}
	if len(entries) == 0 {
		return nil, true, nil
	}
	refuse := fmt.Errorf("保存先 %s は空でなく、刷新版 Flywheel のものでもありません。何も変更していません。空のディレクトリを指定してください", dir)
	b, err := os.ReadFile(filepath.Join(dir, markerFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, refuse
	}
	if err != nil {
		return nil, false, err
	}
	m = &marker{}
	if json.Unmarshal(b, m) != nil || m.Format != format {
		return nil, false, refuse
	}
	return m, false, nil
}

func writeMarker(dir string, m marker, create bool) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, markerFile)
	if create {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return errors.Join(err, f.Close())
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func lock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	syscall.CloseOnExec(int(f.Fd()))
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, errors.New("この保存先は、別の Flywheel が使っています")
	}
	return f, nil
}

func (w *Workspace) setup(m *marker, branch string) error {
	if err := method.Install(filepath.Join(w.Dir, "methods"), w.Demo); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(w.Dir, "knowledge"), 0o700); err != nil {
		return err
	}
	path := filepath.Join(w.Dir, tokenFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		b = []byte(base64.RawURLEncoding.EncodeToString(raw))
		err = os.WriteFile(path, b, 0o600)
	}
	if err != nil {
		return err
	}
	if w.Token = strings.TrimSpace(string(b)); len(w.Token) < 32 {
		return errors.New("接続の鍵が壊れています")
	}
	err = w.Store.Write(func(t *store.Tx) error {
		s, err := t.Settings()
		if err != nil || s.Method != "" {
			return err
		}
		name := "standard"
		if w.Demo {
			name = "demo"
		}
		return t.SetSettings(domain.Settings{Revision: 1, Mode: "auto", Method: name, Branch: branch, Refs: []domain.RefSource{},
			AutoProposals: &domain.AutoProposals{Limit: domain.DefaultProposalLimit}, Integration: domain.FlowLatest}) // 新しい保存先だけ。前からの保存先は、利用者が切り替える
	})
	if err != nil || m.Ready {
		return err
	}
	m.Ready = true
	return writeMarker(w.Dir, *m, false)
}
