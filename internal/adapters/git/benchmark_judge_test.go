package git

// 判定へ渡す差分を、実物の git で確かめる。

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/core"
)

// patchRecorder は判定のコンテナの口の差し替え。渡された model.patch を覚え、reward.json は通過を返す。
type patchRecorder struct{ patch []byte }

func (*patchRecorder) ContainerHost(context.Context) (core.BenchmarkContainerHost, error) {
	return core.BenchmarkContainerHost{}, nil
}
func (*patchRecorder) EnsureImage(context.Context, string, string) error                  { return nil }
func (*patchRecorder) CreateContainer(context.Context, core.BenchmarkContainerSpec) error { return nil }
func (r *patchRecorder) CopyToContainer(_ context.Context, _, hostPath, _ string) error {
	if filepath.Base(hostPath) != "logs" {
		return nil
	}
	var err error
	r.patch, err = os.ReadFile(filepath.Join(hostPath, "artifacts", "model.patch"))
	return err
}
func (*patchRecorder) StartContainer(context.Context, string) ([]byte, error) { return nil, nil }
func (*patchRecorder) CopyFromContainer(_ context.Context, _, _, hostPath string) error {
	return os.WriteFile(hostPath, []byte(`{"reward":1}`), 0o644)
}
func (*patchRecorder) RemoveContainer(context.Context, string) error { return nil }

func TestBenchmarkJudge_JudgesOnlyTheHeadCommitOfTheWorkBranch(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("a.txt", "base\n")
	git("add", ".")
	git("commit", "-q", "-m", "base")
	base := git("rev-parse", "HEAD")
	write("a.txt", "committed\n")
	write("blob.bin", "\x00\x01\x02")
	git("add", ".")
	git("commit", "-q", "-m", "work")
	// リポジトリの設定が差分の形を変えない。
	git("config", "diff.noprefix", "true")
	git("config", "diff.external", "false")
	// コミットしていない変更（作業ツリー・index・追跡していないファイル）。
	write("a.txt", "staged-only\n")
	git("add", "a.txt")
	write("a.txt", "unstaged-only\n")
	write("untracked.txt", "untracked-only\n")

	g := New()
	head, err := g.HeadCommit(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := &patchRecorder{}
	v, err := core.NewBenchmarkContainerJudge(rec, g).Judge(context.Background(), core.BenchmarkJudgeInput{
		RepoDir: dir, Commit: head,
		Case: core.BenchmarkCase{ID: "a", BaseCommit: base, Image: "i", JudgeCommand: "bash /tests/test.sh", PassRule: "deepswe_reward", TimeoutSec: 60},
	})
	if err != nil || !v.Passed {
		t.Fatalf("verdict = %+v, %v", v, err)
	}
	patch := string(rec.patch)
	for _, want := range []string{"diff --git a/a.txt b/a.txt", "+committed", "GIT binary patch"} {
		if !strings.Contains(patch, want) {
			t.Errorf("the patch has no %q:\n%s", want, patch)
		}
	}
	for _, not := range []string{"staged-only", "unstaged-only", "untracked"} {
		if strings.Contains(patch, not) {
			t.Errorf("the patch has the uncommitted %q", not)
		}
	}
	// 起点の中身に当てられる。
	patchFile := filepath.Join(t.TempDir(), "model.patch")
	if err := os.WriteFile(patchFile, rec.patch, 0o644); err != nil {
		t.Fatal(err)
	}
	git("reset", "-q", "--hard", base)
	git("apply", "--check", patchFile)
}
