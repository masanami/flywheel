package engine

import (
	"slices"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
	screen "github.com/masanami/flywheel/next/internal/view"
	"github.com/masanami/flywheel/next/internal/work"
)

// 既に作られた判断依頼にも、同じ提出版でテスト担当に戻す道が必要。
func TestReturnFailedSuite(t *testing.T) {
	for _, kind := range []string{domain.AskStuck, domain.AskQuestion} {
		t.Run(kind, func(t *testing.T) {
			b := newBench(t, false, domain.Settings{})
			r := b.view().run
			r.Status, r.Stage, r.Submitted, r.Round = domain.Waiting, stageRework, 1, 2
			d := domain.Decision{Kind: kind, RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Role: domain.RoleDevelop, Delegation: 1, Options: []domain.Option{{ID: "approve"}, {ID: "reject"}}}
			if kind == domain.AskStuck {
				d.Revision = r.Revision
			}
			check(t, b.Store.Write(func(tx *store.Tx) error {
				if err := store.Update(tx, &r); err != nil {
					return err
				}
				if _, err := work.Ask(tx, d); err != nil {
					return err
				}
				a := domain.Attempt{RunID: r.ID, Role: domain.RoleDevelop, Round: 1, Try: 2, Status: domain.AttemptOK}
				if err := store.Insert(tx, &a); err != nil {
					return err
				}
				ev := domain.Evidence{Kind: domain.EvidenceAfter, RunID: r.ID, Revision: r.Revision, Delegation: 1, Suite: r.Suite.Hash, Verdict: domain.Fail}
				return store.Insert(tx, &ev)
			}))
			v := b.view()
			card := screen.Build(screen.Records{Runs: []domain.Run{v.run}, Decisions: v.open, Evidence: v.evidence}).Decisions[0]
			if !slices.ContainsFunc(card.Options, func(o domain.Option) bool { return o.ID == "retest" }) {
				t.Fatal("提出版の不合格をテスト担当に戻せない")
			}
			service := work.Service{Store: b.Store}
			answer := work.Action{Action: "answer", ID: card.ID, Answer: "retest", Note: "代役が返す識別子を確認する"}
			_, err := service.Do(answer)
			check(t, err)
			repeat, err := service.Do(answer)
			check(t, err)
			v = b.view()
			if !repeat.Already || v.ask() != nil || v.run.SuiteRound != 1 || v.run.Revision != r.Revision || v.run.Submitted != 1 || v.run.Round != 0 || !strings.Contains(v.run.SuiteNote, answer.Note) || len(v.run.Guidance) > 0 {
				t.Fatalf("再作成の依頼が正しくない: %+v", v.run)
			}
			// 新しいテストでも修正を要するなら、前回の質問・行き詰まりを再生せず開発を新しく呼ぶ。
			check(t, b.rework(v, "再検証が不合格"))
			if b.view().run.Round != 2 {
				t.Fatal("以前の質問・行き詰まりを再利用する開発回に戻った")
			}
		})
	}
}

// 表示した後に証拠が変わったとき、回答だけを送っても現在の版と一致しなければ受け付けない。
func TestReturnSuiteRequiresCurrentFailure(t *testing.T) {
	b := newBench(t, false, domain.Settings{})
	r := b.view().run
	r.Submitted = 1
	var id string
	check(t, b.Store.Write(func(tx *store.Tx) error {
		if err := store.Update(tx, &r); err != nil {
			return err
		}
		d, err := work.Ask(tx, domain.Decision{Kind: domain.AskStuck, RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Role: domain.RoleDevelop, Revision: r.Revision, Delegation: 1, Options: []domain.Option{{ID: "approve"}, {ID: "reject"}}})
		if err != nil {
			return err
		}
		id = d.ID
		for _, ev := range []domain.Evidence{
			{Revision: "old", Suite: r.Suite.Hash, Verdict: domain.Fail},
			{Revision: r.Revision, Suite: "old", Verdict: domain.Fail},
			{Revision: r.Revision, Suite: r.Suite.Hash, Verdict: domain.Pass},
		} {
			ev.Kind, ev.RunID, ev.Delegation = domain.EvidenceAfter, r.ID, 1
			if err := store.Insert(tx, &ev); err != nil {
				return err
			}
		}
		return nil
	}))
	svc := work.Service{Store: b.Store}
	if _, err := svc.Do(work.Action{Action: "answer", ID: id, Answer: "retest"}); err == nil || b.view().ask() == nil || b.view().run.SuiteRound != 0 {
		t.Fatal("過去の不合格でテストが差し戻された")
	}
}
