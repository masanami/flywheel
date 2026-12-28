package demo

import (
	"os"
	"path/filepath"
	"testing"
)

// 代役の文書化は、文書や置き場が作業場所の外へのリンクなら、何も書かずに失敗する。
func TestDocumentStaysInTheWorkDir(t *testing.T) {
	task := task{Title: "決定", Body: "合意した内容:\n10 件は許可する\n\n理由:\n案内と合わせる\n\n補足"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []string{"", "docs", "docs/decisions.md"} {
		t.Chdir(t.TempDir())
		out := t.TempDir()
		file := filepath.Join(out, "decisions.md")
		must(os.WriteFile(file, []byte("外の文書"), 0o600))
		switch link {
		case "docs":
			must(os.Symlink(out, link))
		case "docs/decisions.md":
			must(os.Mkdir("docs", 0o700))
			must(os.Symlink(file, link))
		}
		_, err := develop(task)
		if (err == nil) != (link == "") {
			t.Errorf("%q: %v", link, err)
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != "外の文書" {
			t.Errorf("%q: 外の文書 = %q %v", link, b, err)
		}
	}
	t.Chdir(t.TempDir())
	out := t.TempDir()
	must(os.Symlink(out, "tests"))
	if _, err := accept(task); err == nil {
		t.Error("外のテストの置き場に書いた")
	}
	if files, err := os.ReadDir(out); err != nil || len(files) != 0 {
		t.Errorf("外に書いたもの = %v %v", files, err)
	}
}
