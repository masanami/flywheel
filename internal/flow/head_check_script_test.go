package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// scripts/head-check.sh を、実際の git（bare の origin と作業ツリー）と偽の gh で直接動かす試験（#1528）。

type headCheckRepo struct {
	t            *testing.T
	root, origin string
	wt           string // 作業ツリー（ブランチ feat。origin と同じ先頭から始まる）
	ghDir        string
	branch       string
	firstHead    string
	other        string // 人が使う別のクローン
}

func newHeadCheckRepo(t *testing.T) *headCheckRepo {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &headCheckRepo{t: t, root: root, branch: "feat", ghDir: filepath.Join(root, "fgh")}
	r.origin, r.wt, r.other = filepath.Join(root, "origin.git"), filepath.Join(root, "wt"), filepath.Join(root, "other")
	git(t, root, "init", "-q", "--bare", "-b", "main", r.origin)
	git(t, root, "clone", "-q", r.origin, r.wt)
	writeFile(t, filepath.Join(r.wt, "a.txt"), "a\n", 0o644)
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "init")
	git(t, r.wt, "push", "-q", "origin", "HEAD:main")
	git(t, r.wt, "checkout", "-q", "-b", r.branch)
	git(t, r.wt, "push", "-q", "origin", r.branch)
	r.firstHead = git(t, r.wt, "rev-parse", "HEAD")
	git(t, root, "clone", "-q", "--branch", r.branch, r.origin, r.other)
	if err := os.MkdirAll(r.ghDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return r
}

// humanPush は別のクローンから origin の作業ブランチへ 1 コミット push し、その先頭を返す。
func (r *headCheckRepo) humanPush(file string) string {
	r.t.Helper()
	writeFile(r.t, filepath.Join(r.other, file), "human\n", 0o644)
	git(r.t, r.other, "add", ".")
	git(r.t, r.other, "commit", "-q", "-m", "human "+file)
	git(r.t, r.other, "push", "-q", "origin", r.branch)
	return git(r.t, r.other, "rev-parse", "HEAD")
}

func (r *headCheckRepo) ghHead(head string) {
	r.t.Helper()
	writeFile(r.t, filepath.Join(r.ghDir, "pr-view.json"), fmt.Sprintf(`{"number":7,"state":"OPEN","headRefOid":%q}`, head), 0o644)
}

type headCheckResult struct {
	out, errOut string
	code        int
	doc         struct {
		Outcome  string `json:"outcome"`
		PRHead   string `json:"pr_head_sha"`
		Recorded string `json:"recorded_sha"`
		Detail   string `json:"detail"`
	}
}

func (r *headCheckRepo) run(args ...string) headCheckResult {
	r.t.Helper()
	bin := filepath.Join(r.root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		r.t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(bin, "gh")); err != nil {
		if err := os.Symlink(abs(r.t, "testdata/scripts/fake-gh.sh"), filepath.Join(bin, "gh")); err != nil {
			r.t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", append([]string{abs(r.t, "assets/files/workflows/scripts/head-check.sh")}, args...)...)
	cmd.Dir = r.wt
	cmd.Env = append(append(os.Environ(), gitIdentity...),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "FAKE_GH_DIR="+r.ghDir, "HEAD_CHECK_RETRY_SLEEP=0", "HOME="+r.root)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	res := headCheckResult{}
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			r.t.Fatal(err)
		}
		res.code = ee.ExitCode()
	}
	res.out, res.errOut = out.String(), errb.String()
	if strings.TrimSpace(res.out) != "" {
		if err := json.Unmarshal([]byte(res.out), &res.doc); err != nil {
			r.t.Fatalf("stdout is not JSON: %v\n%s", err, res.out)
		}
	}
	return res
}

func TestHeadCheckScriptCurrentWhenTheHeadIsTheRecordedOne(t *testing.T) {
	t.Parallel()
	r := newHeadCheckRepo(t)
	r.ghHead(r.firstHead)
	res := r.run("--pr", "7", "--recorded", r.firstHead)
	if res.code != 0 || res.doc.Outcome != "current" || res.doc.PRHead != r.firstHead {
		t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
	}
}

func TestHeadCheckScriptMovedFastForwardsTheWorkingTree(t *testing.T) {
	t.Parallel()
	r := newHeadCheckRepo(t)
	moved := r.humanPush("h.txt")
	r.ghHead(moved)
	res := r.run("--pr", "7", "--recorded", r.firstHead)
	if res.code != 0 || res.doc.Outcome != "moved" || res.doc.PRHead != moved {
		t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
	}
	if got := git(t, r.wt, "rev-parse", "HEAD"); got != moved {
		t.Errorf("the working tree is at %s, want %s", got, moved)
	}
}

// push の直後に gh が古い先頭を返しても、origin の先頭と一致するまで読み直し、ステップの誤りにしない。
func TestHeadCheckScriptRereadsAStaleGHHead(t *testing.T) {
	t.Parallel()
	r := newHeadCheckRepo(t)
	moved := r.humanPush("h.txt")
	writeFile(t, filepath.Join(r.ghDir, "pr-view.1"), fmt.Sprintf(`{"headRefOid":%q}`, r.firstHead), 0o644)
	r.ghHead(moved)
	res := r.run("--pr", "7", "--recorded", r.firstHead)
	if res.code != 0 || res.doc.Outcome != "moved" || res.doc.PRHead != moved || strings.Contains(res.doc.Detail, "gh は") {
		t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
	}
	if b, _ := os.ReadFile(filepath.Join(r.ghDir, "pr-view.count")); strings.TrimSpace(string(b)) != "2" {
		t.Errorf("gh pr view was called %q times, want 2 (the first answer was stale)", b)
	}
}

// 読み直しても gh が古い先頭を返すときは、origin の作業ブランチの先頭を PR の head として続け、その旨を detail に書く。
func TestHeadCheckScriptUsesOriginsHeadWhenGHStaysStale(t *testing.T) {
	t.Parallel()
	r := newHeadCheckRepo(t)
	moved := r.humanPush("h.txt")
	r.ghHead(r.firstHead)
	res := r.run("--pr", "7", "--recorded", r.firstHead)
	if res.code != 0 || res.doc.Outcome != "moved" || res.doc.PRHead != moved || !strings.Contains(res.doc.Detail, "gh は") {
		t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
	}
}

// gh が PR を読めない・origin の作業ブランチを取れないときは、何も変えず unavailable（ステップの誤りにしない）。
func TestHeadCheckScriptIsUnavailableWhenGHOrOriginCannotBeReached(t *testing.T) {
	t.Parallel()
	t.Run("gh", func(t *testing.T) {
		r := newHeadCheckRepo(t)
		writeFile(t, filepath.Join(r.ghDir, "pr-missing"), "", 0o644)
		before := git(t, r.wt, "rev-parse", "HEAD")
		res := r.run("--pr", "7", "--recorded", r.firstHead)
		if res.code != 0 || res.doc.Outcome != "unavailable" || !strings.Contains(res.doc.Detail, "PR #7") {
			t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
		}
		if git(t, r.wt, "rev-parse", "HEAD") != before {
			t.Error("the working tree moved")
		}
	})
	t.Run("origin", func(t *testing.T) {
		r := newHeadCheckRepo(t)
		r.ghHead(r.firstHead)
		git(t, r.wt, "remote", "set-url", "origin", filepath.Join(r.root, "no-such-origin.git"))
		res := r.run("--pr", "7", "--recorded", r.firstHead)
		if res.code != 0 || res.doc.Outcome != "unavailable" || !strings.Contains(res.doc.Detail, "origin") {
			t.Fatalf("code %d doc %+v stderr %s", res.code, res.doc, res.errOut)
		}
	})
}

// 品質の根拠を黙って省かずに、ステップの誤りで止まる場合: 未コミットの変更・detached HEAD・手元にだけあるコミット・枝分かれ。
func TestHeadCheckScriptStopsWhenTheWorkingTreeCannotBeMovedToTheHead(t *testing.T) {
	t.Parallel()
	t.Run("uncommitted changes", func(t *testing.T) {
		r := newHeadCheckRepo(t)
		moved := r.humanPush("h.txt")
		r.ghHead(moved)
		writeFile(t, filepath.Join(r.wt, "a.txt"), "changed\n", 0o644)
		res := r.run("--pr", "7", "--recorded", r.firstHead)
		if res.code != 1 || res.out != "" || !strings.Contains(res.errOut, "uncommitted changes") {
			t.Fatalf("code %d out %q stderr %s", res.code, res.out, res.errOut)
		}
	})
	t.Run("detached HEAD", func(t *testing.T) {
		r := newHeadCheckRepo(t)
		r.ghHead(r.firstHead)
		git(t, r.wt, "checkout", "-q", "--detach")
		res := r.run("--pr", "7", "--recorded", r.firstHead)
		if res.code != 1 || res.out != "" || !strings.Contains(res.errOut, "detached HEAD") {
			t.Fatalf("code %d out %q stderr %s", res.code, res.out, res.errOut)
		}
	})
	t.Run("unpushed local commits", func(t *testing.T) {
		r := newHeadCheckRepo(t)
		r.ghHead(r.firstHead)
		writeFile(t, filepath.Join(r.wt, "local.txt"), "x\n", 0o644)
		git(t, r.wt, "add", ".")
		git(t, r.wt, "commit", "-q", "-m", "local only")
		res := r.run("--pr", "7", "--recorded", r.firstHead)
		if res.code != 1 || res.out != "" || !strings.Contains(res.errOut, "is not behind the PR head") {
			t.Fatalf("code %d out %q stderr %s", res.code, res.out, res.errOut)
		}
	})
	t.Run("diverged", func(t *testing.T) {
		r := newHeadCheckRepo(t)
		moved := r.humanPush("h.txt")
		r.ghHead(moved)
		writeFile(t, filepath.Join(r.wt, "local.txt"), "x\n", 0o644)
		git(t, r.wt, "add", ".")
		git(t, r.wt, "commit", "-q", "-m", "local only")
		res := r.run("--pr", "7", "--recorded", r.firstHead)
		if res.code != 1 || res.out != "" || !strings.Contains(res.errOut, "diverged") {
			t.Fatalf("code %d out %q stderr %s", res.code, res.out, res.errOut)
		}
	})
}

func TestHeadCheckScriptRejectsBadArguments(t *testing.T) {
	t.Parallel()
	r := newHeadCheckRepo(t)
	for _, args := range [][]string{{"--pr", "x", "--recorded", r.firstHead}, {"--pr", "7", "--recorded", "zz"}, {"--pr", "7"}, {"--bogus"}} {
		if res := r.run(args...); res.code != 2 {
			t.Errorf("%v: code %d, want 2 (stderr %s)", args, res.code, res.errOut)
		}
	}
}
