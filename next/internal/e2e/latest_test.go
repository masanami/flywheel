package e2e

import (
	"fmt"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
)

func (a *app) line(title, file, line string, more ...string) result {
	a.t.Helper()
	return a.do(h{"action": "delegate", "title": title, "body": fmt.Sprintf("[[追記 %s=%s]] %s", file, line, strings.Join(more, " "))})
}

func (a *app) content(rev, file string) string { return strings.TrimSpace(a.show(rev, file)) }

func evidenceOf(d detail, kind string) (out []domain.Evidence) {
	for _, e := range d.Evidence {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// 並行して任せた 2 件が、軽量検査の後で Latest に統合され、受入の評価で完了する。元のリポジトリは変わらない。
func TestLatestIntegratesParallelWork(t *testing.T) {
	t.Parallel()
	a := startLatest(t)
	before := snapshot(t, a.repo)
	x := a.do(fix(nil))
	y := a.line("メモを加える", "notes/a.txt", "一行目")
	a.done(x.IssueID)
	s := a.done(y.IssueID)

	head := s.Latest.Head
	if head == nil || head.N != 3 || len(s.Latest.Versions) != 3 {
		t.Fatalf("Latest = %+v", s.Latest)
	}
	if a.content(head.Revision, "limit.py") != "def allowed(n): return n >= 10" || a.content(head.Revision, "notes/a.txt") != "一行目" {
		t.Error("最新の版に両方の成果がない")
	}
	for _, id := range []string{x.IssueID, y.IssueID} {
		i, r := s.issue(id), s.runs(id)[0]
		if i.Version == 0 || r.Integrated == nil || i.Revision != r.Integrated.Revision || len(r.Criteria) == 0 {
			t.Errorf("課題 = %+v 実行 = %+v", i, r.Run)
		}
		d := a.detail(r.ID)
		ev := evidenceOf(d, domain.EvidenceEvaluate)
		if len(ev) != 1 || ev[0].Revision != i.Revision || ev[0].Verdict != domain.Pass || len(ev[0].Marks) != len(r.Criteria) || ev[0].Marks[0].Basis == "" {
			t.Errorf("受入の評価 = %+v", ev)
		}
		if len(evidenceOf(d, domain.EvidenceReview)) != 0 {
			t.Error("課題ごとの独立レビューを待った")
		}
	}
	if d := a.detail(s.runs(y.IssueID)[0].ID); d.Run.Suite != nil {
		t.Error("新しいテストを作らない課題に、テストが付いた")
	}
	if snapshot(t, a.repo) != before {
		t.Error("元のリポジトリが変わった")
	}
}
