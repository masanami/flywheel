package core

// このファイルは、ベンチマークを始める・再開する前（フローの費用を使う前）の、コンテナの実行環境の確かめを持つ
// （docs/features/benchmark.md「判定の試験を走らせる環境」）。

import (
	"context"
	"fmt"
)

// benchmarkMinHostMemoryBytes は要るメモリ（7.5 GiB）。8 GB を割り当てた VM の表示は、それより少し小さくなる。
const benchmarkMinHostMemoryBytes = 15 << 29

// ErrBenchmarkContainersUnavailable は、判定の試験を走らせるコンテナの実行環境が使えないこと。
var ErrBenchmarkContainersUnavailable = fmt.Errorf("%w: コンテナの実行環境が使えません", ErrValidation)

const benchmarkContainersHowTo = `準備の手順:
- docker のコマンドを入れて起動し、docker info が応答することを確かめる（macOS は Docker Desktop など）
- amd64 でない手元（Apple Silicon・arm64 の Linux）は、linux/amd64 のエミュレーションを有効にする（Docker Desktop は Settings の「Use Rosetta for x86_64/amd64 emulation on Apple Silicon」。arm64 の Linux は docker run --privileged --rm tonistiigi/binfmt --install amd64）
- VM のメモリを 8 GB 以上にする（Docker Desktop は Settings > Resources > Memory。Colima は colima stop の後に colima start --memory 8）
- イメージを取得できるネットワークと、ディスクの空きを確かめる`

// CheckBenchmarkContainers は題材の組 setName を判定できるコンテナの実行環境かを確かめる: docker が応答する・
// メモリが 7.5 GiB 以上・組の最初の題材のイメージを取得して、ネットワークなしで true を走らせられる。
// 使えなければ、理由と準備の手順を持つ ErrBenchmarkContainersUnavailable。
func CheckBenchmarkContainers(ctx context.Context, containers BenchmarkContainers, sets BenchmarkSetSource, setName string) error {
	set, err := loadBenchmarkSet(sets, setName)
	if err != nil {
		return err
	}
	unavailable := func(reason string) error {
		return fmt.Errorf("%w: %s\n%s", ErrBenchmarkContainersUnavailable, reason, benchmarkContainersHowTo)
	}
	host, err := containers.ContainerHost(ctx)
	if err != nil {
		return unavailable(fmt.Sprintf("docker のコマンドが無いか、応答しません（%v）", err))
	}
	if host.MemTotalBytes < benchmarkMinHostMemoryBytes {
		return unavailable(fmt.Sprintf("コンテナの実行環境のメモリが %.1f GiB で、7.5 GiB に足りません", float64(host.MemTotalBytes)/(1<<30)))
	}
	first := set.Cases[0]
	image := first.imageRef()
	if err := containers.EnsureImage(ctx, image, first.Platform); err != nil {
		return unavailable(fmt.Sprintf("題材のイメージ %s を取得できません（%v）", image, err))
	}
	name, err := newBenchmarkContainerName("check")
	if err != nil {
		return err
	}
	defer removeBenchmarkContainer(ctx, containers, name)
	err = containers.CreateContainer(ctx, BenchmarkContainerSpec{
		Name: name, Image: image, Platform: first.Platform, Network: "none", Command: []string{"true"},
	})
	if err == nil {
		_, err = containers.StartContainer(ctx, name)
	}
	if err != nil {
		return unavailable(fmt.Sprintf("%s のコンテナを起動できません（%v）", first.Platform, err))
	}
	return nil
}
