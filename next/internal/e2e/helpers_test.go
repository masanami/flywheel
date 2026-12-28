// Package e2e は、ビルドした flywheel を別のプロセスとして起動し、外から使って確かめる。
// 保存先とリポジトリは試験ごとの一時ディレクトリだけを使い、実際の AI は呼ばない。
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/talk"
	"github.com/masanami/flywheel/next/internal/view"
	"github.com/masanami/flywheel/next/internal/workspace"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "flywheel-e2e-")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "flywheel")
	if out, err := exec.Command("go", "build", "-o", binary, "../../cmd/flywheel").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

type app struct {
	t           *testing.T
	root        string
	dir, repo   string
	args        []string
	latest      bool // Latest に統合する進め方か
	url, key    string
	cmd         *exec.Cmd
	out, stderr *bytes.Buffer
}

func newRepo(t *testing.T, dir string) {
	t.Helper()
	must(t, os.MkdirAll(dir, 0o755))
	git(t, dir, "init", "-q", "-b", "main")
	must(t, os.WriteFile(filepath.Join(dir, "limit.py"), []byte("def allowed(n): return n > 10\n"), 0o644))
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-qm", "init")
}

// start は、新しく作った保存先の既定の進め方で始める。両方の進め方で成り立つことを確かめる試験に使う。
// FLYWHEEL_E2E_FLOW=issue なら、同じ試験を前からの進め方で動かす。
func start(t *testing.T, args ...string) *app {
	t.Helper()
	return launch(t, os.Getenv("FLYWHEEL_E2E_FLOW") != "issue", args...)
}

// startByIssue は、課題ごとの独立レビューで完了し、出荷候補を利用者が作る、前からの進め方で始める。その進め方だけにある機能の試験に使う。
func startByIssue(t *testing.T, args ...string) *app {
	t.Helper()
	return launch(t, false, args...)
}

// startLatest は、新しく作った保存先のまま、Latest に統合する進め方で始める。
func startLatest(t *testing.T, args ...string) *app {
	t.Helper()
	return launch(t, true, args...)
}

func launch(t *testing.T, latest bool, args ...string) *app {
	t.Helper()
	a := &app{t: t, root: t.TempDir(), latest: latest}
	a.dir, a.repo = filepath.Join(a.root, "ws"), filepath.Join(a.root, "app")
	newRepo(t, a.repo)
	if len(args) == 0 {
		args = []string{"--demo"}
	}
	a.args = args
	t.Cleanup(func() {
		a.kill()
		// 残ったプロセスを止め、読むだけの場所を消せるように戻す。
		_ = filepath.WalkDir(a.root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
				if filepath.Base(filepath.Dir(p)) == "attempts" {
					_ = os.WriteFile(filepath.Join(p, "cancel"), nil, 0o600)
				}
			}
			return nil
		})
		a.hush()
		time.Sleep(300 * time.Millisecond)
		if t.Failed() {
			t.Logf("stderr:\n%s", a.stderr)
		}
	})
	a.open()
	return a
}

// open は、新しい保存先を a.latest の進め方で用意して起動する。
func (a *app) open() {
	a.t.Helper()
	a.prepare(func(s *domain.Settings) {
		if light := "test -f limit.py"; a.latest {
			s.LightCheck = &light
		} else {
			s.Integration = "" // Latest に統合する進め方が無かった頃の保存先
		}
	})
	a.serve()
}

// prepare は、起動する前に保存先を作り、設定を整える。
func (a *app) prepare(set func(*domain.Settings)) {
	t := a.t
	t.Helper()
	w, err := workspace.Open(t.Context(), a.dir, a.repo, slices.Contains(a.args, "--demo"))
	must(t, err)
	must(t, w.Store.Write(func(t *store.Tx) error {
		s, err := t.Settings()
		if err != nil {
			return err
		}
		set(&s)
		return t.SetSettings(s)
	}))
	must(t, w.Close())
}

func (a *app) serve() {
	a.t.Helper()
	a.out, a.stderr = &bytes.Buffer{}, &bytes.Buffer{}
	r, w, err := os.Pipe()
	must(a.t, err)
	a.cmd = exec.Command(binary, append([]string{"serve", "--dir", a.dir, "--repo", a.repo, "--port", "0", "--fleet", filepath.Join(a.root, "fleet")}, a.args...)...)
	a.cmd.Stdout, a.cmd.Stderr = w, a.stderr
	codex := filepath.Join(a.root, "codex") // 利用者の設定を読まない
	must(a.t, os.MkdirAll(codex, 0o700))
	a.cmd.Env = append(os.Environ(), "FLYWHEEL_DEMO_DELAY_MS=50", "CODEX_HOME="+codex)
	must(a.t, a.cmd.Start())
	_ = w.Close()
	line := make(chan string, 1)
	go func() {
		b := make([]byte, 4096)
		n, _ := r.Read(b)
		line <- string(b[:n])
	}()
	select {
	case s := <-line:
		url, key, ok := strings.Cut(strings.TrimSpace(s), "/#")
		if !ok || strings.Count(s, "\n") != 1 || !strings.HasPrefix(url, "http://127.0.0.1:") {
			a.t.Fatalf("接続先 = %q\n%s", s, a.stderr)
		}
		a.url, a.key = url, key
	case <-time.After(20 * time.Second):
		a.t.Fatalf("起動しない: %s", a.stderr)
	}
}

// hush は、残った会話を休止させ、番人とハーネスが片付け終わるのを待つ。
func (a *app) hush() {
	locks, _ := filepath.Glob(filepath.Join(a.dir, "chats", "*", "lock"))
	for _, p := range locks {
		_ = talk.Quit(filepath.Dir(p))
	}
	for _, p := range locks {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		for end := time.Now().Add(8 * time.Second); syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil && time.Now().Before(end); {
			time.Sleep(20 * time.Millisecond)
		}
		_ = f.Close()
	}
}

func (a *app) kill() {
	if a.cmd != nil {
		_ = a.cmd.Process.Kill()
		_ = a.cmd.Wait()
		a.cmd = nil
	}
}

func (a *app) call(method, path string, body any, header map[string]string) (int, []byte) {
	a.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		must(a.t, err)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.url+path, r)
	must(a.t, err)
	req.Header.Set("Authorization", "Bearer "+a.key)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		if k == "Host" {
			req.Host = v
		} else if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	res, err := http.DefaultClient.Do(req)
	must(a.t, err)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	must(a.t, err)
	return res.StatusCode, b
}

type h = map[string]any

// verifier は、提出版の合否と指摘を持つ証拠と、それを作る担当の名前。Latest では受入評価、前からの進め方では独立レビュー。
func (a *app) verifier() string {
	if a.latest {
		return domain.EvidenceEvaluate
	}
	return domain.EvidenceReview
}

// current は、元の枝の先頭を含む、いちばん新しい版のコミット。Latest では、枝の変更が取り込まれるのを待つ。
func (a *app) current() string {
	a.t.Helper()
	head := git(a.t, a.repo, "rev-parse", "main")
	if !a.latest {
		return head
	}
	return a.until("枝の変更の取り込み", func(s state) bool { return s.Latest.Head != nil && s.Latest.Head.Source == head }).Latest.Head.Revision
}

// steps は、1 回で合格した実行の試行の数。n は前からの進め方での数で、Latest では統合の前の軽量検査が加わる。
func (a *app) steps(n int) int {
	if a.latest {
		return n + 1
	}
	return n
}

type result struct {
	OK, Already                        bool
	ID, RequestID, IssueID, DecisionID string
}

func (a *app) do(body h) result {
	a.t.Helper()
	code, b := a.call("POST", "/api/action", body, nil)
	if code != 200 {
		a.t.Fatalf("%v → %d %s", body, code, b)
	}
	var r result
	must(a.t, json.Unmarshal(b, &r))
	return r
}

func (a *app) refused(body h, code int) string {
	a.t.Helper()
	got, b := a.call("POST", "/api/action", body, nil)
	if got != code {
		a.t.Fatalf("%v → %d（期待 %d） %s", body, got, code, b)
	}
	return string(b)
}

type state struct{ view.State }

func (a *app) state() state {
	a.t.Helper()
	code, b := a.call("GET", "/api/state", nil, nil)
	if code != 200 {
		a.t.Fatalf("state → %d %s", code, b)
	}
	var s state
	must(a.t, json.Unmarshal(b, &s))
	return s
}

func (s state) issue(id string) domain.Issue {
	for _, i := range s.Issues {
		if i.ID == id {
			return i
		}
	}
	return domain.Issue{}
}

func (s state) request(id string) domain.Request {
	for _, r := range s.Requests {
		if r.ID == id {
			return r
		}
	}
	return domain.Request{}
}

func (s state) runs(issue string) []view.Run {
	var out []view.Run
	for _, r := range s.Runs {
		if r.IssueID == issue {
			out = append(out, r)
		}
	}
	return out
}

func (s state) open(kind string) *domain.Decision {
	for i := range s.Decisions {
		if d := &s.Decisions[i]; d.Status == domain.Open && d.Kind == kind {
			return d
		}
	}
	return nil
}

func (a *app) until(what string, ok func(state) bool) state {
	a.t.Helper()
	end := time.Now().Add(60 * time.Second)
	for {
		s := a.state()
		if ok(s) {
			return s
		}
		if time.Now().After(end) {
			b, _ := json.MarshalIndent(h{"issues": s.Issues, "runs": s.Runs, "decisions": s.Decisions, "requests": s.Requests, "latest": s.Latest, "candidates": s.Candidates, "activities": s.Activities}, "", " ")
			a.t.Fatalf("待っても起きない: %s\n%s", what, b)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (a *app) done(issue string) state {
	a.t.Helper()
	return a.until(issue+" の完了", func(s state) bool { return s.issue(issue).Status == domain.Done })
}

type detail struct {
	Run      view.Run
	Attempts []domain.Attempt
	Evidence []domain.Evidence
	Method   domain.Method
	Diff     string
	Tests    []struct{ Name, Body string }
	Fetch    string
}

func (a *app) detail(run string) detail {
	a.t.Helper()
	code, b := a.call("GET", "/api/run?id="+run, nil, nil)
	if code != 200 {
		a.t.Fatalf("run → %d %s", code, b)
	}
	var d detail
	must(a.t, json.Unmarshal(b, &d))
	return d
}

func (a *app) show(rev, file string) string {
	a.t.Helper()
	return git(a.t, a.root, "--git-dir", filepath.Join(a.dir, "mirror.git"), "show", rev+":"+file)
}
