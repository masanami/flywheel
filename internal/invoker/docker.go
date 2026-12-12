package invoker

// このファイルは core.BenchmarkContainers（ベンチマークの判定のコンテナ）の実装。docker のコマンドを起動するだけで、
// どのイメージをどう走らせて何を通過とするかは core が決める。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/core"
)

var _ core.BenchmarkContainers = (*Launcher)(nil)

const (
	// dockerInfoTimeout を超えて docker info が返らなければ、応答しないとみなす。
	dockerInfoTimeout = time.Minute
	// dockerOutputLimit は、残すコンテナの出力の末尾の長さ。
	dockerOutputLimit = 1 << 20
	// dockerWaitDelay は、docker のコマンドを止めた後に出力の管が閉じるのを待つ上限。
	dockerWaitDelay = 5 * time.Second
)

// tailBuffer は書かれたもののうち末尾の dockerOutputLimit バイトだけを持つ。
type tailBuffer struct{ data []byte }

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if len(b.data) > 2*dockerOutputLimit {
		b.data = append(b.data[:0], b.data[len(b.data)-dockerOutputLimit:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) tail() []byte {
	return b.data[max(len(b.data)-dockerOutputLimit, 0):]
}

// docker は docker のコマンドを起動し、stdout へ標準出力を書く（mergeStderr なら標準エラーも同じ所へ）。
// 失敗の error には標準エラーの末尾を入れる。mergeStderr なら、標準エラーを含む出力の末尾を入れる。
func (l *Launcher) docker(ctx context.Context, stdout *tailBuffer, mergeStderr bool, args ...string) error {
	lookPath := l.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	exe, err := lookPath("docker")
	if err != nil {
		return fmt.Errorf("docker command not found: %w", err)
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	if mergeStderr {
		cmd.Stderr = stdout
	}
	cmd.WaitDelay = dockerWaitDelay
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
			return nil
		}
		msg := stderr.String()
		if mergeStderr {
			msg = string(stdout.tail())
		}
		msg = strings.TrimSpace(msg)
		if len(msg) > 500 {
			msg = strings.ToValidUTF8(msg[len(msg)-500:], "") // 切れ目で割れた文字を落とす
		}
		return fmt.Errorf("docker %s: %w: %s", args[0], err, msg)
	}
	return nil
}

func (l *Launcher) dockerRun(ctx context.Context, args ...string) error {
	return l.docker(ctx, &tailBuffer{}, false, args...)
}

// ContainerHost は core.BenchmarkContainers の実装。デーモンに届かないときは error。
func (l *Launcher) ContainerHost(ctx context.Context) (core.BenchmarkContainerHost, error) {
	ctx, cancel := context.WithTimeout(ctx, dockerInfoTimeout)
	defer cancel()
	var out tailBuffer
	if err := l.docker(ctx, &out, false, "info", "--format", "{{json .}}"); err != nil {
		return core.BenchmarkContainerHost{}, err
	}
	var info struct {
		Architecture string
		MemTotal     int64
		// ServerErrors は、デーモンに届かなくても 0 で終わる版の docker が理由を入れる欄。
		ServerErrors []string
	}
	if err := json.Unmarshal(out.tail(), &info); err != nil {
		return core.BenchmarkContainerHost{}, fmt.Errorf("docker info: %w", err)
	}
	if len(info.ServerErrors) > 0 || info.Architecture == "" {
		return core.BenchmarkContainerHost{}, fmt.Errorf("docker info: the docker daemon does not answer: %s", strings.Join(info.ServerErrors, "; "))
	}
	return core.BenchmarkContainerHost{Architecture: info.Architecture, MemTotalBytes: info.MemTotal}, nil
}

// EnsureImage は core.BenchmarkContainers の実装。
func (l *Launcher) EnsureImage(ctx context.Context, image, platform string) error {
	if err := l.dockerRun(ctx, "image", "inspect", "--format", "{{.Id}}", image); err == nil {
		return nil
	}
	return l.dockerRun(ctx, "pull", "--quiet", "--platform", platform, image)
}

// CreateContainer は core.BenchmarkContainers の実装。
func (l *Launcher) CreateContainer(ctx context.Context, spec core.BenchmarkContainerSpec) error {
	if len(spec.Command) == 0 || strings.HasPrefix(spec.Image, "-") {
		return fmt.Errorf("a container needs an image and a command")
	}
	args := []string{"create", "--name", spec.Name, "--platform", spec.Platform, "--network", spec.Network}
	if spec.CPUs > 0 {
		args = append(args, "--cpus", strconv.Itoa(spec.CPUs))
	}
	if spec.MemoryMB > 0 {
		args = append(args, "--memory", strconv.Itoa(spec.MemoryMB)+"m")
	}
	args = append(args, "--entrypoint", spec.Command[0], spec.Image)
	return l.dockerRun(ctx, append(args, spec.Command[1:]...)...)
}

// CopyToContainer は core.BenchmarkContainers の実装。
func (l *Launcher) CopyToContainer(ctx context.Context, name, hostPath, containerDir string) error {
	return l.dockerRun(ctx, "cp", hostPath, name+":"+containerDir)
}

// StartContainer は core.BenchmarkContainers の実装。出力は標準出力と標準エラーを合わせた末尾。
func (l *Launcher) StartContainer(ctx context.Context, name string) ([]byte, error) {
	var out tailBuffer
	err := l.docker(ctx, &out, true, "start", "--attach", name)
	return out.tail(), err
}

// CopyFromContainer は core.BenchmarkContainers の実装。
func (l *Launcher) CopyFromContainer(ctx context.Context, name, containerPath, hostPath string) error {
	return l.dockerRun(ctx, "cp", name+":"+containerPath, hostPath)
}

// RemoveContainer は core.BenchmarkContainers の実装。
func (l *Launcher) RemoveContainer(ctx context.Context, name string) error {
	return l.dockerRun(ctx, "rm", "--force", "--volumes", name)
}
