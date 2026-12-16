package core

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// protoWorkspace は一時のワークスペースを作り、試作の置き場（prototypes）のパスを返す。
func protoWorkspace(t *testing.T) (ws, root string) {
	t.Helper()
	ws = t.TempDir()
	root = filepath.Join(ws, ".flywheel", "request-inbox", "prototypes")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return ws, root
}

func writeProto(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOpenPrototype_FileDirAndIndex(t *testing.T) {
	ws, root := protoWorkspace(t)
	writeProto(t, filepath.Join(root, "notify", "index.html"), "<h1>x</h1>")
	writeProto(t, filepath.Join(root, "notify", "a.css"), "body{}")
	writeProto(t, filepath.Join(root, "notify", ".hidden"), "h")
	writeProto(t, filepath.Join(root, "list", "v1", "a.txt"), "a")
	writeProto(t, filepath.Join(root, "list", "b.txt"), "b")

	n, err := OpenPrototype(ws, []string{"notify", "a.css"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(n.File)
	n.Close()
	if n.Dir || string(b) != "body{}" {
		t.Fatalf("file: dir=%v body=%q", n.Dir, b)
	}

	n, err = OpenPrototype(ws, []string{"notify"})
	if err != nil {
		t.Fatal(err)
	}
	if !n.Dir || n.Index == nil {
		t.Fatalf("dir with index: %+v", n)
	}
	b, _ = io.ReadAll(n.Index)
	n.Close()
	if string(b) != "<h1>x</h1>" {
		t.Fatalf("index body %q", b)
	}

	n, err = OpenPrototype(ws, []string{"list"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { n.Close() }()
	if !n.Dir || n.Index != nil || len(n.Entries) != 2 || n.Entries[0].Name != "b.txt" || n.Entries[1].Name != "v1" || !n.Entries[1].Dir {
		t.Fatalf("listing: %+v", n.Entries)
	}
	n2, err := OpenPrototype(ws, []string{"notify"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { n2.Close() }()
	for _, e := range n2.Entries {
		if e.Name == ".hidden" {
			t.Fatalf("dot name listed: %+v", n2.Entries)
		}
	}
}

func TestOpenPrototype_RefusesEscapesLinksAndSpecialFiles(t *testing.T) {
	ws, root := protoWorkspace(t)
	outside := t.TempDir()
	writeProto(t, filepath.Join(outside, "secret.txt"), "SECRET")
	writeProto(t, filepath.Join(ws, "secret.txt"), "SECRET")
	writeProto(t, filepath.Join(root, "p", "real.txt"), "ok")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "p", "out-file")))
	must(os.Symlink(outside, filepath.Join(root, "p", "out-dir")))
	must(os.Symlink("real.txt", filepath.Join(root, "p", "in-file")))
	must(os.Symlink(".", filepath.Join(root, "p", "in-dir")))
	fifo := filepath.Join(root, "p", "pipe")
	must(syscall.Mkfifo(fifo, 0o644))

	cases := map[string][]string{
		"dotdot":          {"p", "..", "..", "..", "..", "secret.txt"},
		"dot":             {"p", ".", "real.txt"},
		"empty":           {"p", "", "real.txt"},
		"backslash":       {"p", `..\real.txt`},
		"nul":             {"p", "real.txt\x00"},
		"outside file":    {"p", "out-file"},
		"outside dir":     {"p", "out-dir", "secret.txt"},
		"inside file":     {"p", "in-file"},
		"inside dir":      {"p", "in-dir", "real.txt"},
		"fifo":            {"p", "pipe"},
		"missing":         {"nope"},
		"no elements":     {},
		"through file":    {"p", "real.txt", "x"},
		"absolute inside": {"p", "/etc/passwd"},
	}
	for name, elems := range cases {
		done := make(chan error, 1)
		go func() {
			n, err := OpenPrototype(ws, elems)
			if err == nil {
				n.Close()
			}
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, ErrPrototypeNotFound) {
				t.Errorf("%s: err = %v, want ErrPrototypeNotFound", name, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: blocked", name)
		}
	}

	// 一覧に、リンクと名前つきパイプを載せない。
	n, err := OpenPrototype(ws, []string{"p"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { n.Close() }()
	if len(n.Entries) != 1 || n.Entries[0].Name != "real.txt" {
		t.Fatalf("entries = %+v", n.Entries)
	}
}

func TestOpenPrototype_RefusesLinkedPlaceholders(t *testing.T) {
	for _, linked := range []string{"request-inbox", "prototypes"} {
		ws := t.TempDir()
		outside := t.TempDir()
		writeProto(t, filepath.Join(outside, "p", "secret.txt"), "SECRET")
		fw := filepath.Join(ws, ".flywheel")
		inbox := filepath.Join(fw, "request-inbox")
		if err := os.MkdirAll(inbox, 0o755); err != nil {
			t.Fatal(err)
		}
		if linked == "request-inbox" {
			_ = os.Remove(inbox)
			if err := os.Symlink(outside, inbox); err != nil {
				t.Fatal(err)
			}
			// outside 側に prototypes を作る
			writeProto(t, filepath.Join(outside, "prototypes", "p", "secret.txt"), "SECRET")
		} else if err := os.Symlink(outside, filepath.Join(inbox, "prototypes")); err != nil {
			t.Fatal(err)
		}
		if n, err := OpenPrototype(ws, []string{"p", "secret.txt"}); !errors.Is(err, ErrPrototypeNotFound) {
			if err == nil {
				n.Close()
			}
			t.Errorf("%s linked: err = %v", linked, err)
		}
	}
}

func TestOpenPrototype_UnreadableIndexIsNotFoundNotListing(t *testing.T) {
	ws, root := protoWorkspace(t)
	writeProto(t, filepath.Join(root, "p", "index.html"), "x")
	writeProto(t, filepath.Join(root, "p", "other.txt"), "x")
	if err := os.Chmod(filepath.Join(root, "p", "index.html"), 0); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		t.Skip("root は権限なしのファイルも読める")
	}
	if n, err := OpenPrototype(ws, []string{"p"}); !errors.Is(err, ErrPrototypeNotFound) {
		if err == nil {
			n.Close()
		}
		t.Fatalf("err = %v", err)
	}
}
