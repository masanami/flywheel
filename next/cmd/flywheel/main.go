// flywheel は刷新版の起動口。部品の組み合わせはここだけで行う。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/demo"
	"github.com/masanami/flywheel/next/internal/engine"
	"github.com/masanami/flywheel/next/internal/harness"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/server"
	"github.com/masanami/flywheel/next/internal/talk"
	"github.com/masanami/flywheel/next/internal/work"
	"github.com/masanami/flywheel/next/internal/workspace"
)

const usage = `使い方:
  flywheel serve --dir <保存先> --repo <Git リポジトリの絶対パス> [--port 0] [--demo] [--fleet <共有の置き場>]
  flywheel state --dir <保存先>              いまの状態を JSON で表示
  flywheel do    --dir <保存先> '<JSON>'     画面と同じ操作を 1 つ行う

最新版と出荷の状況は、state の latest（版・受入待ち・止めている理由・反映）と home.outlook にあります。関係する操作:
  {"action":"start-latest"}                                 これから始める課題を Latest に統合する進め方へ切り替える
  {"action":"candidate","retry":false}                      いまの適格な版を検証する。retry なら同じ版をもう一度検証する
  {"action":"reflect","answer":"allow|stop"}                検証済みの版を、対象の枝へ自動で反映することを許可するか、やめる
  {"action":"stand","id":"I-1","answer":"reflected|absent"} 元の枝に反映済みか決められない成果を決める
  {"action":"incoming","answer":"merge|retry|resolve"}      取り込みを保留した元の枝の変更を合わせるか、確かめ直すか、両立させる課題を加える
  {"action":"flaw","id":"F-1","answer":"fix"}               見つかった問題を直す課題を加える
  {"action":"flaw","id":"F-1","answer":"dismiss","note":"理由"} 理由を残し、その問題では出荷を止めない
  {"action":"restore","id":"I-1"}                           課題の変更だけを取り除き、元の振る舞いへ戻す課題を加える

保存先は必ず指定します。空のディレクトリなら新しく作り、刷新版の保存先なら続きから開きます。
`

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch args[0] {
	case "__attempt": // 見張り。管理側が終わっても動き続ける
		if len(args) != 2 {
			os.Exit(2)
		}
		os.Exit(attempt.Main(args[1]))
	case "__talk": // 会話を続けるハーネスの番人。応答の途中で管理側が終わっても動き続ける
		if len(args) != 2 {
			os.Exit(2)
		}
		os.Exit(talk.Main(args[1]))
	case "__leash": // 番人が突然終わったら、残ったハーネスを止める
		if len(args) != 2 {
			os.Exit(2)
		}
		os.Exit(talk.Leash(args[1]))
	case "__demo-ai":
		os.Exit(demo.Main())
	case "__demo-talk":
		os.Exit(demo.Talk(args[1:]))
	case "serve":
		err = serve(args[1:])
	case "state", "do":
		err = client(args[0], args[1:])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "flywheel:", err)
		os.Exit(1)
	}
}

const endpointFile = "endpoint"

func serve(args []string) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	dir := f.String("dir", "", "保存先")
	repo := f.String("repo", "", "対象の Git リポジトリの絶対パス")
	port := f.Int("port", 0, "待ち受ける番号。0 なら空いている番号")
	demoMode := f.Bool("demo", false, "試験モード。AI の代わりに、決まった動きの代役を使う")
	fleet := f.String("fleet", "", "実行枠と利用制限を PC の中で共有する置き場")
	claude := f.String("claude", "", "Claude Code の実行ファイル（既定は PATH の claude）")
	codex := f.String("codex", "", "Codex の実行ファイル（既定は PATH の codex）")
	chatIdle := f.Duration("chat-idle", talk.Idle, "応答の後に次の発言が無い会話のプロセスを止めるまでの時間。短い値は試験用")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *chatIdle <= 0 {
		return errors.New("--chat-idle は 0 より長くしてください")
	}
	if f.NArg() > 0 {
		return fmt.Errorf("余分な引数があります: %q", f.Args())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w, err := workspace.Open(ctx, *dir, *repo, *demoMode)
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()

	home, err := fleetDir(*fleet, w)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	e := &engine.Engine{Store: w.Store, Git: w.Git, Repo: w.Repo, Machine: resource.New(home), Dir: w.Dir, Exe: exe, Demo: w.Demo, ChatIdle: *chatIdle, Log: log,
		Harness: map[string]harness.Config{"claude": {Enabled: true, Sandbox: true, Command: *claude}, "codex": {Enabled: true, Sandbox: true, Command: *codex}}}
	if w.Demo {
		// 試験モードから実際の AI を起動できないようにする。
		e.Harness = map[string]harness.Config{"demo": {Enabled: true, Command: exe}}
	}
	svc := &work.Service{Store: w.Store, Repo: w.Repo.Source, CheckRef: e.CheckRef, HasMethod: func(name string) error {
		_, err := method.Load(filepath.Join(w.Dir, "methods"), name)
		return err
	}}

	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	n := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	api := &server.Server{Engine: e, Work: svc, Token: w.Token, Hosts: []string{"127.0.0.1:" + n, "localhost:" + n}, Log: log}
	srv := &http.Server{Handler: api.Handler(), ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn)}

	endpoint := filepath.Join(w.Dir, endpointFile)
	if err := os.WriteFile(endpoint, []byte("http://127.0.0.1:"+n), 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(endpoint) }()
	done := make(chan struct{})
	go func() { e.Run(ctx); close(done) }()
	fmt.Printf("http://127.0.0.1:%s/#%s\n", n, w.Token)
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		stop()
		<-done
		return err
	}
	<-done
	return nil
}

// fleetDir は、実行枠を共有する置き場。試験モードでは、指定が無ければ保存先の中に閉じる。
func fleetDir(flag string, w *workspace.Workspace) (string, error) {
	if flag == "" {
		flag = os.Getenv("FLYWHEEL_FLEET")
	}
	if flag != "" {
		return filepath.Abs(flag)
	}
	if w.Demo {
		return filepath.Join(w.Dir, "fleet"), nil
	}
	conf, err := os.UserConfigDir()
	return filepath.Join(conf, "flywheel-fleet"), err
}

// client は、起動中の Flywheel へ画面と同じ操作を送る。
func client(cmd string, args []string) error {
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	dir := f.String("dir", "", "保存先")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("--dir を指定してください")
	}
	base, err := os.ReadFile(filepath.Join(*dir, endpointFile))
	if err != nil {
		return errors.New("この保存先の Flywheel は起動していません")
	}
	key, err := os.ReadFile(filepath.Join(*dir, "token"))
	if err != nil {
		return err
	}
	method, path, body := http.MethodGet, "/api/state", []byte(nil)
	if cmd == "do" {
		if f.NArg() != 1 || !json.Valid([]byte(f.Arg(0))) {
			return errors.New("操作を JSON で 1 つ指定してください")
		}
		method, path, body = http.MethodPost, "/api/action", []byte(f.Arg(0))
	}
	req, err := http.NewRequest(method, string(base)+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(key)))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if _, err := io.Copy(os.Stdout, res.Body); err != nil {
		return err
	}
	fmt.Println()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("操作を受け付けられませんでした（%s）", res.Status)
	}
	return nil
}
