package server

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

const protoMarker = "OUTSIDE-SECRET-MARKER"

// protoEnv は実ストアのワークスペース（名前 tom）と、その試作の置き場の場所。
type protoEnv struct {
	ws, root string
	fleet    []core.FleetWorkspace
}

func newProtoEnv(t *testing.T) *protoEnv {
	t.Helper()
	ws := t.TempDir()
	copyInitTemplate(t, ws)
	root := filepath.Join(ws, ".flywheel", "request-inbox", "prototypes")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return &protoEnv{ws: ws, root: root, fleet: []core.FleetWorkspace{{Name: "tom", Path: ws}}}
}

func (e *protoEnv) write(t *testing.T, rel, body string) {
	t.Helper()
	p := filepath.Join(e.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func startProto(t *testing.T, ws []core.FleetWorkspace, port int) (int, func()) {
	t.Helper()
	ln, err := Listen(port)
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(ln, ws, eventsConfig{})
	errc := make(chan error, 1)
	go func() { errc <- s.Serve() }()
	var once bool
	stop := func() {
		if once {
			return
		}
		once = true
		_ = s.Shutdown()
		<-errc
	}
	t.Cleanup(stop)
	return ln.Addr().(*net.TCPAddr).Port, stop
}

type rawResp struct {
	*http.Response
	body string
}

// rawDo は、要求の行をそのまま（`..` や符号化を整えずに）送る。host が空なら 127.0.0.1:<ポート>。
func rawDo(t *testing.T, port int, method, target, host string, hdr map[string]string) rawResp {
	t.Helper()
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if host == "" {
		host = "127.0.0.1:" + strconv.Itoa(port)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n", method, target, host)
	for k, v := range hdr {
		fmt.Fprintf(&b, "%s: %s\r\n", k, v)
	}
	b.WriteString("\r\n")
	if _, err := conn.Write([]byte(b.String())); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: method})
	if err != nil {
		t.Fatalf("%s %q: %v", method, target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return rawResp{resp, string(body)}
}

// rawGetFollow は転送をたどった先までの本文を連結して返す。
func rawGetFollow(t *testing.T, port int, target string) (last rawResp, all string) {
	t.Helper()
	for i := 0; i < 5; i++ {
		last = rawDo(t, port, "GET", target, "", nil)
		all += last.body
		loc := last.Header.Get("Location")
		if loc == "" {
			return last, all
		}
		all += loc
		target = loc
	}
	return last, all
}

func requireProtoHeaders(t *testing.T, what string, r rawResp) {
	t.Helper()
	csp := r.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox allow-scripts allow-forms allow-modals") || strings.Contains(csp, "allow-same-origin") ||
		!strings.Contains(csp, "connect-src 'none'") || !strings.Contains(csp, "form-action 'none'") ||
		!strings.Contains(csp, "script-src 'unsafe-inline' http://127.0.0.1:") || !strings.Contains(csp, "/prototypes/") {
		t.Errorf("%s: Content-Security-Policy = %q", what, csp)
	}
	if r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("%s: nosniff が無い", what)
	}
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("%s: Cache-Control = %q", what, r.Header.Get("Cache-Control"))
	}
}

func TestPrototypes_ServesByTableWithIsolationHeaders(t *testing.T) {
	e := newProtoEnv(t)
	e.write(t, "notify/index.html", "<h1>notify</h1>")
	e.write(t, "notify/style.css", "body{color:red}")
	e.write(t, "notify/app.js", "console.log(1)")
	e.write(t, "notify/p.png", "PNG")
	e.write(t, "notify/p.JPG", "JPG")
	e.write(t, "notify/p.jpeg", "JPEG")
	e.write(t, "notify/p.gif", "GIF")
	e.write(t, "notify/p.webp", "WEBP")
	e.write(t, "notify/p.svg", "<svg/>")
	e.write(t, "notify/page.htm", "<p>htm</p>")
	e.write(t, "notify/memo.md", "# not rendered")
	e.write(t, "notify/memo.txt", "text")
	e.write(t, "notify/data.json", "{}")
	e.write(t, "notify/README", "noext")
	e.write(t, "list/b.txt", "b")
	e.write(t, "list/v1/a.txt", "a")
	e.write(t, "list/.secret", "hidden")
	e.write(t, "list/<b>\"q\".txt", "x")
	e.write(t, "list/空 白.txt", "x")
	e.write(t, "list/report:2026.txt", "x")
	port, _ := startProto(t, e.fleet, 0)

	types := map[string]string{
		"/prototypes/tom/notify/index.html": "text/html; charset=utf-8",
		"/prototypes/tom/notify/page.htm":   "text/html; charset=utf-8",
		"/prototypes/tom/notify/style.css":  "text/css; charset=utf-8",
		"/prototypes/tom/notify/app.js":     "text/javascript; charset=utf-8",
		"/prototypes/tom/notify/p.png":      "image/png",
		"/prototypes/tom/notify/p.JPG":      "image/jpeg",
		"/prototypes/tom/notify/p.jpeg":     "image/jpeg",
		"/prototypes/tom/notify/p.gif":      "image/gif",
		"/prototypes/tom/notify/p.webp":     "image/webp",
		"/prototypes/tom/notify/p.svg":      "image/svg+xml",
		"/prototypes/tom/notify/memo.md":    "text/plain; charset=utf-8",
		"/prototypes/tom/notify/memo.txt":   "text/plain; charset=utf-8",
		"/prototypes/tom/notify/data.json":  "text/plain; charset=utf-8",
		"/prototypes/tom/notify/README":     "text/plain; charset=utf-8",
		"/prototypes/tom/notify/":           "text/html; charset=utf-8", // index.html
		"/prototypes/tom/list/":             "text/html; charset=utf-8", // 一覧
	}
	for target, want := range types {
		r := rawDo(t, port, "GET", target, "", nil)
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != want {
			t.Errorf("GET %s: %d %q, want 200 %q", target, r.StatusCode, r.Header.Get("Content-Type"), want)
		}
		requireProtoHeaders(t, "GET "+target, r)
		h := rawDo(t, port, "HEAD", target, "", nil)
		if h.StatusCode != 200 || h.body != "" || h.Header.Get("Content-Type") != want || h.Header.Get("Content-Security-Policy") != r.Header.Get("Content-Security-Policy") {
			t.Errorf("HEAD %s: %d body=%q ct=%q", target, h.StatusCode, h.body, h.Header.Get("Content-Type"))
		}
	}
	if r := rawDo(t, port, "GET", "/prototypes/tom/notify/", "", nil); r.body != "<h1>notify</h1>" {
		t.Errorf("index body = %q", r.body)
	}
	if r := rawDo(t, port, "GET", "/prototypes/tom/notify/memo.md", "", nil); r.body != "# not rendered" || r.Header.Get("Content-Disposition") != "" {
		t.Errorf("md: body=%q disposition=%q", r.body, r.Header.Get("Content-Disposition"))
	}

	// 一覧: 隠しファイルを出さず、名前を HTML として解釈させず、リンクは URL として符号化する。
	l := rawDo(t, port, "GET", "/prototypes/tom/list/", "", nil)
	for _, want := range []string{`href="./b.txt"`, `href="./v1/"`, `&lt;b&gt;&#34;q&#34;.txt`, `href="./%3Cb%3E%22q%22.txt"`, `href="./%E7%A9%BA%20%E7%99%BD.txt"`, `href="./report%3A2026.txt"`} {
		if !strings.Contains(l.body, want) {
			t.Errorf("listing lacks %q:\n%s", want, l.body)
		}
	}
	if strings.Contains(l.body, ".secret") || strings.Contains(l.body, "<b>") {
		t.Errorf("listing leaks: %s", l.body)
	}

	// 末尾の / が無いディレクトリは、/ を付けた URL へ転送する。
	d := rawDo(t, port, "GET", "/prototypes/tom/list", "", nil)
	if d.StatusCode != http.StatusMovedPermanently || d.Header.Get("Location") != "/prototypes/tom/list/" {
		t.Errorf("redirect: %d %q", d.StatusCode, d.Header.Get("Location"))
	}
	requireProtoHeaders(t, "redirect", d)

	// 404（無い名前・無いファイル・試作の名前が無い・無いワークスペース）。
	for _, target := range []string{"/prototypes/tom/nope/", "/prototypes/tom/notify/nope.html", "/prototypes/tom/", "/prototypes/tom", "/prototypes/"} {
		r := rawDo(t, port, "GET", target, "", nil)
		if r.StatusCode != 404 || !strings.Contains(r.body, "試作が見つかりません") {
			t.Errorf("GET %s: %d %q", target, r.StatusCode, r.body)
		}
		requireProtoHeaders(t, "404 "+target, r)
	}
	if r := rawDo(t, port, "GET", "/prototypes/nows/notify/index.html", "", nil); r.StatusCode != 404 || !strings.Contains(r.body, "試作が見つかりません") {
		t.Errorf("no workspace: %d %q", r.StatusCode, r.body)
	}

	// GET・HEAD 以外は中身を返さず断る（CSRF の値の無い POST は手前の検査が 403、ほかは 405）。
	if r := rawDo(t, port, "POST", "/prototypes/tom/notify/index.html", "", nil); r.StatusCode != 403 || strings.Contains(r.body, "notify") {
		t.Errorf("POST: %d %q", r.StatusCode, r.body)
	}
	for _, m := range []string{"PUT", "DELETE", "PATCH"} {
		r := rawDo(t, port, m, "/prototypes/tom/notify/index.html", "", nil)
		if r.StatusCode != 405 || strings.Contains(r.body, "notify") {
			t.Errorf("%s: %d %q", m, r.StatusCode, r.body)
		}
		requireProtoHeaders(t, m, r)
	}
	token, cookie := fetchToken(t, port)
	r := rawDo(t, port, "POST", "/prototypes/tom/notify/index.html", "", map[string]string{CSRFHeader: token, "Cookie": cookie.Name + "=" + cookie.Value})
	if r.StatusCode != 405 || strings.Contains(r.body, "notify") {
		t.Errorf("POST with CSRF: %d %q", r.StatusCode, r.body)
	}
	requireProtoHeaders(t, "405", r)
}

func TestPrototypes_SameURLAcrossRestartAndRewrite(t *testing.T) {
	e := newProtoEnv(t)
	e.write(t, "notify/index.html", "v1")
	port, stop := startProto(t, e.fleet, 0)
	if r := rawDo(t, port, "GET", "/prototypes/tom/notify/index.html", "", nil); r.body != "v1" {
		t.Fatalf("body = %q", r.body)
	}
	e.write(t, "notify/index.html", "v2 書き換えた後")
	r := rawDo(t, port, "GET", "/prototypes/tom/notify/index.html", "", nil)
	if r.body != "v2 書き換えた後" || r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("Last-Modified") != "" {
		t.Fatalf("after rewrite: %q %v", r.body, r.Header)
	}
	stop()
	port2, _ := startProto(t, e.fleet, port)
	if port2 != port {
		t.Fatalf("同じポートで起動できなかった: %d != %d", port2, port)
	}
	if r := rawDo(t, port2, "GET", "/prototypes/tom/notify/index.html", "", nil); r.body != "v2 書き換えた後" || r.StatusCode != 200 {
		t.Fatalf("after restart: %d %q", r.StatusCode, r.body)
	}
}

func TestPrototypes_NeverServeOutsideThePlace(t *testing.T) {
	e := newProtoEnv(t)
	e.write(t, "p/index.html", "inside")
	e.write(t, "p/real.txt", "real")
	outside := t.TempDir()
	for name, body := range map[string]string{"secret.txt": protoMarker} {
		if err := os.WriteFile(filepath.Join(outside, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// ワークスペースの中の、置き場の外にも印を置く。
	if err := os.WriteFile(filepath.Join(e.ws, "secret.txt"), []byte(protoMarker), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.ws, ".flywheel", "request-inbox", "note.md"), []byte(protoMarker), 0o644); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"out-file": filepath.Join(outside, "secret.txt"), "out-dir": outside, "in-file": "real.txt", "in-dir": "."} {
		if err := os.Symlink(target, filepath.Join(e.root, "p", link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(e.root, "p", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 試作の名前そのものがシンボリックリンク。
	if err := os.Symlink(outside, filepath.Join(e.root, "linked")); err != nil {
		t.Fatal(err)
	}
	port, _ := startProto(t, e.fleet, 0)

	targets := []string{
		"/prototypes/tom/p/../../../../../secret.txt",
		"/prototypes/tom/p/../../../note.md",
		"/prototypes/tom/p/%2e%2e/%2e%2e/%2e%2e/%2e%2e/secret.txt",
		"/prototypes/tom/p/..%2f..%2f..%2f..%2fsecret.txt",
		"/prototypes/tom/p/%2e%2e%2f%2e%2e%2f%2e%2e%2f%2e%2e%2fsecret.txt",
		"/prototypes/tom/p/..%5c..%5csecret.txt",
		"/prototypes/tom/p/real.txt%00",
		"/prototypes/tom/p/%00",
		"/prototypes/tom/p//../../../../../secret.txt",
		"/prototypes/tom/..%2f..%2f..%2f..%2f..%2fsecret.txt",
		"/prototypes/tom/../../secret.txt",
		"/prototypes/../secret.txt",
		"/prototypes//tom/p/../../../../../secret.txt",
		"/prototypes/tom/p/./real.txt",
		"/prototypes/tom/p/out-file",
		"/prototypes/tom/p/out-dir/secret.txt",
		"/prototypes/tom/p/out-dir/",
		"/prototypes/tom/p/out-dir",
		"/prototypes/tom/p/in-file",
		"/prototypes/tom/p/in-dir/real.txt",
		"/prototypes/tom/linked/secret.txt",
		"/prototypes/tom/linked/",
		"/prototypes/tom/linked",
	}
	for _, target := range targets {
		last, all := rawGetFollow(t, port, target)
		if strings.Contains(all, protoMarker) || last.StatusCode == 200 && strings.Contains(target, "..") {
			t.Errorf("GET %s: 印が出た・成功した: %d %q", target, last.StatusCode, all)
		}
		if last.Header.Get("Content-Security-Policy") == "" && last.StatusCode != 403 {
			t.Errorf("GET %s: %d にヘッダが無い（口の外へ転送された）", target, last.StatusCode)
		}
	}
	// 通常の試作は読める。名前つきパイプで応答が止まらず、一覧にもリンクと名前つきパイプは載らない。
	if r := rawDo(t, port, "GET", "/prototypes/tom/p/pipe", "", nil); r.StatusCode != 404 {
		t.Errorf("pipe: %d", r.StatusCode)
	}
	if r := rawDo(t, port, "GET", "/prototypes/tom/p/real.txt", "", nil); r.body != "real" {
		t.Errorf("real: %q", r.body)
	}
	// prototypes 自身と request-inbox がシンボリックリンクのとき。
	e2 := newProtoEnv(t)
	if err := os.RemoveAll(e2.root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "index.html"), []byte(protoMarker), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "p", "index.html"), []byte(protoMarker), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, e2.root); err != nil {
		t.Fatal(err)
	}
	port2, _ := startProto(t, e2.fleet, 0)
	if _, all := rawGetFollow(t, port2, "/prototypes/tom/p/index.html"); strings.Contains(all, protoMarker) {
		t.Errorf("prototypes がリンクのとき印が出た")
	}
	e3 := newProtoEnv(t)
	inbox := filepath.Join(e3.ws, ".flywheel", "request-inbox")
	if err := os.RemoveAll(inbox); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "prototypes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, inbox); err != nil {
		t.Fatal(err)
	}
	port3, _ := startProto(t, e3.fleet, 0)
	if _, all := rawGetFollow(t, port3, "/prototypes/tom/p/index.html"); strings.Contains(all, protoMarker) {
		t.Errorf("request-inbox がリンクのとき印が出た")
	}
}

func TestPrototypes_ListingOmitsLinksAndPipes(t *testing.T) {
	e := newProtoEnv(t)
	e.write(t, "p/real.txt", "r")
	if err := os.Symlink("real.txt", filepath.Join(e.root, "p", "ln")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(e.root, "p", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	port, _ := startProto(t, e.fleet, 0)
	r := rawDo(t, port, "GET", "/prototypes/tom/p/", "", nil)
	if !strings.Contains(r.body, "real.txt") || strings.Contains(r.body, "ln") || strings.Contains(r.body, "pipe") {
		t.Errorf("listing: %s", r.body)
	}
}

func TestPrototypes_HostAndOriginAreGuarded(t *testing.T) {
	e := newProtoEnv(t)
	e.write(t, "notify/index.html", "secret-ish")
	port, _ := startProto(t, e.fleet, 0)
	p := strconv.Itoa(port)
	cases := []struct {
		name, method, host string
		hdr                map[string]string
	}{
		{"evil host", "GET", "evil.example:" + p, nil},
		{"wrong port", "GET", "127.0.0.1:1", nil},
		{"origin evil", "GET", "", map[string]string{"Origin": "http://evil.example"}},
		{"origin null GET", "GET", "", map[string]string{"Origin": "null"}},
		{"origin null POST", "POST", "", map[string]string{"Origin": "null"}},
		{"origin null HEAD", "HEAD", "", map[string]string{"Origin": "null"}},
	}
	for _, c := range cases {
		r := rawDo(t, port, c.method, "/prototypes/tom/notify/index.html", c.host, c.hdr)
		if r.StatusCode != http.StatusForbidden || strings.Contains(r.body, "secret-ish") {
			t.Errorf("%s: %d %q", c.name, r.StatusCode, r.body)
		}
	}
	// Host なし（HTTP/1.0）。
	conn, err := net.Dial("tcp", "127.0.0.1:"+p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = conn.Write([]byte("GET /prototypes/tom/notify/index.html HTTP/1.0\r\n\r\n"))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("Host なし: %d", resp.StatusCode)
	}
	// 許可の中（localhost）は通り、CSP の配信元は検査を通った Host から作る。
	r := rawDo(t, port, "GET", "/prototypes/tom/notify/index.html", "localhost:"+p, map[string]string{"Origin": "http://localhost:" + p})
	if r.StatusCode != 200 || !strings.Contains(r.Header.Get("Content-Security-Policy"), "script-src 'unsafe-inline' http://localhost:"+p+"/prototypes/;") {
		t.Errorf("localhost: %d %q", r.StatusCode, r.Header.Get("Content-Security-Policy"))
	}
}
