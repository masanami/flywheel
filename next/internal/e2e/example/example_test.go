// Package example は、別のパッケージに置く独立した試験の書き方の見本。
// 写して使うときの手順と前提は docs/acceptance-tests.md にある。
package example

import (
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/e2e"
)

func TestMain(m *testing.M) { e2e.Main(m) }

func order() e2e.H {
	return e2e.H{"action": "delegate", "title": "10 件ちょうどが拒否される不具合を直して", "body": "10 以上を許可し、9 は拒否する。"}
}

// 決まった動きの代役で、依頼から完了までを確かめる。別の実行の記録は見えず、起動し直しても残る。
func TestDemo(t *testing.T) {
	t.Parallel()
	a, other := e2e.Start(t), e2e.Start(t)
	base := e2e.Git(t, a.Repo(), "rev-parse", "main")

	id := a.Do(order()).IssueID
	issue := a.Done(id).Issue(id)
	if got := a.Show(issue.Revision, "limit.py"); !strings.Contains(got, "n >= 10") {
		t.Errorf("提出版 = %q", got)
	}
	if e2e.Git(t, a.Repo(), "rev-parse", "main") != base || e2e.Git(t, a.Repo(), "status", "--porcelain") != "" {
		t.Error("元のリポジトリが変わった")
	}
	if n := len(other.State().Issues); n != 0 {
		t.Errorf("別の実行に課題が %d 件ある", n)
	}
	a.Restart()
	if a.State().Issue(id).Status != domain.Done {
		t.Error("起動し直したら記録が残っていない")
	}
	a.Refused(e2e.H{"action": "無い操作"}, 400)
}

// 模擬AIに台本を渡し、受入評価（従来方式ではレビュー）の指摘が開発担当へ戻ることを、AI が受けた依頼と証拠で確かめる。
func TestStubAI(t *testing.T) {
	t.Parallel()
	ai := e2e.NewStubAI(t)
	ai.Script("reviews.json", []e2e.H{{"verdict": "fail", "findings": []e2e.H{{"title": "甲", "where": "limit.py:1", "condition": "条件", "impact": "影響", "basis": "根拠", "acceptance": "", "touches": []string{}}}},
		{"verdict": "pass", "previous": e2e.H{"F1": e2e.H{"state": "resolved", "basis": "直った", "touches": []string{}}}}})
	ai.Script("judges.json", [][]e2e.H{{{"id": "F1", "action": "now", "touches": []string{}, "reason": "いま直す", "remaining": "", "size": "S", "same": ""}}})
	a := ai.Start()

	id := a.Do(order()).IssueID
	run := a.Done(id).RunsOf(id)[0]
	if dev := ai.Calls("develop"); len(dev) != 2 || !dev[1].Resumed || !strings.Contains(dev[1].Prompt, "甲") {
		t.Errorf("開発担当への依頼 = %+v", dev)
	}
	kind := domain.EvidenceReview
	if a.State().Settings.Integration == domain.FlowLatest {
		kind = domain.EvidenceEvaluate
	}
	reviews := 0
	for _, e := range a.Detail(run.ID).Evidence {
		if e.Kind == kind {
			reviews++
		}
	}
	if run.Rework != 1 || reviews != 2 {
		t.Errorf("差し戻し %d 回、評価 %d 回", run.Rework, reviews)
	}
}
