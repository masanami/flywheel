package attempt

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// 試験のバイナリ自身が見張りの役をする。
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "__attempt" {
		killGrace, watchTick = 500*time.Millisecond, 20*time.Millisecond
		os.Exit(Main(os.Args[2]))
	}
	killGrace = 500 * time.Millisecond
	os.Exit(m.Run())
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("待っても起きない: %s", what)
		}
	}
}

func sh(script string) Spec {
	return Spec{AttemptID: "A-1", Env: []string{"PATH=/usr/bin:/bin", "MY_TOKEN=hide-me"},
		Commands: []Command{{Argv: []string{"sh", "-c", script}, Dir: "/"}}}
}

func start(t *testing.T, dir string, s Spec, inherit ...*os.File) {
	t.Helper()
	must(t, Start(os.Args[0], dir, s, inherit))
	t.Cleanup(func() { // 失敗した試験でもプロセスを残さない
		_ = Cancel(dir)
		until(t, "後始末", func() bool { st, _, _ := Inspect(dir); return st == StatusFinished || st == StatusDead })
	})
}

func status(t *testing.T, dir string) Status {
	t.Helper()
	s, _, err := Inspect(dir)
	must(t, err)
	return s
}

func waitResult(t *testing.T, dir string) *Result {
	t.Helper()
	var r *Result
	until(t, "結果", func() bool {
		s, x, err := Inspect(dir)
		must(t, err)
		r = x
		return s == StatusFinished
	})
	return r
}

func pidIn(t *testing.T, path string) int {
	t.Helper()
	var pid int
	until(t, path, func() bool {
		b, _ := os.ReadFile(path)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		return pid > 0 && strings.HasSuffix(string(b), "\n")
	})
	return pid
}

func gone(t *testing.T, pid int) {
	t.Helper()
	until(t, "プロセスの終了", func() bool {
		ps, err := processes()
		must(t, err)
		_, ok := ps[pid]
		return !ok
	})
}

func touch(t *testing.T, path string) { t.Helper(); must(t, os.WriteFile(path, nil, 0o600)) }

func TestRunsCommandsInOrderAndKeepsResult(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "試行 1")
	s := sh("")
	s.StopOnErr = true
	s.StdinFile = filepath.Join(t.TempDir(), "in")
	must(t, os.WriteFile(s.StdinFile, []byte("標準入力"), 0o600))
	s.Commands = []Command{
		{Label: "一", Argv: []string{"sh", "-c", "cat; echo $MY_TOKEN; echo err >&2"}, Dir: "/"},
		{Label: "二", Argv: []string{"sh", "-c", "head -c 20000 /dev/zero | tr '\\0' x; exit 3"}, Dir: "/"},
		{Label: "三", Argv: []string{"true"}, Dir: "/"},
	}
	start(t, dir, s)
	r := waitResult(t, dir)
	if r.Status != "exited" || r.ExitCode != 3 || len(r.Commands) != 2 || r.Commands[0].Tail != "標準入力hide-me\nerr" || len(r.Commands[1].Tail) != tailBytes {
		t.Fatalf("%+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "1.out")); len(b) != 20000 {
		t.Fatal(len(b))
	}
	if b, _ := os.ReadFile(filepath.Join(dir, specFile)); strings.Contains(string(b), "hide-me") {
		t.Fatal("spec.json に認証情報が残っている")
	}
	bad := filepath.Join(t.TempDir(), "bad")
	s.Commands = []Command{{Argv: []string{"no-such-command-xyz"}, Dir: "/"}}
	start(t, bad, s)
	if r := waitResult(t, bad); r.Status != "spawn_error" || r.Error == "" {
		t.Fatalf("%+v", r)
	}
}

func TestStartedOnlyOnce(t *testing.T) {
	dir, mark := t.TempDir(), t.TempDir()
	s := sh("echo run >> " + mark + "/runs; while [ ! -e " + mark + "/go ]; do sleep 0.02; done")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := Start(os.Args[0], dir, s, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	start(t, dir, s)
	until(t, "起動", func() bool { _, err := os.Stat(mark + "/runs"); return err == nil })
	if s := status(t, dir); s != StatusRunning {
		t.Fatal(s)
	}
	if _, err := Settle(dir); !errors.Is(err, ErrAlive) {
		t.Fatalf("動いている試行を確定した: %v", err)
	}
	touch(t, mark+"/go")
	waitResult(t, dir)
	start(t, dir, s) // 終わった試行は動かし直さない
	if code := Main(dir); code != 0 {
		t.Fatal(code)
	}
	if b, _ := os.ReadFile(mark + "/runs"); string(b) != "run\n" {
		t.Fatalf("%q", b)
	}
}

func TestSettledAttemptNeverStartsLater(t *testing.T) {
	dir, mark := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	must(t, writeJSON(filepath.Join(dir, specFile), sh("touch "+mark)))
	if s := status(t, dir); s != StatusStarting {
		t.Fatal(s)
	}
	r, err := Settle(dir)
	must(t, err)
	if r.Status != "not_started" {
		t.Fatalf("%+v", r)
	}
	if Main(dir) != 0 { // 遅れて動き始めた見張り
		t.Fatal("watcher failed")
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("確定した試行が動いた")
	}
}

func TestOrphanKeepsSlotUntilChildEnds(t *testing.T) {
	dir, mark := t.TempDir(), t.TempDir()
	slot, err := tryLock(filepath.Join(mark, "slot"))
	must(t, err)
	start(t, dir, sh("echo $$ > "+mark+"/pid; while [ ! -e "+mark+"/go ]; do sleep 0.02; done"), slot)
	must(t, slot.Close())
	child := pidIn(t, mark+"/pid")
	var st *started
	until(t, "子の記録", func() bool { st, err = readStarted(dir); must(t, err); return st != nil && st.Child == child })
	must(t, syscall.Kill(st.PID, syscall.SIGKILL))
	until(t, "孤児", func() bool { return status(t, dir) == StatusOrphan })
	if _, err := Settle(dir); !errors.Is(err, ErrAlive) {
		t.Fatalf("孤児を確定した: %v", err)
	}
	if held, err := locked(filepath.Join(mark, "slot")); err != nil || !held {
		t.Fatalf("子が生きているのに枠が空いた: %v", err)
	}
	start(t, dir, sh("touch "+mark+"/twice")) // 重ねて起動しない
	touch(t, mark+"/go")
	gone(t, child)
	until(t, "dead", func() bool { return status(t, dir) == StatusDead })
	if held, _ := locked(filepath.Join(mark, "slot")); held {
		t.Fatal("枠が空かない")
	}
	r, err := Settle(dir)
	must(t, err)
	if r.Status != "lost" {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(mark + "/twice"); err == nil {
		t.Fatal("二重に動いた")
	}
}

func TestCancelStopsOrphan(t *testing.T) {
	dir, mark := t.TempDir(), t.TempDir()
	start(t, dir, sh("echo $$ > "+mark+"/pid; while :; do sleep 0.05; done"))
	child := pidIn(t, mark+"/pid")
	var st *started
	until(t, "子の記録", func() bool { st, _ = readStarted(dir); return st != nil && st.Child == child })
	must(t, syscall.Kill(st.PID, syscall.SIGKILL))
	until(t, "孤児", func() bool { return status(t, dir) == StatusOrphan })
	must(t, Cancel(dir))
	gone(t, child)
	until(t, "dead", func() bool { return status(t, dir) == StatusDead })
	if r, err := Settle(dir); err != nil || r.Status != "cancelled" {
		t.Fatalf("%+v %v", r, err)
	}
}

// 見張りが居なくなった試行も、制限時間を過ぎたら止められる。
func TestExpireStopsOrphan(t *testing.T) {
	dir, mark := t.TempDir(), t.TempDir()
	s := sh("echo $$ > " + mark + "/pid; while :; do sleep 0.05; done")
	s.TimeoutS = 3600
	start(t, dir, s)
	child := pidIn(t, mark+"/pid")
	var st *started
	until(t, "子の記録", func() bool { st, _ = readStarted(dir); return st != nil && st.Child == child })
	must(t, syscall.Kill(st.PID, syscall.SIGKILL))
	until(t, "孤児", func() bool { return status(t, dir) == StatusOrphan })
	must(t, Expire(dir, time.Now()))
	if status(t, dir) != StatusOrphan {
		t.Fatal("制限時間の前に止めた")
	}
	must(t, Expire(dir, time.Now().Add(2*time.Hour)))
	gone(t, child)
	until(t, "dead", func() bool { return status(t, dir) == StatusDead })
	if r, err := Settle(dir); err != nil || r.Status != "timeout" {
		t.Fatalf("%+v %v", r, err)
	}
}

// 取消・制限時間は、TERM を無視するものや、グループを抜けた子孫まで止める。
func TestCancelAndTimeoutStopDescendants(t *testing.T) {
	for _, how := range []string{"cancelled", "timeout"} {
		t.Run(how, func(t *testing.T) {
			dir, mark := t.TempDir(), t.TempDir()
			// perl で別のセッションの孫を作る（sh だけでは作れない）。
			s := sh(`trap '' TERM
				perl -e 'use POSIX; POSIX::setsid(); open(F,">","` + mark + `/far"); print F "$$\n"; close F; sleep 600' &
				sh -c 'trap "" TERM; echo $$ > ` + mark + `/near; while :; do sleep 0.05; done' &
				while :; do sleep 0.05; done`)
			if how == "timeout" {
				s.TimeoutS = 1
			}
			start(t, dir, s)
			if how == "cancelled" {
				far, near := pidIn(t, mark+"/far"), pidIn(t, mark+"/near")
				must(t, Cancel(dir))
				defer func() { gone(t, far); gone(t, near) }()
			}
			if r := waitResult(t, dir); r.Status != how || r.ExitCode == 0 {
				t.Fatalf("%+v", r)
			}
			if b, err := os.ReadFile(mark + "/near"); err == nil {
				if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); pid > 0 {
					gone(t, pid)
				}
			}
		})
	}
}

func TestLeftoverBackgroundProcessIsStopped(t *testing.T) {
	dir, mark := t.TempDir(), t.TempDir()
	start(t, dir, sh("sh -c 'echo $$ > "+mark+"/bg; exec sleep 600' & while [ ! -s "+mark+"/bg ]; do sleep 0.02; done; echo ok"))
	r := waitResult(t, dir)
	b, _ := json.Marshal(r)
	if r.Status != "exited" || r.ExitCode != 0 || r.Commands[0].Tail != "ok" {
		t.Fatalf("%s", b)
	}
	gone(t, pidIn(t, mark+"/bg"))
}

// ロックを放した瞬間に、起動中の子（exec の前）が同じファイルを持っていても、動いているとは見ない。
func TestUnlockReleasesForkedCopy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lock")
	f, err := tryLock(p)
	if err != nil || f == nil {
		t.Fatal(f, err)
	}
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Close(fd) }()
	unlock(f)
	if held, err := locked(p); held || err != nil {
		t.Errorf("放したロックが残っています: %v", err)
	}
}
