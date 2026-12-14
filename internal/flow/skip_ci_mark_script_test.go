package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// scripts/skip-ci-mark.sh（ticket-light-v2 の skip-ci-mark。flywheel#2010）を、実際の git（bare の origin と作業ツリー）で直接動かす試験。
// gh・claude は呼ばない。

type skipCIMarkDoc struct {
	Outcome    string `json:"outcome"`
	Marked     bool   `json:"marked"`
	HeadBefore string `json:"head_before"`
	HeadSHA    string `json:"head_sha"`
	Reason     string `json:"reason"`
}

// newSkipCIRepo は、main（init）と、そこから分かれた作業ブランチ feat（未 push のコミット "feat: widget" を 1 つ持つ）を用意する。
// pushed が真なら、そのコミットを origin の feat へ push 済みにする。
func newSkipCIRepo(t *testing.T, pushed bool) *linuxCIRepo {
	t.Helper()
	r := newLinuxCIRepo(t, nil, map[string]string{"widget.txt": "widget\n"})
	if !pushed {
		git(t, r.wt, "push", "-q", "origin", "--delete", r.branch)
		git(t, r.wt, "commit", "-q", "--amend", "-m", "feat: widget\n\nbody line")
		r.head = git(t, r.wt, "rev-parse", "HEAD")
	}
	return r
}

func runSkipCIMark(t *testing.T, r *linuxCIRepo, args ...string) (skipCIMarkDoc, string, int) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{abs(t, "assets/files/workflows/scripts/skip-ci-mark.sh")}, args...)...)
	cmd.Dir = r.wt
	cmd.Env = append(append(os.Environ(), gitIdentity...), "HOME="+r.root, "GIT_CONFIG_GLOBAL="+filepath.Join(r.root, ".gitconfig"), "GIT_CONFIG_NOSYSTEM=1")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	code := 0
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatal(err)
		}
		code = ee.ExitCode()
	}
	var doc skipCIMarkDoc
	if code == 0 {
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("stdout is not JSON: %v\n%s", err, out.String())
		}
		sc, err := workflow.LoadOutputSchema(abs(t, "assets/files/workflows/schemas/skip-ci-mark.json"))
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if err := sc.Validate(v); err != nil {
			t.Fatalf("output does not match schemas/skip-ci-mark.json: %v\n%s", err, out.String())
		}
	}
	return doc, errb.String(), code
}

func (r *linuxCIRepo) headNow() string { return git(r.t, r.wt, "rev-parse", "HEAD") }

// 印を付けるかが真で、先頭が push していない・親が 1 つ・メッセージに [skip ci] が無いコミットのとき、先頭のメッセージは [skip ci] を含み、
// 題名と中身のツリーは前と同じで、作者も変わらない。（AC-6b858454）
func TestSkipCIMarkAddsTheMarkerToAnUnpushedHead(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, false)
	tree := git(t, r.wt, "rev-parse", "HEAD^{tree}")
	parent := git(t, r.wt, "rev-parse", "HEAD^")
	author := git(t, r.wt, "log", "-1", "--format=%an <%ae>")
	d, errOut, code := runSkipCIMark(t, r, "--skip_ci", "true")
	if code != 0 || !d.Marked || d.HeadBefore != r.head || d.HeadSHA != r.headNow() || d.HeadSHA == r.head {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
	if got := git(t, r.wt, "log", "-1", "--format=%s"); got != "feat: widget" {
		t.Errorf("subject = %q", got)
	}
	if got := git(t, r.wt, "log", "-1", "--format=%B"); got != "feat: widget\n\nbody line\n\n[skip ci]" {
		t.Errorf("message = %q", got)
	}
	if got := git(t, r.wt, "rev-parse", "HEAD^{tree}"); got != tree {
		t.Errorf("tree changed: %s -> %s", tree, got)
	}
	if got := git(t, r.wt, "rev-parse", "HEAD^"); got != parent {
		t.Errorf("parent changed: %s -> %s", parent, got)
	}
	if got := git(t, r.wt, "log", "-1", "--format=%an <%ae>"); got != author {
		t.Errorf("author changed: %s -> %s", author, got)
	}
	if st := git(t, r.wt, "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Errorf("the working tree is dirty: %s", st)
	}
	// 2 回目は、すでに印があるので何もしない。
	d2, _, code := runSkipCIMark(t, r, "--skip_ci", "true")
	if code != 0 || d2.Marked || r.headNow() != d.HeadSHA {
		t.Errorf("second run: code %d doc %+v", code, d2)
	}
}

// 印を付けるかが真でも、作業ブランチがまだ origin に無い（最初の push）なら付ける。ステージしてある変更は取り込まない。
func TestSkipCIMarkIgnoresStagedChangesAndMarksWhenTheBranchIsNotOnOrigin(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, false)
	writeFile(t, filepath.Join(r.wt, "staged.txt"), "x\n", 0o644)
	git(t, r.wt, "add", "staged.txt")
	if d, _, code := runSkipCIMark(t, r, "--skip_ci", "true"); code != 0 || !d.Marked {
		t.Fatalf("code %d doc %+v", code, d)
	}
	if files := git(t, r.wt, "show", "--name-only", "--format=", "HEAD"); strings.Contains(files, "staged.txt") {
		t.Errorf("the staged file was folded into the commit: %s", files)
	}
}

// 印を付けるかが偽のとき、先頭のコミットを変えない。（AC-853361c3）
func TestSkipCIMarkLeavesTheHeadAloneWhenTheDeclarationIsFalse(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, false)
	d, _, code := runSkipCIMark(t, r, "--skip_ci", "false")
	if code != 0 || d.Marked || r.headNow() != r.head || d.HeadSHA != r.head {
		t.Fatalf("code %d doc %+v head %s", code, d, r.headNow())
	}
}

// 印を付けるかが真でも、先頭がすでに origin の作業ブランチに在るとき、先頭のコミットを変えず、付けなかった理由を出力に残して進む。（AC-d001ee03）
func TestSkipCIMarkDoesNotRewriteAPushedHead(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, true)
	d, errOut, code := runSkipCIMark(t, r, "--skip_ci", "true")
	if code != 0 || d.Marked || r.headNow() != r.head {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
	if !strings.Contains(d.Reason, "push 済み") || !strings.Contains(errOut, "skip-ci-mark:") {
		t.Errorf("the reason is not left: %+v / %s", d, errOut)
	}
	if got := git(t, r.wt, "ls-remote", "origin", "refs/heads/feat"); !strings.HasPrefix(got, r.head) {
		t.Errorf("origin moved: %s", got)
	}
}

// 先頭が origin の作業ブランチの先の（まだ push していない）コミットなら、push 済みの親は変えずに先頭だけを書き換える。
func TestSkipCIMarkRewritesOnlyTheUnpushedCommitOnTopOfPushedOnes(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, true)
	writeFile(t, filepath.Join(r.wt, "more.txt"), "more\n", 0o644)
	git(t, r.wt, "add", ".")
	git(t, r.wt, "commit", "-q", "-m", "fix: more")
	before := r.headNow()
	d, _, code := runSkipCIMark(t, r, "--skip_ci", "true")
	if code != 0 || !d.Marked || d.HeadBefore != before {
		t.Fatalf("code %d doc %+v", code, d)
	}
	if got := git(t, r.wt, "rev-parse", "HEAD^"); got != r.head {
		t.Errorf("the pushed parent changed: %s, want %s", got, r.head)
	}
}

// 印を付けるかが真でも、先頭がマージのコミットのとき、先頭のコミットを変えずに進む。（AC-e01f3aa0）
func TestSkipCIMarkDoesNotRewriteAMergeCommit(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, true)
	other := filepath.Join(r.root, "other")
	git(t, r.root, "clone", "-q", r.origin, other)
	writeFile(t, filepath.Join(other, "base.txt"), "base moved\n", 0o644)
	git(t, other, "add", ".")
	git(t, other, "commit", "-q", "-m", "chore: base moves")
	git(t, other, "push", "-q", "origin", "HEAD:main")
	git(t, r.wt, "fetch", "-q", "origin")
	git(t, r.wt, "merge", "-q", "--no-ff", "-m", "Merge remote-tracking branch 'origin/main'", "origin/main")
	merged := r.headNow()
	d, errOut, code := runSkipCIMark(t, r, "--skip_ci", "true")
	if code != 0 || d.Marked || r.headNow() != merged || !strings.Contains(d.Reason, "マージ") {
		t.Fatalf("code %d doc %+v stderr %s", code, d, errOut)
	}
}

// 引数の誤りは非 0。リポジトリのフックが書き換えを拒んだときは、実行を止めず、先頭を変えずに理由を残す。
func TestSkipCIMarkRejectsBadArgumentsAndSurvivesARejectingHook(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, false)
	for _, args := range [][]string{{}, {"--skip_ci"}, {"--skip_ci", "yes"}, {"--other", "x"}} {
		if _, _, code := runSkipCIMark(t, r, args...); code != 2 {
			t.Errorf("args %v: exit %d, want 2", args, code)
		}
	}
	writeFile(t, filepath.Join(r.wt, ".git", "hooks", "commit-msg"), "#!/bin/sh\necho rejected >&2\nexit 1\n", 0o755)
	d, _, code := runSkipCIMark(t, r, "--skip_ci", "true")
	if code != 0 || d.Marked || r.headNow() != r.head || !strings.Contains(d.Reason, "失敗") {
		t.Fatalf("code %d doc %+v head %s", code, d, r.headNow())
	}
}

// 作業コミットの無い新しい作業ブランチ（先頭が宛先と同じ）は公開済みなので書き換えない。
func TestSkipCIMarkDoesNotRewriteAHeadThatIsAlreadyOnTheBase(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, false)
	git(t, r.wt, "reset", "-q", "--hard", "origin/main")
	before := r.headNow()
	d, _, code := runSkipCIMark(t, r, "--skip_ci", "true")
	if code != 0 || d.Marked || r.headNow() != before {
		t.Fatalf("code %d doc %+v", code, d)
	}
}

// 作業ブランチと同名のタグがあっても、push 済みの先頭を書き換えない。
func TestSkipCIMarkHandlesATagWithTheBranchName(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, true)
	git(t, r.wt, "tag", r.branch)
	d, _, code := runSkipCIMark(t, r, "--skip_ci", "true")
	if code != 0 || d.Marked || r.headNow() != r.head {
		t.Fatalf("code %d doc %+v", code, d)
	}
}

// フックがメッセージを書き換えて印が落ちたときは、元の先頭へ戻して印なしで進む。
func TestSkipCIMarkRevertsWhenAHookRewritesTheMessage(t *testing.T) {
	t.Parallel()
	r := newSkipCIRepo(t, false)
	writeFile(t, filepath.Join(r.wt, ".git", "hooks", "commit-msg"), "#!/bin/sh\necho 'other subject' > \"$1\"\n", 0o755)
	d, _, code := runSkipCIMark(t, r, "--skip_ci", "true")
	if code != 0 || d.Marked || r.headNow() != r.head {
		t.Fatalf("code %d doc %+v head %s", code, d, r.headNow())
	}
}
