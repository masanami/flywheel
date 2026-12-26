package attempt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	specFile    = "spec.json"
	startedFile = "started.json"
	resultFile  = "result.json"
	cancelFile  = "cancel"
	lockFile    = "lock"       // 見張りと子の全員が持つ。空いていれば全部終わっている
	watchFile   = "watch.lock" // 見張りだけが持つ。空いていれば見張りは居ない
	fdsEnv      = "FLYWHEEL_ATTEMPT_FDS"
)

// ErrAlive は、まだ動いている（かもしれない）試行を確定しようとした。
var ErrAlive = errors.New("attempt may still be alive")

// started は見張りが動き始めた記録。Child は今のコマンド（グループの番号と同じ）。
type started struct {
	AttemptID  string    `json:"attempt_id"`
	PID        int       `json:"pid"`
	StartedAt  time.Time `json:"started_at"`
	Boot       time.Time `json:"boot"` // PC の起動時刻。再起動の後に古いプロセス番号を信じない
	Child      int       `json:"child,omitempty"`
	ChildStart time.Time `json:"child_start,omitzero"`
}

// Start は試行を独立したセッションで動かし始め、待たずに戻る。すでに始まった・終わった試行なら何もしない。
func Start(exe, dir string, spec Spec, inherit []*os.File) error {
	if exists(dir, resultFile) || exists(dir, startedFile) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(dir, specFile), spec); err != nil {
		return err
	}
	log, err := os.OpenFile(filepath.Join(dir, "watch.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	cmd := exec.Command(exe, "__attempt", dir)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = log, log
	cmd.ExtraFiles = inherit
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + pathOf(spec.Env), fmt.Sprintf("%s=%d", fdsEnv, len(inherit))}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // 管理側が居る間に終わった見張りを回収する
	return nil
}

func pathOf(env []string) string {
	path := "/usr/bin:/bin:/usr/sbin:/sbin"
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	return path
}

// Inspect は、管理側の記憶に頼らずディレクトリとロックだけから今の状態を読む。
func Inspect(dir string) (Status, *Result, error) {
	if r, err := readResult(dir); r != nil || err != nil {
		return StatusFinished, r, err
	}
	st, err := readStarted(dir)
	if err != nil || st == nil {
		return StatusStarting, nil, err
	}
	held, err := locked(filepath.Join(dir, lockFile))
	if err != nil {
		return "", nil, err
	}
	if held {
		watching, err := locked(filepath.Join(dir, watchFile))
		if err != nil {
			return "", nil, err
		}
		if watching {
			return StatusRunning, nil, nil
		}
	}
	// 見張りは結果を書いてからロックを放す。読む間に終わったものを dead と取り違えない。
	if r, err := readResult(dir); r != nil || err != nil {
		return StatusFinished, r, err
	}
	if held {
		return StatusOrphan, nil, nil
	}
	// ロックを引き継がなかった子孫だけが残っていることがある。
	t, err := st.tracker()
	if err != nil {
		return "", nil, err
	}
	if t != nil {
		left, err := t.refresh()
		if err != nil {
			return "", nil, err
		}
		if len(left) > 0 {
			return StatusOrphan, nil, nil
		}
	}
	return StatusDead, nil, nil
}

// tracker は記録したコマンドの残りを追う。同じ番号が別のプロセスに使われていれば nil。
func (s *started) tracker() (*tracker, error) {
	if s.Child == 0 {
		return nil, nil
	}
	ps, err := processes()
	if err != nil {
		return nil, err
	}
	if !sameStart(ps[1].start, s.Boot) {
		return nil, nil
	}
	if p, ok := ps[s.Child]; ok && !sameStart(p.start, s.ChildStart) {
		return nil, nil
	}
	return &tracker{pgid: s.Child, seen: map[int]time.Time{s.Child: s.ChildStart}}, nil
}

// Cancel は取消を頼む。見張りが居れば見張りが止め、居なければ残った子をここで止める。
func Cancel(dir string) error { return stop(dir, "") }

// Own は、dir が自分のコマンドを持つ試行か。会話へ渡した発言は、コマンドを持たない。
func Own(dir string) bool { return exists(dir, specFile) }

// Expire は、見張りの居なくなった試行（orphan）が制限時間を過ぎていれば止める。過ぎていなければ何もしない。
// 見張りが居る間の制限時間は、見張りが守る。
func Expire(dir string, now time.Time) error {
	spec, err := readJSON[Spec](filepath.Join(dir, specFile))
	if err != nil || spec == nil || spec.TimeoutS <= 0 {
		return err
	}
	st, err := readStarted(dir)
	if err != nil || st == nil || now.Before(st.StartedAt.Add(time.Duration(spec.TimeoutS)*time.Second)) {
		return err
	}
	return stop(dir, "timeout")
}

// stop は取消の印を置いて、見張りの居ない子を止める。why は取消以外の理由（timeout）。
func stop(dir, why string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if why == "" || !exists(dir, cancelFile) { // 先に取り消されていれば、制限時間ではなく取消のまま
		if err := os.WriteFile(filepath.Join(dir, cancelFile), []byte(why), 0o600); err != nil {
			return err
		}
	}
	status, _, err := Inspect(dir)
	if err != nil || status != StatusOrphan {
		return err
	}
	st, err := readStarted(dir)
	if err != nil {
		return err
	}
	t, err := st.tracker()
	if t != nil {
		t.stop(killGrace)
	}
	return err
}

// Settle は、結果を残さずに終わった試行を確定する。まだ動いているかもしれなければ ErrAlive。
// 遅れて動き始めた見張りは、ここで書いた result.json を見て何もせず終わる。
func Settle(dir string) (*Result, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := tryLock(filepath.Join(dir, lockFile))
	if err != nil {
		return nil, err
	}
	if lock == nil {
		return nil, ErrAlive
	}
	defer unlock(lock)
	r, err := readResult(dir)
	if err != nil || r != nil {
		return r, err
	}
	now := time.Now().UTC()
	r = &Result{Status: "not_started", ExitCode: -1, Commands: []CommandResult{}, Error: "プロセスが起動しませんでした", StartedAt: now, EndedAt: now}
	st, err := readStarted(dir)
	if err != nil {
		return nil, err
	}
	if st != nil {
		// ロックを引き継がなかった子孫が残っていれば、まだ確定しない。
		t, err := st.tracker()
		if err != nil {
			return nil, err
		}
		if t != nil {
			if left, err := t.refresh(); err != nil || len(left) > 0 {
				return nil, errors.Join(ErrAlive, err)
			}
		}
		r.Status, r.StartedAt = "lost", st.StartedAt
		r.Error = "プロセスが結果を残さずに終わりました"
	}
	if why, err := os.ReadFile(filepath.Join(dir, cancelFile)); err == nil {
		r.Status, r.Error = "cancelled", ""
		if string(why) == "timeout" {
			r.Status = "timeout"
		}
	}
	return r, writeJSON(filepath.Join(dir, resultFile), r)
}

// ---- ロックとファイル ----

// tryLock は取れなければ nil, nil。
func tryLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flock(f, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	return f, nil
}

// locked は誰かが持っているか。共有で試すので、照合どうしはぶつからない。
func locked(path string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer unlock(f)
	err = flock(f, syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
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

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func readResult(dir string) (*Result, error) { return readJSON[Result](filepath.Join(dir, resultFile)) }

func readStarted(dir string) (*started, error) {
	return readJSON[started](filepath.Join(dir, startedFile))
}

// readJSON はファイルが無ければ nil, nil。
func readJSON[T any](path string) (*T, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := new(T)
	if err := json.Unmarshal(b, v); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return v, nil
}

// writeJSON は途中の内容を見せないよう、一時ファイルから rename する。
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
