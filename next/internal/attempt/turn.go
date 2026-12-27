package attempt

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Turn は、起動したまま続けるプロセスが受け持つ 1 回分の試行。記録とロックの形は Main と同じなので、
// 管理側は Inspect・Cancel・Settle をそのまま使える。
type Turn struct {
	dir     string
	locks   []*os.File
	started started
}

// Claim は dir の試行を受け持つ。すでに始まった・終わった・別の者が持つ試行なら nil。同じ試行を 2 度は始めない。
func Claim(dir string) (*Turn, error) {
	lock, err := waitLock(filepath.Join(dir, lockFile))
	if err != nil || lock == nil {
		return nil, err
	}
	if exists(dir, resultFile) || exists(dir, startedFile) {
		unlock(lock)
		return nil, nil
	}
	watch, err := tryLock(filepath.Join(dir, watchFile))
	if err != nil || watch == nil {
		unlock(lock)
		return nil, err
	}
	t := &Turn{dir: dir, locks: []*os.File{lock, watch}, started: started{AttemptID: filepath.Base(dir), PID: os.Getpid(), StartedAt: time.Now().UTC()}}
	if ps, err := processes(); err == nil {
		t.started.Boot = ps[1].start
	}
	if err := t.write(); err != nil {
		t.release()
		return nil, err
	}
	return t, nil
}

func (t *Turn) write() error { return writeJSON(filepath.Join(t.dir, startedFile), t.started) }

// By は、この回を処理するプロセスを記録する。受け持つ側が突然終わっても、残ったプロセスを見分けて止められる。
func (t *Turn) By(g *Group) error {
	t.started.Child, t.started.ChildStart = g.tr.pgid, g.start
	return t.write()
}

// Cancelled は、管理側が取消を頼んだか。
func (t *Turn) Cancelled() bool { return exists(t.dir, cancelFile) }

// Finish は結果を 1 度だけ残し、受け持ちを終える。
func (t *Turn) Finish(status, reason string) error {
	defer t.release()
	r := Result{Status: status, Commands: []CommandResult{}, Error: reason, StartedAt: t.started.StartedAt, EndedAt: time.Now().UTC()}
	if status != "exited" {
		r.ExitCode = -1
	}
	return writeJSON(filepath.Join(t.dir, resultFile), r)
}

func (t *Turn) release() {
	for _, f := range t.locks {
		unlock(f)
	}
	t.locks = nil
}

// Group は、自分のグループで動かしている 1 つのコマンドと、その子孫。
type Group struct {
	tr    *tracker
	start time.Time
	done  chan struct{}
}

// Spawn は cmd を自分のグループで動かす。
func Spawn(cmd *exec.Cmd) (*Group, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	g := &Group{tr: &tracker{pgid: pid, seen: map[int]time.Time{}}, start: time.Now().UTC(), done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(g.done) }()
	_, _ = g.tr.refresh()
	if s, ok := g.tr.seen[pid]; ok {
		g.start = s
	}
	return g, nil
}

// PID は、動かしたコマンドのプロセス番号。
func (g *Group) PID() int { return g.tr.pgid }

// Watch は、グループを抜けた子孫を、親が居るうちに覚える。
func (g *Group) Watch() { _, _ = g.tr.refresh() }

// Done は、コマンド本体が終わると閉じる。
func (g *Group) Done() <-chan struct{} { return g.done }

// Stop は、コマンドと残った子孫を止めて、終わるのを待つ。
func (g *Group) Stop() {
	g.tr.stop(killGrace)
	<-g.done
}

// Kill は、コマンドと残った子孫を、もう何も進ませずに止める。
func (g *Group) Kill() {
	_ = g.Pause()
	g.tr.stop(-1)
	<-g.done
}

// Pause は、コマンドを一時停止する。Resume まで何も進まない。
func (g *Group) Pause() error { return syscall.Kill(-g.tr.pgid, syscall.SIGSTOP) }

func (g *Group) Resume() error { return syscall.Kill(-g.tr.pgid, syscall.SIGCONT) }

// Leftover は、動かしたコマンドを後から見分けるための記録。
type Leftover struct {
	PID   int       `json:"pid"`
	Start time.Time `json:"start"`
	Boot  time.Time `json:"boot"`
}

// Leftover は、このグループの記録。
func (g *Group) Leftover() Leftover {
	l := Leftover{PID: g.tr.pgid, Start: g.start}
	if ps, err := processes(); err == nil {
		l.Boot = ps[1].start
	}
	return l
}

// Kill は、もう何も進ませずに止める。
func (l Leftover) Kill() error {
	s := started{Child: l.PID, ChildStart: l.Start, Boot: l.Boot}
	t, err := s.tracker()
	if t != nil {
		_ = syscall.Kill(-l.PID, syscall.SIGSTOP)
		t.stop(-1)
	}
	return err
}

// Stop は、受け持つ側が突然終わって残ったコマンドを止める。同じ番号が別のプロセスに使われていれば何もしない。
func (l Leftover) Stop() error {
	s := started{Child: l.PID, ChildStart: l.Start, Boot: l.Boot}
	t, err := s.tracker()
	if t != nil {
		t.stop(killGrace)
	}
	return err
}
