package invoker

// docker のコマンドの起動を、引数を記録する偽の docker で確かめる。

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	"github.com/masanami/flywheel/internal/core"
)

// writeFakeExecutable は偽のコマンドのスクリプトを書く。並列のテストが別の goroutine で子プロセスを起動していると、
// 書き込み中のファイルを子プロセスが（exec の前に）開いたまま持ち、実行が "text file busy" で失敗することがある（Linux）。
// 書いて閉じる間だけ fork を止めて避ける。
func writeFakeExecutable(path string, data []byte) error {
	syscall.ForkLock.Lock()
	defer syscall.ForkLock.Unlock()
	return os.WriteFile(path, data, 0o755)
}

// fakeDocker は呼ばれた引数を 1 行ずつ残してから script を実行する docker を持つ Launcher を返す。
func fakeDocker(t *testing.T, script string) (*Launcher, func() []string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	exe := filepath.Join(dir, "docker")
	body := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n" + script + "\n"
	if err := writeFakeExecutable(exe, []byte(body)); err != nil {
		t.Fatal(err)
	}
	calls := func() []string {
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	return NewLauncherWithLookPath(func(string) (string, error) { return exe, nil }), calls
}

func TestDocker_CommandsOfAJudgeContainer(t *testing.T) {
	t.Parallel()
	l, calls := fakeDocker(t, `case "$1" in image) exit 1;; esac`)
	ctx := context.Background()
	for _, err := range []error{
		l.EnsureImage(ctx, "img:t@sha256:a", "linux/amd64"),
		l.CreateContainer(ctx, core.BenchmarkContainerSpec{Name: "n", Image: "img:t@sha256:a", Platform: "linux/amd64",
			Network: "none", CPUs: 2, MemoryMB: 8192, Command: []string{"bash", "/tests/test.sh"}}),
		l.CopyToContainer(ctx, "n", "/tmp/x/tests", "/"),
		l.CopyFromContainer(ctx, "n", "/logs/verifier/reward.json", "/tmp/x/reward.json"),
		l.RemoveContainer(ctx, "n"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"image inspect --format {{.Id}} img:t@sha256:a",
		"pull --quiet --platform linux/amd64 img:t@sha256:a",
		"create --name n --platform linux/amd64 --network none --cpus 2 --memory 8192m --entrypoint bash img:t@sha256:a /tests/test.sh",
		"cp /tmp/x/tests n:/",
		"cp n:/logs/verifier/reward.json /tmp/x/reward.json",
		"rm --force --volumes n",
	}
	if got := calls(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestDocker_AnImageAlreadyHereIsNotPulled(t *testing.T) {
	t.Parallel()
	l, calls := fakeDocker(t, "")
	if err := l.EnsureImage(context.Background(), "img", "linux/amd64"); err != nil {
		t.Fatal(err)
	}
	if got := calls(); len(got) != 1 {
		t.Errorf("calls = %v, want only the inspect", got)
	}
}

func TestDocker_StartReturnsBothOutputsEvenWhenTheCommandFails(t *testing.T) {
	t.Parallel()
	l, calls := fakeDocker(t, "echo out; echo err >&2; exit 3")
	out, err := l.StartContainer(context.Background(), "n")
	if err == nil || !strings.Contains(string(out), "out") || !strings.Contains(string(out), "err") {
		t.Errorf("out = %q, err = %v", out, err)
	}
	if got := calls(); got[0] != "start --attach n" {
		t.Errorf("calls = %v", got)
	}
}

// コンテナを起動できない理由はコンテナの出力にだけ出るので、error の文にその末尾を入れる。
func TestDocker_StartErrorSaysTheEndOfTheOutput(t *testing.T) {
	t.Parallel()
	l, _ := fakeDocker(t, `i=0; while [ $i -lt 100 ]; do echo "起動の前の長い出力"; i=$((i+1)); done
echo 'exec /usr/bin/true: exec format error' >&2; exit 1`)
	_, err := l.StartContainer(context.Background(), "n")
	if err == nil || !strings.Contains(err.Error(), "exec format error") {
		t.Fatalf("err = %v", err)
	}
	if len(err.Error()) > 600 || !utf8.ValidString(err.Error()) {
		t.Errorf("the message is %d bytes, valid UTF-8 = %v", len(err.Error()), utf8.ValidString(err.Error()))
	}
}

func TestDocker_ContainerHost(t *testing.T) {
	t.Parallel()
	l, _ := fakeDocker(t, `echo '{"Architecture":"aarch64","MemTotal":8319000000}'`)
	host, err := l.ContainerHost(context.Background())
	if err != nil || host != (core.BenchmarkContainerHost{Architecture: "aarch64", MemTotalBytes: 8319000000}) {
		t.Errorf("host = %+v, %v", host, err)
	}
	for name, script := range map[string]string{
		"デーモンに届かず失敗する":      "echo 'Cannot connect to the Docker daemon' >&2; exit 1",
		"デーモンに届かないが 0 で終わる": `echo '{"ServerErrors":["Cannot connect"],"MemTotal":0}'`,
	} {
		l, _ := fakeDocker(t, script)
		if _, err := l.ContainerHost(context.Background()); err == nil || !strings.Contains(err.Error(), "Cannot connect") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	missing := NewLauncherWithLookPath(func(string) (string, error) { return "", exec.ErrNotFound })
	if _, err := missing.ContainerHost(context.Background()); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("no docker command: err = %v", err)
	}
}
