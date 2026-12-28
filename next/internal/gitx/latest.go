package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// 継続的な統合に使う、控えの中の操作。元のリポジトリには書かない。

// 提出版が、ある先頭に反映済みかの区別。
const (
	StandHistory = "history" // 履歴に含まれている
	StandContent = "content" // 履歴は違うが、内容の対応を確かめた
	StandAbsent  = "absent"  // 反映されていない
	StandUnsure  = "unsure"  // 似た変更があり、反映済みか決められない
)

// Reflection は、提出版と先頭の対応と、その根拠。
type Reflection struct {
	State  string   `json:"state"`
	Commit string   `json:"commit,omitempty"` // 対応を確かめた公開側のコミット
	Basis  string   `json:"basis"`
	Files  []string `json:"files,omitempty"` // 決められなかったとき、内容の違うファイル
}

const maxCompared = 200 // 対応を探す、公開側のコミットの数

// Reflected は、commit の変更が head に反映済みかを、履歴だけでなく内容でも調べる。
// 公開のときにスカッシュやリベースでコミットが変わっても、同じ変更を重ねて適用しないために使う。
// 一部だけ似た変更があるときは、反映済みとも未反映とも決めない。
func (g *Git) Reflected(ctx context.Context, repo, head, commit string) (Reflection, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return Reflection{}, err
	}
	defer unlock()
	bare := g.BareDir(repo)
	if in, err := g.isAncestor(ctx, bare, commit, head); err != nil {
		return Reflection{}, err
	} else if in {
		return Reflection{State: StandHistory, Commit: commit, Basis: "元の枝の履歴に、この版が含まれています"}, nil
	}
	out, err := g.git(ctx, bare, nil, "merge-base", head, commit)
	if exitCode(err) == 1 {
		return Reflection{State: StandUnsure, Basis: "元の枝と共通の履歴がなく、対応を確かめられません"}, nil
	} else if err != nil {
		return Reflection{}, err
	}
	base := strings.TrimSpace(string(out))
	files, err := g.names(ctx, bare, base, commit)
	if err != nil {
		return Reflection{}, err
	}
	if len(files) == 0 {
		return Reflection{State: StandContent, Commit: head, Basis: "この版が加える変更はありません"}, nil
	}
	if in, err := g.holds(ctx, bare, head, commit); err != nil {
		return Reflection{}, err
	} else if in {
		return Reflection{State: StandContent, Commit: head, Basis: "この版を元の枝に合わせても内容が変わらず、すべての変更が入っています"}, nil
	}
	// 反映した後に別の変更が重なっていても分かるように、公開側の途中の版とも比べる。
	raw, err := g.git(ctx, bare, nil, append([]string{"rev-list", "--topo-order", "--max-count=" + strconv.Itoa(maxCompared), base + ".." + head, "--"}, literal(files)...)...)
	if err != nil {
		return Reflection{}, err
	}
	for _, x := range strings.Fields(string(raw)) {
		if in, err := g.holds(ctx, bare, x, commit); err != nil {
			return Reflection{}, err
		} else if in {
			return Reflection{State: StandContent, Commit: x, Basis: "元の枝の途中の版 " + x[:min(len(x), 10)] + " に、すべての変更が入っています。その後の変更は、元の枝で加わったものです"}, nil
		}
	}
	touched := len(strings.Fields(string(raw))) > 0
	if !touched {
		return Reflection{State: StandAbsent, Basis: "元の枝では、この版が変えたファイルが変わっていません"}, nil
	}
	same, known, err := g.shared(ctx, bare, base, head, commit)
	if err != nil {
		return Reflection{}, err
	}
	if !known {
		return Reflection{State: StandUnsure, Files: files, Basis: "元の枝でも同じファイルが変わっていますが、この版の変更には見分ける手がかりになる行がなく、対応を決められません"}, nil
	}
	if same { // 根拠に、ソースの行は書かない
		return Reflection{State: StandUnsure, Files: files, Basis: "元の枝の " + head[:min(len(head), 10)] + " に、この版と同じ変更が一部ありますが、全体は一致しません。内容を変えて反映したのか、一部だけ同じなのかを決められません"}, nil
	}
	return Reflection{State: StandAbsent, Basis: "元の枝の履歴にも内容にも、この版の変更は見つかりません"}, nil
}

// literal は、名前に含まれる記号をパスの指定として読ませない。
func literal(files []string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = ":(literal)" + f
	}
	return out
}

func (g *Git) names(ctx context.Context, bare, a, b string) ([]string, error) {
	out, err := g.git(ctx, bare, nil, "diff", "--name-only", "-z", "--no-renames", "--end-of-options", a, b, "--")
	return splitZ(out), err
}

func (g *Git) tree(ctx context.Context, bare, commit string) (string, error) {
	out, err := g.git(ctx, bare, nil, "rev-parse", "--verify", "--end-of-options", commit+"^{tree}")
	return strings.TrimSpace(string(out)), err
}

// holds は、head に commit を合わせても内容が変わらないか。
func (g *Git) holds(ctx context.Context, bare, head, commit string) (bool, error) {
	tree, c, err := g.mergeTree(ctx, bare, "", head, commit)
	if err != nil || c != nil {
		return false, err
	}
	have, err := g.tree(ctx, bare, head)
	return have == tree, err
}

// mergeTree は 2 つの版を合わせた tree。base を指定すると、それを共通の版とみなす。
func (g *Git) mergeTree(ctx context.Context, bare, base, ours, theirs string) (string, *Conflict, error) {
	args := []string{"merge-tree", "--write-tree", "-z", "--name-only", "--no-messages", "--allow-unrelated-histories"}
	if base != "" {
		args = append(args, "--merge-base="+base)
	}
	out, err := g.git(ctx, bare, nil, append(args, ours, theirs)...)
	fields := splitZ(out)
	if exitCode(err) == 1 {
		if len(fields) > 0 {
			fields = fields[1:] // 先頭は途中の tree
		}
		return "", &Conflict{Commit: theirs, Files: slices.Compact(fields)}, nil
	}
	if err != nil {
		return "", nil, err
	}
	if len(fields) == 0 {
		return "", nil, errors.New("git merge-tree が結果を返しませんでした")
	}
	return fields[0], nil, nil
}

// shared は、base からの両方の変更に、特徴のある同じ行が現れるか。元の版にもある決まり文句は数えない。
// 見分けられる行が commit に 1 つも無ければ known は false。
func (g *Git) shared(ctx context.Context, bare, base, head, commit string) (same, known bool, err error) {
	added, removed, err := g.changed(ctx, bare, base, commit)
	if err != nil {
		return false, false, err
	}
	theirAdded, theirRemoved, err := g.changed(ctx, bare, base, head)
	if err != nil {
		return false, false, err
	}
	if len(added) == 0 { // 消しただけの変更
		for l := range removed {
			same = same || theirRemoved[l]
		}
		return same, len(removed) > 0, nil
	}
	for l := range added { // 動かしただけの行は、どちらの変更にも偶然現れる
		if !theirAdded[l] || removed[l] {
			delete(added, l)
		}
	}
	if len(added) == 0 {
		return false, true, nil
	}
	same, err = g.novel(ctx, bare, base, added)
	return same, true, err
}

// novel は、lines のどれかが、版 at のどのファイルにも無いか。行ごとに git を動かさず、内容を 1 度だけ読む。1 つ見つかれば十分なので、そこでやめる。
func (g *Git) novel(ctx context.Context, bare, at string, lines map[string]bool) (bool, error) {
	out, err := g.git(ctx, bare, nil, "grep", "-I", "-h", "--no-color", "--no-line-number", "--no-column", "-e", "", at, "--")
	if err != nil && exitCode(err) != 1 {
		return false, err
	}
	text := string(out)
	for l := range strings.Lines(text) {
		delete(lines, strings.TrimSpace(l))
	}
	for l := range lines { // 行の一部としてだけ現れるもの
		if !strings.Contains(text, l) {
			return true, nil
		}
	}
	return false, nil
}

// changed は、2 つの版の間で増えた行と減った行のうち、手がかりになるもの。
func (g *Git) changed(ctx context.Context, bare, from, to string) (added, removed map[string]bool, err error) {
	out, err := g.git(ctx, bare, nil, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--unified=0", "--end-of-options", from, to, "--")
	if err != nil {
		return nil, nil, err
	}
	added, removed = map[string]bool{}, map[string]bool{}
	body := false // ファイルの見出しではなく、変更の中にいるか
	for l := range strings.Lines(string(out)) {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			body = false
		case strings.HasPrefix(l, "@@"):
			body = true
		case body && len(l) > 0:
			if s := strings.TrimSpace(l[1:]); !telling(s) {
				continue
			} else if l[0] == '+' {
				added[s] = true
			} else if l[0] == '-' {
				removed[s] = true
			}
		}
	}
	return added, removed, nil
}

// telling は、変更の対応を見分ける手がかりになる行か。
func telling(s string) bool {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n >= 8
}

// Join は ours に theirs を合わせたコミットを作る。base を指定すると、それを共通の版とみなす。
// 履歴を書き換えて反映した成果を、もう一度適用しないために使う。theirs がすでに入っていれば ours を返す。
// base が空で共通の履歴も無ければ、両方のファイルを残し、内容の違うファイルを競合とする。
func (g *Git) Join(ctx context.Context, repo, base, ours, theirs, message string) (string, *Conflict, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return "", nil, err
	}
	defer unlock()
	bare := g.BareDir(repo)
	if in, err := g.isAncestor(ctx, bare, theirs, ours); err != nil || in {
		return ours, nil, err
	}
	tree, c, err := g.mergeTree(ctx, bare, base, ours, theirs)
	if err != nil || c != nil {
		return "", c, err
	}
	made, err := g.git(ctx, bare, strings.NewReader(message), "commit-tree", tree, "-p", ours, "-p", theirs)
	return strings.TrimSpace(string(made)), nil, err
}

// Related は、2 つの版に共通の履歴があるか。
func (g *Git) Related(ctx context.Context, repo, a, b string) (bool, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return false, err
	}
	defer unlock()
	if _, err := g.git(ctx, g.BareDir(repo), nil, "merge-base", a, b); exitCode(err) == 1 {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}

// SameTree は、2 つの版の内容が同じか。
func (g *Git) SameTree(ctx context.Context, repo, a, b string) (bool, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return false, err
	}
	defer unlock()
	x, err := g.tree(ctx, g.BareDir(repo), a)
	if err != nil {
		return false, err
	}
	y, err := g.tree(ctx, g.BareDir(repo), b)
	return x == y, err
}

// Snapshot は、tree の内容を持ち、parent だけを親にするコミットを作る。at が同じなら同じコミットになる。
func (g *Git) Snapshot(ctx context.Context, repo, commit, parent, message string, at time.Time) (string, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return "", err
	}
	defer unlock()
	bare := g.BareDir(repo)
	tree, err := g.tree(ctx, bare, commit)
	if err != nil {
		return "", err
	}
	name, email := g.identity(ctx)
	when := strconv.FormatInt(at.Unix(), 10) + " +0000"
	env := append(baseEnv(), "GIT_DIR="+bare, "GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL="+email, "GIT_COMMITTER_NAME="+name, "GIT_COMMITTER_EMAIL="+email,
		"GIT_AUTHOR_DATE="+when, "GIT_COMMITTER_DATE="+when)
	out, err := g.exec(ctx, g.Root, env, strings.NewReader(message), "commit-tree", tree, "-p", parent)
	return strings.TrimSpace(string(out)), err
}

// Churn は、2 つの版の間で変わったファイルと行の数。
func (g *Git) Churn(ctx context.Context, repo, a, b string) (files, lines int, err error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return 0, 0, err
	}
	defer unlock()
	out, err := g.git(ctx, g.BareDir(repo), nil, "diff", "--numstat", "-z", "--no-renames", "--end-of-options", a, b, "--")
	if err != nil {
		return 0, 0, err
	}
	for _, l := range splitZ(out) {
		f := strings.SplitN(l, "\t", 3)
		if len(f) != 3 {
			continue
		}
		files++
		for _, n := range f[:2] { // 文字でないファイルは - になる
			if n, err := strconv.Atoi(n); err == nil {
				lines += n
			}
		}
	}
	return files, lines, nil
}

// Forecast は、作業中の dir の内容を latest に合わせると競合しそうなファイルを返す。
// 作業領域には何も書かない。索引もオブジェクトも控えの側に作る。
func (g *Git) Forecast(ctx context.Context, repo, base, dir, latest string) ([]string, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return nil, err
	}
	defer unlock()
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if info, err := os.Lstat(abs); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("作業領域 %s がディレクトリではありません", dir)
	}
	bare := g.bareAbs(repo)
	tmp, err := os.MkdirTemp(g.Root, ".forecast-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	excludes := filepath.Join(tmp, "excludes")
	if err := os.WriteFile(excludes, []byte(junk), 0o600); err != nil {
		return nil, err
	}
	name, email := g.identity(ctx)
	env := append(baseEnv(), "GIT_DIR="+bare, "GIT_WORK_TREE="+abs, "GIT_INDEX_FILE="+filepath.Join(tmp, "index"),
		"GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL="+email, "GIT_COMMITTER_NAME="+name, "GIT_COMMITTER_EMAIL="+email)
	run := func(args ...string) (string, error) {
		out, err := g.exec(ctx, abs, env, nil, append([]string{"-c", "core.bare=false", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.excludesFile=" + excludes}, args...)...)
		return strings.TrimSpace(string(out)), err
	}
	if _, err := run("read-tree", base); err != nil {
		return nil, err
	}
	if _, err := run("add", "--all", "--ignore-errors", "."); err != nil {
		return nil, err // 書きかけのファイルが消えたなど。次の確認でやり直す
	}
	tree, err := run("write-tree")
	if err != nil {
		return nil, err
	}
	made, err := g.git(ctx, bare, strings.NewReader("作業中の写し"), "commit-tree", tree, "-p", base)
	if err != nil {
		return nil, err
	}
	_, c, err := g.mergeTree(ctx, bare, "", latest, strings.TrimSpace(string(made)))
	if err != nil || c == nil {
		return nil, err
	}
	return c.Files, nil
}

// Offer は、控えの commit を、作業領域の枝 flywheel/<name> として渡す。作業中のファイルと今の枝は変えない。
// 作業領域を使うプロセスが動いていない間に呼ぶ。
func (g *Git) Offer(ctx context.Context, repo, commit, dir, name string) error {
	branch := "flywheel/" + name
	if err := g.checkBranch(ctx, branch); err != nil {
		return err
	}
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	defer unlock()
	_, err = g.work(ctx, dir, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", g.bareAbs(repo), "+"+commit+":refs/heads/"+branch)
	return err
}

// Pinned は、Pin で付けた名前のコミット。無ければ空。
func (g *Git) Pinned(ctx context.Context, repo, name string) (string, error) {
	unlock, err := g.lock(ctx, repo, syscall.LOCK_SH)
	if err != nil {
		return "", err
	}
	defer unlock()
	out, err := g.git(ctx, g.BareDir(repo), nil, "rev-parse", "--verify", "--quiet", "refs/flywheel/"+name+"^{commit}")
	if exitCode(err) == 1 {
		return "", nil
	}
	return strings.TrimSpace(string(out)), err
}
