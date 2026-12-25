package engine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 受入テストは新しいファイルとして加わる。対象の版のファイル、リンクの先、Git の管理領域には書かない。
func TestLayOverlay(t *testing.T) {
	for name, c := range map[string]struct {
		file   string // overlay に置くもの
		link   string // 対象にあるリンクの名前と、その先
		to     string
		refuse bool
	}{
		"新しいファイル":        {file: "new_test.py"},
		"既存のディレクトリの中":    {file: "pkg/new_test.py"},
		"新しいディレクトリの中":    {file: "tests/deep/new_test.py"},
		"Git に似た名前":      {file: ".github/new.yml"},
		"既存のファイル":        {file: "pkg/code.py", refuse: true},
		"既存のファイルの下":      {file: "pkg/code.py/new_test.py", refuse: true},
		"既存のディレクトリと同じ名前": {file: "pkg", refuse: true},
		"外へのリンク":         {file: "link/new_test.py", link: "link", to: "../outside", refuse: true},
		"中へのリンク":         {file: "link/new_test.py", link: "link", to: "pkg", refuse: true},
		"管理領域へのリンク":      {file: "link/new_test.py", link: "link", to: ".git", refuse: true},
		"ファイルへのリンク":      {file: "new_test.py", link: "new_test.py", to: "../outside/keep", refuse: true},
		"先の無いリンク":        {file: "new_test.py", link: "new_test.py", to: "../outside/made", refuse: true},
		"管理領域":           {file: ".git/hooks/pre-commit", refuse: true},
		"管理領域の別の表記":      {file: ".GIT/new", refuse: true},
		"下の階層の管理領域":      {file: "pkg/.git/config", refuse: true},
		"管理領域を指すファイル":    {file: "tests/.git", refuse: true},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			from, to := filepath.Join(root, "overlay"), filepath.Join(root, "target")
			put(t, filepath.Join(to, "pkg", "code.py"), "提出")
			put(t, filepath.Join(to, ".git", "config"), "設定")
			put(t, filepath.Join(root, "outside", "keep"), "外")
			put(t, filepath.Join(from, c.file), "試験")
			if c.link != "" {
				if err := os.Symlink(c.to, filepath.Join(to, c.link)); err != nil {
					t.Fatal(err)
				}
			}
			err := layOverlay(from, to)
			if c.refuse != errors.As(err, new(refusal)) || (!c.refuse && err != nil) {
				t.Errorf("err = %v", err)
			}
			if b, err := os.ReadFile(filepath.Join(to, c.file)); !c.refuse && (err != nil || string(b) != "試験") {
				t.Errorf("加わっていない: %q %v", b, err)
			}
			for p, want := range map[string]string{"target/pkg/code.py": "提出", "target/.git/config": "設定", "outside/keep": "外"} {
				if b, err := os.ReadFile(filepath.Join(root, p)); err != nil || string(b) != want {
					t.Errorf("%s が変わった: %q %v", p, b, err)
				}
			}
			for dir, want := range map[string]int{"outside": 1, "target/.git": 1} {
				if got, err := os.ReadDir(filepath.Join(root, dir)); err != nil || len(got) != want {
					t.Errorf("%s に書いた: %v %v", dir, got, err)
				}
			}
		})
	}
	root := t.TempDir()
	if err := layOverlay(filepath.Join(root, "none"), root); err != nil {
		t.Errorf("overlay が無いとき = %v", err)
	}
	put(t, filepath.Join(root, "overlay"), "ファイル")
	if err := layOverlay(filepath.Join(root, "overlay"), root); !errors.As(err, new(refusal)) {
		t.Errorf("overlay がファイルのとき = %v", err)
	}
}
