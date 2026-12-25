package attempt

import (
	"time"

	"golang.org/x/sys/unix"
)

const zombie = 5 // SZOMB（sys/proc.h）

// processes は動いているプロセスの一覧（終了済みで親の回収を待つものは除く）。
func processes() (map[int]proc, error) {
	ks, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	ps := make(map[int]proc, len(ks))
	for _, k := range ks {
		if k.Proc.P_stat == zombie {
			continue
		}
		pid := int(k.Proc.P_pid)
		ps[pid] = proc{pid: pid, ppid: int(k.Eproc.Ppid), pgid: int(k.Eproc.Pgid), start: time.Unix(k.Proc.P_starttime.Unix()).UTC()}
	}
	return ps, nil
}
