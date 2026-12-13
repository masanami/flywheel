package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// 枠（slot。#1968）: 同じ名前の枠のステップを、機械の全体（ワークスペースをまたぐ）で、宣言された本数までしか同時に動かさない。
// 枠が埋まっていれば、空くまで先着順に待ってからステップを始める。待ちはステップの timeout に数えない（時計は始めてから回る）。
//
// どのステップがどの枠か・枠は同時に何本かは、プロダクトが決める:
//   - フローの定義のステップの slot: <名前>
//   - ステップを動かす作業ツリーの .claude-harness/slots.json
//       {"slots": {"<名前>": <同時の本数>}, "commands": {"<run の名前>": "<枠の名前>"}}
//     commands は、slot を書いていない command のステップに、run（スクリプトの名前）で枠を割り当てる
//     （システムのフローを複製せずに、品質検査などへ枠を掛けるため）。
// 宣言が無い・枠の本数が無い（0 以下）ステップは、制限しない（今までどおり）。
//
// 数え方は、枠ごとのディレクトリ（<根>/<名前>/）の state.json に持ち主と待ちの列を置き、同じディレクトリの lock への flock で
// 読み書きを直列にする。持ち主・待ちのプロセス（runner）が居なくなっていれば、次に読んだ者が取り除く（落ちた・取り消された・
// 再起動した後に、枠が埋まったままにならない）。ストアは使わない。

// SlotsDirEnv は枠の置き場の根を絶対パスで指す環境変数の名前。無ければ $HOME/.flywheel/slots。
// 試験は一時のディレクトリを指し、利用者の home と動いている実行に触れない。
const SlotsDirEnv = "FLYWHEEL_SLOTS_DIR"

// slotsDeclaration は、作業ツリーからの、枠の宣言の相対パス。
var slotsDeclaration = filepath.Join(".claude-harness", "slots.json")

// slotPollDefault は、枠の空きを見に行く間隔。待ちは分の単位なので、短くしない（生存確認に ps を呼ぶ）。
const slotPollDefault = 2 * time.Second

var reSlotName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// slotDecl は .claude-harness/slots.json。
type slotDecl struct {
	Slots    map[string]int    `json:"slots"`
	Commands map[string]string `json:"commands"`
}

// slotEntry は枠の持ち主か、待ちの列の 1 件。
type slotEntry struct {
	Token     string `json:"token"`
	PID       int    `json:"pid"`
	PIDStart  string `json:"pid_start,omitempty"`
	Run       string `json:"run,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	Step      string `json:"step,omitempty"`
	Since     string `json:"since"`
}

// slotState は枠の state.json。
type slotState struct {
	Holders []slotEntry `json:"holders"`
	Queue   []slotEntry `json:"queue"`
}

func slotsRoot() (string, error) {
	if dir := os.Getenv(SlotsDirEnv); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("%s must be an absolute path: %s", SlotsDirEnv, dir)
		}
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".flywheel", "slots"), nil
}

// slotFor は、ステップの枠の名前と同時の本数を返す。枠が無い・本数の宣言が無いときは ("", 0)。
// 宣言が読めない（JSON でない・名前が不正）ときは、制限せずに進め、知らせだけを出す（品質の関門ではないので、止めない）。
func (e *Engine) slotFor(u *runstate.Unit, step *workflow.Step) (string, int) {
	if step.Kind != "command" && step.Kind != "llm" {
		return "", 0
	}
	path := filepath.Join(e.dirFor(u), slotsDeclaration)
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			e.warnf("slots: cannot read %s: %v (running step %s without a slot)", path, err, step.ID)
		}
		return "", 0
	}
	var decl slotDecl
	if err := json.Unmarshal(data, &decl); err != nil {
		e.warnf("slots: %s is not valid: %v (running step %s without a slot)", path, err, step.ID)
		return "", 0
	}
	name := step.Slot
	if name == "" && step.Kind == "command" {
		name = decl.Commands[step.Run]
	}
	if name == "" {
		return "", 0
	}
	if !reSlotName.MatchString(name) {
		e.warnf("slots: %s names a slot %q that is not a valid name (running step %s without a slot)", path, name, step.ID)
		return "", 0
	}
	limit := decl.Slots[name]
	if limit <= 0 {
		return "", 0
	}
	return name, limit
}

func (e *Engine) warnf(format string, args ...any) {
	w := e.Warn
	if w == nil {
		w = os.Stderr
	}
	_, _ = fmt.Fprintf(w, format+"\n", args...)
}

func (e *Engine) slotPoll() time.Duration {
	if e.SlotPollInterval > 0 {
		return e.SlotPollInterval
	}
	return slotPollDefault
}

// acquireSlot は、ステップに枠があれば、空くまで待って取る。返す関数で枠を返す（枠が無いステップでは何もしない関数）。
// 待つことになったら slot_waiting を、明けたら slot_acquired を記録する。待ちの間に cancel の要求が来たら、列から抜けて
// cancelled=true を返す。
func (e *Engine) acquireSlot(ctx context.Context, u *runstate.Unit, step *workflow.Step) (release func(), cancelled bool, err error) {
	noop := func() {}
	name, limit := e.slotFor(u, step)
	if name == "" {
		return noop, false, nil
	}
	root, err := slotsRoot()
	if err != nil {
		e.warnf("slots: %v (running step %s without a slot)", err, step.ID)
		return noop, false, nil
	}
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.warnf("slots: cannot create %s: %v (running step %s without a slot)", dir, err, step.ID)
		return noop, false, nil
	}
	me := slotEntry{
		Token:     fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano()),
		PID:       os.Getpid(),
		PIDStart:  runstate.SelfStart(),
		Run:       filepath.Base(e.Run.Dir),
		Workspace: e.Workspace,
		Step:      step.ID,
		Since:     time.Now().UTC().Format(time.RFC3339),
	}
	ev := &runstate.SlotEvent{Unit: u.Key, Step: step.ID, Slot: name, Limit: limit}
	waited := false
	tick := time.NewTicker(e.slotPoll())
	defer tick.Stop()
	for {
		got, err := slotTry(dir, me, limit)
		if err != nil {
			// 枠の記録を読み書きできないときは、実行を止めずに枠なしで進める（待ちの列に残した分は、次に読む者が生存確認で外す）。
			e.warnf("slots: %v (running step %s without a slot)", err, step.ID)
			slotLeave(dir, me.Token)
			if waited {
				if _, aerr := e.Run.Append(runstate.Event{Type: runstate.EvSlotAcquired, SlotAcquired: ev}); aerr != nil {
					return noop, false, aerr
				}
			}
			return noop, false, nil
		}
		if got {
			if waited {
				if _, aerr := e.Run.Append(runstate.Event{Type: runstate.EvSlotAcquired, SlotAcquired: ev}); aerr != nil {
					slotLeave(dir, me.Token)
					return noop, false, aerr
				}
			}
			return func() { slotLeave(dir, me.Token) }, false, nil
		}
		if !waited {
			waited = true
			if _, aerr := e.Run.Append(runstate.Event{Type: runstate.EvSlotWaiting, SlotWaiting: ev}); aerr != nil {
				slotLeave(dir, me.Token)
				return noop, false, aerr
			}
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
		if e.cancelRequested(ctx) {
			slotLeave(dir, me.Token)
			return noop, true, nil
		}
	}
}

// slotTry は、枠の記録をロックして、居なくなった持ち主と待ちを取り除き、自分が列の先頭で枠に空きがあれば持ち主になる。
// まだ列に居なければ列の末尾に並ぶ。持ち主になれたら true。
func slotTry(dir string, me slotEntry, limit int) (bool, error) {
	got := false
	err := withSlotLock(dir, func(st *slotState) bool {
		changed := false
		st.Holders, changed = pruneSlot(st.Holders, changed)
		st.Queue, changed = pruneSlot(st.Queue, changed)
		for _, h := range st.Holders {
			if h.Token == me.Token {
				got = true
				return changed
			}
		}
		at := -1
		for i, q := range st.Queue {
			if q.Token == me.Token {
				at = i
				break
			}
		}
		if at < 0 {
			st.Queue = append(st.Queue, me)
			at = len(st.Queue) - 1
			changed = true
		}
		if at == 0 && len(st.Holders) < limit {
			st.Queue = st.Queue[1:]
			st.Holders = append(st.Holders, me)
			got = true
			changed = true
		}
		return changed
	})
	return got, err
}

// slotLeave は、持ち主・待ちの列から自分を外す（失敗は無視する。残った分は、次に読む者が生存確認で外す）。
func slotLeave(dir, token string) {
	_ = withSlotLock(dir, func(st *slotState) bool {
		changed := false
		keep := func(in []slotEntry) []slotEntry {
			out := in[:0]
			for _, x := range in {
				if x.Token == token {
					changed = true
					continue
				}
				out = append(out, x)
			}
			return out
		}
		st.Holders = keep(st.Holders)
		st.Queue = keep(st.Queue)
		return changed
	})
}

// pruneSlot は、プロセスが居なくなった（か、同じ PID が別のプロセスへ再利用された）ものを除く。
func pruneSlot(in []slotEntry, changed bool) ([]slotEntry, bool) {
	out := make([]slotEntry, 0, len(in))
	for _, x := range in {
		if !slotEntryAlive(x) {
			changed = true
			continue
		}
		out = append(out, x)
	}
	return out, changed
}

func slotEntryAlive(x slotEntry) bool {
	if x.PID == os.Getpid() {
		return true
	}
	if !runstate.Alive(x.PID) {
		return false
	}
	if x.PIDStart == "" {
		return true
	}
	now := runstate.ProcStart(x.PID)
	return now == "" || now == x.PIDStart
}

// withSlotLock は、枠のディレクトリの lock を flock で取り、state.json を読んで fn に渡す。fn が true を返したら書き戻す
// （一時ファイル＋rename）。flock はプロセスが終われば OS が外すので、落ちた者のロックは残らない。
func withSlotLock(dir string, fn func(*slotState) bool) error {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()
	path := filepath.Join(dir, "state.json")
	st := &slotState{}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	default:
		// 壊れた記録は、空から始める（持ち主が分からないので、待たせ続けない）。
		if json.Unmarshal(data, st) != nil {
			st = &slotState{}
		}
	}
	if !fn(st) {
		return nil
	}
	if st.Holders == nil {
		st.Holders = []slotEntry{}
	}
	if st.Queue == nil {
		st.Queue = []slotEntry{}
	}
	out, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
