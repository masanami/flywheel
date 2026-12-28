package resource

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

// 契約枠は、ハーネスが知らせた値を計測時点とともに残す。契約は PC の中で共有するので、置き場も共有する。

// quotaFresh は、計測した値をいまの値として示す長さ。過ぎたら古い値と示す。
const quotaFresh = 30 * time.Minute

// 契約枠の様子。
const (
	QuotaNone  = "none"  // 取得していない
	QuotaFresh = "fresh" // 取得済み
	QuotaStale = "stale" // 前に取得した値で、いまの値とは限らない
)

type Window struct {
	Name     string     `json:"name"`
	Minutes  int64      `json:"minutes,omitempty"` // 枠の長さ
	Used     *float64   `json:"used"`              // 利用率（%）。nil は未取得で、0% ではない
	ResetsAt *time.Time `json:"resetsAt"`
	At       time.Time  `json:"at"` // 計測時点
	Stale    string     `json:"stale,omitempty"`
}

type Quota struct {
	Harness string   `json:"harness"`
	Status  string   `json:"status"`
	Source  string   `json:"source,omitempty"`
	How     string   `json:"how"` // 取得元と、取得できない場合
	Windows []Window `json:"windows"`
}

func (m *Machine) quotaPath(harness string) (string, error) {
	if !validName.MatchString(harness) {
		return "", fmt.Errorf("ハーネスの名前 %q は使えません", harness)
	}
	return filepath.Join(m.home, "quota", harness+".json"), nil
}

// Measure は、知らされた枠だけを置き換える。知らせに無い枠の、前の値と計測時点は残す。
func (m *Machine) Measure(harness, source string, ws []Window) error {
	p, err := m.quotaPath(harness)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(p+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer unlock(lock)
	if err := flock(lock, syscall.LOCK_EX); err != nil {
		return err
	}
	q, err := readQuota(p)
	if err != nil {
		q = Quota{} // 壊れた記録は、新しい計測で置き換える
	}
	q.Harness, q.Source = harness, source
	for _, w := range ws {
		i := slices.IndexFunc(q.Windows, func(x Window) bool { return x.Name == w.Name })
		if i < 0 {
			q.Windows = append(q.Windows, w)
		} else if !w.At.Before(q.Windows[i].At) {
			q.Windows[i] = w
		}
	}
	return writeJSON(p, q)
}

func readQuota(p string) (Quota, error) {
	var q Quota
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return q, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &q)
	}
	return q, err
}

// Quota は、いま示せる契約枠。計測していなければ QuotaNone で、値は持たない。
func (m *Machine) Quota(harness string) (Quota, error) {
	none := Quota{Harness: harness, Status: QuotaNone, Windows: []Window{}}
	p, err := m.quotaPath(harness)
	if err != nil {
		return none, err
	}
	q, err := readQuota(p)
	if err != nil || len(q.Windows) == 0 {
		return none, err
	}
	q.Harness, q.Status = harness, QuotaStale
	for i := range q.Windows {
		w := &q.Windows[i]
		w.Stale = ""
		switch {
		case w.ResetsAt != nil && !m.now().Before(*w.ResetsAt):
			w.Stale = "計測の後に枠がリセットされています"
		case m.now().Sub(w.At) >= quotaFresh:
			w.Stale = "計測から時間がたっています"
		default:
			q.Status = QuotaFresh
		}
	}
	return q, nil
}
