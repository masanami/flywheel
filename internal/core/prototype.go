package core

import (
	"errors"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"
)

// ErrPrototypeNotFound は、試作の置き場から配れるものが見つからないことを表す。無い・読めない・
// 配らないもの（シンボリックリンク・名前つきパイプなど・`..` や `\`・NUL を含むパス）をすべて同じに扱う。
var ErrPrototypeNotFound = errors.New("core: prototype not found")

// prototypesDir はワークスペースから見た試作の置き場。
var prototypesDir = []string{".flywheel", "request-inbox", "prototypes"}

// PrototypeEntry は試作のディレクトリの直下にある、配れるもの 1 つ。
type PrototypeEntry struct {
	Name string
	Dir  bool
}

// PrototypeNode は OpenPrototype が開いた行き先。ファイルなら File、ディレクトリなら Dir が真で、
// 直下に通常のファイル index.html があれば Index（開いたもの）を持つ。Index が無いときの一覧が Entries
// （名前順。`.` で始まる名前・シンボリックリンク・通常のファイルでもディレクトリでもないものは載せない）。
// 呼び出し側は Close を呼ぶ。
type PrototypeNode struct {
	File    *os.File
	Dir     bool
	Index   *os.File
	Entries []PrototypeEntry
}

// Close は開いているファイルを閉じる。
func (n *PrototypeNode) Close() {
	if n.File != nil {
		_ = n.File.Close()
	}
	if n.Index != nil {
		_ = n.Index.Close()
	}
}

// OpenPrototype はこのストアのワークスペースの試作の置き場から elems（試作の名前から始まるパスの要素）を開く。
func (s *Store) OpenPrototype(elems []string) (*PrototypeNode, error) {
	return OpenPrototype(s.workspace, elems)
}

// OpenPrototype は workspace を根にした os.Root を通して、試作の置き場の中の通常のファイルかディレクトリだけを開く。
// `..`・`.`・空の要素・`\`・NUL を含むもの、途中か末尾にシンボリックリンクがあるもの（置き場の入口の
// `.flywheel/request-inbox` と `prototypes` を含む）、通常のファイルでもディレクトリでもないものは
// ErrPrototypeNotFound。種類は開く前に確かめ、開いた後にも確かめる（名前つきパイプで待たされない）。
// ハードリンクは見分けられないので断らない。
func OpenPrototype(workspace string, elems []string) (*PrototypeNode, error) {
	cur, name, fi, err := locatePrototype(workspace, elems)
	if err != nil {
		return nil, err
	}
	defer func() { _ = cur.Close() }()
	switch {
	case fi.Mode().IsRegular():
		f, err := openRegular(cur, name, fi)
		if err != nil {
			return nil, err
		}
		return &PrototypeNode{File: f}, nil
	case fi.IsDir():
		return openPrototypeDir(cur, name, fi)
	}
	return nil, ErrPrototypeNotFound
}

// validPrototypeElem は試作のパスの 1 要素として受け付けられるか。空・`.`・`..`・`\`・NUL・`/` を含むものは断る。
func validPrototypeElem(e string) bool {
	return e != "" && e != "." && e != ".." && !strings.ContainsAny(e, "\\\x00/")
}

// locatePrototype は試作の置き場の中の elems を 1 要素ずつ辿り、末尾の親（呼び出し側が Close する）と、
// 末尾の名前とその Lstat の結果を返す。途中か末尾にシンボリックリンクがあれば、辿れなければ、要素が不正なら ErrPrototypeNotFound。
// 末尾の種類は見ない（通常のファイルかディレクトリかは呼び出し側が決める）。
func locatePrototype(workspace string, elems []string) (*os.Root, string, os.FileInfo, error) {
	if len(elems) == 0 {
		return nil, "", nil, ErrPrototypeNotFound
	}
	for _, e := range elems {
		if !validPrototypeElem(e) {
			return nil, "", nil, ErrPrototypeNotFound
		}
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, "", nil, ErrPrototypeNotFound
	}
	// 1 要素ずつ、開いたばかりのディレクトリを根にして進む（検査と読み取りが別々のパス解決にならない）。
	// 各段で Lstat の結果と開いたものが同じことを確かめるので、差し替えられたら断る。
	parts := append(append([]string{}, prototypesDir...), elems...)
	cur := root
	closeCur := func() { _ = cur.Close() }
	for i, name := range parts {
		fi, err := cur.Lstat(name)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			closeCur()
			return nil, "", nil, ErrPrototypeNotFound
		}
		if i == len(parts)-1 {
			return cur, name, fi, nil
		}
		if !fi.IsDir() {
			closeCur()
			return nil, "", nil, ErrPrototypeNotFound
		}
		next, err := cur.OpenRoot(name)
		if err != nil {
			closeCur()
			return nil, "", nil, ErrPrototypeNotFound
		}
		if d, err := next.Lstat("."); err != nil || !os.SameFile(d, fi) {
			_ = next.Close()
			closeCur()
			return nil, "", nil, ErrPrototypeNotFound
		}
		closeCur()
		cur = next
	}
	return nil, "", nil, ErrPrototypeNotFound
}

// openRegular は want（Lstat した結果）と同じ通常のファイルだけを、待たされずに開く。
func openRegular(root *os.Root, name string, want os.FileInfo) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, ErrPrototypeNotFound
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(fi, want) {
		_ = f.Close()
		return nil, ErrPrototypeNotFound
	}
	return f, nil
}

func openPrototypeDir(root *os.Root, name string, want os.FileInfo) (*PrototypeNode, error) {
	d, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, ErrPrototypeNotFound
	}
	defer func() { _ = d.Close() }()
	if fi, err := d.Stat(); err != nil || !fi.IsDir() || !os.SameFile(fi, want) {
		return nil, ErrPrototypeNotFound
	}
	des, err := d.ReadDir(-1)
	if err != nil {
		return nil, ErrPrototypeNotFound
	}
	n := &PrototypeNode{Dir: true}
	for _, de := range des {
		nm := de.Name()
		if strings.HasPrefix(nm, ".") {
			continue
		}
		switch {
		case de.IsDir():
			n.Entries = append(n.Entries, PrototypeEntry{Name: nm, Dir: true})
		case de.Type().IsRegular():
			n.Entries = append(n.Entries, PrototypeEntry{Name: nm})
		}
	}
	sort.Slice(n.Entries, func(i, j int) bool { return n.Entries[i].Name < n.Entries[j].Name })
	for _, e := range n.Entries {
		if e.Name == "index.html" && !e.Dir {
			p := path.Join(name, e.Name)
			fi, err := root.Lstat(p)
			if err == nil && fi.Mode().IsRegular() {
				f, err := openRegular(root, p, fi)
				if err != nil {
					return nil, ErrPrototypeNotFound
				}
				n.Index = f
			} else {
				return nil, ErrPrototypeNotFound
			}
		}
	}
	return n, nil
}

// prototypeDirExists は試作の置き場に name のディレクトリが（リンクでなく）あるか。中身は見ない。
func prototypeDirExists(workspace, name string) bool {
	cur, _, fi, err := locatePrototype(workspace, []string{name})
	if err != nil {
		return false
	}
	_ = cur.Close()
	return fi.IsDir()
}

// prototypeFiles は試作 name の、いま開ける置き場の直下のファイルの名前を返す。index.html が開けるならそれ 1 件、
// 無ければ OpenPrototype で実際に開けるものを名前順に。置き場が無い・開けない・ディレクトリでない・開けるものが無いときは空
// （nil にしない。誤りは返さない）。下の階層のファイルは並べない。
func prototypeFiles(workspace, name string) []string {
	files := []string{}
	node, err := OpenPrototype(workspace, []string{name})
	if err != nil {
		return files
	}
	defer node.Close()
	if !node.Dir {
		return files
	}
	if node.Index != nil {
		return append(files, "index.html")
	}
	for _, e := range node.Entries {
		if e.Dir || !utf8.ValidString(e.Name) {
			continue
		}
		f, err := OpenPrototype(workspace, []string{name, e.Name})
		if err != nil {
			continue
		}
		f.Close()
		files = append(files, e.Name)
	}
	return files
}
