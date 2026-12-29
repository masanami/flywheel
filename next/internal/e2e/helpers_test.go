package e2e

import (
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/view"
)

func TestMain(m *testing.M) { Main(m) }

// このパッケージの試験で使う短い名前。中身は kit.go にあり、ここには処理を足さない。

type (
	app      = App
	h        = H
	result   = Result
	state    = State
	detail   = Detail
	stubCall = StubCall
)

func start(t *testing.T, args ...string) *app               { t.Helper(); return Start(t, args...) }
func git(t *testing.T, dir string, args ...string) string   { t.Helper(); return Git(t, dir, args...) }
func (a *app) do(body h) result                             { a.t.Helper(); return a.Do(body) }
func (a *app) refused(body h, code int) string              { a.t.Helper(); return a.Refused(body, code) }
func (a *app) state() state                                 { a.t.Helper(); return a.State() }
func (a *app) until(what string, ok func(state) bool) state { a.t.Helper(); return a.Until(what, ok) }
func (a *app) done(issue string) state                      { a.t.Helper(); return a.Done(issue) }
func (a *app) detail(run string) detail                     { a.t.Helper(); return a.Detail(run) }
func (a *app) show(rev, file string) string                 { a.t.Helper(); return a.Show(rev, file) }
func (s state) issue(id string) domain.Issue                { return s.Issue(id) }
func (s state) request(id string) domain.Request            { return s.Request(id) }
func (s state) runs(issue string) []view.Run                { return s.RunsOf(issue) }
func (s state) open(kind string) *domain.Decision           { return s.OpenDecision(kind) }
func (a *app) call(method, path string, body any, header map[string]string) (int, []byte) {
	a.t.Helper()
	return a.Call(method, path, body, header)
}

// stubs は、模擬AIの置き場と、それにつなぐ引数。検査の隔離の扱いは変えない。
func stubs(t *testing.T) (string, []string) {
	t.Helper()
	s := NewStubAI(t)
	return s.dir, s.args()
}

// stub は、a がつないでいる模擬AI。
func (a *app) stub() *StubAI { return &StubAI{a.t, filepath.Dir(a.args[1])} }

// startByIssue は、課題ごとの独立レビューで完了し、出荷候補を利用者が作る、前からの進め方で始める。その進め方だけにある機能の試験に使う。
func startByIssue(t *testing.T, args ...string) *app {
	t.Helper()
	return launch(t, false, args...)
}

// startLatest は、新しく作った保存先のまま、Latest に統合する進め方で始める。
func startLatest(t *testing.T, args ...string) *app {
	t.Helper()
	return launch(t, true, args...)
}

// verifier は、提出版の合否と指摘を持つ証拠と、それを作る担当の名前。Latest では受入評価、前からの進め方では独立レビュー。
func (a *app) verifier() string {
	if a.latest {
		return domain.EvidenceEvaluate
	}
	return domain.EvidenceReview
}

// current は、元の枝の先頭を含む、いちばん新しい版のコミット。Latest では、枝の変更が取り込まれるのを待つ。
func (a *app) current() string {
	a.t.Helper()
	head := git(a.t, a.repo, "rev-parse", "main")
	if !a.latest {
		return head
	}
	return a.until("枝の変更の取り込み", func(s state) bool { return s.Latest.Head != nil && s.Latest.Head.Source == head }).Latest.Head.Revision
}

// steps は、1 回で合格した実行の試行の数。n は前からの進め方での数で、Latest では統合の前の軽量検査が加わる。
func (a *app) steps(n int) int {
	if a.latest {
		return n + 1
	}
	return n
}
