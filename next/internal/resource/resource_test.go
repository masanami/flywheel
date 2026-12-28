package resource

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// 2 つのワークスペース（別の Machine）が最後の枠を取り合う。持ち主は別プロセスで、異常終了させる。
func TestLastSlotGoesToOneAndIsRecoveredAfterKill(t *testing.T) {
	home := t.TempDir()
	must(t, os.WriteFile(filepath.Join(home, "machine.json"), []byte(`{"slots":{"heavy":1}}`), 0o600))
	var mu sync.Mutex
	var got []*Lease
	var wg sync.WaitGroup
	for _, ws := range []string{"A", "B", "C", "D"} {
		wg.Go(func() {
			l, reason, err := New(home).Acquire("heavy", ws)
			if err != nil || (l == nil) == (reason == "") {
				t.Errorf("%v %q", err, reason)
			}
			if l != nil {
				mu.Lock()
				got = append(got, l)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(got) != 1 {
		t.Fatalf("%d holders", len(got))
	}

	// 子へ渡して管理側が閉じても、子が生きている間は枠が残る。
	child := exec.Command("cat")
	in, err := child.StdinPipe()
	must(t, err)
	out, err := child.StdoutPipe()
	must(t, err)
	child.ExtraFiles = []*os.File{got[0].File()}
	must(t, child.Start())
	_, _ = io.WriteString(in, "x")
	_, err = io.ReadFull(out, make([]byte, 1))
	must(t, err)
	must(t, got[0].Close())
	m := New(home)
	l, reason, err := m.Acquire("heavy", "E")
	must(t, err)
	if l != nil || !strings.Contains(reason, "使用中") {
		t.Fatalf("slot leaked: %q", reason)
	}
	s, err := m.Slots()
	must(t, err)
	if i := slices.IndexFunc(s, func(x SlotState) bool { return x.Name == "heavy" }); i < 0 || len(s[i].Holders) != 1 {
		t.Fatalf("%+v", s)
	}
	must(t, child.Process.Kill())
	_ = child.Wait()
	if l, _, err = m.Acquire("heavy", "E"); err != nil || l == nil {
		t.Fatalf("slot not recovered: %v", err)
	}
	must(t, l.Close())
	if s, _ = m.Slots(); len(s[0].Holders) != 0 {
		t.Fatalf("%+v", s)
	}
}

// 枠を取った側が突然終わっても、結び付けたプロセスのロックが残る間は空かない。普通に返せば、プロセスが残っていても空く。
func TestSlotFollowsItsGuard(t *testing.T) {
	m := New(t.TempDir())
	must(t, m.SetLimits(map[string]int{"chat": 1}))
	path := filepath.Join(t.TempDir(), "alive")
	alive, err := os.Create(path)
	must(t, err)
	must(t, flock(alive, syscall.LOCK_EX))
	take := func() *Lease {
		t.Helper()
		l, _, err := m.Acquire("chat", "会話")
		must(t, err)
		return l
	}
	l := take()
	must(t, l.Guard(path))
	must(t, l.Release())
	if l = take(); l == nil {
		t.Fatal("返した枠が空かない")
	}
	must(t, l.Guard(path))
	must(t, l.Close()) // 異常終了では、記録を直せずにロックだけが外れる
	if take() != nil {
		t.Fatal("動いているのに枠が空いた")
	}
	s, err := m.Slots()
	must(t, err)
	if i := slices.IndexFunc(s, func(x SlotState) bool { return x.Name == "chat" }); len(s[i].Holders) != 1 || s[i].Holders[0].Holder != "会話" || s[i].Holders[0].Guard != "" {
		t.Fatalf("%+v", s)
	}
	must(t, alive.Close())
	if l = take(); l == nil {
		t.Fatal("終わったのに枠が空かない")
	}
	must(t, l.Guard(path))
	must(t, l.Close())
	must(t, os.Remove(path))
	if take() == nil {
		t.Fatal("記録だけが残った枠が空かない")
	}
}

func TestUsageLimitExpires(t *testing.T) {
	m := New(t.TempDir())
	now := time.Now()
	m.now = func() time.Time { return now }
	until := now.Add(time.Hour)
	must(t, m.Block("claude", "5 時間枠", &until))
	must(t, m.Block("claude", "不明", nil)) // 分かっている時刻は消えない
	l, err := New(m.home).Blocked("claude")
	must(t, err)
	if l == nil || !l.Until.Equal(until) || l.Estimated {
		t.Fatalf("%+v", l)
	}
	now = until
	if l, _ = m.Blocked("claude"); l != nil {
		t.Fatalf("%+v", l)
	}
	must(t, m.Block("claude", "不明", nil))
	if l, _ = m.Blocked("claude"); l == nil || !l.Estimated {
		t.Fatalf("%+v", l)
	}
	now = now.Add(recheckAfter)
	if l, _ = m.Blocked("claude"); l != nil {
		t.Fatalf("%+v", l)
	}
}

// ロックを放した瞬間に、起動中の子（exec の前）が同じファイルを持っていても、枠を使用中とは見ない。
func TestUnlockReleasesForkedCopy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lock")
	f, err := os.Create(p)
	must(t, err)
	must(t, flock(f, syscall.LOCK_EX))
	fd, err := syscall.Dup(int(f.Fd()))
	must(t, err)
	defer func() { _ = syscall.Close(fd) }()
	unlock(f)
	g, err := os.Open(p)
	must(t, err)
	defer func() { _ = g.Close() }()
	must(t, flock(g, syscall.LOCK_EX|syscall.LOCK_NB))
}

// 急がない処理は、枠が 2 本以上なら 1 本を空けておき、1 本しか無ければその 1 本を使う。
func TestSpareSlotIsLeft(t *testing.T) {
	for limit, want := range map[int]int{1: 1, 2: 1, 3: 2} {
		m := New(t.TempDir())
		if err := m.SetLimits(map[string]int{"ai": limit}); err != nil {
			t.Fatal(err)
		}
		got := 0
		for range limit {
			l, why, err := m.HoldSpare("ai", Holder{Holder: "試行"})
			if err != nil {
				t.Fatal(err)
			}
			if l == nil {
				if why == "" {
					t.Error("待つ理由が無い")
				}
				break
			}
			defer l.Release()
			got++
		}
		l, _, err := m.Hold("ai", Holder{Holder: "通常"})
		if err != nil || got != want || (l != nil) != (limit > 1) {
			t.Errorf("%d 本: 試行 %d 本、通常 %v %v", limit, got, l != nil, err)
		}
		if l != nil {
			l.Release()
		}
	}
}
