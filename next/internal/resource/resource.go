// Package resource は PC 全体で共有する枠と、ハーネスの利用制限。ワークスペースの間はファイルだけでつながる。
package resource

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// recheckAfter は、解除の時刻が分からない利用制限を、もう一度試すまでの間隔。
const recheckAfter = 15 * time.Minute

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// Machine は $FLYWHEEL_HOME。
type Machine struct {
	home string
	now  func() time.Time
}

func New(home string) *Machine { return &Machine{home: home, now: time.Now} }

// Home は $FLYWHEEL_HOME の場所。
func (m *Machine) Home() string { return m.home }

// Lease は取った枠。ファイルを子へ渡して Close すると、子が終わるまで枠が残る。渡さずに Close すれば枠は空く。
type Lease struct {
	f     *os.File
	path  string // 保有者の説明
	owner Holder
}

func (l *Lease) File() *os.File { return l.f }

// Close は自分の側だけを閉じる。渡した子が同じロックを持ち続けるので、放すことはしない。
func (l *Lease) Close() error { return l.f.Close() }

// Guard は、この枠を使って動く別のプロセスが持つロックを記す。枠を取った側が突然終わっても、
// そのロックが放されるまで枠は空かない。動いているプロセスには枠のロックを後から渡せないので、こうして結び付ける。
func (l *Lease) Guard(lock string) error {
	l.owner.Guard = lock
	return writeJSON(l.path, l.owner)
}

// Release は、結び付けたプロセスが動き続けていても枠を返す。
func (l *Lease) Release() error {
	var err error
	if l.owner.Guard != "" {
		err = l.Guard("")
	}
	return errors.Join(err, l.Close())
}

// Holder は枠の保有者の説明。枠が空いているかは、この記録の有無ではなく、枠と Guard のロックで決まる。
type Holder struct {
	Holder string    `json:"holder"`
	Since  time.Time `json:"since"`
	Guard  string    `json:"guard,omitempty"` // これもロックされている間は、枠を使っている
	Owner  string    `json:"owner,omitempty"` // 使うワークスペースを見分ける値。Holder の名前は、別のワークスペースと重なることがある
	Run    string    `json:"run,omitempty"`
	Role   string    `json:"role,omitempty"`
}

type SlotState struct {
	Name    string   `json:"name"`
	Limit   int      `json:"limit"`
	Holders []Holder `json:"holders"`
}

// limits は枠ごとの本数。machine.json に書いていない枠は既定の本数にする。
func (m *Machine) limits() (map[string]int, error) {
	out := map[string]int{"ai": 4, "chat": 2, "check": 2, "heavy": 1}
	b, err := os.ReadFile(filepath.Join(m.home, "machine.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	var c struct {
		Slots map[string]int `json:"slots"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("machine.json: %w", err)
	}
	maps.Copy(out, c.Slots)
	return out, nil
}

// Acquire は、説明だけを添えて枠を取る。
func (m *Machine) Acquire(slot, holder string) (*Lease, string, error) {
	return m.Hold(slot, Holder{Holder: holder})
}

// Hold は枠を 1 つ取る。埋まっていれば nil と待ちの理由を返す（待たない）。
func (m *Machine) Hold(slot string, by Holder) (*Lease, string, error) {
	return m.hold(slot, by, false)
}

// HoldSpare は、枠が 2 本以上あるとき、1 本を空けたまま取れる場合だけ取る。急がない処理が使う。
// 空きの確認と取得を同じロックの中で行うので、最後の 1 本を取ってしまうことはない。
func (m *Machine) HoldSpare(slot string, by Holder) (*Lease, string, error) {
	return m.hold(slot, by, true)
}

// Limit は枠の本数。
func (m *Machine) Limit(slot string) (int, error) {
	limits, err := m.limits()
	return limits[slot], err
}

func (m *Machine) hold(slot string, by Holder, spare bool) (*Lease, string, error) {
	limits, err := m.limits()
	if err != nil {
		return nil, "", err
	}
	total, ok := limits[slot]
	if !ok || !validName.MatchString(slot) {
		return nil, "", fmt.Errorf("枠 %q が machine.json にありません", slot)
	}
	guard, err := m.guard(slot)
	if err != nil {
		return nil, "", err
	}
	defer unlock(guard)
	held, err := m.scan(slot)
	if err != nil {
		return nil, "", err
	}
	// 本数を減らした直後は、範囲の外の枠を使っているものも数える。
	limit := total
	if spare && total > 1 {
		limit--
	}
	if len(held) < limit {
		for i := range total {
			if _, used := held[i]; used {
				continue
			}
			f, err := os.OpenFile(m.path(slot, i, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				return nil, "", err
			}
			if err := flock(f, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				_ = f.Close()
				if errors.Is(err, syscall.EWOULDBLOCK) {
					continue
				}
				return nil, "", err
			}
			l := &Lease{f: f, path: m.path(slot, i, ".json"), owner: by}
			l.owner.Since, l.owner.Guard = m.now().UTC(), ""
			if err := writeJSON(l.path, l.owner); err != nil {
				_ = f.Close()
				return nil, "", err
			}
			return l, "", nil
		}
	}
	// 理由は記録と画面に残るので、別のワークスペースの名前や仕事は書かない。
	if limit < total {
		return nil, fmt.Sprintf("PC 全体の枠 %s（%d 本）のうち 1 本を通常の仕事のために空けておくため、空くのを待っています", slot, total), nil
	}
	return nil, fmt.Sprintf("PC 全体の枠 %s（%d 本）がすべて使用中のため、空くのを待っています", slot, total), nil
}

// Slots は枠の使用状況。
func (m *Machine) Slots() ([]SlotState, error) {
	limits, err := m.limits()
	if err != nil {
		return nil, err
	}
	out := []SlotState{}
	for _, name := range slices.Sorted(maps.Keys(limits)) {
		if !validName.MatchString(name) {
			return nil, fmt.Errorf("machine.json の枠の名前 %q は使えません", name)
		}
		guard, err := m.guard(name)
		if err != nil {
			return nil, err
		}
		held, err := m.scan(name)
		unlock(guard)
		if err != nil {
			return nil, err
		}
		s := SlotState{Name: name, Limit: limits[name], Holders: []Holder{}}
		for _, i := range slices.Sorted(maps.Keys(held)) {
			s.Holders = append(s.Holders, held[i])
		}
		out = append(out, s)
	}
	return out, nil
}

func (m *Machine) path(slot string, i int, ext string) string {
	return filepath.Join(m.home, "slots", slot, strconv.Itoa(i)+ext)
}

// guard は、使用状況を見るための一瞬のロックを、枠を取ろうとする別の者が「使用中」と取り違えないための順番待ち。
func (m *Machine) guard(slot string) (*os.File, error) {
	dir := filepath.Join(m.home, "slots", slot)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "guard"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flock(f, syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// scan は持たれている枠。guard を持って呼ぶ。
func (m *Machine) scan(slot string) (map[int]Holder, error) {
	paths, err := filepath.Glob(filepath.Join(m.home, "slots", slot, "*.lock"))
	if err != nil {
		return nil, err
	}
	held := map[int]Holder{}
	for _, p := range paths {
		i, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(p), ".lock"))
		if err != nil {
			continue
		}
		used, err := locked(p)
		if err != nil {
			return nil, err
		}
		var h Holder
		if b, err := os.ReadFile(m.path(slot, i, ".json")); err == nil {
			_ = json.Unmarshal(b, &h) // 説明が読めなくても、使用中であることは変わらない
		}
		if !used && h.Guard != "" {
			if used, err = locked(h.Guard); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		if h.Guard = ""; used {
			held[i] = h
		}
	}
	return held, nil
}

func locked(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	err = flock(f, syscall.LOCK_SH|syscall.LOCK_NB)
	unlock(f)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

// ---- 利用制限 ----

// Limit はハーネスの利用制限。解除の時刻が取れなかったときは Estimated で、Until は次に試す時刻。
type Limit struct {
	Harness   string    `json:"harness"`
	Reason    string    `json:"reason"`
	Since     time.Time `json:"since"`
	Until     time.Time `json:"until"`
	Estimated bool      `json:"until_estimated,omitempty"`
}

func (m *Machine) limitPath(harness string) (string, error) {
	if !validName.MatchString(harness) {
		return "", fmt.Errorf("ハーネスの名前 %q は使えません", harness)
	}
	return filepath.Join(m.home, "limits", harness+".json"), nil
}

// Block は利用制限を PC 全体へ知らせる。until が分からなければ nil。
func (m *Machine) Block(harness, reason string, until *time.Time) error {
	p, err := m.limitPath(harness)
	if err != nil {
		return err
	}
	now := m.now().UTC()
	l := Limit{Harness: harness, Reason: reason, Since: now}
	if until != nil {
		l.Until = until.UTC()
	} else {
		// 分かっている解除の時刻を、分からない知らせで上書きしない。
		if cur, err := m.Blocked(harness); err != nil || (cur != nil && !cur.Estimated) {
			return err
		}
		l.Until, l.Estimated = now.Add(recheckAfter), true
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return writeJSON(p, l)
}

// Blocked は今の利用制限。無い・過ぎていれば nil。
func (m *Machine) Blocked(harness string) (*Limit, error) {
	p, err := m.limitPath(harness)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l Limit
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if !m.now().Before(l.Until) {
		return nil, nil
	}
	return &l, nil
}

func (m *Machine) Unblock(harness string) error {
	p, err := m.limitPath(harness)
	if err != nil {
		return err
	}
	if err := os.Remove(p); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// unlock は、閉じる前にロックを放す。閉じるだけだと、ちょうど起動中の子が exec するまで同じファイルを持ち、ロックが残って見える。
func unlock(f *os.File) {
	_ = flock(f, syscall.LOCK_UN)
	_ = f.Close()
}

func flock(f *os.File, how int) error {
	for {
		if err := syscall.Flock(int(f.Fd()), how); err != syscall.EINTR {
			return err
		}
	}
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// SetLimits は枠の本数を変える。PC 全体で共有する設定で、使用中の枠は取り上げない。
func (m *Machine) SetLimits(slots map[string]int) error {
	limits, err := m.limits()
	if err != nil {
		return err
	}
	for name, n := range slots {
		if _, ok := limits[name]; !ok {
			return fmt.Errorf("枠 %q はありません", name)
		}
		if n < 1 || n > 32 {
			return fmt.Errorf("枠の本数は 1〜32 で指定してください")
		}
		limits[name] = n
	}
	if err := os.MkdirAll(m.home, 0o700); err != nil {
		return err
	}
	return writeJSON(filepath.Join(m.home, "machine.json"), map[string]any{"slots": limits})
}
