package attempt

import (
	"os"
	"syscall"
	"time"
)

// proc は動いているプロセス 1 つ。start はプロセス番号の再利用を見分けるための開始時刻。
// 一覧は OS ごとの processes が作る。ps は、作業のプロセスを動かすサンドボックスの中では使えない。
type proc struct {
	pid, ppid, pgid int
	start           time.Time
}

// sameStart は同じプロセスの開始時刻か。Linux は PC の起動からの経過で計算するため、時計の補正で 1 秒ずれうる。
func sameStart(a, b time.Time) bool { return a.Sub(b).Abs() <= time.Second }

// tracker は 1 つのコマンドから生まれたプロセスを追う。グループの外へ出た子孫も、見つけた時点で覚える。
type tracker struct {
	pgid int
	seen map[int]time.Time
}

func (t *tracker) refresh() ([]proc, error) {
	ps, err := processes()
	if err != nil {
		return nil, err
	}
	var alive []proc
	in := map[int]bool{}
	for pid, start := range t.seen {
		if p, ok := ps[pid]; ok && sameStart(p.start, start) {
			in[pid] = true
		} else {
			delete(t.seen, pid)
		}
	}
	for grew := true; grew; {
		grew = false
		for pid, p := range ps {
			if !in[pid] && pid > 1 && pid != os.Getpid() && (p.pgid == t.pgid || in[p.ppid]) {
				in[pid], t.seen[pid], grew = true, p.start, true
			}
		}
	}
	for pid := range in {
		alive = append(alive, ps[pid])
	}
	return alive, nil
}

// stop は残っているものへ TERM を送り、猶予のあと KILL する。
func (t *tracker) stop(grace time.Duration) {
	sig, deadline := syscall.SIGTERM, time.Now().Add(grace)
	told := map[int]bool{}
	for wait := 10 * time.Millisecond; ; wait = min(wait*2, 200*time.Millisecond) {
		left, err := t.refresh()
		if err != nil {
			// 一覧を読めなくても、グループだけは止める。
			if syscall.Kill(-t.pgid, 0) == syscall.ESRCH {
				return
			}
			left = []proc{{pid: -t.pgid}}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			if sig == syscall.SIGKILL {
				return
			}
			sig, deadline = syscall.SIGKILL, time.Now().Add(5*time.Second)
		}
		for _, p := range left {
			if sig == syscall.SIGKILL || !told[p.pid] {
				told[p.pid] = true
				_ = syscall.Kill(p.pid, sig)
			}
		}
		time.Sleep(wait)
	}
}
