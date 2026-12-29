// Package e2e は、ビルドした flywheel を別のプロセスとして起動し、外から使って確かめる。
// 保存先とリポジトリは試験ごとの一時ディレクトリだけを使い、実際の AI は呼ばない。
//
// 大文字で始まる名前は、別のパッケージに置く独立した試験からも使える。使い方は docs/acceptance-tests.md、動く例は example にある。
package e2e

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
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
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/store"
	"github.com/masanami/flywheel/next/internal/talk"
	"github.com/masanami/flywheel/next/internal/view"
	"github.com/masanami/flywheel/next/internal/workspace"
)

var binary string

// Main は、製品を一時ディレクトリにビルドしてから試験を動かす。使う側の TestMain から呼ぶ。
func Main(m *testing.M) {
	dir, err := os.MkdirTemp("", "flywheel-e2e-")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "flywheel")
	if out, err := exec.Command("go", "build", "-o", binary, "github.com/masanami/flywheel/next/cmd/flywheel").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n%s", err, out)
		_ = os.RemoveAll(dir)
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

// Git は、利用者の設定と、別のリポジトリを指す環境変数を使わずに git を動かす。
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = dir
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			c.Env = append(c.Env, kv)
		}
	}
	c.Env = append(c.Env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// App は、試験ごとの保存先・リポジトリ・実行枠で動く flywheel。
type App struct {
	latest      bool // Latestに統合する進め方か
	t           *testing.T
	root        string
	dir, repo   string
	args        []string
	url, key    string
	cmd         *exec.Cmd
	out, stderr *bytes.Buffer
}

// newRepo は、10 件ちょうどを誤って拒否する limit.py だけの試験用リポジトリを作る。
func newRepo(t *testing.T, dir string) {
	t.Helper()
	must(t, os.MkdirAll(dir, 0o755))
	Git(t, dir, "init", "-q", "-b", "main")
	must(t, os.WriteFile(filepath.Join(dir, "limit.py"), []byte("def allowed(n): return n > 10\n"), 0o644))
	Git(t, dir, "add", ".")
	Git(t, dir, "commit", "-qm", "init")
}

// options は、serve に足す引数を製品と同じ規則で読み、確かめた値だけで組み直す。
// 文字列のまま継ぎ足すと、値の付け忘れが次の引数を値として読み、代役や専用の場所から外れるため。
// AI の実行ファイルの指定が無ければ --demo にする。片方だけの指定や、PATH から探す指定では、利用者の CLI が動きうるので断る。
func options(args []string) ([]string, error) {
	f := flag.NewFlagSet("e2e", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	demo := f.Bool("demo", true, "")
	claude, codex := f.String("claude", "", ""), f.String("codex", "", "")
	fleet, idle := f.String("fleet", "", ""), f.Duration("chat-idle", 0, "")
	if err := f.Parse(args); err != nil {
		return nil, fmt.Errorf("起動の引数 %q: %w（製品に足した引数は kit.go の options にも足す）", args, err)
	}
	given := map[string]bool{}
	f.Visit(func(x *flag.Flag) { given[x.Name] = true })
	stub := given["claude"] || given["codex"]
	var out []string
	switch {
	case f.NArg() > 0:
		return nil, fmt.Errorf("起動の引数に余分なものがある: %q", args)
	case !*demo:
		return nil, fmt.Errorf("--demo は外せない。模擬AIを使うなら StubAI の Start を使う: %q", args)
	case stub && (!strings.Contains(*claude, "/") || !strings.Contains(*codex, "/")):
		return nil, fmt.Errorf("--claude と --codex は、両方を代役のパスで指定する: %q", args)
	case given["fleet"] && !filepath.IsAbs(*fleet):
		return nil, fmt.Errorf("--fleet は、試験用の場所の絶対パスで指定する: %q", args)
	}
	if stub {
		out = append(out, "--claude", *claude, "--codex", *codex)
	}
	if !stub || given["demo"] {
		out = append(out, "--demo")
	}
	if given["fleet"] {
		out = append(out, "--fleet", *fleet)
	}
	if given["chat-idle"] {
		out = append(out, "--chat-idle", idle.String())
	}
	return out, nil
}

// withoutLogins は、端末にある AI のログインの情報を外す。ほかの秘密は、製品が渡さないことを試験で見つけられるように残す。
func withoutLogins(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "CLAUDE_CONFIG_DIR", "OPENAI_API_KEY"}, k)
	})
}

// Start は、決まった動きの代役（--demo）で起動し、試験の終わりに止めて片付ける。
// args は serve に足す引数で、使えるのは options にあるものだけ。AI の実行ファイルを指定しない限り、--demo のまま変わらない。
func Start(t *testing.T, args ...string) *App {
	t.Helper()
	return launch(t, os.Getenv("FLYWHEEL_E2E_FLOW") != "issue", args...)
}

func launch(t *testing.T, latest bool, args ...string) *App {
	t.Helper()
	if binary == "" {
		t.Fatal("製品をビルドしていない。このパッケージに func TestMain(m *testing.M) { e2e.Main(m) } を置く")
	}
	args, err := options(args)
	must(t, err)
	a := &App{t: t, root: t.TempDir(), latest: latest}
	a.dir, a.repo = filepath.Join(a.root, "ws"), filepath.Join(a.root, "app")
	newRepo(t, a.repo)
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

func (a *App) Dir() string  { return a.dir }  // 保存先
func (a *App) Repo() string { return a.repo } // 元のリポジトリ

// Restart は、管理側を突然終わらせ、同じ保存先で起動し直す。
func (a *App) Restart() { a.t.Helper(); a.kill(); a.serve() }

// open は、新しい保存先を a.latest の進め方で用意して起動する。
func (a *App) open() {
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
func (a *App) prepare(set func(*domain.Settings)) {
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

func (a *App) serve() {
	a.t.Helper()
	a.out, a.stderr = &bytes.Buffer{}, &bytes.Buffer{}
	r, w, err := os.Pipe()
	must(a.t, err)
	a.cmd = exec.Command(binary, append([]string{"serve", "--dir", a.dir, "--repo", a.repo, "--port", "0", "--fleet", filepath.Join(a.root, "fleet")}, a.args...)...)
	a.cmd.Stdout, a.cmd.Stderr = w, a.stderr
	codex := filepath.Join(a.root, "codex") // 利用者の設定を読まない
	must(a.t, os.MkdirAll(codex, 0o700))
	a.cmd.Env = append(withoutLogins(os.Environ()), "FLYWHEEL_DEMO_DELAY_MS=50", "CODEX_HOME="+codex)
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
func (a *App) hush() {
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

func (a *App) kill() {
	if a.cmd != nil {
		_ = a.cmd.Process.Kill()
		_ = a.cmd.Wait()
		a.cmd = nil
	}
}

// Call は、接続の鍵を付けて API を呼ぶ。header の空の値は、そのヘッダーを外す。
func (a *App) Call(method, path string, body any, header map[string]string) (int, []byte) {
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

// H は、操作の中身。
type H = map[string]any

type Result struct {
	OK, Already                        bool
	ID, RequestID, IssueID, DecisionID string
}

// Do は、画面と同じ操作を 1 つ行う。断られたら試験を止める。
func (a *App) Do(body H) Result {
	a.t.Helper()
	code, b := a.Call("POST", "/api/action", body, nil)
	if code != 200 {
		a.t.Fatalf("%v → %d %s", body, code, b)
	}
	var r Result
	must(a.t, json.Unmarshal(b, &r))
	return r
}

// Refused は、操作が code で断られることを確かめ、理由を返す。
func (a *App) Refused(body H, code int) string {
	a.t.Helper()
	got, b := a.Call("POST", "/api/action", body, nil)
	if got != code {
		a.t.Fatalf("%v → %d（期待 %d） %s", body, got, code, b)
	}
	return string(b)
}

type State struct{ view.State }

// State は、いまの状態を読む。
func (a *App) State() State {
	a.t.Helper()
	code, b := a.Call("GET", "/api/state", nil, nil)
	if code != 200 {
		a.t.Fatalf("state → %d %s", code, b)
	}
	var s State
	must(a.t, json.Unmarshal(b, &s))
	return s
}

func (s State) Issue(id string) domain.Issue {
	for _, i := range s.Issues {
		if i.ID == id {
			return i
		}
	}
	return domain.Issue{}
}

func (s State) Request(id string) domain.Request {
	for _, r := range s.Requests {
		if r.ID == id {
			return r
		}
	}
	return domain.Request{}
}

// RunsOf は、課題の実行。
func (s State) RunsOf(issue string) []view.Run {
	var out []view.Run
	for _, r := range s.Runs {
		if r.IssueID == issue {
			out = append(out, r)
		}
	}
	return out
}

// OpenDecision は、その種類の未回答の判断。無ければ nil。
func (s State) OpenDecision(kind string) *domain.Decision {
	for i := range s.Decisions {
		if d := &s.Decisions[i]; d.Status == domain.Open && d.Kind == kind {
			return d
		}
	}
	return nil
}

// Until は、ok になるまで状態を読み直す。60 秒で試験を止める。
func (a *App) Until(what string, ok func(State) bool) State {
	a.t.Helper()
	end := time.Now().Add(60 * time.Second)
	for {
		s := a.State()
		if ok(s) {
			return s
		}
		if time.Now().After(end) {
			b, _ := json.MarshalIndent(H{"issues": s.Issues, "runs": s.Runs, "decisions": s.Decisions, "requests": s.Requests, "latest": s.Latest, "candidates": s.Candidates, "activities": s.Activities}, "", " ")
			a.t.Fatalf("待っても起きない: %s\n%s", what, b)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Done は、課題の完了を待つ。
func (a *App) Done(issue string) State {
	a.t.Helper()
	return a.Until(issue+" の完了", func(s State) bool { return s.Issue(issue).Status == domain.Done })
}

type Detail struct {
	Run      view.Run
	Attempts []domain.Attempt
	Evidence []domain.Evidence
	Method   domain.Method
	Diff     string
	Tests    []struct{ Name, Body string }
	Fetch    string
}

// Detail は、実行の試行・証拠・差分を読む。
func (a *App) Detail(run string) Detail {
	a.t.Helper()
	code, b := a.Call("GET", "/api/run?id="+run, nil, nil)
	if code != 200 {
		a.t.Fatalf("run → %d %s", code, b)
	}
	var d Detail
	must(a.t, json.Unmarshal(b, &d))
	return d
}

// Show は、控えのリポジトリにある rev の file の内容。
func (a *App) Show(rev, file string) string {
	a.t.Helper()
	return Git(a.t, a.root, "--git-dir", filepath.Join(a.dir, "mirror.git"), "show", rev+":"+file)
}

//go:embed testdata/stub-ai
var stubAI []byte

// StubAI は、Claude Code と Codex の CLI の入出力をまねる模擬AI。試験ごとに別の場所に置き、通信はしない。
type StubAI struct {
	t   *testing.T
	dir string
}

func NewStubAI(t *testing.T) *StubAI {
	t.Helper()
	s := &StubAI{t, t.TempDir()}
	for _, n := range []string{"claude", "codex"} {
		must(t, os.WriteFile(filepath.Join(s.dir, n), stubAI, 0o755))
	}
	return s
}

func (s *StubAI) args() []string {
	return []string{"--claude", filepath.Join(s.dir, "claude"), "--codex", filepath.Join(s.dir, "codex")}
}

// Start は、この模擬AIにつないで起動する。OS の制限を掛けられない環境（受入テストの中など）では、検査を制限なしで動かす。
// 検査の隔離そのものを確かめる試験には使わない。
func (s *StubAI) Start(args ...string) *App {
	s.t.Helper()
	return s.startOn(Start, args...)
}

func (s *StubAI) startOn(begin func(*testing.T, ...string) *App, args ...string) *App {
	s.t.Helper()
	a := begin(s.t, append(s.args(), args...)...)
	if !isolate.CanConfine() {
		s.t.Log("検査の書き込み先と通信を制限できない環境なので、制限なしで動かす（隔離は未確認）")
		set := a.State().Settings
		set.AllowUnconfined = true
		a.Do(H{"action": "settings", "settings": set})
	}
	return a
}

// Script は、模擬AIの台本を JSON で置く。名前と形は testdata/stub-ai の hook にある。
func (s *StubAI) Script(name string, v any) {
	s.t.Helper()
	b, err := json.Marshal(v)
	must(s.t, err)
	must(s.t, os.WriteFile(filepath.Join(s.dir, name), b, 0o600))
}

// StubCall は、模擬AIが受けた 1 回の依頼。Env は環境変数の名前だけ。
type StubCall struct {
	CLI, Role, Model, Session, Prompt string
	Resumed, Fenced                   bool
	Env                               []string
}

// Calls は、role（develop・accept・review・judge など）の依頼を順に返す。空なら全部。会話の発言は含まない。
func (s *StubAI) Calls(role string) (out []StubCall) {
	s.t.Helper()
	b, err := os.ReadFile(filepath.Join(s.dir, "calls.jsonl"))
	if errors.Is(err, fs.ErrNotExist) { // まだ一度も呼ばれていない
		return nil
	}
	must(s.t, err)
	for l := range bytes.Lines(b) {
		if !bytes.HasSuffix(l, []byte("\n")) { // 書いている途中の行
			break
		}
		var c StubCall
		must(s.t, json.Unmarshal(l, &c))
		if role == "" || c.Role == role {
			out = append(out, c)
		}
	}
	return
}
