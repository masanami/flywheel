package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/store"
)

var refName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,40}$`)

// CheckRef は、参照する資料の指定を確かめる。参照できることは、編集の許可を意味しない。
func (e *Engine) CheckRef(r domain.RefSource) error {
	if !refName.MatchString(r.Name) {
		return fmt.Errorf("参照の名前 %q は、英小文字・数字・ハイフンで付けてください", r.Name)
	}
	if !filepath.IsAbs(r.Path) {
		return fmt.Errorf("参照 %s の場所は、絶対パスで指定してください", r.Name)
	}
	if st, err := os.Stat(r.Path); err != nil || !st.IsDir() {
		return fmt.Errorf("参照 %s の場所 %s を開けません", r.Name, r.Path)
	}
	if isolate.Overlaps(r.Path, e.Dir) {
		return fmt.Errorf("参照 %s に、Flywheel の保存先は指定できません", r.Name)
	}
	if isolate.Overlaps(r.Path, e.Repo.Source) {
		return fmt.Errorf("参照 %s が編集先のリポジトリと重なっています", r.Name)
	}
	return nil
}

func (e *Engine) refSources(s domain.Settings) ([]domain.RefSource, error) {
	out := slices.Clone(s.Refs)
	files, err := docs(e.path("knowledge"))
	if len(files) > 0 {
		out = append(out, domain.RefSource{Name: "knowledge", Path: e.path("knowledge")})
	}
	return out, err
}

// observe は、参照資料のいまの版を確かめて RefsKey で返し、画面が同じ事実を示せるように残す。
func (e *Engine) observe(ctx context.Context, s domain.Settings) (string, error) {
	refs, err := e.refVersions(ctx, s)
	now := domain.RefsSeen{Key: domain.RefsKey(refs)}
	if err != nil {
		err = fmt.Errorf("参照資料を読めないため、検証した内容のままかを確かめられません: %w", err)
		now.Problem = err.Error()
	}
	return now.Key, errors.Join(err, e.Store.Write(func(t *store.Tx) error {
		if was, err := readMeta[domain.RefsSeen](t, metaRefs); err != nil || was != nil && *was == now {
			return err
		}
		return writeMeta(t, metaRefs, now)
	}))
}

// refVersions は、参照のいまの版を調べる。Git ならコミット、文書のディレクトリなら内容の値。
func (e *Engine) refVersions(ctx context.Context, s domain.Settings) ([]domain.Ref, error) {
	out := []domain.Ref{}
	sources, err := e.refSources(s)
	if err != nil {
		return nil, err
	}
	for _, src := range sources {
		if _, err := os.Stat(src.Path); err != nil { // 無くなった資料を、空の資料とみなさない
			return nil, fmt.Errorf("参照 %s: %w", src.Name, err)
		}
		r := domain.Ref{Name: src.Name, Source: src.Path, Kind: "docs"}
		if isRepo(src.Path) {
			r.Kind = "git"
			repo := gitx.Repo{Name: "ref-" + src.Name, Source: src.Path}
			if err := e.Git.Sync(ctx, repo); err != nil {
				return nil, fmt.Errorf("参照 %s: %w", src.Name, err)
			}
			branch, err := e.Git.DefaultBranch(ctx, repo)
			if err != nil {
				return nil, fmt.Errorf("参照 %s: %w", src.Name, err)
			}
			if r.Version, err = e.Git.Resolve(ctx, repo.Name, branch); err != nil {
				return nil, fmt.Errorf("参照 %s: %w", src.Name, err)
			}
		} else {
			hash, err := hashDocs(src.Path)
			if err != nil {
				return nil, fmt.Errorf("参照 %s: %w", src.Name, err)
			}
			r.Version = hash
		}
		out = append(out, r)
	}
	return out, nil
}

// pinRefs は、参照のいまの版を書けない写しにして固定する。
func (e *Engine) pinRefs(ctx context.Context, s domain.Settings) ([]domain.Ref, error) {
	refs, err := e.refVersions(ctx, s)
	if err != nil {
		return nil, err
	}
	for i, r := range refs {
		dir := e.refDir(r)
		if r.Kind == "git" {
			if err := e.Git.Checkout(ctx, "ref-"+r.Name, r.Version, dir, "", true); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := os.Stat(dir); err == nil {
			continue
		}
		tmp, err := os.MkdirTemp(e.Dir, ".ref-")
		if err != nil {
			return nil, err
		}
		files, err := docs(r.Source)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			b, err := os.ReadFile(filepath.Join(r.Source, f))
			if err != nil {
				return nil, err
			}
			to := filepath.Join(tmp, f)
			if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(to, b, 0o600); err != nil {
				return nil, err
			}
		}
		// 調べた後に元が変わっていても、版は写した内容から決める。
		if refs[i].Version, _, err = hashTree(tmp, ""); err != nil {
			return nil, err
		}
		if err := errors.Join(freeze(tmp, e.refDir(refs[i])), removeTree(tmp)); err != nil {
			return nil, err
		}
	}
	return refs, nil
}

func isRepo(dir string) bool {
	for _, p := range []string{".git", "HEAD"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err == nil {
			return true
		}
	}
	return false
}

// docs は、参照に使う Markdown の一覧。場所が無ければ空。
func docs(dir string) ([]string, error) {
	var out []string
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != dir && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir
		}
		if d.Type().IsRegular() && strings.EqualFold(filepath.Ext(p), ".md") {
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			if out = append(out, rel); len(out) > 2000 {
				return errors.New("Markdown が多すぎます（2000 件まで）。範囲を絞ってください")
			}
		}
		return nil
	})
	return out, err
}

func hashDocs(dir string) (string, error) {
	files, err := docs(dir)
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "flywheel-ref-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return "", err
		}
		to := filepath.Join(tmp, f)
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(to, b, 0o600); err != nil {
			return "", err
		}
	}
	hash, _, err := hashTree(tmp, "")
	return hash, err
}

func (e *Engine) refDir(r domain.Ref) string { return e.path("refs", r.Name, r.Version) }

// place は、固定した参照と、その写しの場所。
type place struct {
	domain.Ref
	dir string
}

func (e *Engine) refDirs(refs []domain.Ref) []place {
	var out []place
	for _, r := range refs {
		out = append(out, place{r, e.refDir(r)})
	}
	return out
}

func refPaths(ps []place) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.dir)
	}
	return out
}

// ---- 参照の窓口 ----

// Diff は 2 つの版の差分。
func (e *Engine) Diff(ctx context.Context, base, revision string) (string, error) {
	d, err := e.Git.Diff(ctx, mirror, base, revision)
	return clip(d, 400_000), err
}

// SuiteDir は、固定した受入テストの場所。
func (e *Engine) SuiteDir(hash string) string { return e.suiteDir(hash) }

// FetchCommand は、提出版を手元のリポジトリで見るためのコマンド。実行するのは利用者。
func (e *Engine) FetchCommand(r domain.Run) string {
	n := r.Submissions[len(r.Submissions)-1].Round + 1
	return fmt.Sprintf("git fetch '%s' flywheel/%s/%s-%d && git log -p FETCH_HEAD", strings.ReplaceAll(e.Git.BareDir(mirror), "'", `'\''`), r.IssueID, r.ID, n)
}
