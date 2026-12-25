package attempt

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

// processes は動いているプロセスの一覧（終了済みで親の回収を待つものは除く）。
func processes() (map[int]proc, error) {
	boot, err := bootTime()
	if err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	ps := map[int]proc{}
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + d.Name() + "/stat")
		if err != nil {
			continue // 読む間に終わった
		}
		// 2 番目の項目（名前）は空白や括弧を含みうるので、最後の括弧の後ろを読む。
		s := string(b)
		f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		if len(f) < 20 || f[0] == "Z" || f[0] == "X" {
			continue
		}
		p := proc{pid: pid}
		p.ppid, _ = strconv.Atoi(f[1])
		p.pgid, _ = strconv.Atoi(f[2])
		ticks, _ := strconv.ParseInt(f[19], 10, 64)
		p.start = boot.Add(time.Duration(ticks) * 10 * time.Millisecond) // 単位は常に 1/100 秒（USER_HZ）
		ps[pid] = p
	}
	return ps, nil
}

func bootTime() (time.Time, error) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, err
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return time.Unix(n, 0).UTC(), err
		}
	}
	return time.Time{}, errors.New("/proc/stat に btime がありません")
}
