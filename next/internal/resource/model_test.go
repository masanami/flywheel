package resource

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/masanami/flywheel/next/internal/modelcheck"
)

// 枠の取得・受け渡し・解放・異常終了・本数の変更を、どの順に行っても守る性質を確かめる。範囲は docs/features/model-check.md。

const users = 3

// slotUser は、枠を使う 1 者について実際に起きていること。
type slotUser struct {
	Mgr   bool // 取った側が枠のロックを開いている
	Child bool // 渡した子が、同じロックを持って動いている
	Proc  bool // Guard で結び付けたプロセスが動いている
	Bound bool // そのプロセスに結び付けたままで、まだ返していない
}

func (u slotUser) uses() bool { return u.Mgr || u.Child || u.Proc && u.Bound }

type slots struct {
	Limit int
	Users [users]slotUser
}

func (s slots) using() (n int) {
	for _, u := range s.Users {
		if u.uses() {
			n++
		}
	}
	return n
}

// slotModel の free は、枠が空いているとみなす規則。誤った規則に差し替えて、気づくか確かめる。
func slotModel(limits int, free func(slots) bool) modelcheck.Model[slots] {
	return modelcheck.Model[slots]{Init: slots{Limit: limits}, Max: 10_000,
		Next: func(s slots) (out []modelcheck.Step[slots]) {
			for l := 1; l <= limits; l++ {
				if l != s.Limit {
					next := s
					next.Limit = l
					out = append(out, modelcheck.Step[slots]{Op: fmt.Sprintf("limit=%d", l), Next: next})
				}
			}
			for i, u := range s.Users {
				add := func(op, reply string, u slotUser) {
					next := s
					next.Users[i] = u
					out = append(out, modelcheck.Step[slots]{Op: fmt.Sprintf("%s:%d", op, i), Reply: reply, Next: next})
				}
				if u == (slotUser{}) {
					if free(s) {
						add("acquire", "got", slotUser{Mgr: true})
					} else {
						add("acquire", "full", u)
					}
				}
				if u.Mgr && !u.Child && !u.Bound {
					add("pass", "", slotUser{Mgr: true, Child: true})
					add("bind", "", slotUser{Mgr: true, Proc: true, Bound: true})
				}
				if u.Mgr { // 渡した後に閉じることと、取った側の異常終了は、枠からは同じに見える
					v := u
					v.Mgr = false
					if !v.uses() {
						v = slotUser{}
					}
					add("close", "", v)
				}
				if u.Mgr && u.Bound {
					add("release", "", slotUser{})
				}
				if u.Child || u.Proc {
					v := u
					v.Child, v.Proc = false, false
					if !v.uses() {
						v = slotUser{}
					}
					add("exit", "", v)
				}
			}
			return out
		},
		Check: func(from slots, by modelcheck.Step[slots]) string {
			took := by.Next.using() > from.using()
			switch {
			case took && from.using() >= from.Limit:
				return "上限を超えて枠を渡さない"
			case strings.HasPrefix(by.Op, "acquire") && !took && from.using() < from.Limit:
				return "空いた枠は使える"
			}
			return ""
		}}
}

func rightSlots(limits int) modelcheck.Model[slots] {
	return slotModel(limits, func(s slots) bool { return s.using() < s.Limit })
}

// slotSystem は、専用の空の場所にある本物の枠。子は、同じロックを引き継いだ別の記述子で表す。
type slotSystem struct {
	home  string
	lease [users]*Lease
	child [users]int      // 引き継いだ記述子 + 1
	proc  [users]*os.File // 結び付けたプロセスのロック
	freed []*os.File      // 枠を返した後も動いているプロセスのロック
}

func startSlots(limit int) func(*testing.T) modelcheck.System[slots] {
	return func(t *testing.T) modelcheck.System[slots] {
		x := &slotSystem{home: t.TempDir()}
		must(t, New(x.home).SetLimits(map[string]int{"check": limit}))
		t.Cleanup(func() {
			for i := range users {
				_, _ = x.close(i), x.exit(i)
			}
			for _, f := range x.freed {
				_ = f.Close()
			}
		})
		return x
	}
}

func (x *slotSystem) close(i int) error {
	if x.lease[i] == nil {
		return nil
	}
	defer func() { x.lease[i] = nil }()
	return x.lease[i].Close()
}

func (x *slotSystem) exit(i int) (err error) {
	if x.child[i] > 0 {
		err = syscall.Close(x.child[i] - 1)
	}
	if x.proc[i] != nil {
		err = errors.Join(err, x.proc[i].Close())
	}
	x.child[i], x.proc[i] = 0, nil
	return err
}

func (x *slotSystem) Do(op string) (string, error) {
	m := New(x.home) // 別のワークスペースからの操作として、毎回ファイルだけから読む
	if n, ok := strings.CutPrefix(op, "limit="); ok {
		l, err := strconv.Atoi(n)
		return "", cmp.Or(err, m.SetLimits(map[string]int{"check": l}))
	}
	name, n, _ := strings.Cut(op, ":")
	i, err := strconv.Atoi(n)
	if err != nil {
		return "", err
	}
	switch name {
	case "acquire":
		l, why, err := m.Acquire("check", n)
		if err != nil || (l == nil) == (why == "") {
			return "", fmt.Errorf("枠 %v 理由 %q: %w", l, why, err)
		}
		if x.lease[i] = l; l == nil {
			return "full", nil
		}
		return "got", nil
	case "pass":
		syscall.ForkLock.RLock() // ほかの試験が起動する子に、引き継いだ記述子を渡さない
		fd, err := syscall.Dup(int(x.lease[i].File().Fd()))
		if err == nil {
			syscall.CloseOnExec(fd)
		}
		syscall.ForkLock.RUnlock()
		x.child[i] = fd + 1
		return "", err
	case "bind":
		if x.proc[i], err = os.CreateTemp(x.home, "proc-"); err != nil {
			return "", err
		}
		return "", errors.Join(flock(x.proc[i], syscall.LOCK_EX|syscall.LOCK_NB), x.lease[i].Guard(x.proc[i].Name()))
	case "close":
		return "", x.close(i)
	case "release": // 返した後も、プロセスは動き続ける
		err := x.lease[i].Release()
		x.freed = append(x.freed, x.proc[i])
		x.lease[i], x.proc[i] = nil, nil
		return "", err
	case "exit":
		return "", x.exit(i)
	}
	return "", fmt.Errorf("知らない操作 %q", op)
}

// See は、製品が示す保有者を読む。使っている者が合えばモデルの内訳を保ち、合わなければ違いが見える値にする。
func (x *slotSystem) See(want slots) (slots, error) {
	all, err := New(x.home).Slots()
	if err != nil {
		return want, err
	}
	s := all[slices.IndexFunc(all, func(s SlotState) bool { return s.Name == "check" })]
	want.Limit = s.Limit
	for i := range want.Users {
		held := slices.ContainsFunc(s.Holders, func(h Holder) bool { return h.Holder == strconv.Itoa(i) })
		if u := &want.Users[i]; held != u.uses() {
			*u = slotUser{Mgr: held}
		}
	}
	return want, nil
}

func TestSlotModel(t *testing.T) {
	limits := 2
	run := modelcheck.Run[slots]{Model: rightSlots(limits), Start: startSlots(limits), Key: modelcheck.Each[slots], Longest: 200, Goals: map[string]func(slots) bool{
		"上限まで使う": func(s slots) bool { return s.Limit == 2 && s.using() == 2 },
		"本数を減らした直後は、上限を超えたまま待つ":       func(s slots) bool { return s.using() > s.Limit },
		"取った側が消えても、子が枠を使い続ける":         func(s slots) bool { return s.Users[0] == slotUser{Child: true} },
		"取った側が消えても、結び付けたプロセスが枠を使い続ける": func(s slots) bool { return s.Users[0] == slotUser{Proc: true, Bound: true} },
	}}
	run.Test(t)
}

func TestSlotModelCatchesWrongRules(t *testing.T) {
	const limits = 2
	count := func(uses func(slotUser) bool, spare int) modelcheck.Model[slots] {
		return slotModel(limits, func(s slots) bool {
			n := 0
			for _, u := range s.Users {
				if uses(u) {
					n++
				}
			}
			return n < s.Limit+spare
		})
	}
	over := "上限を超えて枠を渡さない"
	run := modelcheck.Run[slots]{Model: rightSlots(limits), Start: startSlots(limits)}
	run.Catches(t, map[string]modelcheck.Wrong[slots]{
		"上限を 1 つ多く数える":     {Model: count(slotUser.uses, 1), Breaks: over},
		"取った側が閉じたら空いたとみなす": {Model: count(func(u slotUser) bool { return u.Mgr }, 0), Breaks: over},
		"結び付けたプロセスを数えない":   {Model: count(func(u slotUser) bool { return u.Mgr || u.Child }, 0), Breaks: over},
		"減らした本数を次の取得に使わない": {Model: slotModel(limits, func(s slots) bool { return s.using() < limits }), Breaks: over},
		"空いた枠を渡さない":        {Model: count(slotUser.uses, -1), Breaks: "空いた枠は使える"},
	})
}

// 実装そのものに誤りを入れて、照合が気づくか確かめる。
func TestSlotModelCatchesWrongImplementation(t *testing.T) {
	modelcheck.CatchMutants(t, map[string]modelcheck.Mutant{
		"範囲の外の枠を数えない": {File: "resource.go", From: "if len(held) < limit {", To: "if true {",
			Test: "TestSlotModel", Breaks: "上限を超えて枠を渡さない"},
		"結び付けたプロセスを見ない": {File: "resource.go", From: "if !used && h.Guard != \"\" {", To: "if false {",
			Test: "TestSlotModel", Breaks: ""},
		"返した枠を空けない": {File: "resource.go", From: "err = l.Guard(\"\")", To: "err = nil",
			Test: "TestSlotModel", Breaks: ""},
	})
}
