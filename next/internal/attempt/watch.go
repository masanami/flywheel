package attempt

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const tailBytes = 8 << 10

var (
	killGrace = 5 * time.Second        // TERM から KILL まで
	watchTick = 200 * time.Millisecond // 取消・制限時間を見る間隔
	lockWait  = 3 * time.Second        // 照合の一瞬のロックとぶつかったときに待つ上限
)

// Main は見張りの本体。コマンドを順に動かし、結果を必ず result.json に残す。
func Main(dir string) int {
	// 子がいま持つ印を環境から外し、枠のファイルは決めた子にだけ渡す。
	n, _ := strconv.Atoi(os.Getenv(fdsEnv))
	_ = os.Unsetenv(fdsEnv)
	var shared []*os.File
	for i := range n {
		syscall.CloseOnExec(3 + i)
		shared = append(shared, os.NewFile(uintptr(3+i), "slot"))
	}
	lock, err := waitLock(filepath.Join(dir, lockFile))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// 始まった・終わった試行は、結果が無くても動かし直さない（明示的な再試行は別の試行になる）。
	if lock == nil || exists(dir, resultFile) || exists(dir, startedFile) {
		return 0
	}
	w := &watcher{dir: dir, shared: append([]*os.File{lock}, shared...)}
	code := w.main()
	// 居残った子孫がファイルを開いたままでも、終わった試行の枠は空ける。
	for _, f := range w.shared {
		_ = flock(f, syscall.LOCK_UN)
	}
	return code
}

func waitLock(path string) (*os.File, error) {
	for end := time.Now().Add(lockWait); ; time.Sleep(20 * time.Millisecond) {
		f, err := tryLock(path)
		if f != nil || err != nil || time.Now().After(end) || exists(filepath.Dir(path), startedFile) {
			return f, err
		}
	}
}

type watcher struct {
	dir      string
	shared   []*os.File
	spec     Spec
	started  started
	deadline time.Time
	signals  chan os.Signal
}

func (w *watcher) main() int {
	watch, err := tryLock(filepath.Join(w.dir, watchFile))
	if err != nil || watch == nil {
		fmt.Fprintln(os.Stderr, "watch.lock:", err)
		return 1
	}
	defer func() { _ = watch.Close() }()
	w.started = started{PID: os.Getpid(), StartedAt: time.Now().UTC()}
	res := Result{Status: "exited", Commands: []CommandResult{}, StartedAt: w.started.StartedAt}
	if err := w.prepare(); err != nil {
		res.Status, res.ExitCode, res.Error = "spawn_error", -1, err.Error()
	} else {
		w.runAll(&res)
	}
	res.EndedAt = time.Now().UTC()
	if err := writeJSON(filepath.Join(w.dir, resultFile), res); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func (w *watcher) prepare() error {
	path := filepath.Join(w.dir, specFile)
	spec, err := readJSON[Spec](path)
	if err != nil {
		return err
	}
	if spec == nil {
		return errors.New("spec.json がありません")
	}
	w.spec, w.started.AttemptID = *spec, spec.AttemptID
	if ps, err := processes(); err == nil {
		w.started.Boot = ps[1].start
	}
	if err := w.writeStarted(); err != nil {
		return err
	}
	// 認証情報は動かすためだけに要る。調査用に残すファイルからは消す。
	masked := *spec
	masked.Env = maskSecrets(spec.Env)
	if err := writeJSON(path, masked); err != nil {
		return err
	}
	if spec.TimeoutS > 0 {
		w.deadline = time.Now().Add(time.Duration(spec.TimeoutS) * time.Second)
	}
	// HUP は無視し、TERM・INT（PC の終了など）は子を片付けてから結果を残して終わる。
	w.signals = make(chan os.Signal, 4)
	signal.Notify(w.signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	return nil
}

func (w *watcher) writeStarted() error {
	return writeJSON(filepath.Join(w.dir, startedFile), w.started)
}

var secretName = regexp.MustCompile(`(?i)TOKEN|SECRET|PASSW|CREDENTIAL|API_?KEY`)

func maskSecrets(env []string) []string {
	out := make([]string, len(env))
	for i, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); secretName.MatchString(k) {
			kv = k + "=***"
		}
		out[i] = kv
	}
	return out
}

func (w *watcher) runAll(res *Result) {
	for i, c := range w.spec.Commands {
		if res.Status = w.stopReason(); res.Status != "" {
			break
		}
		cr, status, err := w.run(i, c)
		res.Status = status
		if err != nil {
			res.Error = err.Error()
		}
		res.Commands = append(res.Commands, cr)
		if res.ExitCode == 0 {
			res.ExitCode = cr.ExitCode
		}
		if status != "exited" || (cr.ExitCode != 0 && w.spec.StopOnErr) {
			break
		}
	}
	switch res.Status {
	case "", "exited":
		res.Status = "exited"
		return
	case "lost":
		res.Error = "見張りが終了の合図を受けて止まりました"
	}
	if res.ExitCode == 0 {
		res.ExitCode = -1
	}
}

// stopReason は止めるべき理由（cancelled・timeout・lost）。無ければ空。
func (w *watcher) stopReason() string {
	for {
		select {
		case s := <-w.signals:
			if s != syscall.SIGHUP {
				return "lost"
			}
			continue
		default:
		}
		break
	}
	if exists(w.dir, cancelFile) {
		return "cancelled"
	}
	if !w.deadline.IsZero() && time.Now().After(w.deadline) {
		return "timeout"
	}
	return ""
}

// run は 1 つのコマンドを自分のグループで動かし、子孫が残らない状態にしてから戻る。
func (w *watcher) run(i int, c Command) (CommandResult, string, error) {
	cr := CommandResult{Label: c.Label, ExitCode: -1}
	began := time.Now()
	fail := func(err error) (CommandResult, string, error) {
		cr.Tail, cr.Millis = err.Error(), time.Since(began).Milliseconds()
		return cr, "spawn_error", err
	}
	if len(c.Argv) == 0 {
		return fail(errors.New("コマンドが空です"))
	}
	base := filepath.Join(w.dir, strconv.Itoa(i))
	var files []*os.File
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	for _, ext := range []string{".out", ".err"} {
		f, err := os.OpenFile(base+ext, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
		if err != nil {
			return fail(err)
		}
		files = append(files, f)
	}
	name := c.Argv[0]
	if strings.Contains(name, "/") && !filepath.IsAbs(name) {
		name = filepath.Join(c.Dir, name)
	}
	cmd := exec.Command(name, c.Argv[1:]...) // PATH は Start が spec の値にしている
	cmd.Args[0] = c.Argv[0]
	cmd.Dir, cmd.Env = c.Dir, append([]string{}, w.spec.Env...)
	cmd.Stdout, cmd.Stderr = files[0], files[1]
	cmd.ExtraFiles = w.shared // 見張りが死んでも、子が生きている間はロックと枠が残る
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if w.spec.StdinFile != "" {
		in, err := os.Open(w.spec.StdinFile)
		if err != nil {
			return fail(err)
		}
		files = append(files, in)
		cmd.Stdin = in
	}
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	pid := cmd.Process.Pid
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()

	tr := &tracker{pgid: pid, seen: map[int]time.Time{}}
	w.started.Child, w.started.ChildStart = pid, time.Now().UTC()
	_, _ = tr.refresh()
	if s, ok := tr.seen[pid]; ok {
		w.started.ChildStart = s
	}
	if err := w.writeStarted(); err != nil {
		fmt.Fprintln(os.Stderr, err) // 記録できなくても、ロックで照合できる
	}

	status := "exited"
	tick := time.NewTicker(watchTick)
	defer tick.Stop()
	for n, running := 1, true; running; n++ {
		select {
		case <-done:
			running = false
		case <-tick.C:
			if status = w.stopReason(); status != "" {
				tr.stop(killGrace)
				<-done
				running = false
				continue
			}
			status = "exited"
			if n%25 == 0 { // グループを抜けた子孫を、親が居るうちに覚える
				_, _ = tr.refresh()
			}
		}
	}
	cr.Millis = time.Since(began).Milliseconds()
	tr.stop(killGrace)
	cr.ExitCode = exitCode(cmd.ProcessState)
	cr.Tail = tails(files[0], files[1])
	return cr, status, nil
}

func exitCode(s *os.ProcessState) int {
	if ws, ok := s.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return s.ExitCode()
}

// tails は両方の末尾を合わせて tailBytes に収める。片方が短ければ、もう片方へ回す。
func tails(out, errf *os.File) string {
	o, e := tail(out), tail(errf)
	half := tailBytes / 2
	switch {
	case len(o)+len(e) <= tailBytes:
	case len(e) < half:
		o = o[len(o)-(tailBytes-len(e)):]
	case len(o) < half:
		e = e[len(e)-(tailBytes-len(o)):]
	default:
		o, e = o[len(o)-half:], e[len(e)-half:]
	}
	var parts []string
	for _, b := range [][]byte{o, e} {
		if s := strings.TrimSpace(strings.ToValidUTF8(string(b), "")); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
}

func tail(f *os.File) []byte {
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	b, _ := io.ReadAll(io.NewSectionReader(f, max(0, st.Size()-tailBytes), tailBytes))
	return b
}
