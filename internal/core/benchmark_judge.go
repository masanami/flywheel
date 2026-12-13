package core

// このファイルは、終わりの所まで来た試行をコンテナの中で判定する規則を持つ（docs/features/benchmark.md「判定の決まり」）。
// DeepSWE の配布元と同じく、作業ブランチの先頭のコミットを起点との差分にして、題材のイメージから新しく起動したコンテナへ
// 判定の試験と一緒に渡し、コンテナの終了コードではなく reward.json で通過を決める。コンテナの操作は BenchmarkContainers
// （internal/invoker が docker のコマンドで実装する）に任せる。

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BenchmarkContainerHost はコンテナの実行環境の手元（docker info の Architecture と MemTotal）。
type BenchmarkContainerHost struct {
	Architecture  string
	MemTotalBytes int64
}

// BenchmarkContainerSpec は作るコンテナの条件。CPUs・MemoryMB は 0 なら指定しない。
type BenchmarkContainerSpec struct {
	Name     string
	Image    string
	Platform string
	Network  string
	CPUs     int
	MemoryMB int
	// Command はコンテナで起動するコマンド（イメージの entrypoint は使わない）。
	Command []string
}

// BenchmarkContainerHostSource はコンテナの実行環境の手元を読む口。
type BenchmarkContainerHostSource interface {
	// ContainerHost は、コンテナの実行環境が無い・応答しなければ error。
	ContainerHost(ctx context.Context) (BenchmarkContainerHost, error)
}

// BenchmarkContainers はコンテナを扱う口。イメージを消す操作は持たない（取得したイメージは残す）。
type BenchmarkContainers interface {
	BenchmarkContainerHostSource
	// EnsureImage はイメージが手元に無ければ取得する。
	EnsureImage(ctx context.Context, image, platform string) error
	CreateContainer(ctx context.Context, spec BenchmarkContainerSpec) error
	// CopyToContainer は手元の hostPath（ディレクトリ）を、コンテナの containerDir の下へ写す。
	CopyToContainer(ctx context.Context, name, hostPath, containerDir string) error
	// StartContainer はコンテナのコマンドを起動して終わるまで待ち、出力を返す。起動できないか 0 でない終了なら error。
	// ctx が終わったら待つのをやめる（コンテナを止めるのは RemoveContainer）。
	StartContainer(ctx context.Context, name string) ([]byte, error)
	CopyFromContainer(ctx context.Context, name, containerPath, hostPath string) error
	// RemoveContainer は、走っていれば止めてコンテナを消す。無いコンテナは error にしてよい。
	RemoveContainer(ctx context.Context, name string) error
}

// BenchmarkPatchGit は試行の作業の中身を差分にする口（internal/adapters/git が実装する）。
type BenchmarkPatchGit interface {
	// DiffBinary は dir のリポジトリの base から head までの差分（git apply で当てられる形。バイナリを含む）を返す。
	// 作業ツリーのコミットしていない変更は含めない。
	DiffBinary(ctx context.Context, dir, base, head string) ([]byte, error)
}

const (
	benchmarkPassRuleDeepSWE = "deepswe_reward"
	benchmarkRewardPath      = "/logs/verifier/reward.json"
	// benchmarkTestPatchFailed は、判定の試験を当てられなかったときに配布元の判定のスクリプトが出す行。
	benchmarkTestPatchFailed = "[verifier] ERROR: test.patch failed to apply"
	benchmarkMaxRewardBytes  = 1 << 20
	// benchmarkContainerCleanupTimeout はコンテナを止めて消すのを待つ上限。
	benchmarkContainerCleanupTimeout = 2 * time.Minute
)

// NewBenchmarkContainerJudge は、題材のイメージのコンテナで判定する BenchmarkJudge を返す。
func NewBenchmarkContainerJudge(containers BenchmarkContainers, git BenchmarkPatchGit) BenchmarkJudge {
	return &benchmarkContainerJudge{containers: containers, git: git}
}

type benchmarkContainerJudge struct {
	containers BenchmarkContainers
	git        BenchmarkPatchGit
}

// Judge は 1 つの試行を判定する。未通過の理由は BenchmarkReason… で始まる。error は ctx の取り消しか、
// 差分や手元の書き出しを作れないこと。
func (j *benchmarkContainerJudge) Judge(ctx context.Context, in BenchmarkJudgeInput) (BenchmarkVerdict, error) {
	var none BenchmarkVerdict
	c := in.Case
	command := strings.Fields(c.JudgeCommand)
	if c.PassRule != benchmarkPassRuleDeepSWE || len(command) == 0 || c.TimeoutSec <= 0 {
		return none, fmt.Errorf("%w: the case %q has no judge that can be run (pass rule %q, command %q, timeout %d)",
			ErrValidation, c.ID, c.PassRule, c.JudgeCommand, c.TimeoutSec)
	}
	patch, err := j.git.DiffBinary(ctx, in.RepoDir, c.BaseCommit, in.Commit)
	if err != nil {
		return none, fmt.Errorf("take the diff of the work: %w", err)
	}
	// 判定の試験は評価の場所の外の一時の場所に書き、判定が終わったら消す（後の試行のフローに読ませない）。
	tmp, err := os.MkdirTemp("", "flywheel-judge-")
	if err != nil {
		return none, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := writeBenchmarkJudgeInputs(tmp, c.Tests, patch); err != nil {
		return none, err
	}

	// 失敗が ctx の取り消しによるものなら判定の結果にしない。
	notRunnable := func(what string, cause error) (BenchmarkVerdict, error) {
		if ctx.Err() != nil {
			return none, ctx.Err()
		}
		if cause != nil {
			what += ": " + cause.Error()
		}
		return BenchmarkVerdict{Reason: benchmarkReason(BenchmarkReasonNotRunnable, what)}, nil
	}
	image := c.imageRef()
	if err := j.containers.EnsureImage(ctx, image, c.Platform); err != nil {
		return notRunnable("イメージを取得できない", err)
	}
	name, err := newBenchmarkContainerName("judge")
	if err != nil {
		return none, err
	}
	// 作るのに失敗しても、途中まで作られたコンテナが残らないように消す。
	defer removeBenchmarkContainer(ctx, j.containers, name)
	if err := j.containers.CreateContainer(ctx, BenchmarkContainerSpec{
		Name: name, Image: image, Platform: c.Platform, Network: c.Network, CPUs: c.CPUs, MemoryMB: c.MemoryMB, Command: command,
	}); err != nil {
		return notRunnable("コンテナを作れない", err)
	}
	for _, dir := range []string{"tests", "logs"} {
		if err := j.containers.CopyToContainer(ctx, name, filepath.Join(tmp, dir), "/"); err != nil {
			return notRunnable("コンテナへ渡せない", err)
		}
	}
	// 時間の上限は、判定のコマンドを起動してから数える。
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSec)*time.Second)
	defer cancel()
	output, startErr := j.containers.StartContainer(runCtx, name)
	if ctx.Err() != nil {
		return none, ctx.Err()
	}
	if startErr != nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return BenchmarkVerdict{Reason: benchmarkReason(BenchmarkReasonTimeout, fmt.Sprintf("%d 秒", c.TimeoutSec))}, nil
	}

	rewardFile := filepath.Join(tmp, "reward.json")
	if err := j.containers.CopyFromContainer(ctx, name, benchmarkRewardPath, rewardFile); err != nil {
		if bytes.Contains(output, []byte(benchmarkTestPatchFailed)) {
			return BenchmarkVerdict{Reason: benchmarkReason(BenchmarkReasonNotApplicable, "test.patch が当たらない")}, nil
		}
		return notRunnable("reward.json が書かれなかった", startErr)
	}
	reward, applyFailed, err := readBenchmarkReward(rewardFile)
	switch {
	case err != nil:
		return notRunnable("reward.json を読めない", err)
	case applyFailed:
		return BenchmarkVerdict{Reason: benchmarkReason(BenchmarkReasonNotApplicable, "作業の差分が当たらない")}, nil
	case reward == 1:
		return BenchmarkVerdict{Passed: true}, nil
	}
	return BenchmarkVerdict{Reason: BenchmarkReasonTestsFailed}, nil
}

// writeBenchmarkJudgeInputs は dir の tests/ に判定の試験を、logs/artifacts/model.patch に作業の差分を書く。
// コンテナの中のどの利用者でも読めて、logs の下には書けるようにする（dir 自体はこの利用者だけが入れる）。
func writeBenchmarkJudgeInputs(dir string, tests []BenchmarkFile, patch []byte) error {
	write := func(rel string, content []byte) error {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, content, 0o644); err != nil {
			return err
		}
		return os.Chmod(p, 0o644)
	}
	for _, f := range tests {
		if !filepath.IsLocal(f.Path) {
			return fmt.Errorf("%w: the judge file %q is outside the tests directory", ErrValidation, f.Path)
		}
		if err := write(filepath.Join("tests", f.Path), f.Content); err != nil {
			return err
		}
	}
	if err := write(filepath.Join("logs", "artifacts", "model.patch"), patch); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "logs", "verifier"), 0o755); err != nil {
		return err
	}
	for rel, mode := range map[string]os.FileMode{"tests": 0o755, "logs": 0o777, "logs/artifacts": 0o777, "logs/verifier": 0o777} {
		if err := os.MkdirAll(filepath.Join(dir, rel), 0o755); err != nil {
			return err
		}
		if err := os.Chmod(filepath.Join(dir, rel), mode); err != nil {
			return err
		}
	}
	return nil
}

// readBenchmarkReward は reward.json の reward と、作業の差分が当たらなかった印を読む。コンテナから写したものなので、
// 普通のファイルでなければ読まない（手元を指すリンクをたどらない）。
func readBenchmarkReward(file string) (reward float64, applyFailed bool, err error) {
	info, err := os.Lstat(file)
	if err != nil {
		return 0, false, err
	}
	if !info.Mode().IsRegular() {
		return 0, false, errors.New("not a regular file")
	}
	f, err := os.Open(file)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = f.Close() }()
	var doc struct {
		Reward      *float64        `json:"reward"`
		ApplyFailed json.RawMessage `json:"apply_failed"`
	}
	if err := json.NewDecoder(io.LimitReader(f, benchmarkMaxRewardBytes)).Decode(&doc); err != nil {
		return 0, false, err
	}
	if doc.Reward == nil {
		return 0, false, errors.New("no reward")
	}
	return *doc.Reward, doc.ApplyFailed != nil, nil
}

func newBenchmarkContainerName(purpose string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "flywheel-bench-" + purpose + "-" + hex.EncodeToString(b), nil
}

// removeBenchmarkContainer は ctx が取り消された後でもコンテナを消す。消せなくても判定の結果は変えない。
func removeBenchmarkContainer(ctx context.Context, containers BenchmarkContainers, name string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), benchmarkContainerCleanupTimeout)
	defer cancel()
	_ = containers.RemoveContainer(ctx, name)
}
