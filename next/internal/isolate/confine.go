package isolate

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// 受入テストなどのコマンドは AI が書いたコードを動かす。AI のハーネスのサンドボックスの外で動くので、
// OS の仕組みで書き込み先を作業領域・キャッシュ・一時ファイルの場所に限る。通信は、許可が無ければこの PC の中だけに限る。

var confiner = sync.OnceValue(func() string {
	switch runtime.GOOS {
	case "darwin":
		// すでに制限の中（刷新版自身の試験など）では重ねて掛けられない。
		if exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").Run() == nil {
			return "/usr/bin/sandbox-exec"
		}
	case "linux":
		if p, err := exec.LookPath("bwrap"); err == nil && exec.Command(p, "--ro-bind", "/", "/", "true").Run() == nil {
			return p
		}
	}
	return ""
})

// CanConfine は、この PC でコマンドの書き込み先と読み取りを制限できるか。
func CanConfine() bool { return confiner() != "" }

// Limits はコマンドを動かす場所の制限。後の項目ほど優先する:
// 一時ファイルの場所は書ける → Protected は書けない → Writable は書ける → Hidden は読み書きできない。
type Limits struct {
	Protected []string // 一時ファイルの場所にあっても書かせない（ワークスペース・元のリポジトリなど）
	Writable  []string // 作業領域・キャッシュ
	Hidden    []string // SecretPaths
	Network   bool     // 外部への通信を許すか。許さなければ、この PC の中だけ
}

// Confine は argv を l の制限の中で動かす形に包む。できない環境では argv のまま返す（CanConfine で確かめる）。
func Confine(argv []string, l Limits) []string {
	bin := confiner()
	if bin == "" {
		return argv
	}
	temp, protected, writable, hidden := real(tempDirs()), real(l.Protected), real(l.Writable), real(l.Hidden)
	if runtime.GOOS == "linux" {
		return bwrap(bin, argv, temp, protected, writable, hidden, l.Network)
	}
	return append([]string{bin, "-p", profile(temp, protected, writable, hidden, l.Network)}, argv...)
}

// tempDirs は、TMPDIR を見ない道具（macOS の mktemp など）が使う場所。
func tempDirs() []string {
	if runtime.GOOS != "darwin" {
		return []string{"/tmp", "/var/tmp"}
	}
	dirs := []string{"/private/tmp"}
	if b, err := exec.Command("/usr/bin/getconf", "DARWIN_USER_TEMP_DIR").Output(); err == nil {
		dirs = append(dirs, strings.TrimSpace(string(b)))
	}
	return dirs
}

// profile は sandbox-exec の規則。後に書いた規則が勝つ。
func profile(temp, protected, writable, hidden []string, network bool) string {
	var b strings.Builder
	rule := func(action, filter string, paths []string) {
		if len(paths) == 0 {
			return
		}
		b.WriteString("(" + action)
		for _, p := range paths {
			b.WriteString(" (" + filter + " " + quote(p) + ")")
		}
		b.WriteString(")\n")
	}
	b.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n")
	rule("allow file-write*", "subpath", append([]string{"/dev"}, temp...))
	rule("deny file-write*", "subpath", protected)
	rule("allow file-write*", "subpath", writable)
	rule("deny file-read* file-write*", "subpath", hidden)
	// 規則はパスで照合するので、上のディレクトリの名前を変えられると外れる。
	rule("deny file-write-unlink", "literal", ancestors(slices.Concat(protected, writable, hidden)))
	if !network {
		b.WriteString(`(deny network*)
(allow network-bind network-inbound (local ip "localhost:*"))
(allow network-outbound (remote ip "localhost:*") (remote unix-socket))
(allow network-bind (local unix-socket))
`)
	}
	return b.String()
}

func ancestors(paths []string) []string {
	var out []string
	for _, p := range paths {
		for d := filepath.Dir(p); d != filepath.Dir(d); d = filepath.Dir(d) {
			if !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out
}

func bwrap(bin string, argv, temp, protected, writable, hidden []string, network bool) []string {
	out := []string{bin, "--die-with-parent", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc"}
	if !network {
		out = append(out, "--unshare-net")
	}
	for _, p := range temp {
		out = append(out, "--bind-try", p, p)
		// 保護対象だけをマウントしても、書ける親からその上の階層を移動できる。
		// 一時領域直下から保護し、作業領域とキャッシュだけを後で書き込み可に戻す。
		for _, root := range ancestors(protected) {
			if filepath.Dir(root) == p {
				out = append(out, "--ro-bind-try", root, root)
			}
		}
	}
	for _, p := range protected {
		out = append(out, "--ro-bind-try", p, p)
	}
	for _, p := range writable {
		out = append(out, "--bind-try", p, p)
	}
	for _, p := range hidden {
		if st, err := os.Stat(p); err != nil {
			continue
		} else if st.IsDir() {
			out = append(out, "--perms", "000", "--tmpfs", p)
		} else {
			out = append(out, "--ro-bind", "/dev/null", p)
		}
	}
	return append(append(out, "--"), argv...)
}

// real は、リンクを解いた実際のパス（macOS の規則は /var ではなく /private/var で照合する）。まだ無い場所は、ある所まで解く。
func real(paths []string) []string {
	var out []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		p, rest := filepath.Clean(p), ""
		for {
			if r, err := filepath.EvalSymlinks(p); err == nil {
				p = r
				break
			}
			if p == filepath.Dir(p) {
				break
			}
			p, rest = filepath.Dir(p), filepath.Join(filepath.Base(p), rest)
		}
		if p = filepath.Join(p, rest); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Overlaps は、a と b のどちらかがもう一方を含むか（同じ場所を含む）。リンクは解いて比べる。
// 大文字と小文字を区別しないファイルシステムがあるので、表記の違いだけなら同じとみなす。
func Overlaps(a, b string) bool {
	in := func(dir, p string) bool {
		rel, err := filepath.Rel(dir, p)
		return err == nil && filepath.IsLocal(rel)
	}
	for _, x := range real([]string{a}) {
		for _, y := range real([]string{b}) {
			if x, y := strings.ToLower(x), strings.ToLower(y); in(x, y) || in(y, x) {
				return true
			}
		}
	}
	return false
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
