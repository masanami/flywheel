package gitx

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ここだけが、元のリポジトリに書く。許可したリポジトリの、許可したローカルの枝を、用意したコミットへ 1 つだけ進める。
// 枝の作成、強制の付け替え、リモートへの操作は置かない。

// Held は、反映を保留する理由。利用者の作業は変えていない。
type Held struct{ Reason string }

func (h *Held) Error() string { return h.Reason }

func held(f string, a ...any) error { return &Held{fmt.Sprintf(f, a...)} }

// Target は反映先。Source はローカルのリポジトリの絶対パス。
type Target struct{ Source, Branch string }

func (t Target) ref() string { return "refs/heads/" + t.Branch }

// source は、反映先のリポジトリで git を動かす。フックは動かさない。
func (g *Git) source(ctx context.Context, dir string, args ...string) (string, error) {
	env := append(baseEnv(), "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	out, err := g.exec(ctx, dir, env, nil, append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}, args...)...)
	return strings.TrimSuffix(string(out), "\n"), err
}

// CheckTarget は、自動反映の対象にできるローカルの枝かを確かめる。何も書かない。
func (g *Git) CheckTarget(ctx context.Context, t Target) error {
	if !filepath.IsAbs(t.Source) {
		return fmt.Errorf("自動反映は、このコンピューターの中のリポジトリにだけ使えます: %s", t.Source)
	}
	if st, err := os.Stat(t.Source); err != nil || !st.IsDir() {
		return fmt.Errorf("反映先のリポジトリ %s を開けません", t.Source)
	}
	if strings.HasPrefix(t.Branch, "-") || strings.HasPrefix(t.Branch, "refs/") {
		return fmt.Errorf("反映先の枝の名前 %q は使えません", t.Branch)
	}
	if err := g.checkBranch(ctx, t.Branch); err != nil {
		return err
	}
	if _, err := g.tip(ctx, t); err != nil {
		return err
	}
	return nil
}

// tip は、反映先の枝のいまのコミット。
func (g *Git) tip(ctx context.Context, t Target) (string, error) {
	out, err := g.source(ctx, t.Source, "rev-parse", "--verify", "--quiet", t.ref()+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("反映先 %s にローカルの枝 %s がありません", t.Source, t.Branch)
	}
	if name, err := g.source(ctx, t.Source, "symbolic-ref", "--quiet", t.ref()); err == nil {
		return "", held("枝 %s は、別の枝 %s を指す別名です。許可した枝だけに書くため、反映しません", t.Branch, name)
	}
	return strings.TrimSpace(out), nil
}

// Tip は、反映先の枝のいまのコミット。
func (g *Git) Tip(ctx context.Context, t Target) (string, error) { return g.tip(ctx, t) }

// Land は、枝を expect から commit へ進める。commit は控えにあり、親は expect だけ。
// 枝が開かれている作業ツリーに未保存の変更か途中の操作があれば、何も変えずに Held を返す。
// 途中で落ちた後にもう一度呼んでも、結果は同じになる。
func (g *Git) Land(ctx context.Context, repo string, t Target, expect, commit string) error {
	if err := g.CheckTarget(ctx, t); err != nil {
		return err
	}
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	defer unlock()
	parents, err := g.git(ctx, g.BareDir(repo), nil, "rev-list", "--parents", "--max-count=1", commit)
	if err != nil {
		return err
	}
	if f := strings.Fields(string(parents)); len(f) != 2 || f[0] != commit || f[1] != expect {
		return fmt.Errorf("反映するコミット %.12s の親が、反映先の先頭 %.12s と一致しません", commit, expect)
	}
	now, err := g.tip(ctx, t)
	if err != nil {
		return err
	}
	if now == commit {
		return nil // 前の呼び出しで終わっている
	}
	if now != expect {
		return held("反映先の枝 %s が、検証した後に進みました", t.Branch)
	}
	place, err := g.checkedOut(ctx, t)
	if err != nil {
		return err
	}
	if place != "" { // 書く前に確かめ、取り込んだ後でも確かめ直す
		if err := g.clean(ctx, place, commit); err != nil {
			return err
		}
	}
	// オブジェクトだけを渡す。名前（ref）は作らない。
	if _, err := g.source(ctx, t.Source, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", g.bareAbs(repo), commit); err != nil {
		return err
	}
	if place == "" {
		if _, err := g.source(ctx, t.Source, "update-ref", "-m", "flywheel: 検証済みの版を反映", t.ref(), commit, expect); err != nil {
			return heldIfMoved(ctx, g, t, expect, err)
		}
		return nil
	}
	if at, err := g.checkedOut(ctx, t); err != nil {
		return err
	} else if at != place {
		return held("反映の間に、枝 %s を開いている場所が変わりました", t.Branch)
	}
	// 枝が開かれている場所では、作業ツリーと枝を git 自身に一緒に進めさせる。
	// 早送りだけを許し、除外の指定で status に出ないファイルも守らせる。重なるなら、git が何も変えずに断る。
	if done, err := g.applied(ctx, place, commit); err != nil {
		return err
	} else if done { // 前の呼び出しが、作業ツリーを進めた後、枝を進める前に終わった
		if _, err := g.source(ctx, place, "update-ref", "-m", "flywheel: 検証済みの版を反映", t.ref(), commit, expect); err != nil {
			return heldIfMoved(ctx, g, t, expect, err)
		}
		return nil
	}
	if _, err := g.source(ctx, place, "-c", "merge.autoStash=false", "-c", "merge.verifySignatures=false", "-c", "submodule.recurse=false", "merge", "--ff-only", "--quiet", "--no-autostash", "--no-overwrite-ignore", commit); err != nil {
		var x *Error
		if errors.As(err, &x) && exitCode(err) > 0 {
			if file := overlap(x.Stderr); file != "" {
				return held("枝 %s を開いている作業ツリーの %s が、反映する版のファイルと重なるため、反映を待っています。Git が無視するファイルも上書きしません。移すか片付けると続きます", t.Branch, file)
			}
			return held("枝 %s を開いている作業ツリーで、git が反映を断りました: %s", t.Branch, firstLine(x.Stderr))
		}
		return err
	}
	if now, err = g.tip(ctx, t); err != nil {
		return err
	} else if now != commit {
		return fmt.Errorf("反映した後の枝 %s が、用意したコミットと一致しません", t.Branch)
	}
	return nil
}

func heldIfMoved(ctx context.Context, g *Git, t Target, expect string, err error) error {
	if now, terr := g.tip(ctx, t); terr == nil && now != expect {
		return held("反映先の枝 %s が、反映の間に進みました", t.Branch)
	}
	return err
}

// overlap は、git が断った理由から、重なったファイルの名前を取り出す。無ければ空。
func overlap(stderr string) string {
	for l := range strings.Lines(stderr) {
		if strings.HasPrefix(l, "\t") {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// checkedOut は、枝を開いている作業ツリーの場所。無ければ空。途中の操作が枝を使っていれば Held を返す。
func (g *Git) checkedOut(ctx context.Context, t Target) (string, error) {
	out, err := g.source(ctx, t.Source, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	place := ""
	for _, block := range strings.Split(out, "\x00\x00") {
		dir, branch, bare := "", "", false
		for _, l := range strings.Split(strings.Trim(block, "\x00"), "\x00") {
			k, v, _ := strings.Cut(l, " ")
			switch k {
			case "worktree":
				dir = v
			case "branch":
				branch = v
			case "bare":
				bare = true
			}
		}
		if dir == "" || bare {
			continue
		}
		if _, err := os.Stat(dir); err != nil {
			if branch == t.ref() {
				return "", held("枝 %s を開いている作業ツリー %s が見つかりません", t.Branch, dir)
			}
			continue
		}
		gd, err := g.source(ctx, dir, "rev-parse", "--absolute-git-dir")
		if err != nil {
			return "", err
		}
		for _, p := range []string{"rebase-merge/head-name", "rebase-apply/head-name"} { // リベースの間、枝は開かれていないように見える
			if b, err := os.ReadFile(filepath.Join(gd, p)); err == nil && strings.TrimSpace(string(b)) == t.ref() {
				return "", held("枝 %s のリベースが途中です。終わるまで反映を待ちます", t.Branch)
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
		}
		if branch != t.ref() {
			continue
		}
		if place != "" {
			return "", held("枝 %s が複数の作業ツリーで開かれています", t.Branch)
		}
		place = dir
		for _, p := range [][2]string{{"MERGE_HEAD", "マージ"}, {"CHERRY_PICK_HEAD", "チェリーピック"}, {"REVERT_HEAD", "取り消し"}, {"BISECT_LOG", "二分探索"}, {"rebase-merge", "リベース"}, {"rebase-apply", "リベース"}, {"index.lock", "別の Git の操作"}} {
			if _, err := os.Lstat(filepath.Join(gd, p[0])); err == nil {
				return "", held("枝 %s で%sが途中です。終わるまで反映を待ちます", t.Branch, p[1])
			}
		}
	}
	return place, nil
}

// clean は、作業ツリーに未保存の変更が無いことを確かめる。前の反映が作業ツリーだけを進めて終わった跡は、変更とみなさない。
func (g *Git) clean(ctx context.Context, place, commit string) error {
	out, err := g.source(ctx, place, "status", "--porcelain", "-z", "--untracked-files=all", "--no-renames", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	files := splitZ([]byte(out))
	if len(files) == 0 {
		return nil
	}
	if done, err := g.applied(ctx, place, commit); err != nil {
		return err
	} else if done {
		return nil
	}
	return held("未コミットの変更が %d 件あるため、反映を待っています（例: %s）。コミットするか片付けると続きます", len(files), strings.TrimSpace(files[0][min(len(files[0]), 3):]))
}

// applied は、作業ツリーと索引がすでに commit の内容で、枝だけが進んでいないか。
func (g *Git) applied(ctx context.Context, place, commit string) (bool, error) {
	if _, err := g.source(ctx, place, "cat-file", "-e", commit+"^{commit}"); err != nil {
		return false, nil // まだ渡していない
	}
	if head, err := g.source(ctx, place, "rev-parse", "HEAD"); err != nil || strings.TrimSpace(head) == commit {
		return false, err
	}
	if _, err := g.source(ctx, place, "diff", "--quiet", "--cached", "--no-ext-diff", commit, "--"); exitCode(err) == 1 {
		return false, nil
	} else if err != nil {
		return false, err
	}
	out, err := g.source(ctx, place, "status", "--porcelain", "-z", "--untracked-files=all", "--no-renames", "--ignore-submodules=none")
	if err != nil {
		return false, err
	}
	for _, f := range splitZ([]byte(out)) { // 1 文字目が索引、2 文字目が作業ツリー。作業ツリーに未保存の変更があれば続けない
		if len(f) > 2 && f[1] != ' ' && f[2] == ' ' {
			return false, nil
		}
	}
	return true, nil
}
