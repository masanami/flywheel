package core

// コンテナでの判定と、始める前のコンテナの実行環境の確かめを、差し替えたコンテナの口で確かめる。

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fakeContainers struct {
	host                                           BenchmarkContainerHost
	hostErr, pullErr, createErr, copyErr, startErr error
	output                                         string
	reward                                         string // 空なら reward.json は書かれない
	block                                          bool   // コマンドが終わらない
	started                                        func()

	pulled  []string
	specs   []BenchmarkContainerSpec
	copied  map[string]string // コンテナの中のパス → 中身
	sources []string          // 手元の書き出し先
	removed []string
}

func (f *fakeContainers) ContainerHost(context.Context) (BenchmarkContainerHost, error) {
	return f.host, f.hostErr
}

func (f *fakeContainers) EnsureImage(_ context.Context, image, platform string) error {
	f.pulled = append(f.pulled, platform+" "+image)
	return f.pullErr
}

func (f *fakeContainers) CreateContainer(_ context.Context, spec BenchmarkContainerSpec) error {
	f.specs = append(f.specs, spec)
	return f.createErr
}

func (f *fakeContainers) CopyToContainer(_ context.Context, _, hostPath, containerDir string) error {
	if f.copyErr != nil {
		return f.copyErr
	}
	if f.copied == nil {
		f.copied = map[string]string{}
	}
	f.sources = append(f.sources, hostPath)
	return filepath.WalkDir(hostPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(filepath.Dir(hostPath), p)
		f.copied[path.Join(containerDir, filepath.ToSlash(rel))] = string(data)
		return err
	})
}

func (f *fakeContainers) StartContainer(ctx context.Context, _ string) ([]byte, error) {
	if f.started != nil {
		f.started()
	}
	if f.block {
		<-ctx.Done()
		return []byte(f.output), ctx.Err()
	}
	return []byte(f.output), f.startErr
}

func (f *fakeContainers) CopyFromContainer(_ context.Context, _, containerPath, hostPath string) error {
	if containerPath != "/logs/verifier/reward.json" || f.reward == "" {
		return errors.New("no such file in the container")
	}
	return os.WriteFile(hostPath, []byte(f.reward), 0o644)
}

func (f *fakeContainers) RemoveContainer(_ context.Context, name string) error {
	f.removed = append(f.removed, name)
	return nil
}

type fakePatchGit struct {
	patch string
	err   error
	args  []string
}

func (g *fakePatchGit) DiffBinary(_ context.Context, dir, base, head string) ([]byte, error) {
	g.args = []string{dir, base, head}
	return []byte(g.patch), g.err
}

func judgeInput() BenchmarkJudgeInput {
	return BenchmarkJudgeInput{RepoDir: "/repo", Commit: "headsha", Case: BenchmarkCase{
		ID: "a", BaseCommit: "basesha", Image: "registry.invalid/img:tag", ImageDigest: "sha256:abc", Platform: "linux/amd64",
		Tests:        []BenchmarkFile{{Path: "test.sh", Content: []byte("run")}, {Path: "test.patch", Content: []byte("hidden")}},
		JudgeCommand: "bash /tests/test.sh", PassRule: "deepswe_reward", TimeoutSec: 1800, Network: "none", CPUs: 2, MemoryMB: 8192,
	}}
}

func TestBenchmarkContainerJudge_RunsTheTestsInTheCasesImage(t *testing.T) {
	t.Parallel()
	c := &fakeContainers{reward: `{"reward": 1}`}
	g := &fakePatchGit{patch: "diff --git a/x b/x\n"}
	v, err := NewBenchmarkContainerJudge(c, g).Judge(context.Background(), judgeInput())
	if err != nil || !v.Passed {
		t.Fatalf("verdict = %+v, %v", v, err)
	}
	const image = "registry.invalid/img:tag@sha256:abc"
	if !slices.Equal(c.pulled, []string{"linux/amd64 " + image}) {
		t.Errorf("pulled = %v", c.pulled)
	}
	if len(c.specs) != 1 {
		t.Fatalf("containers = %+v", c.specs)
	}
	s := c.specs[0]
	if s.Image != image || s.Platform != "linux/amd64" || s.Network != "none" || s.CPUs != 2 || s.MemoryMB != 8192 ||
		!slices.Equal(s.Command, []string{"bash", "/tests/test.sh"}) {
		t.Errorf("container = %+v", s)
	}
	want := map[string]string{"/tests/test.sh": "run", "/tests/test.patch": "hidden", "/logs/artifacts/model.patch": g.patch}
	for p, content := range want {
		if c.copied[p] != content {
			t.Errorf("%s in the container = %q, want %q", p, c.copied[p], content)
		}
	}
	if !slices.Equal(g.args, []string{"/repo", "basesha", "headsha"}) {
		t.Errorf("diff = %v", g.args)
	}
	if !slices.Equal(c.removed, []string{s.Name}) {
		t.Errorf("removed = %v, want the container %s", c.removed, s.Name)
	}
	// 手元へ書き出した判定の試験は、判定が終わったら消す。
	for _, src := range c.sources {
		if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is left on the host (%v)", src, err)
		}
	}
}

// コミットが無い（差分が空の）ときも、起点のままの中身を判定する。
func TestBenchmarkContainerJudge_AnEmptyDiffIsStillJudged(t *testing.T) {
	t.Parallel()
	c := &fakeContainers{reward: `{"reward": 0}`}
	v, err := NewBenchmarkContainerJudge(c, &fakePatchGit{}).Judge(context.Background(), judgeInput())
	if err != nil || v.Passed || v.Reason != BenchmarkReasonTestsFailed {
		t.Fatalf("verdict = %+v, %v", v, err)
	}
	if patch, ok := c.copied["/logs/artifacts/model.patch"]; !ok || patch != "" {
		t.Errorf("model.patch = %q, %v, want an empty file", patch, ok)
	}
}

func TestBenchmarkContainerJudge_Verdicts(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	for _, tc := range []struct {
		name       string
		containers fakeContainers
		passed     bool
		reason     string
	}{
		{"reward 1", fakeContainers{reward: `{"reward": 1, "f2p": 1.0}`}, true, ""},
		{"reward 1 だがコマンドは 0 でない終了", fakeContainers{reward: `{"reward": 1}`, startErr: boom}, true, ""},
		{"reward 0 で終了コードは 0", fakeContainers{reward: `{"reward": 0}`}, false, BenchmarkReasonTestsFailed},
		{"作業の差分が当たらない", fakeContainers{reward: `{"reward": 0, "apply_failed": 1}`}, false, BenchmarkReasonNotApplicable},
		{"test.patch が当たらない", fakeContainers{output: "x\n[verifier] ERROR: test.patch failed to apply\n", startErr: boom}, false, BenchmarkReasonNotApplicable},
		{"reward.json が無い", fakeContainers{output: "crash", startErr: boom}, false, BenchmarkReasonNotRunnable},
		{"reward.json が読めない", fakeContainers{reward: `not json`}, false, BenchmarkReasonNotRunnable},
		{"イメージを取得できない", fakeContainers{pullErr: boom}, false, BenchmarkReasonNotRunnable},
		{"コンテナを作れない", fakeContainers{createErr: boom}, false, BenchmarkReasonNotRunnable},
		{"コンテナへ渡せない", fakeContainers{copyErr: boom}, false, BenchmarkReasonNotRunnable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			v, err := NewBenchmarkContainerJudge(&tc.containers, &fakePatchGit{}).Judge(context.Background(), judgeInput())
			if err != nil || v.Passed != tc.passed || !strings.HasPrefix(v.Reason, tc.reason) || (tc.passed && v.Reason != "") {
				t.Errorf("verdict = %+v, %v, want passed=%v reason %q", v, err, tc.passed, tc.reason)
			}
			// 作ろうとしたコンテナは消す。
			if len(tc.containers.specs) != len(tc.containers.removed) {
				t.Errorf("created %d, removed %d", len(tc.containers.specs), len(tc.containers.removed))
			}
		})
	}
}

func TestBenchmarkContainerJudge_StopsTheContainerAtTheCasesTimeLimit(t *testing.T) {
	t.Parallel()
	// コマンドは終わらないので、上限の長さによらず時間切れになる。
	c := &fakeContainers{block: true, reward: `{"reward": 1}`}
	in := judgeInput()
	in.Case.TimeoutSec = 1
	v, err := NewBenchmarkContainerJudge(c, &fakePatchGit{}).Judge(context.Background(), in)
	if err != nil || v.Passed || !strings.HasPrefix(v.Reason, BenchmarkReasonTimeout) {
		t.Fatalf("verdict = %+v, %v", v, err)
	}
	if len(c.removed) != 1 {
		t.Errorf("removed = %v", c.removed)
	}
}

func TestBenchmarkContainerJudge_CancellingRemovesTheContainerAndGivesNoVerdict(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &fakeContainers{block: true, started: cancel}
	_, err := NewBenchmarkContainerJudge(c, &fakePatchGit{}).Judge(ctx, judgeInput())
	if !errors.Is(err, context.Canceled) || len(c.removed) != 1 {
		t.Errorf("err = %v, removed = %v", err, c.removed)
	}
}

func readyContainers() *fakeContainers {
	return &fakeContainers{host: BenchmarkContainerHost{Architecture: "aarch64", MemTotalBytes: 8 << 30}}
}

func TestCheckBenchmarkContainers_RunsTrueInTheImageOfTheFirstCase(t *testing.T) {
	t.Parallel()
	c := readyContainers()
	sets := testBenchmarkSets{"default": {Name: "default", Version: "1", Repeats: 1, Cases: []BenchmarkCase{
		{ID: "a", Image: "img-a", ImageDigest: "sha256:a", Platform: "linux/amd64"}, {ID: "b", Image: "img-b", Platform: "linux/amd64"},
	}}}
	if err := CheckBenchmarkContainers(context.Background(), c, sets, "default"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.pulled, []string{"linux/amd64 img-a@sha256:a"}) || len(c.specs) != 1 || len(c.removed) != 1 {
		t.Fatalf("pulled = %v, specs = %+v, removed = %v", c.pulled, c.specs, c.removed)
	}
	if s := c.specs[0]; s.Image != "img-a@sha256:a" || s.Platform != "linux/amd64" || s.Network != "none" || !slices.Equal(s.Command, []string{"true"}) {
		t.Errorf("container = %+v", s)
	}
}

func TestCheckBenchmarkContainers_RefusesAnUnusableRuntimeWithTheReasonAndHowToPrepare(t *testing.T) {
	t.Parallel()
	boom := errors.New("cannot connect to the docker daemon")
	small := readyContainers()
	small.host.MemTotalBytes = 15<<29 - 1
	noImage, noCreate, noStart, noDocker := readyContainers(), readyContainers(), readyContainers(), readyContainers()
	noImage.pullErr, noCreate.createErr, noStart.startErr, noDocker.hostErr = boom, boom, boom, boom
	for name, c := range map[string]*fakeContainers{"docker が応答しない": noDocker, "メモリが足りない": small, "イメージを取得できない": noImage, "コンテナを作れない": noCreate, "amd64 を起動できない": noStart} {
		err := CheckBenchmarkContainers(context.Background(), c, smallBenchmarkSets(), "default")
		if !errors.Is(err, ErrBenchmarkContainersUnavailable) || !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v", name, err)
			continue
		}
		for _, want := range []string{"準備の手順", "エミュレーション", "メモリ"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: the message has no %q: %v", name, want, err)
			}
		}
	}
	enough := readyContainers()
	enough.host.MemTotalBytes = 15 << 29 // 7.5 GiB
	if err := CheckBenchmarkContainers(context.Background(), enough, smallBenchmarkSets(), "default"); err != nil {
		t.Errorf("7.5 GiB: %v", err)
	}
}

func TestRunBenchmark_RecordsTheContainerHostOfEachTrial(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	run := f.createRunnable(t, "ticket")
	deps := f.deps()
	deps.Host = readyContainers()
	if err := f.s.RunBenchmark(context.Background(), deps, run.ID); err != nil {
		t.Fatal(err)
	}
	got, err := f.s.GetBenchmarkRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range got.Trials {
		if tr.HostArchitecture != "aarch64" || tr.HostMemTotalBytes == nil || *tr.HostMemTotalBytes != 8<<30 {
			t.Errorf("trial %d host = %q %v", tr.Seq, tr.HostArchitecture, tr.HostMemTotalBytes)
		}
	}
}

// 版 68 の書き出し（試行の手元の欄が無い）は、その欄が空の状態として読み込める。
func TestBenchmarkRun_ImportOfAVersion68ExportHasNoContainerHost(t *testing.T) {
	t.Parallel()
	f := newBenchmarkRunFixture(t)
	run := f.createRunnable(t, "ticket")
	var doc map[string]any
	if err := json.Unmarshal(mustExport(t, f.s), &doc); err != nil {
		t.Fatal(err)
	}
	for _, row := range doc["tables"].(map[string]any)["benchmark_trial"].([]any) {
		delete(row.(map[string]any), "docker_architecture")
		delete(row.(map[string]any), "docker_mem_total")
	}
	doc["schema_version"] = 68
	old, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := newWorkspaceStore(t)
	if version, err := dst.Import(context.Background(), old); err != nil || version != 68 {
		t.Fatalf("Import = %d, %v", version, err)
	}
	got, err := dst.GetBenchmarkRun(context.Background(), run.ID)
	if err != nil || len(got.Trials) == 0 || got.Trials[0].HostArchitecture != "" || got.Trials[0].HostMemTotalBytes != nil {
		t.Errorf("imported = %+v, %v", got, err)
	}
}
