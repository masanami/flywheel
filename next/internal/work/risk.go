package work

import (
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// acceptRisk は、利用者が受け入れた残存リスクを、対象の版と一緒に実行へ記録する。完了は engine が、もう一度照合してから行う。
// 判断を示した後に証拠や版が変わっていれば断り、判断は未回答のまま残る。
func acceptRisk(t *store.Tx, r *domain.Request, d *domain.Decision, run *domain.Run) error {
	f := domain.CompletionFacts{Request: *r, Run: *run}
	i, err := store.Get[domain.Issue](t, run.IssueID)
	if err != nil {
		return err
	}
	f.Issue = *i
	if run.MethodVersion != "" {
		m, err := store.Get[domain.Method](t, run.MethodVersion)
		if err != nil {
			return err
		}
		f.Verify = m.Verify
	}
	if f.Evidence, err = store.Under[domain.Evidence](t, run.ID); err != nil {
		return err
	}
	attempts, err := store.Under[domain.Attempt](t, run.ID)
	if err != nil {
		return err
	}
	f.Developer = domain.DeveloperOf(*run, attempts)
	if f.Open, err = OpenDecisions(t, r.ID); err != nil {
		return err
	}
	risks, blocks := domain.ResidualRisks(f)
	if len(blocks) > 0 {
		return conflict("残存リスクを受け入れて完了にはできません: %s", strings.Join(blocks, "、"))
	}
	review := domain.Find(f.Evidence, *run, domain.EvidenceReview)
	j := domain.JudgeOf(f.Evidence, *run, *review)
	if d.Revision != run.Revision || d.Evidence != j.ID {
		return conflict("この判断の後に、提出版かレビューの判断が変わりました。新しい判断を確かめてください")
	}
	run.Accepted = &domain.Acceptance{Decision: d.ID, RunID: run.ID, Revision: run.Revision, Delegation: run.Delegation,
		Review: review.ID, Judge: j.ID, Risks: risks, By: "user", Note: d.Note, At: d.EndedAt}
	run.Round, run.Feedback = max(0, run.Submitted-1), "" // 開発担当には戻さず、提出版のまま完了へ進む
	return store.Update(t, run)
}
