package gitx

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (f *fixture) commit(t *testing.T, file, body, message string) string {
	t.Helper()
	write(t, filepath.Join(f.src, file), body)
	git(t, f.src, "add", "-A")
	git(t, f.src, "commit", "-qm", message)
	return git(t, f.src, "rev-parse", "HEAD")
}

func (f *fixture) reflected(t *testing.T, commit string) Reflection {
	t.Helper()
	must(t, f.g.Sync(ctx, f.repo))
	r, err := f.g.Reflected(ctx, "app", f.resolve(t, "main"), commit)
	must(t, err)
	if r.Basis == "" {
		t.Error("根拠がない")
	}
	return r
}

// 公開のときに履歴を変えても、内容の対応で反映済みを見分ける。決められないものは、どちらとも決めない。
func TestReflectedAcrossRewrittenHistory(t *testing.T) {
	const lines = "function first_line()\nfunction second_line()\nfunction third_line()\n"
	for _, c := range []struct {
		name, want string
		publish    func(t *testing.T, f *fixture, sub string)
	}{
		{"そのまま取り込んだ", StandHistory, func(t *testing.T, f *fixture, sub string) {
			git(t, f.src, "fetch", "-q", filepath.Join(f.root, "ws/repos/app.git"), sub)
			git(t, f.src, "merge", "-q", "--ff-only", "FETCH_HEAD")
		}},
		{"1 つのコミットにまとめた", StandContent, func(t *testing.T, f *fixture, _ string) { f.commit(t, "b.txt", lines, "まとめて公開") }},
		{"別の変更の後に積み直した", StandContent, func(t *testing.T, f *fixture, _ string) {
			f.commit(t, "other.txt", "other\n", "別の変更")
			f.commit(t, "b.txt", lines, "積み直して公開")
		}},
		{"公開した後で同じ場所が変わった", StandContent, func(t *testing.T, f *fixture, _ string) {
			f.commit(t, "b.txt", lines, "公開")
			f.commit(t, "b.txt", "function rewritten_body()\n", "公開後の変更")
		}},
		{"公開した後で取り消した", StandContent, func(t *testing.T, f *fixture, _ string) {
			f.commit(t, "b.txt", lines, "公開")
			git(t, f.src, "-c", "core.editor=true", "revert", "--no-edit", "HEAD")
		}},
		{"一部だけを公開した", StandUnsure, func(t *testing.T, f *fixture, _ string) {
			f.commit(t, "b.txt", "function first_line()\nfunction changed_line()\n", "手直しして公開")
		}},
		{"公開していない", StandAbsent, func(t *testing.T, f *fixture, _ string) { f.commit(t, "other.txt", "other\n", "別の変更") }},
		{"同じ場所の無関係な変更", StandAbsent, func(t *testing.T, f *fixture, _ string) {
			f.commit(t, "b.txt", "unrelated content here\n", "別の人の変更")
		}},
		{"履歴を作り直した", StandUnsure, func(t *testing.T, f *fixture, _ string) {
			git(t, f.src, "checkout", "-q", "--orphan", "fresh")
			git(t, f.src, "commit", "-qm", "作り直した最初のコミット")
			git(t, f.src, "branch", "-M", "fresh", "main")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := setup(t)
			sub := f.change(t, "I-1", f.resolve(t, "main"), "b.txt", lines)
			c.publish(t, f, sub)
			if r := f.reflected(t, sub); r.State != c.want {
				t.Errorf("%+v、期待 %s", r, c.want)
			}
			if f.resolve(t, "flywheel/I-1") != sub {
				t.Error("元の提出版が変わった")
			}
		})
	}
}

// 見分ける行の無い変更は、同じファイルが動いていたら推測で決めない。
func TestReflectedWithoutTellingLines(t *testing.T) {
	f := setup(t)
	sub := f.change(t, "I-1", f.resolve(t, "main"), "a.txt", "1\n2\n9\n")
	f.commit(t, "a.txt", "1\n2\n8\n", "同じ行の別の変更")
	if r := f.reflected(t, sub); r.State != StandUnsure || !slices.Contains(r.Files, "a.txt") {
		t.Errorf("%+v", r)
	}
}

// 元の版にもある行は、両方が加えていても対応の手がかりにしない。量が多くても、行ごとに調べ直さず短い時間で終わる。
// 決められない理由に、ソースの行は写さない。
func TestReflectedReadsTheBaseOnce(t *testing.T) {
	f := setup(t)
	var known, copied strings.Builder
	for n := range 5000 {
		fmt.Fprintf(&known, "if check_%05d() { return known_phrase }\n", n)
		fmt.Fprintf(&copied, "\treturn known_phrase }\n  if check_%05d() {\n", n) // 元の版では、長い行の一部
	}
	base := f.commit(t, "known.txt", known.String(), "元からある行")
	must(t, f.g.Sync(ctx, f.repo))
	sub := f.change(t, "I-1", base, "b.txt", copied.String()+"function first_line()\n")
	limited, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for _, c := range []struct{ line, want string }{{"function other_line()", StandAbsent}, {"function first_line()", StandUnsure}} {
		f.commit(t, "b.txt", "changed top line\n"+copied.String()+c.line+"\nchanged last line\n", "別の変更")
		must(t, f.g.Sync(ctx, f.repo))
		r, err := f.g.Reflected(limited, "app", f.resolve(t, "main"), sub)
		must(t, err)
		if r.State != c.want {
			t.Errorf("%s: %+v", c.line, r)
		}
		if strings.Contains(r.Basis, "first_line") || strings.Contains(r.Basis, "known_phrase") {
			t.Errorf("根拠にソースの行がある: %s", r.Basis)
		}
	}
}

// 履歴を変えて公開した成果の上に作った次の成果を、公開済みの分を重ねずに合わせる。
func TestJoinSkipsPublishedPart(t *testing.T) {
	f := setup(t)
	first := f.change(t, "I-1", f.resolve(t, "main"), "a.txt", "1\ntwo\n3\n")
	second := f.change(t, "I-2", first, "a.txt", "1\ntwo\nthree\n")
	f.commit(t, "a.txt", "1\ntwo\n3\n", "まとめて公開")
	f.commit(t, "a.txt", "1\ntwo points\n3\n", "公開後の変更")
	must(t, f.g.Sync(ctx, f.repo))
	head := f.resolve(t, "main")
	if _, c, err := f.g.Merge(ctx, "app", head, []string{second}, "m"); err != nil || c == nil {
		t.Fatalf("履歴だけで合わせると競合する題材のはず: %v %v", c, err)
	}
	got, c, err := f.g.Join(ctx, "app", first, head, second, "合わせる")
	must(t, err)
	if c != nil {
		// 隣り合う行の変更は競合とみなされる。公開後の変更を消して解いてはいけない
		if !slices.Contains(c.Files, "a.txt") {
			t.Fatalf("競合 = %+v", c)
		}
		return
	}
	if body := git(t, f.root, "--git-dir", f.g.BareDir("app"), "show", got+":a.txt"); body != "1\ntwo points\nthree" {
		t.Errorf("内容 = %q", body)
	}
	if again, _, err := f.g.Join(ctx, "app", first, got, second, "合わせる"); err != nil || again != got {
		t.Errorf("二重に合わせた: %s %v", again, err)
	}
}

func dirState(t *testing.T, dir string) string {
	t.Helper()
	out := ""
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out += p + info.Mode().String() + info.ModTime().Format(time.RFC3339Nano) + "\n"
		return nil
	}))
	return out
}

// 作業中の変更の競合を見込んでも、作業場所には何も書かない。
func TestForecastDoesNotTouchTheWorkplace(t *testing.T) {
	f := setup(t)
	base := f.resolve(t, "main")
	dir := filepath.Join(f.root, "ws/work/I-1/app")
	must(t, f.g.Checkout(ctx, "app", base, dir, "flywheel/work", false))
	write(t, filepath.Join(dir, "a.txt"), "1\nmine\n3\n")
	write(t, filepath.Join(dir, "new.txt"), "new\n")
	near := f.change(t, "I-2", base, "a.txt", "1\ntheirs\n3\n")
	far := f.change(t, "I-3", base, "c.txt", "c\n")
	before := dirState(t, dir)
	if files, err := f.g.Forecast(ctx, "app", base, dir, near); err != nil || !slices.Equal(files, []string{"a.txt"}) {
		t.Errorf("競合の見込み = %v %v", files, err)
	}
	if files, err := f.g.Forecast(ctx, "app", base, dir, far); err != nil || len(files) > 0 {
		t.Errorf("競合しない変更 = %v %v", files, err)
	}
	if dirState(t, dir) != before {
		t.Error("作業場所が変わった")
	}
	must(t, f.g.Offer(ctx, "app", near, dir, "latest"))
	if git(t, dir, "rev-parse", "flywheel/latest") != near {
		t.Error("最新の版が枝として渡っていない")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "1\nmine\n3\n" {
		t.Error("作業中のファイルが変わった")
	}
	if left, _ := filepath.Glob(filepath.Join(f.g.Root, ".forecast-*")); len(left) > 0 {
		t.Errorf("一時ファイルが残った: %v", left)
	}
}

// ---- 反映 ----

type landing struct {
	*fixture
	to           Target
	head, commit string
}

func landable(t *testing.T) *landing {
	t.Helper()
	f := setup(t)
	l := &landing{fixture: f, to: Target{Source: f.src, Branch: "main"}, head: f.resolve(t, "main")}
	v := f.change(t, "I-1", l.head, "b.txt", "b\n")
	var err error
	at := time.Unix(1_800_000_000, 0)
	l.commit, err = f.g.Snapshot(ctx, "app", v, l.head, "反映", at)
	must(t, err)
	if again, err := f.g.Snapshot(ctx, "app", v, l.head, "反映", at); err != nil || again != l.commit {
		t.Fatalf("同じ入力から違うコミットができた: %s %s %v", l.commit, again, err)
	}
	return l
}

func (l *landing) land() error { return l.g.Land(ctx, "app", l.to, l.head, l.commit) }

func (l *landing) tipIs(t *testing.T, want string) {
	t.Helper()
	if got := git(t, l.src, "rev-parse", "main"); got != want {
		t.Errorf("枝の先頭 = %s、期待 %s", got, want)
	}
}

// 開かれている枝は、作業ツリーと一緒に進む。もう一度呼んでも同じ結果で、ほかの名前とリモートには何も書かない。
func TestLandOnce(t *testing.T) {
	l := landable(t)
	remote := filepath.Join(l.root, "remote.git")
	git(t, l.root, "init", "-q", "--bare", "-b", "main", remote)
	git(t, l.src, "remote", "add", "origin", remote)
	git(t, l.src, "push", "-q", "origin", "main")
	hook := filepath.Join(l.src, ".git/hooks/post-merge")
	write(t, hook, "#!/bin/sh\ntouch \"$(git rev-parse --show-toplevel)/HOOK\"\n")
	must(t, os.Chmod(hook, 0o755))
	for range 2 {
		must(t, l.land())
	}
	l.tipIs(t, l.commit)
	if s := git(t, l.src, "status", "--porcelain"); s != "" {
		t.Errorf("作業ツリーが枝と違う: %s", s)
	}
	if b, _ := os.ReadFile(filepath.Join(l.src, "b.txt")); string(b) != "b\n" {
		t.Error("作業ツリーに成果がない")
	}
	if git(t, l.src, "rev-list", "--count", l.head+"..main") != "1" {
		t.Error("コミットが 1 つではない")
	}
	if git(t, remote, "rev-parse", "main") != l.head || git(t, l.src, "rev-parse", "origin/main") != l.head {
		t.Error("リモートに書いた")
	}
	if refs := git(t, l.src, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main\nrefs/remotes/origin/main" {
		t.Errorf("名前が増えた: %s", refs)
	}
}

func TestLandWhereTheBranchIsNotOpen(t *testing.T) {
	l := landable(t)
	git(t, l.src, "checkout", "-q", "-b", "mine")
	write(t, filepath.Join(l.src, "a.txt"), "作業中\n") // 別の枝での作業は妨げない
	must(t, l.land())
	l.tipIs(t, l.commit)
	if s := git(t, l.src, "status", "--porcelain"); s != "M a.txt" {
		t.Errorf("作業ツリー = %q", s)
	}
}

// 利用者の作業があるときや、枝が動いたときは、理由を返して何も変えない。
func TestLandHolds(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		do           func(t *testing.T, l *landing)
	}{
		{"未コミットの変更", "未コミット", func(t *testing.T, l *landing) { write(t, filepath.Join(l.src, "a.txt"), "x\n") }},
		{"追跡していないファイル", "未コミット", func(t *testing.T, l *landing) { write(t, filepath.Join(l.src, "memo.txt"), "x\n") }},
		{"加えただけの変更", "未コミット", func(t *testing.T, l *landing) {
			write(t, filepath.Join(l.src, "a.txt"), "x\n")
			git(t, l.src, "add", "a.txt")
		}},
		{"除外したファイルと重なる", "b.txt", func(t *testing.T, l *landing) { l.ignored(t, "b.txt", "b.txt") }},
		{"除外したディレクトリと重なる", "b.txt", func(t *testing.T, l *landing) { l.ignored(t, "*.log", "b.txt/x.log") }},
		{"変更を隠したファイルと重なる", "a.txt", func(t *testing.T, l *landing) {
			v := l.change(t, "I-2", l.commit, "a.txt", "changed\n")
			var err error
			l.commit, err = l.g.Snapshot(ctx, "app", v, l.head, "反映", time.Unix(1_800_000_000, 0))
			must(t, err)
			git(t, l.src, "update-index", "--assume-unchanged", "a.txt")
			write(t, filepath.Join(l.src, "a.txt"), "mine\n")
		}},
		{"枝が進んだ", "進みました", func(t *testing.T, l *landing) { l.head2(t) }},
		{"マージの途中", "マージ", func(t *testing.T, l *landing) {
			write(t, filepath.Join(l.src, ".git/MERGE_HEAD"), l.head+"\n")
		}},
		{"索引を使用中", "別の Git", func(t *testing.T, l *landing) { write(t, filepath.Join(l.src, ".git/index.lock"), "") }},
		{"リベースの途中", "リベース", func(t *testing.T, l *landing) {
			git(t, l.src, "checkout", "-q", "--detach")
			write(t, filepath.Join(l.src, ".git/rebase-merge/head-name"), "refs/heads/main\n")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := landable(t)
			c.do(t, l)
			tip := git(t, l.src, "rev-parse", "main")
			files, index := dirState(t, l.src), git(t, l.src, "ls-files", "--stage")
			err := l.land()
			var h *Held
			if !asHeld(err, &h) || !strings.Contains(h.Reason, c.reason) {
				t.Fatalf("err = %v", err)
			}
			l.tipIs(t, tip)
			if after := dirState(t, l.src); withoutGit(after) != withoutGit(files) || git(t, l.src, "ls-files", "--stage") != index {
				t.Error("作業ツリーか索引が変わった")
			}
		})
	}
}

func (l *landing) ignored(t *testing.T, pattern, file string) {
	write(t, filepath.Join(l.src, ".git/info/exclude"), pattern+"\n")
	write(t, filepath.Join(l.src, file), "利用者のデータ\n")
}

// 除外したファイルがあっても、重ならなければ反映を止めず、そのファイルには触れない。重なるものは、片付けると続きから進む。
func TestLandBesideIgnoredFiles(t *testing.T) {
	l := landable(t)
	l.ignored(t, "*.log\nb.txt", "run.log")
	write(t, filepath.Join(l.src, "b.txt"), "利用者のデータ\n")
	var h *Held
	if err := l.land(); !asHeld(err, &h) {
		t.Fatalf("err = %v", err)
	}
	must(t, os.Remove(filepath.Join(l.src, "b.txt")))
	must(t, l.land())
	l.tipIs(t, l.commit)
	if b, _ := os.ReadFile(filepath.Join(l.src, "run.log")); string(b) != "利用者のデータ\n" {
		t.Error("無関係なファイルが変わった")
	}
}

func (l *landing) head2(t *testing.T) string {
	return l.fixture.commit(t, "c.txt", "c\n", "外からの変更")
}

func asHeld(err error, h **Held) bool {
	x, ok := err.(*Held) //nolint:errorlint // 直接返す約束
	*h = x
	return ok
}

func withoutGit(s string) string {
	var out []string
	for l := range strings.Lines(s) {
		if !strings.Contains(l, ".git") && !strings.Contains(l, "/user/appd") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "")
}

// 作業ツリーだけが進み、枝が進む前に落ちた跡から、続きだけを行う。利用者の新しい変更があれば続けない。
func TestLandResumesAfterCrash(t *testing.T) {
	crash := func(t *testing.T) *landing {
		l := landable(t)
		git(t, l.src, "fetch", "-q", "--no-write-fetch-head", filepath.Join(l.g.Root, "app.git"), l.commit)
		git(t, l.src, "read-tree", "-m", "-u", "HEAD", l.commit)
		l.tipIs(t, l.head)
		return l
	}
	l := crash(t)
	must(t, l.land())
	l.tipIs(t, l.commit)
	if s := git(t, l.src, "status", "--porcelain"); s != "" {
		t.Errorf("作業ツリーが枝と違う: %s", s)
	}
	l = crash(t)
	write(t, filepath.Join(l.src, "a.txt"), "落ちた後の変更\n")
	var h *Held
	if err := l.land(); !asHeld(err, &h) {
		t.Fatalf("err = %v", err)
	}
	l.tipIs(t, l.head)
}

// 用意したコミット以外、許可していない枝、リモートの形の宛先には書かない。
func TestLandRefusesOthers(t *testing.T) {
	l := landable(t)
	if err := l.g.Land(ctx, "app", l.to, l.commit, l.head); err == nil {
		t.Error("親の違うコミットを反映した")
	}
	for _, to := range []Target{{l.src, "none"}, {l.src, "refs/heads/main"}, {l.src, "--all"}, {"https://example.invalid/x.git", "main"}, {filepath.Join(l.root, "none"), "main"}} {
		if err := l.g.Land(ctx, "app", to, l.head, l.commit); err == nil {
			t.Errorf("%+v に反映した", to)
		}
	}
	git(t, l.src, "symbolic-ref", "refs/heads/alias", "refs/heads/main")
	if err := l.g.Land(ctx, "app", Target{l.src, "alias"}, l.head, l.commit); err == nil {
		t.Error("別名の枝に反映した")
	}
	l.tipIs(t, l.head)
}
