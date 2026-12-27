package resource

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestQuotaKeepsMeasuredAndMissingApart(t *testing.T) {
	m, at := New(t.TempDir()), time.Unix(1_800_000_000, 0)
	m.now = func() time.Time { return at }
	if q, err := m.Quota("claude"); err != nil || q.Status != QuotaNone || len(q.Windows) != 0 {
		t.Fatalf("計測の前 = %+v %v", q, err)
	}
	used, resets := 42.0, at.Add(2*time.Hour)
	measure := func(ws ...Window) {
		t.Helper()
		if err := m.Measure("claude", "知らせ", ws); err != nil {
			t.Fatal(err)
		}
	}
	measure(Window{Name: "five_hour", Used: &used, ResetsAt: &resets, At: at}, Window{Name: "seven_day", At: at})
	q, err := m.Quota("claude")
	if err != nil || q.Status != QuotaFresh || *q.Windows[0].Used != 42 || q.Windows[0].Stale != "" || !q.Windows[0].At.Equal(at) || q.Windows[1].Used != nil {
		t.Fatalf("計測の直後 = %+v %v", q, err)
	}
	at = at.Add(quotaFresh)
	if q, _ = m.Quota("claude"); q.Status != QuotaStale || q.Windows[0].Stale == "" || *q.Windows[0].Used != 42 {
		t.Errorf("時間がたった値 = %+v", q)
	}
	// 知らせに無い枠は、前の値と計測時点を残す。遅れて届いた古い計測では戻さない。
	now, before := 50.0, 1.0
	measure(Window{Name: "five_hour", Used: &now, ResetsAt: &resets, At: at})
	measure(Window{Name: "five_hour", Used: &before, At: at.Add(-time.Hour)})
	if q, _ = m.Quota("claude"); q.Status != QuotaFresh || *q.Windows[0].Used != 50 || q.Windows[1].Stale == "" {
		t.Errorf("新しい計測の後 = %+v", q)
	}
	at = resets // 計測から 30 分たたなくても、リセットの後は前の値
	measure(Window{Name: "five_hour", Used: &now, ResetsAt: &resets, At: at})
	if q, _ = m.Quota("claude"); q.Windows[0].Stale == "" {
		t.Errorf("リセットの後 = %+v", q)
	}
	if err := os.WriteFile(filepath.Join(m.home, "quota", "claude.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if q, err := m.Quota("claude"); err == nil || q.Status != QuotaNone || len(q.Windows) != 0 {
		t.Errorf("壊れた記録 = %+v %v", q, err)
	}
	if _, err := m.Quota("../x"); err == nil {
		t.Error("置き場の外を読んだ")
	}
}
