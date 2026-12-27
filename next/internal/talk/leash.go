package talk

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/masanami/flywheel/next/internal/attempt"
)

// 番人は突然終わることがある。そのとき残ったハーネスは、誰も応答を受け取らず、実行枠も持たないかもしれない。
// 止め役はハーネスごとの小さなプロセスで、番人が居なくなったらハーネスを止める。それまでは入力の口も開けておき、
// 入力が閉じたことでハーネスが先へ進まないようにする。

type leash struct {
	cmd *exec.Cmd
	end *os.File // 番人だけが持つ口。何も書かれずに閉じたら、番人が突然終わっている
}

// tie は l のハーネスに止め役を付ける。in はハーネスの入力の口。
func tie(l attempt.Leftover, in *os.File) (*leash, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	who, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	cmd := exec.Command(exe, "__leash", string(who))
	cmd.Stdin, cmd.Stderr, cmd.ExtraFiles = r, os.Stderr, []*os.File{in}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // 番人のグループごと止められても残る
	if err := cmd.Start(); err != nil {
		_ = w.Close()
		return nil, err
	}
	return &leash{cmd: cmd, end: w}, nil
}

// untie は止め役を、ハーネスに触れずに終わらせる。
func (l *leash) untie() {
	_, _ = l.end.Write([]byte{1})
	_ = l.end.Close()
	_ = l.cmd.Wait()
}

// Leash は止め役の本体。who は止める相手。
func Leash(who string) int {
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM) // 番人より先に終わらない
	var l attempt.Leftover
	err := json.Unmarshal([]byte(who), &l)
	if err == nil {
		if n, _ := os.Stdin.Read(make([]byte, 1)); n == 1 {
			return 0
		}
		err = l.Kill()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
